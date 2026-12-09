// Package queue turns the voice memo flow into durable background work: the
// upload is spooled to disk, then picked up by a worker, so a request is
// acknowledged without waiting for the LLM and survives a restart.
package queue

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/ash-singh/voice-to-note/internal/logging"
	"github.com/ash-singh/voice-to-note/internal/memo"
)

// Queue subdirectories. A job is only ever visible to a worker once it has been
// renamed into pending, which is what makes a partial upload unobservable.
const (
	dirTmp     = "tmp"
	dirPending = "pending"
	dirActive  = "active"
	dirDone    = "done"
	dirFailed  = "failed"
)

// maxAttempts bounds retries of a job. Fixed rather than configurable: it is not
// a value this service has any reason to tune per deployment yet.
const maxAttempts = 3

// retryDelay backs off exponentially from 30s, which is the right order of
// magnitude for the rate limits that cause most retries.
func retryDelay(attempt int) time.Duration {
	return 30 * time.Second << (attempt - 1)
}

// maxRetryAfter caps an upstream Retry-After hint, so a hostile or buggy header
// cannot park a job for hours. Fixed, like maxAttempts.
const maxRetryAfter = 5 * time.Minute

// retryAfterer is an error carrying an upstream provider's wait hint (an LLM
// adapter's 429/503 Retry-After). Declared here, where it is consumed, so the
// queue does not depend on any adapter.
type retryAfterer interface {
	RetryAfter() time.Duration
}

// retryAfterOf picks the delay before the next attempt: the provider's own hint
// when the failure carries a positive one, capped at maxRetryAfter, else the
// exponential backoff. The second value names which one for the log.
func retryAfterOf(cause error, attempt int) (time.Duration, string) {
	var hinted retryAfterer
	if errors.As(cause, &hinted) {
		if d := hinted.RetryAfter(); d > 0 {
			return min(d, maxRetryAfter), "upstream"
		}
	}
	return retryDelay(attempt), "backoff"
}

// ceilSecond rounds t up to the next whole second (t itself if already whole).
func ceilSecond(t time.Time) time.Time {
	return t.Add(time.Second - time.Nanosecond).Truncate(time.Second)
}

// idBytes is how much of the content hash names a job. 8 bytes is ample to keep
// distinct recordings apart, and a short id stays readable in logs and URLs.
const idBytes = 8

// A job file is named "<due>-<attempt>-<id><ext>": the due time comes first and
// is zero padded, so the lexical order os.ReadDir returns is also the order the
// jobs become due, and the oldest due job is simply the first entry.
const dueDigits = 10

func jobName(due time.Time, attempt int, id, ext string) string {
	return fmt.Sprintf("%0*d-%d-%s%s", dueDigits, due.Unix(), attempt, id, ext)
}

// parseJobName splits a job filename back into its parts.
func parseJobName(name string) (due time.Time, attempt int, id string, err error) {
	base := strings.TrimSuffix(name, filepath.Ext(name))
	parts := strings.SplitN(base, "-", 3)
	if len(parts) != 3 {
		return time.Time{}, 0, "", fmt.Errorf("malformed job name %q", name)
	}
	sec, err := strconv.ParseInt(parts[0], 10, 64)
	if err != nil {
		return time.Time{}, 0, "", fmt.Errorf("malformed job name %q: %w", name, err)
	}
	attempt, err = strconv.Atoi(parts[1])
	if err != nil {
		return time.Time{}, 0, "", fmt.Errorf("malformed job name %q: %w", name, err)
	}
	return time.Unix(sec, 0), attempt, parts[2], nil
}

// State is where a job has got to.
type State string

// Job states. Processing and queued are distinguished because a stuck job shows
// up as processing, which is what you want to see when diagnosing one.
const (
	StateQueued     State = "queued"
	StateProcessing State = "processing"
	StateDone       State = "done"
	StateFailed     State = "failed"
)

// ErrJobNotFound means no job with that id was ever enqueued, or its record has
// since been swept.
var ErrJobNotFound = errors.New("job not found")

// ErrQueueFull means the backlog is at its configured depth. The caller should
// back off rather than retry immediately.
var ErrQueueFull = errors.New("queue is full")

// Status is what a caller can learn about a job after the request that created
// it has returned. Result is set once the job is done.
type Status struct {
	ID     string       `json:"id"`
	State  State        `json:"state"`
	Result *memo.Result `json:"result,omitempty"`
	Reason string       `json:"reason,omitempty"`
}

// Processor is the domain entry point a worker drives.
type Processor interface {
	Process(ctx context.Context, filename string, audio io.Reader) (memo.Result, error)
}

// Options configures a Queue.
type Options struct {
	// Dir is the queue root; its subdirectories are created if missing.
	Dir string
	// Processor runs a job. Required.
	Processor Processor
	// Timeout bounds one job. The request that enqueued it has returned, so its
	// context cannot carry the deadline.
	Timeout time.Duration
	// MaxDepth caps how many jobs may be waiting. Zero means no limit. The cap
	// also bounds disk use, at MaxDepth times the upload size limit.
	MaxDepth int
	// Logger receives worker progress and failures. Required.
	Logger *slog.Logger
}

// Queue is a directory of spooled jobs.
type Queue struct {
	opts Options
}

// New prepares the queue root in opts.Dir.
func New(opts Options) (*Queue, error) {
	for _, sub := range []string{dirTmp, dirPending, dirActive, dirDone, dirFailed} {
		if err := os.MkdirAll(filepath.Join(opts.Dir, sub), 0o750); err != nil {
			return nil, fmt.Errorf("prepare queue dir: %w", err)
		}
	}
	return &Queue{opts: opts}, nil
}

// Enqueue spools audio and returns the job id. The id is a hash of the audio, so
// the same recording submitted twice is the same job.
func (q *Queue) Enqueue(filename string, audio io.Reader) (string, error) {
	// Checked before the upload is spooled, so a flood is refused without first
	// writing it to disk.
	full, err := q.atCapacity()
	if err != nil {
		return "", err
	}
	if full {
		return "", ErrQueueFull
	}

	spool, err := os.CreateTemp(q.path(dirTmp), "upload-*")
	if err != nil {
		return "", fmt.Errorf("spool upload: %w", err)
	}
	defer os.Remove(spool.Name()) // no-op once the rename below has moved it

	sum := sha256.New()
	if _, err := io.Copy(io.MultiWriter(spool, sum), audio); err != nil {
		spool.Close()
		return "", fmt.Errorf("spool upload: %w", err)
	}
	if err := spool.Close(); err != nil {
		return "", fmt.Errorf("spool upload: %w", err)
	}

	id := hex.EncodeToString(sum.Sum(nil)[:idBytes])
	known, err := q.known(id)
	if err != nil {
		return "", err
	}
	if known {
		return id, nil
	}

	name := jobName(time.Now(), 0, id, filepath.Ext(filename))
	if err := os.Rename(spool.Name(), q.path(dirPending, name)); err != nil {
		return "", fmt.Errorf("enqueue job: %w", err)
	}
	return id, nil
}

// atCapacity reports whether the backlog has reached MaxDepth.
func (q *Queue) atCapacity() (bool, error) {
	if q.opts.MaxDepth <= 0 {
		return false, nil
	}
	entries, err := os.ReadDir(q.path(dirPending))
	if err != nil {
		return false, fmt.Errorf("measure queue depth: %w", err)
	}
	return len(entries) >= q.opts.MaxDepth, nil
}

// known reports whether id is already queued, in flight or finished. The id is a
// content hash, so this is what makes a re-uploaded recording a no-op.
func (q *Queue) known(id string) (bool, error) {
	_, err := q.Lookup(id)
	switch {
	case err == nil:
		return true, nil
	case errors.Is(err, ErrJobNotFound):
		return false, nil
	default:
		return false, err
	}
}

// idlePoll is how long a worker waits before looking for work again. A voice
// memo is not latency sensitive, so polling beats a filesystem watcher.
const idlePoll = time.Second

// Run resolves whatever a previous process left in flight, then drives workers
// until ctx is cancelled, returning once they have all finished the job in hand.
// Recovery happens here rather than at the call site so it cannot be forgotten.
func (q *Queue) Run(ctx context.Context, workers int) {
	if err := q.Recover(ctx); err != nil {
		q.opts.Logger.ErrorContext(ctx, "could not recover jobs left by a restart", "error", err)
	}

	var wg sync.WaitGroup
	for range workers {
		wg.Add(1)
		go func() {
			defer wg.Done()
			q.work(ctx)
		}()
	}
	wg.Wait()
}

// work claims jobs back to back while there are any, and idles otherwise.
func (q *Queue) work(ctx context.Context) {
	for {
		if ctx.Err() != nil {
			return
		}
		claimed, err := q.ProcessNext(ctx)
		if err != nil {
			q.opts.Logger.ErrorContext(ctx, "job failed", "error", err)
		}
		if claimed {
			continue
		}
		select {
		case <-ctx.Done():
			return
		case <-time.After(idlePoll):
		}
	}
}

// Recover clears out jobs left in flight by a crash. It must run before any
// worker starts, and assumes this process is the only one using the directory.
func (q *Queue) Recover(ctx context.Context) error {
	entries, err := os.ReadDir(q.path(dirActive))
	if err != nil {
		return fmt.Errorf("read active: %w", err)
	}

	for _, entry := range entries {
		name := entry.Name()
		id := idOf(name)
		// A recorded result means the work finished and only the cleanup was
		// lost, so the leftover file is all there is to discard.
		if _, err := os.Stat(q.path(dirDone, id+".json")); err == nil {
			q.opts.Logger.InfoContext(ctx, "discarding a job that finished before the restart", "job_id", id)
			if err := os.Remove(q.path(dirActive, name)); err != nil {
				return fmt.Errorf("discard finished job %s: %w", id, err)
			}
			continue
		} else if !os.IsNotExist(err) {
			return fmt.Errorf("recover job %s: %w", id, err)
		}

		// Otherwise the job died somewhere between transcription and recording
		// its result, so whether the note reached the sink is unknown. Retrying
		// could duplicate it; a human decides.
		q.opts.Logger.WarnContext(ctx, "job interrupted by a restart, needs review", "job_id", id)
		if err := q.deadLetter(ctx, name, id, "interrupted by a restart; check the sink before retrying"); err != nil {
			return err
		}
	}
	return nil
}

// ProcessNext claims and runs one job. It reports whether a job was claimed.
func (q *Queue) ProcessNext(ctx context.Context) (bool, error) {
	entries, err := os.ReadDir(q.path(dirPending))
	if err != nil {
		return false, fmt.Errorf("read pending: %w", err)
	}

	now := time.Now()
	for _, entry := range entries {
		name := entry.Name()
		due, attempt, _, err := parseJobName(name)
		if err != nil {
			q.opts.Logger.ErrorContext(ctx, "ignoring malformed job file", "name", name, "error", err)
			continue
		}
		if due.After(now) {
			continue // still backing off from an earlier attempt
		}
		// Winning this rename is what claims the job: a racing worker gets
		// ENOENT and moves on, so no lock is needed.
		if err := os.Rename(q.path(dirPending, name), q.path(dirActive, name)); err != nil {
			if os.IsNotExist(err) {
				continue
			}
			return false, fmt.Errorf("claim job: %w", err)
		}
		// A job moved back out of failed/ by hand is being replayed, so the reason
		// it stopped last time no longer applies.
		if err := os.Remove(q.path(dirFailed, idOf(name)+".reason")); err != nil && !os.IsNotExist(err) {
			return false, fmt.Errorf("clear stale reason for job %s: %w", idOf(name), err)
		}

		// Tagged here rather than inside run, so the failure paths log the job
		// id too: the submitting request is long gone by now.
		jobCtx := logging.WithRequestID(ctx, "job-"+idOf(name))
		if err := q.run(jobCtx, name); err != nil {
			// Named in the error too, so the worker's own log line identifies the
			// job without depending on the context tag.
			return true, fmt.Errorf("job %s: %w", idOf(name), q.handleFailure(jobCtx, name, attempt, err))
		}
		return true, nil
	}
	return false, nil
}

// handleFailure decides what happens to a job whose attempt failed, and returns the
// original failure so the caller can log it.
func (q *Queue) handleFailure(ctx context.Context, name string, attempt int, cause error) error {
	_, _, id, _ := parseJobName(name)
	next := attempt + 1

	var sinkErr *memo.SinkError
	switch {
	case errors.As(cause, &sinkErr):
		// The sink may have stored the note before failing, so retrying risks a
		// duplicate. A human decides this one.
		return errors.Join(cause, q.deadLetter(ctx, name, id, "delivery to "+sinkErr.Sink+" failed and may have partly succeeded: "+cause.Error()))
	case errors.Is(cause, memo.ErrEmptyTranscript):
		return errors.Join(cause, q.deadLetter(ctx, name, id, cause.Error()))
	case next >= maxAttempts:
		return errors.Join(cause, q.deadLetter(ctx, name, id, fmt.Sprintf("gave up after %d attempts: %v", next, cause)))
	}

	// Only reached once every dead-letter case above has declined the failure:
	// a wait hint never overrides one.
	delay, source := retryAfterOf(cause, next)
	retryAt := time.Now().Add(delay)
	if source == "upstream" {
		// Job names hold whole seconds and a job is due once that second
		// passes, so round up: a provider's stated wait is honoured in full.
		retryAt = ceilSecond(retryAt)
	}
	q.opts.Logger.WarnContext(ctx, "job failed, retrying later",
		"attempt", next, "retry_at", retryAt.Format(time.RFC3339), "retry_source", source, "error", cause)
	if err := os.Rename(q.path(dirActive, name), q.path(dirPending, jobName(retryAt, next, id, filepath.Ext(name)))); err != nil {
		return errors.Join(cause, fmt.Errorf("reschedule job %s: %w", id, err))
	}
	return cause
}

// deadLetter parks a job for a human, recording why it stopped. The audio stays
// in failed/, so a job can be replayed by moving it back into pending.
func (q *Queue) deadLetter(ctx context.Context, name, id, reason string) error {
	q.opts.Logger.ErrorContext(ctx, "job dead lettered", "reason", reason)
	if err := os.Rename(q.path(dirActive, name), q.path(dirFailed, name)); err != nil {
		return fmt.Errorf("dead letter job %s: %w", id, err)
	}
	return os.WriteFile(q.path(dirFailed, id+".reason"), []byte(reason), 0o640)
}

// run processes a claimed job.
func (q *Queue) run(ctx context.Context, name string) error {
	file, err := os.Open(q.path(dirActive, name))
	if err != nil {
		return fmt.Errorf("open claimed job: %w", err)
	}
	defer file.Close()

	ctx, cancel := context.WithTimeout(ctx, q.opts.Timeout)
	defer cancel()

	result, err := q.opts.Processor.Process(ctx, name, file)
	if err != nil {
		return err
	}
	if err := q.record(idOf(name), result); err != nil {
		return err
	}
	return os.Remove(q.path(dirActive, name))
}

// record stores the outcome so it can be read back after the request that
// enqueued the job is long gone. Written via tmp and renamed, so a reader never
// observes half a document.
func (q *Queue) record(id string, result memo.Result) error {
	body, err := json.Marshal(result)
	if err != nil {
		return fmt.Errorf("encode result: %w", err)
	}
	tmp := q.path(dirTmp, "result-"+id+".json")
	if err := os.WriteFile(tmp, body, 0o640); err != nil {
		return fmt.Errorf("record result: %w", err)
	}
	if err := os.Rename(tmp, q.path(dirDone, id+".json")); err != nil {
		return fmt.Errorf("record result: %w", err)
	}
	return nil
}

// idOf recovers the job id from a job filename, ignoring a malformed name: the
// caller has already read the file, so there is nothing better to report.
func idOf(name string) string {
	_, _, id, err := parseJobName(name)
	if err != nil {
		return name
	}
	return id
}

func (q *Queue) path(elem ...string) string {
	return filepath.Join(append([]string{q.opts.Dir}, elem...)...)
}

// Lookup reports the state of a job, and its result once it has one.
//
// A job moves between directories while this runs — a worker claims it, a retry
// puts it back — and each directory is a separate syscall, so a single sweep can
// miss a job that moves across the scan. Sweeping twice before reporting it
// missing costs a handful of stats and means a job would have to move twice, in
// the window between two passes, to disappear.
func (q *Queue) Lookup(id string) (Status, error) {
	for range 2 {
		status, found, err := q.locate(id)
		if err != nil {
			return Status{}, err
		}
		if found {
			return status, nil
		}
	}
	return Status{}, fmt.Errorf("%s: %w", id, ErrJobNotFound)
}

// locate looks for a job in one sweep of the queue directories.
func (q *Queue) locate(id string) (Status, bool, error) {
	body, err := os.ReadFile(q.path(dirDone, id+".json"))
	switch {
	case err == nil:
		var result memo.Result
		if err := json.Unmarshal(body, &result); err != nil {
			return Status{}, false, fmt.Errorf("decode result of job %s: %w", id, err)
		}
		return Status{ID: id, State: StateDone, Result: &result}, true, nil
	case !os.IsNotExist(err):
		return Status{}, false, fmt.Errorf("look up job %s: %w", id, err)
	}

	// Keyed on the job file rather than its reason file: the rename into failed is
	// the state transition, and the reason is written just after it.
	for _, dir := range []struct {
		state State
		sub   string
	}{
		{StateFailed, dirFailed},
		{StateProcessing, dirActive},
		{StateQueued, dirPending},
	} {
		matches, err := filepath.Glob(q.path(dir.sub, "*-"+id+".*"))
		if err != nil {
			return Status{}, false, fmt.Errorf("look up job %s: %w", id, err)
		}
		if len(matches) == 0 {
			continue
		}
		status := Status{ID: id, State: dir.state}
		if dir.state == StateFailed {
			if reason, err := os.ReadFile(q.path(dirFailed, id+".reason")); err == nil {
				status.Reason = string(reason)
			}
		}
		return status, true, nil
	}
	return Status{}, false, nil
}

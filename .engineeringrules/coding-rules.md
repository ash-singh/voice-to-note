# Coding Rules — voice-to-note

**Priority: 1 | Type: Engineering Rule**

How to write code in this repository. Drafted from the conventions the code already follows (and CLAUDE.md); the operator owns it.

## Linting and Formatting

- `gofmt` is mandatory: CI fails on any file `gofmt -l .` lists. Run `make fmt` before pushing.
- `go vet ./...` must be clean (CI runs it). `go build ./...` must succeed.
- Keep `go.mod`/`go.sum` tidy (`make tidy`) when dependencies change. Prefer the standard library; Gin is the only direct dependency.

## Package Boundaries (dependencies point inward)

- `internal/memo` owns the flow and **defines** the interfaces it needs (`Transcriber`, `Analyzer`, `Sink`). Adapters (`llm`, `sink`, `httpapi`, `queue`) satisfy them; `memo` imports none of them.
- A new step or delivery target is an interface method or an implementation in the domain/adapter package. `httpapi` and `cmd/server` never grow business logic.
- `httpapi` reaches the queue only through its narrow `Jobs` interface, never `*queue.Queue`, and never touches `memo.Service`: the handler validates the upload and hands it over.
- `cmd/server/main.go` is wiring only and is not unit tested; anything with behaviour goes in a package where a test can catch its removal.
- Add an interface only when it has real implementations (a fake in tests counts, plus a production one), not for speculative extensibility.

## Errors

- Wrap upstream failures with context: `fmt.Errorf("transcribe: %w", err)`.
- Echo third-party error bodies only up to `maxErrBody` bytes.
- The sink step returns a typed `*memo.SinkError`, never a formatted string: the queue routes on it with `errors.As` (retry vs dead letter). Replacing it silently turns dead lettering back into blind retries.
- Sentinel errors are package-level `var ErrX = errors.New(...)` (e.g. `queue.ErrJobNotFound`, `queue.ErrQueueFull`, `memo.ErrEmptyTranscript`); callers test with `errors.Is`.
- Config validation collects every problem and returns them joined, so one run lists every missing variable.

## HTTP Layer

- Status mapping lives in `httpapi.NoteHandler.Create`/`Show`: 202 accepted, 400 missing/invalid form, 413 over `MAX_AUDIO_BYTES`, 415 extension not in `allowedAudioExt`, 429 `queue.ErrQueueFull` with `Retry-After`; `Show` adds 404 for `queue.ErrJobNotFound`.
- Response envelopes: success `{"data": ...}`, error `{"error": "..."}`.
- Do not reintroduce 422/502 on `Create`: failures after acceptance are job state (`state: "failed"`).
- The router uses `gin.New()`, never `gin.Default()` (Gin's logger would duplicate the structured access log from `httpapi.RequestLogger`).
- Trust boundary: keep the `http.MaxBytesReader` cap, the extension allowlist, `filepath.Base` on upload filenames and `ReadHeaderTimeout`.

## Logging and Context

- Use the logger from `logging.New` (JSON slog). Always call the `...Context` methods (`InfoContext`, `ErrorContext`, …) and thread `ctx` through, so the request ID lands on every record.
- Outbound calls inherit the request/job timeout context; never create an unbounded background context for I/O.
- Nothing but the structured logger writes to stdout.

## Queue Invariants

- Publish and claim via `os.Rename` only; no lock files, no leases. A partial upload stays in `tmp/` until renamed.
- Job state follows the job *file*, never the `.reason` sidecar (written just after the rename).
- `Lookup` sweeps the directories twice, because a job can move between directories during one sweep; keep that.
- Only failures that cannot have reached the sink are retried; anything that might have delivered is dead lettered.
- The queue is single-instance; scope `active/` per instance before supporting more than one process.

## Anti-patterns

- Business logic in `httpapi` handlers or `main.go`.
- Depending on `*queue.Queue` or `memo.Service` from the HTTP layer.
- Formatted-string errors where a typed or sentinel error is routed on.
- Non-`Context` slog calls, or `gin.Default()`.
- Adding infrastructure (auth, database, Docker, rate limiting) without an operator decision.

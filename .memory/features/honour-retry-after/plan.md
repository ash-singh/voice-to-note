# Honour upstream Retry-After when the LLM provider answers 429 or 503
Scale: small — one wave in one repository (single Go module): an error type in the llm adapter, one interface and one branch in the queue's retry path, docs; no new dependency, no schema, API contract, CI or protected path
Status: done · Issue: #5 · Base: main (43d0895) · Revision 1

## Problem & Goals
When the OpenAI-compatible provider rate limits (429) or is unavailable (503) during transcription
or note extraction, `llm.Client.do` flattens the response into a formatted string
(internal/llm/openai.go:157-161) and drops the `Retry-After` header. The queue can then only
reschedule on its fixed backoff, 30s << (attempt-1) (internal/queue/queue.go:42-44, applied at :353),
so a job told "wait 120s" comes back after 30s, fails again and burns one of its three attempts
(internal/queue/queue.go:38, :349). Why now: README (:240) and CLAUDE.md (:103-105) list it as a known
limitation, and it is the one retry signal the provider gives for free.

| Goal | Observable outcome |
|---|---|
| G1 Provider delay honoured | a job failed by a 429/503 carrying `Retry-After` (delta-seconds or HTTP-date) is due no earlier than the stated delay |
| G2 Delay is bounded | a stated delay above the cap is scheduled at the cap (5 minutes), never later |
| G3 Nothing else changes | no or unparsable header, other statuses and other errors keep the 30s exponential backoff; `maxAttempts = 3` unchanged; sink failures, empty transcripts and exhausted attempts still dead letter |
| G4 Docs tell the truth | README, CLAUDE.md and the memory notes no longer list it as a limitation and state the cap |

## Context & Solution
Evidence read: `memo.Service.Process` wraps transcriber/analyzer errors with `%w`
(internal/memo/memo.go, `fmt.Errorf("transcribe: %w", err)` / `"analyze: %w"`), so a typed error
from `llm` survives to `queue.handleFailure` (queue.go:337-359) and is reachable with `errors.As`.
`handleFailure` already routes on a typed error (`*memo.SinkError`) before any retry, and it is the
single place a retry time is computed.

Approach:
1. `internal/llm`: `do` returns an exported `*llm.StatusError{Path, StatusCode, Body, Delay}` for
   every non-2xx response. `Error()` keeps today's exact text (`<path>: unexpected status <n>: <body>`,
   body still capped at `maxErrBody`), so logs, dead-letter reasons and `TestAnalyzeErrors` are
   unchanged. For 429 and 503 only, `Delay` is parsed from `Retry-After`: delta-seconds
   (non-negative integer) or HTTP-date (`http.ParseTime`, delay = date − now). It exposes
   `RetryAfter() time.Duration`. A missing, unparsable, negative or past value gives 0 (no hint).
2. `internal/queue`: an unexported consumer-side interface `retryAfterer{ RetryAfter() time.Duration }`.
   In `handleFailure`, after the existing SinkError / ErrEmptyTranscript / maxAttempts cases (order
   unchanged, so dead lettering always wins), the delay is `retryAfterOf(cause, next)`: the hint when
   `errors.As` finds one with a positive value, capped at `maxRetryAfter = 5 * time.Minute`;
   otherwise `retryDelay(next)`. The warn log gains `retry_source` (`upstream` | `backoff`).
3. Docs: README "Which failures may be retried" and "Deliberately left out", CLAUDE.md "Scope",
   .memory/tech-stack.md and .memory/system-architecture.md lines that say it is not honoured.

Key decisions: the retry hint crosses packages as a one-method interface declared where it is
consumed (queue), satisfied structurally by `*llm.StatusError`, so no new import edge exists and
`memo` is untouched; the provider's delay replaces the backoff (not max of the two) because it is
the authoritative signal; attempts still count against `maxAttempts`.
Key links: `llm.Client.do` → `*llm.StatusError` → wrapped by `memo.Service.Process` with `%w` →
`queue.handleFailure` `errors.As(cause, &retryAfterer)` → `jobName(retryAt, …)`. Breaks silently if
memo ever stops wrapping with `%w`, or if the hint branch is placed before the SinkError case.

## Assumptions
- **Where the typed error lives (decided, per the operator's ask).** The concrete type is
  `llm.StatusError` (the adapter owns HTTP facts: status, header, body); the contract the queue
  routes on is an unexported `retryAfterer` interface in `internal/queue`. Why: dependencies stay
  pointing inward — `llm` imports only `memo`, `queue` imports only `memo`/`logging`, neither
  imports the other, and `memo` (the domain) gains no transport concept like an HTTP delay. A
  `memo.RetryAfterError` concrete type (mirroring `SinkError`) was rejected: unlike SinkError it is
  not a domain decision (which step failed) but transport advice, and placing it in memo would make
  the domain package grow for an adapter's protocol. Coding rule "interface only with real
  implementations" holds: `*llm.StatusError` in production plus the queue test's fake error.
  Settled by: S1's queue test uses only a local fake error, proving queue does not need llm.
- Cap = 5 minutes. Assumed sane: it is 5× the longest current backoff (60s), well beyond typical
  OpenAI/Groq rate-limit hints (seconds to ~1 min), and stops a hostile or buggy header from
  parking a job for hours. A hint above the cap still retries at the cap and may fail again —
  acceptable, it consumes an attempt exactly as today. Settled by: operator review of the plan.
- Only 429 and 503 carry a hint (RFC 9110 defines `Retry-After` for 503 and 3xx; RFC 6585 for 429).
  Other statuses ignore the header. Settled by: S1 test case "500 with Retry-After → backoff".
- A past HTTP-date or `0` means "no usable hint" and falls back to the backoff rather than retrying
  immediately, so a misbehaving provider cannot make a worker spin. Settled by: S1 test case.
- HTTP-date parsing depends on the clock; the llm test sends a date ~2 minutes ahead and asserts
  the delay within a one-second-tolerant window (HTTP-date has 1s resolution), no sleeps.
- Job file due times have 1s resolution (`due.Unix()`, queue.go:53). A hinted due time is rounded
  UP to the next whole second, so it is never earlier than failure + hint; the backoff path keeps
  its floored second (review A2 on PR #6, operator ruling). The queue test asserts
  before+hint <= due <= ceil(after+hint).

## Decisions
| Decision | Choice | Rationale |
|---|---|---|
| Home of the retry hint | `*llm.StatusError` + unexported `retryAfterer` in queue | no new import edge, memo untouched (see Assumptions) |
| Hint vs backoff | hint replaces backoff when positive | it is the provider's stated delay; max(hint, backoff) would over-wait on short hints |
| Cap | 5 minutes, constant | bounded wait; fixed like `maxAttempts` (no env knob — nothing to tune per deployment yet) |
| Attempt accounting | unchanged, hint retries count toward 3 | keeps the "never retry forever" invariant |
| Error text | unchanged format | dead-letter reasons and existing tests stay byte-identical |

## System impact
Existing: worker → `ProcessNext` → `run` → `memo.Service.Process` → `llm.Client.do` (formatted error)
→ `handleFailure` → `retryDelay(next)` → rename into `pending/<due>-<attempt>-<id><ext>`.
Proposed: `llm.Client.do` returns `*llm.StatusError` (with `RetryAfter()`) → `handleFailure` →
`retryAfterOf(cause, next)` (capped hint, else `retryDelay`) → same rename.
Unchanged: `memo` package and its interfaces, `memo.SinkError` routing, `maxAttempts`, job file
naming, HTTP API and its `429 Retry-After` backpressure, config/env, sink adapters, go.mod.

## Waves
Wave 1: S1 (one slice: the llm error type, the queue branch, their tests and the docs; one developer)

## Work & Acceptance
- [x] S1 · provider `Retry-After` on 429/503 schedules the retry, capped at 5 minutes; docs updated · . (repository root) · red first: new tests `TestTranscribeReportsRetryAfterOnRateLimit` / table `TestUpstreamErrorRetryAfter` in internal/llm/openai_test.go (httptest server answering 429 and 503 with `Retry-After: 120` and an HTTP-date ~2 min ahead → `errors.As(err, &*llm.StatusError)` with `RetryAfter()` ≈ 120s; 500 with header, 429 without header, garbage header and past date → 0; message still contains `unexpected status 429`), and `TestProcessNextHonoursUpstreamRetryAfter` / `TestProcessNextCapsUpstreamRetryAfter` / `TestProcessNextDeadLettersASinkFailureEvenWithRetryAfter` in internal/queue/queue_test.go (fake error with `RetryAfter() = 90s` → pending file due second = now+90s; `2h` → now+5m; SinkError wrapping a hint → failed); `go test -race ./internal/llm/ ./internal/queue/` red → green, then the gate `gofmt -l .` (empty) && `go vet ./...` && `go build ./...` && `go test -race ./...`

Acceptance: what a person would see
- [x] A memo that hits the provider's rate limit with "retry in two minutes" is retried after about two minutes, not after thirty seconds
- [x] The same holds when the provider gives the wait as a date instead of a number of seconds
- [x] A provider asking to wait hours gets its job retried after five minutes at most
- [x] Without a wait hint, a failed memo is retried exactly as before, and still gives up after three attempts
- [x] A memo whose delivery to Notion or the webhook fails still ends up failed with a reason, never retried, even if the destination sent a wait hint
- [x] The README and contributor notes no longer list this as a known limitation and mention the five-minute cap

## Risk & Evidence
Risks: (1) the hint branch placed before the SinkError case would retry a possibly-delivered note —
guarded by the dead-letter-with-hint test; (2) an existing test asserting the error string —
mitigated by keeping `Error()` byte-identical; (3) clock-dependent HTTP-date test flakiness —
mitigated by a tolerance window and a 2-minute offset; (4) a wrapper in memo dropping `%w` would
silently disable the feature — covered only if a memo-level test is added (not planned; the key
link is documented).
Not doing: honouring `Retry-After` from sinks (delivery failures stay dead lettered by design);
making the cap or `maxAttempts` configurable; retrying in-process within the HTTP client; jitter;
`retry-after-ms` / `x-ratelimit-reset-*` vendor headers (only the standard header).
Evidence — observed: baseline claims verified on main@186ffe7 (`maxAttempts` queue.go:38, `retryDelay`
:42-44, retry decision :349-353; `maxErrBody` openai.go:27, error path :157-161; memo wraps with `%w`).
Planned: S1 tests and the four gate commands; the acceptance checks are not yet run.

# Repository Context — voice-to-note

**Priority: 1 (READ FIRST in this package) | Type: Repository Context**

What exists in this repository. Drafted from the code, README.md and CLAUDE.md at onboarding; the operator owns it.

## Identity

| Field | Value |
|---|---|
| Package | `voice-to-note` (module `github.com/ash-singh/voice-to-note`) |
| Path | `./` (repository root; single repository, one Go module) |
| Language | Go 1.26 (`go` directive in `go.mod`) |
| Framework | Gin (`github.com/gin-gonic/gin`), `log/slog` for logging |
| Kind | HTTP service, run as one process (`cmd/server`) |
| Status | Time-boxed coding challenge; scope deliberately small (see Boundaries) |

## Purpose

Takes a voice memo, turns it into a structured note with an LLM, and delivers that note to an external tool.

- `POST /v1/notes` (multipart field `audio`) spools the upload to disk and returns `202` with a `job_id` (a SHA-256 prefix of the audio, so re-uploads are idempotent).
- A worker runs the pipeline: transcribe (OpenAI-compatible `/audio/transcriptions`) → extract `{title, summary, action_items[]}` (OpenAI-compatible `/chat/completions`, JSON mode) → submit to a sink (webhook or Notion).
- `GET /v1/notes/{job_id}` reports `queued | processing | done {note, sink, sink_ref} | failed {reason}`; `GET /healthz` is the liveness probe.

## Layout

| Path | What it is |
|---|---|
| `cmd/server/main.go` | Wiring only (config → logger → adapters → queue → router → graceful shutdown). Deliberately not unit tested; anything with behaviour belongs in a package. |
| `internal/memo` | The core. `Service.Process`; defines the `Transcriber`, `Analyzer`, `Sink` interfaces and `SinkError`, `ErrEmptyTranscript`. Dependencies point inward to it. |
| `internal/llm` | One `Client` implementing `Transcriber` (multipart streamed through `io.Pipe`) and `Analyzer` (JSON mode → `memo.Note`). Injectable `BaseURL`. |
| `internal/sink` | `Webhook` (JSON POST) and `Notion` (a page per memo under a *page* parent). `sink.New(cfg)` picks one. |
| `internal/httpapi` | Gin handlers, router, request-ID and access-log middleware. Talks to the queue only through the narrow `Jobs` interface. |
| `internal/queue` | Durable on-disk job queue: `tmp/ pending/ active/ done/ failed/`, `os.Rename` for atomic publish and exclusive claiming, retries with backoff, dead lettering, backlog cap. |
| `internal/config` | Env → `Config`, validated in `Load` (fails fast with a joined error). |
| `internal/logging` | JSON slog logger whose handler copies the context request ID onto every record. |
| `tools/loadtest/` | `mockapi` (mock LLM + sink) and `gen` (load generator) for `make loadtest`; never hits a real provider. |
| `docs/` | `load_test_summary.md` (load-test baseline), `platform_architecture.md`. |
| `testdata/memo.m4a` | Sample recording used in README and tests. |
| `.github/workflows/` | `ci.yml` (gofmt, vet, build, `go test -race` + coverage on push to main and every PR); `load-test.yml` (manual only). |

## Integration points

| Direction | Endpoint | Config |
|---|---|---|
| Outbound | OpenAI-compatible speech-to-text + chat completions | `LLM_API_KEY`, `LLM_BASE_URL`, `TRANSCRIBE_MODEL`, `CHAT_MODEL` |
| Outbound | Webhook sink (any JSON endpoint) | `SINK=webhook`, `WEBHOOK_URL` |
| Outbound | Notion API (page under a parent page) | `SINK=notion`, `NOTION_TOKEN`, `NOTION_PARENT_PAGE_ID` |
| Inbound | HTTP API on `ADDR` (default `:8080`) | `MAX_AUDIO_BYTES`, `PROCESS_TIMEOUT`, `SHUTDOWN_TIMEOUT` |
| Local disk | Job queue directory | `QUEUE_DIR`, `QUEUE_WORKERS`, `QUEUE_MAX_DEPTH` |

The full variable table lives in README.md "Configuration" and `.env.example`.

## Boundaries

- **No auth, no per-client rate limiting, no database, no Docker.** Retries honour the LLM provider's `Retry-After` on 429/503, capped at 5 minutes. Keep it that way unless the operator decides otherwise (README "Design notes / scope" is the current list).
- **Single instance.** `Queue.Run` calls `Recover`, which resolves everything in `active/`; two processes sharing one `QUEUE_DIR` would steal each other's in-flight jobs.
- **One sink at a time.** Fan-out is a known, deliberately deferred design question (partial-failure semantics and the `sink_ref` response contract).
- **Failures after `202` are job state, not HTTP errors.** An unusable recording or a failed delivery shows as `state: "failed"`; do not reintroduce 422/502 on `Create`.

## Commands

```bash
make run       # go run ./cmd/server (needs LLM_API_KEY and WEBHOOK_URL at minimum)
make test      # go test -race ./...
make cover     # coverage summary
make fmt vet tidy
make loadtest  # API/queue/worker path against a local mock, see docs/load_test_summary.md
```

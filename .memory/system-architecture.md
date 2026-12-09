# System Architecture — voice-to-note

**Priority: 3 | Type: Technical Design**

How the system is put together. Drafted from the code, README.md and CLAUDE.md at onboarding; the operator owns it.

## CRITICAL CONTEXT

- One Go process (`cmd/server`) serves the HTTP API **and** runs the queue workers. No database, no external queue, no other services.
- The API is asynchronous on purpose: `POST /v1/notes` only validates and spools the upload, then returns `202`. All slow or failure-prone work (LLM calls, delivery) happens in a worker afterwards, so its failures are **job state**, never HTTP errors.
- `internal/memo` is the core and defines the interfaces it needs; every other package is an adapter. Dependency arrows point inward.
- The on-disk queue is **single-instance**: one process owns a `QUEUE_DIR`.

## ARCHITECTURE OVERVIEW (C4 Model)

**Context.** A client (curl, an app) uploads a voice memo and polls for the result. The service calls an OpenAI-compatible LLM provider (speech-to-text + chat completions) and delivers the note to one sink: a webhook (Zapier/Make/Sheets/CRM/webhook.site) or Notion.

**Containers.** One container/process: Gin HTTP server + worker pool + a queue directory on local disk.

**Components.**

```
client ──HTTP──▶ httpapi (Gin: router, RequestLogger, recovery, NoteHandler)
                    │  Jobs interface (Enqueue, Lookup)
                    ▼
                 queue (tmp/ pending/ active/ done/ failed/)
                    │  Processor (worker pool, QUEUE_WORKERS)
                    ▼
                 memo.Service.Process
                    ├─ Transcriber ─▶ llm.Client  ─▶ /audio/transcriptions
                    ├─ Analyzer    ─▶ llm.Client  ─▶ /chat/completions (JSON mode)
                    └─ Sink        ─▶ sink.Webhook | sink.Notion
config (env → Config) and logging (JSON slog + request ID) are shared by all.
```

**Job lifecycle.** upload → `tmp/` (hashed while spooled; id = SHA-256 prefix of the audio) → rename into `pending/<due>-<attempt>-<id><ext>` → a worker claims it by winning the rename into `active/` → `done/<id>.json` with the result, or back to `pending/` with a later due time (retry), or `failed/` with a `.reason` sidecar (dead letter).

## REPOSITORY ARCHITECTURE

Single repository, single Go module.

| Package | Role | Depends on |
|---|---|---|
| `internal/memo` | Domain: `Service.Process`, `Note`, interfaces, `SinkError`, `ErrEmptyTranscript` | stdlib only |
| `internal/llm` | Adapter: `Transcriber` + `Analyzer` over HTTP | `memo` |
| `internal/sink` | Adapter: `Webhook`, `Notion`, `sink.New(cfg)` | `memo`, `config` |
| `internal/queue` | Durable queue, retries, dead letters, `Recover`, `Lookup` | `memo` (routes on `SinkError`), `logging` |
| `internal/httpapi` | Gin layer; uses the narrow `Jobs` interface | `queue` (types and errors), `logging` |
| `internal/config` | Env → validated `Config` | stdlib |
| `internal/logging` | slog JSON logger + request-ID handler | stdlib |
| `cmd/server` | Wiring and graceful shutdown only | all of the above |

## CROSS-REPOSITORY PATTERNS

None: this is a single repository. `docs/platform_architecture.md` sketches a separate, hypothetical larger platform (mobile app, managed queue, Postgres, object storage) that reuses this repo's component split; it is a design note, not code here.

## TECHNICAL DECISIONS

- **Directory-as-queue.** `os.Rename` gives atomic publish and exclusive claiming, so there is no lock, lease or database. Restart-safe, inspectable with `ls`. Cost: single instance only.
- **Content-hash job id.** Re-posting the same recording returns the same job and never delivers twice.
- **Retry only what cannot have delivered.** Transcription and analysis failures retry with exponential backoff (30s base, `maxAttempts = 3`). A delivery failure (`*memo.SinkError`), or a job interrupted mid-run with no recorded result, is dead lettered: a visible `failed` is preferred over a possible duplicate.
- **Backpressure before disk.** `QUEUE_MAX_DEPTH` is checked before spooling; a full queue answers `429` with `Retry-After`. The cap also bounds disk at depth × `MAX_AUDIO_BYTES`.
- **Streaming upload to STT.** The audio is piped (`io.Pipe`) into the multipart request, not buffered twice.
- **One sink at a time.** Fan-out deferred until a second destination is wanted (it forces partial-failure and response-contract decisions).
- **Notion page parent, not a database.** Avoids coupling to a database schema.
- **Interfaces only where two real implementations exist** (a test fake plus production ones).
- **Logging:** stdout JSON only, `gin.New()` (no Gin logger), request ID on every record; worker lines use `request_id: "job-<id>"`.
- **Deliberately out of scope:** auth, per-client rate limiting, database, Docker. (Upstream `Retry-After` on LLM 429/503 is honoured, capped at 5 minutes; sink failures still dead letter.)

## INTEGRATION POINTS

| Integration | Protocol | Notes |
|---|---|---|
| LLM provider | HTTPS, OpenAI-compatible `/audio/transcriptions`, `/chat/completions` | `LLM_BASE_URL` injectable (OpenAI, Groq, a mock); `HTTPClient` timeout = `PROCESS_TIMEOUT` |
| Webhook sink | HTTPS JSON POST | `WEBHOOK_URL`; error bodies echoed up to `maxErrBody` (512 bytes) |
| Notion sink | Notion REST API | `NOTION_TOKEN`, `NOTION_PARENT_PAGE_ID`; integration must be connected to the parent page or the API returns 404 |
| Clients | HTTP: `POST /v1/notes`, `GET /v1/notes/{id}`, `GET /healthz` | `X-Request-Id` reused or generated |
| Local disk | `QUEUE_DIR` | `done/` is never swept automatically |

## CROSS-REFERENCES

- `.memory/repository-context.md` — layout, commands, boundaries
- `.memory/tech-stack.md` — versions and setup
- `.engineeringrules/coding-rules.md`, `.engineeringrules/testing-rules.md`
- `README.md` "Design notes / scope", `CLAUDE.md`, `docs/load_test_summary.md`, `docs/platform_architecture.md`

# Tech Stack — voice-to-note

**Priority: 4 | Type: Technology Catalog**

Technology choices and dependencies. Drafted from `go.mod`, the Makefile, the workflows and README.md at onboarding; the operator owns it.

## CRITICAL CONTEXT

- Go 1.26 with one direct dependency (Gin). Everything else is the standard library (`log/slog`, `net/http`, `os`, `crypto/sha256`, `mime/multipart`, `encoding/json`).
- No database, no message broker, no container setup. Runtime needs only an LLM API key and a sink.

## TECHNOLOGIES BY REPOSITORY

| Area | Technology | Version / source |
|---|---|---|
| Language | Go | `go 1.26` (`go.mod`) |
| HTTP framework | Gin | `github.com/gin-gonic/gin v1.12.0` |
| Logging | `log/slog` (JSON handler) | standard library |
| Queue / storage | local filesystem (`QUEUE_DIR`) | standard library `os` |
| Speech-to-text | OpenAI-compatible `/audio/transcriptions` | default model `whisper-1` (`TRANSCRIBE_MODEL`) |
| Note extraction | OpenAI-compatible `/chat/completions`, JSON mode | default model `gpt-4o-mini` (`CHAT_MODEL`) |
| Delivery | Webhook (JSON POST) or Notion API | `SINK=webhook` (default) or `notion` |
| Tests | `testing`, `net/http/httptest`, `-race` | standard library; no assertion library |
| CI | GitHub Actions | `actions/checkout@v7`, `actions/setup-go@v7` (Go from `go.mod`, module cache on) |
| Load testing | `tools/loadtest/mockapi`, `tools/loadtest/gen` | in-repo Go programs |

## CROSS-REPOSITORY DEPENDENCIES

None: single repository, no shared internal modules.

## VERSION MANAGEMENT

- Go toolchain pinned by the `go` directive in `go.mod`; CI reads it via `go-version-file`.
- Dependencies via Go modules (`go.mod`/`go.sum`); `make tidy` after changes. Indirect dependencies come from Gin.
- No release tagging or versioned artifacts in the repo today.

## DEVELOPMENT SETUP

```bash
cp .env.example .env              # set LLM_API_KEY and WEBHOOK_URL at minimum
export $(grep -v '^#' .env | xargs)
make run                          # go run ./cmd/server, listens on :8080
curl -F "audio=@testdata/memo.m4a" http://localhost:8080/v1/notes
make test | make cover | make fmt vet tidy | make loadtest
```

- Fastest config: an OpenAI key plus a webhook.site URL as `WEBHOOK_URL`.
- Any OpenAI-compatible provider works through `LLM_BASE_URL` (e.g. Groq).
- Tests need no env vars and no network.

## TECHNICAL CONSTRAINTS

- `MAX_AUDIO_BYTES` defaults to 25 MiB, the speech-to-text API limit.
- `PROCESS_TIMEOUT` (default 120s) bounds one job: transcribe + extract + submit.
- `QUEUE_WORKERS` (default 2) should match the LLM provider's rate limit.
- One process per `QUEUE_DIR` (queue recovery is not multi-instance safe).
- Retries are fixed: 3 attempts, 30s exponential backoff, replaced by the LLM provider's `Retry-After` on 429/503 (capped at 5 minutes).

## CROSS-REFERENCES

- `.memory/repository-context.md`, `.memory/system-architecture.md`
- `README.md` "Configuration" table, `.env.example`
- `.github/workflows/ci.yml`, `.github/workflows/load-test.yml`, `docs/load_test_summary.md`

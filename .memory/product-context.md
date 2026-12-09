# Product Context — voice-to-note

**Priority: 1 (Foundation) | Type: Product Context**

What the project is for and how it is judged. Drafted from the operator's stated goal (`.architech/onboarding/context.md`) and README.md; the operator owns it. Items marked **OPEN** are not decided yet.

## CRITICAL CONTEXT

- **This is a coding-challenge submission**: a time-boxed take-home. In the operator's words: "a clean, well-tested Go service: voice memo in, structured note out to a webhook or Notion. It's judged on design and quality, not on features."
- Every change is weighed against that: clarity of design, correctness and test quality beat new capability. Prefer a smaller, well-reasoned change over more scope.
- Scope is deliberately small (README "Design notes / scope"): no auth, no per-client rate limiting, no database, no Docker. Adding infrastructure needs the operator's decision.

## PROJECT DEFINITION

- **What it does:** accepts a voice memo over HTTP, transcribes it, extracts a structured note (`title`, `summary`, `action_items[]`, plus the transcript) with an LLM, and delivers the note to an external tool (a webhook or a Notion page).
- **Interface:** `POST /v1/notes` → `202` + `job_id`; `GET /v1/notes/{job_id}` → `queued | processing | done | failed`; `GET /healthz`.
- **Qualities it demonstrates:** asynchronous processing on a durable on-disk queue, idempotent uploads (content-hash job id), safe retries versus dead lettering, backpressure, structured logging with request IDs, graceful shutdown, offline tests with fakes and `httptest`.

## BUSINESS CONTEXT

- **Audience:** the reviewers of the take-home. **OPEN:** who they are and their stated evaluation criteria, if any beyond design and quality.
- **Success:** a reviewer can run it in minutes (an OpenAI key plus a webhook.site URL), read the design rationale in the README, and trust the behaviour from the tests and CI.
- **Constraints:** time-boxed. **OPEN:** the deadline and any submission requirements.

## USER EXPERIENCE VISION

- **Reviewer:** clone → `cp .env.example .env` → `make run` → one `curl` with `testdata/memo.m4a` → poll → see the note arrive in the sink. `make test` runs offline with no setup.
- **API caller:** a fast `202`, then a clear job state; every failure after acceptance is a readable `reason` on the job, never an opaque `5xx`. Re-posting the same audio is safe.
- **Operator of the service:** the queue directory is inspectable with `ls`; dead letters can be replayed with one `mv`; logs are JSON on stdout, ready for a collector such as Axiom.

## PRODUCT STRATEGY

- Polish over breadth: make the existing flow more correct, better tested and better explained before adding features.
- Known deferred items (each a deliberate choice, documented in the README): multi-sink fan-out, honouring upstream `Retry-After`, multi-instance queue, sweeping `done/`.
- `docs/platform_architecture.md` sketches how the same component split would grow into a larger platform; it is a design note, not a commitment.
- **OPEN:** whether anything remains to be done before submission, and whether the project continues afterwards.

## CROSS-REFERENCES

- `.architech/onboarding/context.md` — the operator's goal, verbatim
- `.memory/repository-context.md`, `.memory/system-architecture.md`, `.memory/tech-stack.md`
- `README.md`, `docs/platform_architecture.md`, `docs/load_test_summary.md`

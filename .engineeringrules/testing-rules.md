# Testing Rules — voice-to-note

**Priority: 2 | Type: Engineering Rule**

How to test in this repository. Drafted from the test setup on disk (`*_test.go`, Makefile, `.github/workflows/ci.yml`); the operator owns it.

## Testing Philosophy

- Tests run **offline with zero env vars**. Never make a test read a real key or reach the network.
- Prove behaviour through the package's public surface; a new invariant gets a test that was seen to fail (mutate the implementation, watch it go red) before it is trusted.
- No sleeps: drive work deterministically (the queue exposes `ProcessNext` so tests step one job at a time instead of waiting on the worker loop).

## Test Scope & Gates

- CI (`.github/workflows/ci.yml`) on every PR and push to main: `gofmt -l .` must be empty, `go vet ./...`, `go build ./...`, `go test -race -coverprofile=coverage.out -covermode=atomic ./...`, coverage summary.
- A change is done only when that same sequence is green locally and on the PR head.
- `make loadtest` (and the manual `load-test.yml` workflow) is on demand only, never a gate.

## Developer Loop: This Repo's Specifics

- related_tests: `go test -race ./internal/<pkg>/` for each package the change touches (plus packages that import it, e.g. `memo` changes → also `queue`, `httpapi`); one test with `-run '<TestName>' -v`.
- scoped_scripts: `go test -race ./internal/<pkg>/...`; `go vet ./internal/<pkg>/...`; `gofmt -l <files>`.
- worker_limit: Go's default package parallelism is fine (the suite is small); do not add `t.Parallel()` to tests that use `t.Setenv`.
- run_bounding: `go test -timeout 300s` per run.
- hook_covers: none — the repo has no pre-commit hook; CI is the gate.
- shared_tree: none — use a worktree per lane; tests write only to `t.TempDir()`.
- closing_check: `make fmt && make vet && go build ./... && make test` (mirrors CI).

## Test Categories

- **Domain** (`internal/memo`): fakes for `Transcriber`/`Analyzer`/`Sink`.
- **HTTP** (`internal/httpapi`): `httptest.NewRequest` + `httptest.NewRecorder` against the router, with a fake `Jobs`; one test runs a real `queue.Queue` in `t.TempDir()` end to end.
- **Clients** (`internal/llm`, `internal/sink`): `httptest.Server` via the injectable base URL; assert the outbound request shape and error handling.
- **Queue** (`internal/queue`): `t.TempDir()` + fake processor, `ProcessNext`; concurrent claiming covered under `-race`.
- **Config** (`internal/config`): `t.Setenv`, after `clearEnv(t)` resets ambient env.
- **Load** (`tools/loadtest`): mock LLM/sink only, never a real provider.

## Framework-Specific Guidelines

- Standard library `testing` only; no assertion library.
- Gin tests set test mode in `TestMain` and build the router through the package's own constructor.
- Use `t.Helper()` in helpers such as `audioBody`, `newServer`.

## Test Organization

- Tests live beside the code as `<pkg>_test.go` / `<file>_test.go`.
- Names read as a sentence of behaviour: `TestCreateNoteRejectsBadRequests`, `TestGetNoteReturns404ForAnUnknownJob`.
- Table-driven subtests (`t.Run`) for input variations (bad requests, validation errors).
- Fixtures in `testdata/` (e.g. `testdata/memo.m4a`).

## Coverage Requirements

- No enforced threshold in CI; the summary is reported. Current baseline (README): 100% of `memo`, ~90% of `httpapi`, ~79% of `queue`, 77% overall.
- Do not lower coverage of `memo`; new behaviour in any package comes with tests. `cmd/server` is excluded by design.

## Test Execution

```bash
make test                                  # go test -race ./...
make cover                                 # coverage summary
go test ./internal/httpapi/                # one package
go test ./internal/sink/ -run TestNotionSaveCreatesPageUnderParent -v   # one test
go test -race ./internal/queue/            # concurrent claiming
```

## Best Practices

- Reset ambient env in config tests (`clearEnv`) before `t.Setenv`.
- Assert on typed errors with `errors.Is` / `errors.As`, not on message text, unless the message is the contract.
- Assert both status code and JSON envelope (`data` / `error`) in HTTP tests.
- Never skip, disable or loosen a test to get green.

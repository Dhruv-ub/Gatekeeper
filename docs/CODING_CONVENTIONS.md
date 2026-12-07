# Coding Conventions

These conventions apply across the Gatekeeper codebase to keep services predictable, testable, and easy to review.

## 1. Go Style & Formatting

- All Go files must be formatted with `gofmt` before committing.
- Follow [Effective Go](https://go.dev/doc/effective_go) and [Go Code Review Comments](https://go.dev/wiki/CodeReviewComments).
- Package names should be short, lowercase, singular nouns without underscores (e.g., `ratelimit`, `router`, `config`).
- Avoid stuttering in exported identifiers (e.g., `ratelimit.Limiter`, not `ratelimit.RateLimitLimiter`).

## 2. Project Layout

- `cmd/gateway/` and `cmd/admin/`: Keep `main` packages thin—parse config, wire dependencies, start servers, and handle graceful shutdown. Do not place business logic in `cmd/`.
- `internal/`: Put all private domain logic, middleware, storage adapters, and rate-limiting algorithms here so internal APIs are not leaked outside the module.
- `tests/`: Place cross-package integration and end-to-end tests here; keep unit tests next to the code they test (`*_test.go`).
- `deployments/`, `scripts/`, `docs/`, `frontend/`: Keep infrastructure manifests, helper scripts, documentation, and UI assets cleanly separated from Go source packages.

## 3. Error Handling & Context

- Accept `context.Context` as the first parameter (`ctx`) for any function performing I/O, network calls, or blocking operations.
- Wrap returned errors with context using `fmt.Errorf("action description: %w", err)` so callers can inspect errors via `errors.Is` and `errors.As`.
- Never silently discard errors (`_ = ...`) without a clear inline comment explaining why it is safe.
- Reserve `panic` strictly for unrecoverable programmer bugs; return errors for runtime failures.

## 4. Concurrency & Resource Safety

- Always tie background goroutine lifecycles to a `context.Context` and wait for clean shutdown (`sync.WaitGroup` or `errgroup`).
- Guard shared mutable state with `sync.Mutex` / `sync.RWMutex` or atomic operations, and run tests with `-race`.
- Always close response bodies, database rows, and network resources via `defer`.

## 5. Configuration, Secrets & Logging

- Load configuration from environment variables; keep `.env.example` updated whenever a new variable is added.
- Never commit `.env`, API keys, tokens, or credentials.
- Use Go's standard structured logger (`log/slog`) with consistent key-value fields (e.g., `request_id`, `route`, `status`, `latency_ms`).

## 6. Testing

- Write table-driven unit tests using `t.Run` subtests.
- Keep unit tests fast, deterministic, and independent of external services (use interfaces and fakes/mocks where appropriate).
- Run `make fmt`, `make vet`, and `make test` before pushing changes.

## 7. Git Workflow & Commits

- Use [Conventional Commits](https://www.conventionalcommits.org/) for commit messages:
  - `feat:` new capability
  - `fix:` bug fix
  - `docs:` documentation updates
  - `refactor:` code restructuring without behavior change
  - `test:` adding or updating tests
  - `chore:` tooling, build, or maintenance tasks
- Keep commits focused and atomic.

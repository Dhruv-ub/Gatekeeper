# Gatekeeper

Gatekeeper is a Go API gateway with reverse-proxy routing, distributed Redis
rate limiting, API-key authentication, PostgreSQL-backed key management, and a
React dashboard.

## Features

- Fixed-window, sliding-window, and token-bucket rate limiting.
- Configurable Redis failure policy: `fail_open` or `fail_closed`.
- Downstream timeouts with clear `504 gateway_timeout` responses.
- Per-upstream circuit breakers with closed, open, and half-open states.
- Graceful shutdown with configurable connection-drain timeout.
- Prometheus metrics, Grafana dashboard, and Docker k6 load tests.

## Services

| Service | Address | Purpose |
|---|---|---|
| Gateway | `http://localhost:8080` | Proxy, auth, rate limiting, metrics |
| Gateway 2 | `http://localhost:8082` | Optional second gateway instance |
| Admin API | `http://localhost:8081` | API-key creation and revocation |
| Prometheus | `http://localhost:9090` | Metrics storage |
| Grafana | `http://localhost:3000` | Observability dashboard |

Gateway endpoints:

- `GET /health`
- `GET /api/v1/status`
- `GET /api/v1/test`
- `GET /metrics`
- Configured upstream routes

## Quick start

Create `.env` from `.env.example` and set these values:

```dotenv
POSTGRES_PASSWORD=<password>
DOCKER_POSTGRES_DSN=postgres://gatekeeper:<password>@postgres:5432/gatekeeper?sslmode=disable
ADMIN_API_TOKEN=<32-plus-character-token>
API_KEY_HASH_SECRET=<32-plus-character-secret>
GRAFANA_ADMIN_PASSWORD=<grafana-password>
API_KEY_AUTH_ENABLED=true
```

Start the backend and observability services:

```powershell
docker compose --env-file .env -f deployments/docker-compose.yml `
  --profile cluster --profile management --profile observability up -d --build
```

Start the frontend server from `frontend/` with Vite.

Create an API key from the dashboard’s **API keys** page. Use the returned
secret in requests as `X-API-Key`; it is shown only once.

## Configuration

Important settings are documented in [.env.example](./.env.example).

- `RATE_LIMIT_FAILURE_POLICY=fail_open` allows traffic through when Redis is
  unavailable and adds `X-RateLimit-Bypass: redis-error`.
- `RATE_LIMIT_FAILURE_POLICY=fail_closed` returns `503` when Redis cannot make
  a rate-limit decision.
- `GATEWAY_UPSTREAM_TIMEOUT` bounds downstream response time.
- `CIRCUIT_BREAKER_ENABLED` enables per-upstream circuit breakers.
- `CIRCUIT_BREAKER_FAILURE_THRESHOLD` controls consecutive 5xx/timeout failures.
- `CIRCUIT_BREAKER_OPEN_TIMEOUT` controls how long an opened circuit rejects.
- `CIRCUIT_BREAKER_HALF_OPEN_REQUESTS` controls recovery probes.
- `GATEWAY_SHUTDOWN_TIMEOUT` bounds graceful connection draining.

## Observability and load testing

The gateway exposes Prometheus-compatible metrics at `/metrics`. Prometheus and
Grafana are provisioned by the `observability` Compose profile.

Phase 9 k6 tests are documented in
[PHASE_9_LOAD_TESTING.md](./PHASE_9_LOAD_TESTING.md). Results are saved with
timestamps under `loadtest/results/`.

Phase 10 failure scenarios and tradeoffs are documented in
[PHASE_10_FAILURE_HANDLING.md](./PHASE_10_FAILURE_HANDLING.md).

## Testing

```bash
make fmt
make vet
make test
```

Redis and PostgreSQL integration tests require the corresponding services.

## Project layout

```text
cmd/             Service entry points
internal/        Gateway, proxy, middleware, Redis, PostgreSQL, and tests
frontend/        React dashboard
deployments/     Docker Compose, Prometheus, and Grafana configuration
loadtest/        Docker k6 scripts and timestamped result directory
tests/           Cross-package integration tests
```

## License

MIT License. Copyright (c) 2026 Dhruv Kumar Singh.

See [LICENSE](./LICENSE).

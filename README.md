# Gatekeeper

Gatekeeper is a distributed API gateway and rate-limiting platform written in Go. It sits in front of downstream services, authenticates API clients, applies Redis-backed traffic policies, proxies requests to the correct upstream, and exposes operational data through Prometheus, Grafana, and a management dashboard.

The project is designed as a production-oriented systems project. It demonstrates HTTP gateway design, reverse proxying, API-key security, atomic distributed rate limiting, PostgreSQL persistence, Redis coordination, failure handling, observability, concurrency testing, and reproducible load testing.

## What Gatekeeper does

An incoming client request follows this path:

```text
Client
  -> Gateway instance
     -> request ID and structured logging
     -> API-key authentication
     -> Redis-backed rate-limit decision
     -> matching upstream route
        -> timeout and circuit-breaker protection
     -> response, rate-limit headers, and Prometheus metrics
```

API keys are created and revoked through a separate authenticated Admin API. Only a hash of an API-key secret is persisted in PostgreSQL; the issued secret is returned once when the key is created. Redis stores shared rate-limit state so multiple gateway instances enforce the same policy.

## Main capabilities

- Reverse proxying through a default upstream or longest-prefix route matching.
- API-key authentication with `X-API-Key` and constant-time admin bearer-token authentication.
- API-key-specific rate-limit policies stored with the key.
- Three distributed Redis/Lua algorithms:
  - `fixed_window` for simple counter-based windows.
  - `sliding_window` for more accurate rolling windows using sorted sets.
  - `token_bucket` for refill-based traffic shaping and bursts.
- Standard rate-limit response headers such as limit, remaining, reset, and retry information.
- Configurable Redis failure behavior:
  - `fail_open` keeps traffic available and marks the request with `X-RateLimit-Bypass: redis-error`.
  - `fail_closed` returns `503` with `rate_limiter_unavailable`.
- Downstream timeout handling with a bounded request lifetime and `504 gateway_timeout` responses.
- Per-upstream circuit breakers with closed, open, and half-open states.
- Graceful shutdown that drains active requests up to a configured deadline.
- Prometheus request counters, status-code counts, latency histograms, and Redis health metrics.
- Pre-provisioned Grafana dashboard and a frontend analytics view with live metric polling.
- Docker-based k6 throughput and atomicity tests that create their own API keys through the Admin API.

## Architecture

```text
                         +----------------------+
                         | React/TypeScript UI  |
                         | keys, health, limits |
                         | analytics            |
                         +----------+-----------+
                                    |
                          Admin API | Gateway API
                                    |
+-------------+       +------------v-------------+       +----------------+
| PostgreSQL  |<------| Admin API / Gateway      |------>| Downstream APIs|
| key hashes  |       | Go + Chi + reverse proxy |       +----------------+
| policies    |       +------------+-------------+
+-------------+                    |
                                   |
                            +------v------+
                            | Redis       |
                            | shared Lua  |
                            | rate state  |
                            +-------------+

             Gateway /metrics -> Prometheus -> Grafana
```

The gateway is stateless apart from in-process circuit-breaker state. Redis is the shared coordination layer for rate limiting, so gateway instances can be scaled horizontally. Each configured upstream has its own circuit breaker; a failure in one downstream does not open the breaker for another route.

## Services and ports

| Service | Default address | Purpose |
|---|---|---|
| Gateway 1 | `http://localhost:8080` | Client traffic, authentication, rate limiting, proxying, health, and metrics |
| Gateway 2 | `http://localhost:8082` | Optional second gateway instance for cluster and distributed tests |
| Admin API | `http://localhost:8081` | Authenticated API-key creation and revocation |
| Redis | `localhost:6379` | Shared rate-limit state and health checks |
| PostgreSQL | `localhost:5432` | API-key hashes, metadata, policies, and revocation state |
| Prometheus | `http://localhost:9090` | Metrics collection and querying |
| Grafana | `http://localhost:3000` | Dashboards and retained observability data |

Docker Compose profiles control optional services:

- `cluster`: gateway instances.
- `management`: Admin API.
- `observability`: Prometheus and Grafana.
- `loadtest`: Docker k6 runner.

Redis and PostgreSQL are the base services and are started as dependencies when the selected profiles need them.

## HTTP API

### Gateway endpoints

| Method | Path | Authentication | Description |
|---|---|---|---|
| `GET` | `/health` | Public | Gateway, Redis, and PostgreSQL readiness information |
| `GET` | `/metrics` | Public | Prometheus text exposition endpoint |
| `GET` | `/api/v1/status` | API key when auth is enabled | Runtime status, instance ID, algorithm, and rate-limit configuration |
| `GET` | `/api/v1/test` | API key when auth is enabled | Simple operational test response |
| Any | Configured upstream path | API key when auth is enabled | Proxied request selected by `UPSTREAM_URL` or `UPSTREAM_ROUTES` |

When API-key authentication is enabled, the key is sent as:

```http
X-API-Key: <issued-secret>
```

The gateway removes the external API-key header before forwarding the request downstream. Invalid or missing keys return `401`. `/health` and `/metrics` remain public so infrastructure can probe and scrape the gateway.

### Admin API

The Admin API requires the configured token in the standard bearer format:

```http
Authorization: Bearer <ADMIN_API_TOKEN>
```

Endpoints:

| Method | Path | Description |
|---|---|---|
| `GET` | `/health` | Admin service health |
| `POST` | `/api/v1/keys` | Create an API key and its rate-limit policy |
| `DELETE` | `/api/v1/keys/{id}` | Revoke an API key |

Example key request:

```json
{
  "name": "local-client",
  "limit": 100,
  "window": "1m",
  "burst": 150
}
```

The create response contains the generated `api_key` only once. Store it securely and use it for gateway requests. The request body is strictly decoded and validated; unknown JSON fields and invalid durations are rejected.

## Rate limiting

Rate limiting is enabled by default and uses Redis Lua scripts so the read, decision, update, and expiry operations are atomic. This prevents concurrent gateway instances from independently granting the same limited request.

`RATE_LIMIT_ALGORITHM` selects the global algorithm. A key created through the Admin API carries its own `limit`, `window`, and optional `burst` policy. `RATE_LIMIT_USER_POLICIES` is available for configured user identifiers when API-key-specific policy data is not being used.

Every decision can include headers such as:

```http
X-RateLimit-Limit: 100
X-RateLimit-Remaining: 99
X-RateLimit-Reset: 1700000060
X-RateLimit-Policy: token_bucket
```

Rejected requests return `429` and include retry information when available. Redis failures follow the configured failure policy rather than silently producing an incorrect rate-limit decision.

## Failure handling and shutdown

The gateway contains bounded behavior for the main dependency and downstream failure modes:

- Redis failure is controlled by `RATE_LIMIT_FAILURE_POLICY`.
- A slow upstream is stopped by `GATEWAY_UPSTREAM_TIMEOUT` and translated to `504 gateway_timeout`.
- Consecutive upstream `5xx` or timeout failures open that upstream’s circuit breaker. While open, requests receive `503 circuit_breaker_open` and a `Retry-After` header. After the open timeout, a limited half-open probe determines whether traffic can resume.
- A cancellation signal starts graceful shutdown. New work is stopped, active requests are allowed to finish until `GATEWAY_SHUTDOWN_TIMEOUT`, and remaining connections are force-closed after the deadline.

The failure scenarios, configuration tradeoffs, and manual checks are documented in [PHASE_10_FAILURE_HANDLING.md](./PHASE_10_FAILURE_HANDLING.md).

## Observability

`GET /metrics` exposes Prometheus-compatible metrics, including:

- `gatekeeper_gateway_requests_total`: request counts labelled by gateway instance, method, route, and status code.
- `gatekeeper_gateway_request_duration_seconds`: request latency histogram with standard buckets.
- `gatekeeper_redis_health`: current Redis health state.
- `gatekeeper_redis_health_checks_total`: successful and failed Redis health checks.

Prometheus is configured to scrape both gateway instances. Grafana provisions a Gatekeeper dashboard for request volume, response status, latency, and Redis health. The frontend Analytics page polls the gateway metrics endpoint for a live operational view; Grafana is used for retained historical analysis.

## Dashboard

The frontend is a React and TypeScript management dashboard. Its main pages are:

- **Overview**: gateway and Admin API status plus quick operational actions.
- **API keys**: create and revoke keys through the Admin API. The generated secret is shown once.
- **Rate limits**: view the active algorithm and configured policies.
- **Analytics**: inspect live request counts, response statuses, latency samples, and Redis health.
- **System health**: monitor gateway and Admin API readiness checks.

The dashboard uses the Admin API token only for the current browser tab. Configure its gateway and Admin API base URLs through the frontend environment when the services are not reached through the default development proxy.

## Configuration

Copy `.env.example` to `.env` and set real local values. Never commit secrets.

The values required for the Docker stack are:

```dotenv
POSTGRES_PASSWORD=<database-password>
DOCKER_POSTGRES_DSN=postgres://gatekeeper:<database-password>@postgres:5432/gatekeeper?sslmode=disable
ADMIN_API_TOKEN=<at-least-32-character-token>
API_KEY_HASH_SECRET=<at-least-32-character-secret>
GRAFANA_ADMIN_PASSWORD=<grafana-password>
API_KEY_AUTH_ENABLED=true
```

Important configuration groups:

| Group | Variables | Purpose |
|---|---|---|
| Gateway | `GATEWAY_HOST`, `GATEWAY_PORT`, `GATEWAY_*_TIMEOUT` | Listen address, HTTP timeouts, and shutdown deadline |
| Upstreams | `UPSTREAM_URL`, `UPSTREAM_ROUTES` | Default downstream or comma-separated prefix-to-target routes |
| Redis | `REDIS_ADDR`, `REDIS_*_TIMEOUT`, `REDIS_MAX_RETRIES` | Shared limiter connection and operation behavior |
| Authentication | `API_KEY_AUTH_ENABLED`, `API_KEY_HASH_SECRET`, `ADMIN_API_TOKEN` | Client API-key validation and Admin API access |
| Rate limiting | `RATE_LIMIT_ALGORITHM`, `RATE_LIMIT_DEFAULT_*`, `RATE_LIMIT_FAILURE_POLICY` | Algorithm, default policy, and Redis failure behavior |
| Circuit breaker | `CIRCUIT_BREAKER_ENABLED`, `CIRCUIT_BREAKER_FAILURE_THRESHOLD`, `CIRCUIT_BREAKER_OPEN_TIMEOUT`, `CIRCUIT_BREAKER_HALF_OPEN_REQUESTS` | Downstream protection and recovery behavior |
| Observability | `GRAFANA_ADMIN_USER`, `GRAFANA_ADMIN_PASSWORD` | Grafana login for the Compose observability profile |

`RATE_LIMIT_FAIL_OPEN` remains supported as a legacy boolean fallback. When both settings exist, the named `RATE_LIMIT_FAILURE_POLICY` takes precedence.

## Quick start

1. Create `.env` from `.env.example` and fill in the required secrets above.
2. Start the backend, database, cache, management API, and observability stack:

```powershell
docker compose --env-file .env -f deployments/docker-compose.yml `
  --profile cluster --profile management --profile observability up -d --build
```

3. Start the frontend server.
4. Open the dashboard, provide the Admin API token, and create an API key from the **API keys** page.
5. Use the returned secret in `X-API-Key` requests against the gateway.

For a gateway-only local setup, disable API-key authentication or provide a valid PostgreSQL DSN and API-key hash secret. For two-instance testing, use both gateway ports and keep both instances connected to the same Redis service.

## Testing

Run the Go checks from the repository root:

```text
make fmt
make vet
make test
```

`make fmt` formats Go source, `make vet` checks for suspicious constructs, and `make test` runs the complete Go suite with the race detector. Redis and PostgreSQL integration tests require their services to be available. The suite covers configuration validation, API-key behavior, all rate-limit algorithms, proxy routing, timeouts, circuit breakers, metrics, integration paths, and graceful shutdown.

Phase 9 provides reproducible Docker k6 tests for:

- sustained throughput, requests per second, p95 latency, and p99 latency;
- exact atomicity behavior for 100 concurrent requests against a limit-5 key;
- each rate-limit algorithm with one or two gateway instances.

The helper creates test keys through the Admin API, never hardcodes secrets, and writes timestamped JSON results under `loadtest/results/`. Follow [PHASE_9_LOAD_TESTING.md](./PHASE_9_LOAD_TESTING.md) for the benchmark matrix and exact commands. The result tables are intentionally empty so measured values can be recorded without fabricated numbers.

## Repository layout

```text
cmd/gateway/             Gateway service entry point
cmd/admin/               API-key management service entry point
internal/config/         Environment loading and validation
internal/gateway/        Gateway router, handlers, health, and shutdown
internal/middleware/     Authentication, rate limiting, logging, and metrics hooks
internal/proxy/          Prefix routing, reverse proxying, timeouts, and breakers
internal/ratelimit/      Fixed-window, sliding-window, and token-bucket implementations
internal/redis/          Redis client, namespaces, and health integration
internal/postgres/       PostgreSQL pool and API-key persistence
internal/apikey/         API-key issuance, hashing, authentication, and revocation
internal/metrics/        Prometheus exposition and metric collection
frontend/                React/TypeScript management dashboard
deployments/             Dockerfile, Compose, Prometheus, and Grafana configuration
loadtest/                Docker k6 scripts, helpers, and timestamped result directory
tests/                   Cross-package integration tests
docs/                    Project coding and engineering notes
```

## Project documentation

- [Agent instructions](./agent.md) — project objective, engineering rules, and workflow.
- [Phase 9 load testing](./PHASE_9_LOAD_TESTING.md) — methodology, commands, and empty result tables.
- [Phase 10 failure handling](./PHASE_10_FAILURE_HANDLING.md) — failure scenarios and resilience tradeoffs.
- [Environment template](./.env.example) — available runtime settings and defaults.

## License

Gatekeeper is released under the MIT License. Copyright (c) 2026 Dhruv Kumar Singh.

See [LICENSE](./LICENSE).

# Gatekeeper

Gatekeeper is a Go API gateway with configurable reverse-proxy routing,
distributed rate limiting, optional API-key authentication, and a React
management dashboard. It runs a gateway service for application traffic and a
separate admin service for issuing and revoking API keys.

The gateway keeps request handling stateless across instances. Redis holds
shared rate-limit state, and PostgreSQL stores API-key records and their
policies. Docker Compose can run two gateway instances against the same Redis
and PostgreSQL services.

## What it does

- **Routes traffic to upstream services.** Configure one default upstream or
  several path-prefix routes. When multiple prefixes match, the most specific
  prefix is used. Built-in health and status routes are handled by the
  gateway itself.
- **Applies shared rate limits.** Choose fixed-window, sliding-window, or
  token-bucket limiting. Redis Lua scripts perform each algorithm's state
  update atomically, so gateway instances share the same counters or bucket.
- **Authenticates API keys when enabled.** The gateway can require an
  `X-API-Key` header. It authenticates the key against PostgreSQL, uses the
  key's stored rate-limit policy, and removes client-supplied identity headers
  before forwarding the request.
- **Manages keys through a protected admin API.** The admin service creates
  and revokes keys. It returns a plaintext key only when created; PostgreSQL
  stores an HMAC-SHA-256 digest rather than the recoverable secret.
- **Reports service health and configuration.** Gateway health includes the
  availability of configured Redis and PostgreSQL checks. Its status endpoint
  reports runtime information and rate-limit defaults.
- **Exports live Prometheus metrics.** The gateway exposes request counters by
  route template, method, and status code; request latency histograms; and a
  Redis health gauge that is refreshed by a background probe.
- **Includes an observability stack.** Optional Compose services provision
  Prometheus and Grafana with a ready-to-use dashboard for request rate, status
  codes, p50/p95 latency, and Redis health.
- **Provides a browser dashboard.** The React app includes an overview,
  API-key creation and revocation, rate-limit configuration details, and
  system-health views. Its Analytics page polls the gateway metrics endpoint
  every 10 seconds and shows live counters, success rate, HTTP 429s, latency,
  and request deltas. Key policies are selected when creating a key.

## Technology

- **Backend:** Go, Chi, `net/http`, `httputil.ReverseProxy`, pgx, and
  go-redis.
- **Rate limiting:** Redis Lua scripts for atomic distributed decisions.
- **Dashboard:** React, TypeScript, Vite, Tailwind CSS, React Router,
  TanStack Query, and Recharts.
- **Observability:** Prometheus-compatible exposition, Prometheus, and Grafana.
- **Local services:** Docker Compose, PostgreSQL, Redis, Prometheus, and Grafana.
- **Tests:** Go's testing package, `httptest`, race-enabled test runs, and
  integration tests for Redis and PostgreSQL.

## Request flow

```text
Client
  |
  | HTTP request
  v
Gateway (Chi / net/http)
  | request ID, real client IP, structured request log, panic recovery
  | request metrics and Redis health instrumentation
  | optional API-key authentication against PostgreSQL
  | optional rate-limit decision against Redis
  | built-in handler or longest-prefix reverse-proxy route
  v
Configured upstream service
```

When API-key authentication is enabled, `/health` and `/metrics` remain publicly accessible;
other gateway routes require a valid key. A verified key supplies the identity
and policy used by the rate limiter. Without API-key authentication, the
limiter identifies a request using `X-User-ID`, then `X-API-Key`, then the
client IP address.

Rate-limited responses include `X-RateLimit-Limit`,
`X-RateLimit-Remaining`, `X-RateLimit-Reset`, and `X-RateLimit-Policy`.
Rejected requests return HTTP `429` and include `Retry-After`. When Redis
cannot evaluate a policy, `RATE_LIMIT_FAIL_OPEN` controls whether the request
continues with an `X-RateLimit-Bypass` response header or receives HTTP `503`.

## Services and endpoints

### Gateway

Default address: `http://localhost:8080`

| Method | Path | Purpose |
| --- | --- | --- |
| `GET` | `/health` | Gateway health and configured dependency checks |
| `GET` | `/api/v1/status` | Runtime environment, uptime, instance, and rate-limit defaults |
| `GET` | `/api/v1/test` | Simple gateway connectivity response |
| `GET` | `/metrics` | Prometheus text exposition for gateway and Redis metrics |
| Any | Configured upstream paths | Reverse-proxy request to the selected upstream |

The optional second Compose gateway is available at `http://localhost:8082`.
Each response includes an `X-Gatekeeper-Instance` header when an instance ID is
configured. Proxied requests carry forwarded headers and a request ID.

### Admin API

Default address: `http://localhost:8081`

| Method | Path | Purpose |
| --- | --- | --- |
| `GET` | `/health` | Admin service health |
| `POST` | `/api/v1/keys` | Create an API key and its rate-limit policy |
| `DELETE` | `/api/v1/keys/{id}` | Revoke an API key |

The key-management endpoints require
`Authorization: Bearer <ADMIN_API_TOKEN>`. Creating a key accepts a JSON body
with `name`, `limit`, `window`, and `burst`; `window` uses Go duration syntax
such as `1s`, `1m`, or `1h`. The successful response includes the key's
plaintext `api_key`, which must be saved at creation time.

## Repository layout

```text
cmd/
  gateway/       Gateway service entry point
  admin/         API-key management service entry point
internal/
  adminhttp/     Protected key-management HTTP handlers
  apikey/        Key issuance, authentication, and revocation
  config/        Environment-based configuration and validation
  gateway/       Gateway router, handlers, and server lifecycle
  middleware/    Request logging, API-key authentication, rate limiting
  metrics/       Prometheus-compatible request, latency, and Redis metrics
  postgres/      PostgreSQL pool, key storage, embedded migrations
  proxy/         Upstream URL validation and reverse-proxy routing
  ratelimit/     Fixed-window, sliding-window, and token-bucket algorithms
  redis/         Redis client, health checks, and key helpers
frontend/        React, TypeScript, and Vite dashboard
deployments/     Dockerfile and Docker Compose services
  prometheus/     Prometheus scrape configuration
  grafana/        Provisioned datasource and dashboard
tests/           Cross-package integration tests
docs/            Project coding conventions
```

## Requirements

- Docker with the Docker Compose v2 plugin for the containerized setup
- Node.js `20.19+` or `22.12+` and npm to run or build the dashboard
- Go `1.27.4` to build or test the Go services outside Docker
- GNU Make to use the repository's `make` shortcuts

## Local setup

Commands below are run from the repository root.

### 1. Configure environment variables

Create `.env` from the example if you do not already have one:

```powershell
if (-not (Test-Path .env)) { Copy-Item .env.example .env }
```

On macOS or Linux, use `cp .env.example .env`. Edit `.env` and set a distinct
random value for each of the following secrets. For example, generate a
64-character hexadecimal value with `openssl rand -hex 32`, then run the
command again for each secret:

```dotenv
POSTGRES_PASSWORD=<your-postgres-password>
ADMIN_API_TOKEN=<your-admin-token>
API_KEY_HASH_SECRET=<your-api-key-hash-secret>
GRAFANA_ADMIN_PASSWORD=<your-grafana-password>
```

Set the connection strings to use the same password and database credentials:

```dotenv
POSTGRES_DSN=postgres://gatekeeper:<your-postgres-password>@localhost:5432/gatekeeper?sslmode=disable
DOCKER_POSTGRES_DSN=postgres://gatekeeper:<your-postgres-password>@postgres:5432/gatekeeper?sslmode=disable
```

Replace each placeholder with the actual value; do not include the angle
brackets. The first DSN is for tools running on the host. The second uses the
Compose service name `postgres` and is used by containers. Hexadecimal
passwords avoid URL-escaping characters in these DSNs.

Enable API-key authentication for the gateway:

```dotenv
API_KEY_AUTH_ENABLED=true
```

`ADMIN_API_TOKEN` and `API_KEY_HASH_SECRET` must each be at least 32 bytes.
Keep the hash secret stable: changing it makes previously issued keys fail
authentication. `.env` is ignored by Git; do not commit or share its contents.

### 2. Start the backend

The Compose file starts Redis and PostgreSQL, builds both Go services, and
starts two gateway instances plus the admin API. Add the `observability`
profile to start Prometheus and Grafana with the provisioned dashboard:

```powershell
docker compose -f deployments/docker-compose.yml --profile cluster --profile management --profile observability up -d --build
```

The first build may take a little while as Docker downloads the Go and service
images. Check container status with:

```powershell
docker compose -f deployments/docker-compose.yml ps
```

Inspect service logs with:

```powershell
docker compose -f deployments/docker-compose.yml logs -f gateway-1 gateway-2 admin
```

Wait for the services to report healthy, then check their public health routes:

```powershell
Invoke-RestMethod http://localhost:8080/health
Invoke-RestMethod http://localhost:8081/health
```

The default published ports are gateway `8080`, second gateway `8082`, admin
API `8081`, Redis `6379`, PostgreSQL `5432`, Prometheus `9090`, and Grafana
`3000`. Compose binds the admin API, PostgreSQL, Prometheus, and Grafana ports
to host loopback. The Grafana login uses `GRAFANA_ADMIN_USER` and
`GRAFANA_ADMIN_PASSWORD` from `.env`.

### 3. Start the dashboard

Start the frontend Vite server from the repository root:

```powershell
Set-Location frontend
npm ci
npm run dev
```

Open the local URL printed by Vite, usually `http://localhost:5173`. The Vite
development server proxies `/admin` to port `8081` and `/gateway` to port
`8080`; the Analytics page polls `/gateway/metrics`. On the login screen, enter the exact `ADMIN_API_TOKEN` value from
`.env`. The token is held in the current browser tab's session storage.

The dashboard's live Analytics page reads the current cumulative counters from
the gateway. The chart is built from successive 10-second samples, while
Prometheus retains the full time series for Grafana. For historical queries,
open Grafana at `http://localhost:3000`; the `Gatekeeper overview` dashboard is
provisioned automatically.

### 4. Create and use an API key

Create a key from **API keys** in the dashboard, or send a request to the admin
API. In PowerShell, this example prompts for the admin token and creates a key:

```powershell
$adminToken = Read-Host "ADMIN_API_TOKEN"
$body = @{
  name = "example-service"
  limit = 60
  window = "1m"
  burst = 10
} | ConvertTo-Json

$created = Invoke-RestMethod `
  -Method Post `
  -Uri http://localhost:8081/api/v1/keys `
  -Headers @{ Authorization = "Bearer $adminToken" } `
  -ContentType "application/json" `
  -Body $body

$created
```

Save `$created.api_key` securely; the secret is not returned again. Verify the
gateway's built-in test route with that key:

```powershell
Invoke-RestMethod `
  -Uri http://localhost:8080/api/v1/test `
  -Headers @{ "X-API-Key" = $created.api_key }
```

Revoke the key from the dashboard or call the admin API with its ID:

```powershell
Invoke-RestMethod `
  -Method Delete `
  -Uri "http://localhost:8081/api/v1/keys/$($created.id)" `
  -Headers @{ Authorization = "Bearer $adminToken" }
```

The gateway validates a key against PostgreSQL on authenticated requests, so a
revoked key is rejected on subsequent requests.

## Gateway configuration

Runtime settings are loaded from environment variables. The defaults and
validation rules are documented in [.env.example](./.env.example).

### Upstream routing

- `UPSTREAM_URL` sets a default upstream URL, for example
  `http://localhost:9000`.
- `UPSTREAM_ROUTES` configures comma-separated path-prefix mappings, for
  example `/api/v1/users=http://users:8080,/api/v1/orders=http://orders:8080`.
- The longest matching prefix is selected. If no prefix matches, the default
  upstream is used when configured.
- URLs must use `http` or `https`. When running the gateway in Docker,
  upstream addresses must be reachable from the container.

### Rate limiting

- `RATE_LIMIT_ENABLED` enables or disables rate-limit middleware.
- `RATE_LIMIT_ALGORITHM` accepts `fixed_window`, `sliding_window`, or
  `token_bucket`.
- `RATE_LIMIT_DEFAULT_RPS`, `RATE_LIMIT_DEFAULT_WINDOW`, and
  `RATE_LIMIT_DEFAULT_BURST` set the default policy. The limit applies over
  the configured window; burst is the token-bucket capacity.
- `RATE_LIMIT_USER_POLICIES` accepts comma-separated overrides in
  `subject=limit:window[:burst]` format.
- `RATE_LIMIT_FAIL_OPEN` controls behavior when Redis cannot evaluate a
  request.

### API-key authentication and storage

- `API_KEY_AUTH_ENABLED` enables gateway API-key checks.
- `ADMIN_API_TOKEN` protects key-creation and revocation routes.
- `API_KEY_HASH_SECRET` is the server-side HMAC key used to store and verify
  API-key digests.
- `POSTGRES_DSN` is the PostgreSQL connection string used by local Go
  processes. Compose services use `DOCKER_POSTGRES_DSN`.

The admin service requires PostgreSQL, an API-key hash secret, and an admin
token. It applies embedded schema migrations at startup. When gateway
authentication is enabled, the gateway also connects to PostgreSQL and applies
the migrations.

### Redis and timeouts

`REDIS_ADDR`, `REDIS_PASSWORD`, `REDIS_DB`, and the `REDIS_*TIMEOUT` and
`REDIS_*POOL*` settings control the Redis connection. Gateway timeout settings
include `GATEWAY_READ_TIMEOUT`, `GATEWAY_WRITE_TIMEOUT`,
`GATEWAY_IDLE_TIMEOUT`, `GATEWAY_SHUTDOWN_TIMEOUT`, and
`GATEWAY_UPSTREAM_TIMEOUT`.

### Observability

- `/metrics` is a public scrape endpoint so Prometheus can collect it even when
  API-key authentication is enabled. It deliberately uses route templates and
  never records raw URLs or API-key identities, preventing unbounded label
  cardinality and secret leakage.
- `gatekeeper_gateway_requests_total` is labeled by `instance_id`, method,
  route, and status code.
- `gatekeeper_gateway_request_duration_seconds` is a Prometheus histogram
  labeled by `instance_id`, method, and route.
- `gatekeeper_redis_health` is `1` for the latest successful Redis probe and
  `0` after a failed probe. The gateway probes Redis at startup and every 15
  seconds; `/health` also refreshes the same gauge.
- Prometheus scrapes both Compose gateway instances every 10 seconds using
  [deployments/prometheus/prometheus.yml](./deployments/prometheus/prometheus.yml).
  Grafana is provisioned from
  [deployments/grafana/dashboards/gatekeeper-overview.json](./deployments/grafana/dashboards/gatekeeper-overview.json).

## Building and tests

With Go installed, build the Go binaries using:

```bash
make build
```

Run static analysis with:

```bash
make vet
```

The Go test suite uses the race detector:

```bash
make test
```

Redis-backed integration tests require Redis at `localhost:6379` by default.
Set `REDIS_ADDR` to use another address. PostgreSQL integration tests use
`POSTGRES_DSN` when it is configured. The `make redis-up` target starts Redis
using the Compose file.

Build the dashboard for production with:

```bash
cd frontend
npm ci
npm run build
```

The build output is written to `frontend/dist`.

## Phase 9 load testing

The reproducible Docker-based k6 suite is documented in
[PHASE_9_LOAD_TESTING.md](./PHASE_9_LOAD_TESTING.md). It includes throughput
and atomicity tests, creates all test keys through the admin API, supports all
three rate-limiting algorithms and one-versus-two gateway targets, and writes
each run to a timestamped JSON file under `loadtest/results/`. Run it with
`loadtest/run.ps1` on PowerShell or `bash loadtest/run.sh` on WSL/Linux; k6 is
provided by the Compose `loadtest` profile.

To verify metrics manually after the gateway is running:

```powershell
Invoke-WebRequest http://localhost:8080/metrics | Select-Object -ExpandProperty Content
Invoke-RestMethod http://localhost:9090/api/v1/targets
Start-Process http://localhost:3000
```

Generate traffic and confirm that `gatekeeper_gateway_requests_total` increases,
the `status_code="200"` and `status_code="429"` series appear as applicable,
latency `_bucket`, `_sum`, and `_count` samples are present, and
`gatekeeper_redis_health` is `1`.

## Stopping services

Stop the Compose services while preserving their named data volumes:

```powershell
docker compose -f deployments/docker-compose.yml --profile cluster --profile management --profile observability down
```

## Development conventions

See [docs/CODING_CONVENTIONS.md](./docs/CODING_CONVENTIONS.md) for Go style,
project layout, error handling, testing, and Git workflow conventions.

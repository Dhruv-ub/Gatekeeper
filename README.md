# Gatekeeper

Distributed API Gateway & Rate Limiting Platform.

## Project Structure

```text
gatekeeper/
├── cmd/
│   ├── gateway/    # API gateway entrypoint
│   └── admin/      # Admin control-plane entrypoint
├── internal/       # Private application and domain packages
├── frontend/       # Admin dashboard web UI
├── tests/          # Integration and end-to-end tests
├── deployments/    # Container and orchestration manifests
├── docs/           # Architecture and engineering docs
├── scripts/        # Development and automation scripts
├── go.mod
├── Makefile
└── README.md
```

## Prerequisites

- **Go** (1.27+ in WSL2)
- **Docker** & **Docker Compose** (WSL2)
- **Git**

## Getting Started

1. Copy the example environment file:

   ```bash
   cp .env.example .env
   ```

2. Verify Go and module configuration inside WSL2:

   ```bash
   go version
   make help
   ```

## Dashboard

Start PostgreSQL, the admin service, and the gateway using the Docker Compose
instructions below. Then run the dashboard in a separate terminal:

```bash
cd frontend
npm install
npm run dev
```

Open the local URL printed by Vite and connect with `ADMIN_API_TOKEN`. The
development server proxies `/admin` to `localhost:8081` and `/gateway` to
`localhost:8080`. For another deployment, set `VITE_ADMIN_API_URL` and
`VITE_GATEWAY_API_URL` to the corresponding API base URLs before building.
The admin token is kept in the current browser tab's session storage. The Go
services do not currently configure CORS, so production deployments should
serve the dashboard and APIs behind a same-origin reverse proxy.

The current admin API creates and revokes keys but does not list them, so the
dashboard inventory only includes keys created in that browser. Per-key rate
limits are set when a key is created; global defaults are read-only in the UI.
Request analytics require a metrics endpoint, which the current gateway does
not expose, so the dashboard shows an explicit unavailable state rather than
sample data.

## API Keys

The admin service creates and revokes API keys. Generated keys contain 256 bits
of randomness; PostgreSQL stores only an HMAC-SHA-256 digest using
`API_KEY_HASH_SECRET`. Keep that secret stable and separate from
`ADMIN_API_TOKEN`: rotating the hash secret invalidates all existing API keys.
The plaintext key is returned only by the create response.

API-key authentication is opt-in for the gateway. Set
`API_KEY_AUTH_ENABLED=true` to require an `X-API-Key` on every gateway route
except `/health`. The gateway requires `POSTGRES_DSN` and a hash secret of at
least 32 bytes when enabled. Authenticated requests are rate-limited by key ID
using the key's stored `limit`, `window`, and `burst`; caller-provided
`X-User-ID` values are ignored and removed before proxying. Revocation is
checked against PostgreSQL on each request.

For a local Docker Compose setup, generate distinct URL-safe random values and
put them in `.env`. Also set `POSTGRES_PASSWORD`, a host DSN in `POSTGRES_DSN`,
and a container-network DSN in `DOCKER_POSTGRES_DSN` (use host `postgres` in
the latter). For example, `openssl rand -hex 32` produces a suitable value.
With the default database/user names, the DSNs should be
`postgres://gatekeeper:<POSTGRES_PASSWORD>@localhost:5432/gatekeeper?sslmode=disable`
and
`postgres://gatekeeper:<POSTGRES_PASSWORD>@postgres:5432/gatekeeper?sslmode=disable`,
respectively.
Then set `API_KEY_AUTH_ENABLED=true` and start PostgreSQL, the gateway cluster,
and the admin service:

```bash
docker compose -f deployments/docker-compose.yml --profile cluster --profile management up -d --build
```

Create a key; save the returned `api_key` because it cannot be retrieved later:

```bash
curl -X POST http://localhost:8081/api/v1/keys \
  -H "Authorization: Bearer $ADMIN_API_TOKEN" \
  -H "Content-Type: application/json" \
  -d '{"name":"example","limit":60,"window":"1m","burst":10}'
```

Send requests through the gateway with `X-API-Key: <api_key>`, for example:

```bash
curl http://localhost:8080/api/v1/test -H "X-API-Key: <api_key>"
```

Revoke a key with `DELETE http://localhost:8081/api/v1/keys/<id>` and the same
admin bearer token. The management endpoints are protected and the admin service refuses to
start with a missing or shorter-than-32-byte token. Compose requires an
explicit PostgreSQL password and binds PostgreSQL and the admin port to host
loopback. Production deployments should use strong database credentials, keep
the admin service private, and use TLS when accessing it across a network.

## Coding Conventions

See [docs/CODING_CONVENTIONS.md](docs/CODING_CONVENTIONS.md) for Go style, package layout, error handling, testing, and Git commit guidelines.

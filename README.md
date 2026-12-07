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

## Coding Conventions

See [docs/CODING_CONVENTIONS.md](docs/CODING_CONVENTIONS.md) for Go style, package layout, error handling, testing, and Git commit guidelines.

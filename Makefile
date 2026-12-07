.PHONY: help fmt vet test build tidy clean redis-up redis-down cluster-up cluster-down

BIN_DIR := bin
COMPOSE_FILE := deployments/docker-compose.yml

help:
	@echo "Gatekeeper Makefile targets:"
	@echo "  fmt          - Format Go source files"
	@echo "  vet          - Run go vet across packages"
	@echo "  test         - Run tests with the race detector"
	@echo "  build        - Build gateway and admin binaries"
	@echo "  tidy         - Run go mod tidy"
	@echo "  clean        - Remove build artifacts"
	@echo "  redis-up     - Start Redis container via Docker Compose"
	@echo "  redis-down   - Stop Redis container via Docker Compose"
	@echo "  cluster-up   - Start Redis and multiple gateway instances"
	@echo "  cluster-down - Stop Redis and gateway cluster"

fmt:
	gofmt -w .

vet:
	go vet ./...

test:
	go test -race ./...

build:
	@mkdir -p $(BIN_DIR)
	go build -o $(BIN_DIR)/gateway ./cmd/gateway
	go build -o $(BIN_DIR)/admin ./cmd/admin

tidy:
	go mod tidy

clean:
	rm -rf $(BIN_DIR) coverage.out coverage.html

redis-up:
	docker compose -f $(COMPOSE_FILE) up -d

redis-down:
	docker compose -f $(COMPOSE_FILE) down

cluster-up:
	docker compose -f $(COMPOSE_FILE) --profile cluster up -d --build

cluster-down:
	docker compose -f $(COMPOSE_FILE) --profile cluster down

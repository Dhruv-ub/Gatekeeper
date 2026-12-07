.PHONY: help fmt vet test build tidy clean

BIN_DIR := bin

help:
	@echo "Gatekeeper Makefile targets:"
	@echo "  fmt    - Format Go source files"
	@echo "  vet    - Run go vet across packages"
	@echo "  test   - Run tests with the race detector"
	@echo "  build  - Build gateway and admin binaries"
	@echo "  tidy   - Run go mod tidy"
	@echo "  clean  - Remove build artifacts"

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

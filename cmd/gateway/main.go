// Command gateway runs the Gatekeeper HTTP API gateway server.
package main

import (
	"context"
	"fmt"
	"log/slog"
	"os"
	"os/signal"
	"syscall"

	"github.com/Dhruv-ub/gatekeeper/internal/config"
	"github.com/Dhruv-ub/gatekeeper/internal/gateway"
)

func main() {
	if err := run(); err != nil {
		fmt.Fprintf(os.Stderr, "gatekeeper gateway error: %v\n", err)
		os.Exit(1)
	}
}

func run() error {
	cfg, err := config.Load()
	if err != nil {
		return fmt.Errorf("load config: %w", err)
	}

	logger := slog.New(slog.NewJSONHandler(os.Stdout, &slog.HandlerOptions{
		Level: cfg.LogLevel,
	}))

	router, err := gateway.NewRouter(cfg, logger)
	if err != nil {
		return fmt.Errorf("init router: %w", err)
	}
	srv := gateway.NewHTTPServer(cfg, router)

	ctx, stop := signal.NotifyContext(context.Background(), syscall.SIGINT, syscall.SIGTERM)
	defer stop()

	return gateway.Run(ctx, srv, cfg.GatewayShutdownTimeout, logger)
}

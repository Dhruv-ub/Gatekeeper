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
	"github.com/Dhruv-ub/gatekeeper/internal/redis"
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

	redisClient, err := redis.NewClient(cfg)
	if err != nil {
		return fmt.Errorf("init redis client: %w", err)
	}
	defer func() {
		if closeErr := redisClient.Close(); closeErr != nil {
			logger.Error("failed to close redis client", slog.Any("error", closeErr))
		}
	}()

	pingCtx, cancelPing := context.WithTimeout(context.Background(), cfg.RedisDialTimeout)
	if err := redisClient.HealthCheck(pingCtx); err != nil {
		logger.Warn("redis unavailable on startup", slog.String("addr", cfg.RedisAddr), slog.Any("error", err))
	} else {
		logger.Info("connected to redis", slog.String("addr", cfg.RedisAddr))
	}
	cancelPing()

	router, err := gateway.NewRouter(cfg, logger, redisClient)
	if err != nil {
		return fmt.Errorf("init router: %w", err)
	}
	srv := gateway.NewHTTPServer(cfg, router)

	ctx, stop := signal.NotifyContext(context.Background(), syscall.SIGINT, syscall.SIGTERM)
	defer stop()

	return gateway.Run(ctx, srv, cfg.GatewayShutdownTimeout, logger)
}

// Command admin runs the Gatekeeper API-key management service.
package main

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"net"
	"net/http"
	"os"
	"os/signal"
	"strconv"
	"syscall"
	"time"

	"github.com/Dhruv-ub/gatekeeper/internal/adminhttp"
	"github.com/Dhruv-ub/gatekeeper/internal/apikey"
	"github.com/Dhruv-ub/gatekeeper/internal/config"
	"github.com/Dhruv-ub/gatekeeper/internal/postgres"
)

func main() {
	if err := run(); err != nil {
		fmt.Fprintf(os.Stderr, "gatekeeper admin error: %v\n", err)
		os.Exit(1)
	}
}

func run() error {
	cfg, err := config.Load()
	if err != nil {
		return fmt.Errorf("load config: %w", err)
	}
	if cfg.PostgresDSN == "" {
		return fmt.Errorf("POSTGRES_DSN is required")
	}
	if len(cfg.APIKeyHashSecret) < 32 {
		return fmt.Errorf("API_KEY_HASH_SECRET must be at least 32 bytes")
	}
	if len(cfg.AdminAPIToken) < 32 {
		return fmt.Errorf("ADMIN_API_TOKEN must be at least 32 bytes")
	}

	logger := slog.New(slog.NewJSONHandler(os.Stdout, &slog.HandlerOptions{
		Level: cfg.LogLevel,
	}))
	dbCtx, cancelDB := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancelDB()
	postgresPool, err := postgres.Open(dbCtx, cfg.PostgresDSN)
	if err != nil {
		return fmt.Errorf("init PostgreSQL: %w", err)
	}
	defer postgresPool.Close()
	if err := postgresPool.Migrate(dbCtx); err != nil {
		return fmt.Errorf("migrate PostgreSQL: %w", err)
	}

	keyService, err := apikey.NewService(postgresPool, []byte(cfg.APIKeyHashSecret))
	if err != nil {
		return fmt.Errorf("init API key service: %w", err)
	}
	handler, err := adminhttp.NewHandler(keyService, cfg.AdminAPIToken, logger)
	if err != nil {
		return fmt.Errorf("init admin API: %w", err)
	}

	srv := &http.Server{
		Addr:              net.JoinHostPort(cfg.AdminHost, strconv.Itoa(cfg.AdminPort)),
		Handler:           handler,
		ReadHeaderTimeout: cfg.GatewayReadTimeout,
		ReadTimeout:       cfg.GatewayReadTimeout,
		WriteTimeout:      cfg.GatewayWriteTimeout,
		IdleTimeout:       cfg.GatewayIdleTimeout,
	}
	ctx, stop := signal.NotifyContext(context.Background(), syscall.SIGINT, syscall.SIGTERM)
	defer stop()

	errCh := make(chan error, 1)
	go func() {
		logger.Info("starting admin API", slog.String("addr", srv.Addr))
		if err := srv.ListenAndServe(); err != nil && !errors.Is(err, http.ErrServerClosed) {
			errCh <- fmt.Errorf("listen and serve admin API: %w", err)
			return
		}
		errCh <- nil
	}()

	select {
	case err := <-errCh:
		return err
	case <-ctx.Done():
		shutdownCtx, cancel := context.WithTimeout(context.Background(), cfg.GatewayShutdownTimeout)
		defer cancel()
		if err := srv.Shutdown(shutdownCtx); err != nil {
			return fmt.Errorf("graceful admin API shutdown: %w", err)
		}
		return <-errCh
	}
}

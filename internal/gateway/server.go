// Package gateway implements the HTTP router, handlers, and server lifecycle for Gatekeeper.
package gateway

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"net/http"
	"time"

	"github.com/go-chi/chi/v5"
	chimiddleware "github.com/go-chi/chi/v5/middleware"

	"github.com/Dhruv-ub/gatekeeper/internal/config"
	"github.com/Dhruv-ub/gatekeeper/internal/middleware"
	"github.com/Dhruv-ub/gatekeeper/internal/proxy"
)

const serviceName = "gatekeeper-gateway"

// HealthChecker verifies external dependency readiness (such as Redis).
type HealthChecker interface {
	HealthCheck(ctx context.Context) error
}

// NewRouter builds the Chi router with middleware, built-in endpoints, and optional reverse proxy routing.
func NewRouter(cfg config.Config, logger *slog.Logger, redisHealth HealthChecker) (http.Handler, error) {
	if logger == nil {
		logger = slog.Default()
	}

	proxyRouter, err := proxy.NewRouter(cfg.UpstreamRoutes, cfg.UpstreamURL, cfg.GatewayUpstreamTimeout, logger)
	if err != nil {
		return nil, fmt.Errorf("configure upstream proxy router: %w", err)
	}

	startedAt := time.Now().UTC()

	r := chi.NewRouter()
	r.Use(chimiddleware.RequestID)
	r.Use(chimiddleware.RealIP)
	r.Use(middleware.RequestLogger(logger))
	r.Use(chimiddleware.Recoverer)

	r.Get("/health", handleHealth(redisHealth, logger))
	r.Route("/api/v1", func(r chi.Router) {
		r.Get("/status", handleStatus(cfg.Env, startedAt, logger))
		r.Get("/test", handleTest(logger))
	})

	if proxyRouter.HasRoutes() {
		r.NotFound(proxyRouter.ServeHTTP)
	}

	return r, nil
}

// NewHTTPServer constructs an http.Server configured with timeouts from cfg.
func NewHTTPServer(cfg config.Config, handler http.Handler) *http.Server {
	return &http.Server{
		Addr:              cfg.Addr(),
		Handler:           handler,
		ReadTimeout:       cfg.GatewayReadTimeout,
		ReadHeaderTimeout: cfg.GatewayReadTimeout,
		WriteTimeout:      cfg.GatewayWriteTimeout,
		IdleTimeout:       cfg.GatewayIdleTimeout,
	}
}

// Run starts srv and performs a graceful shutdown when ctx is cancelled.
func Run(ctx context.Context, srv *http.Server, shutdownTimeout time.Duration, logger *slog.Logger) error {
	if logger == nil {
		logger = slog.Default()
	}

	errCh := make(chan error, 1)
	go func() {
		logger.Info("starting HTTP gateway", slog.String("addr", srv.Addr))
		if err := srv.ListenAndServe(); err != nil && !errors.Is(err, http.ErrServerClosed) {
			errCh <- fmt.Errorf("listen and serve: %w", err)
			return
		}
		errCh <- nil
	}()

	select {
	case err := <-errCh:
		return err
	case <-ctx.Done():
		logger.Info("shutdown signal received, draining connections")
		shutdownCtx, cancel := context.WithTimeout(context.Background(), shutdownTimeout)
		defer cancel()

		if err := srv.Shutdown(shutdownCtx); err != nil {
			return fmt.Errorf("graceful shutdown: %w", err)
		}
		if err := <-errCh; err != nil {
			return err
		}
		logger.Info("HTTP gateway stopped cleanly")
		return nil
	}
}

func handleHealth(redisHealth HealthChecker, logger *slog.Logger) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		payload := map[string]any{
			"status":    "ok",
			"service":   serviceName,
			"timestamp": time.Now().UTC().Format(time.RFC3339),
		}
		statusCode := http.StatusOK

		if redisHealth != nil {
			if err := redisHealth.HealthCheck(r.Context()); err != nil {
				logger.Error("redis health check failed", slog.Any("error", err))
				statusCode = http.StatusServiceUnavailable
				payload["status"] = "degraded"
				payload["checks"] = map[string]string{"redis": "unavailable"}
			} else {
				payload["checks"] = map[string]string{"redis": "ok"}
			}
		}

		writeJSON(w, statusCode, payload, logger)
	}
}

func handleStatus(env string, startedAt time.Time, logger *slog.Logger) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		writeJSON(w, http.StatusOK, map[string]any{
			"status":  "running",
			"service": serviceName,
			"version": "v1",
			"env":     env,
			"uptime":  time.Since(startedAt).Round(time.Millisecond).String(),
		}, logger)
	}
}

func handleTest(logger *slog.Logger) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		writeJSON(w, http.StatusOK, map[string]any{
			"message": "gatekeeper gateway is operational",
		}, logger)
	}
}

func writeJSON(w http.ResponseWriter, status int, payload any, logger *slog.Logger) {
	w.Header().Set("Content-Type", "application/json; charset=utf-8")
	w.WriteHeader(status)
	if err := json.NewEncoder(w).Encode(payload); err != nil {
		logger.Error("failed to encode JSON response", slog.Any("error", err))
	}
}

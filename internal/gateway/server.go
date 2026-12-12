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

	"github.com/Dhruv-ub/gatekeeper/internal/apikey"
	"github.com/Dhruv-ub/gatekeeper/internal/config"
	"github.com/Dhruv-ub/gatekeeper/internal/middleware"
	"github.com/Dhruv-ub/gatekeeper/internal/metrics"
	"github.com/Dhruv-ub/gatekeeper/internal/proxy"
	"github.com/Dhruv-ub/gatekeeper/internal/ratelimit"
)

const serviceName = "gatekeeper-gateway"

// HealthChecker verifies external dependency readiness (such as Redis).
type HealthChecker interface {
	HealthCheck(ctx context.Context) error
}

// Dependencies holds optional runtime dependencies wired into the gateway router.
type Dependencies struct {
	RedisHealth    HealthChecker
	PostgresHealth HealthChecker
	RateLimiter    ratelimit.PolicyLimiter
	KeyAuth        apikey.Authenticator
	Metrics        *metrics.Metrics
}

// NewRouter builds the Chi router with middleware, rate limiting, built-in endpoints, and proxy routing.
func NewRouter(cfg config.Config, logger *slog.Logger, deps Dependencies) (http.Handler, error) {
	if logger == nil {
		logger = slog.Default()
	}
	if cfg.APIKeyAuthEnabled && deps.KeyAuth == nil {
		return nil, fmt.Errorf("API key authentication is enabled but no authenticator is configured")
	}

	proxyRouter, err := proxy.NewRouter(cfg.UpstreamRoutes, cfg.UpstreamURL, cfg.GatewayUpstreamTimeout, logger, proxy.CircuitBreakerConfig{
		Enabled:            cfg.CircuitBreakerEnabled,
		FailureThreshold:   cfg.CircuitBreakerFailureThreshold,
		OpenTimeout:        cfg.CircuitBreakerOpenTimeout,
		HalfOpenMaxRequests: cfg.CircuitBreakerHalfOpenRequests,
	})
	if err != nil {
		return nil, fmt.Errorf("configure upstream proxy router: %w", err)
	}

	startedAt := time.Now().UTC()
	telemetry := deps.Metrics
	if telemetry == nil {
		telemetry = metrics.New(cfg.InstanceID)
	}

	r := chi.NewRouter()
	r.Use(chimiddleware.RequestID)
	r.Use(chimiddleware.RealIP)
	if cfg.InstanceID != "" {
		r.Use(instanceHeaderMiddleware(cfg.InstanceID))
	}
	r.Use(middleware.RequestLogger(logger, telemetry))
	r.Use(chimiddleware.Recoverer)
	if cfg.APIKeyAuthEnabled {
		r.Use(middleware.APIKeyAuth(deps.KeyAuth, logger))
	}

	rateLimitActive := cfg.RateLimitEnabled && deps.RateLimiter != nil
	if rateLimitActive {
		defaultPolicy := ratelimit.Policy{
			Limit:  cfg.RateLimitDefaultLimit,
			Window: cfg.RateLimitDefaultWindow,
			Burst:  cfg.RateLimitDefaultBurst,
		}
		userPolicies := make(map[string]ratelimit.Policy, len(cfg.RateLimitUserPolicies))
		for userID, p := range cfg.RateLimitUserPolicies {
			userPolicies[userID] = ratelimit.Policy{
				Limit:  p.Limit,
				Window: p.Window,
				Burst:  p.Burst,
			}
		}

		r.Use(middleware.RateLimit(middleware.RateLimitConfig{
			Limiter:       deps.RateLimiter,
			DefaultPolicy: defaultPolicy,
			UserPolicies:  userPolicies,
			FailurePolicy: cfg.RateLimitFailurePolicy,
			FailOpen:      cfg.RateLimitFailOpen,
			Logger:        logger,
		}))
	}

	r.Get("/health", handleHealth(cfg.InstanceID, deps.RedisHealth, deps.PostgresHealth, telemetry, logger))
	r.Get("/metrics", telemetry.Handler().ServeHTTP)
	r.Route("/api/v1", func(r chi.Router) {
		r.Get("/status", handleStatus(cfg, rateLimitActive, startedAt, logger))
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
			if closeErr := srv.Close(); closeErr != nil {
				return fmt.Errorf("graceful shutdown: %w; force close: %v", err, closeErr)
			}
			return fmt.Errorf("graceful shutdown: %w", err)
		}
		if err := <-errCh; err != nil {
			return err
		}
		logger.Info("HTTP gateway stopped cleanly")
		return nil
	}
}

func instanceHeaderMiddleware(instanceID string) func(http.Handler) http.Handler {
	return func(next http.Handler) http.Handler {
		return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			w.Header().Set("X-Gatekeeper-Instance", instanceID)
			next.ServeHTTP(w, r)
		})
	}
}

func handleHealth(instanceID string, redisHealth, postgresHealth HealthChecker, telemetry *metrics.Metrics, logger *slog.Logger) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		payload := map[string]any{
			"status":      "ok",
			"service":     serviceName,
			"instance_id": instanceID,
			"timestamp":   time.Now().UTC().Format(time.RFC3339),
		}
		statusCode := http.StatusOK
		checks := make(map[string]string)

		if redisHealth != nil {
			err := redisHealth.HealthCheck(r.Context())
			telemetry.ObserveRedisHealthCheck(err == nil)
			if err != nil {
				logger.Error("redis health check failed", slog.Any("error", err))
				statusCode = http.StatusServiceUnavailable
				payload["status"] = "degraded"
				checks["redis"] = "unavailable"
			} else {
				checks["redis"] = "ok"
			}
		}
		if postgresHealth != nil {
			if err := postgresHealth.HealthCheck(r.Context()); err != nil {
				logger.Error("PostgreSQL health check failed", slog.Any("error", err))
				statusCode = http.StatusServiceUnavailable
				payload["status"] = "degraded"
				checks["postgres"] = "unavailable"
			} else {
				checks["postgres"] = "ok"
			}
		}
		if len(checks) > 0 {
			payload["checks"] = checks
		}

		writeJSON(w, statusCode, payload, logger)
	}
}

func handleStatus(cfg config.Config, rateLimitActive bool, startedAt time.Time, logger *slog.Logger) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		writeJSON(w, http.StatusOK, map[string]any{
			"status":      "running",
			"service":     serviceName,
			"instance_id": cfg.InstanceID,
			"version":     "v1",
			"env":         cfg.Env,
			"uptime":      time.Since(startedAt).Round(time.Millisecond).String(),
			"rate_limiting": map[string]any{
				"enabled":        rateLimitActive,
				"algorithm":      cfg.RateLimitAlgorithm,
				"failure_policy": cfg.RateLimitFailurePolicy,
				"default_limit":  cfg.RateLimitDefaultLimit,
				"default_window": cfg.RateLimitDefaultWindow.String(),
				"default_burst":  cfg.RateLimitDefaultBurst,
			},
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

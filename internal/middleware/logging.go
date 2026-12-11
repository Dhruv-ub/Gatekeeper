// Package middleware provides HTTP middleware for the Gatekeeper gateway.
package middleware

import (
	"log/slog"
	"net/http"
	"strings"
	"time"

	"github.com/go-chi/chi/v5"
	chimiddleware "github.com/go-chi/chi/v5/middleware"

	"github.com/Dhruv-ub/gatekeeper/internal/metrics"
)

type responseRecorder struct {
	http.ResponseWriter
	status      int
	bytes       int
	wroteHeader bool
}

func (r *responseRecorder) WriteHeader(code int) {
	if r.wroteHeader {
		return
	}
	r.status = code
	r.wroteHeader = true
	r.ResponseWriter.WriteHeader(code)
}

func (r *responseRecorder) Write(p []byte) (int, error) {
	if !r.wroteHeader {
		r.WriteHeader(http.StatusOK)
	}
	n, err := r.ResponseWriter.Write(p)
	r.bytes += n
	return n, err
}

// Unwrap exposes the underlying ResponseWriter to http.ResponseController.
func (r *responseRecorder) Unwrap() http.ResponseWriter {
	return r.ResponseWriter
}

// RequestLogger logs each completed HTTP request with method, path, status, bytes, latency, and request ID.
func RequestLogger(logger *slog.Logger, telemetry ...*metrics.Metrics) func(http.Handler) http.Handler {
	if logger == nil {
		logger = slog.Default()
	}
	var requestMetrics *metrics.Metrics
	if len(telemetry) > 0 {
		requestMetrics = telemetry[0]
	}

	return func(next http.Handler) http.Handler {
		return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			start := time.Now()
			rec := &responseRecorder{
				ResponseWriter: w,
				status:         http.StatusOK,
			}

			next.ServeHTTP(rec, r)
			if requestMetrics != nil && r.URL.Path != "/metrics" {
				requestMetrics.ObserveRequest(r.Method, requestRoute(r), rec.status, time.Since(start))
			}

			latencyMS := float64(time.Since(start).Microseconds()) / 1000.0
			attrs := []slog.Attr{
				slog.String("method", r.Method),
				slog.String("path", r.URL.Path),
				slog.Int("status", rec.status),
				slog.Int("bytes", rec.bytes),
				slog.Float64("latency_ms", latencyMS),
				slog.String("remote_addr", r.RemoteAddr),
			}
			if reqID := chimiddleware.GetReqID(r.Context()); reqID != "" {
				attrs = append(attrs, slog.String("request_id", reqID))
			}

			level := slog.LevelInfo
			if rec.status >= http.StatusInternalServerError {
				level = slog.LevelError
			} else if rec.status >= http.StatusBadRequest {
				level = slog.LevelWarn
			}

			logger.LogAttrs(r.Context(), level, "http request", attrs...)
		})
	}
}

func requestRoute(r *http.Request) string {
	pattern := strings.TrimSpace(chi.RouteContext(r.Context()).RoutePattern())
	if pattern == "" {
		return "unmatched"
	}
	if pattern == "*" || strings.Contains(pattern, "/*") {
		return "proxy"
	}
	return pattern
}

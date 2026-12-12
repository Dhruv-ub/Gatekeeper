package middleware

import (
	"encoding/json"
	"fmt"
	"log/slog"
	"math"
	"net"
	"net/http"
	"strconv"
	"strings"

	chimiddleware "github.com/go-chi/chi/v5/middleware"

	"github.com/Dhruv-ub/gatekeeper/internal/ratelimit"
)

// RateLimitConfig configures the HTTP rate-limiting middleware.
type RateLimitConfig struct {
	Limiter       ratelimit.PolicyLimiter
	DefaultPolicy ratelimit.Policy
	UserPolicies  map[string]ratelimit.Policy
	FailurePolicy string
	FailOpen      bool
	SkipPaths     map[string]bool
	KeyExtractor  func(*http.Request) string
	Logger        *slog.Logger
}

// RateLimit enforces per-user or per-client rate limits and emits standard rate-limit headers.
func RateLimit(cfg RateLimitConfig) func(http.Handler) http.Handler {
	logger := cfg.Logger
	if logger == nil {
		logger = slog.Default()
	}

	skipPaths := cfg.SkipPaths
	if skipPaths == nil {
		skipPaths = map[string]bool{"/health": true, "/metrics": true}
	}

	extractKey := cfg.KeyExtractor
	if extractKey == nil {
		extractKey = DefaultSubjectExtractor
	}

	return func(next http.Handler) http.Handler {
		if cfg.Limiter == nil {
			return next
		}

		return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			if skipPaths[r.URL.Path] {
				next.ServeHTTP(w, r)
				return
			}

			subject := sanitizeSubject(extractKey(r))
			policy := cfg.DefaultPolicy
			if override, ok := cfg.UserPolicies[subject]; ok {
				policy = override
			}
			if principal, ok := principalFromContext(r.Context()); ok {
				subject = "api_" + principal.ID
				policy = principal.Policy
			}

			decision, err := cfg.Limiter.AllowDecision(r.Context(), subject, policy)
			if err != nil {
				logger.Error("rate limiter evaluation failed",
					slog.String("subject", subject),
					slog.String("algorithm", cfg.Limiter.Algorithm()),
					slog.String("request_id", chimiddleware.GetReqID(r.Context())),
					slog.Any("error", err),
				)
				if failurePolicy(cfg) == "fail_open" {
					w.Header().Set("X-RateLimit-Bypass", "redis-error")
					next.ServeHTTP(w, r)
					return
				}
				writeJSONError(w, http.StatusServiceUnavailable, map[string]any{
					"error":   "rate_limiter_unavailable",
					"message": "rate limiting service unavailable",
				}, logger)
				return
			}

			setRateLimitHeaders(w.Header(), decision)

			if !decision.Allowed {
				retrySec := int(math.Ceil(decision.RetryAfter.Seconds()))
				if retrySec < 1 {
					retrySec = 1
				}
				w.Header().Set("Retry-After", strconv.Itoa(retrySec))
				writeJSONError(w, http.StatusTooManyRequests, map[string]any{
					"error":               "rate_limit_exceeded",
					"message":             "rate limit exceeded",
					"retry_after_seconds": retrySec,
				}, logger)
				return
			}

			next.ServeHTTP(w, r)
		})
	}
}

func failurePolicy(cfg RateLimitConfig) string {
	switch cfg.FailurePolicy {
	case "fail_open", "fail_closed":
		return cfg.FailurePolicy
	case "":
		if cfg.FailOpen {
			return "fail_open"
		}
		return "fail_closed"
	default:
		return "fail_closed"
	}
}

// DefaultSubjectExtractor identifies authenticated keys before falling back to legacy subjects.
func DefaultSubjectExtractor(r *http.Request) string {
	if principal, ok := principalFromContext(r.Context()); ok {
		return "api_" + principal.ID
	}
	if userID := strings.TrimSpace(r.Header.Get("X-User-ID")); userID != "" {
		return userID
	}
	if apiKey := strings.TrimSpace(r.Header.Get("X-API-Key")); apiKey != "" {
		return "api_key_" + apiKey
	}
	host, _, err := net.SplitHostPort(strings.TrimSpace(r.RemoteAddr))
	if err == nil && host != "" {
		return "ip_" + host
	}
	if addr := strings.TrimSpace(r.RemoteAddr); addr != "" {
		return "ip_" + addr
	}
	return "anonymous"
}

func setRateLimitHeaders(h http.Header, d ratelimit.Decision) {
	h.Set("X-RateLimit-Limit", strconv.Itoa(d.Limit))
	h.Set("X-RateLimit-Remaining", strconv.Itoa(d.Remaining))
	h.Set("X-RateLimit-Reset", strconv.FormatInt(d.ResetAt.Unix(), 10))
	h.Set("X-RateLimit-Policy", fmt.Sprintf("%s; limit=%d; window=%s", d.Algorithm, d.Limit, d.Policy.Window))
}

func sanitizeSubject(raw string) string {
	trimmed := strings.TrimSpace(raw)
	if trimmed == "" {
		return "anonymous"
	}
	var b strings.Builder
	b.Grow(len(trimmed))
	for i := 0; i < len(trimmed); i++ {
		c := trimmed[i]
		isSafe := (c >= 'a' && c <= 'z') || (c >= 'A' && c <= 'Z') || (c >= '0' && c <= '9') || c == '_' || c == '-' || c == '.'
		if isSafe {
			b.WriteByte(c)
		} else {
			b.WriteByte('_')
		}
	}
	res := b.String()
	if len(res) > 128 {
		res = res[:128]
	}
	return res
}

func writeJSONError(w http.ResponseWriter, status int, payload map[string]any, logger *slog.Logger) {
	w.Header().Set("Content-Type", "application/json; charset=utf-8")
	w.WriteHeader(status)
	if err := json.NewEncoder(w).Encode(payload); err != nil {
		logger.Error("failed to encode rate limit error response", slog.Any("error", err))
	}
}

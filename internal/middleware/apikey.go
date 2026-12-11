package middleware

import (
	"context"
	"encoding/json"
	"errors"
	"log/slog"
	"net/http"
	"strings"

	"github.com/Dhruv-ub/gatekeeper/internal/apikey"
)

type principalContextKey struct{}

// APIKeyAuth verifies X-API-Key and installs its trusted identity on the request context.
func APIKeyAuth(authenticator apikey.Authenticator, logger *slog.Logger) func(http.Handler) http.Handler {
	if logger == nil {
		logger = slog.Default()
	}

	return func(next http.Handler) http.Handler {
		return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			if r.URL.Path == "/health" || r.URL.Path == "/metrics" {
				next.ServeHTTP(w, r)
				return
			}
			if authenticator == nil {
				http.Error(w, "authentication service unavailable", http.StatusServiceUnavailable)
				return
			}

			token := strings.TrimSpace(r.Header.Get("X-API-Key"))
			if token == "" {
				writeAuthError(w, http.StatusUnauthorized)
				return
			}

			principal, err := authenticator.Authenticate(r.Context(), token)
			if errors.Is(err, apikey.ErrInvalidKey) {
				writeAuthError(w, http.StatusUnauthorized)
				return
			}
			if err != nil {
				logger.Error("API key authentication failed", slog.Any("error", err))
				writeAuthError(w, http.StatusServiceUnavailable)
				return
			}

			r = r.Clone(context.WithValue(r.Context(), principalContextKey{}, principal))
			r.Header.Del("X-API-Key")
			r.Header.Del("X-User-ID")
			next.ServeHTTP(w, r)
		})
	}
}

func principalFromContext(ctx context.Context) (apikey.Principal, bool) {
	principal, ok := ctx.Value(principalContextKey{}).(apikey.Principal)
	return principal, ok
}

func writeAuthError(w http.ResponseWriter, status int) {
	w.Header().Set("WWW-Authenticate", `ApiKey realm="gatekeeper"`)
	w.Header().Set("Content-Type", "application/json; charset=utf-8")
	w.WriteHeader(status)
	payload := map[string]string{"error": "unauthorized", "message": "API key is missing or invalid"}
	if status == http.StatusServiceUnavailable {
		payload = map[string]string{"error": "authentication_unavailable", "message": "authentication service unavailable"}
	}
	if err := json.NewEncoder(w).Encode(payload); err != nil {
		slog.Error("failed to encode authentication error response", slog.Any("error", err))
	}
}

// Package adminhttp exposes authenticated API-key management endpoints.
package adminhttp

import (
	"crypto/subtle"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"net/http"
	"strings"
	"time"

	"github.com/go-chi/chi/v5"

	"github.com/Dhruv-ub/gatekeeper/internal/apikey"
	"github.com/Dhruv-ub/gatekeeper/internal/ratelimit"
)

const maxAdminBody = 8 << 10

// NewHandler constructs the admin API, rejecting weak or missing admin credentials.
func NewHandler(service *apikey.Service, adminToken string, logger *slog.Logger) (http.Handler, error) {
	if service == nil {
		return nil, fmt.Errorf("API key service cannot be nil")
	}
	if len(adminToken) < 32 {
		return nil, fmt.Errorf("ADMIN_API_TOKEN must be at least 32 bytes")
	}
	if logger == nil {
		logger = slog.Default()
	}

	r := chi.NewRouter()
	r.Get("/health", func(w http.ResponseWriter, _ *http.Request) {
		writeJSON(w, http.StatusOK, map[string]string{"status": "ok"})
	})
	r.Group(func(r chi.Router) {
		r.Use(adminAuth(adminToken))
		r.Post("/api/v1/keys", createKey(service, logger))
		r.Delete("/api/v1/keys/{id}", revokeKey(service, logger))
	})
	return r, nil
}

func adminAuth(token string) func(http.Handler) http.Handler {
	expected := []byte(token)
	return func(next http.Handler) http.Handler {
		return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			scheme, presented, ok := strings.Cut(r.Header.Get("Authorization"), " ")
			if !ok || scheme != "Bearer" || subtle.ConstantTimeCompare([]byte(presented), expected) != 1 {
				w.Header().Set("WWW-Authenticate", `Bearer realm="gatekeeper-admin"`)
				writeJSON(w, http.StatusUnauthorized, map[string]string{"error": "unauthorized"})
				return
			}
			next.ServeHTTP(w, r)
		})
	}
}

type createKeyRequest struct {
	Name   string `json:"name"`
	Limit  int    `json:"limit"`
	Window string `json:"window"`
	Burst  int    `json:"burst"`
}

func createKey(service *apikey.Service, logger *slog.Logger) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		var input createKeyRequest
		if err := decodeJSON(w, r, &input); err != nil {
			writeJSON(w, http.StatusBadRequest, map[string]string{"error": "invalid_request", "message": err.Error()})
			return
		}
		window, err := time.ParseDuration(input.Window)
		if err != nil {
			writeJSON(w, http.StatusBadRequest, map[string]string{"error": "invalid_request", "message": "window must be a valid duration"})
			return
		}

		issued, err := service.Create(r.Context(), input.Name, ratelimit.Policy{
			Limit:  input.Limit,
			Window: window,
			Burst:  input.Burst,
		})
		if err != nil {
			if errors.Is(err, apikey.ErrInvalidInput) {
				writeJSON(w, http.StatusBadRequest, map[string]string{"error": "invalid_request", "message": err.Error()})
				return
			}
			logger.Error("failed to create API key", slog.Any("error", err))
			writeJSON(w, http.StatusInternalServerError, map[string]string{"error": "internal_error"})
			return
		}

		writeJSON(w, http.StatusCreated, map[string]any{
			"id":      issued.ID,
			"name":    issued.Name,
			"api_key": issued.Token,
			"policy": map[string]any{
				"limit":  issued.Policy.Limit,
				"window": issued.Policy.Window.String(),
				"burst":  issued.Policy.Burst,
			},
		})
	}
}

func revokeKey(service *apikey.Service, logger *slog.Logger) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		err := service.Revoke(r.Context(), chi.URLParam(r, "id"))
		if errors.Is(err, apikey.ErrNotFound) {
			writeJSON(w, http.StatusNotFound, map[string]string{"error": "not_found"})
			return
		}
		if err != nil {
			logger.Error("failed to revoke API key", slog.Any("error", err))
			writeJSON(w, http.StatusInternalServerError, map[string]string{"error": "internal_error"})
			return
		}
		w.WriteHeader(http.StatusNoContent)
	}
}

func decodeJSON(w http.ResponseWriter, r *http.Request, destination any) error {
	r.Body = http.MaxBytesReader(w, r.Body, maxAdminBody)
	decoder := json.NewDecoder(r.Body)
	decoder.DisallowUnknownFields()
	if err := decoder.Decode(destination); err != nil {
		return fmt.Errorf("decode JSON request: %w", err)
	}
	var trailing any
	if err := decoder.Decode(&trailing); err != io.EOF {
		if err == nil {
			return fmt.Errorf("request must contain exactly one JSON value")
		}
		return fmt.Errorf("decode trailing JSON: %w", err)
	}
	return nil
}

func writeJSON(w http.ResponseWriter, status int, value any) {
	w.Header().Set("Content-Type", "application/json; charset=utf-8")
	w.WriteHeader(status)
	if err := json.NewEncoder(w).Encode(value); err != nil {
		slog.Error("failed to encode admin response", slog.Any("error", err))
	}
}

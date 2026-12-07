package tests

import (
	"bytes"
	"encoding/json"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	"github.com/Dhruv-ub/gatekeeper/internal/config"
	"github.com/Dhruv-ub/gatekeeper/internal/gateway"
)

func discardLogger() *slog.Logger {
	return slog.New(slog.NewTextHandler(io.Discard, nil))
}

func TestGatewayReverseProxyIntegration(t *testing.T) {
	// Mock downstream users service.
	usersBackend := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		bodyBytes, err := io.ReadAll(r.Body)
		if err != nil {
			http.Error(w, "failed to read body", http.StatusBadRequest)
			return
		}

		w.Header().Set("Content-Type", "application/json")
		w.Header().Set("X-Upstream-Service", "users-service")
		w.WriteHeader(http.StatusCreated)
		_ = json.NewEncoder(w).Encode(map[string]any{
			"service":        "users",
			"method":         r.Method,
			"path":           r.URL.Path,
			"query":          r.URL.RawQuery,
			"authorization":  r.Header.Get("Authorization"),
			"trace_header":   r.Header.Get("X-Client-Trace"),
			"request_id":     r.Header.Get("X-Request-ID"),
			"forwarded_host": r.Header.Get("X-Forwarded-Host"),
			"payload":        string(bodyBytes),
		})
	}))
	defer usersBackend.Close()

	// Mock slow downstream service to verify upstream timeout handling.
	slowBackend := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		select {
		case <-time.After(300 * time.Millisecond):
			w.WriteHeader(http.StatusOK)
		case <-r.Context().Done():
		}
	}))
	defer slowBackend.Close()

	// Closed downstream service to verify 502 handling.
	unavailableBackend := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {}))
	unavailableURL := unavailableBackend.URL
	unavailableBackend.Close()

	cfg := config.Config{
		Env:                    "test",
		LogLevel:               slog.LevelInfo,
		GatewayHost:            "127.0.0.1",
		GatewayPort:            0,
		GatewayReadTimeout:     5 * time.Second,
		GatewayWriteTimeout:    5 * time.Second,
		GatewayIdleTimeout:     10 * time.Second,
		GatewayShutdownTimeout: 2 * time.Second,
		GatewayUpstreamTimeout: 80 * time.Millisecond,
		UpstreamRoutes: []config.RouteConfig{
			{Prefix: "/api/v1/users", Target: usersBackend.URL},
			{Prefix: "/api/v1/slow", Target: slowBackend.URL},
			{Prefix: "/api/v1/down", Target: unavailableURL},
		},
	}

	router, err := gateway.NewRouter(cfg, discardLogger(), gateway.Dependencies{})
	if err != nil {
		t.Fatalf("gateway.NewRouter failed: %v", err)
	}

	gw := httptest.NewServer(router)
	defer gw.Close()

	client := &http.Client{Timeout: 2 * time.Second}

	t.Run("built-in health endpoint stays local", func(t *testing.T) {
		resp, err := client.Get(gw.URL + "/health")
		if err != nil {
			t.Fatalf("GET /health failed: %v", err)
		}
		defer resp.Body.Close()

		if resp.StatusCode != http.StatusOK {
			t.Fatalf("status = %d, want 200", resp.StatusCode)
		}
	})

	t.Run("forwards request, body, query, and headers to downstream service", func(t *testing.T) {
		reqBody := []byte(`{"name":"alice"}`)
		req, err := http.NewRequest(http.MethodPost, gw.URL+"/api/v1/users/profile?include=roles", bytes.NewReader(reqBody))
		if err != nil {
			t.Fatalf("NewRequest failed: %v", err)
		}
		req.Header.Set("Authorization", "Bearer integration-secret")
		req.Header.Set("X-Client-Trace", "trace-xyz")
		req.Header.Set("Content-Type", "application/json")

		resp, err := client.Do(req)
		if err != nil {
			t.Fatalf("POST through gateway failed: %v", err)
		}
		defer resp.Body.Close()

		if resp.StatusCode != http.StatusCreated {
			t.Fatalf("status = %d, want 201", resp.StatusCode)
		}
		if got := resp.Header.Get("X-Upstream-Service"); got != "users-service" {
			t.Errorf("X-Upstream-Service = %q, want users-service", got)
		}

		var got map[string]any
		if err := json.NewDecoder(resp.Body).Decode(&got); err != nil {
			t.Fatalf("decode response JSON: %v", err)
		}
		if got["service"] != "users" {
			t.Errorf("service = %v, want users", got["service"])
		}
		if got["method"] != http.MethodPost {
			t.Errorf("method = %v, want POST", got["method"])
		}
		if got["path"] != "/api/v1/users/profile" {
			t.Errorf("path = %v, want /api/v1/users/profile", got["path"])
		}
		if got["query"] != "include=roles" {
			t.Errorf("query = %v, want include=roles", got["query"])
		}
		if got["authorization"] != "Bearer integration-secret" {
			t.Errorf("authorization = %v, want Bearer integration-secret", got["authorization"])
		}
		if got["trace_header"] != "trace-xyz" {
			t.Errorf("trace_header = %v, want trace-xyz", got["trace_header"])
		}
		if got["request_id"] == "" {
			t.Errorf("expected X-Request-ID to be forwarded")
		}
		if got["forwarded_host"] == "" {
			t.Errorf("expected X-Forwarded-Host to be set")
		}
		if got["payload"] != `{"name":"alice"}` {
			t.Errorf("payload = %v, want {\"name\":\"alice\"}", got["payload"])
		}
	})

	t.Run("returns 504 Gateway Timeout when downstream exceeds upstream timeout", func(t *testing.T) {
		resp, err := client.Get(gw.URL + "/api/v1/slow/report")
		if err != nil {
			t.Fatalf("GET /api/v1/slow/report failed: %v", err)
		}
		defer resp.Body.Close()

		if resp.StatusCode != http.StatusGatewayTimeout {
			t.Fatalf("status = %d, want 504", resp.StatusCode)
		}

		var body map[string]string
		if err := json.NewDecoder(resp.Body).Decode(&body); err != nil {
			t.Fatalf("decode error JSON: %v", err)
		}
		if body["error"] != "gateway_timeout" {
			t.Errorf("error = %q, want gateway_timeout", body["error"])
		}
	})

	t.Run("returns 502 Bad Gateway when downstream service is unavailable", func(t *testing.T) {
		resp, err := client.Get(gw.URL + "/api/v1/down/ping")
		if err != nil {
			t.Fatalf("GET /api/v1/down/ping failed: %v", err)
		}
		defer resp.Body.Close()

		if resp.StatusCode != http.StatusBadGateway {
			t.Fatalf("status = %d, want 502", resp.StatusCode)
		}

		var body map[string]string
		if err := json.NewDecoder(resp.Body).Decode(&body); err != nil {
			t.Fatalf("decode error JSON: %v", err)
		}
		if body["error"] != "bad_gateway" {
			t.Errorf("error = %q, want bad_gateway", body["error"])
		}
	})
}

package proxy

import (
	"encoding/json"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"sync/atomic"
	"testing"
	"time"

	chimiddleware "github.com/go-chi/chi/v5/middleware"

	"github.com/Dhruv-ub/gatekeeper/internal/config"
)

func discardLogger() *slog.Logger {
	return slog.New(slog.NewTextHandler(io.Discard, nil))
}

func TestNewRouterValidation(t *testing.T) {
	tests := []struct {
		name            string
		routes          []config.RouteConfig
		defaultUpstream string
		wantErr         bool
	}{
		{
			name:            "invalid default upstream",
			routes:          nil,
			defaultUpstream: "not-a-url",
			wantErr:         true,
		},
		{
			name: "invalid route target",
			routes: []config.RouteConfig{
				{Prefix: "/api/v1/users", Target: "ftp://users:8080"},
			},
			wantErr: true,
		},
		{
			name: "duplicate normalized prefix",
			routes: []config.RouteConfig{
				{Prefix: "/api/v1/users", Target: "http://localhost:9001"},
				{Prefix: "/api/v1/users/", Target: "http://localhost:9002"},
			},
			wantErr: true,
		},
		{
			name: "valid routes and default",
			routes: []config.RouteConfig{
				{Prefix: "/api/v1/users", Target: "http://localhost:9001"},
			},
			defaultUpstream: "http://localhost:9000",
			wantErr:         false,
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			_, err := NewRouter(tc.routes, tc.defaultUpstream, time.Second, discardLogger())
			if tc.wantErr && err == nil {
				t.Fatal("expected error, got nil")
			}
			if !tc.wantErr && err != nil {
				t.Fatalf("unexpected error: %v", err)
			}
		})
	}
}

func TestRouterLongestPrefixAndBoundary(t *testing.T) {
	backendGeneral := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_, _ = w.Write([]byte("general:" + r.URL.Path))
	}))
	defer backendGeneral.Close()

	backendAdmin := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_, _ = w.Write([]byte("admin:" + r.URL.Path))
	}))
	defer backendAdmin.Close()

	router, err := NewRouter(
		[]config.RouteConfig{
			{Prefix: "/api/v1/users", Target: backendGeneral.URL},
			{Prefix: "/api/v1/users/admin", Target: backendAdmin.URL},
		},
		"",
		2*time.Second,
		discardLogger(),
	)
	if err != nil {
		t.Fatalf("NewRouter error: %v", err)
	}

	tests := []struct {
		name       string
		path       string
		wantStatus int
		wantBody   string
	}{
		{
			name:       "matches general prefix",
			path:       "/api/v1/users/42",
			wantStatus: http.StatusOK,
			wantBody:   "general:/api/v1/users/42",
		},
		{
			name:       "matches longest prefix first",
			path:       "/api/v1/users/admin/roles",
			wantStatus: http.StatusOK,
			wantBody:   "admin:/api/v1/users/admin/roles",
		},
		{
			name:       "does not match partial segment boundary",
			path:       "/api/v1/users-extra",
			wantStatus: http.StatusNotFound,
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			req := httptest.NewRequest(http.MethodGet, tc.path, nil)
			rec := httptest.NewRecorder()
			router.ServeHTTP(rec, req)

			if rec.Code != tc.wantStatus {
				t.Fatalf("status = %d, want %d", rec.Code, tc.wantStatus)
			}
			if tc.wantBody != "" && rec.Body.String() != tc.wantBody {
				t.Fatalf("body = %q, want %q", rec.Body.String(), tc.wantBody)
			}
		})
	}
}

func TestUpstreamProxyHeadersAndErrors(t *testing.T) {
	t.Run("preserves request and response headers", func(t *testing.T) {
		backend := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			w.Header().Set("X-Backend-Version", "v2")
			_ = json.NewEncoder(w).Encode(map[string]string{
				"auth":       r.Header.Get("Authorization"),
				"custom":     r.Header.Get("X-Custom-Header"),
				"request_id": r.Header.Get("X-Request-ID"),
				"xff":        r.Header.Get("X-Forwarded-For"),
				"xfh":        r.Header.Get("X-Forwarded-Host"),
				"xfp":        r.Header.Get("X-Forwarded-Proto"),
			})
		}))
		defer backend.Close()

		proxyHandler, err := NewUpstreamProxy(backend.URL, 2*time.Second, discardLogger())
		if err != nil {
			t.Fatalf("NewUpstreamProxy error: %v", err)
		}

		// Wrap with Chi RequestID to confirm X-Request-ID propagation.
		h := chimiddleware.RequestID(proxyHandler)

		req := httptest.NewRequest(http.MethodGet, "http://gateway.local/orders?page=2", nil)
		req.Header.Set("Authorization", "Bearer token-123")
		req.Header.Set("X-Custom-Header", "gatekeeper-test")
		rec := httptest.NewRecorder()
		h.ServeHTTP(rec, req)

		if rec.Code != http.StatusOK {
			t.Fatalf("status = %d, want 200", rec.Code)
		}
		if got := rec.Header().Get("X-Backend-Version"); got != "v2" {
			t.Errorf("X-Backend-Version = %q, want v2", got)
		}

		var got map[string]string
		if err := json.Unmarshal(rec.Body.Bytes(), &got); err != nil {
			t.Fatalf("unmarshal response: %v", err)
		}
		if got["auth"] != "Bearer token-123" {
			t.Errorf("Authorization = %q, want Bearer token-123", got["auth"])
		}
		if got["custom"] != "gatekeeper-test" {
			t.Errorf("X-Custom-Header = %q, want gatekeeper-test", got["custom"])
		}
		if got["request_id"] == "" {
			t.Errorf("expected X-Request-ID to be propagated")
		}
		if got["xfh"] != "gateway.local" {
			t.Errorf("X-Forwarded-Host = %q, want gateway.local", got["xfh"])
		}
		if got["xfp"] == "" {
			t.Errorf("expected X-Forwarded-Proto to be set")
		}
		if got["xff"] == "" {
			t.Errorf("expected X-Forwarded-For to be set")
		}
	})

	t.Run("returns 504 on upstream timeout", func(t *testing.T) {
		slowBackend := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			select {
			case <-time.After(300 * time.Millisecond):
				w.WriteHeader(http.StatusOK)
			case <-r.Context().Done():
			}
		}))
		defer slowBackend.Close()

		proxyHandler, err := NewUpstreamProxy(slowBackend.URL, 50*time.Millisecond, discardLogger())
		if err != nil {
			t.Fatalf("NewUpstreamProxy error: %v", err)
		}

		req := httptest.NewRequest(http.MethodGet, "/slow", nil)
		rec := httptest.NewRecorder()
		proxyHandler.ServeHTTP(rec, req)

		if rec.Code != http.StatusGatewayTimeout {
			t.Fatalf("status = %d, want 504", rec.Code)
		}

		var body map[string]string
		if err := json.Unmarshal(rec.Body.Bytes(), &body); err != nil {
			t.Fatalf("invalid error JSON: %v", err)
		}
		if body["error"] != "gateway_timeout" {
			t.Errorf("error code = %q, want gateway_timeout", body["error"])
		}
	})

	t.Run("returns 502 on unavailable downstream service", func(t *testing.T) {
		downBackend := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {}))
		downURL := downBackend.URL
		downBackend.Close()

		proxyHandler, err := NewUpstreamProxy(downURL, 500*time.Millisecond, discardLogger())
		if err != nil {
			t.Fatalf("NewUpstreamProxy error: %v", err)
		}

		req := httptest.NewRequest(http.MethodGet, "/down", nil)
		rec := httptest.NewRecorder()
		proxyHandler.ServeHTTP(rec, req)

		if rec.Code != http.StatusBadGateway {
			t.Fatalf("status = %d, want 502", rec.Code)
		}

		var body map[string]string
		if err := json.Unmarshal(rec.Body.Bytes(), &body); err != nil {
			t.Fatalf("invalid error JSON: %v", err)
		}
		if body["error"] != "bad_gateway" {
			t.Errorf("error code = %q, want bad_gateway", body["error"])
		}
	})
}

func TestCircuitBreakerOpensAndRecovers(t *testing.T) {
	var requests int32
	backend := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		requestNumber := atomic.AddInt32(&requests, 1)
		if requestNumber <= 2 {
			http.Error(w, "upstream failure", http.StatusInternalServerError)
			return
		}
		w.WriteHeader(http.StatusOK)
		_, _ = w.Write([]byte("recovered"))
	}))
	defer backend.Close()

	handler, err := NewUpstreamProxy(backend.URL, time.Second, discardLogger(), CircuitBreakerConfig{
		Enabled:             true,
		FailureThreshold:    2,
		OpenTimeout:         50 * time.Millisecond,
		HalfOpenMaxRequests: 1,
	})
	if err != nil {
		t.Fatalf("NewUpstreamProxy returned error: %v", err)
	}

	request := func() *httptest.ResponseRecorder {
		rec := httptest.NewRecorder()
		handler.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/test", nil))
		return rec
	}

	if got := request().Code; got != http.StatusInternalServerError {
		t.Fatalf("first response = %d, want 500", got)
	}
	if got := request().Code; got != http.StatusInternalServerError {
		t.Fatalf("second response = %d, want 500", got)
	}
	openResponse := request()
	if openResponse.Code != http.StatusServiceUnavailable {
		t.Fatalf("open-circuit response = %d, want 503", openResponse.Code)
	}
	if openResponse.Header().Get("Retry-After") == "" {
		t.Fatal("open-circuit response did not include Retry-After")
	}
	var openBody map[string]string
	if err := json.Unmarshal(openResponse.Body.Bytes(), &openBody); err != nil {
		t.Fatalf("invalid open-circuit response: %v", err)
	}
	if openBody["error"] != "circuit_breaker_open" {
		t.Fatalf("open-circuit error = %q, want circuit_breaker_open", openBody["error"])
	}
	if atomic.LoadInt32(&requests) != 2 {
		t.Fatalf("backend requests while open = %d, want 2", atomic.LoadInt32(&requests))
	}

	time.Sleep(70 * time.Millisecond)
	if got := request().Code; got != http.StatusOK {
		t.Fatalf("half-open recovery response = %d, want 200", got)
	}
	if got := request().Code; got != http.StatusOK {
		t.Fatalf("closed-circuit response = %d, want 200", got)
	}
	if atomic.LoadInt32(&requests) != 4 {
		t.Fatalf("backend requests after recovery = %d, want 4", atomic.LoadInt32(&requests))
	}
}

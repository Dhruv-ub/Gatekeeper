package gateway

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"log/slog"
	"net"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/Dhruv-ub/gatekeeper/internal/apikey"
	"github.com/Dhruv-ub/gatekeeper/internal/config"
	"github.com/Dhruv-ub/gatekeeper/internal/metrics"
)

type stubHealthChecker struct {
	err error
}

type stubKeyAuthenticator struct{}

func (stubKeyAuthenticator) Authenticate(_ context.Context, token string) (apikey.Principal, error) {
	if token != "valid-key" {
		return apikey.Principal{}, apikey.ErrInvalidKey
	}
	return apikey.Principal{ID: "test-key"}, nil
}

func (s stubHealthChecker) HealthCheck(context.Context) error {
	return s.err
}

func testConfig() config.Config {
	return config.Config{
		Env:                    "test",
		LogLevel:               slog.LevelInfo,
		InstanceID:             "gateway-test",
		GatewayHost:            "127.0.0.1",
		GatewayPort:            0,
		GatewayReadTimeout:     5 * time.Second,
		GatewayWriteTimeout:    5 * time.Second,
		GatewayIdleTimeout:     10 * time.Second,
		GatewayShutdownTimeout: 2 * time.Second,
		GatewayUpstreamTimeout: 2 * time.Second,
	}
}

func discardLogger() *slog.Logger {
	return slog.New(slog.NewTextHandler(io.Discard, nil))
}

func TestGatewayEndpoints(t *testing.T) {
	router, err := NewRouter(testConfig(), discardLogger(), Dependencies{})
	if err != nil {
		t.Fatalf("NewRouter returned unexpected error: %v", err)
	}

	tests := []struct {
		name       string
		method     string
		path       string
		wantStatus int
		wantFields map[string]string
	}{
		{
			name:       "GET /health",
			method:     http.MethodGet,
			path:       "/health",
			wantStatus: http.StatusOK,
			wantFields: map[string]string{
				"status":      "ok",
				"service":     "gatekeeper-gateway",
				"instance_id": "gateway-test",
			},
		},
		{
			name:       "GET /api/v1/status",
			method:     http.MethodGet,
			path:       "/api/v1/status",
			wantStatus: http.StatusOK,
			wantFields: map[string]string{
				"status":      "running",
				"service":     "gatekeeper-gateway",
				"instance_id": "gateway-test",
				"version":     "v1",
				"env":         "test",
			},
		},
		{
			name:       "GET /api/v1/test",
			method:     http.MethodGet,
			path:       "/api/v1/test",
			wantStatus: http.StatusOK,
			wantFields: map[string]string{
				"message": "gatekeeper gateway is operational",
			},
		},
		{
			name:       "unknown route returns 404",
			method:     http.MethodGet,
			path:       "/api/v1/unknown",
			wantStatus: http.StatusNotFound,
		},
		{
			name:       "disallowed method returns 405",
			method:     http.MethodPost,
			path:       "/health",
			wantStatus: http.StatusMethodNotAllowed,
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			req := httptest.NewRequest(tc.method, tc.path, nil)
			rec := httptest.NewRecorder()
			router.ServeHTTP(rec, req)

			if rec.Code != tc.wantStatus {
				t.Fatalf("status = %d, want %d (body: %s)", rec.Code, tc.wantStatus, rec.Body.String())
			}

			if len(tc.wantFields) == 0 {
				return
			}

			if ct := rec.Header().Get("Content-Type"); ct != "application/json; charset=utf-8" {
				t.Errorf("Content-Type = %q, want application/json; charset=utf-8", ct)
			}

			var body map[string]any
			if err := json.Unmarshal(rec.Body.Bytes(), &body); err != nil {
				t.Fatalf("invalid JSON response: %v", err)
			}
			for k, wantVal := range tc.wantFields {
				if gotVal, ok := body[k].(string); !ok || gotVal != wantVal {
					t.Errorf("field %q = %v, want %q", k, body[k], wantVal)
				}
			}
		})
	}
}

func TestGatewayMetricsEndpointRecordsStatusCodesAndKeepsScrapePublic(t *testing.T) {
	cfg := testConfig()
	cfg.APIKeyAuthEnabled = true
	telemetry := metrics.New(cfg.InstanceID)
	router, err := NewRouter(cfg, discardLogger(), Dependencies{
		KeyAuth: stubKeyAuthenticator{},
		Metrics: telemetry,
	})
	if err != nil {
		t.Fatalf("NewRouter failed: %v", err)
	}

	for _, path := range []string{"/api/v1/test", "/api/v1/unknown"} {
		req := httptest.NewRequest(http.MethodGet, path, nil)
		if path == "/api/v1/test" {
			req.Header.Set("X-API-Key", "valid-key")
		}
		rec := httptest.NewRecorder()
		router.ServeHTTP(rec, req)
	}

	req := httptest.NewRequest(http.MethodGet, "/metrics", nil)
	rec := httptest.NewRecorder()
	router.ServeHTTP(rec, req)
	if rec.Code != http.StatusOK {
		t.Fatalf("GET /metrics status = %d, want 200", rec.Code)
	}
	if !strings.Contains(rec.Body.String(), `status_code="200"`) || !strings.Contains(rec.Body.String(), `status_code="401"`) {
		t.Fatalf("metrics did not record both protected request outcomes:\n%s", rec.Body.String())
	}
}

func TestGatewayHealthWithRedisChecker(t *testing.T) {
	tests := []struct {
		name           string
		checker        HealthChecker
		wantStatusCode int
		wantStatus     string
		wantRedisCheck string
	}{
		{
			name:           "healthy redis returns 200 ok",
			checker:        stubHealthChecker{err: nil},
			wantStatusCode: http.StatusOK,
			wantStatus:     "ok",
			wantRedisCheck: "ok",
		},
		{
			name:           "unhealthy redis returns 503 degraded",
			checker:        stubHealthChecker{err: errors.New("connection refused")},
			wantStatusCode: http.StatusServiceUnavailable,
			wantStatus:     "degraded",
			wantRedisCheck: "unavailable",
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			router, err := NewRouter(testConfig(), discardLogger(), Dependencies{RedisHealth: tc.checker})
			if err != nil {
				t.Fatalf("NewRouter failed: %v", err)
			}

			req := httptest.NewRequest(http.MethodGet, "/health", nil)
			rec := httptest.NewRecorder()
			router.ServeHTTP(rec, req)

			if rec.Code != tc.wantStatusCode {
				t.Fatalf("status = %d, want %d", rec.Code, tc.wantStatusCode)
			}

			var body struct {
				Status string            `json:"status"`
				Checks map[string]string `json:"checks"`
			}
			if err := json.Unmarshal(rec.Body.Bytes(), &body); err != nil {
				t.Fatalf("invalid JSON: %v", err)
			}
			if body.Status != tc.wantStatus {
				t.Errorf("body.status = %q, want %q", body.Status, tc.wantStatus)
			}
			if body.Checks["redis"] != tc.wantRedisCheck {
				t.Errorf("checks.redis = %q, want %q", body.Checks["redis"], tc.wantRedisCheck)
			}
		})
	}
}

func TestGatewayDownstreamTimeoutReturnsGatewayTimeout(t *testing.T) {
	backend := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		select {
		case <-time.After(200 * time.Millisecond):
			w.WriteHeader(http.StatusOK)
		case <-r.Context().Done():
		}
	}))
	defer backend.Close()

	cfg := testConfig()
	cfg.UpstreamURL = backend.URL
	cfg.GatewayUpstreamTimeout = 20 * time.Millisecond
	router, err := NewRouter(cfg, discardLogger(), Dependencies{})
	if err != nil {
		t.Fatalf("NewRouter failed: %v", err)
	}

	req := httptest.NewRequest(http.MethodGet, "/downstream", nil)
	rec := httptest.NewRecorder()
	router.ServeHTTP(rec, req)
	if rec.Code != http.StatusGatewayTimeout {
		t.Fatalf("status = %d, want 504", rec.Code)
	}
	var body map[string]string
	if err := json.Unmarshal(rec.Body.Bytes(), &body); err != nil {
		t.Fatalf("invalid timeout response: %v", err)
	}
	if body["error"] != "gateway_timeout" {
		t.Errorf("error = %q, want gateway_timeout", body["error"])
	}
}

func TestGatewayAPIKeyAuthentication(t *testing.T) {
	cfg := testConfig()
	cfg.APIKeyAuthEnabled = true
	router, err := NewRouter(cfg, discardLogger(), Dependencies{KeyAuth: stubKeyAuthenticator{}})
	if err != nil {
		t.Fatalf("NewRouter failed: %v", err)
	}

	for _, tc := range []struct {
		name       string
		path       string
		apiKey     string
		wantStatus int
	}{
		{name: "health remains public", path: "/health", wantStatus: http.StatusOK},
		{name: "protected route rejects missing key", path: "/api/v1/test", wantStatus: http.StatusUnauthorized},
		{name: "protected route rejects invalid key", path: "/api/v1/test", apiKey: "invalid", wantStatus: http.StatusUnauthorized},
		{name: "protected route accepts valid key", path: "/api/v1/test", apiKey: "valid-key", wantStatus: http.StatusOK},
	} {
		t.Run(tc.name, func(t *testing.T) {
			req := httptest.NewRequest(http.MethodGet, tc.path, nil)
			if tc.apiKey != "" {
				req.Header.Set("X-API-Key", tc.apiKey)
			}
			rec := httptest.NewRecorder()
			router.ServeHTTP(rec, req)
			if rec.Code != tc.wantStatus {
				t.Fatalf("status = %d, want %d", rec.Code, tc.wantStatus)
			}
		})
	}
}

func TestRunGracefulShutdown(t *testing.T) {
	// Reserve an ephemeral free port so ListenAndServe does not collide.
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatalf("failed to allocate free port: %v", err)
	}
	addr := ln.Addr().String()
	_ = ln.Close()

	cfg := testConfig()
	router, err := NewRouter(cfg, discardLogger(), Dependencies{})
	if err != nil {
		t.Fatalf("NewRouter returned unexpected error: %v", err)
	}
	srv := NewHTTPServer(cfg, router)
	srv.Addr = addr

	ctx, cancel := context.WithCancel(context.Background())
	errCh := make(chan error, 1)
	go func() {
		errCh <- Run(ctx, srv, cfg.GatewayShutdownTimeout, discardLogger())
	}()

	// Wait briefly until the server accepts connections.
	client := &http.Client{Timeout: 500 * time.Millisecond}
	var resp *http.Response
	deadline := time.Now().Add(2 * time.Second)
	for time.Now().Before(deadline) {
		resp, err = client.Get("http://" + addr + "/health")
		if err == nil {
			_ = resp.Body.Close()
			break
		}
		time.Sleep(20 * time.Millisecond)
	}
	if err != nil {
		cancel()
		t.Fatalf("server did not start accepting requests: %v", err)
	}
	if resp.StatusCode != http.StatusOK {
		cancel()
		t.Fatalf("GET /health status = %d, want 200", resp.StatusCode)
	}

	cancel()
	select {
	case runErr := <-errCh:
		if runErr != nil {
			t.Fatalf("Run returned unexpected error on shutdown: %v", runErr)
		}
	case <-time.After(3 * time.Second):
		t.Fatal("Run did not exit within timeout after context cancellation")
	}
}

func TestRunGracefulShutdownWaitsForInflightRequest(t *testing.T) {
	started := make(chan struct{})
	release := make(chan struct{})
	handler := http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		close(started)
		<-release
		w.WriteHeader(http.StatusOK)
	})

	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatalf("failed to allocate free port: %v", err)
	}
	addr := ln.Addr().String()
	_ = ln.Close()

	srv := &http.Server{Addr: addr, Handler: handler}
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	runErr := make(chan error, 1)
	go func() {
		runErr <- Run(ctx, srv, time.Second, discardLogger())
	}()

	responseCh := make(chan *http.Response, 1)
	go func() {
		response, requestErr := http.Get("http://" + addr + "/in-flight")
		if requestErr == nil {
			responseCh <- response
			return
		}
		responseCh <- nil
	}()

	select {
	case <-started:
	case <-time.After(2 * time.Second):
		t.Fatal("in-flight request did not reach handler")
	}

	cancel()
	select {
	case err := <-runErr:
		t.Fatalf("Run returned before in-flight request completed: %v", err)
	case <-time.After(100 * time.Millisecond):
	}

	close(release)
	select {
	case response := <-responseCh:
		if response == nil {
			t.Fatal("in-flight request failed")
		}
		_ = response.Body.Close()
	case <-time.After(2 * time.Second):
		t.Fatal("in-flight request did not complete")
	}

	select {
	case err := <-runErr:
		if err != nil {
			t.Fatalf("Run returned unexpected error: %v", err)
		}
	case <-time.After(2 * time.Second):
		t.Fatal("Run did not finish after in-flight request completed")
	}
}

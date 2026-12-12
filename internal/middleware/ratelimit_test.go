package middleware

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	"github.com/Dhruv-ub/gatekeeper/internal/ratelimit"
)

type mockPolicyLimiter struct {
	algorithm string
	fn        func(ctx context.Context, key string, policy ratelimit.Policy) (ratelimit.Decision, error)
}

func (m *mockPolicyLimiter) Allow(ctx context.Context, key string) (bool, error) {
	d, err := m.AllowDecision(ctx, key, ratelimit.Policy{Limit: 10, Window: time.Minute})
	return d.Allowed, err
}

func (m *mockPolicyLimiter) AllowDecision(ctx context.Context, key string, policy ratelimit.Policy) (ratelimit.Decision, error) {
	return m.fn(ctx, key, policy)
}

func (m *mockPolicyLimiter) Algorithm() string {
	return m.algorithm
}

func discardLogger() *slog.Logger {
	return slog.New(slog.NewTextHandler(io.Discard, nil))
}

func TestRateLimitMiddleware(t *testing.T) {
	defaultPolicy := ratelimit.Policy{Limit: 10, Window: time.Minute}
	user101Policy := ratelimit.Policy{Limit: 2, Window: time.Minute}

	t.Run("allows request and emits rate-limit headers with per-user policy", func(t *testing.T) {
		var capturedKey string
		var capturedPolicy ratelimit.Policy

		limiter := &mockPolicyLimiter{
			algorithm: ratelimit.AlgorithmTokenBucket,
			fn: func(_ context.Context, key string, policy ratelimit.Policy) (ratelimit.Decision, error) {
				capturedKey = key
				capturedPolicy = policy
				return ratelimit.Decision{
					Allowed:   true,
					Limit:     policy.Limit,
					Remaining: 1,
					ResetAt:   time.Unix(1700000060, 0),
					Policy:    policy,
					Algorithm: ratelimit.AlgorithmTokenBucket,
				}, nil
			},
		}

		nextCalled := false
		handler := RateLimit(RateLimitConfig{
			Limiter:       limiter,
			DefaultPolicy: defaultPolicy,
			UserPolicies:  map[string]ratelimit.Policy{"user_101": user101Policy},
			Logger:        discardLogger(),
		})(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			nextCalled = true
			w.WriteHeader(http.StatusOK)
		}))

		req := httptest.NewRequest(http.MethodGet, "/api/v1/test", nil)
		req.Header.Set("X-User-ID", "user_101")
		rec := httptest.NewRecorder()
		handler.ServeHTTP(rec, req)

		if !nextCalled {
			t.Fatal("expected next handler to be called")
		}
		if rec.Code != http.StatusOK {
			t.Fatalf("status = %d, want 200", rec.Code)
		}
		if capturedKey != "user_101" {
			t.Errorf("captured key = %q, want user_101", capturedKey)
		}
		if capturedPolicy != user101Policy {
			t.Errorf("captured policy = %+v, want %+v", capturedPolicy, user101Policy)
		}
		if got := rec.Header().Get("X-RateLimit-Limit"); got != "2" {
			t.Errorf("X-RateLimit-Limit = %q, want 2", got)
		}
		if got := rec.Header().Get("X-RateLimit-Remaining"); got != "1" {
			t.Errorf("X-RateLimit-Remaining = %q, want 1", got)
		}
		if got := rec.Header().Get("X-RateLimit-Reset"); got != "1700000060" {
			t.Errorf("X-RateLimit-Reset = %q, want 1700000060", got)
		}
		if got := rec.Header().Get("X-RateLimit-Policy"); got == "" {
			t.Errorf("expected X-RateLimit-Policy header")
		}
	})

	t.Run("returns 429 and Retry-After when limit is exceeded", func(t *testing.T) {
		limiter := &mockPolicyLimiter{
			algorithm: ratelimit.AlgorithmFixedWindow,
			fn: func(_ context.Context, _ string, policy ratelimit.Policy) (ratelimit.Decision, error) {
				return ratelimit.Decision{
					Allowed:    false,
					Limit:      policy.Limit,
					Remaining:  0,
					ResetAt:    time.Unix(1700000060, 0),
					RetryAfter: 1500 * time.Millisecond,
					Policy:     policy,
					Algorithm:  ratelimit.AlgorithmFixedWindow,
				}, nil
			},
		}

		nextCalled := false
		handler := RateLimit(RateLimitConfig{
			Limiter:       limiter,
			DefaultPolicy: defaultPolicy,
			Logger:        discardLogger(),
		})(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			nextCalled = true
		}))

		req := httptest.NewRequest(http.MethodGet, "/api/v1/test", nil)
		req.Header.Set("X-User-ID", "user_102")
		rec := httptest.NewRecorder()
		handler.ServeHTTP(rec, req)

		if nextCalled {
			t.Fatal("next handler must not be called when rate limit exceeded")
		}
		if rec.Code != http.StatusTooManyRequests {
			t.Fatalf("status = %d, want 429", rec.Code)
		}
		if got := rec.Header().Get("Retry-After"); got != "2" {
			t.Errorf("Retry-After = %q, want 2", got)
		}
		if got := rec.Header().Get("X-RateLimit-Remaining"); got != "0" {
			t.Errorf("X-RateLimit-Remaining = %q, want 0", got)
		}

		var body map[string]any
		if err := json.Unmarshal(rec.Body.Bytes(), &body); err != nil {
			t.Fatalf("invalid 429 JSON: %v", err)
		}
		if body["error"] != "rate_limit_exceeded" {
			t.Errorf("error = %v, want rate_limit_exceeded", body["error"])
		}
	})

	t.Run("skips /health endpoint", func(t *testing.T) {
		called := false
		limiter := &mockPolicyLimiter{
			algorithm: ratelimit.AlgorithmFixedWindow,
			fn: func(_ context.Context, _ string, _ ratelimit.Policy) (ratelimit.Decision, error) {
				called = true
				return ratelimit.Decision{Allowed: false}, nil
			},
		}

		handler := RateLimit(RateLimitConfig{
			Limiter:       limiter,
			DefaultPolicy: defaultPolicy,
			Logger:        discardLogger(),
		})(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			w.WriteHeader(http.StatusOK)
		}))

		req := httptest.NewRequest(http.MethodGet, "/health", nil)
		rec := httptest.NewRecorder()
		handler.ServeHTTP(rec, req)

		if called {
			t.Fatal("limiter should not be invoked for /health")
		}
		if rec.Code != http.StatusOK {
			t.Fatalf("status = %d, want 200", rec.Code)
		}
	})

	t.Run("respects fail-open vs fail-closed on limiter error", func(t *testing.T) {
		failingLimiter := &mockPolicyLimiter{
			algorithm: ratelimit.AlgorithmSlidingWindow,
			fn: func(_ context.Context, _ string, _ ratelimit.Policy) (ratelimit.Decision, error) {
				return ratelimit.Decision{}, errors.New("redis timeout")
			},
		}

		failOpenHandler := RateLimit(RateLimitConfig{
			Limiter:       failingLimiter,
			DefaultPolicy: defaultPolicy,
			FailOpen:      true,
			Logger:        discardLogger(),
		})(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			w.WriteHeader(http.StatusOK)
		}))

		recOpen := httptest.NewRecorder()
		failOpenHandler.ServeHTTP(recOpen, httptest.NewRequest(http.MethodGet, "/api/v1/test", nil))
		if recOpen.Code != http.StatusOK {
			t.Fatalf("fail-open status = %d, want 200", recOpen.Code)
		}
		if recOpen.Header().Get("X-RateLimit-Bypass") != "redis-error" {
			t.Errorf("expected X-RateLimit-Bypass=redis-error header")
		}

		failClosedHandler := RateLimit(RateLimitConfig{
			Limiter:       failingLimiter,
			DefaultPolicy: defaultPolicy,
			FailOpen:      false,
			Logger:        discardLogger(),
		})(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			w.WriteHeader(http.StatusOK)
		}))

		recClosed := httptest.NewRecorder()
		failClosedHandler.ServeHTTP(recClosed, httptest.NewRequest(http.MethodGet, "/api/v1/test", nil))
		if recClosed.Code != http.StatusServiceUnavailable {
			t.Fatalf("fail-closed status = %d, want 503", recClosed.Code)
		}
	})

	t.Run("named failure policy takes precedence over legacy boolean", func(t *testing.T) {
		failingLimiter := &mockPolicyLimiter{
			algorithm: ratelimit.AlgorithmFixedWindow,
			fn: func(_ context.Context, _ string, _ ratelimit.Policy) (ratelimit.Decision, error) {
				return ratelimit.Decision{}, errors.New("redis unavailable")
			},
		}

		handler := RateLimit(RateLimitConfig{
			Limiter:       failingLimiter,
			DefaultPolicy: defaultPolicy,
			FailurePolicy: "fail_open",
			FailOpen:      false,
			Logger:        discardLogger(),
		})(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
			w.WriteHeader(http.StatusOK)
		}))

		rec := httptest.NewRecorder()
		handler.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/api/v1/test", nil))
		if rec.Code != http.StatusOK {
			t.Fatalf("named fail-open status = %d, want 200", rec.Code)
		}
	})
}

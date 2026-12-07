package middleware

import (
	"context"
	"errors"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	"github.com/Dhruv-ub/gatekeeper/internal/apikey"
	"github.com/Dhruv-ub/gatekeeper/internal/ratelimit"
)

type testAuthenticator struct {
	principal apikey.Principal
	err       error
}

func (a testAuthenticator) Authenticate(context.Context, string) (apikey.Principal, error) {
	return a.principal, a.err
}

type capturePolicyLimiter struct {
	key    string
	policy ratelimit.Policy
}

func (l *capturePolicyLimiter) Allow(context.Context, string) (bool, error) {
	return true, nil
}

func (l *capturePolicyLimiter) AllowDecision(_ context.Context, key string, policy ratelimit.Policy) (ratelimit.Decision, error) {
	l.key = key
	l.policy = policy
	return ratelimit.Decision{
		Allowed:   true,
		Limit:     policy.Limit,
		Remaining: policy.Limit - 1,
		ResetAt:   time.Now().Add(policy.Window),
		Policy:    policy,
	}, nil
}

func (l *capturePolicyLimiter) Algorithm() string {
	return ratelimit.AlgorithmTokenBucket
}

func TestAPIKeyAuthAndPerKeyRateLimit(t *testing.T) {
	keyPolicy := ratelimit.Policy{Limit: 3, Window: time.Minute, Burst: 5}
	authenticator := testAuthenticator{principal: apikey.Principal{ID: "key-id", Policy: keyPolicy}}
	limiter := &capturePolicyLimiter{}
	handler := APIKeyAuth(authenticator, discardLogger())(RateLimit(RateLimitConfig{
		Limiter:       limiter,
		DefaultPolicy: ratelimit.Policy{Limit: 100, Window: time.Second, Burst: 100},
		Logger:        discardLogger(),
	})(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("X-API-Key") != "" || r.Header.Get("X-User-ID") != "" {
			t.Error("API key and caller-supplied user ID must not be forwarded")
		}
		w.WriteHeader(http.StatusNoContent)
	})))

	req := httptest.NewRequest(http.MethodGet, "/api/v1/resource", nil)
	req.Header.Set("X-API-Key", "secret-token")
	req.Header.Set("X-User-ID", "spoofed-user")
	rec := httptest.NewRecorder()
	handler.ServeHTTP(rec, req)

	if rec.Code != http.StatusNoContent {
		t.Fatalf("status = %d, want 204", rec.Code)
	}
	if limiter.key != "api_key-id" {
		t.Errorf("limiter key = %q, want api_key-id", limiter.key)
	}
	if limiter.policy != keyPolicy {
		t.Errorf("limiter policy = %+v, want %+v", limiter.policy, keyPolicy)
	}
}

func TestAPIKeyAuthRejectsMissingInvalidAndUnavailable(t *testing.T) {
	tests := []struct {
		name       string
		auth       apikey.Authenticator
		header     string
		wantStatus int
	}{
		{name: "missing key", auth: testAuthenticator{}, wantStatus: http.StatusUnauthorized},
		{name: "invalid key", auth: testAuthenticator{err: apikey.ErrInvalidKey}, header: "invalid", wantStatus: http.StatusUnauthorized},
		{name: "storage error", auth: testAuthenticator{err: errors.New("database down")}, header: "valid", wantStatus: http.StatusServiceUnavailable},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			called := false
			handler := APIKeyAuth(tc.auth, discardLogger())(http.HandlerFunc(func(http.ResponseWriter, *http.Request) {
				called = true
			}))
			req := httptest.NewRequest(http.MethodGet, "/api/v1/resource", nil)
			if tc.header != "" {
				req.Header.Set("X-API-Key", tc.header)
			}
			rec := httptest.NewRecorder()
			handler.ServeHTTP(rec, req)

			if rec.Code != tc.wantStatus {
				t.Fatalf("status = %d, want %d", rec.Code, tc.wantStatus)
			}
			if called {
				t.Fatal("next handler must not run when authentication fails")
			}
		})
	}
}

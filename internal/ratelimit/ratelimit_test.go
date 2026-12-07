package ratelimit

import (
	"context"
	"errors"
	"testing"
	"time"

	goredis "github.com/redis/go-redis/v9"
)

var (
	_ RateLimiter   = (*FixedWindowLimiter)(nil)
	_ PolicyLimiter = (*FixedWindowLimiter)(nil)
	_ RateLimiter   = (*SlidingWindowLimiter)(nil)
	_ PolicyLimiter = (*SlidingWindowLimiter)(nil)
	_ RateLimiter   = (*TokenBucketLimiter)(nil)
	_ PolicyLimiter = (*TokenBucketLimiter)(nil)
)

type stubRunner struct {
	fn func(ctx context.Context, script *goredis.Script, keys []string, args ...any) (any, error)
}

func (s *stubRunner) EvalScript(ctx context.Context, script *goredis.Script, keys []string, args ...any) (any, error) {
	return s.fn(ctx, script, keys, args...)
}

func TestPolicyValidation(t *testing.T) {
	tests := []struct {
		name    string
		policy  Policy
		wantErr bool
	}{
		{name: "valid policy", policy: Policy{Limit: 10, Window: time.Second, Burst: 20}},
		{name: "zero limit", policy: Policy{Limit: 0, Window: time.Second}, wantErr: true},
		{name: "sub-millisecond window", policy: Policy{Limit: 10, Window: 500 * time.Microsecond}, wantErr: true},
		{name: "negative burst", policy: Policy{Limit: 10, Window: time.Second, Burst: -1}, wantErr: true},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			err := tc.policy.Validate()
			if tc.wantErr && err == nil {
				t.Fatal("expected error, got nil")
			}
			if !tc.wantErr && err != nil {
				t.Fatalf("unexpected error: %v", err)
			}
		})
	}
}

func TestNewLimiterFactory(t *testing.T) {
	runner := &stubRunner{
		fn: func(context.Context, *goredis.Script, []string, ...any) (any, error) {
			return []any{int64(1), int64(9), int64(1000), int64(0)}, nil
		},
	}
	policy := Policy{Limit: 10, Window: time.Second, Burst: 10}

	for _, algo := range []string{AlgorithmFixedWindow, AlgorithmSlidingWindow, AlgorithmTokenBucket} {
		t.Run(algo, func(t *testing.T) {
			lim, err := NewLimiter(algo, runner, policy)
			if err != nil {
				t.Fatalf("NewLimiter(%q) failed: %v", algo, err)
			}
			if lim.Algorithm() != algo {
				t.Errorf("Algorithm() = %q, want %q", lim.Algorithm(), algo)
			}
			allowed, err := lim.Allow(context.Background(), "user_101")
			if err != nil || !allowed {
				t.Fatalf("Allow() = (%v, %v), want (true, nil)", allowed, err)
			}
		})
	}

	if _, err := NewLimiter("unknown_algo", runner, policy); err == nil {
		t.Fatal("expected error for unsupported algorithm")
	}
	if _, err := NewLimiter(AlgorithmFixedWindow, nil, policy); err == nil {
		t.Fatal("expected error for nil runner")
	}
}

func TestLimitersRejectInvalidKeysAndPropagateErrors(t *testing.T) {
	runner := &stubRunner{
		fn: func(context.Context, *goredis.Script, []string, ...any) (any, error) {
			return nil, errors.New("redis down")
		},
	}
	policy := Policy{Limit: 5, Window: time.Second, Burst: 5}

	for _, algo := range []string{AlgorithmFixedWindow, AlgorithmSlidingWindow, AlgorithmTokenBucket} {
		t.Run(algo, func(t *testing.T) {
			lim, err := NewLimiter(algo, runner, policy)
			if err != nil {
				t.Fatalf("NewLimiter failed: %v", err)
			}
			if _, err := lim.Allow(context.Background(), "   "); err == nil {
				t.Error("expected empty subject to fail")
			}
			if _, err := lim.Allow(context.Background(), "bad key\r\n"); err == nil {
				t.Error("expected unsafe subject to fail")
			}
			if _, err := lim.Allow(context.Background(), "user_101"); err == nil {
				t.Error("expected runner error to propagate")
			}
		})
	}
}

func TestBuildAlgorithmKey(t *testing.T) {
	got, err := buildAlgorithmKey("fixed", "rate_limit:user_101")
	if err != nil || got != "rate_limit:fixed:user_101" {
		t.Fatalf("buildAlgorithmKey = (%q, %v), want (rate_limit:fixed:user_101, nil)", got, err)
	}

	got2, err := buildAlgorithmKey("token", "user_102")
	if err != nil || got2 != "rate_limit:token:user_102" {
		t.Fatalf("buildAlgorithmKey = (%q, %v), want (rate_limit:token:user_102, nil)", got2, err)
	}
}

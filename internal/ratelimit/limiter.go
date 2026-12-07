// Package ratelimit implements distributed rate limiting algorithms backed by Redis.
package ratelimit

import (
	"context"
	"fmt"
	"strings"
	"time"

	goredis "github.com/redis/go-redis/v9"

	"github.com/Dhruv-ub/gatekeeper/internal/redis"
)

const (
	// AlgorithmFixedWindow selects the Redis counter + expiry fixed-window limiter.
	AlgorithmFixedWindow = "fixed_window"
	// AlgorithmSlidingWindow selects the Redis sorted-set sliding-window limiter.
	AlgorithmSlidingWindow = "sliding_window"
	// AlgorithmTokenBucket selects the Redis + Lua token-bucket limiter.
	AlgorithmTokenBucket = "token_bucket"
)

// RateLimiter defines the common rate-limiting contract across all algorithms.
type RateLimiter interface {
	Allow(ctx context.Context, key string) (bool, error)
}

// PolicyLimiter extends RateLimiter with per-request policies and response metadata.
type PolicyLimiter interface {
	RateLimiter
	AllowDecision(ctx context.Context, key string, policy Policy) (Decision, error)
	Algorithm() string
}

// ScriptRunner executes atomic Redis Lua scripts.
type ScriptRunner interface {
	EvalScript(ctx context.Context, script *goredis.Script, keys []string, args ...any) (any, error)
}

// Policy configures request limits for a user or default fallback.
type Policy struct {
	Limit  int
	Window time.Duration
	Burst  int // Optional max bucket capacity for token bucket; defaults to Limit when <= 0.
}

// Validate verifies that policy fields are positive and usable in millisecond precision.
func (p Policy) Validate() error {
	if p.Limit <= 0 {
		return fmt.Errorf("rate limit %d must be positive", p.Limit)
	}
	if p.Window < time.Millisecond {
		return fmt.Errorf("rate limit window %v must be at least 1ms", p.Window)
	}
	if p.Burst < 0 {
		return fmt.Errorf("rate limit burst %d cannot be negative", p.Burst)
	}
	return nil
}

// EffectiveBurst returns Burst if explicitly set, or Limit otherwise.
func (p Policy) EffectiveBurst() int {
	if p.Burst > 0 {
		return p.Burst
	}
	return p.Limit
}

// Decision describes the outcome and header metadata for a single rate-limit check.
type Decision struct {
	Allowed    bool
	Limit      int
	Remaining  int
	ResetAt    time.Time
	RetryAfter time.Duration
	Policy     Policy
	Algorithm  string
}

// NewLimiter constructs a PolicyLimiter for the named algorithm.
func NewLimiter(algorithm string, runner ScriptRunner, defaultPolicy Policy) (PolicyLimiter, error) {
	switch strings.ToLower(strings.TrimSpace(algorithm)) {
	case AlgorithmFixedWindow:
		return NewFixedWindowLimiter(runner, defaultPolicy)
	case AlgorithmSlidingWindow:
		return NewSlidingWindowLimiter(runner, defaultPolicy)
	case AlgorithmTokenBucket:
		return NewTokenBucketLimiter(runner, defaultPolicy)
	default:
		return nil, fmt.Errorf("unsupported rate limit algorithm %q", algorithm)
	}
}

func validateRunnerAndPolicy(runner ScriptRunner, policy Policy) error {
	if runner == nil {
		return fmt.Errorf("redis script runner cannot be nil")
	}
	return policy.Validate()
}

func buildAlgorithmKey(algoTag, subject string) (string, error) {
	subject = strings.TrimSpace(subject)
	if subject == "" {
		return "", fmt.Errorf("rate limit key subject cannot be empty")
	}
	// Accept already-namespaced rate_limit:<subject> inputs by extracting the subject cleanly.
	if strings.HasPrefix(subject, redis.NamespaceRateLimit+":") {
		subject = strings.TrimPrefix(subject, redis.NamespaceRateLimit+":")
	}
	return redis.BuildKey(redis.NamespaceRateLimit, algoTag, subject)
}

func parseScriptDecision(res any, now time.Time, limit int, policy Policy, algorithm string) (Decision, error) {
	vals, ok := res.([]any)
	if !ok || len(vals) < 4 {
		return Decision{}, fmt.Errorf("unexpected %s lua script result: %T", algorithm, res)
	}

	allowedInt, err := toInt64(vals[0])
	if err != nil {
		return Decision{}, fmt.Errorf("parse allowed flag: %w", err)
	}
	remainingInt, err := toInt64(vals[1])
	if err != nil {
		return Decision{}, fmt.Errorf("parse remaining count: %w", err)
	}
	resetMS, err := toInt64(vals[2])
	if err != nil {
		return Decision{}, fmt.Errorf("parse reset ms: %w", err)
	}
	retryMS, err := toInt64(vals[3])
	if err != nil {
		return Decision{}, fmt.Errorf("parse retry ms: %w", err)
	}

	if remainingInt < 0 {
		remainingInt = 0
	}
	if resetMS < 0 {
		resetMS = 0
	}
	if retryMS < 0 {
		retryMS = 0
	}

	return Decision{
		Allowed:    allowedInt == 1,
		Limit:      limit,
		Remaining:  int(remainingInt),
		ResetAt:    now.Add(time.Duration(resetMS) * time.Millisecond),
		RetryAfter: time.Duration(retryMS) * time.Millisecond,
		Policy:     policy,
		Algorithm:  algorithm,
	}, nil
}

func toInt64(v any) (int64, error) {
	switch n := v.(type) {
	case int64:
		return n, nil
	case int:
		return int64(n), nil
	case float64:
		return int64(n), nil
	default:
		return 0, fmt.Errorf("expected integer, got %T", v)
	}
}

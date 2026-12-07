package ratelimit

import (
	"context"
	"time"

	goredis "github.com/redis/go-redis/v9"
)

var fixedWindowScript = goredis.NewScript(`
local key = KEYS[1]
local limit = tonumber(ARGV[1])
local window_ms = tonumber(ARGV[2])

local current = tonumber(redis.call('GET', key) or '0')
local ttl_ms = redis.call('PTTL', key)
if ttl_ms < 0 then
	current = 0
end

if current >= limit then
	if ttl_ms < 0 then
		ttl_ms = window_ms
	end
	return {0, 0, ttl_ms, ttl_ms}
end

current = redis.call('INCR', key)
if current == 1 or ttl_ms < 0 then
	redis.call('PEXPIRE', key, window_ms)
	ttl_ms = window_ms
end

local remaining = limit - current
return {1, remaining, ttl_ms, 0}
`)

// FixedWindowLimiter implements fixed-window rate limiting using a Redis counter and expiry.
type FixedWindowLimiter struct {
	runner        ScriptRunner
	defaultPolicy Policy
	now           func() time.Time
}

// NewFixedWindowLimiter creates a fixed-window rate limiter backed by Redis.
func NewFixedWindowLimiter(runner ScriptRunner, defaultPolicy Policy) (*FixedWindowLimiter, error) {
	if err := validateRunnerAndPolicy(runner, defaultPolicy); err != nil {
		return nil, err
	}
	return &FixedWindowLimiter{
		runner:        runner,
		defaultPolicy: defaultPolicy,
		now:           time.Now,
	}, nil
}

// Algorithm returns the limiter algorithm name.
func (l *FixedWindowLimiter) Algorithm() string {
	return AlgorithmFixedWindow
}

// Allow checks whether a single request for key is permitted under the default policy.
func (l *FixedWindowLimiter) Allow(ctx context.Context, key string) (bool, error) {
	decision, err := l.AllowDecision(ctx, key, l.defaultPolicy)
	if err != nil {
		return false, err
	}
	return decision.Allowed, nil
}

// AllowDecision evaluates key against policy and returns full rate-limit header metadata.
func (l *FixedWindowLimiter) AllowDecision(ctx context.Context, key string, policy Policy) (Decision, error) {
	if err := policy.Validate(); err != nil {
		return Decision{}, err
	}
	redisKey, err := buildAlgorithmKey("fixed", key)
	if err != nil {
		return Decision{}, err
	}

	now := l.now().UTC()
	res, err := l.runner.EvalScript(
		ctx,
		fixedWindowScript,
		[]string{redisKey},
		policy.Limit,
		policy.Window.Milliseconds(),
	)
	if err != nil {
		return Decision{}, err
	}
	return parseScriptDecision(res, now, policy.Limit, policy, AlgorithmFixedWindow)
}

package ratelimit

import (
	"context"
	"math"
	"time"

	goredis "github.com/redis/go-redis/v9"
)

var tokenBucketScript = goredis.NewScript(`
local key = KEYS[1]
local capacity = tonumber(ARGV[1])
local refill_per_ms = tonumber(ARGV[2])
local requested = tonumber(ARGV[3])
local now_ms = tonumber(ARGV[4])

if now_ms <= 0 then
	local t = redis.call('TIME')
	now_ms = tonumber(t[1]) * 1000 + math.floor(tonumber(t[2]) / 1000)
end

local data = redis.call('HMGET', key, 'tokens', 'last_refill_ms')
local tokens = tonumber(data[1])
local last_refill_ms = tonumber(data[2])

if tokens == nil or last_refill_ms == nil then
	tokens = capacity
	last_refill_ms = now_ms
else
	local elapsed_ms = math.max(0, now_ms - last_refill_ms)
	tokens = math.min(capacity, tokens + (elapsed_ms * refill_per_ms))
	last_refill_ms = now_ms
end

local allowed = 0
local retry_ms = 0
if tokens >= requested then
	tokens = tokens - requested
	allowed = 1
else
	local deficit = requested - tokens
	retry_ms = math.max(1, math.ceil((deficit / refill_per_ms) - 1e-9))
end

redis.call('HSET', key, 'tokens', tostring(tokens), 'last_refill_ms', tostring(last_refill_ms))
local ttl_ms = math.max(1000, math.ceil((capacity / refill_per_ms) * 2))
redis.call('PEXPIRE', key, ttl_ms)

local remaining = math.floor(tokens + 1e-9)
local reset_ms = math.max(0, math.ceil(((capacity - tokens) / refill_per_ms) - 1e-9))

return {allowed, remaining, reset_ms, retry_ms}
`)

// TokenBucketLimiter implements distributed token-bucket rate limiting using Redis and Lua.
type TokenBucketLimiter struct {
	runner        ScriptRunner
	defaultPolicy Policy
	now           func() time.Time // nil uses Redis server TIME; non-nil is used for deterministic tests.
}

// NewTokenBucketLimiter creates a token-bucket rate limiter backed by Redis.
func NewTokenBucketLimiter(runner ScriptRunner, defaultPolicy Policy) (*TokenBucketLimiter, error) {
	if err := validateRunnerAndPolicy(runner, defaultPolicy); err != nil {
		return nil, err
	}
	return &TokenBucketLimiter{
		runner:        runner,
		defaultPolicy: defaultPolicy,
	}, nil
}

// Algorithm returns the limiter algorithm name.
func (l *TokenBucketLimiter) Algorithm() string {
	return AlgorithmTokenBucket
}

// Allow checks whether a single request for key is permitted under the default policy.
func (l *TokenBucketLimiter) Allow(ctx context.Context, key string) (bool, error) {
	decision, err := l.AllowDecision(ctx, key, l.defaultPolicy)
	if err != nil {
		return false, err
	}
	return decision.Allowed, nil
}

// AllowDecision evaluates key against policy and returns full rate-limit header metadata.
func (l *TokenBucketLimiter) AllowDecision(ctx context.Context, key string, policy Policy) (Decision, error) {
	if err := policy.Validate(); err != nil {
		return Decision{}, err
	}
	redisKey, err := buildAlgorithmKey("token", key)
	if err != nil {
		return Decision{}, err
	}

	var now time.Time
	var nowMS int64
	if l.now != nil {
		now = l.now().UTC()
		nowMS = now.UnixMilli()
	} else {
		now = time.Now().UTC()
		nowMS = 0 // Instructs Lua script to use Redis server TIME.
	}

	capacity := policy.EffectiveBurst()
	refillPerMS := float64(policy.Limit) / float64(policy.Window.Milliseconds())
	if math.IsNaN(refillPerMS) || refillPerMS <= 0 {
		refillPerMS = 0.001
	}

	res, err := l.runner.EvalScript(
		ctx,
		tokenBucketScript,
		[]string{redisKey},
		capacity,
		refillPerMS,
		1,
		nowMS,
	)
	if err != nil {
		return Decision{}, err
	}
	return parseScriptDecision(res, now, capacity, policy, AlgorithmTokenBucket)
}

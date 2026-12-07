package ratelimit

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"fmt"
	"sync/atomic"
	"time"

	goredis "github.com/redis/go-redis/v9"
)

var slidingWindowScript = goredis.NewScript(`
local key = KEYS[1]
local limit = tonumber(ARGV[1])
local window_ms = tonumber(ARGV[2])
local now_ms = tonumber(ARGV[3])
local member = ARGV[4]

if now_ms <= 0 then
	local t = redis.call('TIME')
	now_ms = tonumber(t[1]) * 1000 + math.floor(tonumber(t[2]) / 1000)
end

local window_start = now_ms - window_ms
redis.call('ZREMRANGEBYSCORE', key, '-inf', window_start)

local count = redis.call('ZCARD', key)
if count >= limit then
	local oldest = redis.call('ZRANGE', key, 0, 0, 'WITHSCORES')
	local retry_ms = window_ms
	if #oldest >= 2 then
		retry_ms = math.max(1, tonumber(oldest[2]) + window_ms - now_ms)
	end
	return {0, 0, retry_ms, retry_ms}
end

redis.call('ZADD', key, now_ms, member)
redis.call('PEXPIRE', key, window_ms)

local remaining = limit - (count + 1)
local oldest = redis.call('ZRANGE', key, 0, 0, 'WITHSCORES')
local reset_ms = window_ms
if #oldest >= 2 then
	reset_ms = math.max(1, tonumber(oldest[2]) + window_ms - now_ms)
end

return {1, remaining, reset_ms, 0}
`)

// SlidingWindowLimiter implements sliding-window log rate limiting using Redis sorted sets.
type SlidingWindowLimiter struct {
	runner        ScriptRunner
	defaultPolicy Policy
	instanceTag   string
	seq           atomic.Uint64
	now           func() time.Time // nil uses Redis server TIME; non-nil is used for deterministic tests.
}

// NewSlidingWindowLimiter creates a sliding-window rate limiter backed by Redis sorted sets.
func NewSlidingWindowLimiter(runner ScriptRunner, defaultPolicy Policy) (*SlidingWindowLimiter, error) {
	if err := validateRunnerAndPolicy(runner, defaultPolicy); err != nil {
		return nil, err
	}
	return &SlidingWindowLimiter{
		runner:        runner,
		defaultPolicy: defaultPolicy,
		instanceTag:   newInstanceTag(),
	}, nil
}

// Algorithm returns the limiter algorithm name.
func (l *SlidingWindowLimiter) Algorithm() string {
	return AlgorithmSlidingWindow
}

// Allow checks whether a single request for key is permitted under the default policy.
func (l *SlidingWindowLimiter) Allow(ctx context.Context, key string) (bool, error) {
	decision, err := l.AllowDecision(ctx, key, l.defaultPolicy)
	if err != nil {
		return false, err
	}
	return decision.Allowed, nil
}

// AllowDecision evaluates key against policy and returns full rate-limit header metadata.
func (l *SlidingWindowLimiter) AllowDecision(ctx context.Context, key string, policy Policy) (Decision, error) {
	if err := policy.Validate(); err != nil {
		return Decision{}, err
	}
	redisKey, err := buildAlgorithmKey("sliding", key)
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

	// Include per-instance tag so concurrent requests across instances never collide on ZSET member IDs.
	member := fmt.Sprintf("%s-%d-%d", l.instanceTag, now.UnixNano(), l.seq.Add(1))
	res, err := l.runner.EvalScript(
		ctx,
		slidingWindowScript,
		[]string{redisKey},
		policy.Limit,
		policy.Window.Milliseconds(),
		nowMS,
		member,
	)
	if err != nil {
		return Decision{}, err
	}
	return parseScriptDecision(res, now, policy.Limit, policy, AlgorithmSlidingWindow)
}

func newInstanceTag() string {
	var b [4]byte
	if _, err := rand.Read(b[:]); err != nil {
		return fmt.Sprintf("inst-%d", time.Now().UnixNano())
	}
	return hex.EncodeToString(b[:])
}

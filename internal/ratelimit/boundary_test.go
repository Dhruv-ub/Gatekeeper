package ratelimit

import (
	"context"
	"fmt"
	"os"
	"testing"
	"time"

	"github.com/Dhruv-ub/gatekeeper/internal/config"
	"github.com/Dhruv-ub/gatekeeper/internal/redis"
)

func testRedisClient(t *testing.T) *redis.Client {
	t.Helper()
	addr := os.Getenv("REDIS_ADDR")
	if addr == "" {
		addr = "localhost:6379"
	}
	client, err := redis.NewClient(config.Config{
		RedisAddr:         addr,
		RedisDB:           0,
		RedisPoolSize:     10,
		RedisMinIdleConns: 2,
		RedisDialTimeout:  2 * time.Second,
		RedisReadTimeout:  2 * time.Second,
		RedisWriteTimeout: 2 * time.Second,
		RedisPoolTimeout:  2 * time.Second,
		RedisOpTimeout:    2 * time.Second,
	})
	if err != nil {
		t.Fatalf("redis.NewClient failed: %v", err)
	}
	t.Cleanup(func() { _ = client.Close() })

	if err := client.HealthCheck(context.Background()); err != nil {
		t.Fatalf("Redis unavailable at %s: %v", addr, err)
	}
	return client
}

func TestExactMillisecondBoundaries(t *testing.T) {
	client := testRedisClient(t)
	ctx := context.Background()
	runID := fmt.Sprintf("bnd%d", time.Now().UnixNano())

	t.Run("sliding window exact millisecond boundary", func(t *testing.T) {
		policy := Policy{Limit: 2, Window: time.Second}
		lim, err := NewSlidingWindowLimiter(client, policy)
		if err != nil {
			t.Fatalf("NewSlidingWindowLimiter failed: %v", err)
		}

		now := time.UnixMilli(1700000000000)
		lim.now = func() time.Time { return now }

		subject := runID + "_sw"
		t.Cleanup(func() { _, _ = client.Delete(context.Background(), "rate_limit:sliding:"+subject) })

		// t = 0ms -> allowed (remaining=1)
		d1, err := lim.AllowDecision(ctx, subject, policy)
		if err != nil || !d1.Allowed || d1.Remaining != 1 {
			t.Fatalf("t=0ms: got (%+v, %v)", d1, err)
		}

		// t = 500ms -> allowed (remaining=0)
		now = now.Add(500 * time.Millisecond)
		d2, err := lim.AllowDecision(ctx, subject, policy)
		if err != nil || !d2.Allowed || d2.Remaining != 0 {
			t.Fatalf("t=500ms: got (%+v, %v)", d2, err)
		}

		// t = 999ms -> denied with RetryAfter = 1ms
		now = now.Add(499 * time.Millisecond)
		d3, err := lim.AllowDecision(ctx, subject, policy)
		if err != nil || d3.Allowed || d3.RetryAfter != time.Millisecond {
			t.Fatalf("t=999ms: got (%+v, %v), want denied with RetryAfter=1ms", d3, err)
		}

		// t = 1000ms -> first request at t=0ms expires, slot opens!
		now = now.Add(1 * time.Millisecond)
		d4, err := lim.AllowDecision(ctx, subject, policy)
		if err != nil || !d4.Allowed || d4.Remaining != 0 {
			t.Fatalf("t=1000ms: got (%+v, %v), want allowed with remaining=0", d4, err)
		}
	})

	t.Run("token bucket fractional millisecond refill and burst cap", func(t *testing.T) {
		// 10 tokens / 1000ms = 1 token every 100ms, burst = 3.
		policy := Policy{Limit: 10, Window: time.Second, Burst: 3}
		lim, err := NewTokenBucketLimiter(client, policy)
		if err != nil {
			t.Fatalf("NewTokenBucketLimiter failed: %v", err)
		}

		now := time.UnixMilli(1700000000000)
		lim.now = func() time.Time { return now }

		subject := runID + "_tb"
		t.Cleanup(func() { _, _ = client.Delete(context.Background(), "rate_limit:token:"+subject) })

		// Drain burst of 3.
		for i := 0; i < 3; i++ {
			d, err := lim.AllowDecision(ctx, subject, policy)
			if err != nil || !d.Allowed || d.Remaining != 2-i {
				t.Fatalf("drain %d: got (%+v, %v)", i, d, err)
			}
		}

		// t = 99ms -> 0.99 tokens -> denied with RetryAfter = 1ms.
		now = now.Add(99 * time.Millisecond)
		dDeny, err := lim.AllowDecision(ctx, subject, policy)
		if err != nil || dDeny.Allowed || dDeny.RetryAfter != time.Millisecond {
			t.Fatalf("t=99ms: got (%+v, %v), want denied with RetryAfter=1ms", dDeny, err)
		}

		// t = 100ms -> 1.00 token -> allowed, remaining = 0.
		now = now.Add(1 * time.Millisecond)
		dAllow, err := lim.AllowDecision(ctx, subject, policy)
		if err != nil || !dAllow.Allowed || dAllow.Remaining != 0 {
			t.Fatalf("t=100ms: got (%+v, %v), want allowed with remaining=0", dAllow, err)
		}

		// t = +10s -> capped at burst=3, consuming 1 leaves 2.
		now = now.Add(10 * time.Second)
		dCap, err := lim.AllowDecision(ctx, subject, policy)
		if err != nil || !dCap.Allowed || dCap.Remaining != 2 {
			t.Fatalf("t=+10s: got (%+v, %v), want allowed with remaining=2", dCap, err)
		}
	})
}

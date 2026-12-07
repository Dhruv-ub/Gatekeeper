package tests

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"os"
	"testing"
	"time"

	"github.com/Dhruv-ub/gatekeeper/internal/config"
	"github.com/Dhruv-ub/gatekeeper/internal/gateway"
	"github.com/Dhruv-ub/gatekeeper/internal/redis"
)

func redisTestConfig(addr string) config.Config {
	return config.Config{
		Env:                    "test",
		GatewayHost:            "127.0.0.1",
		GatewayPort:            0,
		GatewayReadTimeout:     5 * time.Second,
		GatewayWriteTimeout:    5 * time.Second,
		GatewayIdleTimeout:     10 * time.Second,
		GatewayShutdownTimeout: 2 * time.Second,
		GatewayUpstreamTimeout: 2 * time.Second,
		RedisAddr:              addr,
		RedisDB:                0,
		RedisPoolSize:          10,
		RedisMinIdleConns:      2,
		RedisDialTimeout:       2 * time.Second,
		RedisReadTimeout:       2 * time.Second,
		RedisWriteTimeout:      2 * time.Second,
		RedisPoolTimeout:       2 * time.Second,
		RedisOpTimeout:         2 * time.Second,
	}
}

func TestRedisIntegration(t *testing.T) {
	addr := os.Getenv("REDIS_ADDR")
	if addr == "" {
		addr = "localhost:6379"
	}

	cfg := redisTestConfig(addr)
	client, err := redis.NewClient(cfg)
	if err != nil {
		t.Fatalf("redis.NewClient failed: %v", err)
	}
	defer client.Close()

	ctx := context.Background()
	if err := client.HealthCheck(ctx); err != nil {
		t.Fatalf("Redis unavailable at %s (start with `make redis-up`): %v", addr, err)
	}

	t.Run("key-value lifecycle with safe rate_limit keys", func(t *testing.T) {
		users := []string{"user_101", "user_102", "user_103"}
		keys := make([]string, 0, len(users))

		for _, u := range users {
			k, err := redis.RateLimitKey(u)
			if err != nil {
				t.Fatalf("RateLimitKey(%q) failed: %v", u, err)
			}
			keys = append(keys, k)
		}

		t.Cleanup(func() {
			_, _ = client.Delete(context.Background(), keys...)
		})

		for i, key := range keys {
			val := "remaining:99"
			if i == 1 {
				val = "remaining:50"
			}
			if err := client.Set(ctx, key, val, 30*time.Second); err != nil {
				t.Fatalf("Set(%q) failed: %v", key, err)
			}

			exists, err := client.Exists(ctx, key)
			if err != nil || !exists {
				t.Fatalf("Exists(%q) = (%v, %v), want (true, nil)", key, exists, err)
			}

			got, err := client.Get(ctx, key)
			if err != nil || got != val {
				t.Fatalf("Get(%q) = (%q, %v), want (%q, nil)", key, got, err, val)
			}
		}

		deleted, err := client.Delete(ctx, keys...)
		if err != nil || deleted != int64(len(keys)) {
			t.Fatalf("Delete returned (%d, %v), want (%d, nil)", deleted, err, len(keys))
		}

		if _, err := client.Get(ctx, keys[0]); !errors.Is(err, redis.ErrKeyNotFound) {
			t.Fatalf("Get after Delete error = %v, want ErrKeyNotFound", err)
		}
	})

	t.Run("gateway /health reports ok with live Redis", func(t *testing.T) {
		router, err := gateway.NewRouter(cfg, discardLogger(), gateway.Dependencies{RedisHealth: client})
		if err != nil {
			t.Fatalf("gateway.NewRouter failed: %v", err)
		}

		gw := httptest.NewServer(router)
		defer gw.Close()

		resp, err := http.Get(gw.URL + "/health")
		if err != nil {
			t.Fatalf("GET /health failed: %v", err)
		}
		defer resp.Body.Close()

		if resp.StatusCode != http.StatusOK {
			t.Fatalf("status = %d, want 200", resp.StatusCode)
		}

		var body struct {
			Status string            `json:"status"`
			Checks map[string]string `json:"checks"`
		}
		if err := json.NewDecoder(resp.Body).Decode(&body); err != nil {
			t.Fatalf("decode /health JSON: %v", err)
		}
		if body.Status != "ok" || body.Checks["redis"] != "ok" {
			t.Fatalf("unexpected health payload: %+v", body)
		}
	})

	t.Run("gateway /health reports 503 degraded when Redis is unreachable", func(t *testing.T) {
		badCfg := redisTestConfig("127.0.0.1:6399")
		badCfg.RedisDialTimeout = 200 * time.Millisecond
		badCfg.RedisOpTimeout = 200 * time.Millisecond

		badClient, err := redis.NewClient(badCfg)
		if err != nil {
			t.Fatalf("redis.NewClient failed: %v", err)
		}
		defer badClient.Close()

		router, err := gateway.NewRouter(badCfg, discardLogger(), gateway.Dependencies{RedisHealth: badClient})
		if err != nil {
			t.Fatalf("gateway.NewRouter failed: %v", err)
		}

		gw := httptest.NewServer(router)
		defer gw.Close()

		resp, err := http.Get(gw.URL + "/health")
		if err != nil {
			t.Fatalf("GET /health failed: %v", err)
		}
		defer resp.Body.Close()

		if resp.StatusCode != http.StatusServiceUnavailable {
			t.Fatalf("status = %d, want 503", resp.StatusCode)
		}

		var body struct {
			Status string            `json:"status"`
			Checks map[string]string `json:"checks"`
		}
		if err := json.NewDecoder(resp.Body).Decode(&body); err != nil {
			t.Fatalf("decode /health JSON: %v", err)
		}
		if body.Status != "degraded" || body.Checks["redis"] != "unavailable" {
			t.Fatalf("unexpected degraded health payload: %+v", body)
		}
	})
}

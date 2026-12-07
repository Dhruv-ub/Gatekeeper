package tests

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/Dhruv-ub/gatekeeper/internal/config"
	"github.com/Dhruv-ub/gatekeeper/internal/gateway"
	"github.com/Dhruv-ub/gatekeeper/internal/ratelimit"
	"github.com/Dhruv-ub/gatekeeper/internal/redis"
)

func mustRedisClient(t *testing.T) (*redis.Client, config.Config) {
	t.Helper()
	addr := os.Getenv("REDIS_ADDR")
	if addr == "" {
		addr = "localhost:6379"
	}

	cfg := redisTestConfig(addr)
	client, err := redis.NewClient(cfg)
	if err != nil {
		t.Fatalf("redis.NewClient failed: %v", err)
	}
	t.Cleanup(func() { _ = client.Close() })

	if err := client.HealthCheck(context.Background()); err != nil {
		t.Fatalf("Redis unavailable at %s (start with `make redis-up`): %v", addr, err)
	}
	return client, cfg
}

func TestRateLimiterBoundaryConditions(t *testing.T) {
	client, _ := mustRedisClient(t)
	ctx := context.Background()
	runID := fmt.Sprintf("t%d", time.Now().UnixNano())

	t.Run("fixed window exact limit, isolation, and expiry rollover", func(t *testing.T) {
		policy := ratelimit.Policy{Limit: 3, Window: 150 * time.Millisecond}
		lim, err := ratelimit.NewFixedWindowLimiter(client, policy)
		if err != nil {
			t.Fatalf("NewFixedWindowLimiter failed: %v", err)
		}

		userA := runID + "_fw_user_101"
		userB := runID + "_fw_user_102"
		t.Cleanup(func() {
			_, _ = client.Delete(context.Background(), "rate_limit:fixed:"+userA, "rate_limit:fixed:"+userB)
		})

		// First 3 requests succeed with decreasing remaining counts.
		for i := 0; i < 3; i++ {
			d, err := lim.AllowDecision(ctx, userA, policy)
			if err != nil {
				t.Fatalf("AllowDecision(%d) error: %v", i, err)
			}
			if !d.Allowed || d.Remaining != 2-i {
				t.Fatalf("req %d: got (allowed=%v, remaining=%d), want (true, %d)", i+1, d.Allowed, d.Remaining, 2-i)
			}
		}

		// 4th request at boundary is rejected.
		d4, err := lim.AllowDecision(ctx, userA, policy)
		if err != nil {
			t.Fatalf("AllowDecision(4) error: %v", err)
		}
		if d4.Allowed || d4.Remaining != 0 || d4.RetryAfter <= 0 {
			t.Fatalf("req 4: got %+v, want denied with positive RetryAfter", d4)
		}

		// Independent user B is unaffected.
		dB, err := lim.AllowDecision(ctx, userB, policy)
		if err != nil || !dB.Allowed {
			t.Fatalf("userB should be allowed independently, got (%+v, %v)", dB, err)
		}

		// Wait past fixed window expiry and verify reset.
		time.Sleep(180 * time.Millisecond)
		dReset, err := lim.AllowDecision(ctx, userA, policy)
		if err != nil || !dReset.Allowed || dReset.Remaining != 2 {
			t.Fatalf("after rollover: got (%+v, %v), want allowed with remaining=2", dReset, err)
		}
	})

	t.Run("sliding window partial rollover boundary", func(t *testing.T) {
		policy := ratelimit.Policy{Limit: 3, Window: 240 * time.Millisecond}
		lim, err := ratelimit.NewSlidingWindowLimiter(client, policy)
		if err != nil {
			t.Fatalf("NewSlidingWindowLimiter failed: %v", err)
		}

		user := runID + "_sw_user_101"
		t.Cleanup(func() {
			_, _ = client.Delete(context.Background(), "rate_limit:sliding:"+user)
		})

		// Request 1 at t=0ms.
		d1, err := lim.AllowDecision(ctx, user, policy)
		if err != nil || !d1.Allowed || d1.Remaining != 2 {
			t.Fatalf("req 1 failed: %+v, err=%v", d1, err)
		}

		// Wait 120ms, then send requests 2 and 3.
		time.Sleep(120 * time.Millisecond)
		for i := 0; i < 2; i++ {
			d, err := lim.AllowDecision(ctx, user, policy)
			if err != nil || !d.Allowed {
				t.Fatalf("req %d failed: %+v, err=%v", i+2, d, err)
			}
		}

		// Request 4 immediately should be rejected (3 active in last 240ms).
		d4, err := lim.AllowDecision(ctx, user, policy)
		if err != nil || d4.Allowed || d4.Remaining != 0 {
			t.Fatalf("req 4 expected denial, got (%+v, %v)", d4, err)
		}

		// Wait 140ms (total ~260ms): req 1 has expired while reqs 2 & 3 remain -> exactly 1 slot frees up.
		time.Sleep(140 * time.Millisecond)
		d5, err := lim.AllowDecision(ctx, user, policy)
		if err != nil || !d5.Allowed || d5.Remaining != 0 {
			t.Fatalf("req 5 expected 1 freed slot (remaining=0), got (%+v, %v)", d5, err)
		}
		d6, err := lim.AllowDecision(ctx, user, policy)
		if err != nil || d6.Allowed {
			t.Fatalf("req 6 expected denial because req 2 & 3 still active, got (%+v, %v)", d6, err)
		}
	})

	t.Run("token bucket burst exhaustion, refill, and cap", func(t *testing.T) {
		// Refill 10 tokens per 1s (1 token every 100ms), burst capacity 3.
		policy := ratelimit.Policy{Limit: 10, Window: time.Second, Burst: 3}
		lim, err := ratelimit.NewTokenBucketLimiter(client, policy)
		if err != nil {
			t.Fatalf("NewTokenBucketLimiter failed: %v", err)
		}

		user := runID + "_tb_user_101"
		t.Cleanup(func() {
			_, _ = client.Delete(context.Background(), "rate_limit:token:"+user)
		})

		// Exhaust initial burst of 3.
		for i := 0; i < 3; i++ {
			d, err := lim.AllowDecision(ctx, user, policy)
			if err != nil || !d.Allowed || d.Limit != 3 || d.Remaining != 2-i {
				t.Fatalf("burst req %d: got (%+v, %v), want allowed remaining=%d", i+1, d, err, 2-i)
			}
		}

		// Empty bucket denies 4th request.
		d4, err := lim.AllowDecision(ctx, user, policy)
		if err != nil || d4.Allowed || d4.RetryAfter <= 0 {
			t.Fatalf("req 4 expected denial, got (%+v, %v)", d4, err)
		}

		// Wait 130ms -> at least 1 token refilled.
		time.Sleep(130 * time.Millisecond)
		d5, err := lim.AllowDecision(ctx, user, policy)
		if err != nil || !d5.Allowed {
			t.Fatalf("req 5 after refill failed: (%+v, %v)", d5, err)
		}

		// Wait 500ms -> bucket refills to burst cap (3), never exceeding 3.
		time.Sleep(500 * time.Millisecond)
		dCap, err := lim.AllowDecision(ctx, user, policy)
		if err != nil || !dCap.Allowed || dCap.Remaining != 2 {
			t.Fatalf("after cap refill: got (%+v, %v), want allowed remaining=2", dCap, err)
		}
	})
}

func TestGatewayRateLimitHTTPAndConcurrency(t *testing.T) {
	client, baseCfg := mustRedisClient(t)
	runID := fmt.Sprintf("http%d", time.Now().UnixNano())

	algorithms := []string{
		ratelimit.AlgorithmFixedWindow,
		ratelimit.AlgorithmSlidingWindow,
		ratelimit.AlgorithmTokenBucket,
	}

	for _, algo := range algorithms {
		t.Run(algo, func(t *testing.T) {
			defaultPolicy := ratelimit.Policy{Limit: 10, Window: 10 * time.Second, Burst: 10}
			lim, err := ratelimit.NewLimiter(algo, client, defaultPolicy)
			if err != nil {
				t.Fatalf("NewLimiter(%s) failed: %v", algo, err)
			}

			userRestricted := runID + "_" + algo + "_u101"
			userGenerous := runID + "_" + algo + "_u102"
			userConcurrent := runID + "_" + algo + "_conc"

			algoTag := map[string]string{
				ratelimit.AlgorithmFixedWindow:   "fixed",
				ratelimit.AlgorithmSlidingWindow: "sliding",
				ratelimit.AlgorithmTokenBucket:   "token",
			}[algo]
			t.Cleanup(func() {
				_, _ = client.Delete(
					context.Background(),
					"rate_limit:"+algoTag+":"+userRestricted,
					"rate_limit:"+algoTag+":"+userGenerous,
					"rate_limit:"+algoTag+":"+userConcurrent,
				)
			})

			cfg := baseCfg
			cfg.RateLimitEnabled = true
			cfg.RateLimitAlgorithm = algo
			cfg.RateLimitDefaultLimit = defaultPolicy.Limit
			cfg.RateLimitDefaultWindow = defaultPolicy.Window
			cfg.RateLimitDefaultBurst = defaultPolicy.Burst
			cfg.RateLimitFailOpen = false
			cfg.RateLimitUserPolicies = map[string]config.RateLimitPolicyConfig{
				userRestricted: {Limit: 2, Window: 10 * time.Second, Burst: 2},
				userGenerous:   {Limit: 5, Window: 10 * time.Second, Burst: 5},
			}

			router, err := gateway.NewRouter(cfg, discardLogger(), gateway.Dependencies{
				RedisHealth: client,
				RateLimiter: lim,
			})
			if err != nil {
				t.Fatalf("gateway.NewRouter failed: %v", err)
			}

			gw := httptest.NewServer(router)
			defer gw.Close()
			httpClient := &http.Client{Timeout: 2 * time.Second}

			// Per-user limit=2 enforced with HTTP 429 and rate-limit headers.
			for i := 1; i <= 3; i++ {
				req, _ := http.NewRequest(http.MethodGet, gw.URL+"/api/v1/test", nil)
				req.Header.Set("X-User-ID", userRestricted)
				resp, err := httpClient.Do(req)
				if err != nil {
					t.Fatalf("request %d failed: %v", i, err)
				}

				if i <= 2 {
					if resp.StatusCode != http.StatusOK {
						_ = resp.Body.Close()
						t.Fatalf("req %d status = %d, want 200", i, resp.StatusCode)
					}
					if resp.Header.Get("X-RateLimit-Limit") != "2" {
						t.Errorf("X-RateLimit-Limit = %q, want 2", resp.Header.Get("X-RateLimit-Limit"))
					}
					if resp.Header.Get("X-RateLimit-Reset") == "" || resp.Header.Get("X-RateLimit-Policy") == "" {
						t.Errorf("missing expected rate-limit headers")
					}
				} else {
					if resp.StatusCode != http.StatusTooManyRequests {
						_ = resp.Body.Close()
						t.Fatalf("req 3 status = %d, want 429", resp.StatusCode)
					}
					if resp.Header.Get("Retry-After") == "" {
						t.Errorf("expected Retry-After header on 429")
					}
					if resp.Header.Get("X-RateLimit-Remaining") != "0" {
						t.Errorf("X-RateLimit-Remaining = %q, want 0", resp.Header.Get("X-RateLimit-Remaining"))
					}
					var errBody map[string]any
					if err := json.NewDecoder(resp.Body).Decode(&errBody); err != nil {
						t.Errorf("invalid 429 JSON: %v", err)
					} else if errBody["error"] != "rate_limit_exceeded" {
						t.Errorf("429 error = %v, want rate_limit_exceeded", errBody["error"])
					}
				}
				_ = resp.Body.Close()
			}

			// Different user with higher limit (5) still passes 5 times.
			for i := 1; i <= 5; i++ {
				req, _ := http.NewRequest(http.MethodGet, gw.URL+"/api/v1/test", nil)
				req.Header.Set("X-User-ID", userGenerous)
				resp, err := httpClient.Do(req)
				if err != nil {
					t.Fatalf("generous user req %d failed: %v", i, err)
				}
				_ = resp.Body.Close()
				if resp.StatusCode != http.StatusOK {
					t.Fatalf("generous user req %d status = %d, want 200", i, resp.StatusCode)
				}
			}

			// /health stays exempt from rate limiting.
			healthResp, err := httpClient.Get(gw.URL + "/health")
			if err != nil {
				t.Fatalf("GET /health failed: %v", err)
			}
			_ = healthResp.Body.Close()
			if healthResp.StatusCode != http.StatusOK {
				t.Fatalf("/health status = %d, want 200", healthResp.StatusCode)
			}

			// Concurrency atomicity check: 40 concurrent requests for default limit=10 -> exactly 10 OK, 30 429.
			const totalRequests = 40
			var okCount, blockedCount atomic.Int32
			var wg sync.WaitGroup
			startGate := make(chan struct{})

			for i := 0; i < totalRequests; i++ {
				wg.Add(1)
				go func() {
					defer wg.Done()
					<-startGate
					req, _ := http.NewRequest(http.MethodGet, gw.URL+"/api/v1/test", nil)
					req.Header.Set("X-User-ID", userConcurrent)
					resp, err := httpClient.Do(req)
					if err != nil {
						t.Errorf("concurrent request error: %v", err)
						return
					}
					_ = resp.Body.Close()
					switch resp.StatusCode {
					case http.StatusOK:
						okCount.Add(1)
					case http.StatusTooManyRequests:
						blockedCount.Add(1)
					default:
						t.Errorf("unexpected status %d", resp.StatusCode)
					}
				}()
			}

			close(startGate)
			wg.Wait()

			if gotOK := okCount.Load(); gotOK != 10 {
				t.Fatalf("%s concurrent allowed = %d, want exactly 10", algo, gotOK)
			}
			if gotBlocked := blockedCount.Load(); gotBlocked != 30 {
				t.Fatalf("%s concurrent 429s = %d, want exactly 30", algo, gotBlocked)
			}
		})
	}
}

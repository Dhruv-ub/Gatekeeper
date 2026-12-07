package tests

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"os"
	"strconv"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/Dhruv-ub/gatekeeper/internal/gateway"
	"github.com/Dhruv-ub/gatekeeper/internal/ratelimit"
	"github.com/Dhruv-ub/gatekeeper/internal/redis"
)

type gatewayInstance struct {
	id     string
	server *httptest.Server
	client *redis.Client
}

func startGatewayCluster(
	t *testing.T,
	count int,
	redisAddr string,
	upstreamURL string,
	algo string,
	policy ratelimit.Policy,
	failOpen bool,
) []*gatewayInstance {
	t.Helper()

	instances := make([]*gatewayInstance, 0, count)
	for i := 1; i <= count; i++ {
		id := fmt.Sprintf("gateway-%d", i)
		cfg := redisTestConfig(redisAddr)
		cfg.InstanceID = id
		cfg.UpstreamURL = upstreamURL
		cfg.RedisMaxRetries = 0
		cfg.RateLimitEnabled = true
		cfg.RateLimitAlgorithm = algo
		cfg.RateLimitDefaultLimit = policy.Limit
		cfg.RateLimitDefaultWindow = policy.Window
		cfg.RateLimitDefaultBurst = policy.EffectiveBurst()
		cfg.RateLimitFailOpen = failOpen

		rc, err := redis.NewClient(cfg)
		if err != nil {
			t.Fatalf("redis.NewClient(%s) failed: %v", id, err)
		}

		lim, err := ratelimit.NewLimiter(algo, rc, policy)
		if err != nil {
			_ = rc.Close()
			t.Fatalf("ratelimit.NewLimiter(%s) failed: %v", id, err)
		}

		router, err := gateway.NewRouter(cfg, discardLogger(), gateway.Dependencies{
			RedisHealth: rc,
			RateLimiter: lim,
		})
		if err != nil {
			_ = rc.Close()
			t.Fatalf("gateway.NewRouter(%s) failed: %v", id, err)
		}

		srv := httptest.NewServer(router)
		inst := &gatewayInstance{
			id:     id,
			server: srv,
			client: rc,
		}
		t.Cleanup(func() {
			srv.Close()
			_ = rc.Close()
		})
		instances = append(instances, inst)
	}
	return instances
}

func cleanupRateLimitKeys(t *testing.T, client *redis.Client, algo, subject string) {
	t.Helper()
	tag := map[string]string{
		ratelimit.AlgorithmFixedWindow:   "fixed",
		ratelimit.AlgorithmSlidingWindow: "sliding",
		ratelimit.AlgorithmTokenBucket:   "token",
	}[algo]
	t.Cleanup(func() {
		_, _ = client.Delete(context.Background(), "rate_limit:"+tag+":"+subject)
	})
}

func TestMultiInstanceCrossConsistency(t *testing.T) {
	sharedRedis, _ := mustRedisClient(t)
	runID := fmt.Sprintf("mi%d", time.Now().UnixNano())

	var backendHits atomic.Int32
	backend := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		backendHits.Add(1)
		w.WriteHeader(http.StatusOK)
		_, _ = w.Write([]byte("ok"))
	}))
	defer backend.Close()

	algorithms := []string{
		ratelimit.AlgorithmFixedWindow,
		ratelimit.AlgorithmSlidingWindow,
		ratelimit.AlgorithmTokenBucket,
	}

	for _, algo := range algorithms {
		t.Run(algo, func(t *testing.T) {
			backendHits.Store(0)
			policy := ratelimit.Policy{Limit: 6, Window: 10 * time.Second, Burst: 6}
			cluster := startGatewayCluster(t, 3, sharedRedisAddr(), backend.URL, algo, policy, false)

			userA := runID + "_" + algo + "_userA"
			userB := runID + "_" + algo + "_userB"
			cleanupRateLimitKeys(t, sharedRedis, algo, userA)
			cleanupRateLimitKeys(t, sharedRedis, algo, userB)

			httpClient := &http.Client{Timeout: 2 * time.Second}

			// Round-robin 6 requests across 3 instances; remaining must decrement monotonically from 5 to 0.
			for i := 0; i < 6; i++ {
				inst := cluster[i%len(cluster)]
				req, _ := http.NewRequest(http.MethodGet, inst.server.URL+"/proxy/orders", nil)
				req.Header.Set("X-User-ID", userA)

				resp, err := httpClient.Do(req)
				if err != nil {
					t.Fatalf("req %d to %s failed: %v", i+1, inst.id, err)
				}
				_ = resp.Body.Close()

				if resp.StatusCode != http.StatusOK {
					t.Fatalf("req %d to %s status = %d, want 200", i+1, inst.id, resp.StatusCode)
				}
				if gotInst := resp.Header.Get("X-Gatekeeper-Instance"); gotInst != inst.id {
					t.Errorf("X-Gatekeeper-Instance = %q, want %q", gotInst, inst.id)
				}
				wantRemaining := strconv.Itoa(5 - i)
				if gotRem := resp.Header.Get("X-RateLimit-Remaining"); gotRem != wantRemaining {
					t.Errorf("req %d (%s) X-RateLimit-Remaining = %q, want %q", i+1, inst.id, gotRem, wantRemaining)
				}
			}

			// 7th request hitting any instance (e.g. gateway-2) must be rejected with 429.
			req7, _ := http.NewRequest(http.MethodGet, cluster[1].server.URL+"/proxy/orders", nil)
			req7.Header.Set("X-User-ID", userA)
			resp7, err := httpClient.Do(req7)
			if err != nil {
				t.Fatalf("req 7 failed: %v", err)
			}
			_ = resp7.Body.Close()
			if resp7.StatusCode != http.StatusTooManyRequests {
				t.Fatalf("req 7 status = %d, want 429", resp7.StatusCode)
			}
			if resp7.Header.Get("Retry-After") == "" {
				t.Errorf("expected Retry-After header on 429")
			}

			// Independent user B is unaffected on gateway-3.
			reqB, _ := http.NewRequest(http.MethodGet, cluster[2].server.URL+"/proxy/orders", nil)
			reqB.Header.Set("X-User-ID", userB)
			respB, err := httpClient.Do(reqB)
			if err != nil {
				t.Fatalf("userB req failed: %v", err)
			}
			_ = respB.Body.Close()
			if respB.StatusCode != http.StatusOK {
				t.Fatalf("userB status = %d, want 200", respB.StatusCode)
			}

			if gotHits := backendHits.Load(); gotHits != 7 {
				t.Fatalf("backend hits = %d, want 7 (6 for userA + 1 for userB)", gotHits)
			}
		})
	}
}

func TestMultiInstanceGlobalConcurrency(t *testing.T) {
	sharedRedis, _ := mustRedisClient(t)
	runID := fmt.Sprintf("mc%d", time.Now().UnixNano())

	var backendHits atomic.Int32
	backend := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		backendHits.Add(1)
		w.WriteHeader(http.StatusOK)
	}))
	defer backend.Close()

	algorithms := []string{
		ratelimit.AlgorithmFixedWindow,
		ratelimit.AlgorithmSlidingWindow,
		ratelimit.AlgorithmTokenBucket,
	}

	for _, algo := range algorithms {
		t.Run(algo, func(t *testing.T) {
			backendHits.Store(0)
			const globalLimit = 15
			const perInstanceRequests = 20 // 3 instances * 20 = 60 concurrent requests

			policy := ratelimit.Policy{Limit: globalLimit, Window: 10 * time.Second, Burst: globalLimit}
			cluster := startGatewayCluster(t, 3, sharedRedisAddr(), backend.URL, algo, policy, false)

			subject := runID + "_" + algo + "_global"
			cleanupRateLimitKeys(t, sharedRedis, algo, subject)

			httpClient := &http.Client{Timeout: 3 * time.Second}
			var okCount, deniedCount atomic.Int32
			var wg sync.WaitGroup
			startGate := make(chan struct{})

			for _, inst := range cluster {
				for j := 0; j < perInstanceRequests; j++ {
					wg.Add(1)
					go func(targetURL string) {
						defer wg.Done()
						<-startGate

						req, _ := http.NewRequest(http.MethodGet, targetURL+"/proxy/work", nil)
						req.Header.Set("X-User-ID", subject)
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
							deniedCount.Add(1)
						default:
							t.Errorf("unexpected status %d", resp.StatusCode)
						}
					}(inst.server.URL)
				}
			}

			close(startGate)
			wg.Wait()

			if gotOK := okCount.Load(); gotOK != globalLimit {
				t.Fatalf("%s global concurrent allowed = %d, want exactly %d", algo, gotOK, globalLimit)
			}
			wantDenied := int32(len(cluster)*perInstanceRequests - globalLimit)
			if gotDenied := deniedCount.Load(); gotDenied != wantDenied {
				t.Fatalf("%s global concurrent 429s = %d, want exactly %d", algo, gotDenied, wantDenied)
			}
			if gotHits := backendHits.Load(); gotHits != globalLimit {
				t.Fatalf("%s backend hits = %d, want exactly %d", algo, gotHits, globalLimit)
			}
		})
	}
}

// controllableTCPProxy forwards TCP traffic to targetAddr and can simulate network outages and recovery on the same port.
type controllableTCPProxy struct {
	listenAddr string
	targetAddr string

	mu       sync.Mutex
	listener net.Listener
	conns    map[net.Conn]struct{}
	wg       sync.WaitGroup
}

func newControllableTCPProxy(t *testing.T, targetAddr string) *controllableTCPProxy {
	t.Helper()
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatalf("failed to allocate proxy port: %v", err)
	}
	p := &controllableTCPProxy{
		listenAddr: ln.Addr().String(),
		targetAddr: targetAddr,
		listener:   ln,
		conns:      make(map[net.Conn]struct{}),
	}
	p.startAcceptLoop(ln)
	t.Cleanup(p.Stop)
	return p
}

func (p *controllableTCPProxy) startAcceptLoop(ln net.Listener) {
	p.wg.Add(1)
	go func() {
		defer p.wg.Done()
		for {
			clientConn, err := ln.Accept()
			if err != nil {
				if errors.Is(err, net.ErrClosed) {
					return
				}
				return
			}
			p.wg.Add(1)
			go p.handleConn(clientConn)
		}
	}()
}

func (p *controllableTCPProxy) handleConn(clientConn net.Conn) {
	defer p.wg.Done()

	upstreamConn, err := net.DialTimeout("tcp", p.targetAddr, time.Second)
	if err != nil {
		_ = clientConn.Close()
		return
	}

	p.mu.Lock()
	if p.listener == nil {
		p.mu.Unlock()
		_ = clientConn.Close()
		_ = upstreamConn.Close()
		return
	}
	p.conns[clientConn] = struct{}{}
	p.conns[upstreamConn] = struct{}{}
	p.mu.Unlock()

	cleanup := func() {
		p.mu.Lock()
		delete(p.conns, clientConn)
		delete(p.conns, upstreamConn)
		p.mu.Unlock()
		_ = clientConn.Close()
		_ = upstreamConn.Close()
	}

	var copyWG sync.WaitGroup
	copyWG.Add(2)
	go func() {
		defer copyWG.Done()
		_, _ = io.Copy(upstreamConn, clientConn)
		_ = upstreamConn.Close()
	}()
	go func() {
		defer copyWG.Done()
		_, _ = io.Copy(clientConn, upstreamConn)
		_ = clientConn.Close()
	}()
	copyWG.Wait()
	cleanup()
}

func (p *controllableTCPProxy) Stop() {
	p.mu.Lock()
	ln := p.listener
	p.listener = nil
	for c := range p.conns {
		_ = c.Close()
	}
	p.mu.Unlock()

	if ln != nil {
		_ = ln.Close()
	}
	p.wg.Wait()
}

func (p *controllableTCPProxy) Restart() error {
	p.mu.Lock()
	defer p.mu.Unlock()
	if p.listener != nil {
		return nil
	}
	ln, err := net.Listen("tcp", p.listenAddr)
	if err != nil {
		return err
	}
	p.listener = ln
	p.startAcceptLoop(ln)
	return nil
}

func TestMultiInstanceRedisOutageAndRecovery(t *testing.T) {
	sharedRedis, _ := mustRedisClient(t)
	runID := fmt.Sprintf("outage%d", time.Now().UnixNano())

	var backendHits atomic.Int32
	backend := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		backendHits.Add(1)
		w.WriteHeader(http.StatusOK)
	}))
	defer backend.Close()

	tcpProxy := newControllableTCPProxy(t, sharedRedisAddr())
	policy := ratelimit.Policy{Limit: 4, Window: 10 * time.Second, Burst: 4}

	// Override short Redis timeouts on outage-test instances for fast deterministic failure.
	makeCluster := func(failOpen bool) []*gatewayInstance {
		instances := make([]*gatewayInstance, 0, 2)
		for i := 1; i <= 2; i++ {
			id := fmt.Sprintf("gw-open-%d", i)
			if !failOpen {
				id = fmt.Sprintf("gw-closed-%d", i)
			}
			cfg := redisTestConfig(tcpProxy.listenAddr)
			cfg.InstanceID = id
			cfg.UpstreamURL = backend.URL
			cfg.RedisDialTimeout = 150 * time.Millisecond
			cfg.RedisReadTimeout = 150 * time.Millisecond
			cfg.RedisWriteTimeout = 150 * time.Millisecond
			cfg.RedisPoolTimeout = 150 * time.Millisecond
			cfg.RedisOpTimeout = 200 * time.Millisecond
			cfg.RedisMaxRetries = 0
			cfg.RateLimitEnabled = true
			cfg.RateLimitAlgorithm = ratelimit.AlgorithmTokenBucket
			cfg.RateLimitDefaultLimit = policy.Limit
			cfg.RateLimitDefaultWindow = policy.Window
			cfg.RateLimitDefaultBurst = policy.Burst
			cfg.RateLimitFailOpen = failOpen

			rc, err := redis.NewClient(cfg)
			if err != nil {
				t.Fatalf("redis.NewClient(%s) failed: %v", id, err)
			}
			lim, err := ratelimit.NewLimiter(cfg.RateLimitAlgorithm, rc, policy)
			if err != nil {
				_ = rc.Close()
				t.Fatalf("NewLimiter(%s) failed: %v", id, err)
			}
			router, err := gateway.NewRouter(cfg, discardLogger(), gateway.Dependencies{
				RedisHealth: rc,
				RateLimiter: lim,
			})
			if err != nil {
				_ = rc.Close()
				t.Fatalf("NewRouter(%s) failed: %v", id, err)
			}
			srv := httptest.NewServer(router)
			t.Cleanup(func() {
				srv.Close()
				_ = rc.Close()
			})
			instances = append(instances, &gatewayInstance{id: id, server: srv, client: rc})
		}
		return instances
	}

	openCluster := makeCluster(true)
	closedCluster := makeCluster(false)

	userOpen := runID + "_open"
	userRecovered := runID + "_recovered"
	cleanupRateLimitKeys(t, sharedRedis, ratelimit.AlgorithmTokenBucket, userOpen)
	cleanupRateLimitKeys(t, sharedRedis, ratelimit.AlgorithmTokenBucket, userRecovered)

	httpClient := &http.Client{Timeout: 2 * time.Second}

	// Phase A: Healthy Redis enforces shared limit across openCluster.
	for i := 0; i < 4; i++ {
		inst := openCluster[i%2]
		req, _ := http.NewRequest(http.MethodGet, inst.server.URL+"/proxy/data", nil)
		req.Header.Set("X-User-ID", userOpen)
		resp, err := httpClient.Do(req)
		if err != nil {
			t.Fatalf("healthy req %d failed: %v", i+1, err)
		}
		_ = resp.Body.Close()
		if resp.StatusCode != http.StatusOK {
			t.Fatalf("healthy req %d status = %d, want 200", i+1, resp.StatusCode)
		}
	}
	reqBlocked, _ := http.NewRequest(http.MethodGet, openCluster[1].server.URL+"/proxy/data", nil)
	reqBlocked.Header.Set("X-User-ID", userOpen)
	respBlocked, err := httpClient.Do(reqBlocked)
	if err != nil {
		t.Fatalf("healthy blocked req failed: %v", err)
	}
	_ = respBlocked.Body.Close()
	if respBlocked.StatusCode != http.StatusTooManyRequests {
		t.Fatalf("healthy 5th req status = %d, want 429", respBlocked.StatusCode)
	}

	// Phase B: Simulate Redis outage.
	tcpProxy.Stop()

	// Both fail-open instances report 503 on /health, yet bypass rate-limit error to serve traffic.
	for _, inst := range openCluster {
		hResp, err := httpClient.Get(inst.server.URL + "/health")
		if err != nil {
			t.Fatalf("outage /health (%s) failed: %v", inst.id, err)
		}
		_ = hResp.Body.Close()
		if hResp.StatusCode != http.StatusServiceUnavailable {
			t.Fatalf("outage /health (%s) status = %d, want 503", inst.id, hResp.StatusCode)
		}

		req, _ := http.NewRequest(http.MethodGet, inst.server.URL+"/proxy/data", nil)
		req.Header.Set("X-User-ID", userOpen)
		resp, err := httpClient.Do(req)
		if err != nil {
			t.Fatalf("fail-open outage req (%s) failed: %v", inst.id, err)
		}
		_ = resp.Body.Close()
		if resp.StatusCode != http.StatusOK {
			t.Fatalf("fail-open outage req (%s) status = %d, want 200", inst.id, resp.StatusCode)
		}
		if got := resp.Header.Get("X-RateLimit-Bypass"); got != "redis-error" {
			t.Errorf("fail-open (%s) X-RateLimit-Bypass = %q, want redis-error", inst.id, got)
		}
	}

	// Fail-closed instances return 503 rate_limiter_unavailable during Redis outage.
	hitsBeforeClosed := backendHits.Load()
	for _, inst := range closedCluster {
		req, _ := http.NewRequest(http.MethodGet, inst.server.URL+"/proxy/data", nil)
		req.Header.Set("X-User-ID", userOpen)
		resp, err := httpClient.Do(req)
		if err != nil {
			t.Fatalf("fail-closed outage req (%s) failed: %v", inst.id, err)
		}
		var errBody map[string]any
		_ = json.NewDecoder(resp.Body).Decode(&errBody)
		_ = resp.Body.Close()

		if resp.StatusCode != http.StatusServiceUnavailable {
			t.Fatalf("fail-closed outage req (%s) status = %d, want 503", inst.id, resp.StatusCode)
		}
		if errBody["error"] != "rate_limiter_unavailable" {
			t.Errorf("fail-closed (%s) error = %v, want rate_limiter_unavailable", inst.id, errBody["error"])
		}
	}
	if backendHits.Load() != hitsBeforeClosed {
		t.Fatalf("fail-closed outage requests should not reach backend")
	}

	// Phase C: Recover Redis connectivity and verify automatic recovery without restarting gateways.
	if err := tcpProxy.Restart(); err != nil {
		t.Fatalf("failed to restart Redis TCP proxy: %v", err)
	}

	for _, inst := range openCluster {
		hResp, err := httpClient.Get(inst.server.URL + "/health")
		if err != nil {
			t.Fatalf("recovered /health (%s) failed: %v", inst.id, err)
		}
		_ = hResp.Body.Close()
		if hResp.StatusCode != http.StatusOK {
			t.Fatalf("recovered /health (%s) status = %d, want 200", inst.id, hResp.StatusCode)
		}
	}

	// Shared rate limiting resumes enforcing global limit across recovered instances.
	for i := 0; i < 4; i++ {
		inst := openCluster[i%2]
		req, _ := http.NewRequest(http.MethodGet, inst.server.URL+"/proxy/data", nil)
		req.Header.Set("X-User-ID", userRecovered)
		resp, err := httpClient.Do(req)
		if err != nil {
			t.Fatalf("recovered req %d failed: %v", i+1, err)
		}
		_ = resp.Body.Close()
		if resp.StatusCode != http.StatusOK {
			t.Fatalf("recovered req %d status = %d, want 200", i+1, resp.StatusCode)
		}
	}
	reqRecDenied, _ := http.NewRequest(http.MethodGet, openCluster[0].server.URL+"/proxy/data", nil)
	reqRecDenied.Header.Set("X-User-ID", userRecovered)
	respRecDenied, err := httpClient.Do(reqRecDenied)
	if err != nil {
		t.Fatalf("recovered 5th req failed: %v", err)
	}
	_ = respRecDenied.Body.Close()
	if respRecDenied.StatusCode != http.StatusTooManyRequests {
		t.Fatalf("recovered 5th req status = %d, want 429", respRecDenied.StatusCode)
	}
}

func sharedRedisAddr() string {
	if addr := os.Getenv("REDIS_ADDR"); addr != "" {
		return addr
	}
	return "localhost:6379"
}

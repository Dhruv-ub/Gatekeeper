// Package metrics provides the gateway's Prometheus exposition and runtime
// instrumentation without introducing a process-wide mutable registry.
package metrics

import (
	"context"
	"fmt"
	"io"
	"net/http"
	"sort"
	"strconv"
	"strings"
	"sync"
	"time"
)

const (
	requestsMetric = "gatekeeper_gateway_requests_total"
	durationMetric = "gatekeeper_gateway_request_duration_seconds"
	redisMetric    = "gatekeeper_redis_health"
	checksMetric   = "gatekeeper_redis_health_checks_total"
)

var histogramBuckets = []float64{0.005, 0.01, 0.025, 0.05, 0.1, 0.25, 0.5, 1, 2.5, 5, 10}

type requestKey struct {
	method string
	route  string
	status string
}

type durationKey struct {
	method string
	route  string
}

type histogram struct {
	buckets []uint64
	count   uint64
	sum     float64
}

// Metrics is a concurrency-safe, process-local metrics registry for one
// gateway instance. Labels are intentionally limited to route templates,
// methods, status codes, and the configured instance ID.
type Metrics struct {
	instanceID string

	mu               sync.RWMutex
	requests         map[requestKey]uint64
	durations        map[durationKey]*histogram
	redisHealth      bool
	redisHealthKnown bool
	redisChecks      map[string]uint64
}

// New creates an isolated metrics registry. Isolated registries keep tests and
// multiple gateway instances from registering duplicate global collectors.
func New(instanceID string) *Metrics {
	return &Metrics{
		instanceID:  instanceID,
		requests:    make(map[requestKey]uint64),
		durations:   make(map[durationKey]*histogram),
		redisChecks: make(map[string]uint64),
	}
}

// ObserveRequest records one completed gateway request.
func (m *Metrics) ObserveRequest(method, route string, statusCode int, duration time.Duration) {
	if m == nil {
		return
	}
	if method == "" {
		method = "UNKNOWN"
	}
	if route == "" {
		route = "unmatched"
	}
	if duration < 0 {
		duration = 0
	}

	m.mu.Lock()
	defer m.mu.Unlock()
	m.requests[requestKey{method: method, route: route, status: strconv.Itoa(statusCode)}]++
	key := durationKey{method: method, route: route}
	h := m.durations[key]
	if h == nil {
		h = &histogram{buckets: make([]uint64, len(histogramBuckets))}
		m.durations[key] = h
	}
	seconds := duration.Seconds()
	h.count++
	h.sum += seconds
	for i, bound := range histogramBuckets {
		if seconds <= bound {
			h.buckets[i]++
		}
	}
}

// SetRedisHealth records the most recent Redis probe result.
func (m *Metrics) SetRedisHealth(healthy bool) {
	if m == nil {
		return
	}
	m.mu.Lock()
	m.redisHealth = healthy
	m.redisHealthKnown = true
	m.mu.Unlock()
}

// ObserveRedisHealthCheck records a Redis health probe and updates the gauge.
func (m *Metrics) ObserveRedisHealthCheck(healthy bool) {
	if m == nil {
		return
	}
	m.mu.Lock()
	status := "unhealthy"
	if healthy {
		status = "healthy"
	}
	m.redisChecks[status]++
	m.redisHealth = healthy
	m.redisHealthKnown = true
	m.mu.Unlock()
}

// Handler exposes metrics in Prometheus text exposition format.
func (m *Metrics) Handler() http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Content-Type", "text/plain; version=0.0.4; charset=utf-8")
		if err := m.writePrometheus(w); err != nil {
			return
		}
	})
}

// HealthChecker is the small interface needed by StartRedisHealthProbe.
type HealthChecker interface {
	HealthCheck(context.Context) error
}

// StartRedisHealthProbe keeps the Redis health gauge current even when nobody
// is polling /health. The caller owns ctx and should cancel it during shutdown.
func StartRedisHealthProbe(ctx context.Context, checker HealthChecker, m *Metrics, interval time.Duration) {
	if ctx == nil || checker == nil || m == nil {
		return
	}
	if interval <= 0 {
		interval = 15 * time.Second
	}

	go func() {
		probe := func() {
			probeCtx, cancel := context.WithTimeout(ctx, interval)
			err := checker.HealthCheck(probeCtx)
			cancel()
			m.ObserveRedisHealthCheck(err == nil)
		}

		probe()
		ticker := time.NewTicker(interval)
		defer ticker.Stop()
		for {
			select {
			case <-ctx.Done():
				return
			case <-ticker.C:
				probe()
			}
		}
	}()
}

func (m *Metrics) writePrometheus(w io.Writer) error {
	m.mu.RLock()
	defer m.mu.RUnlock()

	write := func(format string, args ...any) error {
		_, err := fmt.Fprintf(w, format, args...)
		return err
	}
	if err := write("# HELP %s Total number of HTTP requests handled by the gateway.\n# TYPE %s counter\n", requestsMetric, requestsMetric); err != nil {
		return err
	}
	requestKeys := make([]requestKey, 0, len(m.requests))
	for key := range m.requests {
		requestKeys = append(requestKeys, key)
	}
	sort.Slice(requestKeys, func(i, j int) bool {
		return requestKeys[i].method+requestKeys[i].route+requestKeys[i].status < requestKeys[j].method+requestKeys[j].route+requestKeys[j].status
	})
	for _, key := range requestKeys {
		if err := write("%s{instance_id=\"%s\",method=\"%s\",route=\"%s\",status_code=\"%s\"} %d\n", requestsMetric, escape(m.instanceID), escape(key.method), escape(key.route), escape(key.status), m.requests[key]); err != nil {
			return err
		}
	}

	if err := write("# HELP %s HTTP request latency in seconds.\n# TYPE %s histogram\n", durationMetric, durationMetric); err != nil {
		return err
	}
	durationKeys := make([]durationKey, 0, len(m.durations))
	for key := range m.durations {
		durationKeys = append(durationKeys, key)
	}
	sort.Slice(durationKeys, func(i, j int) bool {
		return durationKeys[i].method+durationKeys[i].route < durationKeys[j].method+durationKeys[j].route
	})
	for _, key := range durationKeys {
		h := m.durations[key]
		for i, bound := range histogramBuckets {
			if err := write("%s_bucket{instance_id=\"%s\",method=\"%s\",route=\"%s\",le=\"%s\"} %d\n", durationMetric, escape(m.instanceID), escape(key.method), escape(key.route), strconv.FormatFloat(bound, 'g', -1, 64), h.buckets[i]); err != nil {
				return err
			}
		}
		if err := write("%s_bucket{instance_id=\"%s\",method=\"%s\",route=\"%s\",le=\"+Inf\"} %d\n%s_sum{instance_id=\"%s\",method=\"%s\",route=\"%s\"} %s\n%s_count{instance_id=\"%s\",method=\"%s\",route=\"%s\"} %d\n", durationMetric, escape(m.instanceID), escape(key.method), escape(key.route), h.count, durationMetric, escape(m.instanceID), escape(key.method), escape(key.route), strconv.FormatFloat(h.sum, 'g', -1, 64), durationMetric, escape(m.instanceID), escape(key.method), escape(key.route), h.count); err != nil {
			return err
		}
	}

	if err := write("# HELP %s Redis health status (1 healthy, 0 unhealthy).\n# TYPE %s gauge\n%s{instance_id=\"%s\"} %d\n", redisMetric, redisMetric, redisMetric, escape(m.instanceID), boolValue(m.redisHealthKnown && m.redisHealth)); err != nil {
		return err
	}
	if err := write("# HELP %s Redis health probes by result.\n# TYPE %s counter\n", checksMetric, checksMetric); err != nil {
		return err
	}
	for _, status := range []string{"healthy", "unhealthy"} {
		if err := write("%s{instance_id=\"%s\",status=\"%s\"} %d\n", checksMetric, escape(m.instanceID), status, m.redisChecks[status]); err != nil {
			return err
		}
	}
	return nil
}

func boolValue(value bool) int {
	if value {
		return 1
	}
	return 0
}

func escape(value string) string {
	return strings.NewReplacer(`\`, `\\`, `"`, `\"`, "\n", `\n`).Replace(value)
}

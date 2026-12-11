package metrics

import (
	"context"
	"errors"
	"net/http/httptest"
	"strings"
	"testing"
	"time"
)

type healthChecker struct{ err error }

func (h healthChecker) HealthCheck(context.Context) error { return h.err }

func TestPrometheusExpositionIncludesRequestsHistogramAndRedisHealth(t *testing.T) {
	m := New("gateway-test")
	m.ObserveRequest("GET", "/api/v1/test", 200, 12*time.Millisecond)
	m.ObserveRequest("GET", "/api/v1/test", 429, 30*time.Millisecond)
	m.ObserveRedisHealthCheck(true)

	rec := httptest.NewRecorder()
	m.Handler().ServeHTTP(rec, httptest.NewRequest("GET", "/metrics", nil))
	body := rec.Body.String()
	for _, want := range []string{
		`gatekeeper_gateway_requests_total{instance_id="gateway-test",method="GET",route="/api/v1/test",status_code="200"} 1`,
		`gatekeeper_gateway_requests_total{instance_id="gateway-test",method="GET",route="/api/v1/test",status_code="429"} 1`,
		`gatekeeper_gateway_request_duration_seconds_bucket`,
		`gatekeeper_gateway_request_duration_seconds_sum`,
		`gatekeeper_gateway_request_duration_seconds_count`,
		`gatekeeper_redis_health{instance_id="gateway-test"} 1`,
		`gatekeeper_redis_health_checks_total{instance_id="gateway-test",status="healthy"} 1`,
	} {
		if !strings.Contains(body, want) {
			t.Errorf("metrics output missing %q:\n%s", want, body)
		}
	}
}

func TestRedisHealthProbeRecordsFailures(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	m := New("gateway-test")
	StartRedisHealthProbe(ctx, healthChecker{err: errors.New("connection refused")}, m, time.Hour)

	deadline := time.Now().Add(time.Second)
	for time.Now().Before(deadline) {
		rec := httptest.NewRecorder()
		m.Handler().ServeHTTP(rec, httptest.NewRequest("GET", "/metrics", nil))
		if strings.Contains(rec.Body.String(), `gatekeeper_redis_health{instance_id="gateway-test"} 0`) &&
			strings.Contains(rec.Body.String(), `status="unhealthy"} 1`) {
			return
		}
		time.Sleep(time.Millisecond)
	}
	t.Fatal("health probe did not record the failed Redis check")
}

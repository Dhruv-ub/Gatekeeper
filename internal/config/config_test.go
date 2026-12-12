package config

import (
	"log/slog"
	"reflect"
	"testing"
	"time"
)

func TestLoadFromLookup(t *testing.T) {
	tests := []struct {
		name    string
		env     map[string]string
		want    Config
		wantErr bool
	}{
		{
			name: "defaults when env is empty",
			env:  map[string]string{},
			want: Config{
				Env:                    "development",
				LogLevel:               slog.LevelInfo,
				InstanceID:             defaultInstanceID(),
				GatewayHost:            "0.0.0.0",
				AdminHost:              "127.0.0.1",
				AdminPort:              8081,
				GatewayPort:            8080,
				APIKeyAuthEnabled:      false,
				GatewayReadTimeout:     10 * time.Second,
				GatewayWriteTimeout:    15 * time.Second,
				GatewayIdleTimeout:     60 * time.Second,
				GatewayShutdownTimeout: 10 * time.Second,
				GatewayUpstreamTimeout: 10 * time.Second,
				CircuitBreakerEnabled:          true,
				CircuitBreakerFailureThreshold: 3,
				CircuitBreakerOpenTimeout:       10 * time.Second,
				CircuitBreakerHalfOpenRequests:  1,
				RedisAddr:              "localhost:6379",
				RedisPassword:          "",
				RedisDB:                0,
				RedisPoolSize:          20,
				RedisMinIdleConns:      5,
				RedisDialTimeout:       5 * time.Second,
				RedisReadTimeout:       3 * time.Second,
				RedisWriteTimeout:      3 * time.Second,
				RedisPoolTimeout:       4 * time.Second,
				RedisOpTimeout:         2 * time.Second,
				RedisMaxRetries:        1,
				RateLimitEnabled:       true,
				RateLimitAlgorithm:     "token_bucket",
				RateLimitDefaultLimit:  100,
				RateLimitDefaultWindow: time.Second,
				RateLimitDefaultBurst:  200,
				RateLimitFailurePolicy: "fail_open",
				RateLimitFailOpen:      true,
			},
		},
		{
			name: "custom overrides with upstream routing, redis, and rate limits",
			env: map[string]string{
				"GATEKEEPER_ENV":            "production",
				"LOG_LEVEL":                 "debug",
				"GATEWAY_INSTANCE_ID":       "gw-edge-02",
				"GATEWAY_HOST":              "127.0.0.1",
				"GATEWAY_PORT":              "9090",
				"GATEWAY_READ_TIMEOUT":      "5s",
				"GATEWAY_WRITE_TIMEOUT":     "20s",
				"GATEWAY_IDLE_TIMEOUT":      "30s",
				"GATEWAY_SHUTDOWN_TIMEOUT":  "3s",
				"GATEWAY_UPSTREAM_TIMEOUT":  "4s",
				"UPSTREAM_URL":              "http://localhost:9000",
				"UPSTREAM_ROUTES":           "/api/v1/users=http://localhost:9001, /api/v1/orders=https://orders.internal:8443",
				"REDIS_ADDR":                "redis:6379",
				"REDIS_PASSWORD":            "secret",
				"REDIS_DB":                  "2",
				"REDIS_POOL_SIZE":           "50",
				"REDIS_MIN_IDLE_CONNS":      "10",
				"REDIS_DIAL_TIMEOUT":        "2s",
				"REDIS_READ_TIMEOUT":        "1s",
				"REDIS_WRITE_TIMEOUT":       "1s",
				"REDIS_POOL_TIMEOUT":        "2s",
				"REDIS_OP_TIMEOUT":          "500ms",
				"REDIS_MAX_RETRIES":         "3",
				"RATE_LIMIT_ENABLED":        "true",
				"RATE_LIMIT_ALGORITHM":      "sliding_window",
				"RATE_LIMIT_DEFAULT_RPS":    "50",
				"RATE_LIMIT_DEFAULT_WINDOW": "1m",
				"RATE_LIMIT_DEFAULT_BURST":  "75",
				"RATE_LIMIT_FAIL_OPEN":      "false",
				"RATE_LIMIT_USER_POLICIES":  "user_101=10:1m, user_102=25:30s:50",
				"POSTGRES_DSN":              "postgres://gatekeeper:secret@localhost:5432/gatekeeper?sslmode=disable",
				"API_KEY_AUTH_ENABLED":      "true",
				"API_KEY_HASH_SECRET":       "this-is-a-test-secret-at-least-32-bytes",
				"ADMIN_HOST":                "127.0.0.1",
				"ADMIN_PORT":                "9091",
				"ADMIN_API_TOKEN":           "this-is-a-test-admin-token-at-least-32-bytes",
			},
			want: Config{
				Env:                    "production",
				LogLevel:               slog.LevelDebug,
				InstanceID:             "gw-edge-02",
				GatewayHost:            "127.0.0.1",
				AdminHost:              "127.0.0.1",
				AdminPort:              9091,
				GatewayPort:            9090,
				PostgresDSN:            "postgres://gatekeeper:secret@localhost:5432/gatekeeper?sslmode=disable",
				APIKeyAuthEnabled:      true,
				APIKeyHashSecret:       "this-is-a-test-secret-at-least-32-bytes",
				AdminAPIToken:          "this-is-a-test-admin-token-at-least-32-bytes",
				GatewayReadTimeout:     5 * time.Second,
				GatewayWriteTimeout:    20 * time.Second,
				GatewayIdleTimeout:     30 * time.Second,
				GatewayShutdownTimeout: 3 * time.Second,
				GatewayUpstreamTimeout: 4 * time.Second,
				CircuitBreakerEnabled:          true,
				CircuitBreakerFailureThreshold: 3,
				CircuitBreakerOpenTimeout:       10 * time.Second,
				CircuitBreakerHalfOpenRequests:  1,
				UpstreamURL:            "http://localhost:9000",
				UpstreamRoutes: []RouteConfig{
					{Prefix: "/api/v1/users", Target: "http://localhost:9001"},
					{Prefix: "/api/v1/orders", Target: "https://orders.internal:8443"},
				},
				RedisAddr:              "redis:6379",
				RedisPassword:          "secret",
				RedisDB:                2,
				RedisPoolSize:          50,
				RedisMinIdleConns:      10,
				RedisDialTimeout:       2 * time.Second,
				RedisReadTimeout:       1 * time.Second,
				RedisWriteTimeout:      1 * time.Second,
				RedisPoolTimeout:       2 * time.Second,
				RedisOpTimeout:         500 * time.Millisecond,
				RedisMaxRetries:        3,
				RateLimitEnabled:       true,
				RateLimitAlgorithm:     "sliding_window",
				RateLimitDefaultLimit:  50,
				RateLimitDefaultWindow: time.Minute,
				RateLimitDefaultBurst:  75,
				RateLimitFailurePolicy: "fail_closed",
				RateLimitFailOpen:      false,
				RateLimitUserPolicies: map[string]RateLimitPolicyConfig{
					"user_101": {Limit: 10, Window: time.Minute, Burst: 10},
					"user_102": {Limit: 25, Window: 30 * time.Second, Burst: 50},
				},
			},
		},
		{
			name:    "invalid port out of range",
			env:     map[string]string{"GATEWAY_PORT": "70000"},
			wantErr: true,
		},
		{
			name:    "invalid port non-numeric",
			env:     map[string]string{"GATEWAY_PORT": "abc"},
			wantErr: true,
		},
		{
			name:    "invalid admin port",
			env:     map[string]string{"ADMIN_PORT": "70000"},
			wantErr: true,
		},
		{
			name: "API key authentication requires PostgreSQL DSN and a strong hash secret",
			env: map[string]string{
				"API_KEY_AUTH_ENABLED": "true",
				"POSTGRES_DSN":         "postgres://localhost/gatekeeper",
				"API_KEY_HASH_SECRET":  "short",
			},
			wantErr: true,
		},
		{
			name:    "invalid log level",
			env:     map[string]string{"LOG_LEVEL": "verbose"},
			wantErr: true,
		},
		{
			name:    "non-positive shutdown timeout",
			env:     map[string]string{"GATEWAY_SHUTDOWN_TIMEOUT": "0s"},
			wantErr: true,
		},
		{
			name:    "malformed read timeout",
			env:     map[string]string{"GATEWAY_READ_TIMEOUT": "ten-seconds"},
			wantErr: true,
		},
		{
			name:    "invalid upstream url",
			env:     map[string]string{"UPSTREAM_URL": "ftp://example.com"},
			wantErr: true,
		},
		{
			name:    "malformed upstream routes",
			env:     map[string]string{"UPSTREAM_ROUTES": "/api/v1/users"},
			wantErr: true,
		},
		{
			name:    "upstream route prefix missing leading slash",
			env:     map[string]string{"UPSTREAM_ROUTES": "users=http://localhost:9001"},
			wantErr: true,
		},
		{
			name:    "negative redis db",
			env:     map[string]string{"REDIS_DB": "-1"},
			wantErr: true,
		},
		{
			name:    "non-positive redis pool size",
			env:     map[string]string{"REDIS_POOL_SIZE": "0"},
			wantErr: true,
		},
		{
			name:    "negative redis min idle conns",
			env:     map[string]string{"REDIS_MIN_IDLE_CONNS": "-2"},
			wantErr: true,
		},
		{
			name:    "non-positive redis op timeout",
			env:     map[string]string{"REDIS_OP_TIMEOUT": "0s"},
			wantErr: true,
		},
		{
			name:    "negative redis max retries",
			env:     map[string]string{"REDIS_MAX_RETRIES": "-1"},
			wantErr: true,
		},
		{
			name:    "invalid named Redis failure policy",
			env:     map[string]string{"RATE_LIMIT_FAILURE_POLICY": "retry"},
			wantErr: true,
		},
		{
			name:    "non-positive circuit breaker threshold",
			env:     map[string]string{"CIRCUIT_BREAKER_FAILURE_THRESHOLD": "0"},
			wantErr: true,
		},
		{
			name:    "non-positive circuit breaker open timeout",
			env:     map[string]string{"CIRCUIT_BREAKER_OPEN_TIMEOUT": "0s"},
			wantErr: true,
		},
		{
			name:    "unsupported rate limit algorithm",
			env:     map[string]string{"RATE_LIMIT_ALGORITHM": "leaky_bucket"},
			wantErr: true,
		},
		{
			name:    "invalid rate limit default rps",
			env:     map[string]string{"RATE_LIMIT_DEFAULT_RPS": "0"},
			wantErr: true,
		},
		{
			name:    "invalid rate limit user policy format",
			env:     map[string]string{"RATE_LIMIT_USER_POLICIES": "user_101=10"},
			wantErr: true,
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			lookup := func(key string) (string, bool) {
				v, ok := tc.env[key]
				return v, ok
			}

			got, err := loadFromLookup(lookup)
			if tc.wantErr {
				if err == nil {
					t.Fatalf("expected error, got nil")
				}
				return
			}
			if err != nil {
				t.Fatalf("unexpected error: %v", err)
			}
			if !reflect.DeepEqual(got, tc.want) {
				t.Fatalf("got %+v, want %+v", got, tc.want)
			}
		})
	}
}

func TestConfigAddr(t *testing.T) {
	cfg := Config{GatewayHost: "127.0.0.1", GatewayPort: 8080}
	if got, want := cfg.Addr(), "127.0.0.1:8080"; got != want {
		t.Fatalf("Addr() = %q, want %q", got, want)
	}
}

func TestNamedRateLimitFailurePolicyOverridesLegacySetting(t *testing.T) {
	lookup := func(key string) (string, bool) {
		values := map[string]string{
			"RATE_LIMIT_FAILURE_POLICY": "fail_closed",
			"RATE_LIMIT_FAIL_OPEN":      "true",
		}
		value, ok := values[key]
		return value, ok
	}

	cfg, err := loadFromLookup(lookup)
	if err != nil {
		t.Fatalf("loadFromLookup returned unexpected error: %v", err)
	}
	if cfg.RateLimitFailurePolicy != "fail_closed" || cfg.RateLimitFailOpen {
		t.Fatalf("named policy was not applied: policy=%q fail_open=%t", cfg.RateLimitFailurePolicy, cfg.RateLimitFailOpen)
	}
}

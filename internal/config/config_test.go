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
				GatewayHost:            "0.0.0.0",
				GatewayPort:            8080,
				GatewayReadTimeout:     10 * time.Second,
				GatewayWriteTimeout:    15 * time.Second,
				GatewayIdleTimeout:     60 * time.Second,
				GatewayShutdownTimeout: 10 * time.Second,
				GatewayUpstreamTimeout: 10 * time.Second,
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
			},
		},
		{
			name: "custom overrides with upstream routing and redis",
			env: map[string]string{
				"GATEKEEPER_ENV":           "production",
				"LOG_LEVEL":                "debug",
				"GATEWAY_HOST":             "127.0.0.1",
				"GATEWAY_PORT":             "9090",
				"GATEWAY_READ_TIMEOUT":     "5s",
				"GATEWAY_WRITE_TIMEOUT":    "20s",
				"GATEWAY_IDLE_TIMEOUT":     "30s",
				"GATEWAY_SHUTDOWN_TIMEOUT": "3s",
				"GATEWAY_UPSTREAM_TIMEOUT": "4s",
				"UPSTREAM_URL":             "http://localhost:9000",
				"UPSTREAM_ROUTES":          "/api/v1/users=http://localhost:9001, /api/v1/orders=https://orders.internal:8443",
				"REDIS_ADDR":               "redis:6379",
				"REDIS_PASSWORD":           "secret",
				"REDIS_DB":                 "2",
				"REDIS_POOL_SIZE":          "50",
				"REDIS_MIN_IDLE_CONNS":     "10",
				"REDIS_DIAL_TIMEOUT":       "2s",
				"REDIS_READ_TIMEOUT":       "1s",
				"REDIS_WRITE_TIMEOUT":      "1s",
				"REDIS_POOL_TIMEOUT":       "2s",
				"REDIS_OP_TIMEOUT":         "500ms",
			},
			want: Config{
				Env:                    "production",
				LogLevel:               slog.LevelDebug,
				GatewayHost:            "127.0.0.1",
				GatewayPort:            9090,
				GatewayReadTimeout:     5 * time.Second,
				GatewayWriteTimeout:    20 * time.Second,
				GatewayIdleTimeout:     30 * time.Second,
				GatewayShutdownTimeout: 3 * time.Second,
				GatewayUpstreamTimeout: 4 * time.Second,
				UpstreamURL:            "http://localhost:9000",
				UpstreamRoutes: []RouteConfig{
					{Prefix: "/api/v1/users", Target: "http://localhost:9001"},
					{Prefix: "/api/v1/orders", Target: "https://orders.internal:8443"},
				},
				RedisAddr:         "redis:6379",
				RedisPassword:     "secret",
				RedisDB:           2,
				RedisPoolSize:     50,
				RedisMinIdleConns: 10,
				RedisDialTimeout:  2 * time.Second,
				RedisReadTimeout:  1 * time.Second,
				RedisWriteTimeout: 1 * time.Second,
				RedisPoolTimeout:  2 * time.Second,
				RedisOpTimeout:    500 * time.Millisecond,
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

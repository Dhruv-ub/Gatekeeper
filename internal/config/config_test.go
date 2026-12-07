package config

import (
	"log/slog"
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
			},
		},
		{
			name: "custom overrides",
			env: map[string]string{
				"GATEKEEPER_ENV":           "production",
				"LOG_LEVEL":                "debug",
				"GATEWAY_HOST":             "127.0.0.1",
				"GATEWAY_PORT":             "9090",
				"GATEWAY_READ_TIMEOUT":     "5s",
				"GATEWAY_WRITE_TIMEOUT":    "20s",
				"GATEWAY_IDLE_TIMEOUT":     "30s",
				"GATEWAY_SHUTDOWN_TIMEOUT": "3s",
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
			if got != tc.want {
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

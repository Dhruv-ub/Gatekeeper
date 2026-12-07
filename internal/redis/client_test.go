package redis

import (
	"context"
	"log/slog"
	"testing"
	"time"

	"github.com/Dhruv-ub/gatekeeper/internal/config"
)

func validTestConfig() config.Config {
	return config.Config{
		Env:               "test",
		LogLevel:          slog.LevelInfo,
		RedisAddr:         "127.0.0.1:6379",
		RedisDB:           0,
		RedisPoolSize:     10,
		RedisMinIdleConns: 2,
		RedisDialTimeout:  2 * time.Second,
		RedisReadTimeout:  2 * time.Second,
		RedisWriteTimeout: 2 * time.Second,
		RedisPoolTimeout:  2 * time.Second,
		RedisOpTimeout:    500 * time.Millisecond,
	}
}

func TestNewClientValidation(t *testing.T) {
	tests := []struct {
		name    string
		mutate  func(*config.Config)
		wantErr bool
	}{
		{
			name:    "valid config",
			mutate:  func(c *config.Config) {},
			wantErr: false,
		},
		{
			name:    "empty redis addr",
			mutate:  func(c *config.Config) { c.RedisAddr = "   " },
			wantErr: true,
		},
		{
			name:    "negative db",
			mutate:  func(c *config.Config) { c.RedisDB = -1 },
			wantErr: true,
		},
		{
			name:    "zero pool size",
			mutate:  func(c *config.Config) { c.RedisPoolSize = 0 },
			wantErr: true,
		},
		{
			name:    "negative min idle conns",
			mutate:  func(c *config.Config) { c.RedisMinIdleConns = -1 },
			wantErr: true,
		},
		{
			name:    "non-positive op timeout",
			mutate:  func(c *config.Config) { c.RedisOpTimeout = 0 },
			wantErr: true,
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			cfg := validTestConfig()
			tc.mutate(&cfg)

			client, err := NewClient(cfg)
			if tc.wantErr {
				if err == nil {
					_ = client.Close()
					t.Fatal("expected error, got nil")
				}
				return
			}
			if err != nil {
				t.Fatalf("unexpected error: %v", err)
			}
			defer client.Close()

			opts := client.rdb.Options()
			if opts.PoolSize != cfg.RedisPoolSize {
				t.Errorf("PoolSize = %d, want %d", opts.PoolSize, cfg.RedisPoolSize)
			}
			if opts.MinIdleConns != cfg.RedisMinIdleConns {
				t.Errorf("MinIdleConns = %d, want %d", opts.MinIdleConns, cfg.RedisMinIdleConns)
			}
		})
	}
}

func TestClientRejectsUnsafeKeysAndNegativeTTL(t *testing.T) {
	client, err := NewClient(validTestConfig())
	if err != nil {
		t.Fatalf("NewClient failed: %v", err)
	}
	defer client.Close()

	ctx := context.Background()

	if err := client.Set(ctx, "unsafe key", "1", time.Minute); err == nil {
		t.Error("expected Set to reject unsafe key")
	}
	if err := client.Set(ctx, "rate_limit:user_101", "1", -time.Second); err == nil {
		t.Error("expected Set to reject negative TTL")
	}
	if _, err := client.Get(ctx, "bad"); err == nil {
		t.Error("expected Get to reject unnamespaced key")
	}
	if _, err := client.Exists(ctx, ""); err == nil {
		t.Error("expected Exists to reject empty key")
	}
	if _, err := client.Delete(ctx); err == nil {
		t.Error("expected Delete to reject empty key list")
	}
	if _, err := client.Delete(ctx, "rate_limit:user_101", "bad"); err == nil {
		t.Error("expected Delete to reject invalid key in list")
	}
}

func TestClientWithTimeoutRespectsBound(t *testing.T) {
	cfg := validTestConfig()
	cfg.RedisOpTimeout = 150 * time.Millisecond
	client, err := NewClient(cfg)
	if err != nil {
		t.Fatalf("NewClient failed: %v", err)
	}
	defer client.Close()

	ctx, cancel := client.withTimeout(context.Background())
	defer cancel()

	deadline, ok := ctx.Deadline()
	if !ok {
		t.Fatal("expected context deadline to be set")
	}
	if remaining := time.Until(deadline); remaining <= 0 || remaining > 200*time.Millisecond {
		t.Fatalf("unexpected deadline remaining: %v", remaining)
	}
}

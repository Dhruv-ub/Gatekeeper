package redis

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"time"

	goredis "github.com/redis/go-redis/v9"

	"github.com/Dhruv-ub/gatekeeper/internal/config"
)

// ErrKeyNotFound is returned when a requested key does not exist in Redis.
var ErrKeyNotFound = errors.New("redis key not found")

// Client wraps a pooled go-redis client with context-based timeouts and safe key validation.
type Client struct {
	rdb       *goredis.Client
	opTimeout time.Duration
}

// NewClient initializes a pooled Redis client using configuration from cfg.
func NewClient(cfg config.Config) (*Client, error) {
	if strings.TrimSpace(cfg.RedisAddr) == "" {
		return nil, fmt.Errorf("redis address cannot be empty")
	}
	if cfg.RedisDB < 0 {
		return nil, fmt.Errorf("redis db %d must be non-negative", cfg.RedisDB)
	}
	if cfg.RedisPoolSize <= 0 {
		return nil, fmt.Errorf("redis pool size %d must be positive", cfg.RedisPoolSize)
	}
	if cfg.RedisMinIdleConns < 0 {
		return nil, fmt.Errorf("redis min idle conns %d must be non-negative", cfg.RedisMinIdleConns)
	}
	if cfg.RedisOpTimeout <= 0 {
		return nil, fmt.Errorf("redis operation timeout %v must be positive", cfg.RedisOpTimeout)
	}
	if cfg.RedisMaxRetries < 0 {
		return nil, fmt.Errorf("redis max retries %d must be non-negative", cfg.RedisMaxRetries)
	}

	rdb := goredis.NewClient(&goredis.Options{
		Addr:            cfg.RedisAddr,
		Password:        cfg.RedisPassword,
		DB:              cfg.RedisDB,
		MaxRetries:      cfg.RedisMaxRetries,
		PoolSize:        cfg.RedisPoolSize,
		MinIdleConns:    cfg.RedisMinIdleConns,
		PoolTimeout:     cfg.RedisPoolTimeout,
		DialTimeout:     cfg.RedisDialTimeout,
		ReadTimeout:     cfg.RedisReadTimeout,
		WriteTimeout:    cfg.RedisWriteTimeout,
		ConnMaxIdleTime: 5 * time.Minute,
		ConnMaxLifetime: 30 * time.Minute,
	})

	return &Client{
		rdb:       rdb,
		opTimeout: cfg.RedisOpTimeout,
	}, nil
}

// HealthCheck verifies Redis connectivity using a bounded context timeout.
func (c *Client) HealthCheck(ctx context.Context) error {
	opCtx, cancel := c.withTimeout(ctx)
	defer cancel()

	if err := c.rdb.Ping(opCtx).Err(); err != nil {
		return fmt.Errorf("redis ping: %w", err)
	}
	return nil
}

// Set stores a string value under key with an optional TTL (0 means no expiration).
func (c *Client) Set(ctx context.Context, key, value string, ttl time.Duration) error {
	if err := ValidateKey(key); err != nil {
		return err
	}
	if ttl < 0 {
		return fmt.Errorf("redis ttl %v cannot be negative", ttl)
	}

	opCtx, cancel := c.withTimeout(ctx)
	defer cancel()

	if err := c.rdb.Set(opCtx, key, value, ttl).Err(); err != nil {
		return fmt.Errorf("redis set %q: %w", key, err)
	}
	return nil
}

// Get retrieves the string value stored at key, returning ErrKeyNotFound if missing.
func (c *Client) Get(ctx context.Context, key string) (string, error) {
	if err := ValidateKey(key); err != nil {
		return "", err
	}

	opCtx, cancel := c.withTimeout(ctx)
	defer cancel()

	val, err := c.rdb.Get(opCtx, key).Result()
	if errors.Is(err, goredis.Nil) {
		return "", fmt.Errorf("%w: %s", ErrKeyNotFound, key)
	}
	if err != nil {
		return "", fmt.Errorf("redis get %q: %w", key, err)
	}
	return val, nil
}

// Delete removes one or more keys and returns the number of keys deleted.
func (c *Client) Delete(ctx context.Context, keys ...string) (int64, error) {
	if len(keys) == 0 {
		return 0, fmt.Errorf("at least one key is required")
	}
	for _, key := range keys {
		if err := ValidateKey(key); err != nil {
			return 0, err
		}
	}

	opCtx, cancel := c.withTimeout(ctx)
	defer cancel()

	deleted, err := c.rdb.Del(opCtx, keys...).Result()
	if err != nil {
		return 0, fmt.Errorf("redis delete: %w", err)
	}
	return deleted, nil
}

// Exists reports whether key currently exists in Redis.
func (c *Client) Exists(ctx context.Context, key string) (bool, error) {
	if err := ValidateKey(key); err != nil {
		return false, err
	}

	opCtx, cancel := c.withTimeout(ctx)
	defer cancel()

	count, err := c.rdb.Exists(opCtx, key).Result()
	if err != nil {
		return false, fmt.Errorf("redis exists %q: %w", key, err)
	}
	return count > 0, nil
}

// EvalScript executes an atomic Lua script (via EVALSHA with automatic EVAL fallback) using bounded timeouts.
func (c *Client) EvalScript(ctx context.Context, script *goredis.Script, keys []string, args ...any) (any, error) {
	if script == nil {
		return nil, fmt.Errorf("redis script cannot be nil")
	}
	for _, key := range keys {
		if err := ValidateKey(key); err != nil {
			return nil, err
		}
	}

	opCtx, cancel := c.withTimeout(ctx)
	defer cancel()

	res, err := script.Run(opCtx, c.rdb, keys, args...).Result()
	if err != nil {
		return nil, fmt.Errorf("redis eval script: %w", err)
	}
	return res, nil
}

// PoolStats returns connection pool metrics for observability and testing.
func (c *Client) PoolStats() *goredis.PoolStats {
	return c.rdb.PoolStats()
}

// Close closes the underlying Redis connection pool.
func (c *Client) Close() error {
	if c == nil || c.rdb == nil {
		return nil
	}
	return c.rdb.Close()
}

func (c *Client) withTimeout(ctx context.Context) (context.Context, context.CancelFunc) {
	if ctx == nil {
		ctx = context.Background()
	}
	if c.opTimeout <= 0 {
		return ctx, func() {}
	}
	return context.WithTimeout(ctx, c.opTimeout)
}

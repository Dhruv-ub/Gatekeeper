// Package config loads and validates runtime configuration from environment variables.
package config

import (
	"fmt"
	"log/slog"
	"net"
	"net/url"
	"os"
	"strconv"
	"strings"
	"time"
)

// RouteConfig maps a URL path prefix to a downstream service base URL.
type RouteConfig struct {
	Prefix string
	Target string
}

// Config holds runtime settings for the Gatekeeper HTTP gateway.
type Config struct {
	Env                    string
	LogLevel               slog.Level
	GatewayHost            string
	GatewayPort            int
	GatewayReadTimeout     time.Duration
	GatewayWriteTimeout    time.Duration
	GatewayIdleTimeout     time.Duration
	GatewayShutdownTimeout time.Duration
	GatewayUpstreamTimeout time.Duration
	UpstreamURL            string
	UpstreamRoutes         []RouteConfig

	RedisAddr         string
	RedisPassword     string
	RedisDB           int
	RedisPoolSize     int
	RedisMinIdleConns int
	RedisDialTimeout  time.Duration
	RedisReadTimeout  time.Duration
	RedisWriteTimeout time.Duration
	RedisPoolTimeout  time.Duration
	RedisOpTimeout    time.Duration
}

// Load reads configuration from environment variables, falling back to safe defaults.
func Load() (Config, error) {
	return loadFromLookup(os.LookupEnv)
}

func loadFromLookup(lookup func(string) (string, bool)) (Config, error) {
	cfg := Config{
		Env:           getString(lookup, "GATEKEEPER_ENV", "development"),
		GatewayHost:   getString(lookup, "GATEWAY_HOST", "0.0.0.0"),
		RedisAddr:     getString(lookup, "REDIS_ADDR", "localhost:6379"),
		RedisPassword: getRawString(lookup, "REDIS_PASSWORD", ""),
	}

	levelStr := getString(lookup, "LOG_LEVEL", "info")
	level, err := parseLogLevel(levelStr)
	if err != nil {
		return Config{}, fmt.Errorf("invalid LOG_LEVEL %q: %w", levelStr, err)
	}
	cfg.LogLevel = level

	port, err := getInt(lookup, "GATEWAY_PORT", 8080)
	if err != nil {
		return Config{}, err
	}
	if port < 1 || port > 65535 {
		return Config{}, fmt.Errorf("invalid GATEWAY_PORT %d: must be between 1 and 65535", port)
	}
	cfg.GatewayPort = port

	if cfg.GatewayReadTimeout, err = getPositiveDuration(lookup, "GATEWAY_READ_TIMEOUT", 10*time.Second); err != nil {
		return Config{}, err
	}
	if cfg.GatewayWriteTimeout, err = getPositiveDuration(lookup, "GATEWAY_WRITE_TIMEOUT", 15*time.Second); err != nil {
		return Config{}, err
	}
	if cfg.GatewayIdleTimeout, err = getPositiveDuration(lookup, "GATEWAY_IDLE_TIMEOUT", 60*time.Second); err != nil {
		return Config{}, err
	}
	if cfg.GatewayShutdownTimeout, err = getPositiveDuration(lookup, "GATEWAY_SHUTDOWN_TIMEOUT", 10*time.Second); err != nil {
		return Config{}, err
	}
	if cfg.GatewayUpstreamTimeout, err = getPositiveDuration(lookup, "GATEWAY_UPSTREAM_TIMEOUT", 10*time.Second); err != nil {
		return Config{}, err
	}

	upstreamURL := getString(lookup, "UPSTREAM_URL", "")
	if upstreamURL != "" {
		if err := validateHTTPURL(upstreamURL); err != nil {
			return Config{}, fmt.Errorf("invalid UPSTREAM_URL %q: %w", upstreamURL, err)
		}
		cfg.UpstreamURL = upstreamURL
	}

	routesRaw := getString(lookup, "UPSTREAM_ROUTES", "")
	if routesRaw != "" {
		routes, err := parseUpstreamRoutes(routesRaw)
		if err != nil {
			return Config{}, fmt.Errorf("invalid UPSTREAM_ROUTES: %w", err)
		}
		cfg.UpstreamRoutes = routes
	}

	if cfg.RedisDB, err = getInt(lookup, "REDIS_DB", 0); err != nil {
		return Config{}, err
	}
	if cfg.RedisDB < 0 {
		return Config{}, fmt.Errorf("invalid REDIS_DB %d: must be non-negative", cfg.RedisDB)
	}

	if cfg.RedisPoolSize, err = getInt(lookup, "REDIS_POOL_SIZE", 20); err != nil {
		return Config{}, err
	}
	if cfg.RedisPoolSize <= 0 {
		return Config{}, fmt.Errorf("invalid REDIS_POOL_SIZE %d: must be positive", cfg.RedisPoolSize)
	}

	if cfg.RedisMinIdleConns, err = getInt(lookup, "REDIS_MIN_IDLE_CONNS", 5); err != nil {
		return Config{}, err
	}
	if cfg.RedisMinIdleConns < 0 {
		return Config{}, fmt.Errorf("invalid REDIS_MIN_IDLE_CONNS %d: must be non-negative", cfg.RedisMinIdleConns)
	}

	if cfg.RedisDialTimeout, err = getPositiveDuration(lookup, "REDIS_DIAL_TIMEOUT", 5*time.Second); err != nil {
		return Config{}, err
	}
	if cfg.RedisReadTimeout, err = getPositiveDuration(lookup, "REDIS_READ_TIMEOUT", 3*time.Second); err != nil {
		return Config{}, err
	}
	if cfg.RedisWriteTimeout, err = getPositiveDuration(lookup, "REDIS_WRITE_TIMEOUT", 3*time.Second); err != nil {
		return Config{}, err
	}
	if cfg.RedisPoolTimeout, err = getPositiveDuration(lookup, "REDIS_POOL_TIMEOUT", 4*time.Second); err != nil {
		return Config{}, err
	}
	if cfg.RedisOpTimeout, err = getPositiveDuration(lookup, "REDIS_OP_TIMEOUT", 2*time.Second); err != nil {
		return Config{}, err
	}

	return cfg, nil
}

// Addr returns the host:port listen address for the gateway server.
func (c Config) Addr() string {
	return net.JoinHostPort(c.GatewayHost, strconv.Itoa(c.GatewayPort))
}

func parseUpstreamRoutes(raw string) ([]RouteConfig, error) {
	entries := strings.Split(raw, ",")
	routes := make([]RouteConfig, 0, len(entries))
	for _, entry := range entries {
		entry = strings.TrimSpace(entry)
		if entry == "" {
			continue
		}
		prefix, target, ok := strings.Cut(entry, "=")
		if !ok {
			return nil, fmt.Errorf("route %q must be formatted as prefix=url", entry)
		}
		prefix = strings.TrimSpace(prefix)
		target = strings.TrimSpace(target)
		if prefix == "" || !strings.HasPrefix(prefix, "/") {
			return nil, fmt.Errorf("route prefix %q must start with '/'", prefix)
		}
		if err := validateHTTPURL(target); err != nil {
			return nil, fmt.Errorf("route %q target %q: %w", prefix, target, err)
		}
		routes = append(routes, RouteConfig{
			Prefix: prefix,
			Target: target,
		})
	}
	return routes, nil
}

func validateHTTPURL(raw string) error {
	u, err := url.Parse(raw)
	if err != nil {
		return err
	}
	if (u.Scheme != "http" && u.Scheme != "https") || u.Host == "" {
		return fmt.Errorf("must be a valid http or https URL with host")
	}
	return nil
}

func getString(lookup func(string) (string, bool), key, fallback string) string {
	if val, ok := lookup(key); ok && strings.TrimSpace(val) != "" {
		return strings.TrimSpace(val)
	}
	return fallback
}

func getRawString(lookup func(string) (string, bool), key, fallback string) string {
	if val, ok := lookup(key); ok {
		return val
	}
	return fallback
}

func getInt(lookup func(string) (string, bool), key string, fallback int) (int, error) {
	val, ok := lookup(key)
	if !ok || strings.TrimSpace(val) == "" {
		return fallback, nil
	}
	parsed, err := strconv.Atoi(strings.TrimSpace(val))
	if err != nil {
		return 0, fmt.Errorf("invalid %s %q: %w", key, val, err)
	}
	return parsed, nil
}

func getPositiveDuration(lookup func(string) (string, bool), key string, fallback time.Duration) (time.Duration, error) {
	val, ok := lookup(key)
	if !ok || strings.TrimSpace(val) == "" {
		return fallback, nil
	}
	d, err := time.ParseDuration(strings.TrimSpace(val))
	if err != nil {
		return 0, fmt.Errorf("invalid %s %q: %w", key, val, err)
	}
	if d <= 0 {
		return 0, fmt.Errorf("invalid %s %q: duration must be positive", key, val)
	}
	return d, nil
}

func parseLogLevel(raw string) (slog.Level, error) {
	switch strings.ToLower(strings.TrimSpace(raw)) {
	case "debug":
		return slog.LevelDebug, nil
	case "info":
		return slog.LevelInfo, nil
	case "warn", "warning":
		return slog.LevelWarn, nil
	case "error":
		return slog.LevelError, nil
	default:
		return 0, fmt.Errorf("unsupported level (expected debug, info, warn, or error)")
	}
}

// Package config loads and validates runtime configuration from environment variables.
package config

import (
	"fmt"
	"log/slog"
	"net"
	"os"
	"strconv"
	"strings"
	"time"
)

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
}

// Load reads configuration from environment variables, falling back to safe defaults.
func Load() (Config, error) {
	return loadFromLookup(os.LookupEnv)
}

func loadFromLookup(lookup func(string) (string, bool)) (Config, error) {
	cfg := Config{
		Env:         getString(lookup, "GATEKEEPER_ENV", "development"),
		GatewayHost: getString(lookup, "GATEWAY_HOST", "0.0.0.0"),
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

	return cfg, nil
}

// Addr returns the host:port listen address for the gateway server.
func (c Config) Addr() string {
	return net.JoinHostPort(c.GatewayHost, strconv.Itoa(c.GatewayPort))
}

func getString(lookup func(string) (string, bool), key, fallback string) string {
	if val, ok := lookup(key); ok && strings.TrimSpace(val) != "" {
		return strings.TrimSpace(val)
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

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

// RateLimitPolicyConfig defines a per-user or default rate-limiting policy.
type RateLimitPolicyConfig struct {
	Limit  int
	Window time.Duration
	Burst  int
}

// Config holds runtime settings for the Gatekeeper HTTP gateway.
type Config struct {
	Env                    string
	LogLevel               slog.Level
	InstanceID             string
	GatewayHost            string
	GatewayPort            int
	GatewayReadTimeout     time.Duration
	GatewayWriteTimeout    time.Duration
	GatewayIdleTimeout     time.Duration
	GatewayShutdownTimeout time.Duration
	GatewayUpstreamTimeout time.Duration
	UpstreamURL            string
	UpstreamRoutes         []RouteConfig
	PostgresDSN            string
	APIKeyAuthEnabled      bool
	APIKeyHashSecret       string
	AdminHost              string
	AdminPort              int
	AdminAPIToken          string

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
	RedisMaxRetries   int

	RateLimitEnabled       bool
	RateLimitAlgorithm     string
	RateLimitDefaultLimit  int
	RateLimitDefaultWindow time.Duration
	RateLimitDefaultBurst  int
	RateLimitFailurePolicy string
	RateLimitFailOpen      bool
	RateLimitUserPolicies  map[string]RateLimitPolicyConfig

	CircuitBreakerEnabled           bool
	CircuitBreakerFailureThreshold  int
	CircuitBreakerOpenTimeout       time.Duration
	CircuitBreakerHalfOpenRequests  int
}

// Load reads configuration from environment variables, falling back to safe defaults.
func Load() (Config, error) {
	return loadFromLookup(os.LookupEnv)
}

func loadFromLookup(lookup func(string) (string, bool)) (Config, error) {
	cfg := Config{
		Env:              getString(lookup, "GATEKEEPER_ENV", "development"),
		InstanceID:       getString(lookup, "GATEWAY_INSTANCE_ID", defaultInstanceID()),
		GatewayHost:      getString(lookup, "GATEWAY_HOST", "0.0.0.0"),
		RedisAddr:        getString(lookup, "REDIS_ADDR", "localhost:6379"),
		RedisPassword:    getRawString(lookup, "REDIS_PASSWORD", ""),
		PostgresDSN:      getString(lookup, "POSTGRES_DSN", ""),
		APIKeyHashSecret: getRawString(lookup, "API_KEY_HASH_SECRET", ""),
		AdminHost:        getString(lookup, "ADMIN_HOST", "127.0.0.1"),
		AdminAPIToken:    getRawString(lookup, "ADMIN_API_TOKEN", ""),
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

	adminPort, err := getInt(lookup, "ADMIN_PORT", 8081)
	if err != nil {
		return Config{}, err
	}
	if adminPort < 1 || adminPort > 65535 {
		return Config{}, fmt.Errorf("invalid ADMIN_PORT %d: must be between 1 and 65535", adminPort)
	}
	cfg.AdminPort = adminPort

	if cfg.APIKeyAuthEnabled, err = getBool(lookup, "API_KEY_AUTH_ENABLED", false); err != nil {
		return Config{}, err
	}
	if cfg.APIKeyAuthEnabled {
		if cfg.PostgresDSN == "" {
			return Config{}, fmt.Errorf("POSTGRES_DSN is required when API_KEY_AUTH_ENABLED=true")
		}
		if len(cfg.APIKeyHashSecret) < 32 {
			return Config{}, fmt.Errorf("API_KEY_HASH_SECRET must be at least 32 bytes when API_KEY_AUTH_ENABLED=true")
		}
	}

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
	if cfg.CircuitBreakerEnabled, err = getBool(lookup, "CIRCUIT_BREAKER_ENABLED", true); err != nil {
		return Config{}, err
	}
	if cfg.CircuitBreakerFailureThreshold, err = getInt(lookup, "CIRCUIT_BREAKER_FAILURE_THRESHOLD", 3); err != nil {
		return Config{}, err
	}
	if cfg.CircuitBreakerFailureThreshold <= 0 {
		return Config{}, fmt.Errorf("invalid CIRCUIT_BREAKER_FAILURE_THRESHOLD %d: must be positive", cfg.CircuitBreakerFailureThreshold)
	}
	if cfg.CircuitBreakerOpenTimeout, err = getPositiveDuration(lookup, "CIRCUIT_BREAKER_OPEN_TIMEOUT", 10*time.Second); err != nil {
		return Config{}, err
	}
	if cfg.CircuitBreakerHalfOpenRequests, err = getInt(lookup, "CIRCUIT_BREAKER_HALF_OPEN_REQUESTS", 1); err != nil {
		return Config{}, err
	}
	if cfg.CircuitBreakerHalfOpenRequests <= 0 {
		return Config{}, fmt.Errorf("invalid CIRCUIT_BREAKER_HALF_OPEN_REQUESTS %d: must be positive", cfg.CircuitBreakerHalfOpenRequests)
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
	if cfg.RedisMaxRetries, err = getInt(lookup, "REDIS_MAX_RETRIES", 1); err != nil {
		return Config{}, err
	}
	if cfg.RedisMaxRetries < 0 {
		return Config{}, fmt.Errorf("invalid REDIS_MAX_RETRIES %d: must be non-negative", cfg.RedisMaxRetries)
	}

	if cfg.RateLimitEnabled, err = getBool(lookup, "RATE_LIMIT_ENABLED", true); err != nil {
		return Config{}, err
	}

	algo := strings.ToLower(getString(lookup, "RATE_LIMIT_ALGORITHM", "token_bucket"))
	if err := validateAlgorithm(algo); err != nil {
		return Config{}, err
	}
	cfg.RateLimitAlgorithm = algo

	if cfg.RateLimitDefaultLimit, err = getInt(lookup, "RATE_LIMIT_DEFAULT_RPS", 100); err != nil {
		return Config{}, err
	}
	if cfg.RateLimitDefaultLimit <= 0 {
		return Config{}, fmt.Errorf("invalid RATE_LIMIT_DEFAULT_RPS %d: must be positive", cfg.RateLimitDefaultLimit)
	}

	if cfg.RateLimitDefaultWindow, err = getPositiveDuration(lookup, "RATE_LIMIT_DEFAULT_WINDOW", time.Second); err != nil {
		return Config{}, err
	}

	if cfg.RateLimitDefaultBurst, err = getInt(lookup, "RATE_LIMIT_DEFAULT_BURST", 200); err != nil {
		return Config{}, err
	}
	if cfg.RateLimitDefaultBurst <= 0 {
		return Config{}, fmt.Errorf("invalid RATE_LIMIT_DEFAULT_BURST %d: must be positive", cfg.RateLimitDefaultBurst)
	}

	policyRaw := getString(lookup, "RATE_LIMIT_FAILURE_POLICY", "")
	if policyRaw == "" {
		if cfg.RateLimitFailOpen, err = getBool(lookup, "RATE_LIMIT_FAIL_OPEN", true); err != nil {
			return Config{}, err
		}
		if cfg.RateLimitFailOpen {
			cfg.RateLimitFailurePolicy = "fail_open"
		} else {
			cfg.RateLimitFailurePolicy = "fail_closed"
		}
	} else {
		policyRaw = strings.ToLower(strings.TrimSpace(policyRaw))
		if policyRaw != "fail_open" && policyRaw != "fail_closed" {
			return Config{}, fmt.Errorf("invalid RATE_LIMIT_FAILURE_POLICY %q: expected fail_open or fail_closed", policyRaw)
		}
		cfg.RateLimitFailurePolicy = policyRaw
		cfg.RateLimitFailOpen = policyRaw == "fail_open"
	}

	userPoliciesRaw := getString(lookup, "RATE_LIMIT_USER_POLICIES", "")
	if userPoliciesRaw != "" {
		policies, err := parseUserPolicies(userPoliciesRaw)
		if err != nil {
			return Config{}, fmt.Errorf("invalid RATE_LIMIT_USER_POLICIES: %w", err)
		}
		cfg.RateLimitUserPolicies = policies
	}

	return cfg, nil
}

// Addr returns the host:port listen address for the gateway server.
func (c Config) Addr() string {
	return net.JoinHostPort(c.GatewayHost, strconv.Itoa(c.GatewayPort))
}

func defaultInstanceID() string {
	host, err := os.Hostname()
	if err != nil || strings.TrimSpace(host) == "" {
		return "gateway"
	}
	return strings.TrimSpace(host)
}

func validateAlgorithm(algo string) error {
	switch algo {
	case "fixed_window", "sliding_window", "token_bucket":
		return nil
	default:
		return fmt.Errorf("invalid RATE_LIMIT_ALGORITHM %q: expected fixed_window, sliding_window, or token_bucket", algo)
	}
}

func parseUserPolicies(raw string) (map[string]RateLimitPolicyConfig, error) {
	entries := strings.Split(raw, ",")
	policies := make(map[string]RateLimitPolicyConfig, len(entries))
	for _, entry := range entries {
		entry = strings.TrimSpace(entry)
		if entry == "" {
			continue
		}
		userID, spec, ok := strings.Cut(entry, "=")
		if !ok {
			return nil, fmt.Errorf("policy %q must be formatted as user_id=limit:window[:burst]", entry)
		}
		userID = strings.TrimSpace(userID)
		if userID == "" {
			return nil, fmt.Errorf("policy %q has empty user ID", entry)
		}
		parts := strings.Split(strings.TrimSpace(spec), ":")
		if len(parts) < 2 || len(parts) > 3 {
			return nil, fmt.Errorf("policy %q spec %q must be limit:window or limit:window:burst", userID, spec)
		}
		limit, err := strconv.Atoi(strings.TrimSpace(parts[0]))
		if err != nil || limit <= 0 {
			return nil, fmt.Errorf("policy %q invalid limit %q: must be positive integer", userID, parts[0])
		}
		window, err := time.ParseDuration(strings.TrimSpace(parts[1]))
		if err != nil || window <= 0 {
			return nil, fmt.Errorf("policy %q invalid window %q: must be positive duration", userID, parts[1])
		}
		burst := limit
		if len(parts) == 3 {
			burst, err = strconv.Atoi(strings.TrimSpace(parts[2]))
			if err != nil || burst <= 0 {
				return nil, fmt.Errorf("policy %q invalid burst %q: must be positive integer", userID, parts[2])
			}
		}
		policies[userID] = RateLimitPolicyConfig{
			Limit:  limit,
			Window: window,
			Burst:  burst,
		}
	}
	return policies, nil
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

func getBool(lookup func(string) (string, bool), key string, fallback bool) (bool, error) {
	val, ok := lookup(key)
	if !ok || strings.TrimSpace(val) == "" {
		return fallback, nil
	}
	parsed, err := strconv.ParseBool(strings.TrimSpace(val))
	if err != nil {
		return false, fmt.Errorf("invalid %s %q: %w", key, val, err)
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

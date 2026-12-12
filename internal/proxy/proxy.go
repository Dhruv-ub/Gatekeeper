// Package proxy implements reverse proxying and prefix-based upstream routing.
package proxy

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"net"
	"net/http"
	"net/http/httputil"
	"net/url"
	"sort"
	"strings"
	"time"

	chimiddleware "github.com/go-chi/chi/v5/middleware"

	"github.com/Dhruv-ub/gatekeeper/internal/config"
)

const defaultDialTimeout = 5 * time.Second

type routeEntry struct {
	prefix  string
	handler http.Handler
}

// Router dispatches incoming requests to matching downstream reverse proxies.
type Router struct {
	routes         []routeEntry
	defaultHandler http.Handler
}

// NewRouter builds a reverse proxy router from prefix routes and an optional default upstream URL.
func NewRouter(routes []config.RouteConfig, defaultUpstream string, timeout time.Duration, logger *slog.Logger, breakerConfigs ...CircuitBreakerConfig) (*Router, error) {
	if logger == nil {
		logger = slog.Default()
	}
	breakerConfig := CircuitBreakerConfig{}
	if len(breakerConfigs) > 0 {
		breakerConfig = breakerConfigs[0]
	}

	compiled := make([]routeEntry, 0, len(routes))
	seen := make(map[string]struct{}, len(routes))

	for _, rc := range routes {
		prefix := normalizePrefix(rc.Prefix)
		if _, exists := seen[prefix]; exists {
			return nil, fmt.Errorf("duplicate upstream route prefix %q", prefix)
		}
		seen[prefix] = struct{}{}

		handler, err := NewUpstreamProxy(rc.Target, timeout, logger, breakerConfig)
		if err != nil {
			return nil, fmt.Errorf("build proxy for prefix %q: %w", prefix, err)
		}
		compiled = append(compiled, routeEntry{
			prefix:  prefix,
			handler: handler,
		})
	}

	// Longest prefix wins so more specific service routes take precedence.
	sort.Slice(compiled, func(i, j int) bool {
		return len(compiled[i].prefix) > len(compiled[j].prefix)
	})

	var defaultHandler http.Handler
	if strings.TrimSpace(defaultUpstream) != "" {
		h, err := NewUpstreamProxy(defaultUpstream, timeout, logger, breakerConfig)
		if err != nil {
			return nil, fmt.Errorf("build default upstream proxy: %w", err)
		}
		defaultHandler = h
	}

	return &Router{
		routes:         compiled,
		defaultHandler: defaultHandler,
	}, nil
}

// HasRoutes reports whether any prefix route or default upstream is configured.
func (rt *Router) HasRoutes() bool {
	return len(rt.routes) > 0 || rt.defaultHandler != nil
}

// ServeHTTP forwards the request to the longest matching upstream or returns 404.
func (rt *Router) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	for _, entry := range rt.routes {
		if matchesPrefix(r.URL.Path, entry.prefix) {
			entry.handler.ServeHTTP(w, r)
			return
		}
	}
	if rt.defaultHandler != nil {
		rt.defaultHandler.ServeHTTP(w, r)
		return
	}
	http.NotFound(w, r)
}

// NewUpstreamProxy creates an httputil.ReverseProxy handler for targetURL with timeout and error handling.
func NewUpstreamProxy(targetURL string, timeout time.Duration, logger *slog.Logger, breakerConfigs ...CircuitBreakerConfig) (http.Handler, error) {
	if logger == nil {
		logger = slog.Default()
	}

	target, err := parseTargetURL(targetURL)
	if err != nil {
		return nil, err
	}

	dialTimeout := defaultDialTimeout
	if timeout > 0 && timeout < dialTimeout {
		dialTimeout = timeout
	}

	transport := &http.Transport{
		Proxy: http.ProxyFromEnvironment,
		DialContext: (&net.Dialer{
			Timeout:   dialTimeout,
			KeepAlive: 30 * time.Second,
		}).DialContext,
		ForceAttemptHTTP2:     true,
		MaxIdleConns:          100,
		MaxIdleConnsPerHost:   20,
		IdleConnTimeout:       90 * time.Second,
		TLSHandshakeTimeout:   dialTimeout,
		ResponseHeaderTimeout: timeout,
	}

	rp := &httputil.ReverseProxy{
		Transport: transport,
		Rewrite: func(pr *httputil.ProxyRequest) {
			pr.SetURL(target)
			pr.SetXForwarded()
			if reqID := chimiddleware.GetReqID(pr.In.Context()); reqID != "" && pr.Out.Header.Get("X-Request-ID") == "" {
				pr.Out.Header.Set("X-Request-ID", reqID)
			}
		},
		ErrorHandler: upstreamErrorHandler(target.String(), logger),
	}
	breakerConfig := CircuitBreakerConfig{}
	if len(breakerConfigs) > 0 {
		breakerConfig = breakerConfigs[0]
	}
	var breaker *circuitBreaker
	if breakerConfig.Enabled {
		breaker = newCircuitBreaker(breakerConfig, logger)
	}

	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if timeout > 0 {
			ctx, cancel := context.WithTimeout(r.Context(), timeout)
			defer cancel()
			r = r.WithContext(ctx)
		}
		if breaker != nil {
			breaker.serveHTTP(w, r, rp)
			return
		}
		rp.ServeHTTP(w, r)
	}), nil
}

func upstreamErrorHandler(upstream string, logger *slog.Logger) func(http.ResponseWriter, *http.Request, error) {
	return func(w http.ResponseWriter, r *http.Request, err error) {
		reqID := chimiddleware.GetReqID(r.Context())

		if isTimeoutError(r.Context(), err) {
			logger.Error("upstream request timed out",
				slog.String("upstream", upstream),
				slog.String("method", r.Method),
				slog.String("path", r.URL.Path),
				slog.String("request_id", reqID),
				slog.Any("error", err),
			)
			writeProxyError(w, http.StatusGatewayTimeout, "gateway_timeout", "upstream service timed out", logger)
			return
		}

		// Avoid logging client disconnects as upstream outages.
		if errors.Is(err, context.Canceled) {
			logger.Debug("client cancelled proxied request",
				slog.String("upstream", upstream),
				slog.String("method", r.Method),
				slog.String("path", r.URL.Path),
				slog.String("request_id", reqID),
			)
			return
		}

		logger.Error("upstream service unavailable",
			slog.String("upstream", upstream),
			slog.String("method", r.Method),
			slog.String("path", r.URL.Path),
			slog.String("request_id", reqID),
			slog.Any("error", err),
		)
		writeProxyError(w, http.StatusBadGateway, "bad_gateway", "upstream service unavailable", logger)
	}
}

func isTimeoutError(ctx context.Context, err error) bool {
	if errors.Is(err, context.DeadlineExceeded) || errors.Is(ctx.Err(), context.DeadlineExceeded) {
		return true
	}
	var netErr net.Error
	return errors.As(err, &netErr) && netErr.Timeout()
}

func writeProxyError(w http.ResponseWriter, status int, code, message string, logger *slog.Logger) {
	w.Header().Set("Content-Type", "application/json; charset=utf-8")
	w.WriteHeader(status)
	if err := json.NewEncoder(w).Encode(map[string]string{
		"error":   code,
		"message": message,
	}); err != nil {
		logger.Error("failed to encode proxy error response", slog.Any("error", err))
	}
}

func parseTargetURL(raw string) (*url.URL, error) {
	target, err := url.Parse(strings.TrimSpace(raw))
	if err != nil {
		return nil, fmt.Errorf("parse upstream URL %q: %w", raw, err)
	}
	if (target.Scheme != "http" && target.Scheme != "https") || target.Host == "" {
		return nil, fmt.Errorf("invalid upstream URL %q: must be http or https with host", raw)
	}
	return target, nil
}

func normalizePrefix(prefix string) string {
	trimmed := strings.TrimSpace(prefix)
	if trimmed == "/" {
		return "/"
	}
	return strings.TrimRight(trimmed, "/")
}

func matchesPrefix(path, prefix string) bool {
	if prefix == "/" {
		return true
	}
	return path == prefix || strings.HasPrefix(path, prefix+"/")
}

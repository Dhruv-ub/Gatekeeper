package proxy

import (
	"log/slog"
	"math"
	"net/http"
	"strconv"
	"sync"
	"time"
)

type circuitState string

const (
	circuitClosed  circuitState = "closed"
	circuitOpen    circuitState = "open"
	circuitHalfOpen circuitState = "half_open"
)

// CircuitBreakerConfig controls per-upstream circuit breaker behavior.
type CircuitBreakerConfig struct {
	Enabled            bool
	FailureThreshold   int
	OpenTimeout        time.Duration
	HalfOpenMaxRequests int
}

type circuitBreaker struct {
	config CircuitBreakerConfig
	logger *slog.Logger

	mu                 sync.Mutex
	state              circuitState
	consecutiveFailures int
	openedAt           time.Time
	halfOpenInFlight   int
}

type circuitPermit struct {
	halfOpen bool
}

func newCircuitBreaker(config CircuitBreakerConfig, logger *slog.Logger) *circuitBreaker {
	if config.FailureThreshold <= 0 {
		config.FailureThreshold = 3
	}
	if config.OpenTimeout <= 0 {
		config.OpenTimeout = 10 * time.Second
	}
	if config.HalfOpenMaxRequests <= 0 {
		config.HalfOpenMaxRequests = 1
	}
	if logger == nil {
		logger = slog.Default()
	}
	return &circuitBreaker{
		config: config,
		logger: logger,
		state:  circuitClosed,
	}
}

func (cb *circuitBreaker) serveHTTP(w http.ResponseWriter, r *http.Request, next http.Handler) {
	permit, allowed, retryAfter := cb.allow(time.Now())
	if !allowed {
		if retryAfter > 0 {
			seconds := int(math.Ceil(retryAfter.Seconds()))
			if seconds < 1 {
				seconds = 1
			}
			w.Header().Set("Retry-After", strconv.Itoa(seconds))
		}
		writeProxyError(w, http.StatusServiceUnavailable, "circuit_breaker_open", "upstream circuit breaker is open", cb.logger)
		return
	}

	recorder := &breakerResponseWriter{ResponseWriter: w, status: http.StatusOK}
	next.ServeHTTP(recorder, r)
	cb.complete(permit, recorder.status < http.StatusInternalServerError, time.Now())
}

func (cb *circuitBreaker) allow(now time.Time) (circuitPermit, bool, time.Duration) {
	if !cb.config.Enabled {
		return circuitPermit{}, true, 0
	}

	cb.mu.Lock()
	defer cb.mu.Unlock()

	switch cb.state {
	case circuitClosed:
		return circuitPermit{}, true, 0
	case circuitOpen:
		remaining := cb.config.OpenTimeout - now.Sub(cb.openedAt)
		if remaining > 0 {
			return circuitPermit{}, false, remaining
		}
		cb.state = circuitHalfOpen
		cb.halfOpenInFlight = 0
		fallthrough
	case circuitHalfOpen:
		if cb.halfOpenInFlight >= cb.config.HalfOpenMaxRequests {
			return circuitPermit{}, false, cb.config.OpenTimeout
		}
		cb.halfOpenInFlight++
		return circuitPermit{halfOpen: true}, true, 0
	default:
		cb.state = circuitClosed
		return circuitPermit{}, true, 0
	}
}

func (cb *circuitBreaker) complete(permit circuitPermit, success bool, now time.Time) {
	if !cb.config.Enabled {
		return
	}

	cb.mu.Lock()
	defer cb.mu.Unlock()

	if permit.halfOpen {
		if cb.halfOpenInFlight > 0 {
			cb.halfOpenInFlight--
		}
		if success {
			cb.state = circuitClosed
			cb.consecutiveFailures = 0
			cb.openedAt = time.Time{}
		} else {
			cb.state = circuitOpen
			cb.consecutiveFailures = cb.config.FailureThreshold
			cb.openedAt = now
		}
		return
	}

	// A request admitted while closed may finish after another request has
	// already opened the breaker. Its result must not close or reopen it.
	if cb.state != circuitClosed {
		return
	}
	if success {
		cb.consecutiveFailures = 0
		return
	}
	cb.consecutiveFailures++
	if cb.consecutiveFailures >= cb.config.FailureThreshold {
		cb.state = circuitOpen
		cb.openedAt = now
	}
}

type breakerResponseWriter struct {
	http.ResponseWriter
	status      int
	wroteHeader bool
}

func (w *breakerResponseWriter) WriteHeader(status int) {
	if w.wroteHeader {
		return
	}
	w.status = status
	w.wroteHeader = true
	w.ResponseWriter.WriteHeader(status)
}

func (w *breakerResponseWriter) Write(body []byte) (int, error) {
	if !w.wroteHeader {
		w.WriteHeader(http.StatusOK)
	}
	return w.ResponseWriter.Write(body)
}

func (w *breakerResponseWriter) Unwrap() http.ResponseWriter {
	return w.ResponseWriter
}

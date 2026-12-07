// Package redis provides a pooled go-redis client, key-value operations, health checks, and safe key builders.
package redis

import (
	"fmt"
	"strings"
)

const (
	// NamespaceRateLimit is the canonical key namespace for rate-limit state.
	NamespaceRateLimit = "rate_limit"
	// NamespaceHealth is the canonical key namespace for health-check probes.
	NamespaceHealth = "health"
	// MaxKeyLength bounds Redis key size to prevent oversized keys.
	MaxKeyLength = 256
)

// BuildKey constructs a namespaced Redis key (e.g., "rate_limit:user_101") after validating all segments.
func BuildKey(namespace string, parts ...string) (string, error) {
	if err := validateNamespace(namespace); err != nil {
		return "", err
	}
	if len(parts) == 0 {
		return "", fmt.Errorf("at least one key part is required")
	}

	cleaned := make([]string, 0, len(parts)+1)
	cleaned = append(cleaned, namespace)
	for i, part := range parts {
		if err := validateSegment(part); err != nil {
			return "", fmt.Errorf("invalid key part at index %d: %w", i, err)
		}
		cleaned = append(cleaned, part)
	}

	key := strings.Join(cleaned, ":")
	if len(key) > MaxKeyLength {
		return "", fmt.Errorf("redis key length %d exceeds max %d", len(key), MaxKeyLength)
	}
	return key, nil
}

// RateLimitKey builds a rate-limit Redis key for the given subject (e.g., "rate_limit:user_101").
func RateLimitKey(subject string) (string, error) {
	return BuildKey(NamespaceRateLimit, subject)
}

// ValidateKey ensures a pre-built Redis key follows "<namespace>:<segment>..." rules and contains no unsafe characters.
func ValidateKey(key string) error {
	if key == "" {
		return fmt.Errorf("redis key cannot be empty")
	}
	if len(key) > MaxKeyLength {
		return fmt.Errorf("redis key length %d exceeds max %d", len(key), MaxKeyLength)
	}
	segments := strings.Split(key, ":")
	if len(segments) < 2 {
		return fmt.Errorf("redis key %q must be namespaced as <namespace>:<identifier>", key)
	}
	if err := validateNamespace(segments[0]); err != nil {
		return err
	}
	for i, seg := range segments[1:] {
		if err := validateSegment(seg); err != nil {
			return fmt.Errorf("invalid key segment %d in %q: %w", i+1, key, err)
		}
	}
	return nil
}

func validateNamespace(ns string) error {
	if ns == "" {
		return fmt.Errorf("redis key namespace cannot be empty")
	}
	for i := 0; i < len(ns); i++ {
		c := ns[i]
		isLower := c >= 'a' && c <= 'z'
		isDigit := c >= '0' && c <= '9'
		isUnderscore := c == '_'
		if i == 0 && !isLower {
			return fmt.Errorf("redis key namespace %q must start with a lowercase letter", ns)
		}
		if !isLower && !isDigit && !isUnderscore {
			return fmt.Errorf("redis key namespace %q contains invalid character %q", ns, c)
		}
	}
	return nil
}

func validateSegment(seg string) error {
	if seg == "" {
		return fmt.Errorf("segment cannot be empty")
	}
	for i := 0; i < len(seg); i++ {
		c := seg[i]
		isAlphaNum := (c >= 'a' && c <= 'z') || (c >= 'A' && c <= 'Z') || (c >= '0' && c <= '9')
		isSafePunct := c == '_' || c == '-' || c == '.'
		if !isAlphaNum && !isSafePunct {
			return fmt.Errorf("segment %q contains disallowed character %q", seg, c)
		}
	}
	return nil
}

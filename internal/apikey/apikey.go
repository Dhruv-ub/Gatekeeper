// Package apikey implements API key issuance, verification, and revocation.
package apikey

import (
	"context"
	"errors"
	"time"

	"github.com/Dhruv-ub/gatekeeper/internal/ratelimit"
)

var (
	ErrNotFound     = errors.New("API key not found")
	ErrInvalidKey   = errors.New("invalid API key")
	ErrInvalidInput = errors.New("invalid API key input")
)

// Key is the persisted API-key record. SecretHash contains no recoverable secret.
type Key struct {
	ID         string
	Name       string
	SecretHash []byte
	Policy     ratelimit.Policy
	CreatedAt  time.Time
	RevokedAt  *time.Time
}

// Principal represents the identity and rate-limit policy of an authenticated key.
type Principal struct {
	ID     string
	Name   string
	Policy ratelimit.Policy
}

// Store persists API-key records.
type Store interface {
	Create(ctx context.Context, key Key) error
	FindByID(ctx context.Context, id string) (Key, error)
	Revoke(ctx context.Context, id string) error
}

// Authenticator verifies a presented API key.
type Authenticator interface {
	Authenticate(ctx context.Context, token string) (Principal, error)
}

package apikey

import (
	"context"
	"crypto/hmac"
	"crypto/rand"
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"errors"
	"fmt"
	"strings"
	"unicode/utf8"

	"github.com/Dhruv-ub/gatekeeper/internal/ratelimit"
)

const (
	keyPrefix       = "gk_"
	keyIDBytes      = 16
	keySecretBytes  = 32
	minPepperLength = 32
	maxNameLength   = 128
)

// Service issues and verifies API keys using an HMAC-SHA-256 digest.
type Service struct {
	store  Store
	pepper []byte
}

// IssuedKey contains the plaintext token only at creation time.
type IssuedKey struct {
	ID     string
	Token  string
	Name   string
	Policy ratelimit.Policy
}

// NewService constructs an API-key service with a server-side hashing pepper.
func NewService(store Store, pepper []byte) (*Service, error) {
	if store == nil {
		return nil, fmt.Errorf("API key store cannot be nil")
	}
	if len(pepper) < minPepperLength {
		return nil, fmt.Errorf("API key hash secret must be at least %d bytes", minPepperLength)
	}
	return &Service{
		store:  store,
		pepper: append([]byte(nil), pepper...),
	}, nil
}

// Create generates a one-time plaintext key and persists only its keyed digest.
func (s *Service) Create(ctx context.Context, name string, policy ratelimit.Policy) (IssuedKey, error) {
	name = strings.TrimSpace(name)
	if name == "" || len(name) > maxNameLength || !utf8.ValidString(name) {
		return IssuedKey{}, fmt.Errorf("%w: name must be between 1 and %d bytes", ErrInvalidInput, maxNameLength)
	}
	if err := policy.Validate(); err != nil {
		return IssuedKey{}, fmt.Errorf("%w: invalid rate-limit policy: %v", ErrInvalidInput, err)
	}
	policy.Burst = policy.EffectiveBurst()

	var idBytes [keyIDBytes]byte
	if _, err := rand.Read(idBytes[:]); err != nil {
		return IssuedKey{}, fmt.Errorf("generate API key ID: %w", err)
	}
	var secretBytes [keySecretBytes]byte
	if _, err := rand.Read(secretBytes[:]); err != nil {
		return IssuedKey{}, fmt.Errorf("generate API key secret: %w", err)
	}

	id := hex.EncodeToString(idBytes[:])
	secret := base64.RawURLEncoding.EncodeToString(secretBytes[:])
	token := keyPrefix + id + "." + secret
	digest := s.digest(secret)
	if err := s.store.Create(ctx, Key{
		ID:         id,
		Name:       name,
		SecretHash: digest,
		Policy:     policy,
	}); err != nil {
		return IssuedKey{}, fmt.Errorf("persist API key: %w", err)
	}

	return IssuedKey{
		ID:     id,
		Token:  token,
		Name:   name,
		Policy: policy,
	}, nil
}

// Authenticate validates a token and returns its trusted identity and rate-limit policy.
func (s *Service) Authenticate(ctx context.Context, token string) (Principal, error) {
	id, secret, err := parseToken(token)
	if err != nil {
		return Principal{}, ErrInvalidKey
	}

	key, err := s.store.FindByID(ctx, id)
	if errors.Is(err, ErrNotFound) {
		return Principal{}, ErrInvalidKey
	}
	if err != nil {
		return Principal{}, fmt.Errorf("look up API key: %w", err)
	}
	if key.RevokedAt != nil || !hmac.Equal(key.SecretHash, s.digest(secret)) {
		return Principal{}, ErrInvalidKey
	}

	return Principal{
		ID:     key.ID,
		Name:   key.Name,
		Policy: key.Policy,
	}, nil
}

// Revoke permanently disables an API key.
func (s *Service) Revoke(ctx context.Context, id string) error {
	if !validID(id) {
		return ErrNotFound
	}
	if err := s.store.Revoke(ctx, id); err != nil {
		return fmt.Errorf("revoke API key: %w", err)
	}
	return nil
}

func (s *Service) digest(secret string) []byte {
	mac := hmac.New(sha256.New, s.pepper)
	_, _ = mac.Write([]byte(secret))
	return mac.Sum(nil)
}

func parseToken(token string) (string, string, error) {
	if !strings.HasPrefix(token, keyPrefix) {
		return "", "", ErrInvalidKey
	}
	id, secret, ok := strings.Cut(strings.TrimPrefix(token, keyPrefix), ".")
	if !ok || !validID(id) {
		return "", "", ErrInvalidKey
	}
	decoded, err := base64.RawURLEncoding.DecodeString(secret)
	if err != nil || len(decoded) != keySecretBytes {
		return "", "", ErrInvalidKey
	}
	return id, secret, nil
}

func validID(id string) bool {
	if len(id) != keyIDBytes*2 {
		return false
	}
	_, err := hex.DecodeString(id)
	return err == nil
}

var _ Authenticator = (*Service)(nil)

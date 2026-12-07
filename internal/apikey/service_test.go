package apikey

import (
	"context"
	"errors"
	"testing"
	"time"

	"github.com/Dhruv-ub/gatekeeper/internal/ratelimit"
)

type memoryStore struct {
	keys map[string]Key
}

func newMemoryStore() *memoryStore {
	return &memoryStore{keys: make(map[string]Key)}
}

func (s *memoryStore) Create(_ context.Context, key Key) error {
	s.keys[key.ID] = key
	return nil
}

func (s *memoryStore) FindByID(_ context.Context, id string) (Key, error) {
	key, ok := s.keys[id]
	if !ok {
		return Key{}, ErrNotFound
	}
	return key, nil
}

func (s *memoryStore) Revoke(_ context.Context, id string) error {
	key, ok := s.keys[id]
	if !ok {
		return ErrNotFound
	}
	now := time.Now()
	key.RevokedAt = &now
	s.keys[id] = key
	return nil
}

func TestServiceCreatesAuthenticatesAndRevokesKeys(t *testing.T) {
	store := newMemoryStore()
	service, err := NewService(store, []byte("a-test-hash-secret-with-at-least-32-bytes"))
	if err != nil {
		t.Fatalf("NewService failed: %v", err)
	}
	policy := ratelimit.Policy{Limit: 12, Window: time.Minute}
	issued, err := service.Create(context.Background(), "customer integration", policy)
	if err != nil {
		t.Fatalf("Create failed: %v", err)
	}
	if issued.Token == "" || issued.ID == "" {
		t.Fatal("Create returned an empty token or ID")
	}

	stored := store.keys[issued.ID]
	if len(stored.SecretHash) != 32 {
		t.Fatalf("stored hash length = %d, want 32", len(stored.SecretHash))
	}
	if string(stored.SecretHash) == issued.Token {
		t.Fatal("stored API key hash must not contain the plaintext token")
	}
	if stored.Policy != issued.Policy || issued.Policy.Burst != policy.Limit {
		t.Fatalf("stored policy = %+v, issued policy = %+v", stored.Policy, issued.Policy)
	}

	principal, err := service.Authenticate(context.Background(), issued.Token)
	if err != nil {
		t.Fatalf("Authenticate failed: %v", err)
	}
	if principal.ID != issued.ID || principal.Name != issued.Name || principal.Policy != issued.Policy {
		t.Fatalf("Authenticate returned principal %+v", principal)
	}

	if _, err := service.Authenticate(context.Background(), issued.Token+"x"); !errors.Is(err, ErrInvalidKey) {
		t.Fatalf("Authenticate with altered token error = %v, want ErrInvalidKey", err)
	}
	if err := service.Revoke(context.Background(), issued.ID); err != nil {
		t.Fatalf("Revoke failed: %v", err)
	}
	if _, err := service.Authenticate(context.Background(), issued.Token); !errors.Is(err, ErrInvalidKey) {
		t.Fatalf("Authenticate after revocation error = %v, want ErrInvalidKey", err)
	}
}

func TestServiceRejectsWeakPepperAndInvalidPolicy(t *testing.T) {
	if _, err := NewService(newMemoryStore(), []byte("too short")); err == nil {
		t.Fatal("NewService accepted a weak hash secret")
	}

	service, err := NewService(newMemoryStore(), []byte("a-test-hash-secret-with-at-least-32-bytes"))
	if err != nil {
		t.Fatalf("NewService failed: %v", err)
	}
	if _, err := service.Create(context.Background(), "name", ratelimit.Policy{Limit: 0, Window: time.Second}); !errors.Is(err, ErrInvalidInput) {
		t.Fatalf("Create with invalid policy error = %v, want ErrInvalidInput", err)
	}
	if _, err := service.Create(context.Background(), " ", ratelimit.Policy{Limit: 1, Window: time.Second}); !errors.Is(err, ErrInvalidInput) {
		t.Fatalf("Create with blank name error = %v, want ErrInvalidInput", err)
	}
}

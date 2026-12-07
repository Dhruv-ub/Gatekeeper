package tests

import (
	"context"
	"errors"
	"os"
	"testing"
	"time"

	"github.com/Dhruv-ub/gatekeeper/internal/apikey"
	"github.com/Dhruv-ub/gatekeeper/internal/postgres"
	"github.com/Dhruv-ub/gatekeeper/internal/ratelimit"
)

func TestAPIKeyPostgresLifecycle(t *testing.T) {
	dsn := os.Getenv("POSTGRES_DSN")
	if dsn == "" {
		t.Skip("POSTGRES_DSN is not configured")
	}

	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	pool, err := postgres.Open(ctx, dsn)
	if err != nil {
		t.Fatalf("postgres.Open failed: %v", err)
	}
	defer pool.Close()
	if err := pool.Migrate(ctx); err != nil {
		t.Fatalf("Migrate failed: %v", err)
	}

	service, err := apikey.NewService(pool, []byte("integration-test-pepper-with-at-least-32-bytes"))
	if err != nil {
		t.Fatalf("NewService failed: %v", err)
	}
	issued, err := service.Create(ctx, "integration", ratelimit.Policy{
		Limit:  7,
		Window: 30 * time.Second,
		Burst:  9,
	})
	if err != nil {
		t.Fatalf("Create failed: %v", err)
	}
	defer func() {
		cleanupCtx, cleanupCancel := context.WithTimeout(context.Background(), 5*time.Second)
		defer cleanupCancel()
		if err := service.Revoke(cleanupCtx, issued.ID); err != nil && !errors.Is(err, apikey.ErrNotFound) {
			t.Errorf("cleanup revoke failed: %v", err)
		}
	}()

	principal, err := service.Authenticate(ctx, issued.Token)
	if err != nil {
		t.Fatalf("Authenticate failed: %v", err)
	}
	if principal.ID != issued.ID || principal.Policy != issued.Policy {
		t.Fatalf("principal = %+v, want key ID %q and policy %+v", principal, issued.ID, issued.Policy)
	}
	if err := service.Revoke(ctx, issued.ID); err != nil {
		t.Fatalf("Revoke failed: %v", err)
	}
	if _, err := service.Authenticate(ctx, issued.Token); !errors.Is(err, apikey.ErrInvalidKey) {
		t.Fatalf("Authenticate after revoke error = %v, want ErrInvalidKey", err)
	}
}

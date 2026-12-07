package postgres

import (
	"context"
	"errors"
	"fmt"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgtype"

	"github.com/Dhruv-ub/gatekeeper/internal/apikey"
)

var _ apikey.Store = (*Pool)(nil)

// Create stores a new API-key digest and its per-key rate-limit policy.
func (p *Pool) Create(ctx context.Context, key apikey.Key) error {
	_, err := p.pool.Exec(ctx, `
		INSERT INTO api_keys (id, name, secret_hash, rate_limit, window_ms, burst)
		VALUES ($1, $2, $3, $4, $5, $6)
	`, key.ID, key.Name, key.SecretHash, key.Policy.Limit, key.Policy.Window.Milliseconds(), key.Policy.EffectiveBurst())
	if err != nil {
		return fmt.Errorf("insert API key: %w", err)
	}
	return nil
}

// FindByID returns a key record, including revoked records for explicit rejection.
func (p *Pool) FindByID(ctx context.Context, id string) (apikey.Key, error) {
	var key apikey.Key
	var windowMS int64
	var revokedAt pgtype.Timestamptz
	err := p.pool.QueryRow(ctx, `
		SELECT id, name, secret_hash, rate_limit, window_ms, burst, created_at, revoked_at
		FROM api_keys
		WHERE id = $1
	`, id).Scan(
		&key.ID,
		&key.Name,
		&key.SecretHash,
		&key.Policy.Limit,
		&windowMS,
		&key.Policy.Burst,
		&key.CreatedAt,
		&revokedAt,
	)
	if errors.Is(err, pgx.ErrNoRows) {
		return apikey.Key{}, apikey.ErrNotFound
	}
	if err != nil {
		return apikey.Key{}, fmt.Errorf("select API key: %w", err)
	}
	key.Policy.Window = time.Duration(windowMS) * time.Millisecond
	if revokedAt.Valid {
		key.RevokedAt = &revokedAt.Time
	}
	return key, nil
}

// Revoke marks a key revoked without deleting its audit record.
func (p *Pool) Revoke(ctx context.Context, id string) error {
	result, err := p.pool.Exec(ctx, `
		UPDATE api_keys
		SET revoked_at = COALESCE(revoked_at, now())
		WHERE id = $1
	`, id)
	if err != nil {
		return fmt.Errorf("update API key revocation: %w", err)
	}
	if result.RowsAffected() == 0 {
		return apikey.ErrNotFound
	}
	return nil
}

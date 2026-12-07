CREATE TABLE api_keys (
    id TEXT PRIMARY KEY,
    name TEXT NOT NULL CHECK (length(name) BETWEEN 1 AND 128),
    secret_hash BYTEA NOT NULL CHECK (octet_length(secret_hash) = 32),
    rate_limit INTEGER NOT NULL CHECK (rate_limit > 0),
    window_ms BIGINT NOT NULL CHECK (window_ms > 0),
    burst INTEGER NOT NULL CHECK (burst > 0),
    created_at TIMESTAMPTZ NOT NULL DEFAULT now(),
    revoked_at TIMESTAMPTZ
);

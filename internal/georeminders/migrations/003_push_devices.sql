CREATE TABLE geo_push_devices (
    user_id BIGINT NOT NULL,
    session_id TEXT NOT NULL,
    environment TEXT NOT NULL CHECK (environment IN ('development', 'production')),
    token TEXT NOT NULL,
    registered_at TIMESTAMPTZ NOT NULL DEFAULT clock_timestamp(),
    session_expires_at TIMESTAMPTZ NOT NULL,
    PRIMARY KEY (user_id, session_id),
    UNIQUE (environment, token)
);

CREATE TABLE geo_push_receipts (
    event_id BIGINT NOT NULL REFERENCES geo_deliveries(id) ON DELETE CASCADE,
    environment TEXT NOT NULL,
    token_hash BYTEA NOT NULL,
    attempt_id UUID NOT NULL,
    lease_until TIMESTAMPTZ NOT NULL,
    completed BOOLEAN NOT NULL DEFAULT false,
    PRIMARY KEY (event_id, environment, token_hash)
);

CREATE TABLE geo_push_revoked_sessions (
    user_id BIGINT NOT NULL,
    session_id TEXT NOT NULL,
    expires_at TIMESTAMPTZ NOT NULL,
    PRIMARY KEY (user_id, session_id)
);

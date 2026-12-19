SELECT pg_advisory_xact_lock(688195097);
CREATE TABLE IF NOT EXISTS mobile_command_migrations (
    version integer PRIMARY KEY,
    applied_at timestamptz NOT NULL DEFAULT now()
);

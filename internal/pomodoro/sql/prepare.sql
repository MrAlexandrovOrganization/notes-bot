SELECT pg_advisory_xact_lock(688195067);
CREATE TABLE IF NOT EXISTS mobile_pomodoro_migrations (
    version integer PRIMARY KEY,
    applied_at timestamptz NOT NULL DEFAULT now()
);

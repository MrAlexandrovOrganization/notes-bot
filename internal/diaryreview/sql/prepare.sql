SELECT pg_advisory_xact_lock(688195098);
CREATE TABLE IF NOT EXISTS mobile_diary_review_migrations (
    version integer PRIMARY KEY,
    applied_at timestamptz NOT NULL DEFAULT now()
);

SELECT pg_advisory_xact_lock(688195120);
CREATE SCHEMA IF NOT EXISTS notes_learning;
CREATE TABLE IF NOT EXISTS notes_learning.migrations (
    version integer PRIMARY KEY,
    applied_at timestamptz NOT NULL DEFAULT now()
);

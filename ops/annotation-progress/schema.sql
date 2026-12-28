\set ON_ERROR_STOP on
BEGIN;
CREATE SCHEMA IF NOT EXISTS annotation_progress;
CREATE TABLE IF NOT EXISTS annotation_progress.snapshots (
    sampled_at timestamptz NOT NULL DEFAULT clock_timestamp(),
    source text NOT NULL CHECK (source IN ('notes', 'gallery')),
    metrics jsonb NOT NULL CHECK (jsonb_typeof(metrics) = 'object')
);
CREATE UNIQUE INDEX IF NOT EXISTS snapshots_source_moscow_day
    ON annotation_progress.snapshots (source, ((sampled_at AT TIME ZONE 'Europe/Moscow')::date));
CREATE INDEX IF NOT EXISTS snapshots_source_time
    ON annotation_progress.snapshots (source, sampled_at);
GRANT USAGE ON SCHEMA annotation_progress TO notes_progress_reader, notes_progress_writer;
GRANT SELECT ON annotation_progress.snapshots TO notes_progress_reader;
GRANT INSERT (source, metrics) ON annotation_progress.snapshots TO notes_progress_writer;
COMMIT;

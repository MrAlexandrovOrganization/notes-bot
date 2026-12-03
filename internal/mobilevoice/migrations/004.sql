ALTER TABLE mobile_voice_jobs
    ADD COLUMN recorded_at timestamptz NOT NULL DEFAULT now(),
    ADD COLUMN archived boolean NOT NULL DEFAULT false;
ALTER TABLE web_voice_jobs
    ADD COLUMN recorded_at timestamptz NOT NULL DEFAULT now(),
    ADD COLUMN archived boolean NOT NULL DEFAULT false;

-- Older queued jobs have no immutable arrival time. Retain the best date
-- available for recordings that can still be archived.
UPDATE mobile_voice_jobs SET recorded_at = next_at WHERE status = 'queued';
UPDATE web_voice_jobs SET recorded_at = next_at WHERE status = 'queued';

INSERT INTO voice_archive_schema_migrations (version) VALUES (4);

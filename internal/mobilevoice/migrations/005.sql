ALTER TABLE mobile_voice_jobs ADD COLUMN retry_generation bigint NOT NULL DEFAULT 0,
    ADD COLUMN retry_id uuid;
ALTER TABLE web_voice_jobs ADD COLUMN retry_generation bigint NOT NULL DEFAULT 0,
    ADD COLUMN retry_id uuid;
CREATE TABLE voice_retry_requests (
    web boolean NOT NULL,
    job_id uuid NOT NULL,
    retry_id uuid NOT NULL,
    PRIMARY KEY (web, job_id, retry_id)
);
INSERT INTO voice_retry_schema_migrations (version) VALUES (5);

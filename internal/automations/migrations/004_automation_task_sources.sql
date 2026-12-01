-- Earlier queued jobs must keep their original Core idempotency fingerprint.
ALTER TABLE automation_task_executions ADD COLUMN track_origin BOOLEAN NOT NULL DEFAULT false;

CREATE TABLE automation_workflows (
    id BIGSERIAL PRIMARY KEY,
    user_id BIGINT NOT NULL,
    revision BIGINT NOT NULL CHECK (revision > 0),
    name TEXT NOT NULL,
    payload BYTEA NOT NULL,
    enabled BOOLEAN NOT NULL,
    deleted BOOLEAN NOT NULL DEFAULT false,
    trigger_kind TEXT NOT NULL CHECK (trigger_kind IN ('place', 'task')),
    trigger_subject TEXT NOT NULL,
    trigger_value TEXT NOT NULL,
    starts_at TIMESTAMPTZ NOT NULL DEFAULT clock_timestamp()
);
CREATE INDEX automation_workflows_trigger
    ON automation_workflows (trigger_kind, trigger_subject, trigger_value, user_id)
    WHERE enabled AND NOT deleted;

CREATE TABLE automation_workflow_saves (
    user_id BIGINT NOT NULL,
    request_id UUID NOT NULL,
    input_hash BYTEA NOT NULL,
    result BYTEA NOT NULL,
    PRIMARY KEY (user_id, request_id)
);

CREATE TABLE automation_workflow_runs (
    id BIGSERIAL PRIMARY KEY,
    workflow_id BIGINT NOT NULL REFERENCES automation_workflows(id),
    workflow_name TEXT NOT NULL,
    user_id BIGINT NOT NULL,
    event_key TEXT NOT NULL,
    payload BYTEA NOT NULL,
    state JSONB NOT NULL DEFAULT '{}',
    status TEXT NOT NULL DEFAULT 'pending' CHECK (status IN ('pending', 'running', 'completed', 'failed', 'cancelled')),
    started_at TIMESTAMPTZ NOT NULL,
    due_at TIMESTAMPTZ NOT NULL,
    retry_at TIMESTAMPTZ NOT NULL,
    expires_at TIMESTAMPTZ NOT NULL,
    lease_token UUID,
    lease_until TIMESTAMPTZ,
    attempts INTEGER NOT NULL DEFAULT 0,
    UNIQUE (workflow_id, event_key)
);
CREATE INDEX automation_workflow_runs_due ON automation_workflow_runs (user_id, retry_at, id)
    WHERE status IN ('pending', 'running');
CREATE INDEX automation_workflow_runs_history ON automation_workflow_runs (user_id, started_at DESC, id DESC);

CREATE TABLE automation_workflow_location_cursors (
    user_id BIGINT PRIMARY KEY,
    sequence BIGINT NOT NULL DEFAULT 0
);

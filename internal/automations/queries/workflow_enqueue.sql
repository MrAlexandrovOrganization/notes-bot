WITH matched AS (
    SELECT id, user_id, name, payload
    FROM automation_workflows
    WHERE trigger_kind = $1 AND trigger_subject = $2 AND trigger_value = $3
      AND starts_at <= $4 AND enabled AND NOT deleted AND user_id = $8
      AND ($9::bigint[] IS NULL OR id = ANY($9::bigint[]))
    FOR SHARE
)
INSERT INTO automation_workflow_runs
    (workflow_id, workflow_name, user_id, event_key, payload, started_at, due_at, retry_at, expires_at)
SELECT id, name, user_id, $5, payload, $6, $6, $6, $7 FROM matched
ON CONFLICT (workflow_id, event_key) DO NOTHING

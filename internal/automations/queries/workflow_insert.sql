INSERT INTO automation_workflows (user_id, revision, name, payload, enabled, trigger_kind, trigger_subject, trigger_value)
VALUES ($1, 1, $2, $3, $4, $5, $6, $7)
RETURNING id, revision

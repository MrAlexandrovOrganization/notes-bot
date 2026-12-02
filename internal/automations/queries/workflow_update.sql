UPDATE automation_workflows
SET revision = revision + 1, name = $4, payload = $5, enabled = $6,
    trigger_kind = $7, trigger_subject = $8, trigger_value = $9, starts_at = clock_timestamp()
WHERE user_id = $1 AND id = $2 AND revision = $3 AND NOT deleted
RETURNING id, revision

UPDATE automation_workflow_runs
SET status = $5, state = $6, due_at = $7, retry_at = $8, expires_at = $9,
    attempts = CASE WHEN $10 THEN 0 ELSE attempts END, lease_token = NULL, lease_until = NULL
WHERE user_id = $1 AND id = $2 AND lease_token = $3 AND lease_until > $4 AND status = 'running'

UPDATE automation_workflow_runs
SET status = 'failed', lease_token = NULL, lease_until = NULL
WHERE user_id = $1 AND status IN ('pending', 'running') AND expires_at <= $2
  AND (lease_until IS NULL OR lease_until <= $2)

UPDATE automation_workflow_runs
SET status = 'cancelled', lease_token = NULL, lease_until = NULL
WHERE user_id = $1 AND workflow_id = $2 AND status IN ('pending', 'running')

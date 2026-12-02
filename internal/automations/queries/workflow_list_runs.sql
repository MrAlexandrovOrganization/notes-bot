SELECT id, workflow_id, workflow_name, status, started_at, due_at FROM automation_workflow_runs
WHERE user_id = $1 ORDER BY started_at DESC, id DESC LIMIT 100

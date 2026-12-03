INSERT INTO automation_workflow_task_outputs (run_id, step_id, operation_id, reminder)
VALUES ($1, $2, $3, $4)
ON CONFLICT (run_id, step_id) DO NOTHING

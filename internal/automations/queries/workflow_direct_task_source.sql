SELECT run.workflow_id, output.step_id::text
FROM automation_workflow_task_outputs output
JOIN automation_workflow_runs run ON run.id = output.run_id
WHERE output.operation_id = $1 AND NOT output.reminder AND run.user_id = $2

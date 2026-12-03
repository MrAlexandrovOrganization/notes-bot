SELECT run.workflow_id, output.step_id::text
FROM reminders r
JOIN automation_workflow_task_outputs output ON output.operation_id = r.request_id
JOIN automation_workflow_runs run ON run.id = output.run_id AND run.user_id = r.user_id
WHERE r.id = $1 AND r.user_id = $2 AND output.reminder

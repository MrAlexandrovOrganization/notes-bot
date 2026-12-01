-- Keep the existing ledger and its records for reminder rules.
INSERT INTO automation_reminder_task_runs(rule_id,task_id)
VALUES($1,$2) ON CONFLICT(rule_id,task_id) DO NOTHING

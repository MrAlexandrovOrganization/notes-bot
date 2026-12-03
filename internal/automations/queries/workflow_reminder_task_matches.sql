SELECT id, payload FROM automation_workflows
WHERE trigger_kind = 'reminder_task' AND trigger_subject = $1 AND trigger_value = $2
  AND starts_at <= $3 AND enabled AND NOT deleted AND user_id = $4
FOR SHARE

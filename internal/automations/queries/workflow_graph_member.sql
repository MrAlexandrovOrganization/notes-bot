SELECT payload FROM automation_workflows
WHERE user_id = $1 AND id = $2 AND NOT deleted

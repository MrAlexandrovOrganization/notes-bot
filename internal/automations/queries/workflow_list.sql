SELECT id, revision, payload FROM automation_workflows
WHERE user_id = $1 AND NOT deleted ORDER BY id

UPDATE automation_workflows
SET deleted = true, enabled = false, revision = revision + 1
WHERE user_id = $1 AND id = $2 AND revision = $3 AND NOT deleted

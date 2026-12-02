SELECT coalesce((SELECT sequence FROM automation_workflow_location_cursors WHERE user_id = $1), 0)

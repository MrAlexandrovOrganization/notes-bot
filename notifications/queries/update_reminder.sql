UPDATE reminders
SET title = $3, schedule_type = $4, schedule_params = $5, next_fire_at = $6, create_task = $7
WHERE id = $1 AND user_id = $2 AND is_active
RETURNING id, user_id, title, schedule_type, schedule_params, next_fire_at, is_active, create_task, COALESCE(request_id::text, '');

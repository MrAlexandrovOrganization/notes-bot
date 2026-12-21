SELECT id, user_id, title, schedule_type, schedule_params, next_fire_at, is_active, create_task, COALESCE(request_id::text, '')
FROM reminders
WHERE id = $1 AND user_id = $2;

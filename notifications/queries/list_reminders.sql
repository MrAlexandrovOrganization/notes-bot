SELECT id, user_id, title, schedule_type, schedule_params, next_fire_at, is_active, create_task, COALESCE(request_id::text, '')
FROM reminders
WHERE user_id = $1 AND is_active
ORDER BY next_fire_at, id;

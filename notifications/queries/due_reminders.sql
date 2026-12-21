SELECT id, user_id, title, schedule_type, schedule_params, next_fire_at, is_active, create_task, COALESCE(request_id::text, '')
FROM reminders
WHERE is_active AND next_fire_at <= NOW()
FOR UPDATE SKIP LOCKED;

INSERT INTO reminders (user_id, request_id, request_hash, title, schedule_type, next_fire_at, create_task, schedule_params)
VALUES ($1, $2, $3, $4, $5, $6, $7, $8)
ON CONFLICT (user_id, request_id) WHERE request_id IS NOT NULL DO NOTHING
RETURNING id, user_id, title, schedule_type, schedule_params, next_fire_at, is_active, create_task, request_id::text;

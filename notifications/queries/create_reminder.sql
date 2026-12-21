INSERT INTO reminders (user_id, title, schedule_type, schedule_params, next_fire_at, create_task)
VALUES ($1, $2, $3, $4, $5, $6)
RETURNING id, user_id, title, schedule_type, schedule_params, next_fire_at, is_active, create_task, '' AS request_id;

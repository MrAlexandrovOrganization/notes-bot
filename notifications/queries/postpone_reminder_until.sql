UPDATE reminders
SET next_fire_at = $3
WHERE id = $1 AND user_id = $2 AND is_active AND $3::timestamptz > NOW()
  AND ($4::timestamptz IS NULL OR next_fire_at = $4 OR next_fire_at = $3)
RETURNING id, user_id, title, schedule_type, schedule_params, next_fire_at, is_active, create_task, COALESCE(request_id::text, '');

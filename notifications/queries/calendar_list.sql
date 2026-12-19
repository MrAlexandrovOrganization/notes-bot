SELECT id::text, version, title, starts_at, ends_at, category, task_id, task_date,
       reminder_minutes, tz_offset
FROM calendar_events WHERE user_id = $1 ORDER BY starts_at, id;

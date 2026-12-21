WITH advanced AS (
    UPDATE reminders
       SET is_active = $3::timestamptz IS NOT NULL,
           next_fire_at = COALESCE($3::timestamptz, next_fire_at),
           last_fired_at = NOW()
     WHERE id = $1 AND next_fire_at = $2 AND is_active
    RETURNING id, user_id, title, create_task, last_fired_at
)
INSERT INTO calendar_firings (reminder_id, user_id, title, create_task, fired_at, event_id, scheduled_at)
SELECT a.id, a.user_id, a.title, a.create_task, a.last_fired_at, e.id, $2
FROM advanced a
LEFT JOIN calendar_events e ON e.reminder_id = a.id AND e.user_id = a.user_id;

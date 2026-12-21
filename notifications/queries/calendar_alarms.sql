-- Read immutable history and current schedules in the same statement snapshot.
SELECT f.reminder_id, f.title, '' AS schedule_type, NULL::jsonb AS schedule_params,
       COALESCE(f.scheduled_at, f.fired_at), true AS fired, f.create_task, COALESCE(f.event_id::text, '')
FROM calendar_firings f
WHERE f.user_id = $1 AND COALESCE(f.scheduled_at, f.fired_at) >= $2 AND COALESCE(f.scheduled_at, f.fired_at) < $3
UNION ALL
SELECT r.id, r.title, r.schedule_type, r.schedule_params, r.next_fire_at,
       false, r.create_task, COALESCE(e.id::text, '')
FROM reminders r
LEFT JOIN calendar_events e ON e.reminder_id = r.id AND e.user_id = r.user_id
WHERE r.user_id = $1 AND r.is_active AND r.next_fire_at < $3;

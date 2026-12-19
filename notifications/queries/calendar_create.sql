INSERT INTO calendar_events
(user_id,id,title,starts_at,ends_at,category,task_id,task_date,reminder_minutes,tz_offset,reminder_id)
VALUES ($1,$2,$3,$4,$5,$6,$7,$8,$9,$10,$11)
ON CONFLICT DO NOTHING RETURNING version;

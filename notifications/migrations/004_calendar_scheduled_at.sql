-- Keep processing timestamps intact, including the original primary key.
-- NULL means the old occurrence could not be reconstructed.
ALTER TABLE calendar_firings ADD COLUMN scheduled_at timestamptz;

-- A completed one-shot retains the exact due instant, including any snooze.
UPDATE calendar_firings f
SET scheduled_at = r.next_fire_at
FROM reminders r
WHERE r.id = f.reminder_id AND r.user_id = f.user_id
  AND r.schedule_type = 'once' AND NOT r.is_active
  AND r.last_fired_at = f.fired_at AND r.next_fire_at <= f.fired_at;

-- For the last recurring firing, only recover a slot on the processing
-- date if the saved rule and next occurrence agree on the local clock.
-- Do not project current rules over older history or infer missing days.
WITH rules AS (
    SELECT r.id, r.user_id, r.title, r.last_fired_at, r.next_fire_at, r.created_at,
           r.schedule_type, r.schedule_params AS params,
           CASE WHEN (r.schedule_params->>'tz_offset') ~ '^-?[0-9]{1,2}$'
                THEN (r.schedule_params->>'tz_offset')::int END AS offset_hours
    FROM reminders r
    WHERE r.schedule_type IN ('daily','weekly','monthly','yearly')
      AND r.next_fire_at > r.last_fired_at
), local_times AS (
    SELECT *, (last_fired_at AT TIME ZONE 'UTC') + offset_hours * interval '1 hour' AS processed,
              (next_fire_at AT TIME ZONE 'UTC') + offset_hours * interval '1 hour' AS upcoming
    FROM rules WHERE offset_hours BETWEEN -12 AND 14
), slots AS (
    SELECT *, next_fire_at - (upcoming::date - processed::date) * interval '24 hours' AS due
    FROM local_times
    WHERE (params->>'hour') = extract(hour FROM upcoming)::int::text
      AND (params->>'minute') = extract(minute FROM upcoming)::int::text
      AND extract(second FROM upcoming) = 0
      AND CASE schedule_type
          WHEN 'daily' THEN upcoming::date = processed::date + 1
          WHEN 'weekly' THEN (params->'days') @> jsonb_build_array(extract(isodow FROM processed)::int - 1)
          WHEN 'monthly' THEN params->>'day_of_month' = extract(day FROM processed)::int::text
          WHEN 'yearly' THEN params->>'day' = extract(day FROM processed)::int::text
                         AND params->>'month' = extract(month FROM processed)::int::text
      END
)
UPDATE calendar_firings f
SET scheduled_at = s.due
FROM slots s
WHERE f.reminder_id = s.id AND f.user_id = s.user_id AND f.title = s.title
  AND f.fired_at = s.last_fired_at AND s.due BETWEEN s.created_at AND f.fired_at;

CREATE INDEX calendar_firings_schedule_window
    ON calendar_firings(user_id, COALESCE(scheduled_at, fired_at));

WITH params AS (
    SELECT (now() AT TIME ZONE 'Europe/Moscow')::date AS today,
           nullif(${days:sqlstring}, 'all')::int AS num_days
), bounds AS (
    SELECT today, today - (num_days - 1) AS first_day,
           (today - (num_days - 1))::timestamp AT TIME ZONE 'Europe/Moscow' AS since
    FROM params
), events AS (
    -- Read the preceding night even if only its wake date is in scope.
    SELECT source, origin, metric, kind, started_at, ended_at
    FROM public.health_metrics CROSS JOIN bounds
    WHERE (metric = 'workout' OR (metric = 'sleep' AND kind IN ('asleep','core','deep','rem','awake')))
      AND started_at < ended_at AND ended_at <= now()
      AND (since IS NULL OR ended_at > since - interval '24 hours')
), dates AS (
    SELECT coalesce(first_day, (SELECT min(started_at AT TIME ZONE 'Europe/Moscow')::date FROM events)) AS start_day,
           today, since
    FROM bounds
), coverage_days AS (
    SELECT DISTINCT source, origin AS device, metric, d::date AS day
    FROM events CROSS JOIN dates
    CROSS JOIN LATERAL generate_series(
        greatest(start_day::timestamp, (started_at AT TIME ZONE 'Europe/Moscow')::date::timestamp),
        (ended_at - interval '1 microsecond') AT TIME ZONE 'Europe/Moscow', interval '1 day'
    ) AS d
), coverage AS (
    SELECT source, device, metric, min(day) AS first_day, max(day) AS last_day, count(*) AS days
    FROM coverage_days GROUP BY source, device, metric
), sleep_union AS (
    SELECT range_agg(tstzrange(started_at, ended_at)) FILTER (WHERE kind <> 'awake') AS asleep,
           range_agg(tstzrange(started_at, ended_at)) FILTER (WHERE kind = 'awake') AS awake
    FROM events WHERE metric = 'sleep'
), sleep_spans AS (
    SELECT unnest(asleep - coalesce(awake, '{}'::tstzmultirange)) AS span FROM sleep_union
), sleep_gaps AS (
    SELECT span, lower(span) - lag(upper(span)) OVER (ORDER BY span) AS gap FROM sleep_spans
), sessions AS (
    SELECT span, count(*) FILTER (WHERE gap >= interval '2 hours') OVER (ORDER BY span) AS id
    FROM sleep_gaps
), sleep_totals AS (
    SELECT min(lower(span)) AS onset, max(upper(span)) AS wake,
           sum(extract(epoch FROM upper(span) - lower(span))) / 60 AS minutes
    FROM sessions GROUP BY id
), nights AS (
    SELECT (wake AT TIME ZONE 'Europe/Moscow')::date AS day, onset, wake, minutes,
           extract(hour FROM onset AT TIME ZONE 'Europe/Moscow') BETWEEN 10 AND 17
             AND wake - onset < interval '3 hours' AS nap
    FROM sleep_totals CROSS JOIN dates WHERE since IS NULL OR wake >= since
), workout_gaps AS (
    SELECT started_at, ended_at, source, kind,
           max(ended_at) OVER (ORDER BY started_at GROUPS BETWEEN UNBOUNDED PRECEDING AND 1 PRECEDING) AS prev_end
    FROM events WHERE metric = 'workout'
), workout_groups AS (
    SELECT *, count(*) FILTER (WHERE started_at >= prev_end) OVER (ORDER BY started_at) AS id
    FROM workout_gaps
), workouts AS (
    SELECT greatest(min(started_at), since) AS started_at, max(ended_at) AS ended_at,
           extract(epoch FROM max(ended_at) - greatest(min(started_at), since)) / 60 AS minutes,
           (array_agg(initcap(source) || ' · ' || kind ORDER BY ended_at - started_at DESC, source, kind))[1] AS kind
    FROM workout_groups CROSS JOIN dates GROUP BY id, since
    HAVING since IS NULL OR max(ended_at) > since
), spans AS (
    SELECT 'sleep' AS activity, span FROM sleep_spans
    UNION ALL SELECT 'awake', unnest(awake) FROM sleep_union
    UNION ALL SELECT 'sport', tstzrange(started_at, ended_at) FROM workouts
), pieces AS (
    -- Split absolute instants before assigning the local day and hour.
    SELECT bucket AT TIME ZONE 'Europe/Moscow' AS local_time, activity,
           extract(epoch FROM least(upper(span), bucket + interval '1 hour')
                              - greatest(lower(span), bucket)) / 60 AS minutes
    FROM spans
    CROSS JOIN LATERAL generate_series(date_trunc('hour', lower(span), 'Europe/Moscow'),
        upper(span) - interval '1 microsecond', interval '1 hour') AS bucket
), observed AS (
    SELECT local_time::date AS day, extract(hour FROM local_time)::int AS h,
           sum(CASE WHEN activity = 'awake' THEN 0 ELSE minutes END) FILTER (WHERE activity <> 'sport') AS sleep,
           sum(minutes) FILTER (WHERE activity = 'sport') AS sport
    FROM pieces GROUP BY 1, 2
), hours AS (
    SELECT start_day + i AS day, grid.h, sleep, sport
    FROM dates CROSS JOIN LATERAL generate_series(0, today - start_day) AS i
    CROSS JOIN generate_series(0, 23) AS grid(h)
    LEFT JOIN observed o ON o.day = start_day + i AND o.h = grid.h
)

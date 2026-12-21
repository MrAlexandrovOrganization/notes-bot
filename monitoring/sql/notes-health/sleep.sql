-- Пауза короче двух часов связывает фазы одной ночи. Время паузы не считаем.
WITH phases AS (
    SELECT source, origin, __STREAM__ AS stream,
           kind, started_at, ended_at,
           max(ended_at) OVER (PARTITION BY source, origin ORDER BY started_at
                              GROUPS BETWEEN UNBOUNDED PRECEDING AND 1 PRECEDING) AS previous_end
    FROM public.health_metrics
    WHERE (${source:sqlstring} = 'all' OR source = ${source:sqlstring})
      AND metric = 'sleep' AND kind IN ('asleep', 'core', 'deep', 'rem', 'awake')
      AND ended_at > started_at AND ended_at <= $__timeTo()::timestamptz
      AND started_at >= $__timeFrom()::timestamptz - interval '24 hours'
), sessions AS (
    SELECT *, count(*) FILTER (WHERE previous_end IS NULL OR started_at >= previous_end + interval '2 hours')
              OVER (PARTITION BY source, origin ORDER BY started_at) AS session_id
    FROM phases
), nights AS (
    SELECT *, max(ended_at) OVER (PARTITION BY source, origin, session_id) AS wake
    FROM sessions
), ranges AS (
    SELECT greatest(date_trunc('day', wake, 'Europe/Moscow'), $__timeFrom()::timestamptz) AS day,
           source, origin, stream, stage,
           range_agg(tstzrange(started_at, ended_at, '[)')) AS periods
    FROM nights
    CROSS JOIN LATERAL (VALUES (kind), (CASE WHEN kind <> 'awake' THEN 'total' END)) k(stage)
    WHERE stage IS NOT NULL AND $__timeFilter(wake)
    GROUP BY 1, source, origin, stream, stage
), spans AS (
    -- Сводный отрезок сна иногда захватывает отдельные пробуждения.
    SELECT r.day, r.source, r.origin, r.stream, r.stage,
           unnest(CASE WHEN r.stage <> 'awake' AND a.periods IS NOT NULL
                        THEN r.periods - a.periods ELSE r.periods END) AS span
    FROM ranges r LEFT JOIN ranges a
        ON a.day = r.day AND a.source = r.source AND a.origin = r.origin AND a.stage = 'awake'
), durations AS (
    SELECT day, source, origin, stream, stage,
           extract(epoch FROM sum(upper(span) - lower(span)))::float8 AS seconds
    FROM spans
    GROUP BY day, source, origin, stream, stage
)

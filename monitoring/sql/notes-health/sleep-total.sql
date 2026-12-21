__SLEEP__, summaries AS (
    SELECT greatest(date_trunc('day', ended_at, 'Europe/Moscow'), $__timeFrom()::timestamptz) AS day,
           source, origin, __STREAM__ AS stream, value
    FROM public.health_metrics
    WHERE (${source:sqlstring} = 'all' OR source = ${source:sqlstring})
      AND metric = 'sleep_duration' AND $__timeFilter(ended_at)
)
SELECT day AS "time", seconds AS value, stream AS metric
FROM durations WHERE stage = 'total'
UNION ALL
SELECT s.day, sum(s.value), s.stream || ' · сводка'
FROM summaries s
WHERE NOT EXISTS (
    SELECT 1 FROM durations d WHERE d.source = s.source AND d.day = s.day AND d.stage = 'total'
)
GROUP BY s.day, s.source, s.origin, s.stream
ORDER BY 1;

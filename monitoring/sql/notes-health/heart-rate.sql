WITH samples AS (
    __SAMPLES__
)
SELECT greatest(date_bin(greatest(900000, $__interval_ms) * interval '1 millisecond',
                         started_at, '2000-01-01 00:00+00'::timestamptz),
                $__timeFrom()::timestamptz) AS "time",
       avg(value) AS value, stream AS metric
FROM samples
WHERE metric = 'heart_rate'
GROUP BY 1, source, origin, stream
ORDER BY 1;

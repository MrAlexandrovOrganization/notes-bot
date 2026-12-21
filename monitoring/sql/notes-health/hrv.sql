WITH samples AS (
    __SAMPLES__
)
SELECT day AS "time", avg(value) AS value,
       stream || ' · ' || upper(coalesce(nullif(kind, ''), CASE source WHEN 'apple' THEN 'SDNN' ELSE 'RMSSD' END)) AS metric
FROM samples
WHERE metric = 'hrv'
GROUP BY day, source, origin, stream, kind
ORDER BY day;

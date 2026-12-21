WITH samples AS (
    __SAMPLES__
)
SELECT day AS "time", sum(value) / 1000 AS value,
       stream || CASE kind WHEN 'cycling' THEN ' · велосипед' WHEN 'swimming' THEN ' · плавание' WHEN 'walking_running' THEN ' · ходьба и бег' ELSE '' END AS metric
FROM samples
WHERE metric = 'distance'
GROUP BY day, source, origin, stream, kind
ORDER BY day;

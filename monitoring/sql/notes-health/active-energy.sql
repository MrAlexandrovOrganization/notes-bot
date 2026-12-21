WITH samples AS (
    __SAMPLES__
)
SELECT day AS "time", sum(value) AS value,
       stream AS metric
FROM samples
WHERE metric = 'active_energy'
GROUP BY day, source, origin, stream
ORDER BY day;

WITH samples AS (
    __SAMPLES__
)
SELECT day AS "time", avg(value) AS value,
       stream AS metric
FROM samples
WHERE metric = 'respiratory_rate'
GROUP BY day, source, origin, stream
ORDER BY day;

WITH definitions(position, source, section, label, key, denominator) AS (
    __METRICS__
),
latest AS (
    SELECT DISTINCT ON (source) source, sampled_at, metrics
    FROM annotation_progress.snapshots
    WHERE sampled_at <= $__timeTo()::timestamptz
    ORDER BY source, sampled_at DESC
)
SELECT definitions.section AS "Раздел",
       definitions.label AS "Показатель",
       (latest.metrics ->> definitions.key)::bigint AS "Количество",
       (latest.metrics ->> definitions.denominator)::bigint AS "Всего",
       round(
           100 * (latest.metrics ->> definitions.key)::numeric
               / nullif((latest.metrics ->> definitions.denominator)::numeric, 0), 1
       ) AS "Доля, %",
       latest.sampled_at AS "Снимок"
FROM definitions
LEFT JOIN latest USING (source)
ORDER BY definitions.position;

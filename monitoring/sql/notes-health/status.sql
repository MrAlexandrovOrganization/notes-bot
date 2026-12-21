WITH sources(id, title) AS (
    VALUES ('apple', 'Apple Здоровье'), ('huawei', 'Huawei Health Kit')
)
SELECT s.title AS "Источник",
       CASE WHEN count(m.metric) = 0 THEN 'Нет записей за период'
            ELSE 'Есть данные' END AS "За период",
       max(m.ended_at) AS "Последнее измерение",
       max(m.synced_at) AS "Последняя загрузка",
       count(DISTINCT m.metric) AS "Показателей",
       count(m.metric) AS "Записей"
FROM sources s LEFT JOIN public.health_metrics m
    ON m.source = s.id AND (
        (m.metric IN ('sleep', 'sleep_duration') AND $__timeFilter(ended_at))
        OR (m.metric NOT IN ('sleep', 'sleep_duration') AND $__timeFilter(started_at))
    )
WHERE ${source:sqlstring} = 'all' OR s.id = ${source:sqlstring}
GROUP BY s.id, s.title
ORDER BY s.id;

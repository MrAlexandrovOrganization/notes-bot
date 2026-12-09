SELECT id AS "ID точки", latitude, longitude, recorded_at AS "Время измерения",
       source::text AS "Источник",
       CASE
           WHEN zone_base_hidden IS NOT NULL THEN 'Правило зоны'
           ELSE 'Правило координат'
       END AS "Тип правила"
FROM public.locations
WHERE hidden
  AND source::text IN (${source:sqlstring})
  AND $__timeFilter(recorded_at)
  AND __BLACKLISTED__
ORDER BY recorded_at, id;

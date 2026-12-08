SELECT z.latitude, z.longitude,
       z.name || ' · ' || CASE z.mode WHEN 'inside' THEN 'внутри' ELSE 'снаружи' END AS label,
       z.radius_m AS "Радиус, м",
       CASE
           WHEN NOT z.enabled THEN 'Выключена'
           WHEN z.starts_at > CURRENT_TIMESTAMP THEN 'Ожидает начала'
           WHEN EXISTS (
               SELECT FROM public.location_zone_blacklist_exceptions e
               WHERE e.rule_id = z.id
                 AND e.starts_at <= CURRENT_TIMESTAMP AND CURRENT_TIMESTAMP < e.ends_at
           ) THEN 'Действует исключение'
           ELSE 'Включена'
       END AS "Состояние",
       z.starts_at AS "Начало действия"
FROM public.location_zone_blacklist z
ORDER BY z.name, z.id;

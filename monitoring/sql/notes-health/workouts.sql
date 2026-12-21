WITH samples AS (
    __SAMPLES__
)
SELECT started_at AS "Начало", stream AS "Источник",
       CASE WHEN source = 'apple' THEN
           CASE kind
               WHEN '13' THEN 'Велосипед' WHEN '16' THEN 'Эллипс'
               WHEN '20' THEN 'Функциональная тренировка' WHEN '24' THEN 'Поход'
               WHEN '35' THEN 'Гребля' WHEN '37' THEN 'Бег' WHEN '44' THEN 'Лестница'
               WHEN '46' THEN 'Плавание' WHEN '50' THEN 'Силовая тренировка'
               WHEN '52' THEN 'Ходьба' WHEN '57' THEN 'Йога' WHEN '3000' THEN 'Другое'
               ELSE 'Apple · ' || kind
           END
       ELSE 'Huawei · ' || kind END AS "Вид",
       max(value) FILTER (WHERE metric = 'workout') AS "Время",
       max(value) FILTER (WHERE metric = 'workout_distance') / 1000 AS "км",
       max(value) FILTER (WHERE metric = 'workout_energy') AS "ккал"
FROM samples
WHERE metric IN ('workout', 'workout_distance', 'workout_energy')
GROUP BY started_at, ended_at, source, origin, stream, kind
ORDER BY started_at DESC, stream
LIMIT 100;

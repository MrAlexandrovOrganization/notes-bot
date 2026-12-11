WITH bounds AS (
    SELECT ($__timeFrom()::timestamptz AT TIME ZONE 'Europe/Moscow')::date AS first_day,
           LEAST(
               ($__timeTo()::timestamptz AT TIME ZONE 'Europe/Moscow')::date,
               (CURRENT_TIMESTAMP AT TIME ZONE 'Europe/Moscow')::date
           ) AS last_day
),
days AS (
    SELECT first_day + offset_days AS day
    FROM bounds
    CROSS JOIN LATERAL generate_series(0, last_day - first_day) AS series(offset_days)
),
counts AS (
    SELECT completed_tasks_by_day.day, completed
    FROM public.completed_tasks_by_day
    CROSS JOIN bounds
    WHERE completed_tasks_by_day.day BETWEEN first_day AND last_day
)
SELECT days.day::timestamp AT TIME ZONE 'Europe/Moscow' AS "time",
       COALESCE(counts.completed, 0) AS "Выполнено"
FROM days
LEFT JOIN counts USING (day)
ORDER BY days.day;

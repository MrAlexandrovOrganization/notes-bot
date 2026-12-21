__SLEEP__
SELECT day AS "Дата", stream AS "Источник",
       max(seconds) FILTER (WHERE stage = 'core') AS "Лёгкий",
       max(seconds) FILTER (WHERE stage = 'deep') AS "Глубокий",
       max(seconds) FILTER (WHERE stage = 'rem') AS "REM",
       max(seconds) FILTER (WHERE stage = 'awake') AS "Бодрствование"
FROM durations
GROUP BY day, source, origin, stream
HAVING bool_or(stage IN ('core', 'deep', 'rem', 'awake'))
ORDER BY day DESC, stream;

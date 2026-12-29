, stages AS (
    SELECT kind, range_agg(tstzrange(started_at, ended_at)) AS periods
    FROM events WHERE metric='sleep' AND kind IN ('core','deep','rem') GROUP BY kind
), phase_minutes AS (
    SELECT n.day, n.onset, n.nap, kind,
           round(sum(extract(epoch FROM upper(part) - lower(part))) / 60, 1) AS minutes
    FROM nights n CROSS JOIN stages CROSS JOIN sleep_union
    CROSS JOIN LATERAL unnest((periods * tstzmultirange(tstzrange(n.onset,n.wake)))
        - coalesce(awake, '{}'::tstzmultirange)) AS part
    GROUP BY n.day,n.onset,n.nap,kind
)
SELECT day::text AS "Дата", CASE WHEN nap THEN 'Дневной' ELSE 'Ночной' END AS "Сон",
       max(minutes) FILTER (WHERE kind='core') AS "Базовый",
       max(minutes) FILTER (WHERE kind='deep') AS "Глубокий",
       max(minutes) FILTER (WHERE kind='rem') AS "REM"
FROM phase_minutes GROUP BY day,onset,nap ORDER BY onset DESC

WITH definitions(position, source, section, label, key, denominator) AS (
    __METRICS__
),
latest AS (
    SELECT DISTINCT ON (source) source, sampled_at, metrics
    FROM annotation_progress.snapshots
    WHERE sampled_at <= $__timeTo()::timestamptz
    ORDER BY source, sampled_at DESC
),
periods(days, label) AS (
    VALUES (1, 'День'), (7, 'Неделя')
),
comparisons AS (
    SELECT definitions.position, definitions.section, definitions.label,
           periods.days, periods.label AS period,
           latest.sampled_at AS last_at, baseline.sampled_at AS first_at,
           (latest.metrics ->> definitions.key)::bigint AS last_count,
           (baseline.metrics ->> definitions.key)::bigint AS first_count,
           (latest.metrics ->> definitions.denominator)::bigint AS last_total,
           (baseline.metrics ->> definitions.denominator)::bigint AS first_total
    FROM definitions
    JOIN latest USING (source)
    CROSS JOIN periods
    LEFT JOIN LATERAL (
        SELECT sampled_at, metrics
        FROM annotation_progress.snapshots
        WHERE source = latest.source
          AND sampled_at >= (
              (latest.sampled_at AT TIME ZONE 'Europe/Moscow')::date - periods.days
          )::timestamp AT TIME ZONE 'Europe/Moscow'
          AND sampled_at < (
              (latest.sampled_at AT TIME ZONE 'Europe/Moscow')::date - periods.days + 1
          )::timestamp AT TIME ZONE 'Europe/Moscow'
        ORDER BY sampled_at DESC
        LIMIT 1
    ) AS baseline ON true
    WHERE definitions.key IN (
        'media_total', 'people_assigned', 'people_pending', 'places_selected',
        'places_pending', 'scan_with_faces', 'groups_confirmed', 'days_total',
        'days_people_decided', 'days_places_decided', 'days_both_decided'
    )
)
SELECT period AS "Период", section AS "Раздел", label AS "Показатель",
       last_count AS "Количество", last_total AS "Всего",
       round(100 * last_count::numeric / nullif(last_total, 0), 1) AS "Доля, %",
       last_count - first_count AS "Δ количества",
       round(
           100 * (last_count::numeric / nullif(last_total, 0)
                   - first_count::numeric / nullif(first_total, 0)), 1
       ) AS "Δ доли, п. п.",
       first_at AS "Базовый снимок", last_at AS "Последний снимок"
FROM comparisons
ORDER BY days, position;

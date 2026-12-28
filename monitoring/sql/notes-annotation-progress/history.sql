WITH definitions(position, source, section, label, key, denominator) AS (
    __METRICS__
)
SELECT snapshots.sampled_at AS "time",
       definitions.section || ' · ' || definitions.label AS metric,
       round(
           100 * (snapshots.metrics ->> definitions.key)::numeric
               / nullif((snapshots.metrics ->> definitions.denominator)::numeric, 0), 1
       )::double precision AS value
FROM annotation_progress.snapshots
JOIN definitions USING (source)
WHERE $__timeFilter(snapshots.sampled_at)
  AND definitions.key IN ('people_assigned', 'places_selected', 'days_both_decided')
  AND snapshots.metrics ? definitions.key
ORDER BY snapshots.sampled_at, definitions.position;

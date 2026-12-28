WITH definitions(position, source, section, label, key, denominator) AS (
    __METRICS__
)
SELECT snapshots.sampled_at AS "time",
       definitions.section || ' · ' || definitions.label AS metric,
       (snapshots.metrics ->> definitions.key)::bigint AS value
FROM annotation_progress.snapshots
JOIN definitions USING (source)
WHERE $__timeFilter(snapshots.sampled_at)
  AND definitions.key IN (
      'media_total', 'people_assigned', 'places_selected', 'scan_with_faces',
      'groups_confirmed', 'days_total', 'days_both_decided'
  )
  AND snapshots.metrics ? definitions.key
ORDER BY snapshots.sampled_at, definitions.position;

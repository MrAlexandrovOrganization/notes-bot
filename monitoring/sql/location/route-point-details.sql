SELECT recorded_at AS "time", id, latitude, longitude, accuracy, date,
       source::text AS source, provider, hidden, quality_reason,
       __BLACKLISTED__ AS blacklisted
FROM locations
WHERE source::text IN (${source:sqlstring})
  AND $__timeFilter(recorded_at)
  AND (
    NOT hidden
    OR (${show_blocked:sqlstring} = 'yes' AND __BLACKLISTED__)
    OR (${show_hidden:sqlstring} = 'yes' AND NOT __BLACKLISTED__)
  )
ORDER BY recorded_at, id;

SELECT source, origin, __STREAM__ AS stream, metric, kind, value,
       started_at, ended_at, synced_at,
       greatest(date_trunc('day', started_at, 'Europe/Moscow'), $__timeFrom()::timestamptz) AS day
FROM public.health_metrics
WHERE (${source:sqlstring} = 'all' OR source = ${source:sqlstring})
  AND $__timeFilter(started_at)

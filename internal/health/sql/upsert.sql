INSERT INTO public.measurements AS m
(source, sample_id, metric, started_at, ended_at, value, unit, origin, kind)
VALUES ($1,$2,$3,$4,$5,$6,$7,$8,$9)
ON CONFLICT (source,sample_id) DO UPDATE SET
(metric,started_at,ended_at,value,unit,origin,kind,synced_at) =
(EXCLUDED.metric,EXCLUDED.started_at,EXCLUDED.ended_at,EXCLUDED.value,
 EXCLUDED.unit,EXCLUDED.origin,EXCLUDED.kind,now())
WHERE NOT m.deleted AND
 (m.metric,m.started_at,m.ended_at,m.value,m.unit,m.origin,m.kind) IS DISTINCT FROM
 (EXCLUDED.metric,EXCLUDED.started_at,EXCLUDED.ended_at,EXCLUDED.value,
  EXCLUDED.unit,EXCLUDED.origin,EXCLUDED.kind);

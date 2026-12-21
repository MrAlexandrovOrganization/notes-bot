-- Provider IDs are immutable. Keep only the key so a delayed replay
-- cannot restore deleted facts, including the two derived workout values.
INSERT INTO public.measurements AS m (source, sample_id, deleted)
SELECT DISTINCT $1::text, id, true FROM unnest($2::text[]) AS ids(id)
ON CONFLICT (source,sample_id) DO UPDATE SET
 deleted=true, metric=NULL, started_at=NULL, ended_at=NULL, value=NULL,
 unit=NULL, origin=NULL, kind=NULL, synced_at=now()
WHERE NOT m.deleted;

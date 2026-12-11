SELECT id, content_hash, content
FROM public.notes
WHERE id > $1 AND completed_tasks_source_hash IS DISTINCT FROM content_hash
ORDER BY id
LIMIT $2;

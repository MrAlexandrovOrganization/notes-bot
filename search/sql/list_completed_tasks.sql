SELECT content
FROM public.notes
WHERE completed_tasks_source_hash = content_hash
  AND completed_tasks ?| $1::text[]
ORDER BY id;

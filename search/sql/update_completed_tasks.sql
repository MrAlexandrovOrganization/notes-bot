UPDATE public.notes
SET completed_tasks = $3::jsonb,
    completed_tasks_source_hash = $2
WHERE id = $1 AND content_hash = $2
    AND completed_tasks_source_hash IS DISTINCT FROM $2;

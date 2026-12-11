ALTER TABLE public.notes
    ADD COLUMN IF NOT EXISTS completed_tasks JSONB,
    ADD COLUMN IF NOT EXISTS completed_tasks_source_hash BYTEA;

CREATE INDEX IF NOT EXISTS notes_pending_completed_tasks
    ON public.notes (id)
    WHERE completed_tasks_source_hash IS DISTINCT FROM content_hash;

CREATE OR REPLACE VIEW public.completed_tasks_by_day AS
SELECT item.key::date AS day, sum(item.value::integer) AS completed
FROM public.notes AS note
CROSS JOIN LATERAL jsonb_each_text(note.completed_tasks) AS item
WHERE note.completed_tasks_source_hash = note.content_hash
GROUP BY item.key;

WITH daily AS (
    SELECT frontmatter
    FROM public.notes
    WHERE relpath ~ '^Daily/[0-9]{2}-[A-Za-z]{3}-[0-9]{4}\.md$'
      AND note_date < ((statement_timestamp() AT TIME ZONE 'Europe/Moscow') - interval '7 hours')::date
)
SELECT jsonb_build_object(
    'days_total', count(*),
    'days_people_decided', count(*) FILTER (WHERE frontmatter->>'notes_people_state' IN ('selected', 'none')),
    'days_places_decided', count(*) FILTER (WHERE frontmatter->>'notes_places_state' IN ('selected', 'none')),
    'days_both_decided', count(*) FILTER (WHERE frontmatter->>'notes_people_state' IN ('selected', 'none')
                                           AND frontmatter->>'notes_places_state' IN ('selected', 'none'))
)
FROM daily;

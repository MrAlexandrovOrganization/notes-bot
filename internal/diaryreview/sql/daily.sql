SELECT DISTINCT ON (note_date, kind)
    note_date, kind, action_key::text, paragraph_id, revision, op, value,
    coalesce(target::text, ''),
    op = 'later' AND created_at + interval '24 hours' > statement_timestamp() AS deferred
FROM mobile_diary_review_actions
WHERE note_date = ANY ($1::date[]) AND kind IN ('people', 'places')
ORDER BY note_date, kind, sequence_no DESC;

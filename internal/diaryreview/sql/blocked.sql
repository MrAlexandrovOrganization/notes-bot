SELECT paragraph_id FROM (
    SELECT DISTINCT ON (paragraph_id) paragraph_id, op, created_at
    FROM mobile_diary_review_actions
    WHERE paragraph_id = ANY ($1::text[])
    ORDER BY paragraph_id, sequence_no DESC
) latest
WHERE op = 'answer'
   OR (op = 'later' AND created_at + interval '24 hours' > statement_timestamp());

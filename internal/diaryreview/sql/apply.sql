WITH latest AS (
    SELECT action_key, note_date, revision, op, created_at
    FROM mobile_diary_review_actions
    WHERE paragraph_id = $2
    ORDER BY sequence_no DESC LIMIT 1
)
INSERT INTO mobile_diary_review_actions
    (action_key, paragraph_id, note_date, revision, op, value, target)
SELECT $1::uuid, $2, $3::date, $4, $5, $6, nullif($7::text, '')::uuid
WHERE CASE WHEN $5 = 'undo' THEN
    EXISTS (
        SELECT FROM latest WHERE op IN ('answer','later')
            AND action_key = nullif($7::text, '')::uuid AND note_date = $3 AND revision = $4
    )
ELSE
    NOT EXISTS (
        SELECT FROM latest WHERE op = 'answer'
            OR (op = 'later' AND created_at + interval '24 hours' > statement_timestamp())
    )
END
ON CONFLICT (action_key) DO NOTHING;

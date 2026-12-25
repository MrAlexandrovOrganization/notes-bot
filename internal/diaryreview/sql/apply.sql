-- A paragraph's identity is stable across revisions. For a day, the card ID
-- changes with the source text, but all revisions share one decision per kind.
WITH latest AS (
    SELECT action_key, paragraph_id, note_date, revision, op, created_at
    FROM mobile_diary_review_actions
    WHERE kind = $8 AND (($8 = '' AND paragraph_id = $2) OR ($8 <> '' AND note_date = $3::date))
    ORDER BY sequence_no DESC LIMIT 1
)
INSERT INTO mobile_diary_review_actions
    (action_key, paragraph_id, note_date, revision, op, value, target, kind)
SELECT $1::uuid, $2, $3::date, $4, $5, $6, nullif($7::text, '')::uuid, $8
WHERE CASE
    WHEN $5 = 'undo' THEN EXISTS (
        SELECT FROM latest WHERE op IN ('answer','later')
            AND action_key = nullif($7::text, '')::uuid AND paragraph_id = $2 AND note_date = $3 AND revision = $4
    )
    -- The day editor supplies the last key it saw, or '' for a first answer.
    WHEN $9::text IS NOT NULL THEN coalesce((SELECT action_key::text FROM latest), '') = $9
    ELSE NOT EXISTS (
        SELECT FROM latest WHERE op = 'answer'
            OR (op = 'later' AND created_at + interval '24 hours' > statement_timestamp())
    )
END
ON CONFLICT (action_key) DO NOTHING;

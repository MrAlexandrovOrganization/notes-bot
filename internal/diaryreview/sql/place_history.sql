-- Resolve the latest action before filtering: removing a place, undoing an
-- answer or switching it to "none" must also remove that day's evidence.
WITH latest AS (
    SELECT DISTINCT ON (note_date) note_date, sequence_no, op, value
    FROM mobile_diary_review_actions
    WHERE kind = 'places' AND note_date <> $1::date
    ORDER BY note_date, sequence_no DESC
)
SELECT label, count(*), min(abs(note_date - $1::date)),
       count(*) FILTER (WHERE extract(isodow FROM note_date) = extract(isodow FROM $1::date))
FROM latest
CROSS JOIN LATERAL jsonb_array_elements_text(
    CASE WHEN op = 'answer' AND value NOT IN ('none', 'unknown')
         THEN value::jsonb ELSE '[]'::jsonb END
) AS places(label)
GROUP BY label
ORDER BY max(sequence_no) DESC, label;

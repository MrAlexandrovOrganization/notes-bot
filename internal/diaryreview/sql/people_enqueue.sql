-- Only a newly added name can request a file. Carry over the binding of
-- unchanged labels on edit, including names with no matching legacy file.
WITH prior AS (
  SELECT action_key, value, op FROM mobile_diary_review_actions
  WHERE kind = 'people' AND note_date = $2 AND action_key <> $1::uuid
  ORDER BY sequence_no DESC LIMIT 1
), existing AS (
  SELECT label, l.person_id, l.may_create
  FROM prior p
  CROSS JOIN LATERAL jsonb_array_elements_text(
    CASE WHEN p.op = 'answer' AND p.value NOT IN ('none','unknown') THEN p.value::jsonb ELSE '[]' END
  ) WITH ORDINALITY AS item(label, n)
  LEFT JOIN mobile_diary_person_links l ON NOT l.gallery AND l.action_key=p.action_key AND l.ordinal=n-1
)
INSERT INTO mobile_diary_person_links (gallery, action_key, ordinal, person_id, may_create)
SELECT false, $1, n-1, e.person_id, coalesce(e.may_create, e.label IS NULL)
FROM jsonb_array_elements_text($3::jsonb) WITH ORDINALITY AS item(label, n)
LEFT JOIN existing e ON e.label = item.label;

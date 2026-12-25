WITH latest AS (
  SELECT DISTINCT ON (note_date) action_key, note_date, value, op
  FROM mobile_diary_review_actions WHERE kind = 'people'
  ORDER BY note_date, sequence_no DESC
), items AS (
  SELECT false AS gallery, action_key, note_date, (n-1)::integer AS ordinal, label, NULL::text AS selected_id
  FROM latest
  CROSS JOIN LATERAL jsonb_array_elements_text(
    CASE WHEN op = 'answer' AND value NOT IN ('none','unknown') THEN value::jsonb ELSE '[]' END
  ) WITH ORDINALITY AS item(label, n)
  UNION ALL
  SELECT true, key, NULL, ordinal, name, person_id
  FROM jsonb_to_recordset($1::jsonb) AS photos(key uuid, ordinal integer, name text, person_id text)
)
SELECT i.gallery, i.action_key::text, i.ordinal, i.label, i.note_date,
    coalesce(l.person_id::text,''), coalesce(l.may_create,false), coalesce(i.selected_id,'')
FROM items i LEFT JOIN mobile_diary_person_links l USING (gallery, action_key, ordinal)
ORDER BY i.note_date, i.action_key, i.ordinal;

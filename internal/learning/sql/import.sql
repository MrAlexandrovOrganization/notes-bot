INSERT INTO notes_learning.cards AS c(owner_id, guid, content)
SELECT $1, item->>'id', item FROM jsonb_array_elements($2::jsonb) AS item
ON CONFLICT (owner_id, guid) DO UPDATE SET content = excluded.content
WHERE c.content IS DISTINCT FROM excluded.content;

SELECT coalesce(last.revision,0), coalesce(last.due_at,0), coalesce(last.interval_sec,0)
FROM notes_learning.cards c
LEFT JOIN LATERAL (
    SELECT revision, due_at, interval_sec FROM notes_learning.reviews
    WHERE owner_id=c.owner_id AND guid=c.guid ORDER BY revision DESC LIMIT 1
) last ON true
WHERE c.owner_id=$1 AND c.guid=$2;

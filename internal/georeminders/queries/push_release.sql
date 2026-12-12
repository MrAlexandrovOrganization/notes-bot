DELETE FROM geo_push_receipts
WHERE event_id = $1 AND environment = $2 AND token_hash = $3 AND attempt_id = $4 AND NOT completed

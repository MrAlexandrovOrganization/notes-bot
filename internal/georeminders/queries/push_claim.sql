INSERT INTO geo_push_receipts(event_id, environment, token_hash, attempt_id, lease_until)
SELECT $1, $2, $3, $4, now() + interval '15 seconds'
WHERE EXISTS (
    SELECT 1 FROM geo_push_devices
    WHERE user_id = $5 AND environment = $2 AND token = $6 AND session_expires_at > now()
)
ON CONFLICT (event_id, environment, token_hash) DO UPDATE
SET attempt_id = excluded.attempt_id, lease_until = excluded.lease_until
WHERE NOT geo_push_receipts.completed AND geo_push_receipts.lease_until <= now()

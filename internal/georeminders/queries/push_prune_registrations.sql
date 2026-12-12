DELETE FROM geo_push_devices
WHERE session_expires_at <= now()
   OR (user_id = $1 AND session_id = $2 AND (environment <> $3 OR token <> $4))

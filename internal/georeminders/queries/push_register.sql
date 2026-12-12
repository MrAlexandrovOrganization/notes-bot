INSERT INTO geo_push_devices(user_id, session_id, environment, token, session_expires_at)
VALUES ($1, $2, $3, $4, $5)
ON CONFLICT (environment, token) DO UPDATE
SET user_id = excluded.user_id, session_id = excluded.session_id,
    session_expires_at = excluded.session_expires_at, registered_at = clock_timestamp()

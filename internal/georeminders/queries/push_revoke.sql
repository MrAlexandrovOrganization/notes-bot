INSERT INTO geo_push_revoked_sessions(user_id, session_id, expires_at) VALUES ($1, $2, $3)
ON CONFLICT (user_id, session_id) DO UPDATE
SET expires_at = greatest(geo_push_revoked_sessions.expires_at, excluded.expires_at)

SELECT EXISTS (
    SELECT 1 FROM geo_push_revoked_sessions WHERE user_id = $1 AND session_id = $2 AND expires_at > now()
)

DELETE FROM geo_push_revoked_sessions WHERE expires_at <= now()

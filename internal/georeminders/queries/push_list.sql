SELECT environment, token, registered_at
FROM geo_push_devices
WHERE user_id = $1 AND session_expires_at > now()
ORDER BY environment, token

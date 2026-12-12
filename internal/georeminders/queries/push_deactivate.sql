DELETE FROM geo_push_devices
WHERE user_id = $1 AND environment = $2 AND token = $3 AND registered_at <= $4

SELECT EXISTS (
    SELECT 1 FROM geo_push_receipts AS r
    JOIN geo_push_devices AS d ON d.environment = r.environment AND d.token = $5
    WHERE r.event_id = $1 AND r.environment = $2 AND r.token_hash = $3
      AND NOT r.completed AND d.user_id = $4 AND d.session_expires_at > now()
)

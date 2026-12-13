UPDATE {{jobs}}
SET status = CASE WHEN $3 THEN 'transcribing' ELSE 'queued' END,
    audio = $4,
    remote_id = CASE WHEN $3 THEN remote_id ELSE '' END,
    transcript = CASE WHEN $3 THEN transcript ELSE '' END,
    error_message = '', result_ready = $3,
    retry_generation = retry_generation + CASE WHEN $3 THEN 0 ELSE 1 END,
    retry_id = $2, next_at = now(), lease_token = NULL, lease_until = NULL,
    accepted_order = COALESCE(accepted_order, nextval('voice_accept_order_seq'))
WHERE id = $1;

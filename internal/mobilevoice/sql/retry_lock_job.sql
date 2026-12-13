SELECT id::text, status, error_message, audio_hash, audio, transcript, result_ready, remote_id
FROM {{jobs}} WHERE id = $1 FOR UPDATE;

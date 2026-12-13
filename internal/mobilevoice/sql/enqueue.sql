INSERT INTO {{jobs}} (id, note_date, note_path, audio_hash, audio)
SELECT $1, $2, $3, $4, $5
WHERE (SELECT count(*) FROM {{jobs}} WHERE status IN ('queued', 'transcribing')) < 16
  AND (SELECT COALESCE(sum(octet_length(audio)), 0) FROM {{jobs}}) + octet_length($5::bytea) <= 268435456
RETURNING id::text, status, error_message;

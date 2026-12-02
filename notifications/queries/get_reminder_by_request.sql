SELECT id, request_hash
FROM reminders
WHERE user_id = $1 AND request_id = $2;

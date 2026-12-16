INSERT INTO mobile_pomodoro (user_id, revision, timer)
VALUES ($1, 1, $2)
ON CONFLICT (user_id) DO NOTHING
RETURNING revision, timer;

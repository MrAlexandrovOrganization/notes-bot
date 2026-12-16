UPDATE mobile_pomodoro SET revision = revision + 1, timer = $2
WHERE user_id = $1 AND revision = $3
RETURNING revision, timer;

WITH candidate AS (
    SELECT id FROM calendar_task_jobs
    WHERE user_id=$1 AND status='pending' AND expires_at>now() AND next_attempt_at<=now()
      AND (lease_until IS NULL OR lease_until<=now())
    ORDER BY next_attempt_at,id FOR UPDATE SKIP LOCKED LIMIT 1
)
UPDATE calendar_task_jobs j SET lease_token=$2,lease_until=now()+interval '45 seconds',attempts=attempts+1
FROM candidate WHERE j.id=candidate.id
RETURNING j.id,j.lease_token,j.title,j.expires_at,j.task_date,j.task_id::text,0;

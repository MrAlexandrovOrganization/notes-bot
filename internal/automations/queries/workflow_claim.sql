WITH candidate AS (
    SELECT id FROM automation_workflow_runs
    WHERE user_id = $1 AND status IN ('pending', 'running')
      AND retry_at <= $2 AND expires_at > $2 AND (lease_until IS NULL OR lease_until <= $2)
    ORDER BY retry_at, id LIMIT 1 FOR UPDATE SKIP LOCKED
)
UPDATE automation_workflow_runs AS run
SET status = 'running', lease_token = $3, lease_until = $4, attempts = attempts + 1
FROM candidate
WHERE run.id = candidate.id
RETURNING run.id, run.payload, run.state, run.due_at, run.expires_at, run.attempts

UPDATE calendar_task_jobs SET status=CASE WHEN $4 THEN 'sent' ELSE 'pending' END,
    lease_token=NULL,lease_until=NULL,next_attempt_at=now()+make_interval(secs=>LEAST(300,5*attempts))
WHERE id=$1 AND user_id=$2 AND lease_token=$3 AND status='pending' AND lease_until>now();

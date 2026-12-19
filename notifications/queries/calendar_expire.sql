UPDATE calendar_task_jobs SET status='expired',lease_token=NULL,lease_until=NULL
WHERE status='pending' AND expires_at<=now() AND (lease_until IS NULL OR lease_until<=now());

INSERT INTO automation_task_executions(rule_id,source,event_id,user_id,text,due_at,expires_at,next_attempt_at,task_date,track_origin)
VALUES($1,$2,$3,$4,$5,$6,$7,$6,$8,true) ON CONFLICT(rule_id,source,event_id) DO NOTHING

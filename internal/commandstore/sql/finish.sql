UPDATE mobile_command_examples SET finished_at=now(),
    state=CASE WHEN $2 THEN 'applied' ELSE 'failed' END
WHERE id=$1 AND state='applying';

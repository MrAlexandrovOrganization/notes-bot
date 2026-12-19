UPDATE mobile_command_examples SET accepted=$2, decided_at=now(),
    confirmed=CASE WHEN $2 THEN $3::jsonb END,
    state=CASE WHEN $2 THEN 'applying' ELSE 'rejected' END
WHERE id=$1 AND state='pending';

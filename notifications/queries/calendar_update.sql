UPDATE calendar_events SET title=$3, starts_at=$4, ends_at=$5, category=$6,
    task_id=$7, task_date=$8, reminder_minutes=$9, tz_offset=$10, reminder_id=$11, version=version+1
WHERE user_id=$1 AND id=$2 AND version=$12 RETURNING version;

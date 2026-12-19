INSERT INTO reminders(user_id,title,schedule_type,schedule_params,next_fire_at)
VALUES ($1,$2,'once',$3,$4) RETURNING id;

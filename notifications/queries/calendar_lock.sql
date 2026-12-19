SELECT reminder_id FROM calendar_events WHERE user_id=$1 AND id=$2 AND version=$3 FOR UPDATE;

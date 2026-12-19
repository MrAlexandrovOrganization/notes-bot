UPDATE reminders SET is_active=false WHERE user_id=$1 AND id=$2 AND is_active;

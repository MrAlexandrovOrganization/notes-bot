SELECT payload FROM automation_rules
WHERE id=$1 AND user_id=$2 AND enabled
FOR SHARE

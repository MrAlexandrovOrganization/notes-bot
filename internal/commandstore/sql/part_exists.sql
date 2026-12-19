SELECT EXISTS (SELECT 1 FROM mobile_command_parts
WHERE recording_id=$1 AND part_index=$2 AND part_count=$3);

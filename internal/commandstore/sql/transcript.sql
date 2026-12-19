SELECT transcript FROM mobile_command_parts
WHERE recording_id=$1 AND part_count=$2 ORDER BY part_index;

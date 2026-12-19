INSERT INTO mobile_command_parts(recording_id,part_index,part_count,audio_m4a,transcript)
SELECT $1,$2,$3,$4,$5
WHERE ($2::integer=0 OR EXISTS (
    SELECT 1 FROM mobile_command_parts WHERE recording_id=$1 AND part_index=$2-1 AND part_count=$3
)) AND NOT EXISTS (SELECT 1 FROM mobile_command_examples WHERE id=$1)
ON CONFLICT (recording_id,part_index) DO NOTHING;

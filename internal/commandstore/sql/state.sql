SELECT CASE WHEN accepted IS DISTINCT FROM $2 OR ($2 AND confirmed IS DISTINCT FROM $3::jsonb)
            THEN 'conflict' ELSE state END
FROM mobile_command_examples WHERE id=$1;

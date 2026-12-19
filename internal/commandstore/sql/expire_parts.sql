DELETE FROM mobile_command_parts AS p WHERE p.created_at < now() - interval '24 hours'
AND NOT EXISTS (SELECT 1 FROM mobile_command_examples WHERE id=p.recording_id)
AND NOT EXISTS (SELECT 1 FROM mobile_command_parts newer WHERE newer.recording_id=p.recording_id
    AND newer.created_at >= now() - interval '24 hours');

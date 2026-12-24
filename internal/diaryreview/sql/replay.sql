SELECT paragraph_id = $2 AND note_date = $3 AND revision = $4
    AND kind = $8 AND op = $5 AND value = $6 AND target IS NOT DISTINCT FROM nullif($7::text, '')::uuid
FROM mobile_diary_review_actions
WHERE action_key = $1;

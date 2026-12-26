SELECT paragraph_id, revision
FROM mobile_diary_review_actions
WHERE action_key = $1 AND note_date = $2 AND kind = $3 AND op IN ('answer', 'later');

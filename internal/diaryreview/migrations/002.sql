-- Keep the original version at 1 so that the previous web image can still
-- start and insert paragraph decisions without supplying a kind.
ALTER TABLE mobile_diary_review_actions
    ADD COLUMN kind text NOT NULL DEFAULT '' CHECK (kind IN ('', 'people', 'places')),
    DROP CONSTRAINT mobile_diary_review_actions_check,
    ADD CONSTRAINT mobile_diary_review_action_valid CHECK (
        (op = 'answer' AND target IS NULL AND CASE
            WHEN value IN ('none', 'unknown') THEN true
            WHEN kind = '' THEN value IN ('thought', 'idea', 'reflection', 'coolstory')
            WHEN jsonb_typeof(value::jsonb) = 'array' THEN
                jsonb_array_length(value::jsonb) BETWEEN 1 AND 50
                AND NOT jsonb_path_exists(value::jsonb, '$[*] ? (@.type() != "string")')
            ELSE false
        END)
        OR (op = 'later' AND value = '' AND target IS NULL)
        OR (op = 'undo' AND value = '' AND target IS NOT NULL AND target <> action_key)
    );
INSERT INTO mobile_diary_review_daily_migrations (version) VALUES (2);

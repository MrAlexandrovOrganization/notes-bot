-- One Notes owner. Preserve every decision and its undo, without diary text.
CREATE TABLE mobile_diary_review_actions (
    sequence_no bigint GENERATED ALWAYS AS IDENTITY PRIMARY KEY,
    action_key uuid NOT NULL UNIQUE,
    paragraph_id text NOT NULL CHECK (paragraph_id ~ '^[0-9a-f]{64}$'),
    note_date date NOT NULL,
    revision text NOT NULL CHECK (revision ~ '^[0-9a-f]{64}$'),
    op text NOT NULL,
    value text NOT NULL,
    target uuid UNIQUE REFERENCES mobile_diary_review_actions (action_key),
    created_at timestamptz NOT NULL DEFAULT statement_timestamp(),
    CHECK (
        (op = 'answer' AND value IN ('thought','idea','reflection','coolstory','none','unknown') AND target IS NULL)
        OR (op = 'later' AND value = '' AND target IS NULL)
        OR (op = 'undo' AND value = '' AND target IS NOT NULL AND target <> action_key)
    )
);
CREATE INDEX mobile_diary_review_latest
    ON mobile_diary_review_actions (paragraph_id, sequence_no DESC);
INSERT INTO mobile_diary_review_migrations (version) VALUES (1);

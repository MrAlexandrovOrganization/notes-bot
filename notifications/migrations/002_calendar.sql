CREATE TABLE calendar_events (
    user_id bigint NOT NULL,
    id uuid NOT NULL,
    version bigint NOT NULL DEFAULT 1,
    title text NOT NULL,
    starts_at timestamptz NOT NULL,
    ends_at timestamptz NOT NULL CHECK (ends_at > starts_at),
    category text NOT NULL,
    task_id text NOT NULL,
    task_date text NOT NULL,
    reminder_minutes integer NOT NULL CHECK (reminder_minutes BETWEEN -1 AND 10080),
    reminder_id integer UNIQUE REFERENCES reminders(id) ON DELETE SET NULL,
    tz_offset integer NOT NULL,
    PRIMARY KEY (user_id,id)
);
CREATE INDEX calendar_events_start ON calendar_events(user_id, starts_at);

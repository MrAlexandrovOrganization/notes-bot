CREATE TABLE calendar_firings (
    reminder_id integer NOT NULL,
    user_id bigint NOT NULL,
    title text NOT NULL,
    create_task boolean NOT NULL,
    fired_at timestamptz NOT NULL,
    event_id uuid,
    PRIMARY KEY (reminder_id, fired_at)
);
CREATE INDEX calendar_firings_window ON calendar_firings(user_id, fired_at);

-- Legacy schedules keep only their most recent server-side firing.
INSERT INTO calendar_firings(reminder_id, user_id, title, create_task, fired_at, event_id)
SELECT r.id, r.user_id, r.title, r.create_task, r.last_fired_at, e.id
FROM reminders r LEFT JOIN calendar_events e ON e.user_id=r.user_id AND e.reminder_id=r.id
WHERE r.last_fired_at IS NOT NULL;

-- A requested diary task is independent of later edits to its calendar block.
CREATE TABLE calendar_task_jobs (
    id bigint GENERATED ALWAYS AS IDENTITY PRIMARY KEY,
    task_id uuid NOT NULL UNIQUE,
    user_id bigint NOT NULL,
    task_date text NOT NULL,
    title text NOT NULL,
    next_attempt_at timestamptz NOT NULL DEFAULT now(),
    expires_at timestamptz NOT NULL DEFAULT now() + interval '7 days',
    attempts integer NOT NULL DEFAULT 0,
    lease_token text,
    lease_until timestamptz,
    status text NOT NULL DEFAULT 'pending' CHECK (status IN ('pending','sent','expired'))
);
CREATE INDEX calendar_task_due ON calendar_task_jobs(user_id,next_attempt_at) WHERE status='pending';

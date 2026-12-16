CREATE TABLE mobile_pomodoro (
    user_id bigint PRIMARY KEY CHECK (user_id > 0),
    revision bigint NOT NULL CHECK (revision > 0),
    timer jsonb NOT NULL CHECK (jsonb_typeof(timer) = 'object')
);
INSERT INTO mobile_pomodoro_migrations (version) VALUES (1);

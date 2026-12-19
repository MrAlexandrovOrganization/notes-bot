CREATE TABLE mobile_command_examples (
    id uuid PRIMARY KEY,
    created_at timestamptz NOT NULL DEFAULT now(),
    transcript text NOT NULL,
    audio_m4a bytea CHECK (octet_length(audio_m4a) <= 786432),
    recognizer text NOT NULL,
    proposed jsonb NOT NULL,
    accepted boolean,
    decided_at timestamptz,
    confirmed jsonb,
    state text NOT NULL DEFAULT 'pending'
        CHECK (state IN ('pending','rejected','applying','applied','failed')),
    finished_at timestamptz
);
INSERT INTO mobile_command_migrations(version) VALUES (1);

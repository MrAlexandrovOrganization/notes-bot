CREATE TABLE mobile_command_parts (
    recording_id uuid NOT NULL,
    part_index integer NOT NULL CHECK (part_index >= 0),
    part_count integer NOT NULL CHECK (part_count > part_index),
    audio_m4a bytea NOT NULL CHECK (octet_length(audio_m4a) BETWEEN 12 AND 786432),
    transcript text NOT NULL,
    created_at timestamptz NOT NULL DEFAULT now(),
    PRIMARY KEY (recording_id, part_index)
);
CREATE INDEX mobile_command_parts_created_at ON mobile_command_parts (created_at);
INSERT INTO mobile_command_migrations(version) VALUES (2);

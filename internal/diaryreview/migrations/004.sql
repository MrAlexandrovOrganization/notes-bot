-- Opt-in projections. No legacy date is enrolled by a schema change.
CREATE TABLE mobile_diary_metadata (
    note_date date PRIMARY KEY,
    applied text NOT NULL DEFAULT '',
    prepared text NOT NULL DEFAULT '',
    batch text NOT NULL DEFAULT '',
    original text NOT NULL DEFAULT '',
    projected text NOT NULL DEFAULT ''
);
INSERT INTO mobile_diary_metadata_migrations(version) VALUES(4);

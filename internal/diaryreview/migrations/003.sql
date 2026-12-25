-- Keep the two old version counters unchanged so rollback can still read
-- and append every original answer. Never update the immutable action log.
CREATE TABLE mobile_diary_people (
    id uuid PRIMARY KEY,
    name text NOT NULL,
    revision text NOT NULL,
    embedded boolean NOT NULL,
    previous text[] NOT NULL
);
CREATE TABLE mobile_diary_person_links (
    gallery boolean NOT NULL,
    action_key uuid NOT NULL,
    ordinal integer NOT NULL CHECK (ordinal >= 0),
    person_id uuid REFERENCES mobile_diary_people(id),
    may_create boolean NOT NULL DEFAULT false,
    PRIMARY KEY (gallery, action_key, ordinal)
);
INSERT INTO mobile_diary_person_migrations (version) VALUES (3);

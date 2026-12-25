CREATE TABLE notes_learning.cards (
    owner_id bigint NOT NULL,
    guid text NOT NULL,
    position bigint GENERATED ALWAYS AS IDENTITY,
    content jsonb NOT NULL,
    PRIMARY KEY (owner_id, guid)
);
CREATE TABLE notes_learning.reviews (
    owner_id bigint NOT NULL,
    guid text NOT NULL,
    operation uuid NOT NULL,
    revision integer NOT NULL CHECK (revision > 0),
    grade text NOT NULL CHECK (grade IN ('again','hard','good','easy')),
    reviewed_at bigint NOT NULL,
    interval_sec bigint NOT NULL CHECK (interval_sec > 0),
    due_at bigint NOT NULL,
    PRIMARY KEY (owner_id, operation),
    UNIQUE (owner_id, guid, revision),
    FOREIGN KEY (owner_id, guid) REFERENCES notes_learning.cards
);
INSERT INTO notes_learning.migrations (version) VALUES (1);

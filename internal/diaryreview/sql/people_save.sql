INSERT INTO mobile_diary_people (id, name, revision, embedded, previous)
VALUES ($1, $2, $3, $4, $5)
ON CONFLICT (id) DO UPDATE SET name=excluded.name, revision=excluded.revision,
  embedded=excluded.embedded, previous=excluded.previous;

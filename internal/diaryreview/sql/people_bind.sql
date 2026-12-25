INSERT INTO mobile_diary_person_links (gallery, action_key, ordinal, person_id)
VALUES ($1,$2,$3,$4)
ON CONFLICT (gallery, action_key, ordinal) DO UPDATE SET person_id=excluded.person_id, may_create=false
WHERE mobile_diary_person_links.person_id IS NULL;

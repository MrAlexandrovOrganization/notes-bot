INSERT INTO mobile_diary_person_links (gallery, action_key, ordinal, may_create)
SELECT true, $1::uuid, n, true FROM generate_series(0,$2::integer-1) n
ON CONFLICT DO NOTHING;

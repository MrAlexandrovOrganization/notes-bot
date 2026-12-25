INSERT INTO mobile_diary_metadata(note_date, batch, original, projected, prepared)
VALUES ($1,$2,$3,$4,$5) ON CONFLICT DO NOTHING;

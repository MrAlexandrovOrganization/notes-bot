INSERT INTO mobile_diary_metadata(note_date) VALUES ($1)
ON CONFLICT (note_date) DO UPDATE SET batch='', original='', projected='';

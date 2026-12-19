INSERT INTO mobile_command_examples(id,transcript,audio_m4a,recognizer,proposed)
VALUES ($1,$2,$3,$4,$5) ON CONFLICT (id) DO NOTHING;

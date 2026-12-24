-- Also serialize the first decision when no row exists yet.
SELECT pg_advisory_xact_lock(hashtextextended('notes-diary-review:' || $1::text, 0));

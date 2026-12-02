SELECT pg_advisory_xact_lock(hashtextextended(format('notes-workflow:%s:%s', $1::bigint, $2::uuid), 0))

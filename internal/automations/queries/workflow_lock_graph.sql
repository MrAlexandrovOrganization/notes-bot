SELECT pg_advisory_xact_lock(hashtextextended(format('notes-workflow-graph:%s', $1::bigint), 0))

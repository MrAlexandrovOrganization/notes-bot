SELECT count(*) FROM {{jobs}} WHERE status IN ('queued', 'transcribing');

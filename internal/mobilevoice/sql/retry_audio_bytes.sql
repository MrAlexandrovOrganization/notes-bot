SELECT COALESCE(sum(octet_length(audio)), 0) FROM {{jobs}};

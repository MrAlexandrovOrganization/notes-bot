SELECT count(*), coalesce(sum(octet_length(content::text)),0)
FROM notes_learning.cards WHERE owner_id=$1;

WITH next AS (
    SELECT d.id FROM geo_deliveries d JOIN geo_rules r ON r.id=d.rule_id
    WHERE d.user_id=$1 AND r.enabled AND d.expires_at>now()
      AND NOT d.feed_published AND d.feed_publish_after<=now()
    ORDER BY d.id FOR UPDATE OF d SKIP LOCKED LIMIT 1
)
UPDATE geo_deliveries d
SET feed_publish_token=$2, feed_publish_after=now()+interval '45 seconds'
FROM next WHERE d.id=next.id
RETURNING d.id,d.title,d.place_name,d.transition,d.expires_at

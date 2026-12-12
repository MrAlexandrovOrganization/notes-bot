SELECT d.id,d.title,d.place_name,d.transition,
       d.expires_at - make_interval(secs=>r.max_age_seconds),d.expires_at
FROM geo_deliveries d JOIN geo_rules r ON r.id=d.rule_id
WHERE d.user_id=$1 AND d.mobile_observed AND d.expires_at>now() AND r.enabled
ORDER BY d.id DESC
LIMIT 100

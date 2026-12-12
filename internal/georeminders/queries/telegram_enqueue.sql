INSERT INTO geo_telegram_deliveries(id, rule_id, event_sequence, user_id, title, place_name, transition, expires_at)
SELECT d.id, d.rule_id, d.event_sequence, d.user_id, d.title, d.place_name, d.transition, d.expires_at
FROM geo_deliveries d JOIN geo_rules r ON r.id=d.rule_id
WHERE d.id=$1 AND d.user_id=$2 AND r.enabled AND d.expires_at>now()
ON CONFLICT (id) DO NOTHING

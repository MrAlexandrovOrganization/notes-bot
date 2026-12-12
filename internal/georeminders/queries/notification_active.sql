SELECT EXISTS (
    SELECT 1 FROM geo_deliveries d JOIN geo_rules r ON r.id=d.rule_id
    WHERE d.id=$1 AND d.user_id=$2 AND r.enabled AND d.expires_at>now()
)

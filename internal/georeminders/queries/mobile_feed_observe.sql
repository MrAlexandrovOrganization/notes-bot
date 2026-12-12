UPDATE geo_deliveries d SET mobile_observed=true
FROM geo_rules r
WHERE d.id=$1 AND d.user_id=$2 AND d.expires_at=$3
  AND d.expires_at>now() AND r.id=d.rule_id AND r.enabled AND NOT d.mobile_observed

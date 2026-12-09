WITH rules AS (
    SELECT enabled FROM public.location_blacklist
    UNION ALL
    SELECT enabled FROM public.location_zone_blacklist
)
SELECT count(*) FILTER (WHERE enabled) AS active_rules,
       count(*) FILTER (WHERE NOT enabled) AS disabled_rules,
    CASE WHEN EXISTS (SELECT FROM rules WHERE enabled)
         THEN (SELECT count(*) FROM public.locations
               WHERE hidden AND source::text IN (${source:sqlstring})
                 AND __BLACKLISTED__)
         ELSE 0 END AS matched_points
FROM rules;

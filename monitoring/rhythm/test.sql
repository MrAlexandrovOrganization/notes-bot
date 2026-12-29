CREATE TEMP TABLE health_metrics (
    source text, origin text, metric text, kind text, started_at timestamptz, ended_at timestamptz
);
INSERT INTO health_metrics
SELECT source, 'fixture', metric, kind,
       (d + offset_start) AT TIME ZONE 'Europe/Moscow',
       (d + offset_end) AT TIME ZONE 'Europe/Moscow'
FROM (SELECT (now() AT TIME ZONE 'Europe/Moscow')::date - 3 AS d) anchor
CROSS JOIN (VALUES
    ('apple', 'sleep', 'asleep', interval '23:30', interval '1 day 07:15'),
    ('huawei', 'sleep', 'deep', interval '23:45', interval '1 day 02:00'),
    ('apple', 'sleep', 'in_bed', interval '23:00', interval '1 day 07:30'),
    ('apple', 'sleep', 'awake', interval '1 day 09:00', interval '1 day 10:00'),
    ('apple', 'sleep', 'core', interval '1 day 13:00', interval '1 day 13:40'),
    ('apple', 'workout', '37', interval '1 day 18:45', interval '1 day 19:15'),
    ('huawei', 'workout', '1', interval '1 day 18:50', interval '1 day 19:00')
) AS fixture(source, metric, kind, offset_start, offset_end);

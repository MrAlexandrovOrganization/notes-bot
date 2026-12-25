WITH latest AS (
    SELECT DISTINCT ON (a.note_date, a.kind)
        a.note_date, a.kind, a.action_key, a.op, a.value,
        m.applied, m.prepared, m.original, m.projected
    FROM mobile_diary_review_actions a
    LEFT JOIN mobile_diary_metadata m ON m.note_date=a.note_date
    WHERE a.kind IN ('people','places') AND ($1::date IS NULL OR a.note_date=$1)
      AND CASE $2::text WHEN 'sync' THEN m.note_date IS NOT NULL
                        WHEN 'rollback' THEN m.batch=$3 AND m.batch<>''
                        ELSE m.note_date IS NULL END
    ORDER BY a.note_date, a.kind, a.sequence_no DESC
)
SELECT d.note_date, d.kind, d.action_key::text, d.op, d.value,
       coalesce(d.applied,''), coalesce(d.prepared,''), coalesce(d.original,''), coalesce(d.projected,''),
       coalesce(l.ordinal,-1), coalesce(p.id::text,''), coalesce(p.name,'')
FROM latest d
LEFT JOIN mobile_diary_person_links l ON NOT l.gallery AND l.action_key=d.action_key AND d.kind='people'
LEFT JOIN mobile_diary_people p ON p.id=l.person_id
ORDER BY d.note_date, d.kind, l.ordinal;

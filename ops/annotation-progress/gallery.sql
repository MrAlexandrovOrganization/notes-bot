-- One private, aggregate-only snapshot of the Gallery database. Run at a
-- bounded interval with a read-only role and statement timeout. Use the same
-- effective people decision and identity rules as the archive coverage API.
WITH effective_people AS MATERIALIZED (
    SELECT p.photo_id, p.tag_keys, p.ids, p.suggested_none,
           CASE WHEN p.status = 'unknown' AND EXISTS (
               SELECT FROM gallery_face_marks m
               WHERE m.photo_id = p.photo_id AND m.tagged
                 AND m.person_id <> '00000000-0000-0000-0000-000000000000'::uuid
           ) THEN 'assigned' ELSE p.status END AS status
    FROM gallery_people_status_v1 p
), memberships AS MATERIALIZED (
    SELECT p.photo_id, coalesce(nullif(p.ids ->> (t.pos::int - 1), ''), 'tag:' || t.key) AS identity
    FROM effective_people p
    CROSS JOIN LATERAL unnest(p.tag_keys) WITH ORDINALITY AS t(key, pos)
    WHERE p.status = 'assigned'
    UNION
    SELECT m.photo_id, coalesce(m.person_id::text, 'tag:' || lower(m.label))
    FROM gallery_face_marks m
    JOIN effective_people p USING (photo_id)
    WHERE p.status = 'assigned'
), people_per_photo AS (
    SELECT photo_id, count(*) AS people
    FROM memberships
    GROUP BY photo_id
), places AS (
    SELECT p.id,
           CASE WHEN a.op = 'answer' AND EXISTS (
               SELECT FROM gallery_photo_tags t
               WHERE t.photo_id = p.id AND t.tag_key = ANY(a.tag_keys)
           ) THEN 'selected'
           WHEN a.op = 'answer' AND a.answer IN ('none', 'unknown', 'inapplicable') THEN a.answer
           ELSE 'pending' END AS status
    FROM gallery_photos p
    LEFT JOIN (
        SELECT DISTINCT ON (photo_id) photo_id, op, tag_keys,
               CASE WHEN left(value, 1) = '{' THEN value::json ->> 'value' ELSE value END AS answer
        FROM gallery_notes_actions WHERE kind = 'places'
        ORDER BY photo_id, seq DESC
    ) a ON a.photo_id = p.id
), scans AS (
    SELECT p.id, CASE
        WHEN r.photo_id IS NOT NULL THEN 'failed'
        WHEN EXISTS (SELECT FROM gallery_album_faces f WHERE f.photo_id = p.id) THEN 'with_faces'
        WHEN s.verified_empty IS TRUE THEN 'verified_empty'
        WHEN s.verified_empty IS FALSE THEN 'unverified_empty'
        ELSE 'unprocessed' END AS status
    FROM gallery_photos p
    LEFT JOIN gallery_face_scans s ON s.photo_id = p.id
    LEFT JOIN gallery_face_retries r ON r.photo_id = p.id
), groups AS (
    SELECT f.album_id, count(*) AS faces, count(m.revision) AS confirmed,
           h.album_id IS NOT NULL AS hidden
    FROM gallery_visible_album_faces_v1 f
    LEFT JOIN gallery_face_marks m USING (photo_id, face_key)
    LEFT JOIN gallery_hidden_albums_v1 h USING (album_id)
    GROUP BY f.album_id, h.album_id
), people_counts AS (
    SELECT count(*) AS media_total,
           count(*) FILTER (WHERE p.status = 'assigned') AS people_assigned,
           count(*) FILTER (WHERE p.status = 'assigned' AND n.people = 1) AS people_assigned_one,
           count(*) FILTER (WHERE p.status = 'assigned' AND n.people > 1) AS people_assigned_many,
           count(*) FILTER (WHERE p.status = 'assigned' AND n.people IS NULL) AS people_assigned_unresolved,
           count(*) FILTER (WHERE p.status = 'pending') AS people_pending,
           count(*) FILTER (WHERE p.status = 'none') AS people_none,
           count(*) FILTER (WHERE p.status = 'unknown') AS people_unknown,
           count(*) FILTER (WHERE p.status = 'inapplicable') AS people_inapplicable,
           count(*) FILTER (WHERE p.status = 'skip') AS people_skipped,
           count(*) FILTER (WHERE p.status IN ('none', 'inapplicable', 'skip') AND EXISTS (
               SELECT FROM gallery_face_marks m
               WHERE m.photo_id = p.photo_id AND m.tagged
                 AND m.person_id <> '00000000-0000-0000-0000-000000000000'::uuid
           )) AS people_conflict,
           count(*) FILTER (WHERE p.suggested_none) AS people_suggested_none,
           (SELECT count(DISTINCT identity) FROM memberships
            WHERE identity NOT LIKE 'tag:%' AND identity <> '00000000-0000-0000-0000-000000000000') AS people_named_unique
    FROM effective_people p
    LEFT JOIN people_per_photo n USING (photo_id)
), place_counts AS (
    SELECT count(*) FILTER (WHERE status = 'selected') AS places_selected,
           count(*) FILTER (WHERE status = 'none') AS places_none,
           count(*) FILTER (WHERE status = 'inapplicable') AS places_inapplicable,
           count(*) FILTER (WHERE status = 'unknown') AS places_unknown,
           count(*) FILTER (WHERE status = 'pending') AS places_pending
    FROM places
), scan_counts AS (
    SELECT count(*) FILTER (WHERE status = 'unprocessed') AS scan_unprocessed,
           count(*) FILTER (WHERE status = 'unverified_empty') AS scan_unverified_empty,
           count(*) FILTER (WHERE status = 'verified_empty') AS scan_verified_empty,
           count(*) FILTER (WHERE status = 'failed') AS scan_failed,
           count(*) FILTER (WHERE status = 'with_faces') AS scan_with_faces
    FROM scans
), group_counts AS (
    SELECT count(*) FILTER (WHERE NOT hidden) AS groups_visible,
           count(*) FILTER (WHERE NOT hidden AND confirmed = 0) AS groups_anonymous,
           count(*) FILTER (WHERE NOT hidden AND confirmed < faces) AS groups_unresolved,
           count(*) FILTER (WHERE NOT hidden AND confirmed = faces) AS groups_confirmed,
           count(*) FILTER (WHERE hidden) AS groups_hidden
    FROM groups
), decision_counts AS (
    SELECT (SELECT count(*) FROM gallery_album_assignments_v1) AS album_assignment_receipts,
           count(*) FILTER (WHERE dismissed) AS offer_dismiss_receipts,
           count(*) FILTER (WHERE NOT dismissed) AS offer_restore_receipts
    FROM gallery_suggestion_decisions_v1
)
SELECT to_jsonb(people_counts) || to_jsonb(place_counts) || to_jsonb(scan_counts)
    || to_jsonb(group_counts) || to_jsonb(decision_counts)
FROM people_counts CROSS JOIN place_counts CROSS JOIN scan_counts
CROSS JOIN group_counts CROSS JOIN decision_counts;

#!/usr/bin/env python3
"""Exercise the reporting query against disposable PostgreSQL and real view DDL."""

import json
import os
from pathlib import Path
import subprocess


REPORTING = Path(__file__).resolve().parent
STORAGE = Path(os.environ["GALLERY_SCHEMA_ROOT"]) / "internal/storage"
SCHEMA = """
BEGIN;
SET LOCAL statement_timeout = '10s';
DO $$ BEGIN
    IF current_database() <> 'notes_review_test' THEN
        RAISE EXCEPTION 'expected disposable notes_review_test database';
    END IF;
END $$;
CREATE SCHEMA gallery_progress_fixture;
SET LOCAL search_path = gallery_progress_fixture, public;
CREATE TABLE gallery_photos (id text PRIMARY KEY);
CREATE TABLE gallery_photo_tags (photo_id text, tag_key text, PRIMARY KEY (photo_id, tag_key));
CREATE TABLE gallery_notes_migrations (version int PRIMARY KEY);
CREATE TABLE gallery_face_marks (
    photo_id text, face_key text, person_id uuid, label text, tagged boolean,
    revision uuid, PRIMARY KEY (photo_id, face_key)
);
CREATE TABLE gallery_face_scans (photo_id text PRIMARY KEY);
CREATE TABLE gallery_face_retries (photo_id text PRIMARY KEY, attempts integer);
CREATE TABLE gallery_album_faces (photo_id text, face_key text PRIMARY KEY, album_id uuid);
"""
PHOTOS = """
INSERT INTO gallery_photos VALUES
    ('new'), ('legacy'), ('verified'), ('failed'), ('linked'), ('none'),
    ('unknown'), ('cleared'), ('one'), ('hidden'), ('unassigned');
INSERT INTO gallery_photo_tags (photo_id, tag_key) VALUES
    ('linked', 'park'), ('linked', 'station'), ('cleared', 'park');
INSERT INTO gallery_notes_actions (action_key, photo_id, kind, revision, op, value, tag_keys)
VALUES
    (gen_random_uuid(), 'linked', 'people', '', 'answer',
        '{"value":"[\\"alex\\"]","ids":["00000000-0000-0000-0000-000000000001"]}', '{alex}'),
    (gen_random_uuid(), 'none', 'people', '', 'answer', 'none', '{}'),
    (gen_random_uuid(), 'unknown', 'people', '', 'answer', 'unknown', '{}'),
    (gen_random_uuid(), 'one', 'people', '', 'answer', '["alex"]', '{alex}'),
    (gen_random_uuid(), 'legacy', 'people', '', 'answer', 'skip', '{}'),
    (gen_random_uuid(), 'linked', 'places', '', 'answer', '["park","station"]', '{park,station}'),
    (gen_random_uuid(), 'cleared', 'places', '', 'answer', '["park"]', '{park}'),
    (gen_random_uuid(), 'cleared', 'places', '', 'undo', '', '{}'),
    (gen_random_uuid(), 'verified', 'places', '', 'answer', 'inapplicable', '{}'),
    (gen_random_uuid(), 'one', 'places', '', 'answer', 'none', '{}'),
    (gen_random_uuid(), 'new', 'places', '', 'answer', 'unknown', '{}');
INSERT INTO gallery_face_scans (photo_id, verified_empty) VALUES
    ('legacy', false), ('verified', true), ('linked', false), ('unknown', false),
    ('none', false), ('hidden', false), ('unassigned', false), ('failed', true);
INSERT INTO gallery_face_retries VALUES ('failed', 2);
INSERT INTO gallery_album_faces VALUES
    ('linked', 'a', '00000000-0000-0000-0000-000000000011'),
    ('unassigned', 'b', '00000000-0000-0000-0000-000000000011'),
    ('linked', 'c', '00000000-0000-0000-0000-000000000012'),
    ('unknown', 'd', '00000000-0000-0000-0000-000000000012'),
    ('hidden', 'e', '00000000-0000-0000-0000-000000000013'),
    ('none', 'f', '00000000-0000-0000-0000-000000000014'),
    ('unassigned', 'g', '00000000-0000-0000-0000-000000000015');
INSERT INTO gallery_face_marks VALUES
    ('linked', 'a', '00000000-0000-0000-0000-000000000001', 'alex', true, gen_random_uuid()),
    ('linked', 'c', '00000000-0000-0000-0000-000000000002', 'pat', true, gen_random_uuid()),
    ('unknown', 'd', '00000000-0000-0000-0000-000000000001', 'alex', true, gen_random_uuid()),
    ('none', 'f', '00000000-0000-0000-0000-000000000003', 'lee', true, gen_random_uuid());
INSERT INTO gallery_album_decisions_v1 (request_id, fingerprint, album_id, revision, action, photo_count)
VALUES (gen_random_uuid(), sha256(''::bytea), '00000000-0000-0000-0000-000000000013',
        encode(sha256(convert_to('e-', 'UTF8')), 'hex'), 'ignore', 1);
INSERT INTO gallery_suggestion_decisions_v1 (request_id, fingerprint, album_id, revision, person_id, dismissed)
SELECT gen_random_uuid(), sha256(''::bytea), '00000000-0000-0000-0000-000000000013', '',
       '00000000-0000-0000-0000-000000000002', dismissed
FROM (VALUES (true), (false)) actions(dismissed);
INSERT INTO gallery_album_assignments_v1 (request_id, fingerprint, album_id, total, confirmed)
VALUES (gen_random_uuid(), sha256(''::bytea), '00000000-0000-0000-0000-000000000011', 2, 1);
"""
MERGE_AND_IMPORT = """
-- Move the remaining anonymous face into a named group and import one image.
-- The backlog grows with the new denominator even though a group disappears.
UPDATE gallery_album_faces SET album_id = '00000000-0000-0000-0000-000000000011' WHERE face_key = 'g';
INSERT INTO gallery_photos VALUES ('imported');
"""
EXPECTED = {
    "media_total": 11,
    "people_assigned": 3, "people_assigned_one": 2, "people_assigned_many": 1,
    "people_assigned_unresolved": 0, "people_pending": 6, "people_none": 1,
    "people_unknown": 0, "people_inapplicable": 0, "people_skipped": 1,
    "people_conflict": 1, "people_suggested_none": 1, "people_named_unique": 2,
    "places_selected": 1, "places_none": 1, "places_inapplicable": 1,
    "places_unknown": 1, "places_pending": 7,
    "scan_unprocessed": 3, "scan_unverified_empty": 1, "scan_verified_empty": 1,
    "scan_failed": 1, "scan_with_faces": 5,
    "groups_visible": 3, "groups_anonymous": 1, "groups_unresolved": 2,
    "groups_confirmed": 1, "groups_hidden": 1,
    "album_assignment_receipts": 1, "offer_dismiss_receipts": 1, "offer_restore_receipts": 1,
}


def main():
    dsn = os.environ.get("GALLERY_NOTES_TEST_DSN")
    if not dsn:
        raise SystemExit("GALLERY_NOTES_TEST_DSN must point to a disposable notes_review_test database")
    migration_paths = [STORAGE / "notes_migrations/001.sql"] + [
        STORAGE / f"assignment_migrations/{version:03d}.sql" for version in (1, 3, 5, 6)
    ]
    migrations = "\n".join(path.read_text(encoding="utf-8") for path in migration_paths)
    query = (REPORTING / "gallery.sql").read_text(encoding="utf-8")
    transaction = "\n".join((SCHEMA, migrations, query, PHOTOS, query, MERGE_AND_IMPORT, query, "ROLLBACK;"))
    result = subprocess.run(
        ["psql", "-XqAt", "-v", "ON_ERROR_STOP=1", dsn],
        input=transaction,
        text=True,
        capture_output=True,
        check=False,
    )
    if result.returncode:
        raise SystemExit(result.stderr)
    empty, current, next_day = map(json.loads, result.stdout.splitlines())
    assert empty == dict.fromkeys(EXPECTED, 0), empty
    assert current == EXPECTED, current
    assert next_day == dict(EXPECTED, media_total=12, people_pending=7, places_pending=8,
                            scan_unprocessed=4, groups_visible=2, groups_anonymous=0,
                            groups_unresolved=1), next_day
    print("Gallery reporting: empty, independent dimensions, conflict, identities, scan evidence, merge and import verified")


if __name__ == "__main__":
    main()

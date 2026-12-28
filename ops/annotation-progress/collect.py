#!/usr/bin/env python3
"""Capture daily, count-only snapshots from the existing Notes and Gallery stores."""

import json
import os
from pathlib import Path
import subprocess
from urllib.parse import parse_qs, unquote, urlsplit

DIRECTORY = Path(__file__).resolve().parent
READ_OPTIONS = "-c default_transaction_read_only=on -c statement_timeout=15000 -c lock_timeout=1500"
PSQL = ["psql", "-XAtq", "-v", "ON_ERROR_STOP=1"]


def run(argv, *, env=None, data=None):
    return subprocess.run(
        argv, env=env, input=data, text=True, capture_output=True, check=True, timeout=30
    ).stdout.strip()


def gallery_counts():
    configured = json.loads(run(["docker", "inspect", "--format", "{{json .Config.Env}}", "photo-gallery"]))
    dsn = next(item.split("=", 1)[1] for item in configured if item.startswith("GALLERY_DATABASE_URL="))
    url = urlsplit(dsn)
    if url.scheme not in {"postgres", "postgresql"} or url.hostname != "host.docker.internal" or url.port != 55441:
        raise ValueError("unexpected Gallery database route")
    env = dict(os.environ, PGHOST="127.0.0.1", PGPORT="55441", PGUSER=unquote(url.username),
               PGPASSWORD=unquote(url.password), PGDATABASE=unquote(url.path[1:]),
               PGOPTIONS=READ_OPTIONS, PGCONNECT_TIMEOUT="5", PGAPPNAME="notes-annotation-progress")
    if mode := parse_qs(url.query).get("sslmode"):
        env["PGSSLMODE"] = mode[0]
    return run([*PSQL, "-f", str(DIRECTORY / "gallery.sql")], env=env)


def notes_counts():
    return run(
        ["docker", "exec", "-i", "notes-search-postgres", "sh", "-ceu",
         'PGOPTIONS="$1" PGAPPNAME=notes-annotation-progress '
         'exec psql -XAtq -v ON_ERROR_STOP=1 -U "$POSTGRES_USER" -d "$POSTGRES_DB"', "sh", READ_OPTIONS],
        data=(DIRECTORY / "notes.sql").read_text(),
    )


def store(source, raw):
    counts = json.loads(raw)
    if not isinstance(counts, dict) or not counts or any(type(n) is not int or n < 0 for n in counts.values()):
        raise ValueError("expected nonnegative integer counts")
    run([*PSQL, "-v", f"source={source}", "-v", f"metrics={json.dumps(counts)}"],
        data="INSERT INTO annotation_progress.snapshots (source, metrics) VALUES (:'source', :'metrics'::jsonb) "
             "ON CONFLICT DO NOTHING;")
    print(f"{source}: snapshot available for today", flush=True)


def main():
    ok = True
    for source, collect in (("gallery", gallery_counts), ("notes", notes_counts)):
        try:
            store(source, collect())
        except (OSError, ValueError, TypeError, StopIteration, subprocess.SubprocessError) as error:
            print(f"{source}: snapshot failed ({type(error).__name__})", flush=True)
            ok = False
    return 0 if ok else 1


if __name__ == "__main__":
    raise SystemExit(main())

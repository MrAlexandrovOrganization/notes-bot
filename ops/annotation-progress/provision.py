#!/usr/bin/env python3
"""Install the private reporting database, collector and Grafana dashboard on WSL."""

import json
import os
from pathlib import Path
import secrets
import subprocess
import sys

HERE = Path(__file__).resolve().parent
DATABASE = "notes_annotation_progress"
ORG = "Notes · Прогресс разметки"
UID = "notes-annotation-progress"
CONFIG = Path("/etc/notes-annotation-progress")
DASHBOARD = HERE.parents[1] / "monitoring/grafana-dashboards/notes-annotation-progress.json"


def run(argv, *, data=None):
    process = subprocess.run(argv, input=data, text=True, capture_output=True, timeout=180)
    if process.returncode:
        # Arguments and output may include credentials. Report only the program.
        raise RuntimeError(f"{argv[0]} failed with status {process.returncode}")
    return process.stdout


def postgres(database, sql):
    return run(["runuser", "-u", "postgres", "--", "psql", "-XAtq", "-v", "ON_ERROR_STOP=1",
                "-d", database], data=sql)


def grafana(method, endpoint, org=1, payload=None, allowed=(200,)):
    shell = """
auth=$(printf '%s:%s' "${GF_SECURITY_ADMIN_USER:-admin}" "$GF_SECURITY_ADMIN_PASSWORD" | base64 | tr -d '\n')
if [ "$4" = yes ]; then set -- "$@" --data-binary @-; fi
method=$1; endpoint=$2; org=$3; shift 4
curl -sS --max-time 25 -w '\n%{http_code}' --config /dev/fd/3 -H "X-Grafana-Org-Id: $org" \\
  -H 'Content-Type: application/json' -X "$method" "$@" "http://127.0.0.1:3000$endpoint" 3<<EOF
header = "Authorization: Basic $auth"
EOF
"""
    result = run(["docker", "exec", "-i", "grafana", "sh", "-ceu", shell, "sh", method,
                  endpoint, str(org), "yes" if payload is not None else "no"],
                 data=json.dumps(payload) if payload is not None else "")
    body, status = result.rsplit("\n", 1)
    if int(status) not in allowed:
        raise RuntimeError(f"Grafana {method} {endpoint} returned {status}")
    return int(status), json.loads(body)


def password(role):
    path = CONFIG / role
    if path.exists():
        return path.read_text().strip()
    value = secrets.token_hex(24)
    fd = os.open(path, os.O_CREAT | os.O_EXCL | os.O_WRONLY, 0o600)
    with os.fdopen(fd, "w") as file:
        file.write(value + "\n")
    return value


def install_database():
    run(["install", "-d", "-o", "root", "-g", "maxim", "-m", "0750", str(CONFIG)])
    for role, limit in (("notes_progress_reader", 3), ("notes_progress_writer", 2)):
        secret = password(role)
        if len(secret) != 48 or any(ch not in "0123456789abcdef" for ch in secret):
            raise RuntimeError("invalid private credential file")
        postgres("postgres", rf"""
SELECT format('CREATE ROLE %I LOGIN NOINHERIT CONNECTION LIMIT {limit}', '{role}')
WHERE NOT EXISTS (SELECT FROM pg_roles WHERE rolname = '{role}') \gexec
ALTER ROLE {role} PASSWORD '{secret}';
""")
    postgres("postgres", rf"""
SELECT 'CREATE DATABASE {DATABASE}'
WHERE NOT EXISTS (SELECT FROM pg_database WHERE datname = '{DATABASE}') \gexec
REVOKE CONNECT ON DATABASE {DATABASE} FROM PUBLIC;
GRANT CONNECT ON DATABASE {DATABASE} TO notes_progress_reader, notes_progress_writer;
ALTER ROLE notes_progress_reader IN DATABASE {DATABASE} SET default_transaction_read_only TO on;
ALTER ROLE notes_progress_reader IN DATABASE {DATABASE} SET statement_timeout TO '5s';
ALTER ROLE notes_progress_writer IN DATABASE {DATABASE} SET statement_timeout TO '5s';
""")
    postgres(DATABASE, (HERE / "schema.sql").read_text())
    run(["install", "-o", "maxim", "-g", "maxim", "-m", "0600", "/dev/null", str(CONFIG / "snapshot.pgpass")])
    (CONFIG / "snapshot.pgpass").write_text(
        f"127.0.0.1:5432:{DATABASE}:notes_progress_writer:{password('notes_progress_writer')}\n"
    )


def install_collector():
    run(["install", "-d", "-m", "0755", "/opt/notes-annotation-progress"])
    for filename in ("collect.py", "gallery.sql", "notes.sql"):
        run(["install", "-m", "0644", str(HERE / filename), "/opt/notes-annotation-progress/"])
    for unit in sorted(HERE.glob("notes-annotation-progress.*")) + sorted(HERE.glob("notes-annotation-progress-grafana.*")):
        run(["install", "-m", "0644", str(unit), "/etc/systemd/system/"])
    run(["install", "-d", "-o", "root", "-g", "root", "-m", "0750",
         "/home/maxim/.monitoring/grafana-datasources/notes-annotation-progress"])
    run(["systemctl", "daemon-reload"])
    run(["systemctl", "enable", "--now", "notes-annotation-progress-grafana.socket", "notes-annotation-progress.timer"])
    run(["systemctl", "start", "notes-annotation-progress.service"])


def install_grafana():
    _, owner = grafana("GET", "/api/user")
    _, orgs = grafana("GET", "/api/orgs")
    matching = [o["id"] for o in orgs if o["name"] == ORG]
    if matching:
        org = matching[0]
    else:
        _, created = grafana("POST", "/api/orgs", payload={"name": ORG})
        org = created["orgId"]
    if org == 1:
        raise RuntimeError("refusing to install a private source in Main Org")
    _, members = grafana("GET", f"/api/orgs/{org}/users")
    if not members:
        grafana("POST", f"/api/orgs/{org}/users", payload={"loginOrEmail": owner["login"], "role": "Admin"})
        _, members = grafana("GET", f"/api/orgs/{org}/users")
    if len(members) != 1 or members[0]["userId"] != owner["id"] or members[0]["role"] != "Admin":
        raise RuntimeError("the private Grafana organization has unexpected members")
    status, _ = grafana("GET", f"/api/datasources/uid/{UID}", org, allowed=(200, 404))
    source = {
        "name": ORG, "uid": UID, "type": "grafana-postgresql-datasource", "access": "proxy",
        "url": "/etc/grafana/provisioning/datasources/notes-annotation-progress",
        "user": "notes_progress_reader",
        "jsonData": {"database": DATABASE, "sslmode": "disable", "postgresVersion": 1400,
                     "maxOpenConns": 3, "maxIdleConns": 1, "connMaxLifetime": 60},
        "secureJsonData": {"password": password("notes_progress_reader")},
    }
    if status == 404:
        grafana("POST", "/api/datasources", org, source)
    else:
        grafana("PUT", f"/api/datasources/uid/{UID}", org, source)
    _, health = grafana("GET", f"/api/datasources/uid/{UID}/health", org)
    if health.get("status", "").upper() != "OK":
        raise RuntimeError("private datasource failed its health check")
    dashboard = json.loads(DASHBOARD.read_text())
    _, result = grafana("POST", "/api/dashboards/db", org,
                        {"dashboard": dashboard, "overwrite": True, "message": "Deploy annotation progress dashboard"})
    grafana("GET", f"/api/dashboards/uid/{UID}", allowed=(404,))
    grafana("GET", f"/api/datasources/uid/{UID}", allowed=(404,))
    print(f"Private Grafana org {org}: {result['url']}")


def main():
    if os.geteuid() != 0:
        raise RuntimeError("run as root on WSL")
    install_database()
    install_collector()
    install_grafana()


if __name__ == "__main__":
    try:
        main()
    except (RuntimeError, subprocess.SubprocessError) as error:
        print(error, file=sys.stderr)
        raise SystemExit(1)

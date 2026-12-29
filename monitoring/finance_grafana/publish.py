"""Private host only. Receive aggregate JSON on stdin, never log query contents."""

import base64
import csv
import functools
import io
import json
import os
import secrets
import subprocess
import sys
import urllib.error as err
import urllib.request as u
from pathlib import Path

import dashboard


@functools.lru_cache(maxsize=1)
def admin():
    p = subprocess.check_output(
        [
            "docker",
            "exec",
            "grafana",
            "sh",
            "-c",
            'printf %s "$GF_SECURITY_ADMIN_PASSWORD"',
        ]
    )
    return "Basic " + base64.b64encode(b"admin:" + p).decode()


def api(path, body=None, org=None, method=None, auth=True, expect=(200,)):
    h = {"Content-Type": "application/json"}
    if auth:
        h["Authorization"] = admin()
    if org:
        h["X-Grafana-Org-Id"] = str(org)
    req = u.Request(
        "http://127.0.0.1:3000/api/" + path,
        data=None if body is None else json.dumps(body).encode(),
        headers=h,
        method=method,
    )
    try:
        r = u.urlopen(req, timeout=40)
    except err.HTTPError as ex:
        r = ex
    if r.status not in expect:
        raise RuntimeError((path.split("?")[0], r.status))
    if r.status >= 400:
        return r.status
    return json.load(r)


NAME = "notes-finance-db"
NET = "notes-finance-private"
IMAGE = (
    "postgres@sha256:721873c34ceb9f8d8fc265984940dc982404c105f19ad51be9fdc5970a6080ea"
)
ORG = "Personal Finance"
FOLDER = "private-finance"
DS = "notes-finance-ro"
TABLES = {
    "balances": "day bank account product amount principal interest coverage as_of",
    "flows": "day bank category kind amount n",
    "edges": "day src dst kind amount n",
    "coverage": "bank account start_day end_day state n",
    "quality": "day state n",
    "split_daily": "day opening closing delta accrued paid",
    "deposit_gaps": "contract_day returned_day n",
    "candidates": "alias suggestion n first_day last_day",
    "bank_history": "day product observed grace estimate",
    "broker_reports": "product period_start period_end cash_rows trades positions",
    "broker_cash": "day product currency kind amount n",
    "broker": "as_of currency balance available history_from history_through",
    "status": "as_of entries pairs groups snapshots",
}


def require(condition, label):
    if not condition:
        raise RuntimeError(label)


def docker(*args, data=None, env=None):
    result = subprocess.run(
        ["docker", *args],
        input=data,
        text=True,
        capture_output=True,
        env=env,
        timeout=60,
    )
    require(result.returncode == 0, "docker " + args[0])
    return result.stdout.strip()


def sql(statement):
    return docker(
        "exec",
        "-i",
        "-u",
        "postgres",
        NAME,
        "psql",
        "-XqAt",
        "-v",
        "ON_ERROR_STOP=1",
        data=statement,
    )


def prepare():
    if NET not in docker("network", "ls", "--format", "{{.Name}}").splitlines():
        docker("network", "create", "--internal", NET)
    network = json.loads(docker("network", "inspect", NET))[0]
    members = {v["Name"] for v in network["Containers"].values()}
    require(network["Internal"] and members <= {NAME, "grafana-tailnet"}, "network")
    if "grafana-tailnet" not in members:
        docker("network", "connect", NET, "grafana-tailnet")
    if NAME not in members:
        docker(
            "run",
            "-d",
            "--name",
            NAME,
            "--restart",
            "unless-stopped",
            "--network",
            NET,
            "--volume",
            NAME + ":/var/lib/postgresql/data",
            "-e",
            "POSTGRES_PASSWORD",
            IMAGE,
            "-c",
            "log_min_error_statement=panic",
            "-c",
            "log_statement=none",
            env=dict(os.environ, POSTGRES_PASSWORD=secrets.token_urlsafe(40)),
        )
    import time

    for _ in range(40):
        try:
            if docker("exec", NAME, "pg_isready", "-h", "127.0.0.1"):
                break
        except RuntimeError:
            time.sleep(1)
    sql(Path(__file__).with_name("schema.sql").read_text())


def access(create=False):
    user = api("user")
    require(user["id"] == 1 and user["isGrafanaAdmin"], "owner")
    ids = [r["id"] for r in api("orgs") if r["name"] == ORG]
    if create and not ids:
        ids = [api("orgs", {"name": ORG})["orgId"]]
    require(len(ids) == 1 and ids[0] != 1, "org")
    org = ids[0]
    if create and not api(f"orgs/{org}/users"):
        api(f"orgs/{org}/users", {"role": "Admin", "loginOrEmail": user["login"]})
    require(
        [(r["userId"], r["role"]) for r in api(f"orgs/{org}/users")] == [(1, "Admin")],
        "members",
    )
    path = "folders/" + FOLDER
    if create:
        if api(path, org=org, expect=(200, 404)) == 404:
            api("folders", {"uid": FOLDER, "title": "Личные финансы"}, org)
        api(path + "/permissions", {"items": [{"role": "Admin", "permission": 4}]}, org)
    acl = api(path + "/permissions", org=org)
    require(
        acl and all(x.get("role") == "Admin" or x.get("userId") == 1 for x in acl),
        "acl",
    )
    require(
        api("search", org=org, auth=False, expect=(401, 403)) in (401, 403), "anonymous"
    )
    require(
        not api("dashboards/public-dashboards", org=org).get("publicDashboards", []),
        "public",
    )
    return org


def configure(org):
    key = secrets.token_urlsafe(36)
    sql("ALTER ROLE finance_reader PASSWORD '" + key + "';")
    model = dict(
        name="Finance read only",
        uid=DS,
        type="grafana-postgresql-datasource",
        url=NAME + ":5432",
        user="finance_reader",
        access="proxy",
        isDefault=False,
        jsonData=dict(
            database="postgres",
            postgresVersion=1600,
            sslmode="disable",
            maxOpenConns=4,
            maxIdleConns=2,
        ),
        secureJsonData=dict(password=key),
    )
    path = "datasources/uid/" + DS
    if api(path, org=org, expect=(200, 404)) == 404:
        api("datasources", model, org)
    else:
        api(path, model, org, "PUT")
    require(api(path + "/health", org=org)["status"] == "OK", "datasource")
    install_boards(org)


def install_boards(org):
    bank_first = sql("SELECT to_char(min(day),'YYYY-MM-DD') FROM finance.balances")
    for board in dashboard.all_boards(org):
        first = bank_first
        if board["uid"] == dashboard.YEAR:
            first = sql(
                "SELECT to_char(min(d),'YYYY-MM-DD') FROM (SELECT min(day) d FROM finance.balances UNION ALL SELECT min(period_start) FROM finance.broker_reports) dates"
            )
        if first:
            board["time"]["from"] = first + "T00:00:00+03:00"
        current = api("dashboards/uid/" + board["uid"], org=org, expect=(200, 404))
        if current != 404:
            require(current["meta"]["folderUid"] == FOLDER, "folder")
            if all(current["dashboard"].get(k) == v for k, v in board.items()):
                continue
            board.update(
                id=current["dashboard"]["id"], version=current["dashboard"]["version"]
            )
        api(
            "dashboards/db",
            dict(dashboard=board, folderUid=FOLDER, overwrite=False),
            org,
        )


def transaction(data):
    require(set(data) == set(TABLES) and len(data["status"]) == 1, "schema")
    require(
        sum(r["n"] for r in data["quality"]) == data["status"][0]["entries"], "count"
    )
    out = io.StringIO()
    out.write("BEGIN;\n")
    for name, fields in TABLES.items():
        cols = fields.split()
        out.write(f"DELETE FROM finance.{name};\n")
        out.write(f"COPY finance.{name} ({','.join(cols)}) FROM STDIN CSV;\n")
        writer = csv.writer(out, lineterminator="\n")
        for row in data[name]:
            require(set(row) == set(cols), "columns " + name)
            require(
                all(
                    v is None
                    or type(v) is int
                    or (isinstance(v, str) and v.isprintable() and len(v) <= 100)
                    for v in row.values()
                ),
                "cell",
            )
            writer.writerow([row[k] for k in cols])
        out.write("\\.\n")
    return out.getvalue() + "COMMIT;\n"


if __name__ == "__main__":
    setup = sys.argv[1:] == ["setup"]
    org = access(setup)
    print("private org", org, flush=True)
    if setup:
        prepare()
        configure(org)
    elif sys.argv[1:] == ["boards"]:
        prepare()
        install_boards(org)
    elif not sys.argv[1:]:
        data = json.load(sys.stdin)
        sql(transaction(data))
        install_boards(org)
        for table in TABLES:
            require(
                sql(f"SELECT count(*) FROM finance.{table}") == str(len(data[table])),
                "readback",
            )
    else:
        raise SystemExit("use setup, boards or stdin")

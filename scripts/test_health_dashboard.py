#!/usr/bin/env python3
"""Emit a rollback-only Grafana SQL test for the disposable PostgreSQL cluster."""

import json
from pathlib import Path
import re


ROOT = Path(__file__).resolve().parents[1] / "monitoring"
DASHBOARD = ROOT / "grafana-dashboards/notes-health.json"


def interpolate(sql, source="all", day="02"):
    start = f"'2001-01-{day}T00:00:00+03:00'"
    end = f"'2001-01-{day}T23:59:59+03:00'"
    sql = sql.removesuffix(";").replace("${source:sqlstring}", f"'{source}'")
    sql = sql.replace("$__interval_ms", "60000")
    sql = sql.replace("$__timeFrom()", start).replace("$__timeTo()", end)
    return re.sub(r"\$__timeFilter\((\w+)\)", rf"\1 BETWEEN {start} AND {end}", sql)


def main():
    dashboard = json.loads(DASHBOARD.read_text(encoding="utf-8"))
    queries = {}
    checks = []
    for panel in dashboard["panels"]:
        if panel["datasource"]["uid"] != "notes-health-postgres":
            raise ValueError("unexpected health datasource")
        for target in panel["targets"]:
            query = target["rawSql"]
            queries[panel["id"]] = query
            for source in ("all", "apple", "huawei"):
                checks.append(f"PERFORM * FROM ({interpolate(query, source)}) AS panel;")
    script = (ROOT / "tests/health.sql").read_text(encoding="utf-8")
    script = script.replace("__ALL_PANELS__", "\n".join(checks))
    for label, panel in (("STEPS", 2), ("SLEEP_TOTAL", 5), ("SLEEP_STAGES", 6),
                         ("HRV", 9), ("WORKOUTS", 13)):
        script = script.replace(f"__{label}__", interpolate(queries[panel]))
    script = script.replace("__HUAWEI_STEPS__", interpolate(queries[2], "huawei"))
    script = script.replace("__EMPTY_STATUS__", interpolate(queries[1], day="03"))
    print(script)


if __name__ == "__main__":
    main()

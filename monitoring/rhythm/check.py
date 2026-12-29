"""Pipe into psql -X -v ON_ERROR_STOP=1. Use --live only with health_grafana."""
import sys
from pathlib import Path

from dashboard import BASE, DASHBOARD

live = sys.argv[1:] == ["--live"]
print("BEGIN READ ONLY;" if live else "BEGIN;")
if not live:
    print(Path(__file__).with_name("test.sql").read_text())


def render(sql, days):
    if not live:
        sql = sql.replace("public.health_metrics", "pg_temp.health_metrics")
    return sql.replace("${days:sqlstring}", f"'{days}'")


for days in ("7", "30", "90", "all"):
    for panel in DASHBOARD["panels"]:
        for target in panel.get("targets", []):
            sql = render(target["rawSql"], days)
            print(f"""SELECT '{days}' AS period, {panel['id']} AS panel,
                count(*) AS rows, sum(length(row_to_json(result)::text)) IS NOT NULL AS populated
                FROM ({sql}) result;""")
    if not live:
        print(render(BASE, days))
        print("""SELECT 1 / ((
            (SELECT sum(minutes) FROM nights WHERE NOT nap) = 465
            AND (SELECT sum(minutes) FROM nights WHERE nap) = 40
            AND (SELECT count(*) FROM workouts) = 1
            AND (SELECT count(*) FROM hours WHERE sport = 15 AND h IN (18,19)) = 2
            AND (SELECT sum(sleep) FROM hours) = 505
            AND (SELECT sum(sleep) FROM hours WHERE h=23) = 30
            AND (SELECT sum(sleep) FROM hours WHERE h=7) = 15
            AND (SELECT count(*) FROM hours WHERE sleep=0 AND h=9) = 1
            AND (SELECT count(*) FROM hours, params WHERE day=today-1 AND sleep IS NULL AND sport IS NULL) = 24
        ) IS TRUE)::int;""")
if live:
    print(render(BASE, "all"))
    print("SELECT source,metric,first_day,last_day,days FROM coverage;")
else:
    # Two distinct instants during the autumn clock change in Europe/Berlin.
    print("""TRUNCATE pg_temp.health_metrics;
        INSERT INTO pg_temp.health_metrics VALUES
        ('apple','test','sleep','core','2025-10-26 02:00+02','2025-10-26 03:00+01'),
        ('apple','test','sleep','awake','2025-10-26 02:15+01','2025-10-26 02:30+01');""")
    print(render(BASE, "all"))
    print("""SELECT 1 / (((SELECT sum(minutes) FROM nights)=105
        AND (SELECT sum(sleep) FROM hours)=105) IS TRUE)::int;""")
print("ROLLBACK;")

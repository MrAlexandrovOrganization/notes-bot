"""Run stored dashboard queries through Grafana. Output counts only."""

import datetime
from decimal import Decimal

import dashboard
import overview
from publish import DS, FOLDER, access, api, require

org = access()
ds = api("datasources/uid/" + DS, org=org)
require(ds["user"] == "finance_reader" and ds["url"] == "notes-finance-db:5432", "role")
require(api("datasources/uid/" + DS, org=1, expect=(404,)) == 404, "tenant")
end = int(datetime.datetime.now().timestamp() * 1000)
first = api("dashboards/uid/" + overview.DESKTOP, org=org)["dashboard"]["time"]["from"]
start = int(datetime.datetime.fromisoformat(first).timestamp() * 1000)


def query(targets, begin=start):
    queries = []
    for target in targets:
        sql = (
            target["rawSql"]
            .replace("${__from}", str(begin))
            .replace("${__to}", str(end))
        )
        for key in ("bank", "account"):
            sql = sql.replace("${" + key + ":sqlstring}", "'Все'")
        queries.append(dict(target, rawSql=sql, intervalMs=60000, maxDataPoints=1000))
    result = api(
        "ds/query", {"from": str(begin), "to": str(end), "queries": queries}, org
    )["results"]
    for q in queries:
        item = result[q["refId"]]
        require("error" not in item and item.get("frames"), "query")
    return result


def one(sql):
    return query(
        [dict(refId="A", rawSql=sql, format="table", datasource=dashboard.DATA)]
    )["A"]["frames"][0]["data"]["values"]


rights = one("""SELECT current_user='finance_reader' as reader, current_setting('transaction_read_only')='on' as ro,
NOT has_database_privilege(current_database(),'CREATE,TEMP') as db,
NOT has_schema_privilege('finance','CREATE') as ns,
bool_and(has_table_privilege(oid,'SELECT') AND NOT has_table_privilege(oid,'INSERT,DELETE,UPDATE,TRUNCATE,TRIGGER,REFERENCES'))
FROM pg_class WHERE relnamespace='finance'::regnamespace AND relkind='r'""")
require(all(x == [True] for x in rights), "rights")
counts = one(
    "SELECT entries,pairs,groups,snapshots,(SELECT sum(n) FROM finance.quality) FROM finance.status"
)
require(counts[0] == counts[4], "quality")
print("verified counts", counts[:4])
for board in dashboard.all_boards(org):
    uid = board["uid"]
    data = api("dashboards/uid/" + uid, org=org)
    require(data["meta"]["folderUid"] == FOLDER, "folder")
    require(api("dashboards/uid/" + uid, org=1, expect=(404,)) == 404, "isolation")
    successful = 0
    for p in data["dashboard"]["panels"]:
        if not p.get("targets"):
            continue

        results = query(p["targets"])
        if p["type"] == "nodeGraph":
            for key in ("nodes", "edges"):
                f = results[key]["frames"][0]
                print(key, len(f["data"]["values"][0]), f["schema"].get("name", "-"))
            query(p["targets"], end - 31 * 86400000)
        successful += 1
    print(uid, successful, data["meta"]["url"])

# Compare the actual dashboard queries to the underlying aggregates without logging money.


def columns(statement):
    target = dict(
        refId="A", rawSql=statement, format="table", datasource=dashboard.DATA
    )
    return query([target])["A"]["frames"][0]["data"]["values"]


def pennies(values):
    return sum(int(Decimal(str(v)) * 100) for v in values if v is not None)


for statement, kind in (
    (overview.EXPENSES, "'expense','fee'"),
    (overview.INCOME, "'income'"),
):
    groups = columns(statement)
    expected = columns(
        f"SELECT sum(amount) AS value,sum(n) AS operations FROM finance.flows WHERE {dashboard.PERIOD} AND kind IN ({kind})"
    )
    require(len(groups[0]) == len(set(groups[0])), "duplicate category")
    require(
        pennies(groups[1]) == (expected[0][0] or 0)
        and sum(groups[3]) == (expected[1][0] or 0),
        "category totals",
    )
    print("categories", len(groups[0]))
people = columns(overview.PEOPLE)
require(len(set(people[0])) == len(people[0]), "duplicate person")
for _, sent, received, net, turnover, count in zip(*people):
    require(pennies([received]) - pennies([sent]) == pennies([net]), "person net")
    require(
        pennies([received, sent]) == pennies([turnover]) and count > 0,
        "person turnover",
    )
print("people", len(people[0]), "operations", sum(people[5]))
trend = columns(overview.TREND)
require(len(set(trend[0])) == len(trend[0]), "duplicate dates")
require(
    all(sum(v is not None for v in day) <= 1 for day in zip(*trend[1:-1])), "coverage"
)


def verify_monthly(uid):
    """Read the installed queries, checking every month against unsplit flows."""
    board = api("dashboards/uid/" + uid, org=org)["dashboard"]
    panels = {p["title"]: p for p in board["panels"]}
    income, expense = [
        panels[name]["targets"][0]["rawSql"]
        for name in ("Доходы по месяцам", "Расходы по месяцам")
    ]
    groups = dashboard.monthly
    income_sum = " + ".join(f'i."{name}"' for name, _, _ in groups.INCOME)
    expense_sum = " + ".join(f'e."{name}"' for name, _, _ in groups.EXPENSE)
    comparison = f"""
      WITH i AS ({income}), e AS ({expense}), raw AS (
        SELECT to_char(day,'YYYY-MM') AS m,
          sum(CASE WHEN kind='income' THEN amount ELSE 0 END) AS earned,
          sum(CASE WHEN kind='refund' AND NOT ({groups.UNMATCHED}) THEN amount ELSE 0 END) AS refunds,
          sum(CASE WHEN {groups.UNMATCHED} THEN amount ELSE 0 END) AS pending,
          sum(CASE WHEN kind IN ('expense','fee') THEN amount ELSE 0 END) AS spent,
          sum(CASE WHEN kind='uncertain' THEN amount ELSE 0 END) AS unclear,
          sum({dashboard.NET}) AS net
        FROM finance.flows WHERE {dashboard.PERIOD} AND kind <> 'own' GROUP BY 1
      ), check_months AS (
        SELECT i.time, e."{groups.AVERAGE}" AS actual,
          round(avg(e."Чистые расходы") FILTER (WHERE e."Неполный период" IS NULL) OVER (),2) AS mean,
          e."Неполный период" IS NULL AS complete,
          i.time IS NOT NULL AND e.time IS NOT NULL
          AND ({income_sum})=i."Доход без возвратов"
          AND ({expense_sum})=e."Чистые расходы"
          AND 100*i."Доход без возвратов"=coalesce(earned,0)
          AND 100*e."Чистые расходы"=coalesce(spent-refunds-pending,0)
          AND 100*e."{groups.PENDING}"=-coalesce(pending,0)
          AND 100*coalesce(e."{groups.UNKNOWN}",0)=coalesce(unclear,0)
          AND 100*(i."Доход без возвратов"-e."Чистые расходы")=coalesce(net,0) AS ok
        FROM i FULL JOIN e USING(time)
        FULL JOIN raw ON raw.m=to_char(i.time AT TIME ZONE 'Europe/Moscow','YYYY-MM')
      )
      SELECT count(*) AS months, count(actual) AS complete_months,
             count(*) FILTER (WHERE ok IS NOT TRUE OR
               actual IS DISTINCT FROM CASE WHEN complete THEN mean END) AS errors
      FROM check_months
    """
    months, complete, errors = one(comparison)
    require(errors == [0], "monthly flow reconciliation")
    print(uid, "months", months[0], "complete", complete[0])


for board_id in (dashboard.YEAR, overview.DESKTOP, overview.MOBILE):
    verify_monthly(board_id)

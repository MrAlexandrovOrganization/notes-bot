"""Model checks and synthetic SQL checks. Never connect to an existing database."""

import json
import os
import shlex
import shutil
import subprocess
import tempfile
import unittest
from pathlib import Path

if __package__:
    from .dashboard import DATA, GRAPH, YEAR, build
else:
    from dashboard import DATA, GRAPH, YEAR, build


class Dashboards(unittest.TestCase):
    def test_links_shape_and_queries(self):
        annual, graph = json.loads(json.dumps(build(org_id=17)))
        self.assertEqual([annual["uid"], graph["uid"]], [YEAR, GRAPH])
        self.assertEqual(
            [v["name"] for v in annual["templating"]["list"]], ["bank", "account"]
        )
        for dash, dest in [(annual, GRAPH), (graph, YEAR)]:
            link = dash["links"][0]["url"]
            self.assertEqual(link, "/d/" + dest + "?orgId=17&from=${__from}&to=${__to}")
            self.assertEqual(dash["timezone"], "Europe/Moscow")
            cells, ids = set(), set()
            for panel in dash["panels"]:
                self.assertNotIn(panel["id"], ids)
                ids.add(panel["id"])
                pos = panel["gridPos"]
                self.assertLessEqual(pos["x"] + pos["w"], 24)
                for x in range(pos["x"], pos["x"] + pos["w"]):
                    for y in range(pos["y"], pos["y"] + pos["h"]):
                        self.assertNotIn((x, y), cells)
                        cells.add((x, y))
                self.assertEqual(panel["datasource"], DATA)
                for target in panel["targets"]:
                    sql = target["rawSql"]
                    self.assertEqual(target["datasource"], DATA)
                    self.assertIn("finance.", sql)
                    self.assertNotRegex(
                        sql, r"(?i)\b(insert|update|delete|drop|alter|copy|call)\b|;"
                    )
                    if "finance.status" not in sql:
                        self.assertIn("${__from}", sql)
                        self.assertIn("${__to}", sql)
                        self.assertIn("Europe/Moscow", sql)
        nodes = [p for p in graph["panels"] if p["type"] == "nodeGraph"]
        self.assertEqual(len(nodes), 2)
        for p in nodes:
            self.assertEqual([q["refId"] for q in p["targets"]], ["nodes", "edges"])
            self.assertIn("AS source", p["targets"][1]["rawSql"])
            self.assertIn("AS target", p["targets"][1]["rawSql"])
        with self.assertRaises(ValueError):
            build(org_id="1&foo=2")

    @unittest.skipUnless(
        os.name == "posix"
        and os.geteuid() != 0
        and all(shutil.which(x) for x in ["initdb", "pg_ctl", "psql"]),
        "requires unprivileged PostgreSQL tools",
    )
    def test_synthetic_postgres(self):
        # Only a fresh cluster with a private Unix socket, no TCP and no PG* environment.
        with tempfile.TemporaryDirectory(prefix="finance-pg-", dir="/tmp") as tmp:
            data = str(Path(tmp) / "data")
            env = {"PATH": os.environ["PATH"], "LC_ALL": "C"}

            def run(*args, sql=None):
                result = subprocess.run(
                    args,
                    env=env,
                    input=sql,
                    text=True,
                    capture_output=True,
                    timeout=60,
                    check=False,
                )
                self.assertEqual(result.returncode, 0, result.stderr)
                return result.stdout.strip()

            run(
                "initdb",
                "-D",
                data,
                "-U",
                "synthetic",
                "-A",
                "trust",
                "-E",
                "UTF8",
                "--no-sync",
            )
            options = "-h '' -k " + shlex.quote(tmp)
            run(
                "pg_ctl",
                "-D",
                data,
                "-l",
                str(Path(tmp) / "server.log"),
                "-o",
                options,
                "-w",
                "start",
            )
            try:

                def query(sql):
                    return run(
                        "psql",
                        "-XqAt",
                        "-h",
                        tmp,
                        "-U",
                        "synthetic",
                        "-d",
                        "postgres",
                        "-v",
                        "ON_ERROR_STOP=1",
                        sql=sql,
                    )

                query(SCHEMA)
                annual, graph = build()
                for dash in (annual, graph):
                    for var in dash["templating"]["list"]:
                        query(var["query"])
                    for panel in dash["panels"]:
                        for q in panel["targets"]:
                            query(render(q["rawSql"]))
                query(ROWS)

                def get(title, ref="A", **kwargs):
                    for dash in (annual, graph):
                        for panel in dash["panels"]:
                            if panel["title"].startswith(title):
                                target = next(
                                    (q for q in panel["targets"] if q["refId"] == ref),
                                    None,
                                )
                                if target is None:
                                    continue
                                sql = render(target["rawSql"], **kwargs)
                                return json.loads(
                                    query(f"SELECT json_agg(t) FROM ({sql}) t")
                                )
                    self.fail(title)

                for dash in (annual, graph):
                    for panel in dash["panels"]:
                        for q in panel["targets"]:
                            query(render(q["rawSql"]))
                self.assertEqual(get("Брокер · отчёты по счетам")[0]["Сделки"], 2)
                self.assertEqual(get("Брокер · движение денег")[0]["Сумма"], 123.45)
                check = get("Т-Банк · контрольные")[0]
                self.assertIsNone(check["Остаток на экране"])
                self.assertEqual(check["Расчёт на конец дня"], 120)
                self.assertEqual(check["Льготный платёж"], 100)
                assets = get("Остатки по счетам", account="А1")[0]
                self.assertEqual(assets["В том числе проценты"], 1.25)
                self.assertEqual(assets["Остаток"], 80000)
                chart = get("Капитал и доступные")
                self.assertEqual(len(chart), 4)
                for day, expected in zip(
                    chart,
                    [
                        {"Сверено": 97000},
                        {"Смена покрытия": 80000},
                        {"Смена покрытия": 79000},
                        {"Оценка": 76000},
                    ],
                ):
                    self.assertEqual(
                        {k: v for k, v in day.items() if k != "time" and v is not None},
                        expected,
                    )
                self.assertIsNone(get("Сверенный капитал")[0]["Капитал"])
                self.assertEqual(
                    get("Сверенный капитал", bank="А")[0]["Капитал"], 80000
                )
                self.assertEqual(
                    get("Известные остатки", account="Б1")[0]["Сумма"], -4000
                )
                self.assertEqual(get("Сбережения")[0]["Сумма"], 80000)
                self.assertEqual(get("Долги")[0]["Сумма"], 4000)
                self.assertEqual(get("Чистый внешний")[0]["Сумма"], 7100)
                self.assertEqual(get("Между своими счетами")[0]["Сумма"], 20000)
                self.assertEqual(get("Поток, переводы")[0]["Уточнить"], 990)
                self.assertEqual(len(get("Периоды с оценкой")), 2)
                self.assertEqual(len(get("Покрытие источниками")), 1)
                self.assertEqual(get("Брокер")[0]["Остаток"], 123.45)
                self.assertIsNone(get("Брокер")[0]["Доступно"])
                self.assertEqual(get("Разметка")[0]["Доля, %"], 100)
                for title in ("Внешние переводы", "Между своими счетами"):
                    nodes = {node["id"] for node in get(title, "nodes")}
                    links = get(title, "edges")
                    self.assertTrue(
                        all({x["source"], x["target"]} <= nodes for x in links)
                    )
                    self.assertEqual(len({x["id"] for x in links}), len(links))
                links = get("Внешние переводы", "edges")
                self.assertEqual(
                    {
                        (x["source"], x["target"], x["mainstat"], x["secondarystat"])
                        for x in links
                    },
                    {
                        ("Я", "П1", 3000, 2),
                        ("П1", "Я", 200, 1),
                        ("Я", "Неизвестно", 990, 1),
                    },
                )
                self.assertEqual(len(get("Между своими счетами", "edges")), 1)
            finally:
                run("pg_ctl", "-D", data, "-m", "fast", "-w", "stop")


def render(sql, bank="Все", account="Все"):
    # 01–04 January 2026 in Moscow, including the final second.
    return (
        sql.replace("${__from}", "1767214800000")
        .replace("${__to}", "1767560399000")
        .replace("${bank:sqlstring}", f"'{bank}'")
        .replace("${account:sqlstring}", f"'{account}'")
    )


SCHEMA = """
CREATE SCHEMA finance;
CREATE TABLE finance.balances(day date, bank text, account text, product text, amount bigint,
 principal bigint, interest bigint, coverage text, as_of date);
CREATE TABLE finance.flows(day date, bank text, category text, kind text, amount bigint, n int);
CREATE TABLE finance.edges(day date, src text, dst text, kind text, amount bigint, n int);
CREATE TABLE finance.quality(day date, state text, n int);
CREATE TABLE finance.coverage(bank text, account text, start_day date, end_day date, state text, n int);
CREATE TABLE finance.bank_history(day date, product text, observed bigint, grace bigint, estimate bigint);
INSERT INTO finance.bank_history VALUES ('2026-01-03','А',NULL,10000,12000);
CREATE TABLE finance.broker_reports(product text, period_start date, period_end date, cash_rows int, trades int, positions int);
CREATE TABLE finance.broker_cash(day date, product text, currency text, kind text, amount bigint, n int);
INSERT INTO finance.broker_reports VALUES ('А','2025-01-01','2026-01-03',1,2,3);
INSERT INTO finance.broker_cash VALUES ('2026-01-02','А','USD','Ввод',12345,1);
CREATE TABLE finance.broker(as_of date, currency text, balance bigint, available bigint,
 history_from date, history_through date);
CREATE TABLE finance.split_daily(day date,opening bigint,closing bigint,delta bigint,accrued bigint,paid bigint);
CREATE TABLE finance.deposit_gaps(contract_day date,returned_day date,n int);
CREATE TABLE finance.status(as_of date, refreshed_at timestamptz, entries int, pairs int, groups int, snapshots int);
"""
ROWS = """
INSERT INTO finance.balances
SELECT date '2026-01-01'+i,'А','А1','Вклад',8000000,NULL,NULL,'verified',date '2026-01-01'+i
FROM generate_series(0,3) AS i;
INSERT INTO finance.balances VALUES
('2026-01-01','Б','Б1','Кредитка',1700000,NULL,NULL,'verified','2026-01-01'),
('2026-01-02','Б','Б1','Кредитка',NULL,NULL,NULL,'missing',NULL),
('2026-01-03','Б','Б1','Кредитка',-100000,90000,10000,'snapshot','2026-01-03'),
('2026-01-04','Б','Б1','Кредитка',-400000,NULL,NULL,'estimated','2026-01-03'),
('2026-01-04','Б','Б2','Счёт',0,NULL,NULL,'closed',NULL);
UPDATE finance.balances SET interest=125 WHERE account='А1' AND day='2026-01-04';
INSERT INTO finance.edges VALUES
('2025-12-31','Я','П2','external',90000,1),
('2026-01-01','А1','Б1','own',2000000,1),
('2026-01-01','Я','П1','external',200000,1),
('2026-01-02','Я','П1','external',100000,1),
('2026-01-02','П1','Я','external',20000,1),
('2026-01-04','Я','Неизвестно','unknown',99000,1),
('2026-01-05','Я','П3','external',50000,1);
INSERT INTO finance.flows VALUES
('2026-01-01','А','Перевод','own',2000000,1),
('2026-01-02','А','Прочее','income',1000000,1),
('2026-01-02','Б','Покупки','expense',300000,2),
('2026-01-03','Б','Покупки','refund',20000,1),
('2026-01-03','Б','Комиссии','fee',10000,1),
('2026-01-04','Б','Уточнить','uncertain',99000,1);
INSERT INTO finance.coverage VALUES ('А','А1','2025-11-01','2026-01-01','Сверено',12);
INSERT INTO finance.broker VALUES ('2026-01-03','USD',12345,NULL,'2025-01-01','2026-01-02');
INSERT INTO finance.quality VALUES ('2026-01-01','Внешняя',2);
"""


if __name__ == "__main__":
    unittest.main()

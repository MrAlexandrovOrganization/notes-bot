"""Model and synthetic PostgreSQL checks for the two private overview layouts."""

import json
import os
from pathlib import Path
import shlex
import shutil
import subprocess
import tempfile
import unittest

if __package__:
    from . import overview as o
    from .test_dashboard import SCHEMA, render
else:
    import overview as o
    from test_dashboard import SCHEMA, render


def _queries(board):
    return {p["id"]: p["targets"][0]["rawSql"] for p in board["panels"] if p["targets"]}


def _postgres(sql):
    # No inherited PG* environment, no TCP or shared socket with the user's server.
    with tempfile.TemporaryDirectory(prefix="overview-pg-", dir="/tmp") as tmp:

        def run(*cmd, stdin=None):
            result = subprocess.run(
                cmd,
                env={"PATH": os.environ["PATH"], "LC_ALL": "C"},
                input=stdin,
                text=True,
                capture_output=True,
                timeout=60,
                check=False,
            )
            if result.returncode:
                raise AssertionError(result.stderr)
            return result.stdout.strip()

        path = str(Path(tmp) / "data")
        run(
            "initdb",
            "-D",
            path,
            "-U",
            "synthetic",
            "-A",
            "trust",
            "-E",
            "UTF8",
            "--no-sync",
        )
        run(
            "pg_ctl",
            "-D",
            path,
            "-l",
            str(Path(tmp) / "server.log"),
            "-o",
            "-h '' -k " + shlex.quote(tmp),
            "-w",
            "start",
        )
        try:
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
                stdin=sql,
            )
        finally:
            run("pg_ctl", "-D", path, "-m", "fast", "-w", "stop")


EXTRA = """
CREATE TABLE IF NOT EXISTS finance.candidates(
 alias text, suggestion text, n int, first_day date, last_day date);
"""
DATA = """
INSERT INTO finance.split_daily VALUES
 ('2026-01-01',100000,100000,0,NULL,0),
 ('2026-01-02',100000,60000,-40000,230,25),
 ('2026-01-03',60000,NULL,NULL,0,NULL);
INSERT INTO finance.balances VALUES
('2025-12-31','А','А1','Счёт',1000000,NULL,NULL,'verified',NULL),
('2026-01-01','А','А1','Счёт',1200000,NULL,NULL,'verified',NULL),
('2026-01-01','Б','Б1','Кредитка',-100000,NULL,NULL,'snapshot',NULL),
('2026-01-03','А','А1','Счёт',1200000,NULL,NULL,'verified',NULL),
('2026-01-03','Б','Б1','Кредитка',NULL,NULL,NULL,'missing',NULL),
('2026-01-04','А','А1','Счёт',1300000,NULL,NULL,'verified',NULL),
('2026-01-04','Б','Б1','Кредитка',-100000,NULL,NULL,'verified',NULL),
('2026-01-04','В','В1','Счёт',0,NULL,NULL,'closed',NULL);
INSERT INTO finance.flows
 SELECT '2026-01-01','А','Позиция '||i,'expense',i*100,i FROM generate_series(1,8) i;
INSERT INTO finance.flows VALUES
 ('2026-01-04','А','Комиссии','fee',400,1),
 ('2026-01-04','А','Зарплата','income',10000,1),
 ('2026-01-04','А','Покупки','refund',200,1),
 ('2026-01-04','А','Перевод','own',50000,2),
 ('2026-01-05','А','Вне периода','expense',90000,1);
INSERT INTO finance.edges
 SELECT '2026-01-03','Я','Контрагент '||i,'external',i*100,1 FROM generate_series(1,13) i;
INSERT INTO finance.edges VALUES
 ('2026-01-01','Контрагент 13','Я','financing',500,2),
 ('2026-01-03','Я','Контрагент 13','unknown',700,1),
 ('2026-01-03','Я','Без контрагента','external',10000,1),
 ('2026-01-03','Я','Неизвестно','unknown',20000,2),
 ('2026-01-03','А','Б','own',50000,2),
 ('2026-01-05','Я','Контрагент 14','external',90000,1);
INSERT INTO finance.candidates VALUES
 ('Группа','Контрагент 02',4,'2025-12-20','2026-01-02'),
 ('Другая','Контрагент 15',5,'2026-01-05','2026-01-06');
INSERT INTO finance.status VALUES ('2026-01-04',now(),100,2,1,7);
"""


class Overview(unittest.TestCase):
    def test_layout_and_links(self):
        desktop, mobile = json.loads(json.dumps(o.build(23)))
        self.assertEqual(_queries(desktop), _queries(mobile))
        for board in (desktop, mobile):
            ids = set()
            occupied = set()
            urls = {link["url"] for link in board["links"]}
            others = {o.DESKTOP, o.MOBILE, o.d.YEAR, o.d.GRAPH} - {board["uid"]}
            self.assertEqual(
                urls,
                {
                    "/d/" + target + "?orgId=23&from=${__from}&to=${__to}"
                    for target in others
                },
            )
            for panel in board["panels"]:
                self.assertNotIn(panel["id"], ids)
                ids.add(panel["id"])
                pos = panel["gridPos"]
                if board is mobile:
                    self.assertEqual((pos["x"], pos["w"]), (0, 24))
                self.assertLessEqual(pos["x"] + pos["w"], 24)
                for x in range(pos["x"], pos["x"] + pos["w"]):
                    for y in range(pos["y"], pos["y"] + pos["h"]):
                        self.assertNotIn((x, y), occupied)
                        occupied.add((x, y))
                if panel["type"] == "timeseries":
                    self.assertFalse(
                        panel["fieldConfig"]["defaults"]["custom"]["spanNulls"]
                    )
                for target in panel["targets"]:
                    self.assertEqual(target["datasource"], o.d.DATA)
                    sql = target["rawSql"]
                    self.assertIn("finance.", sql)
                    self.assertNotRegex(
                        sql,
                        r"(?i)\b(values|insert|delete|update|drop|copy|call|alter)\b|;",
                    )
                    if "finance.status" not in sql:
                        self.assertIn("${__from}", sql)
                        self.assertIn("${__to}", sql)
        with self.assertRaises(ValueError):
            o.build("7&orgId=2")

    @unittest.skipUnless(
        os.name == "posix"
        and os.geteuid() != 0
        and all(shutil.which(x) for x in ("psql", "initdb", "pg_ctl")),
        "requires unprivileged PostgreSQL tools",
    )
    def test_overview_sql(self):
        def read(query):
            return f"SELECT jsonb_agg(t) FROM ({render(query)}) t;"

        # A deposit returned without opening history must interrupt even a
        # constant set of visible accounts. A completely covered transfer must not.
        sql = (
            SCHEMA
            + """
        INSERT INTO finance.balances
        SELECT date '2025-12-31'+i,'А','Карта','Счёт',
          CASE WHEN i<2 THEN 0 ELSE 105000 END,NULL,NULL,'verified',date '2025-12-31'+i
        FROM generate_series(0,4)i;
        INSERT INTO finance.deposit_gaps VALUES ('2026-01-01','2026-01-02',1);
        INSERT INTO finance.flows VALUES ('2026-01-02','А','Возврат вклада без выписки','own',105000,1);
        """
            + read(o.CLOSINGS)
            + read(o.TREND)
            + read(o.FIXED)
            + read(o.CHANGE)
            + """
        DELETE FROM finance.flows; DELETE FROM finance.deposit_gaps;
        INSERT INTO finance.balances
        SELECT date '2025-12-31'+i,'А','Вклад','Вклад',
          CASE WHEN i<2 THEN 100000 ELSE 0 END,NULL,NULL,'verified',date '2025-12-31'+i
        FROM generate_series(0,4)i;
        """
            + read(o.CLOSINGS)
            + read(o.CHANGE)
        )
        days, trend, fixed, change, complete, full = [
            json.loads(x) for x in _postgres(sql).splitlines()
        ]
        self.assertIsNone(days[2]["За день"])
        self.assertIsNone(trend[1]["Сверка и снимки"])
        self.assertEqual(trend[1]["Смена покрытия"], 1050)
        self.assertIsNone(fixed[1]["Постоянный состав"])
        self.assertIsNone(change[0]["Изменение"])
        self.assertEqual(complete[2]["За день"], 50)
        self.assertEqual(full[0]["Изменение"], 50)
        board = o.build()[0]
        queries = _queries(board)

        def fetch(ids):
            return "\n".join(
                f"SELECT jsonb_build_array({key},(SELECT jsonb_agg(t) FROM ({render(queries[key])}) AS t));"
                for key in ids
            )

        sql = SCHEMA + EXTRA + fetch(queries) + DATA + fetch(queries)
        for value in (0, -3000):
            sql += f"UPDATE finance.balances SET amount={value} WHERE day='2025-12-31';"
            sql += fetch([2])
        for state in ("estimated", "missing"):
            sql += f"UPDATE finance.balances SET coverage='{state}' WHERE account='Б1' AND day='2026-01-04';"
            sql += fetch([1, 2])
        result = [json.loads(line) for line in _postgres(sql).splitlines()]
        size = len(queries)
        empty = dict(result[:size])
        self.assertTrue(all(v is None for v in empty[1][0].values()))
        self.assertIsNone(empty[7])
        self.assertEqual(empty[14][0]["Неполных дней"], 4)
        populated = dict(result[size : 2 * size])
        self.assertEqual(populated[1][0]["По данным"], 12000)
        self.assertEqual(populated[2][0], {"Изменение": None, "Рост": None})
        self.assertEqual(populated[3][0], {"Расходы": 40, "Возвраты": 2})
        self.assertEqual(populated[4][0], {"От меня": 98, "Мне": 5})
        self.assertEqual(len(populated[5]), 4)
        self.assertEqual(populated[5][0]["Смена покрытия"], 11000)
        self.assertIsNone(populated[5][1]["Сверка и снимки"])
        self.assertEqual(populated[5][2]["Частичная сумма"], 12000)
        self.assertEqual(populated[6][0]["Сумма"], 62)
        self.assertEqual(len(populated[7]), 9)
        self.assertAlmostEqual(sum(row["Доля"] for row in populated[7]), 100)
        self.assertEqual(len(populated[9]), 6)
        self.assertEqual(sum(row["Сумма"] for row in populated[9]), 40)
        self.assertEqual(len(populated[8]), 13)
        self.assertEqual(
            populated[8][0],
            {
                "Контрагент": "Контрагент 13",
                "От меня": 20,
                "Мне": 5,
                "Сальдо": -15,
                "Оборот": 25,
                "Операций": 4,
            },
        )
        self.assertEqual(populated[10][0]["Цель неизвестна"], 1)
        self.assertIsNone(populated[11][0]["Долг"])
        self.assertEqual(populated[12][2]["Без остатка"], 1)
        self.assertIsNone(populated[13][0]["За день"])
        self.assertIsNone(populated[13][0]["С начала"])
        self.assertEqual(len(populated[17]), 2)
        self.assertIsNone(populated[23][-1]["Основной долг"])
        self.assertEqual(len(populated[24]), 2)
        self.assertEqual(populated[24][1]["С процентами"], 1002.3)
        self.assertIsNone(populated[25][0]["На конец"])
        self.assertEqual(populated[25][1]["Изменение"], -400)
        self.assertEqual(populated[25][1]["Уплачено процентов"], 0.25)
        self.assertEqual(len(populated[18]), 1)
        self.assertEqual(populated[19][0]["Строк"], 100)
        for panel in board["panels"]:
            if panel["type"] == "table" and populated[panel["id"]]:
                fields = populated[panel["id"]][0].keys()
                for sort in panel["options"]["sortBy"]:
                    self.assertIn(sort["displayName"], fields)
                for override in panel["fieldConfig"]["overrides"]:
                    self.assertIn(override["matcher"]["options"], fields)
        zero, negative, estimate, delta1, partial, delta2 = [
            rows[0] for _, rows in result[2 * size :]
        ]
        self.assertEqual(zero, {"Изменение": None, "Рост": None})
        self.assertEqual(negative, {"Изменение": None, "Рост": None})
        self.assertEqual(estimate["Расчёт"], 12000)
        self.assertEqual(partial["Частично"], 13000)
        self.assertTrue(
            all(v is None for row in (delta1, delta2) for v in row.values())
        )


if __name__ == "__main__":
    unittest.main()

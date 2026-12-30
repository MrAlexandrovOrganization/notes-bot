"""Accounting and display invariants for the monthly panels."""

import json
import os
import shutil
import unittest
from unittest.mock import patch
from datetime import date, datetime

if __package__:
    from . import dashboard as d, overview
    from .test_overview import SCHEMA, _postgres
else:
    import dashboard as d
    import overview
    from test_overview import SCHEMA, _postgres


class Monthly(unittest.TestCase):
    def test_charts(self):
        for board in [d.build()[0], *overview.build()]:
            bars = [
                p
                for p in board["panels"]
                if p["title"] in ("Доходы по месяцам", "Расходы по месяцам")
            ]
            self.assertEqual(len(bars), 2)
            for panel in bars:
                config = panel["fieldConfig"]
                self.assertEqual(
                    config["defaults"]["custom"]["stacking"]["mode"], "normal"
                )
                self.assertEqual(panel["gridPos"]["w"], 24)
                sql = panel["targets"][0]["rawSql"]
                self.assertEqual("${bank:sqlstring}" in sql, board["uid"] == d.YEAR)
                self.assertIn("Уточнить · оборот", sql)
                self.assertIn("Неполный период", sql)
                self.assertIn("false", sql)
            self.assertNotIn("Возврат, не доход", bars[0]["targets"][0]["rawSql"])

    @unittest.skipUnless(
        os.name == "posix"
        and os.geteuid() != 0
        and all(shutil.which(x) for x in ("initdb", "pg_ctl", "psql")),
        "requires local PostgreSQL",
    )
    def test_cash_flows(self):
        sql = (
            SCHEMA
            + """
        INSERT INTO finance.coverage VALUES ('А','А1','2024-01-01','2024-05-18','missing',5);
        INSERT INTO finance.status(as_of) VALUES ('2024-05-18');
        INSERT INTO finance.flows VALUES
          ('2024-01-03','А','Зарплата','income',10000,1),
          ('2024-01-03','А','Проценты','income',1000,1),
          ('2024-01-03','А','Продукты','expense',5000,1),
          ('2024-01-04','А','Продукты','refund',2000,1),
          ('2024-01-04','А','Возвраты','refund',90000,1),
          ('2024-01-04','А','Возврат вклада без выписки','own',500000,1),
          ('2024-01-04','А','Перевод','uncertain',700,1),
          ('2024-01-04','Б','Зарплата','income',3000,1),
          ('2024-02-02','А','Новая категория','expense',5700,1),
          ('2024-02-02','А','Подписки · ChatGPT (вероятно)','expense',500,1),
          ('2024-02-03','А','Подписки · ChatGPT (вероятно)','refund',300,1),
          ('2024-02-02','А','Банк','fee',300,1),
          ('2024-03-02','А','Продукты','refund',3000,1),
          ('2024-04-04','А','Без категории','expense',9900,1),
          ('2024-05-03','А','Продукты','expense',12500,1);
        """
        )
        intervals = [
            (date(2024, 1, 1), date(2024, 3, 31)),
            (date(2024, 5, 1), date(2024, 5, 31)),
        ]
        for income, start, end in [
            (True, "01-01", "05-31"),
            (False, "01-01", "05-31"),
            (False, "01-02", "02-15"),
        ]:
            with patch.object(
                d.monthly,
                "bank_coverage",
                return_value=[("А", date(2024, 1, 1), date(2024, 5, 18))],
            ):
                stmt = d.monthly.statement(d, income, True, intervals)
            for key, day, clock in [
                ("from", start, "00:00:00"),
                ("to", end, "23:59:59"),
            ]:
                stamp = int(
                    datetime.fromisoformat(f"2024-{day}T{clock}+03:00").timestamp()
                    * 1000
                )
                stmt = stmt.replace("${__" + key + "}", str(stamp))
            stmt = stmt.replace("${bank:sqlstring}", "'А'")
            sql += f"SELECT jsonb_agg(t) FROM ({stmt}) t;"
        quality = (
            d.monthly.quality(d, True)
            .replace("${bank:sqlstring}", "'А'")
            .replace("${__from}", "1704056400000")
            .replace("${__to}", "1717189199000")
        )
        sql += f"SELECT to_jsonb(t) FROM ({quality}) t;"
        inc, out, clipped, stats = map(json.loads, _postgres(sql).splitlines())
        self.assertEqual(stats["Без детализации"], 1)
        self.assertAlmostEqual(stats["Доля трат"], 9900 * 100 / 33900)
        self.assertEqual(stats["Не разобрано"], 1)
        self.assertEqual(stats["Их оборот"], 7)
        self.assertEqual(inc[0]["Доход без возвратов"], 110)
        self.assertEqual(inc[0]["Зарплата"] + inc[0]["Проценты"], 110)
        self.assertEqual(inc[0][d.monthly.UNKNOWN], 7)
        self.assertAlmostEqual(inc[0][d.monthly.AVERAGE], 110 / 3, places=2)
        self.assertEqual([x["Чистые расходы"] for x in out], [-870, 62, -30, 99, 125])
        self.assertEqual(out[0]["Продукты"], 30)
        self.assertEqual(out[0][d.monthly.PENDING], -900)
        self.assertEqual(out[0]["Без детализации"], 0)
        self.assertEqual(out[1]["Прочее"], 57)
        self.assertEqual(out[1]["Подписки"], 2)
        self.assertAlmostEqual(out[0][d.monthly.AVERAGE], -838 / 3, places=2)
        self.assertEqual(out[1]["Комиссии"], 3)
        self.assertEqual(
            [x[d.monthly.AVERAGE] for x in out],
            [out[0][d.monthly.AVERAGE]] * 3 + [None, None],
        )
        self.assertTrue(all(x[d.monthly.AVERAGE] is None for x in clipped))
        for x in out:
            self.assertEqual(
                sum(x[k] for k, _, _ in d.monthly.EXPENSE), x["Чистые расходы"]
            )

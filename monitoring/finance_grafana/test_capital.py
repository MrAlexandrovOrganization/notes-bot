"""Regression cases for incomplete periods, principal and interest."""

import json
import os
import shutil
import unittest
from datetime import date
from pathlib import Path
from tempfile import TemporaryDirectory
from unittest.mock import patch

if __package__:
    from . import capital, dashboard as d, overview
    from .test_overview import SCHEMA, _postgres
else:
    import capital
    import dashboard as d
    import overview
    from test_overview import SCHEMA, _postgres


class Capital(unittest.TestCase):
    def test_bad_alias(self):
        with TemporaryDirectory() as folder:
            f = Path(folder) / "terms.json"
            f.write_text(json.dumps([["a'", "10", "2026-01-01", None]]))
            with self.assertRaises(ValueError):
                capital.terms(f)

    @unittest.skipUnless(
        os.geteuid() != 0
        and all(shutil.which(x) for x in ("initdb", "pg_ctl", "psql")),
        "requires PostgreSQL",
    )
    def test_scenarios(self):
        with patch.object(
            d.monthly, "coverage", return_value=[(date(2025, 8, 1), date(2025, 11, 30))]
        ):
            panels = {
                p["id"]: p["targets"][0]["rawSql"]
                for p in overview.build()[0]["panels"]
                if p["targets"]
            }
            empty = d.monthly.statement(d, True, True, d.monthly.coverage())

        def render(sql):
            return (
                sql.replace("${__from}", "1753995600000")
                .replace("${__to}", "1764536399000")
                .replace("${bank:sqlstring}", "'Z'")
            )

        sql = (
            SCHEMA
            + """
        INSERT INTO finance.status(as_of) VALUES ('2025-11-30');
        INSERT INTO finance.balances(day,bank,account,product,amount,coverage)
        SELECT '2025-11-30'::date-i,'A','x','Вклад',100000,'verified'
        FROM generate_series(0,12) i WHERE i<>8;
        INSERT INTO finance.flows SELECT m,'A',c,k,v,1
        FROM generate_series('2025-08-03'::date,'2025-11-03'::date,'1 month') m
        CROSS JOIN (VALUES ('Зарплата','income',10000),('Премия','income',5000),
          ('Проценты','income',1000),('Вклад','own',200000),('Еда','expense',3000)) t(c,k,v);
        """
        )
        with patch.object(
            capital,
            "terms",
            return_value="SELECT 'x'::text account, 12.5::numeric rate, DATE '2025-11-30' stamp,NULL::date maturity",
        ):
            rates = capital.rates(d, "true")
        for query in [rates, panels[95], panels[94], panels[5], empty]:
            sql += (
                f"SELECT coalesce(jsonb_agg(t),'null'::jsonb) FROM ({render(query)}) t;"
            )
        rates_result, forecast, pay, trend, missing = map(
            json.loads, _postgres(sql).splitlines()
        )
        self.assertEqual(rates_result[-1]["Годовых, %"], 12.5)
        self.assertEqual(rates_result[-1]["Подтверждено"], 1000)
        self.assertEqual(forecast[1]["Через год"], 1960)
        self.assertEqual(pay[0]["Доход / мес."], 160)
        self.assertEqual(pay[0]["Зарплата / мес."], 100)
        self.assertIsNone(missing)
        self.assertEqual(
            sum(r["7 дней · известная часть"] is not None for r in trend), 2
        )

"""Only generated, synthetic ledgers. No network, files or production credentials."""

import json
import unittest
from datetime import date

if __package__:
    from .projection import EPOCH, EXCLUDED, TRANSFER, UNKNOWN, build
else:
    from projection import EPOCH, EXCLUDED, TRANSFER, UNKNOWN, build


TODAY = "2026-12-29"
END = (date.fromisoformat(TODAY) - EPOCH).days


def account(uid, bank="tbank", **fields):
    return dict(
        {
            "id": uid,
            "bank": bank,
            "name": "PRIVATE_NAME",
            "kind": "Счёт",
            "opening": 0,
            "currency": "RUB",
            "start": END - 20,
        },
        **fields,
    )


def entry(uid, account_id, value, day=END, kind="Обычная операция", **fields):
    return dict(
        id=uid,
        account=account_id,
        amount=value,
        day=day,
        kind=kind,
        source="PRIVATE_SOURCE",
        reviewHint="PRIVATE_HINT",
        **fields,
    )


def project(accounts, entries, hints=None, **fields):
    return build(
        dict(version=1, accounts=accounts, entries=entries, **fields),
        hints or {},
        TODAY,
    )


def daily(result, day=TODAY):
    return [r for r in result["balances"] if r["day"] == day]


class ProjectionTest(unittest.TestCase):
    def test_delayed_transfer_and_purchase(self):
        accounts = [
            account("a", opening=10_000_000),
            account("b", "alfa", kind="Накопительный"),
        ]
        entries = [
            entry("out", "a", -2_000_000, END - 2, TRANSFER),
            entry("in", "b", 2_000_000, END - 1, TRANSFER),
            entry("buy", "b", -300_000, category="Продукты"),
        ]
        result = project(
            accounts,
            entries,
            {"buy": {"party": "Магазин 1"}},
            links=[{"debit": "out", "credit": "in", "automatic": True}],
        )
        for day in ("2026-12-27", "2026-12-28"):
            self.assertEqual(sum(r["amount"] for r in daily(result, day)), 10_000_000)
        self.assertEqual([r["amount"] for r in daily(result)], [8_000_000, 1_700_000])
        self.assertEqual(
            [r["product"] for r in daily(result)], ["Счёт", "Накопительный"]
        )
        self.assertEqual(
            [(r["kind"], r["amount"], r["n"]) for r in result["flows"]],
            [("own", 2_000_000, 1), ("expense", 300_000, 1)],
        )
        self.assertEqual(
            [(r["src"], r["dst"]) for r in result["edges"]],
            [("Т-Банк · 1", "Альфа-Банк · 1"), ("Я", "Магазин 1")],
        )
        self.assertEqual(sum(r["n"] for r in result["quality"]), len(entries))
        self.assertNotIn("PRIVATE", json.dumps(result))

    def test_coverage_needs_turnovers_and_counts(self):
        a = account("a", start=END - 5, opening=10_000)
        rows = [entry("x", "a", -100, END - 5), entry("y", "a", 100, END - 4)]
        check = {
            "account": "a",
            "from": END - 5,
            "day": END - 4,
            "balance": 10_000,
            "incoming": 100,
            "outgoing": 100,
            "count": 2,
        }
        result = project(
            [a], rows, checks=[check, {"account": "a", "day": END, "balance": 10_000}]
        )
        self.assertEqual(len(result["balances"]), 366)
        self.assertEqual(result["balances"][0]["day"], "2025-12-29")
        self.assertIsNone(result["balances"][0]["amount"])
        self.assertEqual(
            [r["coverage"] for r in result["balances"][-7:]],
            [
                "missing",
                "verified",
                "verified",
                "estimated",
                "estimated",
                "estimated",
                "snapshot",
            ],
        )
        self.assertEqual([r["n"] for r in result["coverage"]], [0, 2, 0, 0])
        self.assertEqual(result["balances"][-2]["as_of"], "2026-12-25")
        for key in ["count", "incoming", "outgoing", "balance"]:
            bad = project([a], rows, checks=[dict(check, **{key: check[key] + 1})])
            self.assertNotIn("verified", {r["coverage"] for r in bad["balances"]})
            self.assertEqual(bad["balances"][-5]["coverage"], "estimated")

    def test_missing_opening_snapshot_currency_and_closure(self):
        accounts = [
            account("a", start=None, opening=None),
            account("b", currency="JPY", opening=10),
            account("c", terms={"closedDay": END - 1}),
            account("d", terms={"historyOnly": True}, opening=9000),
        ]
        result = project(
            accounts,
            [entry("e", "a", -50)],
            rates={"JPY": {"day": END, "value": "0.511"}},
            checks=[{"account": "a", "day": END - 1, "balance": 200}],
        )
        self.assertEqual(
            [r["amount"] for r in daily(result, "2026-12-27")], [None, None, 0]
        )
        self.assertEqual(
            [r["amount"] for r in daily(result, "2026-12-28")], [200, None, 0]
        )
        self.assertEqual([r["amount"] for r in daily(result)], [150, 511, 0])
        self.assertEqual(daily(result)[-1]["coverage"], "closed")

    def test_debt_breakdown_and_safe_names(self):
        terms = {
            "product": "PRIVATE_PRODUCT",
            "asOf": END,
            "principal": 870,
            "interest": 130,
        }
        a = account("a", bank="PRIVATE_BANK", kind="Кредитка", terms=terms)
        result = project([a], [entry("x", "a", -1000)], {"x": {"flow": "financing"}})
        self.assertEqual(result["flows"], [])
        self.assertEqual(result["edges"], [])
        self.assertNotIn("PRIVATE", json.dumps(result))
        row = daily(result)[0]
        self.assertEqual(
            (row["amount"], row["principal"], row["interest"]), (-1000, 870, 130)
        )
        terms["interest"] += 1
        self.assertIsNone(daily(project([a], [entry("x", "a", -1000)]))[0]["principal"])

    def test_group_excluded_side_and_no_reclassification(self):
        accounts = [
            account("a"),
            account("b"),
            account("c", terms={"historyOnly": True}),
        ]
        rows = [
            entry("x", "a", -100, kind=TRANSFER),
            entry("y", "b", 75, kind=TRANSFER),
            entry("z", "c", 25, kind=EXCLUDED),
        ]
        hints = {r["id"]: {"flow": "own", "group": "PRIVATE_GROUP"} for r in rows}
        hints["z"]["flow"] = "excluded"
        result = project(accounts, rows, hints)
        self.assertEqual(
            [(r["amount"], r["kind"]) for r in result["flows"]], [(100, "own")]
        )
        self.assertEqual(sum(r["amount"] for r in result["edges"]), 100)
        self.assertEqual(sum(r["n"] for r in result["quality"]), 3)
        self.assertEqual(len(daily(result)), 2)
        self.assertNotIn("PRIVATE", json.dumps(result))

    def test_overlapping_hints_and_confirmed_links(self):
        rows = [
            entry("x", "a", -100, kind=TRANSFER),
            entry("y", "b", 100, kind=TRANSFER),
        ]
        hints = {r["id"]: {"flow": "own", "group": "G", "own_hint": True} for r in rows}
        link = {"debit": "x", "credit": "y"}
        result = project([account("a"), account("b")], rows, hints, links=[link])
        self.assertEqual(sum(r["amount"] for r in result["flows"]), 100)
        self.assertEqual(len(result["edges"]), 1)
        self.assertEqual(
            {r["state"] for r in result["quality"]},
            {"Парный перевод · списание", "Парный перевод · зачисление"},
        )
        grouped = project([account("a"), account("b")], rows, hints)
        self.assertEqual(
            {r["state"] for r in grouped["quality"]},
            {"Своя группа · списание", "Своя группа · зачисление"},
        )
        self.assertEqual(grouped["flows"], result["flows"])
        self.assertEqual(grouped["edges"], result["edges"])
        with self.assertRaises(ValueError):
            project([account("a"), account("b")], rows, hints, links=[link, link])

    def test_cash_flow_and_decisions(self):
        rows = [
            entry("x", "a", -100),
            entry("y", "a", -100),
            entry("z", "a", 50, kind="Возврат"),
            entry("fee", "a", -15, kind="Комиссия"),
            entry("interest", "a", 10, kind="Проценты"),
            entry("excluded", "a", 909, kind=EXCLUDED),
            entry("u", "a", 101, kind=UNKNOWN, reviewState="deferred"),
            entry("hint", "a", -102, kind=TRANSFER),
            entry("c", "a", -103, reviewState="confirmed"),
            entry("out", "a", -104, kind=TRANSFER, reviewState="outside"),
        ]
        hints = {"hint": {"own_hint": True, "flow": "own"}, "c": {"flow": "own"}}
        result = project([account("a")], rows, hints)
        self.assertEqual(sum(r["n"] for r in result["quality"]), 10)
        self.assertEqual(
            {r["kind"]: r["amount"] for r in result["flows"]},
            {
                "income": 10,
                "expense": 303,
                "fee": 15,
                "own": 104,
                "refund": 50,
                "uncertain": 203,
            },
        )
        self.assertEqual(
            sum(r["n"] for r in result["flows"] if r["kind"] == "expense"), 3
        )
        self.assertEqual(
            daily(result)[0]["amount"], sum(r["amount"] for r in rows) - 909
        )

    def test_history_includes_first_entry_and_no_fictitious_months(self):
        result = project(
            [account("a", start=END - 490)], [entry("x", "a", 10, END - 450)]
        )
        self.assertEqual(len(result["balances"]), 451)
        self.assertEqual(len(result["flows"]), 1)
        self.assertEqual(result["flows"][0]["day"], result["balances"][0]["day"])


if __name__ == "__main__":
    unittest.main()

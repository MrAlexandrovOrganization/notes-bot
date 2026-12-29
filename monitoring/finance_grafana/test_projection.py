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
        self.assertEqual(len(result["balances"]), 6)
        self.assertEqual(result["balances"][0]["day"], "2026-12-24")
        self.assertEqual(
            [r["coverage"] for r in result["balances"]],
            [
                "verified",
                "verified",
                "estimated",
                "estimated",
                "estimated",
                "snapshot",
            ],
        )
        self.assertEqual([r["n"] for r in result["coverage"]], [2, 0, 0])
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
        self.assertEqual(len(result["balances"]), 491)
        self.assertEqual(len(result["flows"]), 1)
        self.assertEqual(result["flows"][0]["day"], result["balances"][40]["day"])

    def test_backwards_only_with_complete_statement_and_within_bounds(self):
        a = account("a", start=END, opening=1100)
        rows = [
            entry("old", "a", 900, END - 8),
            entry("x", "a", 250, END - 5),
            entry("ignored", "a", 200, END - 4, EXCLUDED),
            entry("y", "a", -150, END - 3),
        ]
        check = {
            "account": "a",
            "from": END - 6,
            "day": END - 2,
            "balance": 1100,
            "incoming": 250,
            "outgoing": 150,
            "count": 2,
        }
        result = project([a], rows, checks=[check])
        self.assertEqual(
            [r["amount"] for r in result["balances"]],
            [None, None, 1000, 1250, 1250, 1100, 1100, None, 1100],
        )
        self.assertEqual(
            [r["coverage"] for r in result["balances"]],
            ["missing"] * 2 + ["verified"] * 5 + ["missing", "estimated"],
        )
        for key in ["count", "incoming", "outgoing"]:
            for bad in [
                {k: v for k, v in check.items() if k != key},
                dict(check, **{key: check[key] + 1}),
            ]:
                with self.subTest(key=key):
                    result = project([a], rows, checks=[bad])
                    self.assertTrue(
                        all(r["amount"] is None for r in result["balances"][:-3])
                    )
                    self.assertNotIn(
                        "verified", {r["coverage"] for r in result["balances"]}
                    )

    def test_conflicting_snapshot_rejects_reconstruction(self):
        a = account("a", start=None, opening=None)
        check = {
            "account": "a",
            "from": END - 10,
            "day": END,
            "balance": 0,
            "incoming": 0,
            "outgoing": 1000,
            "count": 1,
        }
        snapshot = {"account": "a", "day": END - 1, "balance": 999}
        result = project([a], [entry("x", "a", -1000)], checks=[check, snapshot])
        self.assertEqual(len(result["balances"]), 2)
        self.assertNotIn("verified", {r["coverage"] for r in result["balances"]})

    def test_closed_deposit_pays_principal_once_and_only_interest_increases_wealth(
        self,
    ):
        card = account("a", start=END - 4)
        deposit = account(
            "b",
            "alfa",
            kind="Вклад",
            opening=None,
            start=None,
            terms={"historyOnly": True, "closedDay": END - 1},
        )
        rows = [
            entry("yield", "b", 5000, END - 1, "Проценты"),
            entry("out", "b", -105000, END - 1, TRANSFER),
            entry("in", "a", 105000, END - 1, TRANSFER),
        ]
        check = {
            "account": "b",
            "from": END - 3,
            "day": END - 1,
            "balance": 0,
            "incoming": 5000,
            "outgoing": 105000,
            "count": 2,
        }
        hints = {"in": {"kind": "deposit_return", "flow": "own", "own_hint": True}}
        result = project(
            [card, deposit],
            rows,
            hints,
            checks=[check],
            links=[{"debit": "out", "credit": "in"}],
        )
        self.assertEqual(daily(result, "2026-12-25")[1]["coverage"], "missing")
        self.assertEqual(daily(result, "2026-12-26")[1]["coverage"], "verified")
        self.assertEqual(
            [r["amount"] for r in daily(result, "2026-12-27")], [0, 100000]
        )
        self.assertEqual(
            [r["amount"] for r in daily(result, "2026-12-28")], [105000, 0]
        )
        self.assertEqual(daily(result)[1]["coverage"], "closed")
        self.assertEqual(sum(r["amount"] for r in daily(result)) - 100000, 5000)
        self.assertEqual(
            {r["kind"]: r["amount"] for r in result["flows"]},
            {"own": 105000, "income": 5000},
        )
        self.assertIn("Между своими счетами", [r["category"] for r in result["flows"]])
        self.assertEqual(
            sum(r["amount"] for r in result["edges"] if r["kind"] == "external"), 5000
        )

    def test_archived_deposit_with_later_zero_opening_and_proof_of_close(self):
        deposit = account(
            "deposit",
            kind="Вклад",
            opening=0,
            start=END,
            terms={"historyOnly": True, "closedDay": END - 2},
        )
        check = {
            "account": "deposit",
            "from": END - 4,
            "day": END - 2,
            "balance": 0,
            "incoming": 0,
            "outgoing": 100000,
            "count": 1,
        }
        rows = [entry("out", "deposit", -100000, END - 2, TRANSFER)]
        result = project([deposit], rows, checks=[check])
        self.assertEqual(
            [r["amount"] for r in result["balances"]], [100000, 100000, 0, 0, 0]
        )
        self.assertEqual(
            [r["coverage"] for r in result["balances"]],
            ["verified"] * 3 + ["closed"] * 2,
        )
        self.assertEqual(project([deposit], rows)["balances"], [])

    def test_unmatched_return_and_unknown_deposit_never_imply_income(self):
        card = account("a", start=END - 2)
        unknown = account("b", kind="Вклад", opening=None, start=None)
        technical = account(
            "c",
            kind="Вклад",
            opening=999,
            start=END - 800,
            terms={"historyOnly": True, "closedDay": END - 1},
        )
        hints = {
            "x": {"kind": "deposit_return", "flow": "own", "own_hint": True},
            "y": {"kind": "deposit_return", "flow": "uncertain", "own_hint": True},
        }
        result = project(
            [card, unknown, technical],
            [entry("x", "a", 100000, END - 1), entry("y", "a", 50)],
            hints,
        )
        self.assertEqual(len(result["balances"]), 6)
        self.assertEqual([r["amount"] for r in daily(result, "2026-12-27")], [0, None])
        self.assertEqual(
            [(r["kind"], r["amount"]) for r in result["flows"]],
            [("own", 100000), ("uncertain", 50)],
        )
        self.assertEqual(result["flows"][0]["category"], "Возврат вклада без выписки")
        self.assertEqual({r["kind"] for r in result["edges"]}, {"own", "unknown"})
        self.assertEqual(
            {r["state"] for r in result["quality"]},
            {"Свой перевод без пары", "Нужна разметка"},
        )

    def test_full_statement_can_precede_every_operation(self):
        a = account("a", start=None, opening=None)
        check = {
            "account": "a",
            "from": END - 750,
            "day": END,
            "balance": 2000,
            "incoming": 0,
            "outgoing": 0,
            "count": 0,
        }
        result = project([a], [], checks=[check])
        self.assertEqual(len(result["balances"]), 751)
        self.assertTrue(
            all(
                r["amount"] == 2000 and r["coverage"] == "verified"
                for r in result["balances"]
            )
        )
        self.assertEqual(result["flows"], [])


if __name__ == "__main__":
    unittest.main()


class TransferCapital(unittest.TestCase):
    def setUp(self):
        if __package__:
            from .projection import include_transfer_capital
        else:
            from projection import include_transfer_capital
        self.apply = include_transfer_capital
        self.days = [f"2025-01-0{i}" for i in range(1, 7)]
        self.data = {
            "balances": [
                dict(
                    day=d,
                    account="A",
                    product="Счёт",
                    coverage="missing" if i < 4 else "snapshot",
                    amount=None if i < 4 else 900,
                )
                for i, d in enumerate(self.days)
            ],
            "coverage": [
                dict(
                    account="A",
                    start_day=self.days[0],
                    end_day=self.days[3],
                    state="missing",
                    n=0,
                )
            ],
            "broker_cash": [
                dict(
                    day=self.days[i],
                    product=product,
                    currency="RUB",
                    kind=kind,
                    amount=n,
                )
                for i, product, kind, n in [
                    (0, "Брокерский", "Пополнение", 1000),
                    (2, "ИИС", "Пополнение", 600),
                    (3, "ИИС", "Расчёты по сделкам", -500),
                    (4, "ИИС", "Вывод", -100),
                ]
            ],
        }
        self.transfers = {
            "a": (self.days[1], 300),
            "b": (self.days[3], 400),
            "c": (self.days[4], 200),
        }

    def test_transfer_dates_without_double_count(self):
        self.apply(self.data, "A", self.transfers)
        rows = self.data["balances"]
        self.assertEqual(
            [x["amount"] for x in rows if x["account"] == "A"],
            [None, 300, 300, 700, 900, 900],
        )
        self.assertEqual(
            [x["amount"] for x in rows if x["product"] == "ИИС"], [600, 600, 500, 500]
        )
        self.assertEqual(rows[4]["coverage"], "snapshot")
        self.assertEqual(self.data["coverage"][0]["end_day"], self.days[0])
        self.assertEqual(self.data["coverage"][1]["end_day"], self.days[3])

    def test_mismatch_rejected(self):
        del self.transfers["b"]
        with self.assertRaises(ValueError):
            self.apply(self.data, "A", self.transfers)

    def test_snapshot_difference_starts_on_snapshot_date(self):
        self.data["balances"][4]["amount"] = 903
        self.apply(self.data, "A", self.transfers, snapshot_difference=3)
        self.assertEqual([x["amount"] for x in self.data["balances"][3:5]], [700, 903])

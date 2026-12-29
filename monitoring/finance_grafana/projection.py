"""Aggregate FinanceLedger v1 locally. No IO, lookup of names or inference from free text.

All money emitted is integer RUB kopecks. Hints contain only previously anonymised
party aliases and controlled categories. A source line is counted once in quality,
even if it participates in a transfer excluded from a particular account balance.
"""

from collections import Counter, defaultdict
from datetime import date, timedelta
from decimal import Decimal, ROUND_HALF_UP

EPOCH = date(1970, 1, 1)
BANKS = {
    "tbank": "Т-Банк",
    "alfa": "Альфа-Банк",
    "yandex": "Яндекс Пэй",
    "wb": "WB Банк",
    "ozon": "Ozon Банк",
    "cash": "Наличные",
    "other": "Другой",
}
PRODUCTS = {"Счёт", "Накопительный", "Вклад", "Кредитка", "Наличные", "Инвестиции"}
CATEGORIES = {
    "Продукты",
    "Кафе и доставка",
    "Транспорт",
    "Покупки",
    "Здоровье",
    "Дом и ЖКХ",
    "Подписки",
    "Комиссии",
    "Прочее",
}
EXCLUDED = "Исключена из расчёта"
TRANSFER = "Перевод себе"
UNKNOWN = "Уточнить перевод"


def _rub(rates, currency, day, value):
    if value is None or currency == "RUB":
        return value
    rate = rates.get(currency)
    # A single rate from a later date cannot value a historical balance.
    if not rate or rate["day"] > day:
        return None
    price = Decimal(str(rate["value"]).replace(",", "."))
    if not price.is_finite() or price <= 0:
        return None
    scale = (
        0
        if currency in {"JPY", "KRW", "VND"}
        else 3
        if currency in {"KWD", "BHD", "OMR"}
        else 2
    )
    return int(
        (value * price * Decimal(10) ** (2 - scale)).to_integral_value(
            rounding=ROUND_HALF_UP
        )
    )


def _labels(accounts):
    counters = Counter()
    result = {}
    for account in accounts:
        bank = BANKS.get(account["bank"], "Другой")
        counters[bank] += 1
        result[account["id"]] = (bank, f"{bank} · {counters[bank]}")
    return result


def _classification(row, hint):
    """Manual decisions supersede import suggestions, never infer a transfer by amount."""
    kind, state = row["kind"], row.get("reviewState")
    if kind == EXCLUDED:
        return "excluded"
    if kind in {"Переоценка", "Пересчёт наличных"}:
        return "adjustment"
    if state == "outside":
        return "own"
    if state == "deferred":
        return "uncertain"
    if state != "confirmed":
        flow = hint.get("flow")
        if flow in {"excluded", "financing"}:
            return flow
        if hint.get("own_hint") and not hint.get("group"):
            return "uncertain"
        if flow == "uncertain":
            return flow
        if flow == "own":
            return flow
        if flow != "external" and kind == UNKNOWN:
            return "uncertain"
        if hint.get("fee") and row["amount"] < 0:
            return "fee"
        if hint.get("kind") == "refund" and row["amount"] > 0:
            return "refund"
    if kind == TRANSFER:
        return "own"
    if kind == "Возврат" and row["amount"] > 0:
        return "refund"
    if kind == "Комиссия" and row["amount"] < 0:
        return "fee"
    return "income" if row["amount"] > 0 else "expense"


def _groups(links, rows, hints):
    """A linked pair takes precedence over an importer group containing its legs."""
    grouped, batches = set(), defaultdict(list)
    for link in links:
        debit, credit = link["debit"], link["credit"]
        if debit not in rows or credit not in rows:
            continue
        if debit in grouped or credit in grouped:
            raise ValueError("Повторная связь собственного перевода")
        a, b = rows[debit], rows[credit]
        if a["amount"] >= 0 or b["amount"] <= 0 or a["account"] == b["account"]:
            raise ValueError("Неверные стороны собственного перевода")
        grouped.update((debit, credit))
        yield [a, b], True
    for uid, row in rows.items():
        hint = hints.get(uid, {})
        group = hint.get("group")
        if (
            not group
            or uid in grouped
            or row.get("reviewState") in {"confirmed", "outside", "deferred"}
        ):
            continue
        if hint.get("flow") in {"own", "excluded"} and not hint.get("fee"):
            batches[group].append(row)
    for batch in batches.values():
        if (
            any(r["amount"] < 0 for r in batch)
            and any(r["amount"] > 0 for r in batch)
            and any(hints[r["id"]]["flow"] == "own" for r in batch)
        ):
            yield batch, False


def _positions(account, labels, rows, checks, dates, rates, result):
    """Use end-of-day deltas and exact interval checks; never backfill a later snapshot."""
    bank, alias = labels
    product = account["kind"] if account.get("kind") in PRODUCTS else "Счёт"
    terms = account.get("terms") or {}
    start, opening = account.get("start"), account.get("opening")
    closed = terms.get("closedDay")
    code = account["currency"]
    counts = Counter(r["day"] for r in rows)
    daily = defaultdict(Counter)
    for r in rows:
        if r["kind"] != EXCLUDED:
            delta = daily[r["day"]]
            delta["count"] += 1
            delta["incoming"] += max(0, r["amount"])
            delta["outgoing"] += max(0, -r["amount"])

    # One anchor is enough to start an estimate. A missing opening never becomes zero.
    known = start is not None and opening is not None
    if not known:
        anchors = [c for c in checks if (start is None or c["day"] >= start)]
        if anchors:
            anchor = min(anchors, key=lambda x: x["day"])
            start = anchor["day"]
            opening = (
                anchor["balance"] - daily[start]["incoming"] + daily[start]["outgoing"]
            )
            known = True

    snapshots, invalid, verified = set(), set(), Counter()
    if known:
        needed = {c["day"] for c in checks}
        needed.update(c["from"] - 1 for c in checks if c.get("from") is not None)
        totals, prefix = Counter(), {}
        for day in sorted(needed | daily.keys()):
            if day >= start:
                totals.update(daily.get(day, {}))
            if day in needed:
                prefix[day] = totals.copy()
        for c in checks:
            day, first = c["day"], c.get("from")
            if day < start:
                continue
            end = prefix[day]
            if opening + end["incoming"] - end["outgoing"] != c["balance"]:
                invalid.add(day)
                continue
            if first is None or not start <= first <= day:
                snapshots.add(day)
                continue
            begin = prefix[first - 1]
            keys = ("incoming", "outgoing", "count")
            if any(c.get(k) is not None and c[k] != end[k] - begin[k] for k in keys):
                invalid.add(day)
                continue
            snapshots.add(day)
            if all(c.get(k) is not None for k in keys):
                verified[first] += 1
                verified[day + 1] -= 1

    first = min(dates)
    active = sum(change for day, change in verified.items() if day < first)
    balance = opening if known else None
    as_of = start if known else None
    interval = None
    for day, iso in dates.items():
        active += verified[day]
        amount = principal = interest = observed = None
        state = "missing"
        if known and day >= start:
            if day in daily:
                balance += daily[day]["incoming"] - daily[day]["outgoing"]
                as_of = day
            if day in snapshots and day not in invalid:
                as_of = day
            observed = (EPOCH + timedelta(days=as_of)).isoformat()
            if closed is not None and day > closed and balance == 0:
                state, amount = "closed", 0
            else:
                amount = _rub(rates, code, day, balance)
                if amount is not None:
                    state = (
                        "verified"
                        if active
                        else "snapshot"
                        if day in snapshots
                        else "estimated"
                    )
                    if day in invalid or (code != "RUB" and rates[code]["day"] != day):
                        state = "estimated"
                    p, i = terms.get("principal"), terms.get("interest")
                    if (
                        balance < 0
                        and day not in invalid
                        and terms.get("asOf") == as_of
                        and p is not None
                        and i is not None
                        and min(p, i) >= 0
                        and p + i == -balance
                    ):
                        principal = _rub(rates, code, day, p)
                        interest = -amount - principal
        result["balances"].append(
            dict(
                day=iso,
                bank=bank,
                account=alias,
                product=product,
                amount=amount,
                principal=principal,
                interest=interest,
                coverage=state,
                as_of=observed,
            )
        )
        if interval is None or state != interval["state"]:
            interval = dict(
                bank=bank, account=alias, start_day=iso, end_day=iso, state=state, n=0
            )
            result["coverage"].append(interval)
        interval["end_day"] = iso
        interval["n"] += counts[day]


def _category(row, hint, flow):
    if flow == "own":
        return "Между своими счетами"
    if flow == "uncertain":
        return "Требует уточнения"
    if flow == "fee":
        return "Комиссии"
    if row["kind"] == "Проценты":
        return "Проценты"
    category = row.get("category")
    if row.get("reviewState") != "confirmed" and hint.get("category"):
        return hint["category"]
    if category in CATEGORIES:
        return category
    return {"income": "Доходы", "refund": "Возвраты"}.get(flow, "Прочее")


def build(ledger, hints, today):
    """Build the five redacted tables. Dates are Gregorian days since 1970 in Notes."""
    if ledger["version"] != 1:
        raise ValueError("Неизвестная версия журнала")
    end = (date.fromisoformat(today) - EPOCH).days
    accounts = {a["id"]: a for a in ledger["accounts"]}
    labels = _labels(ledger["accounts"])
    rows = {r["id"]: r for r in ledger["entries"]}
    if len(accounts) != len(ledger["accounts"]) or len(rows) != len(ledger["entries"]):
        raise ValueError("Повторный идентификатор счёта или операции")
    if any(
        r["account"] not in accounts or not 0 <= r["day"] <= end for r in rows.values()
    ):
        raise ValueError("Проверьте счёт и дату операций")
    start = min(end - 365, min((r["day"] for r in rows.values()), default=end))
    dates = {d: (EPOCH + timedelta(days=d)).isoformat() for d in range(start, end + 1)}
    checks, postings = defaultdict(list), defaultdict(list)
    for check in ledger.get("checks", []):
        if check["day"] <= end:
            checks[check["account"]].append(check)
    for row in rows.values():
        postings[row["account"]].append(row)

    rates = ledger.get("rates", {})
    result = {"balances": [], "coverage": []}
    tracked = {
        uid
        for uid, a in accounts.items()
        if not (a.get("terms") or {}).get("historyOnly")
    }
    for uid, account in accounts.items():
        if uid in tracked:
            _positions(
                account, labels[uid], postings[uid], checks[uid], dates, rates, result
            )

    values = {
        uid: _rub(rates, accounts[r["account"]]["currency"], r["day"], abs(r["amount"]))
        for uid, r in rows.items()
    }
    quality, transit = Counter(), Counter()
    flows, edges = defaultdict(Counter), defaultdict(Counter)

    def add(table, key, amount):
        if amount:
            table[key]["amount"] += amount
            table[key]["n"] += 1

    handled = set()
    for batch, pair in _groups(ledger.get("links", []), rows, hints):
        sources, destinations, debits = Counter(), Counter(), Counter()
        complete = all(values[r["id"]] is not None for r in batch)
        for r in batch:
            handled.add(r["id"])
            debit = r["amount"] < 0
            status = "Парный перевод" if pair else "Своя группа"
            quality[
                dates[r["day"]], status + (" · списание" if debit else " · зачисление")
            ] += 1
            if complete:
                bank, alias = labels[r["account"]]
                if debit:
                    sources[alias] += values[r["id"]]
                    debits[dates[r["day"]], bank] += values[r["id"]]
                else:
                    destinations[alias] += values[r["id"]]
        if not complete:
            continue
        for (day, bank), amount in debits.items():
            add(flows, (day, bank, "Между своими счетами", "own"), amount)
        # One grouped debit can have several recipients. Never guess which of
        # several senders paid which recipient. The hub is only a graph node.
        day = min(debits)[0]
        if len(destinations) == 1:
            for src, amount in sources.items():
                add(edges, (day, src, next(iter(destinations)), "own"), amount)
        elif len(sources) == 1 and sum(sources.values()) == sum(destinations.values()):
            for dst, amount in destinations.items():
                add(edges, (day, next(iter(sources)), dst, "own"), amount)
        else:
            for src, amount in sources.items():
                add(edges, (day, src, "Группа переводов", "own"), amount)
            for dst, amount in destinations.items():
                add(edges, (day, "Группа переводов", dst, "own"), amount)

        # Both legs must affect tracked balances. Excluded technical rows are
        # useful for turnover but cannot justify creating cash in transit.
        if all(r["account"] in tracked and r["kind"] != EXCLUDED for r in batch):
            if pair:
                debit, credit = sorted(batch, key=lambda x: x["amount"])
                if debit["day"] < credit["day"]:
                    transit[debit["day"]] += values[debit["id"]]
                    transit[credit["day"]] -= values[debit["id"]]
            elif sum(sources.values()) == sum(destinations.values()):
                delta = Counter()
                for r in batch:
                    delta[r["day"]] += values[r["id"]] * (1 if r["amount"] < 0 else -1)
                # If credit precedes debit, don't offset another group's transit.
                total = carried = 0
                for d in sorted(delta):
                    total += delta[d]
                    transit[d] += max(total, 0) - carried
                    carried = max(total, 0)

    for uid, row in rows.items():
        if uid in handled:
            continue
        hint, amount = hints.get(uid, {}), values[uid]
        flow = _classification(row, hint)
        day = dates[row["day"]]
        state = {
            "excluded": "Исключена",
            "financing": "Финансирование",
            "adjustment": "Корректировка",
            "own": "Свой перевод без пары",
            "uncertain": "Нужна разметка",
        }.get(flow, "Внешняя")
        if row.get("reviewState") == "deferred" and flow == "uncertain":
            state = "Отложено"
        skip = flow in {"excluded", "financing", "adjustment"}
        quality[day, "Нет курса" if amount is None and not skip else state] += 1
        if flow == "financing" and amount and hint.get("party"):
            party = hint["party"]
            src, dst = ("Я", party) if row["amount"] < 0 else (party, "Я")
            add(edges, (day, src, dst, "financing"), amount)
        if skip or not amount:
            continue
        bank, alias = labels[row["account"]]
        add(flows, (day, bank, _category(row, hint, flow), flow), amount)
        if flow == "own":
            kind, center, party = "own", alias, "Свой счёт вне журнала"
        else:
            kind = "unknown" if flow == "uncertain" else "external"
            center = "Я"
            party = hint.get("party") or (
                "Неизвестно" if kind == "unknown" else "Без контрагента"
            )
        src, dst = (center, party) if row["amount"] < 0 else (party, center)
        add(edges, (day, src, dst, kind), amount)

    held = 0
    for d, iso in dates.items():
        held += transit[d]
        if held:
            result["balances"].append(
                dict(
                    day=iso,
                    bank="В пути",
                    account="В пути",
                    product="В пути",
                    amount=held,
                    principal=None,
                    interest=None,
                    coverage="estimated",
                    as_of=iso,
                )
            )

    result["flows"] = [
        dict(day=d, bank=b, category=c, kind=k, **values)
        for (d, b, c, k), values in sorted(flows.items())
    ]
    result["edges"] = [
        dict(day=d, src=s, dst=t, kind=k, **values)
        for (d, s, t, k), values in sorted(edges.items())
    ]
    result["quality"] = [
        dict(day=d, state=s, n=n) for (d, s), n in sorted(quality.items())
    ]
    return result

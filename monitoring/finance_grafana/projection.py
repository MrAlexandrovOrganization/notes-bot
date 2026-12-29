"""Aggregate FinanceLedger v1 locally. No IO, lookup of names or inference from free text.

All money emitted is integer RUB kopecks. Hints contain only previously anonymised
party aliases and controlled categories. A source line is counted once in quality,
even if it participates in a transfer excluded from a particular account balance.
"""

from collections import Counter, defaultdict
from dataclasses import dataclass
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
        if flow == "own" and hint.get("kind") in {"deposit_return", "own_documented"}:
            return "own"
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


@dataclass
class _History:
    daily: dict
    start: int | None
    base: int | None
    snapshots: dict
    invalid: set
    intervals: list

    def first_day(self, end):
        starts = [first for first, _, _ in self.intervals]
        if self.start is not None:
            starts.append(self.start)
        starts.extend(self.snapshots)
        return min(starts, default=end)


def _reconcile(account, rows, checks, end):
    """Express each balance as cumulative posted movement plus a constant.

    A complete statement independently proves that constant on its own
    interval only. A later account opening may constrain it, never extend it.
    """
    daily = defaultdict(Counter)
    for row in rows:
        if row["kind"] != EXCLUDED:
            change = daily[row["day"]]
            change["count"] += 1
            change["incoming"] += max(0, row["amount"])
            change["outgoing"] += max(0, -row["amount"])

    start, opening = account.get("start"), account.get("opening")
    if opening is None or start is None or not 0 <= start <= end:
        start = None
    boundaries = {c["day"] for c in checks}
    boundaries.update(c["from"] - 1 for c in checks if c.get("from") is not None)
    if start is not None:
        boundaries.add(start - 1)
    totals, prefix = Counter(), {}
    for day in sorted(boundaries | daily.keys()):
        totals.update(daily.get(day, {}))
        if day in boundaries:
            prefix[day] = totals.copy()

    def net(day):
        return prefix[day]["incoming"] - prefix[day]["outgoing"]

    base = opening - net(start - 1) if start is not None else None
    snapshots, invalid, candidates = {}, set(), []
    fields = ("incoming", "outgoing", "count")
    for check in checks:
        day, first = check["day"], check.get("from")
        offset = check["balance"] - net(day)
        if (start is not None and day >= start - 1 and base != offset) or (
            day in snapshots and snapshots[day] != offset
        ):
            invalid.add(day)
            continue
        if first is not None:
            if not 0 <= first <= day or any(
                check.get(key) is not None
                and check[key] != prefix[day][key] - prefix[first - 1][key]
                for key in fields
            ):
                invalid.add(day)
                continue
            if all(check.get(key) is not None for key in fields):
                candidates.append((first, day, offset))
        snapshots[day] = offset

    for day in invalid:
        snapshots.pop(day, None)
    if start is None and snapshots:
        start = min(snapshots)
        base = snapshots[start]

    # The preceding day's closing balance is the opening of a statement.
    # Contradictory points or failed turnover checks cannot certify a range.
    intervals = []
    for first, day, offset in sorted(candidates):
        if any(first - 1 <= d <= day for d in invalid):
            continue
        if any(
            first - 1 <= d <= day and other != offset for d, other in snapshots.items()
        ):
            continue
        if intervals and first <= intervals[-1][1] + 1 and offset == intervals[-1][2]:
            first = intervals[-1][0]
            day = max(day, intervals[-1][1])
            intervals.pop()
        intervals.append((first, day, offset))
    return _History(daily, start, base, snapshots, invalid, intervals)


def _tracked(account, history, end):
    terms = account.get("terms") or {}
    if not terms.get("historyOnly"):
        return True
    closed = terms.get("closedDay")
    if account.get("kind") != "Вклад" or closed is None or closed > end:
        return False
    if not history.daily.get(closed, {}).get("outgoing") or closed in history.invalid:
        return False
    # A technical bucket with zero opening and a matching zero closing is
    # not proof of an asset. Require a reconciled closure or actual principal.
    if any(day > closed for day in history.daily):
        return False
    known = (
        history.start is not None
        and history.start <= closed
        and (account.get("opening") or 0) > 0
    )
    base = next(
        (base for first, last, base in history.intervals if first <= closed <= last),
        history.base if known else None,
    )
    if base is None:
        return False
    return (
        base + sum(c["incoming"] - c["outgoing"] for c in history.daily.values()) == 0
    )


def _positions(account, labels, rows, history, dates, rates, result):
    bank, alias = labels
    product = account["kind"] if account.get("kind") in PRODUCTS else "Счёт"
    terms = account.get("terms") or {}
    closed = terms.get("closedDay")
    code = account["currency"]
    counts = Counter(r["day"] for r in rows)

    ranges = iter(history.intervals)
    span = next(ranges, None)
    movement = 0
    as_of = interval = None
    estimate = history.base
    for day, iso in dates.items():
        while span is not None and day > span[1]:
            span = next(ranges, None)
        change = history.daily.get(day)
        if change:
            movement += change["incoming"] - change["outgoing"]
        amount = principal = interest = observed = None
        state = "missing"
        offset = None
        if history.start is not None and day >= history.start:
            state, offset = "estimated", estimate
            if change or day == history.start:
                as_of = day
        if day in history.snapshots:
            state, offset, as_of = "snapshot", history.snapshots[day], day
            if history.start is not None and day >= history.start:
                estimate = offset
        if span is not None and day >= span[0]:
            state, offset, as_of = "verified", span[2], day
        if terms.get("historyOnly") and day > closed:
            state, amount, observed = "closed", 0, dates[closed]
        elif offset is not None:
            balance = movement + offset
            observed = dates[as_of]
            if closed is not None and day > closed and balance == 0:
                state, amount = "closed", 0
            else:
                amount = _rub(rates, code, day, balance)
                if amount is None:
                    state = "missing"
                else:
                    if day in history.invalid or (
                        code != "RUB" and rates[code]["day"] != day
                    ):
                        state = "estimated"
                    p, i = terms.get("principal"), terms.get("interest")
                    if (
                        balance < 0
                        and day not in history.invalid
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
        if hint.get("kind") == "own_documented":
            return "Свой перевод без встречной стороны"
        if hint.get("kind") == "deposit_return":
            return "Возврат вклада без выписки"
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
    checks, postings = defaultdict(list), defaultdict(list)
    for check in ledger.get("checks", []):
        if 0 <= check["day"] <= end:
            checks[check["account"]].append(check)
    for row in rows.values():
        postings[row["account"]].append(row)

    rates = ledger.get("rates", {})
    result = {"balances": [], "coverage": []}
    tracked = {}
    start = min((r["day"] for r in rows.values()), default=end)
    for uid, account in accounts.items():
        history = _reconcile(account, postings[uid], checks[uid], end)
        if _tracked(account, history, end):
            tracked[uid] = history
            start = min(start, history.first_day(end))
    dates = {d: (EPOCH + timedelta(days=d)).isoformat() for d in range(start, end + 1)}
    for uid, history in tracked.items():
        _positions(
            accounts[uid], labels[uid], postings[uid], history, dates, rates, result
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


def include_transfer_capital(data, family_account, transfers, *, snapshot_difference=0):
    """Bridge the first family snapshot and include IIS at net paid-in cost.

    transfers maps unique ledger IDs to (ISO day, signed RUB contribution).
    Apply once to a fresh projection. Never change movements or cash-flow totals.
    """
    days = sorted({row["day"] for row in data["balances"]})
    family = {
        row["day"]: row for row in data["balances"] if row["account"] == family_account
    }
    anchor = min(day for day, row in family.items() if row["coverage"] == "snapshot")
    daily = Counter()
    for day, value in transfers.values():
        if day not in family or day > anchor:
            raise ValueError("family transfer outside first snapshot period")
        daily[day] += value
    start = min(daily)
    if sum(daily.values()) + snapshot_difference != family[anchor]["amount"]:
        raise ValueError("family contributions disagree with snapshot")
    (gap,) = [
        r
        for r in data["coverage"]
        if r["account"] == family_account and r["start_day"] <= start <= r["end_day"]
    ]
    if (
        gap["state"] != "missing"
        or gap["n"]
        or gap["end_day"] != days[days.index(anchor) - 1]
    ):
        raise ValueError("family coverage overlap")
    amount = 0
    for day in days:
        if start <= day < anchor:
            row = family[day]
            if row["coverage"] != "missing" or row["amount"] is not None:
                raise ValueError("family balance overlap")
            if day in daily:
                amount += daily[day]
                as_of = day
            row.update(amount=amount, as_of=as_of, coverage="estimated")
    bridge = dict(gap, start_day=start, state="estimated")
    if gap["start_day"] == start:
        data["coverage"].remove(gap)
    else:
        gap["end_day"] = days[days.index(start) - 1]
    data["coverage"].append(bridge)

    account = "ИИС · чистые взносы"
    if any(
        row["account"] == account or row["product"] == "ИИС" for row in data["balances"]
    ):
        raise ValueError("IIS already included")
    funding = Counter()
    for row in data["broker_cash"]:
        if row["product"] != "ИИС" or row["kind"] not in ("Пополнение", "Вывод"):
            continue
        if row["currency"] != "RUB" or row["day"] not in days:
            raise ValueError("unsupported IIS funding")
        funding[row["day"]] += row["amount"]
    if not funding:
        return
    first = min(funding)
    amount = 0
    for day in days[days.index(first) :]:
        if day in funding:
            amount += funding[day]
            as_of = day
        if amount < 0:
            raise ValueError("IIS needs a valuation after withdrawals")
        data["balances"].append(
            dict(
                day=day,
                bank="Т-Банк",
                account=account,
                product="ИИС",
                amount=amount,
                principal=None,
                interest=None,
                coverage="estimated",
                as_of=as_of,
            )
        )
    data["coverage"].append(
        dict(
            bank="Т-Банк",
            account=account,
            start_day=first,
            end_day=days[-1],
            state="estimated",
            n=0,
        )
    )

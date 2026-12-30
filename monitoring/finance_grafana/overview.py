"""Private finance overview for desktop and phone, using the same redacted projection."""

if __package__:
    from . import capital
else:
    import capital

if __package__:
    from . import dashboard as d
else:
    import dashboard as d


DESKTOP = "notes-finance-overview"
MOBILE = "notes-finance-mobile"
FIRST, LAST = d.START, d.END
PERIOD = d.PERIOD
PURPLE = "#A18CD1"
TIME = """day::timestamp AT TIME ZONE 'Europe/Moscow' AS "time" """

# Include the preceding close for deltas, and explicitly emit a gap on an absent day.
# No account outside its lifetime contributes to totals. An unknown balance is not 0.
DAILY = f"""
    WITH calendar AS (
      SELECT {FIRST} - 1 + i AS day
      FROM generate_series(0, {LAST} - {FIRST} + 1) i
    ), balances AS (
      SELECT day, account, coverage, CASE WHEN {d.KNOWN} THEN amount END AS value
      FROM finance.balances
      WHERE day BETWEEN {FIRST} - 1 AND {LAST} AND coverage <> 'closed'
    ), totals AS (
      SELECT day, count(coverage) AS active, count(value) AS known,
             array_agg(account ORDER BY account) FILTER (WHERE value IS NOT NULL) AS members,
             {d.PRIOR_GAP} AS prior_gap,
             day IN ({d.BREAKS}) AS returned,
             count(value) FILTER (WHERE coverage = 'estimated') AS estimated,
             count(value) FILTER (WHERE coverage = 'snapshot') AS snapshots,
             sum(value) / 100.0 AS subtotal,
             sum(CASE WHEN value IS NOT NULL THEN greatest(value,0) END) / 100.0 AS assets,
             sum(CASE WHEN value IS NOT NULL THEN greatest(-value,0) END) / 100.0 AS debt
      FROM calendar LEFT JOIN balances USING(day)
      GROUP BY day
    ), daily AS (
      SELECT *,
             CASE WHEN known = active AND NOT prior_gap AND estimated = 0 THEN subtotal END AS observed,
             CASE WHEN known = active AND NOT prior_gap AND estimated > 0 THEN subtotal END AS calculated,
             CASE WHEN known < active OR prior_gap THEN subtotal END AS partial,
             CASE WHEN known = 0 THEN 'Нет данных' WHEN returned THEN 'Свой перевод · разрыв' WHEN known < active OR prior_gap THEN 'Частично'
                  WHEN estimated > 0 THEN 'Расчёт' WHEN snapshots > 0 THEN 'Со снимками'
                  ELSE 'Сверено' END AS basis
      FROM totals
    ), transitions AS (
      SELECT *, returned OR coalesce(members <> lag(members) OVER (ORDER BY day),false) AS changed
      FROM daily
    ), series AS (
      SELECT *, CASE WHEN NOT changed THEN lag(observed) OVER w END AS previous,
             CASE WHEN bool_and(observed IS NOT NULL AND NOT changed) OVER w
                  THEN first_value(observed) OVER w END AS base
      FROM transitions WINDOW w AS (ORDER BY day)
    )
"""
CLOSE = (
    DAILY
    + f"""
    SELECT observed AS "По данным", calculated AS "Расчёт", partial AS "Частично"
    FROM series WHERE day = {LAST}
"""
)
CHANGE = (
    DAILY
    + f"""
    SELECT observed-base AS "Изменение",
           CASE WHEN base > 0 THEN 100.0*(observed-base)/base END AS "Рост"
    FROM series WHERE day = {LAST}
"""
)
TREND = (
    DAILY
    + f"""
    SELECT {TIME}, CASE WHEN NOT changed THEN observed END AS "Сверка и снимки",
           CASE WHEN NOT changed THEN calculated END AS "Расчёт",
           CASE WHEN NOT changed THEN partial END AS "Частичная сумма",
           CASE WHEN changed THEN subtotal END AS "Смена покрытия", """
    + capital.SMOOTH
    + """
    FROM series WHERE """
    + PERIOD
    + capital.WINDOW
    + """ ORDER BY day
"""
)
PARTS = (
    DAILY
    + f"""
    SELECT {TIME}, CASE WHEN known = active AND NOT changed AND NOT prior_gap THEN assets END AS "Активы",
           CASE WHEN known = active AND NOT changed AND NOT prior_gap THEN debt END AS "Долг",
           CASE WHEN (known < active OR prior_gap) AND NOT changed AND assets > 0 THEN assets END AS "Часть активов",
           CASE WHEN (known < active OR prior_gap) AND NOT changed AND debt > 0 THEN debt END AS "Часть долга"
    FROM series WHERE {PERIOD} ORDER BY day
"""
)
COMPLETENESS = (
    DAILY
    + f"""
    SELECT {TIME}, CASE WHEN active > 0 THEN known-estimated END AS "Сверка и снимки",
           CASE WHEN active > 0 THEN estimated END AS "Расчёт",
           CASE WHEN active > 0 THEN active-known END AS "Без остатка"
    FROM series WHERE {PERIOD} ORDER BY day
"""
)
CLOSINGS = (
    DAILY
    + f"""
    SELECT to_char(day, 'YYYY-MM-DD') AS "Дата", basis AS "Основание",
           CASE WHEN active>0 THEN known || ' / ' || active END AS "Счетов",
           subtotal AS "По известным", observed-previous AS "За день", observed-base AS "С начала",
           CASE WHEN known=active OR assets>0 THEN assets END AS "Активы",
           CASE WHEN known=active OR debt>0 THEN debt END AS "Долг"
    FROM series WHERE {PERIOD} ORDER BY day DESC
"""
)
GAPS = (
    DAILY
    + f"""
    SELECT count(*) FILTER (WHERE prior_gap OR known < active OR known = 0) AS "Неполных дней",
           count(*) FILTER (WHERE calculated IS NOT NULL) AS "Дней расчёта"
    FROM series WHERE {PERIOD}
"""
)
FLOWS = f"""
    SELECT sum(amount) FILTER (WHERE kind IN ('expense','fee')) / 100.0 AS "Расходы",
           sum(amount) FILTER (WHERE kind='refund') / 100.0 AS "Возвраты"
    FROM finance.flows WHERE {PERIOD}
"""
FACTORS = f"""
    WITH items AS (
        SELECT CASE kind WHEN 'expense' THEN 'Расходы без комиссий' WHEN 'fee' THEN 'Комиссии'
                    WHEN 'income' THEN 'Доходы' WHEN 'refund' THEN 'Возвраты'
                    WHEN 'own' THEN 'Себе · оборот' ELSE 'Уточнить · оборот' END AS label,
               sum(CASE WHEN kind IN ('expense','fee') THEN -amount ELSE amount END) AS value,
               sum(n) AS operations, 1 AS rank
        FROM finance.flows WHERE {PERIOD} GROUP BY kind
        UNION ALL
        SELECT 'Чистый внешний поток', sum({d.NET}), sum(n), 0
        FROM finance.flows WHERE {PERIOD} AND kind IN ('income','refund','expense','fee')
    )
    SELECT label AS "Движение", value/100.0 AS "Сумма", operations AS "Операций"
    FROM items ORDER BY rank, abs(value) DESC, label
"""


def _categories(kinds):
    return f"""
        WITH categories AS (
            SELECT coalesce(nullif(category,''),'Без категории') AS label,
                   sum(amount) AS value, sum(n) AS operations
            FROM finance.flows WHERE {PERIOD} AND kind IN ({kinds})
            GROUP BY 1
        )
        SELECT label AS "Категория", value / 100.0 AS "Сумма",
               100.0 * value / nullif(sum(value) OVER (), 0) AS "Доля",
               operations AS "Операций"
        FROM categories ORDER BY value DESC, label
    """


EXPENSES = _categories("'expense','fee'")
INCOME = _categories("'income'")
BARS = f"""
    WITH ranked AS (
        SELECT *, row_number() OVER (ORDER BY "Сумма" DESC, "Категория") AS rank
        FROM ({EXPENSES}) AS expenses
    )
    SELECT CASE WHEN rank<=5 THEN "Категория" ELSE 'Остальные категории' END AS "Категория",
           sum("Сумма") AS "Сумма"
    FROM ranked GROUP BY 1 ORDER BY min(rank)
"""
# Identity is independent from classification. Financing and unknown reasons may
# have a confirmed counterparty. Suggested identities are never joined to edges.
DIRECTIONS = f"""
    WITH directed AS (
      SELECT day, CASE WHEN src='Я' THEN dst ELSE src END AS party,
             src='Я' AS outgoing, amount, n, kind
      FROM finance.edges
      WHERE {PERIOD} AND kind IN ('external','financing','unknown')
        AND ((src='Я' AND dst<>'Я') OR (dst='Я' AND src<>'Я'))
    ), people AS (
      SELECT party, sum(amount) FILTER (WHERE outgoing)/100.0 AS sent,
             sum(amount) FILTER (WHERE NOT outgoing)/100.0 AS received,
             sum(CASE WHEN outgoing THEN -amount ELSE amount END)/100.0 AS net,
             sum(amount)/100.0 AS turnover, sum(n) AS operations,
             sum(n) FILTER (WHERE outgoing) AS outgoing_n,
             sum(n) FILTER (WHERE NOT outgoing) AS incoming_n,
             sum(n) FILTER (WHERE kind='unknown') AS unknown_n
      FROM directed WHERE party LIKE 'Контрагент %' GROUP BY party
    )
"""
TRANSFERS = (
    DIRECTIONS
    + """
    SELECT sum(sent) AS "От меня", sum(received) AS "Мне" FROM people
"""
)
PEOPLE = (
    DIRECTIONS
    + """
    SELECT party AS "Контрагент", sent AS "От меня", received AS "Мне",
           net AS "Сальдо", turnover AS "Оборот", operations AS "Операций"
    FROM people ORDER BY sent DESC NULLS LAST, received DESC NULLS LAST, party
"""
)
COUNTS = (
    DIRECTIONS
    + """
    SELECT party AS "Контрагент", outgoing_n AS "От меня", incoming_n AS "Мне",
           operations AS "Всего", unknown_n AS "Цель неизвестна"
    FROM people ORDER BY operations DESC, party
"""
)
OTHER = (
    DIRECTIONS
    + """
    SELECT coalesce(nullif(party,''),'Без контрагента') AS "Группа",
           CASE kind WHEN 'financing' THEN 'Финансирование' WHEN 'unknown' THEN 'Уточнить'
                     ELSE 'Внешняя' END AS "Операция",
           sum(amount) FILTER (WHERE outgoing)/100.0 AS "От меня",
           sum(amount) FILTER (WHERE NOT outgoing)/100.0 AS "Мне", sum(n) AS "Операций"
    FROM directed WHERE party NOT LIKE 'Контрагент %'
    GROUP BY 1,2 ORDER BY sum(amount) DESC,1,2
"""
)
CANDIDATES = f"""
    SELECT alias AS "Псевдоним", suggestion AS "Предположение", n AS "Строк",
           to_char(first_day,'YYYY-MM-DD') AS "С", to_char(last_day,'YYYY-MM-DD') AS "По"
    FROM finance.candidates WHERE first_day <= {LAST} AND last_day >= {FIRST}
    ORDER BY n DESC, last_day DESC, alias
"""

FIXED = f"""
    WITH fixed AS (
      SELECT account FROM finance.balances
      WHERE {PERIOD} AND {d.KNOWN} AND product <> 'В пути'
      GROUP BY account HAVING count(DISTINCT day) = {LAST} - {FIRST} + 1
    ), daily AS (
      SELECT day, sum(amount)/100.0 AS total FROM finance.balances JOIN fixed USING(account)
      WHERE {PERIOD} GROUP BY day
    )
    SELECT {TIME}, CASE WHEN day NOT IN ({d.BREAKS}) THEN total END AS "Постоянный состав"
    FROM daily ORDER BY day
"""
FIXED_LIST = f"""
    SELECT account AS "Счёт", min(as_of) AS "С", max(as_of) AS "Последние данные",
           count(*) FILTER(WHERE coverage='estimated') AS "Дней оценки"
    FROM finance.balances WHERE {PERIOD} AND {d.KNOWN} AND product <> 'В пути'
    GROUP BY account HAVING count(DISTINCT day) = {LAST} - {FIRST} + 1 ORDER BY account
"""
BREAK_LIST = f"""
    SELECT to_char(day,'DD.MM.YYYY') AS "Дата", bank AS "Банк",sum(n) AS "Переводов",
           CASE WHEN category='Возврат вклада без выписки' THEN
           'Вероятный возврат вклада. Проценты учтены отдельно.'
           ELSE 'Свой перевод без встречной операции.' END AS "Причина разрыва"
    FROM finance.flows WHERE {PERIOD} AND category IN ('Возврат вклада без выписки','Свой перевод без встречной стороны') AND kind='own'
    GROUP BY day,bank,category ORDER BY day DESC
"""
SPLIT_LINE = f"""
    SELECT {TIME}, closing/100.0 AS "Основной долг"
    FROM finance.split_daily WHERE {PERIOD} ORDER BY day
"""
SPLIT_HISTORY = f"""
    SELECT to_char(day,'YYYY-MM-DD') AS "Дата", opening/100.0 AS "На начало",
           delta/100.0 AS "Изменение", closing/100.0 AS "На конец", paid/100.0 AS "Уплачено процентов"
    FROM finance.split_daily WHERE {PERIOD} ORDER BY day DESC
"""
SPLIT_CERTIFICATES = f"""
    SELECT to_char(day,'YYYY-MM-DD') AS "Дата", opening/100.0 AS "Основной долг",
           accrued/100.0 AS "Начислено", (opening+accrued)/100.0 AS "С процентами"
    FROM finance.split_daily WHERE {PERIOD} AND accrued IS NOT NULL ORDER BY day DESC
"""
DELTA_NOTE = (
    "База — закрытие перед началом периода. Нужны непрерывная сверка или снимки и одинаковый состав счетов. "
    "Процент показываем только от положительной базы. Изменение включает пополнения."
)
PEOPLE_NOTE = (
    "В рейтинге только подтверждённые псевдонимы. Учтены также финансирование и переводы "
    "с неуточнённой целью. Сальдо равно поступлениям за вычетом отправленного. "
    "Это обороты, они не прибавляются к доходам и расходам."
)
LIMITS = (
    "**Покрытие.** В итог входят известные счета. По Сплиту вычтен основной долг без начисленных процентов. Брокерские отчёты и операции доступны отдельно по счетам. Стоимость портфеля неизвестна. "
    "Семейные накопления учтены с дат переводов. ИИС включён по чистым взносам без переоценки. Обычный брокерский счёт показан отдельно. "
    "Прочерк означает отсутствие данных. Дни указаны по Москве."
)


def _board(org_id, mobile):
    uid, title = (
        (MOBILE, "Финансы · телефон") if mobile else (DESKTOP, "Финансы · обзор")
    )
    other, label = (DESKTOP, "Обзор") if mobile else (MOBILE, "Для телефона")
    dash = d._model(uid, title, other, label, org_id)
    for target, name in [(d.YEAR, "Личные финансы"), (d.GRAPH, "Движение денег")]:
        dash["links"].append(d._model(uid, title, target, name, org_id)["links"][0])

    def panel(order, pos, title, kind, sql, note="", **kwargs):
        d._panel(dash, pos, title, kind, sql, note, **kwargs)
        item = dash["panels"][-1]
        item["id"] = order
        return item["fieldConfig"]["overrides"]

    def stat(order, pos, title, sql, note, money=(), **colors):
        return panel(
            order,
            pos,
            title,
            "stat",
            sql,
            note,
            money=money,
            colors=colors,
            defaults={"decimals": 0, "color": {"mode": "fixed", "fixedColor": d.BLUE}},
            options={
                "reduceOptions": {"values": False, "calcs": ["last"], "fields": ""},
                "orientation": "horizontal",
                "textMode": "value_and_name",
                "wideLayout": False,
                "justifyMode": "center",
                "colorMode": "value",
                "graphMode": "none",
            },
        )

    def line(order, pos, title, sql, colors, note, counts=False):
        custom = {
            "drawStyle": "line",
            "lineInterpolation": "stepAfter" if counts else "linear",
            "lineWidth": 2,
            "fillOpacity": 20 if counts else 6,
            "spanNulls": False,
            "showPoints": "always",
            "pointSize": 4,
        }
        if counts:
            custom["stacking"] = {"mode": "normal", "group": "counts"}
        panel(
            order,
            pos,
            title,
            "timeseries",
            sql,
            note,
            colors=colors,
            defaults={
                "custom": custom,
                "decimals": 0 if counts else 2,
                **({"min": 0} if counts else {"unit": d.RUB}),
            },
            options={
                "legend": {
                    "displayMode": "list",
                    "placement": "bottom",
                    "showLegend": True,
                },
                "tooltip": {"mode": "multi", "sort": "none"},
            },
        )

    def table(order, pos, title, sql, note, money=(), sort=None, gauge=None):
        config = panel(
            order,
            pos,
            title,
            "table",
            sql,
            note,
            money=money,
            defaults={
                "decimals": 0,
                "custom": {
                    "align": "auto",
                    "inspect": False,
                    "cellOptions": {"type": "auto"},
                    "minWidth": 64 if mobile else 78,
                },
            },
            options={
                "showHeader": True,
                "frozenColumns": 1 if mobile and sql in (PEOPLE, COUNTS) else 0,
                "cellHeight": "sm",
                "sortBy": [{"displayName": sort, "desc": True}] if sort else [],
            },
        )
        if gauge:
            style = {
                "min": 0,
                "custom.minWidth": 90 if mobile else 115,
                "custom.cellOptions": {
                    "type": "gauge",
                    "mode": "basic",
                    "valueDisplayMode": "text",
                },
                "color": {"mode": "fixed", "fixedColor": d.BLUE},
            }
            if gauge == "Доля":
                style.update(unit="percent", decimals=1, max=100)
            config.append(d._override(gauge, **style))
        name = (
            "Контрагент"
            if sql in (PEOPLE, COUNTS)
            else "Категория"
            if sql in (INCOME, EXPENSES)
            else None
        )
        if name:
            config.append(
                d._override(
                    name,
                    **{
                        "custom.minWidth": 110 if mobile else 145,
                        "custom.cellOptions": {"type": "auto", "wrapText": True},
                    },
                )
            )

    stat(
        1,
        (0, 0, 8, 4),
        "Остатки на конец периода",
        CLOSE,
        "Показан один итог. Частичная сумма исключает неизвестные остатки и может содержать оценки.",
        ["По данным", "Расчёт", "Частично"],
        **{"Расчёт": d.ORANGE, "Частично": PURPLE},
    )
    growth = stat(2, (8, 0, 5, 4), "Изменение", CHANGE, DELTA_NOTE, ["Изменение"])
    growth.append(d._override("Рост", unit="percent", decimals=2))
    stat(
        3,
        (13, 0, 6, 4),
        "Траты и возвраты",
        FLOWS,
        "Расходы включают комиссии. Возвраты показаны отдельно.",
        ["Расходы", "Возвраты"],
        Расходы=d.ORANGE,
        Возвраты=d.GREEN,
    )
    stat(
        4,
        (19, 0, 5, 4),
        "Переводы людям",
        TRANSFERS,
        PEOPLE_NOTE,
        ["От меня", "Мне"],
        **{"От меня": d.ORANGE, "Мне": d.GREEN},
    )
    line(
        5,
        (0, 4, 16, 9),
        "Капитал по дням · сумма известных счетов",
        TREND,
        {
            "Сверка и снимки": d.BLUE,
            "Расчёт": d.ORANGE,
            "Частичная сумма": PURPLE,
            "7 дней · известная часть": "#00B8D9",
            "Смена покрытия": d.RED,
        },
        "Расчёт означает, что по части счетов остатки восстановлены. "
        "Среднее за 7 дней прерывается при разрыве или смене состава. Красная точка отмечает изменение покрытия или свой перевод без встречной операции. Это не прирост капитала.",
    )
    dash["panels"][-1]["fieldConfig"]["overrides"].append(
        d._override(
            "Смена покрытия",
            **{"custom.lineWidth": 0, "custom.fillOpacity": 0, "custom.pointSize": 7},
        )
    )
    table(
        6,
        (16, 4, 8, 9),
        "Из чего сложился денежный поток",
        FACTORS,
        "Чистый поток исключает собственные и неразмеченные переводы. "
        "Он может отличаться от изменения капитала.",
        ["Сумма"],
    )
    table(
        7,
        (0, 13, 10, 12),
        "Расходы · все категории",
        EXPENSES,
        "Суммы с комиссиями до возвратов. Доля от всех распознанных расходов за период.",
        ["Сумма"],
        "Сумма",
        "Доля",
    )
    table(
        8,
        (10, 13, 14, 12),
        "Все контрагенты · по отправленной сумме",
        PEOPLE,
        PEOPLE_NOTE,
        ["От меня", "Мне", "Сальдо", "Оборот"],
        "От меня",
        "Оборот",
    )
    panel(
        9,
        (0, 25, 10, 9),
        "Пять крупнейших категорий и остальные",
        "barchart",
        BARS,
        "Сумма столбцов равна расходам с комиссиями до возвратов.",
        defaults={
            "unit": d.RUB,
            "decimals": 2,
            "min": 0,
            "color": {"mode": "fixed", "fixedColor": d.BLUE},
        },
        options={
            "orientation": "horizontal",
            "xField": "Категория",
            "showValue": "auto",
            "stacking": "none",
            "legend": {"showLegend": False},
        },
    )
    table(
        10,
        (10, 25, 14, 9),
        "Операции по направлениям",
        COUNTS,
        PEOPLE_NOTE,
        sort="Всего",
    )
    line(
        11,
        (0, 34, 14, 9),
        "Активы и долг · по известным остаткам",
        PARTS,
        {
            "Активы": d.GREEN,
            "Долг": d.RED,
            "Часть активов": PURPLE,
            "Часть долга": d.ORANGE,
        },
        "Долг показан положительным числом. Включает расчётные остатки. "
        "Данные без части счетов отмечены отдельными линиями.",
    )
    line(
        12,
        (14, 34, 10, 9),
        "Покрытие · число счетов по дням",
        COMPLETENESS,
        {"Сверка и снимки": d.BLUE, "Расчёт": d.ORANGE, "Без остатка": d.RED},
        "Закрытые счета исключены. День без сведений показан разрывом.",
        counts=True,
    )
    table(
        13,
        (0, 43, 18, 10),
        "На закрытие каждого дня",
        CLOSINGS,
        "Счетов с остатком / действующих. Изменение за день требует двух соседних наблюдений. "
        + DELTA_NOTE,
        ["По известным", "За день", "С начала", "Активы", "Долг"],
        "Дата",
    )
    stat(
        14,
        (18, 43, 6, 4),
        "Пробелы за период",
        GAPS,
        "Неполные дни включают дни без данных. Дни расчёта учитывают только полные наборы счетов.",
    )
    panel(
        15,
        (18, 47, 6, 6),
        "Границы оценки",
        "text",
        {},
        options={"mode": "markdown", "content": LIMITS},
    )
    table(
        16,
        (0, 53, 10, 9),
        "Доходы · все категории",
        INCOME,
        "Внешние доходы без возвратов и переводов себе.",
        ["Сумма"],
        "Сумма",
        "Доля",
    )
    table(
        17,
        (10, 53, 14, 9),
        "Остальные направления · вне рейтинга",
        OTHER,
        "Платежи без подтверждённого псевдонима человека, включая неизвестные направления.",
        ["От меня", "Мне"],
    )
    table(
        18,
        (0, 62, 14, 7),
        "Подтвердить совпадения · вне рейтинга",
        CANDIDATES,
        "Показаны все группы, пересекающие период, и число строк за весь срок группы. "
        "Q — номер вопроса в очереди на дату снимка без фильтров. Сверяйте даты. "
        "Подсказка касается только указанных строк, а не всей группы. "
        "Неподтверждённые совпадения не меняют рейтинг и суммы.",
    )
    table(
        19,
        (14, 62, 10, 7),
        "Свежесть · весь журнал",
        """
        SELECT to_char(as_of, 'DD.MM.YYYY') AS "Данные на",
               (now() AT TIME ZONE 'Europe/Moscow')::date - as_of AS "Дней с даты данных",
               to_char(refreshed_at AT TIME ZONE 'Europe/Moscow', 'DD.MM.YYYY HH24:MI') AS "Загружено · МСК",
               entries AS "Строк", snapshots AS "Снимков"
        FROM finance.status
        """,
        "Даты по Москве. Обновление проекции не гарантирует наличия свежих выписок.",
    )

    line(
        20,
        (0, 69, 15, 9),
        "Счета с данными каждый день",
        FIXED,
        {"Постоянный состав": d.BLUE},
        "Только счета с известным остатком за каждый выбранный день, включая оценки. Переводы за пределы выборки меняют её сумму. Это не доход.",
    )
    table(
        21,
        (15, 69, 9, 9),
        "Состав выборки",
        FIXED_LIST,
        "Без технических счетов и денег в пути.",
    )
    table(
        22,
        (0, 78, 24, 6),
        "Разрывы · свои переводы",
        BREAK_LIST,
        "Разрыв означает неполную историю. Неизвестный остаток не приравнивается к нулю.",
    )
    line(
        23,
        (0, 84, 14, 10),
        "Сплит · основной долг",
        SPLIT_LINE,
        {"Основной долг": d.ORANGE},
        "На конец каждого дня. Из капитала вычтен основной долг. Начисленные проценты известны только на даты справок и показаны отдельно.",
    )
    table(
        24,
        (14, 84, 10, 10),
        "Сплит · справки на утро",
        SPLIT_CERTIFICATES,
        "Остатки до операций этого дня. Начисленные проценты между справками неизвестны.",
        ["Основной долг", "Начислено", "С процентами"],
        "Дата",
    )
    table(
        25,
        (0, 94, 24, 10),
        "Сплит · остатки по дням",
        SPLIT_HISTORY,
        "Уменьшение долга показано со знаком минус. Уплаченные проценты отделены от погашения основного долга. Прочерк означает отсутствие данных.",
        ["На начало", "Изменение", "На конец", "Уплачено процентов"],
        "Дата",
    )
    bottom = d.monthly.add(d, dash, 13, (26, 27, 28), mobile=mobile)
    for item in dash["panels"]:
        if item["id"] < 26 and item["gridPos"]["y"] >= 13:
            item["gridPos"]["y"] += bottom - 13
    dash["panels"].sort(key=lambda p: (p["gridPos"]["y"], p["gridPos"]["x"]))
    if mobile:
        titles = {
            5: "Капитал · известные счета",
            8: "Все контрагенты",
            9: "Топ-5 расходов и остальные",
            17: "Другие направления",
            18: "Возможные совпадения",
        }
        for item in dash["panels"]:
            if item["title"].startswith("Активы и долг"):
                item["title"] = "Активы и долг"
            item["title"] = titles.get(item["id"], item["title"])
        by_id = {p["id"]: p for p in dash["panels"]}
        dash["panels"] = []
        y = 0
        for key in [
            1,
            5,
            91,
            92,
            93,
            94,
            95,
            26,
            27,
            28,
            81,
            82,
            83,
            22,
            23,
            24,
            25,
            20,
            21,
            2,
            7,
            8,
            3,
            4,
            6,
            9,
            10,
            11,
            12,
            13,
            14,
            15,
            16,
            17,
            18,
            19,
        ]:
            item = by_id[key]
            h = item["gridPos"]["h"]
            item["gridPos"] = {"x": 0, "y": y, "w": 24, "h": h}
            dash["panels"].append(item)
            y += h
    return dash


def build(org_id=1):
    if type(org_id) is not int or org_id < 1:
        raise ValueError("Expected a positive Grafana organization ID")
    return [_board(org_id, False), _board(org_id, True)]

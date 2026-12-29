"""Private Grafana classic dashboard models over the redacted RUB projection."""

from textwrap import dedent

DATA = {"type": "grafana-postgresql-datasource", "uid": "notes-finance-ro"}
YEAR = "notes-finance-year"
GRAPH = "notes-finance-graph"
RUB = "currencyRUB"
GREEN, RED, BLUE, ORANGE = "#26A69A", "#E76F63", "#5794F2", "#FFB357"
START = "(to_timestamp(${__from} / 1000.0) AT TIME ZONE 'Europe/Moscow')::date"
END = "(to_timestamp(${__to} / 1000.0) AT TIME ZONE 'Europe/Moscow')::date"
# A day in the projection is a whole Moscow calendar day, including both endpoints.
PERIOD = f"day BETWEEN {START} AND {END}"
BANK = "('Все' IN (${bank:sqlstring}) OR bank IN (${bank:sqlstring}))"
SCOPE = (
    BANK + " AND ('Все' IN (${account:sqlstring}) OR account IN (${account:sqlstring}))"
)
LATEST = f"SELECT max(day) FROM finance.balances WHERE {PERIOD}"
KNOWN = "coverage IN ('verified','snapshot','estimated') AND amount IS NOT NULL"

BREAKS = """SELECT DISTINCT day FROM finance.flows
 WHERE kind='own' AND category IN ('Возврат вклада без выписки','Свой перевод без встречной стороны')"""
PRIOR_GAP = """EXISTS (SELECT 1 FROM finance.deposit_gaps g
 WHERE g.contract_day <= day AND day < g.returned_day)"""
DAILY = f"""
    WITH raw AS (
        SELECT day, count(*) AS total, {PRIOR_GAP} AS prior_gap,
               array_agg(account ORDER BY account) FILTER (WHERE {KNOWN}) AS members,
               count(*) FILTER (WHERE {KNOWN}) AS known,
               sum(amount) FILTER (WHERE {KNOWN}) / 100.0 AS subtotal,
               bool_and(coverage = 'verified') AS verified,
               bool_or(coverage = 'estimated') AS estimated
        FROM finance.balances
        WHERE {PERIOD} AND {SCOPE} AND coverage <> 'closed'
        GROUP BY day
    ), daily AS (
        SELECT *, day IN ({BREAKS}) OR
          coalesce(members <> lag(members) OVER (ORDER BY day),false) AS changed
        FROM raw
    )
"""
CAPITAL = (
    DAILY
    + """
    SELECT day::timestamp AT TIME ZONE 'Europe/Moscow' AS "time",
           CASE WHEN NOT changed AND known = total AND NOT prior_gap AND verified THEN subtotal END AS "Сверено",
           CASE WHEN NOT changed AND known = total AND NOT prior_gap AND NOT verified AND NOT estimated
                THEN subtotal END AS "Со снимками",
           CASE WHEN NOT changed AND known = total AND NOT prior_gap AND estimated THEN subtotal END AS "Оценка",
           CASE WHEN NOT changed AND (known < total OR prior_gap) THEN subtotal END AS "Частичная сумма",
           CASE WHEN changed THEN subtotal END AS "Смена покрытия"
    FROM daily ORDER BY day
"""
)
COVERAGE = (
    DAILY
    + """
    SELECT day::timestamp AT TIME ZONE 'Europe/Moscow' AS "time",
           known AS "С остатком", total - known AS "Без остатка"
    FROM daily ORDER BY day
"""
)
LAST_BALANCES = f"""
    FROM finance.balances
    WHERE day = ({LATEST}) AND {SCOPE} AND coverage <> 'closed'
"""
STATUS = """
    SELECT to_char(as_of, 'DD.MM.YYYY') AS "Данные на",
           to_char(refreshed_at AT TIME ZONE 'Europe/Moscow', 'DD.MM.YYYY HH24:MI') AS "Загружено · МСК",
           entries AS "Строк", pairs AS "Пар", groups AS "Групп", snapshots AS "Снимков"
    FROM finance.status
"""
PERIOD_FLOWS = f"FROM finance.flows WHERE {PERIOD} AND {BANK}"
NET = "CASE WHEN kind IN ('income','refund') THEN amount WHEN kind IN ('expense','fee') THEN -amount END"
MONTHLY = f"""
    SELECT to_char(day, 'YYYY-MM') AS "Месяц",
           sum(amount) FILTER (WHERE kind = 'income') / 100.0 AS "Доходы",
           sum(amount) FILTER (WHERE kind = 'expense') / 100.0 AS "Расходы",
           sum(amount) FILTER (WHERE kind = 'fee') / 100.0 AS "Комиссии",
           sum(amount) FILTER (WHERE kind = 'refund') / 100.0 AS "Возвраты"
    {PERIOD_FLOWS}
    GROUP BY 1 ORDER BY 1
"""
MONTHLY_TABLE = f"""
    SELECT to_char(day, 'YYYY-MM') AS "Месяц",
           sum({NET}) / 100.0 AS "Чистый поток",
           sum(amount) FILTER (WHERE kind = 'own') / 100.0 AS "Себе",
           sum(amount) FILTER (WHERE kind = 'uncertain') / 100.0 AS "Уточнить",
           sum(n) FILTER (WHERE kind = 'uncertain') AS "Строк"
    {PERIOD_FLOWS}
    GROUP BY 1 ORDER BY 1 DESC
"""
PRODUCTS = f"""
    SELECT bank AS "Банк", account AS "Счёт", product AS "Продукт",
           CASE WHEN {KNOWN} THEN amount / 100.0 END AS "Остаток",
           CASE WHEN {KNOWN} AND amount > 0 THEN interest / 100.0 END AS "В том числе проценты",
           CASE coverage WHEN 'verified' THEN 'Сверено' WHEN 'estimated' THEN 'Оценка'
                         WHEN 'snapshot' THEN 'Снимок' ELSE 'Нет данных' END AS "Основание",
           to_char(as_of, 'DD.MM.YYYY') AS "На дату"
    {LAST_BALANCES}
    ORDER BY bank, account
"""
DEBTS = f"""
    SELECT bank AS "Банк", account AS "Счёт",
           CASE WHEN {KNOWN} THEN greatest(-amount,0) / 100.0 END AS "Долг",
           principal / 100.0 AS "Основной долг", interest / 100.0 AS "Проценты"
    {LAST_BALANCES} AND (amount < 0 OR product = 'Кредитка')
    ORDER BY bank, account
"""
GAPS = f"""
    WITH gaps AS (
        SELECT bank, account, day, coverage,
               day - (row_number() OVER (PARTITION BY bank, account, coverage ORDER BY day))::int AS segment
        FROM finance.balances
        WHERE {PERIOD} AND {SCOPE} AND coverage IN ('missing','estimated')
    )
    SELECT bank AS "Банк", account AS "Счёт",
           CASE coverage WHEN 'missing' THEN 'Нет остатка' ELSE 'Оценка' END AS "Основание",
           to_char(min(day),'DD.MM.YYYY') AS "С", to_char(max(day),'DD.MM.YYYY') AS "По",
           count(*) AS "Дней"
    FROM gaps GROUP BY bank, account, coverage, segment
    ORDER BY max(day) DESC, bank, account
"""
INTERVALS = f"""
    SELECT bank AS "Банк", account AS "Счёт",
           CASE state WHEN 'verified' THEN 'Сверено' WHEN 'estimated' THEN 'Оценка'
                      WHEN 'snapshot' THEN 'Снимок' WHEN 'missing' THEN 'Нет остатка'
                      WHEN 'closed' THEN 'Вне срока действия' ELSE state END AS "Статус",
           to_char(start_day,'DD.MM.YYYY') AS "С", to_char(end_day,'DD.MM.YYYY') AS "По",
           n AS "Строк"
    FROM finance.coverage
    WHERE start_day <= {END} AND end_day >= {START} AND {SCOPE}
    ORDER BY end_day DESC, bank, account
"""
BROKER = f"""
    SELECT to_char(as_of, 'DD.MM.YYYY') AS "На дату", currency AS "Валюта",
           balance / 100.0 AS "Остаток", available / 100.0 AS "Доступно",
           to_char(history_from, 'DD.MM.YYYY') AS "История с",
           to_char(history_through, 'DD.MM.YYYY') AS "По"
    FROM finance.broker
    WHERE as_of BETWEEN {START} AND {END}
    ORDER BY as_of DESC, currency
"""
QUALITY = f"""
    SELECT state AS "Разметка", sum(n) AS "Строк",
           100.0 * sum(n) / nullif(sum(sum(n)) OVER (), 0) AS "Доля, %"
    FROM finance.quality WHERE {PERIOD}
    GROUP BY state ORDER BY 2 DESC, state
"""


def _categories(kinds):
    return f"""
        SELECT coalesce(nullif(category,''),'Без категории') AS "Категория",
               sum(amount) / 100.0 AS "Сумма", sum(n) AS "Операций"
        {PERIOD_FLOWS} AND kind IN ({kinds})
        GROUP BY 1 ORDER BY 2 DESC, 1
    """


def _variable(name, label):
    sql = f"SELECT DISTINCT {name} FROM finance.balances ORDER BY 1"
    return {
        "name": name,
        "label": label,
        "type": "query",
        "datasource": DATA.copy(),
        "query": sql,
        "definition": sql,
        "refresh": 1,
        "multi": True,
        "includeAll": True,
        "current": {"text": ["All"], "value": ["$__all"]},
        "options": [],
    }


def _model(uid, title, other, other_title, org_id):
    return {
        "uid": uid,
        "title": title,
        "schemaVersion": 41,
        "editable": False,
        "tags": ["Notes", "Финансы"],
        "timezone": "Europe/Moscow",
        "time": {"from": "1970-01-01T00:00:00.000Z", "to": "now"},
        "refresh": "",
        "links": [
            {
                "type": "link",
                "title": other_title,
                "icon": "dashboard",
                "url": f"/d/{other}?orgId={org_id}&from=${{__from}}&to=${{__to}}",
                "keepTime": False,
                "includeVars": False,
                "targetBlank": False,
            }
        ],
        "panels": [],
        "templating": {"list": []},
    }


def _override(name, **values):
    return {
        "matcher": {"id": "byName", "options": name},
        "properties": [{"id": key, "value": value} for key, value in values.items()],
    }


def _panel(
    dash,
    pos,
    title,
    kind,
    sql,
    description="",
    *,
    money=(),
    colors=None,
    options=None,
    defaults=None,
):
    x, y, w, h = pos
    fields = {"noValue": "—", **(defaults or {})}
    overrides = [_override(name, unit=RUB, decimals=2) for name in money]
    for name, color in (colors or {}).items():
        overrides.append(_override(name, color={"mode": "fixed", "fixedColor": color}))
    queries = sql if isinstance(sql, dict) else {"A": sql}
    panel = {
        "id": len(dash["panels"]) + 1,
        "title": title,
        "type": kind,
        "description": description,
        "gridPos": {"x": x, "y": y, "w": w, "h": h},
        "datasource": DATA.copy(),
        "fieldConfig": {"defaults": fields, "overrides": overrides},
        "options": options or {},
        "targets": [
            {
                "refId": ref,
                "datasource": DATA.copy(),
                "editorMode": "code",
                "rawQuery": True,
                "format": "time_series" if kind == "timeseries" else "table",
                "rawSql": dedent(query).strip(),
            }
            for ref, query in queries.items()
        ],
    }
    dash["panels"].append(panel)


def _stat(dash, x, y, title, sql, color, description):
    _panel(
        dash,
        (x, y, 6, 4),
        title,
        "stat",
        sql,
        description,
        defaults={
            "unit": RUB,
            "decimals": 2,
            "color": {"mode": "fixed", "fixedColor": color},
        },
        options={
            "colorMode": "value",
            "graphMode": "none",
            "textMode": "value",
            "reduceOptions": {"calcs": ["last"], "fields": "", "values": False},
        },
    )


def _header(dash, note):
    _panel(
        dash,
        (0, 0, 12, 3),
        "Как читать",
        "text",
        {},
        options={"mode": "markdown", "content": note},
    )
    _panel(dash, (12, 0, 12, 3), "Вся база · дата снимка и объём", "table", STATUS)


def _annual(org_id):
    dash = _model(YEAR, "Личные финансы", GRAPH, "Движение денег →", org_id)
    dash["templating"]["list"] = [
        _variable("bank", "Банк"),
        _variable("account", "Счёт · остатки"),
    ]
    _header(
        dash,
        "**Рубли · дни по Москве.** Остатки на последний день с данными в периоде. "
        "Счёт фильтрует остатки и покрытие. Банк также фильтрует потоки. "
        "Прочерк означает отсутствие данных.",
    )
    _stat(
        dash,
        0,
        3,
        "Сверенный капитал",
        DAILY
        + f"""
        SELECT CASE WHEN known = total AND NOT prior_gap AND verified THEN subtotal END AS "Капитал"
        FROM daily WHERE day = ({LATEST})
    """,
        GREEN,
        "Только при непрерывной сверке всех выбранных активных счетов на эту дату.",
    )
    for x, title, expr, color, hint in (
        (
            6,
            "Известные остатки",
            "amount",
            BLUE,
            "Включает снимки и оценки. При пропусках сумма неполная.",
        ),
        (
            12,
            "Сбережения",
            "CASE WHEN product IN ('Накопительный','Вклад') THEN amount END",
            GREEN,
            "Известные остатки накопительных счетов и вкладов. Уже входят в общую сумму.",
        ),
        (
            18,
            "Долги",
            "CASE WHEN amount < 0 THEN -amount END",
            RED,
            "Известные отрицательные остатки, показанные положительным числом. В капитале уже вычтены.",
        ),
    ):
        _stat(
            dash,
            x,
            3,
            title,
            f'SELECT sum({expr}) / 100.0 AS "Сумма" {LAST_BALANCES} AND {KNOWN}',
            color,
            hint,
        )
    _panel(
        dash,
        (0, 7, 16, 9),
        "Капитал и доступные остатки",
        "timeseries",
        CAPITAL,
        "Семейные накопления учтены с дат переводов, ИИС — по чистым взносам без переоценки. "
        "Частичная сумма исключает неизвестные счета. Красные точки отмечают смену покрытия или разрыв.",
        defaults={
            "unit": RUB,
            "decimals": 2,
            "custom": {
                "drawStyle": "line",
                "showPoints": "always",
                "pointSize": 3,
                "spanNulls": False,
                "lineWidth": 2,
                "fillOpacity": 5,
            },
        },
        colors={
            "Сверено": GREEN,
            "Со снимками": BLUE,
            "Оценка": ORANGE,
            "Частичная сумма": "#A18CD1",
            "Смена покрытия": RED,
        },
        options={
            "tooltip": {"mode": "multi"},
            "legend": {"showLegend": True, "placement": "bottom"},
        },
    )
    _panel(
        dash,
        (16, 7, 8, 9),
        "Сколько счетов учтено",
        "timeseries",
        COVERAGE,
        "Закрытые счета исключены. В числе известных могут быть оценки.",
        defaults={
            "decimals": 0,
            "min": 0,
            "custom": {
                "lineInterpolation": "stepAfter",
                "stacking": {"mode": "normal", "group": "A"},
                "fillOpacity": 35,
                "spanNulls": False,
            },
        },
        colors={"С остатком": BLUE, "Без остатка": ORANGE},
        options={
            "tooltip": {"mode": "multi"},
            "legend": {"showLegend": True, "calcs": ["last"]},
        },
    )
    _panel(
        dash,
        (0, 16, 14, 8),
        "Остатки по счетам",
        "table",
        PRODUCTS,
        "Проценты на положительный остаток уже включены в сумму счёта. Прочерк означает отсутствие разбивки.",
        money=["Остаток", "В том числе проценты"],
    )
    _panel(
        dash,
        (14, 16, 10, 8),
        "Состав долга",
        "table",
        DEBTS,
        "Основной долг и проценты входят в долг. Разбивка доступна не для всех счетов.",
        money=["Долг", "Основной долг", "Проценты"],
    )
    for x, title, expr, color, hint in (
        (
            0,
            "Внешние доходы",
            "CASE WHEN kind='income' THEN amount END",
            GREEN,
            "Без возвратов.",
        ),
        (
            6,
            "Чистые расходы",
            "CASE WHEN kind IN ('expense','fee') THEN amount WHEN kind='refund' THEN -amount END",
            RED,
            "Расходы с комиссиями за вычетом возвратов. Возвраты учитываются в день возврата.",
        ),
        (
            12,
            "Чистый внешний поток",
            NET,
            BLUE,
            "Доходы и возвраты за вычетом расходов и комиссий.",
        ),
        (
            18,
            "Между своими счетами",
            "CASE WHEN kind='own' THEN amount END",
            ORANGE,
            "Подтверждённая пара показана один раз на дату списания. Внешний поток её не включает.",
        ),
    ):
        _stat(
            dash,
            x,
            24,
            title,
            f'SELECT sum({expr}) / 100.0 AS "Сумма" {PERIOD_FLOWS}',
            color,
            hint,
        )
    _panel(
        dash,
        (0, 28, 14, 9),
        "Внешние операции по месяцам",
        "barchart",
        MONTHLY,
        "Расходы здесь без комиссий и возвратов. Первый и последний месяцы могут быть неполными.",
        colors={"Доходы": GREEN, "Расходы": RED, "Комиссии": ORANGE, "Возвраты": BLUE},
        defaults={"unit": RUB, "decimals": 2},
        options={
            "orientation": "vertical",
            "stacking": "none",
            "xField": "Месяц",
            "tooltip": {"mode": "multi"},
            "legend": {"showLegend": True},
        },
    )
    _panel(
        dash,
        (14, 28, 10, 9),
        "Поток, переводы и неразмеченные суммы",
        "table",
        MONTHLY_TABLE,
        "В колонке «Уточнить» оборот без достоверной классификации. Он не меняет чистый поток.",
        money=["Чистый поток", "Себе", "Уточнить"],
    )
    for x, title, kind in (
        (0, "Источники доходов", "income"),
        (12, "Расходы без комиссий", "expense"),
        (24, "Комиссии", "fee"),
        (36, "Возвраты", "refund"),
    ):
        _panel(
            dash,
            (x % 24, 37 + (x // 24) * 7, 12, 7),
            title + " по категориям",
            "table",
            _categories(f"'{kind}'"),
            money=["Сумма"],
        )
    _panel(
        dash,
        (0, 51, 10, 8),
        "Разметка · все банки за период",
        "table",
        QUALITY,
        "Каждая исходная строка учитывается один раз. У парного перевода две строки.",
    )
    _panel(
        dash,
        (10, 51, 14, 8),
        "Периоды с оценкой или без остатка",
        "table",
        GAPS,
        "Последовательные дни одного статуса объединены. Периоды ограничены выбранными датами.",
    )
    _panel(
        dash,
        (0, 59, 24, 8),
        "Покрытие источниками",
        "table",
        INTERVALS,
        "Показаны целиком все интервалы, пересекающие выбранный период. Число строк за весь интервал.",
    )
    _panel(
        dash,
        (0, 67, 24, 6),
        "Брокер · обычный счёт, только деньги, вне капитала · оценка бумаг неизвестна",
        "table",
        BROKER,
        "Снимки за выбранный период в исходных валютах. Фильтры банка и счёта не применяются.",
        defaults={"decimals": 2},
    )
    _panel(
        dash,
        (0, 73, 24, 8),
        "Брокер · отчёты по счетам",
        "table",
        f"""SELECT product AS "Счёт", period_start::text AS "С", period_end::text AS "По",
        cash_rows AS "Денежные операции", trades AS "Сделки", positions AS "Строки позиций"
        FROM finance.broker_reports WHERE period_end >= {START} AND period_start <= {END}
        ORDER BY period_end DESC, product""",
        "Количество строк за весь отчётный период, пересекающий выбранные даты. Позиции из разных отчётов могут повторяться.",
    )
    _panel(
        dash,
        (0, 81, 24, 10),
        "Брокер · движение денег",
        "table",
        f"""SELECT day::text AS "Дата", product AS "Счёт", currency AS "Валюта",
        kind AS "Операция", amount/100.0 AS "Сумма", n AS "Строк"
        FROM finance.broker_cash WHERE day BETWEEN {START} AND {END}
        ORDER BY day DESC, product, currency, kind""",
        "В валюте счёта по дате операции. Если она неизвестна, указана дата исполнения. В капитал входят только чистые взносы на ИИС. Покупки бумаг, комиссии и расчёты по сделкам повторно не учитываются.",
        defaults={"decimals": 2},
    )
    _panel(
        dash,
        (0, 91, 24, 12),
        "Т-Банк · контрольные значения и расчёт",
        "table",
        f"""SELECT day::text AS "Дата", product AS "Продукт", observed/100.0 AS "Остаток на экране",
        grace/100.0 AS "Льготный платёж", estimate/100.0 AS "Расчёт на конец дня"
        FROM finance.bank_history WHERE day BETWEEN {START} AND {END}
        ORDER BY day DESC, product""",
        "В рублях. Долг показан положительным числом. Льготный платёж относится к расчётному периоду. Оценки по датам операций показаны отдельно от капитала. Пропуски не заполняются.",
        defaults={"decimals": 2},
    )
    return dash


def _edges(own):
    predicate = "kind = 'own'" if own else "kind IN ('external','unknown','financing')"
    return f"""
        SELECT src, dst, kind, sum(amount) / 100.0 AS rub, sum(n) AS operations
        FROM finance.edges
        WHERE {PERIOD} AND {predicate}
        GROUP BY src, dst, kind
    """


def _graph_queries(own):
    # Both graph frames use the same deterministic selection. Keep the table complete.
    edges = _edges(own)
    shown = "SELECT * FROM activity"
    if not own:
        shown = """
            SELECT * FROM activity
            WHERE kind = 'unknown' OR (CASE WHEN src = 'Я' THEN dst ELSE src END) IN (
                SELECT CASE WHEN src = 'Я' THEN dst ELSE src END AS party
                FROM activity WHERE kind IN ('external','financing')
                GROUP BY 1 ORDER BY sum(rub) DESC, 1 LIMIT 15
            )
        """
    base = f"WITH activity AS ({edges}), shown AS ({shown})"
    nodes = (
        base
        + f"""
        , endpoints AS (
            SELECT src AS label, kind, rub, operations FROM shown
            UNION ALL
            SELECT dst, kind, rub, operations FROM shown
        )
        SELECT label AS id, label AS title, sum(rub) AS mainstat, sum(operations) AS secondarystat,
               CASE WHEN label = 'Я' THEN 'Мои счета'
                    WHEN bool_and(kind = 'own') THEN 'Свой счёт'
                    WHEN bool_or(kind = 'unknown') THEN 'Уточнить'
                    ELSE 'Внешний' END AS subtitle,
               CASE WHEN label = 'Я' THEN '{BLUE}' WHEN bool_or(kind = 'unknown') THEN '{ORANGE}'
                    WHEN bool_and(kind = 'own') THEN '#A18CD1' ELSE '{GREEN}' END AS color
        FROM endpoints GROUP BY label ORDER BY label
    """
    )
    links = (
        base
        + f"""
        SELECT 'edge-' || row_number() OVER (ORDER BY src, dst, kind) AS id,
               src AS source, dst AS target, rub AS mainstat, operations AS secondarystat,
               CASE WHEN kind = 'unknown' THEN '{ORANGE}' WHEN kind = 'own' THEN '#A18CD1'
                    WHEN src = 'Я' THEN '{RED}' ELSE '{GREEN}' END AS color,
               1 + 6 * sqrt(rub / nullif(max(rub) OVER (), 0)) AS thickness
        FROM shown ORDER BY src, dst, kind
    """
    )
    return {"nodes": nodes, "edges": links}


def _movements(org_id):
    dash = _model(GRAPH, "Движение денег", YEAR, "← Личные финансы", org_id)
    _header(
        dash,
        "**Стрелка идёт от отправителя к получателю.** Толщина показывает сумму. "
        "На узлах оборот по видимым связям. Все банки за выбранные дни по Москве.",
    )
    for own, y, title, description in (
        (
            False,
            3,
            "Внешние переводы · 15 крупнейших контрагентов и неизвестные",
            "Зелёные стрелки ведут к вам, красные от вас, оранжевые требуют уточнения. "
            "Псевдонимы есть только у подтверждённых получателей и отправителей. Финансирование показано отдельно в таблице и не входит в доходы и расходы.",
        ),
        (
            True,
            24,
            "Между своими счетами",
            "Подтверждённые переводы учитываются на дату списания. Суммы в рублях. "
            "У группового узла видны обе стороны перевода. Их нельзя складывать.",
        ),
    ):
        units = {"mainStatUnit": RUB, "secondaryStatUnit": "suffix: оп."}
        _panel(
            dash,
            (0, y, 24, 13),
            title,
            "nodeGraph",
            _graph_queries(own),
            description,
            options={
                "nodes": units.copy(),
                "edges": units.copy(),
                "layoutAlgorithm": "layered",
                "zoomMode": "cooperative",
            },
        )
        sql = f"""
            SELECT src AS "Откуда", dst AS "Куда", rub AS "Сумма", operations AS "Операций",
                   CASE kind WHEN 'unknown' THEN 'Уточнить' WHEN 'own' THEN 'Свой' WHEN 'financing' THEN 'Финансирование'
                             ELSE 'Внешний' END AS "Тип"
            FROM ({_edges(own)}) AS grouped
            ORDER BY rub DESC, src, dst, kind
        """
        _panel(
            dash,
            (0, y + 13, 24, 8),
            "Все направления · " + ("свои счета" if own else "внешние и неизвестные"),
            "table",
            sql,
            "Оба направления между одной парой узлов показаны отдельно.",
            money=["Сумма"],
        )
    return dash


def build(org_id=1):
    """Return fresh dashboard models, ready for the Grafana dashboards API."""
    if type(org_id) is not int or org_id < 1:
        raise ValueError("Expected a positive Grafana organization ID")
    return [_annual(org_id), _movements(org_id)]


def all_boards(org_id):
    """Keep both detailed dashboards available alongside the overview."""
    import overview

    detailed = build(org_id)
    summaries = overview.build(org_id)
    for board in detailed:
        for summary, label in zip(summaries, ["Обзор", "Для телефона"]):
            board["links"].append(
                {
                    **board["links"][0],
                    "title": label,
                    "url": f"/d/{summary['uid']}?orgId={org_id}&from=${{__from}}&to=${{__to}}",
                }
            )
    return detailed + summaries

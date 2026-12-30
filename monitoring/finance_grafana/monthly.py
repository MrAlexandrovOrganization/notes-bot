"""Monthly cash flows for the three private finance layouts."""

from datetime import date
import json
import re
from pathlib import Path

if __package__:
    from . import capital
else:
    import capital


def coverage():
    """Only explicit statement coverage qualifies, never infer it from balances."""
    path = Path(__file__).with_name("flow_coverage.json")
    if not path.exists():
        return ()
    result = []
    for start, end in json.loads(path.read_text(encoding="utf-8")):
        first, last = date.fromisoformat(start), date.fromisoformat(end)
        if last < first:
            raise ValueError("Invalid statement interval")
        result.append((first, last))
    return result


def bank_coverage():
    """Statement windows are independent of daily balance availability."""
    path = Path(__file__).with_name("bank_flow_coverage.json")
    if not path.exists():
        return ()
    result = []
    for bank, start, end in json.loads(path.read_text(encoding="utf-8")):
        first, last = date.fromisoformat(start), date.fromisoformat(end)
        if last < first or not re.fullmatch(r"[а-яА-ЯёЁa-zA-Z0-9 .-]{1,70}", bank):
            raise ValueError("Invalid bank statement interval")
        result.append((bank, first, last))
    return result


# First match wins. Only these static labels are interpolated as SQL.
INCOME = [
    ("Зарплата", "#488CE7", ("Зарплата",)),
    ("Бонусы", "#C27BA0", ("Бонусы",)),
    ("Призы", "#E385B0", ("Приз хакатона",)),
    ("Премии", "#9E83E8", ("Премия", "Премии")),
    ("Проценты", "#29B99D", ("Проценты", "Проценты · личная доля (оценка)")),
    ("Подарки", "#E6AE50", ("Подарки полученные",)),
    ("Прочие доходы", "#76BDD2", ()),
]
PENDING = "Без привязки · вычтено из итога"
EXPENSE = [
    (PENDING, "#A3AEBF", ()),
    ("Жильё", "#547FCD", ("Аренда жилья", "ЖКХ", "Дом и ЖКХ", "Ремонт и мебель")),
    ("Продукты", "#40B394", ("Продукты", "Магазины продуктов")),
    (
        "Кафе и доставка",
        "#E9AD53",
        ("Кафе и рестораны", "Кафе и доставка", "Доставка еды", "Фастфуд", "Пекарни"),
    ),
    (
        "Транспорт",
        "#76BDDD",
        (
            "Такси",
            "Транспорт",
            "Местный транспорт",
            "Общественный транспорт",
            "Платные дороги",
            "Велопрокат",
            "Прокат самокатов",
        ),
    ),
    (
        "Поездки",
        "#A089DA",
        (
            "Ж/д билеты",
            "Авиабилеты",
            "Автобусные билеты",
            "Жильё в поездке",
            "Общие расходы в поездке",
            "Турагентства",
        ),
    ),
    (
        "Покупки",
        "#D779A5",
        (
            "Маркетплейсы",
            "Покупки",
            "Одежда",
            "Одежда и обувь",
            "Гаджеты и техника",
            "Специализированные магазины",
            "Различные товары",
        ),
    ),
    (
        "Подписки",
        "#3FB8AB",
        ("Подписки", "Подписки · ChatGPT", "Подписки · ChatGPT (вероятно)"),
    ),
    ("Подарки", "#E07957", ("Подарки близким",)),
    ("Комиссии", "#B59266", ("Комиссии",)),
    ("Без детализации", "#88929F", ("", "Без категории", "Неизвестно", "Прочее")),
    ("Прочее", "#6F9C98", ()),
]
UNMATCHED = "kind='refund' AND category IN ('Возврат','Возвраты','Покрытие общих расходов','Компенсация общих расходов','Возмещение без чека','Авансовые отчёты')"
AVERAGE = "Среднее за полные месяцы"
UNKNOWN = "Уточнить · оборот"


def statement(d, income, filtered, intervals):
    groups = INCOME if income else EXPENSE
    branches = []
    for label, _, names in groups:
        if names:
            literals = ", ".join(f"'{name}'" for name in names)
            branches.append(
                f"WHEN coalesce(category,'') IN ({literals}) THEN '{label}'"
            )
    fallback = groups[-1][0]
    amounts = (
        "amount" if income else "CASE WHEN kind='refund' THEN -amount ELSE amount END"
    )
    kinds = "'income'" if income else "'expense','fee','refund'"
    total = "Доход без возвратов" if income else "Чистые расходы"
    fields = [
        f"""coalesce(sum(net) FILTER (WHERE bucket='{label}'),0) / 100.0 AS "{label}" """
        for label, _, _ in groups
    ]
    columns = ",\n".join(fields)
    covered = (
        " OR ".join(
            f"(m >= DATE '{start.isoformat()}' AND finish <= DATE '{end.isoformat()}')"
            for start, end in intervals
        )
        or "false"
    )
    avg = f""",
        CASE WHEN complete THEN round(avg(total) FILTER (WHERE complete) OVER (),2) END AS "{AVERAGE}" """
    if filtered:
        # Grafana expands All to the bank list. A selection with no active
        # statements must not produce zero-valued synthetic months.
        choices = (
            " OR ".join(
                f"('{bank}' IN (${{bank:sqlstring}}) AND m>=DATE '{start}' AND finish<=DATE '{end}')"
                for bank, start, end in bank_coverage()
            )
            or "false"
        )
        covered = f"({covered}) AND ('Все' IN (${{bank:sqlstring}}) OR {choices})"
    # Midpoint of the visible part keeps clipped months inside the selected range.
    return f"""
    WITH months AS (
      SELECT m::date AS m, (m + interval '1 month - 1 day')::date AS finish
      FROM generate_series(date_trunc('month',{d.START}::timestamp),
           date_trunc('month',{d.END}::timestamp),interval '1 month') m
    ), calendar AS (
      SELECT m, finish, greatest(m,{d.START}) AS lo, least(finish,{d.END}) AS hi,
             m >= {d.START} AND finish <= {d.END}
             AND finish < (now() AT TIME ZONE 'Europe/Moscow')::date
             AND finish <= (SELECT max(as_of) FROM finance.status)
             AND ({covered}) AS complete
      FROM months
    ), categorized AS (
      SELECT date_trunc('month',day)::date AS month,
        CASE WHEN kind='fee' THEN 'Комиссии'
             WHEN {UNMATCHED} THEN '{PENDING}'
             {" ".join(branches)} ELSE '{fallback}' END AS bucket,
        CASE WHEN kind IN ({kinds}) THEN {amounts} ELSE 0 END AS net,
        CASE WHEN kind='uncertain' THEN amount ELSE 0 END AS unclear
      FROM finance.flows WHERE {d.PERIOD} {"AND " + d.BANK if filtered else ""}
        AND kind IN ('income','refund','expense','fee','uncertain')
    ), totals AS (
      SELECT m, lo, hi, complete, coalesce(sum(net),0) / 100.0 AS total,
             sum(unclear) / 100.0 AS unclear, {columns}
      FROM calendar LEFT JOIN categorized ON month=m
      GROUP BY m,lo,hi,complete
      HAVING count(month)>0 OR complete
    )
    SELECT (lo::timestamp + (hi-lo+1)*interval '12 hours') AT TIME ZONE 'Europe/Moscow' AS "time",
           {", ".join(f'"{name}"' for name, _, _ in groups)},
           total AS "{total}", CASE WHEN NOT complete THEN total END AS "Неполный период",
           unclear AS "{UNKNOWN}"{avg}
    FROM totals ORDER BY m
    """


def add(d, dash, y, ids, *, filtered=False, mobile=False):
    intervals = coverage()
    y = capital.add(
        d,
        dash,
        y,
        filtered,
        mobile,
        statement(d, True, filtered, intervals),
        statement(d, False, filtered, intervals),
    )
    for offset, income in enumerate((True, False)):
        groups = INCOME if income else EXPENSE
        colors = {name: color for name, color, _ in groups}
        title = "Доходы по месяцам" if income else "Расходы по месяцам"
        description = (
            "Точка показывает доход без возвратов. Возвраты и возмещения показаны отдельно ниже."
            if income
            else "Точка показывает расходы с комиссиями за вычетом возвратов. Возврат уменьшает свою категорию в день поступления. "
            "Возмещения без привязки к расходу вынесены отдельно. Они вычтены один раз только из общего итога и показаны в подсказке со знаком минус. "
            "Пунктир показывает среднее за целые месяцы выписок в выбранном периоде."
        )
        height = (12 if mobile else 11) + offset * 2
        d._panel(
            dash,
            (0, y, 24, height),
            title,
            "timeseries",
            statement(d, income, filtered, intervals),
            description
            + " Полные месяцы по основным выпискам. Внешние счета могут быть неполны. Пунктир — среднее за полные месяцы. Оранжевые точки отмечают границу выбора, текущий месяц или месяц без полного периода выписок. "
            "Они не зависят от заполнения категорий или сверки переводов. "
            "Оборот на уточнении виден в подсказке и исключён из итогов. Переводы себе исключены.",
            colors=colors,
            defaults={
                "unit": d.RUB,
                "decimals": 2,
                "custom": {
                    "drawStyle": "bars",
                    "barAlignment": 0,
                    "barWidthFactor": 0.76,
                    "stacking": {"mode": "normal", "group": "A"},
                    "lineWidth": 0,
                    "fillOpacity": 94,
                    "showPoints": "never",
                    "spanNulls": False,
                    "axisSoftMin": 0,
                },
            },
            options={
                "legend": {
                    "displayMode": "list",
                    "placement": "bottom",
                    "showLegend": True,
                    "calcs": [],
                },
                "tooltip": {"mode": "multi", "sort": "none", "hideZeros": True},
            },
        )
        panel = dash["panels"][-1]
        panel["id"] = ids[offset]
        override = panel["fieldConfig"]["overrides"].append
        for label, color, size in [
            ("Доход без возвратов" if income else "Чистые расходы", "#61D6BD", 5),
            ("Неполный период", "#FF9830", 6),
        ]:
            override(
                d._override(
                    label,
                    **{
                        "custom.drawStyle": "line",
                        "custom.lineWidth": 0,
                        "custom.fillOpacity": 0,
                        "custom.stacking": {"mode": "none", "group": "B"},
                        "custom.showPoints": "always",
                        "custom.pointSize": size,
                        "color": {"mode": "fixed", "fixedColor": color},
                    },
                )
            )
        override(
            d._override(
                UNKNOWN,
                **{"custom.hideFrom": {"viz": True, "legend": True, "tooltip": False}},
            )
        )
        if not income:
            override(
                d._override(
                    PENDING,
                    **{
                        "custom.hideFrom": {
                            "viz": True,
                            "legend": True,
                            "tooltip": False,
                        }
                    },
                )
            )
        override(
            d._override(
                AVERAGE,
                **{
                    "custom.drawStyle": "line",
                    "custom.lineWidth": 2,
                    "custom.fillOpacity": 0,
                    "custom.stacking": {"mode": "none", "group": "C"},
                    "custom.showPoints": "always",
                    "custom.pointSize": 4,
                    "custom.lineStyle": {"fill": "dash", "dash": [6, 4]},
                    "color": {"mode": "fixed", "fixedColor": "text"},
                },
            )
        )
        y += height
    height = 7 if mobile else 4
    d._panel(
        dash,
        (0, y, 24, height),
        "Что требует уточнения",
        "stat",
        quality(d, filtered),
        "Слева — число строк расходов без детализации и их доля в сумме расходов до возвратов, включая комиссии. "
        "Справа — число и оборот неразмеченных операций. Они не входят в доходы и расходы. "
        "Это отдельные показатели от наличия выписок и сверки остатков.",
        defaults={"decimals": 0, "color": {"mode": "fixed", "fixedColor": d.ORANGE}},
        options={
            "reduceOptions": {"values": False, "calcs": ["last"], "fields": ""},
            "orientation": "auto",
            "textMode": "value_and_name",
            "wideLayout": False,
            "justifyMode": "center",
            "colorMode": "value",
            "graphMode": "none",
        },
    )
    panel = dash["panels"][-1]
    panel["id"] = ids[2]
    panel["fieldConfig"]["overrides"].extend(
        [
            d._override("Доля трат", unit="percent", decimals=1),
            d._override("Их оборот", unit=d.RUB, decimals=2),
        ]
    )
    y += height
    for panel_id, title, sql, note in sorted(details(d, filtered)):
        d._panel(
            dash,
            (0, y, 24, 10),
            title,
            "table",
            sql,
            note,
            money=("Сумма",),
            defaults={"custom": {"filterable": True}},
            options={"sortBy": [], "showHeader": True, "footer": {"show": False}},
        )
        dash["panels"][-1]["id"] = panel_id
        y += 10
    return y


def quality(d, filtered):
    return f"""
      WITH items AS (
        SELECT n,amount,kind,kind='expense' AND
          coalesce(category,'') IN ('','Без категории','Неизвестно','Прочее') AS vague
        FROM finance.flows WHERE {d.PERIOD} {"AND " + d.BANK if filtered else ""}
      )
      SELECT coalesce(sum(n) FILTER (WHERE vague),0) AS "Без детализации",
        100.0 * coalesce(sum(amount) FILTER (WHERE vague),0)
          / nullif(sum(amount) FILTER (WHERE kind IN ('expense','fee')),0) AS "Доля трат",
        coalesce(sum(n) FILTER (WHERE kind='uncertain'),0) AS "Не разобрано",
        coalesce(sum(amount) FILTER (WHERE kind='uncertain'),0)/100.0 AS "Их оборот"
      FROM items
    """


def details(d, filtered):
    period = d.PERIOD + (" AND " + d.BANK if filtered else "")
    reason = f"""CASE WHEN {UNMATCHED} THEN 'Без привязки · уточнить'
      WHEN category LIKE 'Подписки%' THEN 'Возмещение работодателем'
      WHEN category IN ('Подарки близким','Кафе и рестораны','Аренда жилья','Авиабилеты','Такси') THEN 'Возмещение общего счёта'
      WHEN category='Возврат покупки' THEN 'Возврат покупки'
      ELSE 'Возврат по категории' END"""
    return [
        (
            83,
            "Свой капитал и расчёты · все счета",
            f"""
            SELECT day::text AS "Дата",src AS "Откуда",dst AS "Куда",
              CASE WHEN kind='own' THEN 'Собственные средства'
                   WHEN dst='Я' THEN 'Поступление по расчётам'
                   ELSE 'Выплата по расчётам' END AS "Вид",
              amount/100.0 AS "Сумма",n AS "Строк"
            FROM finance.edges WHERE {d.PERIOD} AND kind IN ('own','financing')
            ORDER BY day DESC,amount DESC""",
            "Переводы себе, возврат капитала, расчёты по долгам и чужим покупкам. Не входят в личный доход или расход. Фильтр банка здесь не применяется.",
        ),
        (
            81,
            "Возвраты и возмещения по месяцам",
            f"""
          SELECT to_char(day,'YYYY-MM') AS "Месяц", {reason} AS "Вид",
            category AS "Категория", sum(amount)/100.0 AS "Сумма",sum(n) AS "Операций"
          FROM finance.flows WHERE {period} AND kind='refund'
          GROUP BY 1,2,3 ORDER BY 1 DESC,4 DESC""",
            "В доходы не входят. Привязанные возвраты уменьшают расход один раз. Остальные уменьшают только общий итог расходов. Возврат своего капитала и долга смотрите в движениях между счетами и финансировании.",
        ),
        (
            82,
            "Операции за выбранные даты",
            f"""
          SELECT day::text AS "Дата", bank AS "Банк", category AS "Категория",
            CASE WHEN kind='refund' THEN {reason} WHEN kind='income' THEN 'Доход'
            WHEN kind='uncertain' THEN 'Уточнить' ELSE 'Расход' END AS "Вид",
            amount/100.0 AS "Сумма", n AS "Строк"
          FROM finance.flows WHERE {period} AND kind IN ('expense','fee','income','refund','uncertain')
          ORDER BY day DESC,amount DESC""",
            "Выделите месяц на графике и отфильтруйте таблицу по категории. Строки с числом больше одного объединяют операции за день. Суммы показаны без знака.",
        ),
    ]

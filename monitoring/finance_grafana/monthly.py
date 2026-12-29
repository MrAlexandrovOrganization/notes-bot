"""Monthly cash flows for the three private finance layouts."""

from datetime import date
import json
from pathlib import Path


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


# First match wins. Only these static labels are interpolated as SQL.
INCOME = [
    ("Зарплата", "#488CE7", ("Зарплата",)),
    ("Премии", "#9E83E8", ("Премия", "Премии")),
    ("Проценты", "#29B99D", ("Проценты", "Проценты · личная доля (оценка)")),
    ("Подарки", "#E6AE50", ("Подарки полученные",)),
    ("Прочие доходы", "#76BDD2", ()),
]
EXPENSE = [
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
    ("Подарки", "#E07957", ("Подарки близким",)),
    ("Комиссии", "#B59266", ("Комиссии",)),
    ("Без категории", "#88929F", ("", "Без категории", "Неизвестно")),
    ("Прочее", "#6F9C98", ()),
]
REFUND = "Возврат, не доход"
AVERAGE = "Среднее за полные месяцы"
UNKNOWN = "Уточнить · оборот"


def statement(d, income, filtered, intervals):
    groups = INCOME if income else EXPENSE
    branches = []
    for label, _, names in groups:
        if names:
            literals = ", ".join(f"'{name}'" for name in names)
            branches.append(f"WHEN category IN ({literals}) THEN '{label}'")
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
    if income:
        fields.append(f"""sum(refund) / 100.0 AS "{REFUND}" """)
    columns = ",\n".join(fields)
    covered = (
        " OR ".join(
            f"(m >= DATE '{start.isoformat()}' AND finish <= DATE '{end.isoformat()}')"
            for start, end in intervals
        )
        or "false"
    )
    avg = (
        ""
        if income
        else f""",
        CASE WHEN complete THEN round(avg(total) FILTER (WHERE complete) OVER (),2) END AS "{AVERAGE}" """
    )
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
             WHEN kind='refund' AND category IN ('Возврат','Возвраты','Покрытие общих расходов','Компенсация общих расходов')
               THEN 'Без категории'
             {" ".join(branches)} ELSE '{fallback}' END AS bucket,
        CASE WHEN kind IN ({kinds}) THEN {amounts} ELSE 0 END AS net,
        CASE WHEN kind='refund' THEN amount ELSE 0 END AS refund,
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
           {", ".join(f'"{name}"' for name, _, _ in groups)}{', "' + REFUND + '"' if income else ""},
           total AS "{total}", CASE WHEN NOT complete THEN total END AS "Неполные данные",
           unclear AS "{UNKNOWN}"{avg}
    FROM totals ORDER BY m
    """


def add(d, dash, y, ids, *, filtered=False, mobile=False):
    intervals = coverage()
    for offset, income in enumerate((True, False)):
        groups = INCOME if income else EXPENSE
        colors = {name: color for name, color, _ in groups}
        if income:
            colors[REFUND] = "#979DA8"
        title = "Доходы по месяцам" if income else "Расходы по месяцам"
        description = (
            "Точка показывает доход без возвратов. Серый сегмент сверху показывает возвраты отдельно от дохода."
            if income
            else "Точка показывает расходы с комиссиями за вычетом возвратов. Возврат уменьшает свою категорию в день поступления. "
            "Возвраты без назначения относятся к «Без категории». Отрицательный сегмент означает превышение возвратов. "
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
            + " Оранжевые точки отмечают неполные периоды или неподтверждённое покрытие. "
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
            ("Неполные данные", "#FF9830", 6),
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
    return y

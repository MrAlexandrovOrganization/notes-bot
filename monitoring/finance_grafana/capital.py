"""Private finance panels. Only anonymous product labels enter the dashboard."""

import json
import re
from datetime import date
from decimal import Decimal
from pathlib import Path

SMOOTH = """CASE WHEN count(subtotal) OVER w=7 AND day-min(day) OVER w=6
 AND NOT bool_or(changed OR prior_gap) OVER w
 AND min(known) OVER w=max(known) OVER w
 THEN round(avg(subtotal) OVER w,2) END AS "7 дней · известная часть" """
WINDOW = " WINDOW w AS (ORDER BY day ROWS BETWEEN 6 PRECEDING AND CURRENT ROW) "


def terms(path=None):
    path = path or Path(__file__).with_name("rate_terms.json")
    rows = [
        "SELECT NULL::text account, NULL::numeric rate, NULL::date stamp, NULL::date maturity WHERE false"
    ]
    seen = set()
    for alias, rate, stamp, end in (
        json.loads(path.read_text()) if path.exists() else []
    ):
        if (
            not re.fullmatch(r"[а-яА-ЯёЁa-zA-Z0-9 ·,%.-]{1,100}", alias)
            or alias in seen
        ):
            raise ValueError("Invalid product alias")
        seen.add(alias)
        rate = Decimal(rate)
        if (
            not rate.is_finite()
            or not 0 <= rate <= 100
            or rate.as_tuple().exponent < -4
        ):
            raise ValueError("Invalid rate")
        stamp = date.fromisoformat(stamp)
        deadline = f"DATE '{date.fromisoformat(end)}'" if end else "NULL::date"
        rows.append(f"SELECT '{alias}',{rate:f},DATE '{stamp}',{deadline}")
    return " UNION ALL ".join(rows)


def rates(d, scope):
    return f"""
    WITH terms AS ({terms()}), b AS (
      SELECT * FROM finance.balances WHERE day=({d.LATEST}) AND {scope}
        AND product IN ('Вклад','Накопительный') AND coverage<>'closed'
        AND (amount>0 OR amount IS NULL)
    ), items AS (
      SELECT b.day,b.account,b.amount,t.rate,t.stamp,t.maturity,
        CASE WHEN b.coverage IN ('snapshot','verified') THEN b.amount
             WHEN prev.amount=b.amount THEN prev.amount END AS checked,
        CASE WHEN b.coverage IN ('snapshot','verified') THEN b.day
             WHEN prev.amount=b.amount THEN prev.day END AS checked_day
      FROM b LEFT JOIN terms t ON b.account=t.account AND t.stamp=b.day
          AND (t.maturity IS NULL OR b.day<t.maturity)
      LEFT JOIN finance.balances prev ON prev.account=b.account AND prev.day=b.day-1
          AND prev.coverage IN ('snapshot','verified')
    )
    SELECT CASE WHEN grouping(rate)=1 THEN 'Средневзвешенная'
                WHEN rate IS NULL THEN 'Ставка неизвестна' ELSE rate::text||' %' END AS "Условия",
      CASE WHEN grouping(rate)=1 THEN round(sum(rate*checked)/nullif(sum(checked) FILTER(WHERE rate IS NOT NULL),0),3)
           ELSE rate END AS "Годовых, %",
      sum(checked) FILTER(WHERE rate IS NOT NULL OR bucket=0)/100.0 AS "Подтверждено",
      CASE WHEN bucket=0 THEN sum(amount) FILTER(WHERE checked IS NULL)/100.0 END AS "Оценка",
      to_char(min(checked_day),'DD.MM.YYYY') AS "Остатки с",
      to_char(max(stamp),'DD.MM.YYYY') AS "Условия на",
      CASE WHEN bucket=0 THEN to_char(min(maturity),'DD.MM.YYYY') END AS "Ближайший срок",
      CASE WHEN bucket=0 THEN string_agg(account,', ' ORDER BY account) END AS "Продукты"
    FROM items CROSS JOIN generate_series(0,1) bucket
    GROUP BY GROUPING SETS ((bucket,rate),(bucket))
    HAVING grouping(rate)=bucket AND count(*)>0 ORDER BY bucket,2 DESC NULLS LAST
    """


def add(d, dash, y, filtered, mobile, inc, exp):
    scope = d.SCOPE if filtered else "true"

    def table(i, title, sql, note, money, h):
        nonlocal y
        d._panel(
            dash,
            (0, y, 24, h),
            title,
            "table",
            sql,
            note,
            money=money,
            defaults={"custom": {"filterable": True, "minWidth": 105}},
            options={"sortBy": [], "showHeader": True},
        )
        dash["panels"][-1]["id"] = i
        y += h

    for i, groups in enumerate(
        (
            {
                "Вклады": "product='Вклад'",
                "Накопительные": "product='Накопительный'",
                "Счета": "product='Счёт'",
                "Инвестиции": "product IN ('ИИС','Инвестиции')",
            },
            {
                b: f"bank='{b}'"
                for b in (
                    "Яндекс Пэй",
                    "Т-Банк",
                    "WB Банк",
                    "Ozon Банк",
                    "МТС Банк",
                    "Альфа-Банк",
                    "Ак Барс",
                )
            },
        )
    ):
        branches = " ".join(f"WHEN {expr} THEN '{key}'" for key, expr in groups.items())
        fields = ", ".join(
            f"""sum(amount) FILTER(WHERE bucket='{key}' AND amount>0)/100.0 AS "{key}" """
            for key in [*groups, "Прочие"]
        )
        sql = f"""WITH b AS (SELECT day,CASE {branches} ELSE 'Прочие' END bucket,
          CASE WHEN {d.KNOWN} THEN amount END amount FROM finance.balances
          WHERE {d.PERIOD} AND {scope} AND coverage<>'closed')
          SELECT day::timestamp AT TIME ZONE 'Europe/Moscow' AS "time", {fields},
          sum(amount) FILTER(WHERE amount<0)/100.0 AS "Обязательства",
          sum(amount)/100.0 AS "Капитал · известная часть" FROM b GROUP BY day ORDER BY day"""
        d._panel(
            dash,
            (0 if mobile else i * 12, y, 24 if mobile else 12, 10),
            "Активы · " + ("по банкам" if i else "по типам") + " · известная часть",
            "timeseries",
            sql,
            "Столбцы показывают положительные остатки, включая оценки. Долг ниже нуля. Линия показывает известный капитал за вычетом долга. Неизвестные остатки пропущены.",
            defaults={
                "unit": d.RUB,
                "decimals": 2,
                "custom": {
                    "drawStyle": "bars",
                    "stacking": {"mode": "normal", "group": "A"},
                    "fillOpacity": 85,
                    "lineWidth": 0,
                    "spanNulls": False,
                    "showPoints": "never",
                },
            },
            options={
                "legend": {
                    "displayMode": "list",
                    "placement": "bottom",
                    "showLegend": True,
                },
                "tooltip": {"mode": "multi", "sort": "desc"},
            },
        )
        panel = dash["panels"][-1]
        panel["id"] = 91 + i
        for key, color in [
            ("Обязательства", d.RED),
            ("Капитал · известная часть", "text"),
        ]:
            panel["fieldConfig"]["overrides"].append(
                d._override(
                    key,
                    **{
                        "custom.drawStyle": "line",
                        "custom.lineWidth": 2,
                        "custom.fillOpacity": 0,
                        "custom.stacking": {"mode": "none", "group": "B"},
                        "color": {"mode": "fixed", "fixedColor": color},
                    },
                )
            )
        if mobile or i:
            y += 10
    table(
        93,
        "Ставки · вклады и накопительные счета",
        rates(d, scope),
        "Условия на последнюю дату выборки. Подтверждённый остаток взят на эту дату или накануне при совпадении с оценкой. Взвешены только подтверждённые суммы с известной ставкой. Срок указан для ближайшего окончания. Прочерк означает отсутствие данных.",
        ["Подтверждено", "Оценка"],
        8,
    )
    base = f"""WITH i AS ({inc}), e AS ({exp}), m AS (
      SELECT date_trunc('month',i.time AT TIME ZONE 'Europe/Moscow')::date AS month,
      i."Неполный период" IS NULL AS full_month,i."Зарплата" salary,i."Премии" bonus,
      i."Призы" prize,i."Проценты" interest,i."Доход без возвратов" earned,e."Чистые расходы" spend,
      i."Уточнить · оборот" pending FROM i JOIN e USING(time)
      WHERE i.time>=DATE '2025-08-01'::timestamp AT TIME ZONE 'Europe/Moscow')"""
    table(
        94,
        "Зарплата и доходы · по дате выплаты",
        base
        + """
      SELECT CASE WHEN month<DATE '2026-02-01' THEN '08.25 – 01.26'
        WHEN month<DATE '2026-08-01' THEN '02.26 – 07.26' ELSE 'С 08.26' END AS "Период",
        count(*) FILTER(WHERE full_month) AS "Полных мес.",
        round(avg(salary) FILTER(WHERE full_month),2) AS "Зарплата / мес.",
        round(avg(earned) FILTER(WHERE full_month),2) AS "Доход / мес.",
        sum(salary) AS "Выплачено зарплаты",sum(bonus) AS "Премии",sum(prize) AS "Призы",
        sum(salary) FILTER(WHERE NOT full_month) AS "Зарплата за неполные",
        sum(pending) AS "Уточнить",to_char(min(month),'MM.YY')||' – '||to_char(max(month),'MM.YY') AS "В выборке"
      FROM m GROUP BY 1 ORDER BY min(month)""",
        "Средние по полным месяцам основных выписок в выбранном диапазоне. Зарплата без премий и призов. Общий доход включает проценты, подарки и премии, исключает возвраты и свои переводы. Суммы включают неполные месяцы. Досрочные выплаты относятся к месяцу зачисления. Фильтр по банку, без фильтра по счёту.",
        [
            "Зарплата / мес.",
            "Доход / мес.",
            "Выплачено зарплаты",
            "Премии",
            "Призы",
            "Зарплата за неполные",
            "Уточнить",
        ],
        6,
    )
    table(
        95,
        "Капитал через год · сценарии для известной части",
        base
        + f""",
      sample AS (SELECT *,salary+interest-spend pace FROM m WHERE full_month ORDER BY month DESC LIMIT 12),
      stats AS (SELECT count(*) n,avg(salary) pay,avg(interest) yield_amount,avg(spend) cost,
       avg(earned-spend) actual,percentile_cont(ARRAY[0.25,0.5,0.75]) WITHIN GROUP (ORDER BY pace) q,
       min(month) lo,max(month) hi FROM sample HAVING count(*)>=4),
      current_sum AS (SELECT sum(amount)/100.0 AS capital,max(day) AS asof FROM finance.balances
        WHERE day=({d.LATEST}) AND {d.KNOWN} AND coverage<>'closed' AND {d.BANK if filtered else "true"})
      SELECT (ARRAY['Нижний квартиль','Медиана','Верхний квартиль'])[j] AS "Сценарий",
       round(q[j]::numeric,2) AS "Темп / мес.",round(capital+12*q[j]::numeric,2) AS "Через год",
       capital AS "База",to_char(asof,'DD.MM.YY') AS "На дату",n AS "Мес.",
       round(pay,2) AS "Зарплата / мес.",round(cost,2) AS "Расход / мес.",round(yield_amount,2) AS "Проценты / мес.",
       round(actual,2) AS "Факт потока / мес.", to_char(lo,'MM.YY')||' – '||to_char(hi,'MM.YY') AS "Выборка"
      FROM stats CROSS JOIN current_sum CROSS JOIN generate_series(1,3) j WHERE capital IS NOT NULL ORDER BY j""",
        "База — известные остатки с долгами и оценками. К ней прибавлены 12 месячных темпов. Темп — квартиль зарплаты с полученными процентами за вычетом чистых расходов по последним 4–12 полным месяцам с августа 2025. Без премий, подарков, переоценки и повторного начисления процентов. Факт потока учитывает все размеченные доходы. Неразмеченный оборот и внешние счета могут менять итог. Это сценарии, не гарантии. Фильтр только по банку.",
        [
            "Темп / мес.",
            "Через год",
            "База",
            "Зарплата / мес.",
            "Расход / мес.",
            "Проценты / мес.",
            "Факт потока / мес.",
        ],
        6,
    )
    return y

"""Generate the private Grafana dashboard on stdout. No DB credentials required."""
import json
from pathlib import Path

BASE = Path(__file__).with_name("base.sql").read_text()
DS = {"type": "grafana-postgresql-datasource", "uid": "notes-health-postgres"}
WEEK = "Пн Вт Ср Чт Пт Сб Вс".split()
PALETTES = {
    "sleep": ["#324064", "#364996", "#5152B9", "#7755CD", "#A584FA"],
    "sport": ["#164342", "#096055", "#087D68", "#109D79", "#43CE9B"],
}
PANELS = []


def table(title, description, query, y, height, x=0, width=24, heat=None, calendar=False):
    defaults = {"noValue": "·", "custom": {"align": "center", "minWidth": 44}}
    overrides = []
    if heat:
        colors = ["#525B67"] + PALETTES[heat]
        steps = [{"value": v, "color": c} for v, c in zip([None, 0.001, 15, 30, 45, 60], colors)]
        props = {
            "custom.cellOptions": {"type": "color-background", "mode": "basic"},
            "color": {"mode": "thresholds"},
            "thresholds": {"mode": "absolute", "steps": steps},
            "decimals": 1,
            "custom.width": 55 if calendar else 57,
            "mappings": [{"type": "special", "options": {
                "match": "null", "result": {"text": "·", "color": "#232832"}}}],
        }
        overrides = [
            {"matcher": {"id": "byRegexp", "options": "^(?!Час$|Дата$).+"},
             "properties": [{"id": k, "value": v} for k, v in props.items()]},
            {"matcher": {"id": "byName", "options": "Дата" if calendar else "Час"},
             "properties": [{"id": "custom.width", "value": 112 if calendar else 50}]},
        ]
    PANELS.append({
        "id": len(PANELS) + 1, "type": "table", "title": title, "description": description,
        "gridPos": {"x": x, "y": y, "w": width, "h": height}, "datasource": DS,
        "targets": [{"refId": "A", "datasource": DS, "format": "table", "rawQuery": True,
                     "rawSql": BASE + query}],
        "fieldConfig": {"defaults": defaults, "overrides": overrides},
        "options": {"showHeader": True, "cellHeight": "sm", "frozenColumns": int(bool(heat))},
    })


def matrix(metric, calendar=False, counts=False):
    key, label = ("day", "Дата") if calendar else ("h", "Час")
    axis = "h" if calendar else "extract(isodow from day)"
    labels = enumerate([f"{h:02}" for h in range(24)]) if calendar else enumerate(WEEK, 1)
    def column(i, name):
        condition = f"FILTER (WHERE {axis}={i})"
        value = f"nullif(count({metric}) {condition},0)" if counts else f"avg({metric}) {condition}"
        return f'{value} AS "{name}"'

    columns = ",\n".join(column(i, name) for i, name in labels)
    first = "day::text" if calendar else "lpad(h::text,2,'0')"
    return f'SELECT {first} AS "{label}", {columns} FROM hours GROUP BY {key} ORDER BY {key} ' + (
        "DESC" if calendar else "ASC")


for i, (metric, label, palette) in enumerate([
    ("sleep", "Сон", "Индиго"), ("sport", "Тренировки", "Мята")
]):
    detail = ("Ночь и дневной сон вместе. 0 — отмечено бодрствование без сна."
              if not i else "Только интервалы тренировок, включая паузы. Шаги не учитываются.")
    legend = f"{palette} · минуты за час МСК. Чем светлее, тем больше. Границы 0 / 15 / 30 / 45 / 60. · — нет записи. " + detail
    table(label + " · ритм недели, мин", legend + " Среднее только по датам с записью в этот час. Число дат внизу.",
          matrix(metric), 2, 21, i * 12, 12, metric)
    table(label + " · календарь, мин", legend + " Строка — календарная дата. Прокрутите вправо до 23 ч.",
          matrix(metric, True), 23 + i * 11, 11, heat=metric, calendar=True)
    table(label + " · число наблюдаемых дат", "Знаменатели для каждой ячейки ритма недели. Точка — нет наблюдений.",
          matrix(metric, counts=True), 72, 12, i * 12, 12)

PANELS.append({
    "id": 7, "type": "text", "title": "", "transparent": True,
    "gridPos": {"x": 0, "y": 0, "w": 24, "h": 2},
    "options": {"mode": "markdown", "content":
                "**МСК** · Среднее по часам с записью  |  **·** нет данных  |  **0** бодрствование  |  Светлее → больше минут · 15 / 30 / 45 / 60"},
})
table("Сон · по дате пробуждения", "Без бодрствования. Паузы менее 2 ч связывают фазы. Дневной сон — оценка по началу с 10 до 18 и окну короче 3 ч.",
      """SELECT day::text AS "Дата", CASE WHEN nap THEN 'Дневной' ELSE 'Ночной' END AS "Сон",
      to_char(onset AT TIME ZONE 'Europe/Moscow','DD.MM HH24:MI') AS "Начало",
      to_char(wake AT TIME ZONE 'Europe/Moscow','DD.MM HH24:MI') AS "Конец",
      round(minutes,1) AS "Минуты" FROM nights ORDER BY wake DESC""", 45, 10)
table("Регулярность · разброс в минутах", "Стандартное отклонение начала и конца относительно полуночи даты пробуждения и длительности. Меньше — стабильнее. Нужно две ночи.",
      """SELECT count(*) AS "Ночей", round(stddev_samp(extract(epoch FROM
        ((onset AT TIME ZONE 'Europe/Moscow') - day::timestamp))/60),1) AS "Засыпание",
      round(stddev_samp(extract(epoch FROM ((wake AT TIME ZONE 'Europe/Moscow') - day::timestamp))/60),1) AS "Пробуждение",
      round(stddev_samp(minutes),1) AS "Длительность"
      FROM (SELECT DISTINCT ON (day) * FROM nights WHERE NOT nap ORDER BY day, minutes DESC, wake) n
      HAVING count(*)>0""", 55, 4)
table("Тренировки · недели", "Неделя с понедельника. Время и число сеансов отнесены к началу в выбранном периоде. При пересечении выбран вид самой длинной записи.",
      """SELECT date_trunc('week',started_at AT TIME ZONE 'Europe/Moscow')::date::text AS "Понедельник",
      count(*) AS "Сеансы", round(sum(minutes),1) AS "Минуты",
      string_agg(DISTINCT CASE kind WHEN 'Apple · 3000' THEN 'Другое' WHEN 'Apple · 37' THEN 'Бег'
      WHEN 'Apple · 50' THEN 'Силовая' WHEN 'Apple · 52' THEN 'Ходьба'
      WHEN 'Apple · 13' THEN 'Велосипед' ELSE kind END, ', ') AS "Виды"
      FROM workouts GROUP BY 1 ORDER BY 1 DESC""", 59, 7)
table("Покрытие · дни с записями", "Сборщик может объединять несколько устройств. Модель и непрерывность ношения неизвестны.",
      """SELECT initcap(source) AS "Канал", CASE WHEN device IN ('com.huawei.iossporthealth','com.aspiegel.health')
      THEN 'Huawei Health' ELSE 'Источник ' || dense_rank() OVER (ORDER BY source,device) END AS "Сборщик",
      CASE metric WHEN 'sleep' THEN 'Сон' ELSE 'Спорт' END AS "Данные",
      first_day::text AS "С", last_day::text AS "По", days AS "Дней"
      FROM coverage ORDER BY 1,2,3""", 66, 6)

table("Стадии сна · минуты", "По дате пробуждения. Разные сборщики могут расходиться в оценке стадии. Не суммируйте столбцы.",
      Path(__file__).with_name("stages.sql").read_text(), 84, 9)
table("Сеансы тренировок", "Границы в МСК, включая паузы. Только записи тренировок. Вид указан кодом источника.",
      """SELECT to_char(started_at AT TIME ZONE 'Europe/Moscow','DD.MM.YYYY HH24:MI') AS "Начало",
      to_char(ended_at AT TIME ZONE 'Europe/Moscow','DD.MM HH24:MI') AS "Конец",
      kind AS "Вид", round(minutes,1) AS "Минуты" FROM workouts ORDER BY started_at DESC""", 93, 8)

DASHBOARD = {
    "uid": "notes-rhythm", "title": "Сон и тренировки · Ритм недели", "schemaVersion": 41,
    "editable": False, "timezone": "Europe/Moscow", "timepicker": {"hidden": True},
    "time": {"from": "now-90d", "to": "now"}, "refresh": "",
    "templating": {"list": [{"name": "days", "label": "Период", "type": "custom",
                             "query": "7 дней : 7,30 дней : 30,90 дней : 90,Всё время : all",
                             "current": {"text": "90 дней", "value": "90"}}]},
    "panels": sorted(PANELS, key=lambda p: (p["gridPos"]["y"], p["gridPos"]["x"])),
}

if __name__ == "__main__":
    print(json.dumps(DASHBOARD, ensure_ascii=False, indent=2))

WITH samples AS (
    __SAMPLES__
), labels(id, title, unit) AS (
    VALUES
        ('sleep_score', 'Оценка сна', 'баллы'),
        ('sleep_awakenings', 'Пробуждения', 'раз'),
        ('sleep_duration', 'Сеанс сна', 'с'),
        ('vo2_max', 'VO₂ max', 'мл/кг/мин'),
        ('weight', 'Вес', 'кг'),
        ('muscle_mass', 'Мышечная масса', 'кг'),
        ('height', 'Рост', 'см'),
        ('bmi', 'Индекс массы тела', 'кг/м²'),
        ('body_fat', 'Доля жира', '%'),
        ('lean_body_mass', 'Безжировая масса', 'кг'),
        ('body_temperature', 'Температура тела', '°C'),
        ('wrist_temperature', 'Температура запястья', '°C'),
        ('blood_pressure_systolic', 'Верхнее давление', 'мм рт. ст.'),
        ('blood_pressure_diastolic', 'Нижнее давление', 'мм рт. ст.'),
        ('glucose', 'Глюкоза', 'ммоль/л'),
        ('walking_speed', 'Скорость ходьбы', 'м/с'),
        ('running_speed', 'Скорость бега', 'м/с'),
        ('step_length', 'Длина шага', 'м'),
        ('walking_asymmetry', 'Асимметрия ходьбы', '%'),
        ('double_support', 'Двойная опора', '%'),
        ('walking_heart_rate', 'Пульс при ходьбе', 'уд/мин'),
        ('daylight', 'На дневном свету', 'с'),
        ('flights', 'Подъём', 'этажи'),
        ('basal_energy', 'Энергия покоя', 'ккал'),
        ('mindfulness', 'Осознанность', 'с'),
        ('stand', 'Стоя', 'мин'),
        ('exercise', 'Упражнения', 'мин')
), latest AS (
    SELECT DISTINCT ON (id, source, origin) title, value, unit, ended_at, stream
    FROM samples JOIN labels ON metric = id
    ORDER BY id, source, origin, ended_at DESC, synced_at DESC, value DESC
)
SELECT title AS "Показатель", value AS "Значение", unit AS "Ед.",
       ended_at AS "Когда", stream AS "Источник"
FROM latest
ORDER BY ended_at DESC, title, stream;

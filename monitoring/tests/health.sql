-- Only for the disposable CI cluster. Fail closed if used with another login.
\set ON_ERROR_STOP on
BEGIN;
DO $$ BEGIN
    IF current_user <> 'voicejobs_test' OR current_database() <> 'notes_health' THEN
        RAISE EXCEPTION 'expected disposable health database';
    END IF;
END $$;
SET LOCAL TIME ZONE 'UTC';
INSERT INTO public.measurements
    (sample_id, source, origin, metric, kind, value, unit, started_at, ended_at)
VALUES
    ('a', 'apple', 'app1', 'steps', '', 100, 'count', '2001-01-02 00:01+03', '2001-01-02 00:02+03'),
    ('b', 'apple', 'app1', 'steps', '', 10, 'count', '2001-01-02 10:00+03', '2001-01-02 10:10+03'),
    ('c', 'apple', 'app2', 'steps', '', 90, 'count', '2001-01-02 00:01+03', '2001-01-02 00:02+03'),
    ('d', 'huawei', 'collector.123', 'steps', '', 100, 'count', '2001-01-02 00:01+03', '2001-01-02 00:02+03'),
    ('e', 'apple', 'app1', 'sleep', 'core', 3600, 's', '2001-01-01 22:30+03', '2001-01-01 23:30+03'),
    ('f', 'apple', 'app1', 'sleep', 'deep', 3600, 's', '2001-01-01 23:30+03', '2001-01-02 00:30+03'),
    ('g', 'apple', 'app1', 'sleep', 'asleep', 9300, 's', '2001-01-01 22:30+03', '2001-01-02 01:05+03'),
    ('h', 'apple', 'app1', 'sleep', 'awake', 300, 's', '2001-01-02 00:30+03', '2001-01-02 00:35+03'),
    ('i', 'apple', 'app1', 'sleep', 'rem', 1800, 's', '2001-01-02 00:35+03', '2001-01-02 01:05+03'),
    ('j', 'huawei', 'collector.456', 'sleep_duration', '', 10000, 's', '2001-01-01 22:30+03', '2001-01-02 01:17+03'),
    ('k', 'apple', 'app1', 'hrv', 'sdnn', 20, 'ms', '2001-01-02 00:05+03', '2001-01-02 00:05+03'),
    ('l', 'huawei', 'collector.789', 'hrv', 'rmssd', 30, 'ms', '2001-01-02 00:05+03', '2001-01-02 00:05+03'),
    ('m', 'apple', 'app1', 'heart_rate', '', 65, 'bpm', '2001-01-02 00:05+03', '2001-01-02 00:05+03'),
    ('n', 'apple', 'app1', 'workout', '37', 1800, 's', '2001-01-02 08:05+03', '2001-01-02 08:35+03'),
    ('o', 'apple', 'app1', 'workout_distance', '37', 4500, 'm', '2001-01-02 08:05+03', '2001-01-02 08:35+03');
SET LOCAL ROLE health_grafana;
DO $test$
BEGIN
    __ALL_PANELS__
    IF (SELECT array_agg(value ORDER BY value) FROM (__STEPS__) t) IS DISTINCT FROM ARRAY[90,100,110]::float8[] THEN
        RAISE EXCEPTION 'days must follow Moscow time and separate origins';
    END IF;
    IF (SELECT array_agg(value) FROM (__HUAWEI_STEPS__) t) IS DISTINCT FROM ARRAY[100]::float8[] THEN
        RAISE EXCEPTION 'source filter';
    END IF;
    IF (SELECT array_agg(value ORDER BY value) FROM (__SLEEP_TOTAL__) t) IS DISTINCT FROM ARRAY[9000,10000]::float8[] THEN
        RAISE EXCEPTION 'sleep must merge overlapping spans and include fallback duration';
    END IF;
    IF NOT EXISTS (SELECT FROM (__SLEEP_STAGES__) t WHERE "Лёгкий" = 3600 AND "Глубокий" = 3600 AND "REM" = 1800 AND "Бодрствование" = 300) THEN
        RAISE EXCEPTION 'sleep stages must be grouped by date of waking';
    END IF;
    IF (SELECT count(DISTINCT right(metric, 4)) FROM (__HRV__) t) <> 2 THEN
        RAISE EXCEPTION 'SDNN and RMSSD must stay separate';
    END IF;
    IF NOT EXISTS (SELECT FROM (__WORKOUTS__) t WHERE "км" = 4.5 AND "Время" = 1800 AND "Вид" = 'Бег') THEN
        RAISE EXCEPTION 'workout duration and distance';
    END IF;
    IF (SELECT count(*) FROM (__EMPTY_STATUS__) t WHERE "За период" = 'Нет записей за период') <> 2 THEN
        RAISE EXCEPTION 'empty period';
    END IF;
END $test$;
ROLLBACK;

CASE
    WHEN source = 'apple' AND origin = 'com.huawei.iossporthealth' THEN 'Apple · Huawei Health'
    WHEN source = 'apple' AND origin = 'com.aspiegel.health' THEN 'Apple · Huawei Health EU'
    WHEN source = 'apple' THEN 'Apple · ' || origin
    ELSE 'Huawei · ' || replace(origin, 'collector.', '')
END

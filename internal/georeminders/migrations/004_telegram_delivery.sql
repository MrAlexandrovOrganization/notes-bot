CREATE TABLE geo_telegram_deliveries (LIKE geo_deliveries INCLUDING DEFAULTS INCLUDING CONSTRAINTS);
ALTER TABLE geo_telegram_deliveries ALTER COLUMN id DROP DEFAULT;
ALTER TABLE geo_telegram_deliveries ADD PRIMARY KEY (id);
ALTER TABLE geo_telegram_deliveries ADD FOREIGN KEY (id) REFERENCES geo_deliveries(id);
CREATE INDEX geo_telegram_deliveries_due ON geo_telegram_deliveries(next_attempt_at,id)
    WHERE status IN ('pending','sending');

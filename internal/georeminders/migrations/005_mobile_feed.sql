ALTER TABLE geo_deliveries
    ADD COLUMN feed_published BOOLEAN NOT NULL DEFAULT false,
    ADD COLUMN feed_publish_token TEXT NOT NULL DEFAULT '',
    ADD COLUMN feed_publish_after TIMESTAMPTZ NOT NULL DEFAULT '-infinity',
    ADD COLUMN mobile_observed BOOLEAN NOT NULL DEFAULT false;

CREATE INDEX geo_deliveries_feed_publish ON geo_deliveries(user_id, expires_at, id) WHERE NOT feed_published;
CREATE INDEX geo_deliveries_mobile_feed ON geo_deliveries(user_id, expires_at, id) WHERE mobile_observed;

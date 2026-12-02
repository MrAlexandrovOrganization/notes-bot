ALTER TABLE reminders
    ADD COLUMN request_id UUID,
    ADD COLUMN request_hash BYTEA,
    ADD CONSTRAINT reminders_request_receipt CHECK (
        (request_id IS NULL AND request_hash IS NULL)
        OR (request_id IS NOT NULL AND request_hash IS NOT NULL AND octet_length(request_hash) = 32)
    );

CREATE UNIQUE INDEX reminders_user_request ON reminders (user_id, request_id)
    WHERE request_id IS NOT NULL;

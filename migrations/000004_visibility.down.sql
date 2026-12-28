BEGIN;
DROP TABLE delivery_attempts;
ALTER TABLE events DROP COLUMN correlation_id, DROP COLUMN traceparent;
COMMIT;

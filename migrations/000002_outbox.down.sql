BEGIN;
DROP TABLE outbox_messages;
ALTER TABLE events DROP COLUMN attempt, DROP COLUMN dead_reason;
COMMIT;

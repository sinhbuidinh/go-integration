BEGIN;
ALTER TABLE events ADD COLUMN attempt integer NOT NULL DEFAULT 1,
 ADD COLUMN dead_reason text;
CREATE TABLE outbox_messages (
 event_id bigint NOT NULL REFERENCES events(id),
 attempt integer NOT NULL DEFAULT 1 CHECK (attempt > 0),
 available_at timestamptz NOT NULL DEFAULT now(),
 published_at timestamptz,
 PRIMARY KEY(event_id, attempt)
);
CREATE INDEX outbox_ready ON outbox_messages(available_at,event_id) WHERE published_at IS NULL;
INSERT INTO outbox_messages(event_id) SELECT id FROM events WHERE status='received';
COMMIT;

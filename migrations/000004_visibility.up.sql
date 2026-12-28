BEGIN;
ALTER TABLE events ADD COLUMN correlation_id text NOT NULL DEFAULT gen_random_uuid()::text,
 ADD COLUMN traceparent text NOT NULL DEFAULT '';
CREATE TABLE delivery_attempts (
 event_id bigint NOT NULL REFERENCES events(id),
 lease_version bigint NOT NULL,
 attempt integer NOT NULL,
 started_at timestamptz NOT NULL DEFAULT clock_timestamp(),
 finished_at timestamptz,
 outcome text,
 http_status integer,
 PRIMARY KEY(event_id,lease_version)
);
COMMIT;

BEGIN;
CREATE TABLE destinations (
 id bigint GENERATED ALWAYS AS IDENTITY PRIMARY KEY,
 url text NOT NULL UNIQUE CHECK (url ~ '^https?://[^[:space:]#]+$'),
 requests_per_second integer NOT NULL DEFAULT 10 CHECK (requests_per_second BETWEEN 1 AND 10000),
 max_inflight integer NOT NULL DEFAULT 2 CHECK (max_inflight BETWEEN 1 AND 1000),
 next_start timestamptz NOT NULL DEFAULT '-infinity',
 failures integer NOT NULL DEFAULT 0,
 open_until timestamptz,
 generation bigint NOT NULL DEFAULT 0
);
ALTER TABLE integrations ADD COLUMN destination_id bigint REFERENCES destinations(id);
ALTER TABLE events ADD COLUMN destination_id bigint REFERENCES destinations(id),
 ADD COLUMN lease_until timestamptz,
 ADD COLUMN lease_version bigint NOT NULL DEFAULT 0;
CREATE INDEX active_deliveries ON events(destination_id,lease_until) WHERE lease_until IS NOT NULL;
COMMIT;

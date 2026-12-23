BEGIN;
ALTER TABLE events DROP COLUMN lease_version, DROP COLUMN lease_until, DROP COLUMN destination_id;
ALTER TABLE integrations DROP COLUMN destination_id;
DROP TABLE destinations;
COMMIT;

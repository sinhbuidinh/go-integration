BEGIN;
CREATE TABLE integrations (
 id bigint GENERATED ALWAYS AS IDENTITY PRIMARY KEY,
 name text NOT NULL,
 provider text NOT NULL,
 webhook_secret bytea NOT NULL,
 status text NOT NULL CHECK (status IN ('active','disabled')),
 created_at timestamptz NOT NULL DEFAULT now(),
 updated_at timestamptz NOT NULL DEFAULT now()
);
CREATE TABLE events (
 id bigint GENERATED ALWAYS AS IDENTITY PRIMARY KEY,
 integration_id bigint NOT NULL REFERENCES integrations(id),
 provider_event_id text NOT NULL,
 event_type text NOT NULL,
 payload jsonb NOT NULL,
 status text NOT NULL DEFAULT 'received',
 received_at timestamptz NOT NULL DEFAULT now(),
 UNIQUE(integration_id,provider_event_id)
);
CREATE INDEX events_by_integration ON events(integration_id,id DESC);
CREATE INDEX events_by_type ON events(event_type,id DESC);
COMMIT;

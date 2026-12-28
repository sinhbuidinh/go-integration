# Integration Hub API

See [Phase 5 observability](observability.md) for correlation headers, event fields and delivery history.

Follow the [Docker setup](../README.md) first. The management and event read endpoints have no authentication. Keep this development service on localhost and use synthetic data.

## Database and keys

Run `make migrate-up` after building the image. Check `make migrate-version` for version 4. The API never migrates on restart. The pinned golang-migrate CLI serializes migration runs with PostgreSQL advisory locks. `make migrate-down` rolls back one version. **Rolling back version 1 drops both tables and all their data.**

Compose supplies PGHOST, PGUSER, PGPASSWORD, PGDATABASE and PGSSLMODE to pgx. The migration URL uses the same host and inherits credentials and database from the PG variables. The Compose WEBHOOK_KEY is a public development default. For private data, set a unique random 32-byte string in .env before creating integrations and keep it stable. AES-GCM uses a fresh random nonce per write. Changing the key makes existing secrets unreadable.

`GET /health/live` and `GET /healthz` report process health. `GET /health/ready` checks both tables with a two-second timeout. Success returns `{"status":"ok"}`. An unavailable or unmigrated database returns 503.

## Try a delivery

These examples use Bash, curl and OpenSSL. Use the IDs returned by your server.

```sh
base=http://127.0.0.1:8080/v1
curl -i "$base/integrations" -H 'Content-Type: application/json' \
  -d '{"name":"Demo","provider":"example","webhook_secret":"example-only-secret"}'
```

A 201 response looks like this.

```json
{"id":1,"name":"Demo","provider":"example","status":"active","created_at":"2026-12-23T01:00:00Z","updated_at":"2026-12-23T01:00:00Z"}
```

`GET /v1/integrations` returns an array. `GET /v1/integrations/1` returns one record. `PUT /v1/integrations/1` replaces all writable fields using the creation format, including the secret. Status defaults to active. Set it to disabled to reject deliveries with 404. `DELETE /v1/integrations/1` returns 204 or 409 if events reference it. Disable such integrations to preserve history.

```sh
body='{"id":"evt-1","type":"order.created","data":{"order":42}}'
sig=$(printf %s "$body" | openssl dgst -sha256 -hmac example-only-secret -hex | awk '{print $NF}')
curl -i "$base/webhooks/1" -H 'Content-Type: application/json' \
  -H "X-Signature: sha256=$sig" --data-binary "$body"
curl "$base/events?integration_id=1&event_type=order.created&status=received&limit=20&offset=0"
curl "$base/events/1"
```

The webhook returns 201 with a summary. The [worker](worker.md) can change received to processed or failed before the next read. Omit the status filter to see all states. The list returns an array of summaries ordered by descending ID. Detail adds the complete JSON envelope as `payload`.

```json
{"id":1,"integration_id":1,"provider_event_id":"evt-1","event_type":"order.created","status":"received","received_at":"2026-12-23T01:01:00Z"}
```

All filters are optional and combined with AND. Limit defaults to 20 (1 through 100). Offset starts at zero. New arrivals can shift pages between requests.

## Validation and errors

Send a single UTF-8 JSON object up to 1 MiB with application/json. Unknown envelope fields are rejected. Names, providers, event IDs and types are nonblank strings up to 200 bytes. Secrets require 16 to 200 bytes. Data must be an object. The signature covers the exact request bytes including whitespace. A missing or incorrect signature returns 401 with `{"error":"invalid signature"}`. Repeating an event ID for the same integration returns 409 even if the data changes.

Errors use a single `error` string. Expect 400 for invalid input, 404 for missing records, 413 for oversized requests, 415 for other media types and 503 for database failures.

## How the code fits together

- `cmd/api/main.go` owns the pgx connection pool and HTTP timeouts. It passes the pool to `api.New`. The pool and test connection both satisfy the DB interface through their method sets.
- `internal/api/api.go` registers handlers, limits bodies and maps wrapped errors using errors.Is and errors.As. Request contexts carry cancellation into SQL calls.
- `integrations.go` separates write input from public structs. Scan fills fields through pointers. List queries collect rows into slices.
- `events.go` compares HMACs with hmac.Equal, then checks the active integration and encrypted secret again inside INSERT. PostgreSQL commits the insert as one statement. A unique constraint resolves concurrent retries. Only fixed SQL fragments are joined. Values travel separately as parameters.
- `make test` runs unit and httptest checks. `make integration-test` also exercises the routes with a dedicated PostgreSQL connection and temporary tables derived from migrations 1 through 4. Closing the connection tests the failure path and removes temporary data.

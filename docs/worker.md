# Phase 4 worker

Start the [Docker setup](../README.md) and apply migrations through version 3. When upgrading, stop the old polling worker before migrating. Migration 2 queues existing received events. Recreate the worker to load AMQP_URL from Compose. Use a URL-safe RABBITMQ_PASSWORD for initial broker setup. RabbitMQ stores its users and queues on the rabbitmq_data volume.

## Follow one event

1. Send the [signed webhook](api.md). The API uses one data-modifying PostgreSQL statement to insert the event and its first outbox row. HTTP 201 means both committed. The API can accept events while RabbitMQ is unavailable.
2. The worker's publishNext claims one due row with FOR UPDATE SKIP LOCKED. Other publishers can work on other rows. The transaction occupies one database connection while waiting for confirmation. This trades throughput for simple recovery without a lease. An empty scan sleeps for 250 ms.
3. The publisher sends a persistent JSON message such as {"event_id":1,"attempt":1} to durable direct exchange hub.events. Routing key event.received binds durable quorum queue hub.process. Mandatory returns and negative or missing confirmations leave the row pending. A crash after publication can result in another copy.
4. The consumer validates the stored envelope and conditionally changes the event to processed or failed. PostgreSQL checks status and attempt on the update, so only one delivery commits that transition. Configured events also require successful HTTP delivery before processing completes.
5. The handler acknowledges only after a committed outcome or a stale delivery. A failed write of the recovery decision closes the session and RabbitMQ redelivers unacknowledged work. Malformed transport envelopes are logged and rejected without requeue.
6. Watch docker compose logs -f worker and fetch GET /v1/events/1 with the returned ID.

## Retry and dead letters

HTTP timeouts, network failures, 408, 429 and 5xx responses schedule another attempt. Other non-2xx responses are permanent. Database errors interrupt the session and leave the message unacknowledged. The worker advances the attempt and inserts a delayed outbox row atomically. The four delays use uniform jitter in [0.5,1), [1,2), [2,4) and [4,8) seconds. A stale message cannot bypass a scheduled delay.

Invalid stored envelopes and permanent processing errors fail immediately. The fifth unsuccessful attempt also becomes a dead letter. Retain failed events for manual inspection without automatic replay. Broker and database outages that prevent recording a decision use independent reconnect backoff and do not consume this budget. Broker delivery limits are disabled for that reason.

Inspect outcomes and retry history in PostgreSQL.

```sql
SELECT id, attempt, dead_reason FROM events WHERE status='failed';
SELECT event_id, attempt, available_at, published_at
FROM outbox_messages ORDER BY event_id, attempt;
```

## Ownership and shutdown

Serve owns separate RabbitMQ connections for publishing and consuming so publisher flow control cannot block acknowledgements. Each session redeclares the topology. The publisher owns its channel and waits for one confirmation at a time. The consumer uses WORKER_COUNT goroutines and the same prefetch limit (default 4, range 1 to 64). The database pool has one additional connection for publishing.

JOB_TIMEOUT defaults to 5s. A separate three-second context allows recording a timeout. On shutdown, cancellation closes sockets, interrupts waits and cancels queries. The error group joins handlers before database cleanup. The command allows five seconds for shutdown. The Phase 2 in-memory pool remains available for benchmarks only.

## Recovery exercise

Stop RabbitMQ with `docker compose stop rabbitmq`, submit a webhook and check that published_at is null. Run `docker compose start rabbitmq`. The worker reconnects automatically. Verify that published_at is populated and the event becomes processed. A single-node Docker broker provides persistence across restarts but cannot survive loss of its volume.

## Configure an endpoint

Stop older workers before upgrading. Apply migration 3 before accepting traffic.
Existing events and integrations retain validation-only processing. Rolling back
migration 3 drops routing and lease state, so drain delivery work first.

Use a trusted operator account in PostgreSQL. Replace the example URL with a
test receiver you control, accessible from the worker container. Prefer HTTPS.
Use one canonical URL per endpoint. Do not embed credentials or secrets.
Restrict network egress to approved receivers. Redirects are disabled.

```sql
WITH target AS (
 INSERT INTO destinations(url,requests_per_second,max_inflight)
 VALUES ('https://receiver.example.invalid/events',2,1)
 ON CONFLICT(url) DO UPDATE SET requests_per_second=2,max_inflight=1
 RETURNING id
)
UPDATE integrations SET destination_id=target.id FROM target WHERE integrations.id=1;
```

Send a new [signed event](api.md). A second submission of that provider ID
under the same integration returns 409. The unique pair and atomic outbox
insert prevent a second event even under concurrent ingestion. IDs are
case-sensitive. The first payload wins. Different integrations can reuse IDs.
The API copies the destination ID at ingestion. Treat URLs as immutable.
Create a new row to change endpoints. Set integrations.destination_id to NULL
to disable delivery for future events. Previously queued work keeps its target.

The receiver gets the stored JSON envelope in a POST. JSONB may normalize
formatting. The Idempotency-Key is hub-<destination ID>-<event ID>, stable
across all attempts in one hub database. The receiver must atomically record
this key with its effect and return 2xx on successful repeats. A crash after
HTTP success but before commit can cause another POST. There is no ordering
guarantee by integration, aggregate or destination. Use application versions
at the receiver when stale updates matter.

## How workers coordinate

* **dispatch** derives a job deadline from the consumer context. The first
  transaction calls **reserve**. It locks the event, validates it, then locks
  its destination. Under PostgreSQL READ COMMITTED the subsequent count sees
  previously committed leases. All integrations referencing that row share
  the same budget. Defaults are 10 admissions per second and two active jobs.
  Starts are spaced using database time with no burst credit. Network timing
  can change arrival spacing. A slow receiver occupies a worker slot but
  holds no connection or row lock during **post**.
* **reserve** defers busy, saturated, rate-limited and open-circuit work by
  resetting the same outbox row before acknowledgement. The delay is at least
  250 ms and respects the next admission and circuit deadlines. Deferrals do
  not spend attempts. Large backlogs add database and broker traffic.
* **finish** uses a separate three-second timeout under the parent context.
  It releases the lease, updates breaker state and commits the outcome or
  retry together. A lease lasts JOB_TIMEOUT plus four seconds for cleanup.
  After a crash, redelivery can reclaim it after expiry. A version check
  fences late results. Leases bound local requests under normal deadlines.
  A remote server may keep working after client cancellation.
* Closed admits normally. Three consecutive transient failures open the
  circuit for ten seconds. After cooldown and lease drain one half-open
  probe runs. A transient failure reopens it. Any healthy response including
  a permanent event rejection resets failures and closes it. Generation
  checks prevent earlier requests from resetting a newer circuit.
* **countDecision** uses synchronized expvar counters. Logs include
  delivery_total per process, circuit and decision or outcome. Counters
  reset on restart. Filter by destination_id for individual log records.
  No metrics port is exposed. Redis has no cache workload here. Removing it
  changes neither the bounded pool nor admission policy. PostgreSQL outages
  stop new sends and trigger session backoff. No fallback bypasses limits.

## Exercise and verification

Run a second worker with its own Go build output while the normal worker runs.

```sh
docker compose run --rm --no-deps worker go run ./cmd/worker
docker compose exec -T -e TEST_POSTGRES=1 api go test -race -count=1 ./...
```

Send several distinct IDs to the same slow receiver. Inspect worker logs
for rate_limited or saturated. Have the receiver return 503 three times,
then 204. Look for circuit_open, half_open and closed. Check that attempts
advance only on failed sends. TestConcurrentWorkers creates and removes a
private schema and requires database CREATE permission. TestCircuit advances
database deadlines explicitly. TestLeaseRecovery simulates an expired worker
and a closed database connection. The optional broker test requires an empty
dedicated phase3_test virtual host with permissions for the worker user.

### Review questions

1. Why does a unique event row alone fail to prevent two HTTP effects?
2. Why count leases in a separate statement after acquiring the destination lock?
3. What would happen if throttling consumed the five-attempt retry budget?
4. Why are both a lease version and a breaker generation useful?

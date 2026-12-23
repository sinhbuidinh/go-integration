# Phase 3 worker

Start the [Docker setup](../README.md) and apply migrations through version 2. When upgrading, stop the old polling worker before migrating. Migration 2 queues existing received events. Recreate the worker to load AMQP_URL from Compose. Use a URL-safe RABBITMQ_PASSWORD for initial broker setup. RabbitMQ stores its users and queues on the rabbitmq_data volume.

## Follow one event

1. Send the [signed webhook](api.md). The API uses one data-modifying PostgreSQL statement to insert the event and its first outbox row. HTTP 201 means both committed. The API can accept events while RabbitMQ is unavailable.
2. The worker's publishNext claims one due row with FOR UPDATE SKIP LOCKED. Other publishers can work on other rows. The transaction occupies one database connection while waiting for confirmation. This trades throughput for simple recovery without a lease. An empty scan sleeps for 250 ms.
3. The publisher sends a persistent JSON message such as {"event_id":1,"attempt":1} to durable direct exchange hub.events. Routing key event.received binds durable quorum queue hub.process. Mandatory returns and negative or missing confirmations leave the row pending. A crash after publication can result in another copy.
4. The consumer validates the stored envelope and conditionally changes the event to processed or failed. PostgreSQL checks status and attempt on the update, so only one delivery commits that transition. The only business effect here is a database change. Future external effects will need their own idempotency keys.
5. The handler acknowledges only after a committed outcome or a stale delivery. A failed write of the recovery decision closes the session and RabbitMQ redelivers unacknowledged work. Malformed transport envelopes are logged and rejected without requeue.
6. Watch docker compose logs -f worker and fetch GET /v1/events/1 with the returned ID.

## Retry and dead letters

Timeouts, safe-to-retry connection errors, serialization failures, deadlocks, lock contention, query cancellation, connection exhaustion and database shutdown can schedule another attempt. The worker advances the attempt and inserts a delayed outbox row atomically. The four delays use uniform jitter in [0.5,1), [1,2), [2,4) and [4,8) seconds. A stale message cannot bypass a scheduled delay.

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

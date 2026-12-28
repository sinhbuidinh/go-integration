# Phase 5 operations and performance

## Start locally

Run `make migrate-up` first. Migration 4 backfills a random ID per old event. Rolling it back drops tracing metadata and delivery history. Existing queued messages without headers start a fresh trace at consumption.

```sh
docker compose -f docker-compose.yml -f docker-compose.obs.yml up -d
curl http://127.0.0.1:9091/metrics
curl http://127.0.0.1:9092/metrics
```

The overlay publishes API and worker metrics on localhost, enables the RabbitMQ Prometheus plugin and adds [Prometheus targets](http://127.0.0.1:9090/targets), the [Grafana dashboard](http://127.0.0.1:3000/d/integration-hub) (initial local login admin/admin) and [Jaeger](http://127.0.0.1:16686). Allow a few scrapes for rates. These are development services with ephemeral telemetry. Keep the network private. The overlay replaces the broker's enabled plugins file, so merge any custom plugins before use.

## Follow one webhook

Use the [signed webhook example](api.md) with an additional `-H 'X-Correlation-ID: demo-5'` and a fresh provider event ID. Look up the returned numeric ID with `GET /v1/events/{id}`. Search `docker compose logs api worker` for demo-5 and paste the logged trace_id into Jaeger. A configured destination is required for the HTTP client span.

* `internal/obs/context.go` validates the caller's ID (1–96 ASCII letters, digits, dots, hyphens or underscores), generates a random fallback and echoes the result. The ID is diagnostic only. Never put secrets in it. The HTTP handler uses the registered route pattern for bounded histogram labels. JSON slog records carry per-request identifiers and service names.
* `internal/api/events.go` saves the correlation ID and W3C traceparent in the same insert that queues the event. List and detail responses include correlation_id, attempt and optional dead_reason. Detail adds delivery_attempts in lease order, including attempt number, lease_version, started_at, finished_at, outcome and http_status. Null completion means the reservation has no recorded result, including possible crashes. A null status means no HTTP response was recorded. Deferrals before admission create no delivery row.
* `internal/worker/events.go` joins the locked outbox row to its event. Retries reuse the original server span as parent. `broker.go` sends AMQP CorrelationId and a traceparent header, then starts a consumer span with a fresh local cancellation context. `delivery.go` forwards both HTTP headers and records each reservation and result in the existing transactions. Lease versions distinguish replays of the same attempt.
* `internal/obs/runtime.go` installs an OpenTelemetry provider in each process. Set OTEL_EXPORTER_OTLP_ENDPOINT to an OTLP HTTP base URL for batched export. With no endpoint, IDs propagate locally without export. Shutdown allows three seconds to flush. Keep IDs in logs and traces so metrics aggregate across requests.

## Operational signals

Use these as initial alert thresholds and tune against representative traffic.

| Signal | Investigation trigger |
| --- | --- |
| Scrape availability and SQL snapshot | up or hub_snapshot_up zero for 2 minutes. Check connectivity and migrations. |
| API availability | 5xx rate divided by total hub_http_seconds_count rate above 1% for 5 minutes with sustained traffic. Separate caller 4xx. |
| Acceptance latency | p95 hub_http_seconds for POST /v1/webhooks/{id} over 500 ms for 5 minutes. Compare hub_db_acquired to hub_db_capacity. |
| Backlog | hub_outbox_due_age_seconds or hub_oldest_published_pending_seconds over 60 for 5 minutes. Check publisher, ready messages and active workers. |
| Delivery | Increase in hub_job_seconds_count for failed over 5 minutes. Inspect dead_reason, retry and rate_limited outcomes, hub_open_circuits and hub_delivery_seconds. |

RabbitMQ supplies ready depth. Oldest published pending age estimates queue wait from the current published attempt without a live lease. It can include in-flight work. Outbox depth includes delayed retries, while overdue age starts at available_at. The API scans event state under a two-second scrape deadline. Use max across replicas for shared gauges. At scale monitor scrape cost. Processing counts active leases, processed includes events without destinations, and failed is the durable terminal state.

## Protected profiling

Base Compose defaults to METRICS_ADDR=127.0.0.1:9091 inside each container. Set ENABLE_PPROF=true in .env and recreate the base services without the overlay. The listener must be loopback for pprof to register. The overlay binds to all container interfaces and disables profiling. Use the container shell for access.

```sh
docker compose exec api go tool pprof -top 'http://127.0.0.1:9091/debug/pprof/profile?seconds=30'
docker compose exec api go tool pprof -top http://127.0.0.1:9091/debug/pprof/heap
docker compose exec worker curl -s 'http://127.0.0.1:9091/debug/pprof/goroutine?debug=2'
docker compose exec worker go tool pprof -top http://127.0.0.1:9091/debug/pprof/mutex
```

CPU flat samples measure direct work. Cumulative samples include callees. Heap inuse_space highlights retained memory. Compare goroutine dumps over time for stuck stacks. Mutex profiling samples one in ten contention events while enabled. Disable after investigation.

## Local load report, 2026-12-28

Docker Linux amd64, Go 1.25.14, GOMAXPROCS 4, Intel Core i5-7200U, PostgreSQL 16. TestWebhookLoad runs 16 closed-loop clients against a loopback HTTP server in the same test binary with eight pgx connections and a private schema. Each run signs 8,000 distinct webhooks with a 4 KiB data string. Timing includes body construction, signing, HTTP and the event/outbox commit. JSON logs go to discard. No trace exporter, broker consumption or destination traffic is included.

| Profile | Seconds | Requests/s | p50 ms | p95 ms | p99 ms | Errors |
| --- | ---: | ---: | ---: | ---: | ---: | ---: |
| CPU | 12.47 | 641.4 | 20.76 | 42.97 | 92.66 | 0% |
| Blocking | 22.52 | 355.2 | 21.85 | 219.32 | 302.79 | 0% |

The CPU run attributed 1.91 of 9.29 sampled seconds cumulatively to pgxpool.QueryRow. The blocking run attributed 168.56 seconds to pgxpool.Acquire under receive, about 21 ms per request summed across acquisitions. Pool statistics independently recorded 170.73 seconds waiting for capacity. Concurrent waits overlap. Connection contention is measurable with twice as many clients as connections. These runs vary substantially and use different profilers. Repeat with fixed profiling and several pool sizes before changing defaults or inferring database capacity.

BenchmarkVerify measured 4,597 ns/op at 1 KiB and 193,629 ns/op at 64 KiB, both 544 B and seven allocations per operation. Setup and signing are outside the timed loop.

### Reproduce (Bash)

```sh
docker compose run --rm --no-deps -e LOAD_TEST=1 api sh -c 'go test -v -run TestWebhookLoad -cpuprofile /tmp/load.cpu -o /tmp/load.test ./internal/api && go tool pprof -top -cum -nodecount=24 /tmp/load.test /tmp/load.cpu && go test -run ^$ -bench BenchmarkVerify -benchmem ./internal/api'
docker compose run --rm --no-deps -e LOAD_TEST=1 api sh -c 'go test -run TestWebhookLoad -v -blockprofile /tmp/block -o /tmp/load.test ./internal/api && go tool pprof -top -cum -focus=Acquire -nodecount=12 /tmp/load.test /tmp/block'
```

For integration verification use only an empty, dedicated phase3_test RabbitMQ vhost with permissions for the Compose user. The broker tests temporarily unbind the queue in that vhost.

```sh
docker compose run --rm --no-deps -e TEST_POSTGRES=1 worker sh -c 'export TEST_AMQP_URL=${AMQP_URL}phase3_test; go fmt ./... && go test -count=1 -race ./... && go vet ./...'
```

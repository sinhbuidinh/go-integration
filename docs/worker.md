# Phase 2 worker

Run the [Docker setup](../README.md) and apply migration 1. This phase uses the existing events table. The worker retries database polling with delays from 500 ms to 8 seconds while the database or schema is unavailable.

## Follow one event

1. Use the [signed webhook example](api.md). The initial HTTP 201 acknowledges durable receipt.
2. Watch `docker compose logs -f worker`. With four workers, each poll selects up to eight received IDs in ascending order. A cursor advances between batches and wraps after an empty poll, so a failed attempt does not immediately block later IDs.
3. Fetch `GET /v1/events/1` with the returned ID. The worker checks the stored envelope's ID, type and data shape in a single conditional update. Matching events become `processed`. Inconsistent records become `failed`. No external delivery occurs in this phase.
4. If multiple processes select the same ID, PostgreSQL rechecks the received condition during the update. Only one change commits. Other attempts count as skipped. Future external side effects would need their own coordination.

## Controls and shutdown

Set `WORKER_COUNT` (1 through 64, default 4) and `JOB_TIMEOUT` (positive Go duration, default 5s) in .env. Recreate the worker with `docker compose up -d --force-recreate worker`. The count bounds concurrent handlers and database connections per worker process. More processes multiply that limit.

SIGINT and SIGTERM cancel polling, blocked sends and active database calls. The process waits up to five seconds for handlers and database cleanup before exiting with an error. Air allows six seconds and Compose allows twelve. A handler must cooperate with cancellation because Go cannot forcibly stop an individual goroutine.

Only the committed database state survives. Queued IDs are discarded from memory on cancellation. Uncommitted events stay received for another scan, including after restart. A timeout can race a commit. A later scan uses the stored status as the source of truth.

Each batch logs Submitted, Started, Succeeded, Failed, Skipped, Canceled and Peak. Submitted minus Started counts buffered work abandoned at cancellation. Failed includes timeouts and database errors, so it can exceed the number of rows marked failed.

## Concurrency walkthrough

- `cmd/worker/main.go` runs the service in one goroutine. A buffered completion channel lets it report the outcome even while the main goroutine handles a shutdown signal.
- `internal/worker/events.go` fetches IDs and waits for one batch before fetching another. This bounds memory and makes shutdown predictable. A slow final job can delay the next batch.
- `internal/worker/pool.go` starts up to N goroutines per batch. A goroutine (G) is a scheduled Go task. An operating system thread (M) needs an execution resource (P) to run Go code. The runtime can park a goroutine waiting for network I/O and run another on the same thread. GOMAXPROCS controls the number of Ps, so 20 handlers can wait concurrently even with only two executing Go code at once.
- An unbuffered send waits for a receiver. The pool buffers N IDs. Once full, the producer waits for space or cancellation via select. This backpressure keeps slow consumers from causing unbounded growth. When both cases are ready, select may choose either, so receivers also check cancellation before processing.
- The sole sender closes the channel. A range loop drains buffered values and exits on closure. Sending after close panics. WaitGroup.Go tracks each consumer until it exits. Waiting before returning keeps goroutines from outliving the batch.
- A mutex protects active counts and statistics updated by multiple workers. The producer alone writes Submitted. All readers wait for completion. An RWMutex helps with overlapping read-only critical sections, while these worker updates require exclusive access. Database calls run outside the lock.
- Each job inherits cancellation and gets its own deadline. Calling cancel immediately after each handler releases timer resources. A blocked channel operation without a receiver or a cancellation path can leak a goroutine.

## Reproduce the checks

Run `make race` and `make integration-test`. The race detector checks conflicting unsynchronized accesses on executed paths. Repeat the cancellation test to explore more schedules.

```sh
make benchmark
docker compose run --rm --no-deps worker go test -race -count=50 -run TestCancelFullQueue ./internal/worker
```

TestLoad submits 1,000 one-millisecond jobs to 20 workers. Every tenth job deliberately fails. An independent atomic counter checks the concurrency bound. TestCancelFullQueue blocks three active jobs and cancels the producer. BenchmarkPool measures coordination overhead per 1,000 no-op jobs, excluding database and network latency.

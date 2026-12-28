[Verify the Phase 5 performance baseline in PowerShell](test/verify_phase5.md)

# 1. Start the environment
```bash
docker compose up -d --build
docker compose run --rm api migrate -path migrations -database postgres://postgres:5432/?sslmode=disable up
docker compose ps
```

# 2. Run test
| Command | Purpose |
|---|---|
| `docker compose exec worker go test -v ./...` | All unit tests |
| `docker compose exec worker go test -race ./...` | Detect data races |
| `make integration-test` | PostgreSQL integration tests |
| `docker compose exec worker go vet ./...` | Static analysis |
| `docker compose exec -e TEST_POSTGRES=1 worker go test -v -count=1 ./...` | runs all Go tests, including PostgreSQL integration tests |
| `docker compose exec -e TEST_POSTGRES=1 worker go test -v -count=1 ./internal/worker` | Test only worker package |
| `make benchmark` | Phase 2 pool performance |

### Phase 3 broker recovery

Create an empty test virtual host once per broker volume. The test temporarily unbinds its queue, publishes a persistent message and disconnects before acknowledgement. Use only this dedicated virtual host.

```sh
docker compose exec -T rabbitmq rabbitmqctl add_vhost phase3_test
docker compose exec -T rabbitmq rabbitmqctl set_permissions -p phase3_test hub ".*" ".*" ".*"
```

Run the full suite with PostgreSQL temporary tables and the isolated broker queue.

```sh
docker compose run --rm --no-deps -e TEST_POSTGRES=1 worker sh -c 'export TEST_AMQP_URL=${AMQP_URL}phase3_test; go test -v -race -count=1 ./...'
```

## 2.1 Explain
1. Key takeaway: TEST_POSTGRES is a custom environment variable defined by our project. It has no built-in meaning to Go or Docker. Our test code uses it to enable database-dependent tests explicitly.
2. The PostgreSQL integration tests verify actual SQL execution, event persistence, duplicate handling, CRUD operations and event status transitions.

They use temporary tables to isolate test data from your development records.
3. Test verify required
| Test | Real PostgreSQL required |
|---|---|
| `TestLoad` | No |
| `TestCancelFullQueue` | No |
| `TestTimeoutAndDrain` | No |
| `TestVerify` | No |
| `TestValidation` | No |
| `TestPostgres` | Yes |
| `TestPostgresTransitions` | Yes |

# 3. Verify the worker pool specifically
## 3.1 Purpose: Test 1,000 jobs with 20 worker
```bash
docker compose exec worker go test -v -count=1 -run TestLoad ./internal/worker
```

Expected output similar to:
```
=== RUN   TestLoad
{Submitted:1000 Started:1000 Succeeded:900 Failed:100 Skipped:0 Canceled:0 Peak:20}
--- PASS: TestLoad
PASS
```

What to verify
- Submitted equals 1,000.
- Peak never exceeds 20.
- Succeeded equals 900.
- Failed equals 100 because every tenth job intentionally fails.

## 3.2 Test cancellation
Verifies that active jobs receive cancellation, queued jobs stop processing, and shutdown completes without deadlock.
```bash
docker compose exec worker go test -v -race -count=100 -run TestCancelFullQueue ./internal/worker
```

## 3.3 Test timeout and queue draining
Verifies that a timed-out job doesn't prevent subsequent jobs from running.
```bash
docker compose exec worker go test -v -count=1 -run TestTimeoutAndDrain ./internal/worker
```

# 4. Run benchmark
```bash
docker compose exec worker go test -bench=. -benchmem ./internal/worker
```
Expected format output:
```
BenchmarkPool-4    1021    1382916 ns/op    274308 B/op    4044 allocs/op
```

| Metric | Meaning |
|---|---|
| `1021` | Benchmark iterations |
| `ns/op` | Time per batch of 1,000 jobs |
| `B/op` | Memory allocated per batch |
| `allocs/op` | Allocations per batch |

# 5. Verify real asynchronous processing
Open two terminals.

Terminal 1 — Monitor worker logs
```bash
docker compose logs -f worker
```

Terminal 2 — Send a webhook
Follow the signed webhook example in [api.md](docs/api.md).

Then retrieve the events:
```bash
curl.exe http://localhost:8080/v1/events
```

Check PostgreSQL directly:
```bash
docker compose exec postgres psql -U integration_hub -d integration_hub -c "SELECT id, event_type, status FROM events ORDER BY id DESC;"
```

Expected result:
| id |  event_type   |  status   |
|----|---------------|-----------|
| 1  | order.created | processed |

Event lifecycle
```
POST /v1/webhooks/{id}
          │
          ▼
    PostgreSQL
  status = received
          │
          ▼
    Worker polling
          │
          ▼
    Buffered channel
          │
   ┌──────┼──────┬──────┐
   ▼      ▼      ▼      ▼
  W1     W2     W3     W4
   └──────┴──────┴──────┘
          │
          ▼
  processed / failed
```

# 6. Verify graceful shutdown and recovery
Stop the worker:
```bash
docker compose stop worker
```

Send a new valid webhook with a unique event ID. Its status should remain received.

Restart the worker:
```bash
docker compose start worker
docker compose logs -f worker
```

The event should transition to processed.

# 7. Recommended learning sequence
Run these tests individually while reading their implementation:
1. TestLoad — goroutines and bounded concurrency.
2. TestTimeoutAndDrain — context deadlines and channel closure.
3. TestCancelFullQueue — cancellation and backpressure.
4. BenchmarkPool — performance and memory allocation.
5. TestPostgresTransitions — persistent event state.
Tip: Use -count=1 to disable Go's test result cache and -race to detect unsynchronized concurrent memory access.

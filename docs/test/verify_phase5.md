# Verify the Phase 5 performance baseline

Run these commands in PowerShell from the repository root with Docker Desktop running. The [load test](../../internal/api/load_test.go) uses 16 concurrent clients, 8 PostgreSQL connections and 8,000 signed webhooks with a 4 KiB data field.

The timer includes payload construction, signing, loopback HTTP, validation and the event/outbox commit. The test starts its own HTTP server in a temporary container, so the running Grafana dashboard will not show this traffic. RabbitMQ processing and destination delivery are outside the measurement.

## 1. Start PostgreSQL

```powershell
docker compose up -d --wait postgres
docker compose ps postgres
```

Confirm PostgreSQL is healthy. The test creates a private schema, applies migrations and drops the schema on completion. The database user needs permission to create schemas. The API, worker and monitoring stack can stay stopped.

## 2. Run the load test

```powershell
docker compose run --rm --no-deps -e LOAD_TEST=1 api go test -count=1 -v -run TestWebhookLoad ./internal/api
```

Look for `PASS`, `n=8000` and `errors=0`. A skipped test produces no measurement. The environment variable enables the test and `-count=1` prevents cached results.

The [original report](../observability.md) recorded these **profiled** runs. Use them as reference points. The unprofiled command above has different overhead.

| Profile | Elapsed | Requests/s | p50 | p95 | p99 | Errors | Pool wait |
|---|---:|---:|---:|---:|---:|---:|---:|
| CPU | 12.47 s | 641.4 | 20.76 ms | 42.97 ms | 92.66 ms | 0 | 90.44 s |
| Blocking | 22.52 s | 355.2 | 21.85 ms | 219.32 ms | 302.79 ms | 0 | 170.73 s |

Throughput is the request count divided by elapsed seconds. The p50, p95 and p99 values show how long 50%, 95% and 99% of requests took to finish. Compare latency only for error-free runs because the test records failed requests as zero-duration samples.

## 3. Inspect CPU usage

```powershell
docker compose run --rm --no-deps -e LOAD_TEST=1 api sh -c 'go test -count=1 -v -run TestWebhookLoad -cpuprofile /tmp/load.cpu -o /tmp/load.test ./internal/api && go tool pprof -top -cum -nodecount=20 /tmp/load.test /tmp/load.cpu'
```

Read `flat` for CPU time spent directly in a function and `cum` for time including its callees. The percentage columns show each value as a share of total sampled CPU time. Parent and child cumulative values overlap. The original run attributed 20.56% cumulatively to `pgxpool.(*Pool).QueryRow`.

Both profiling commands print the report before Docker removes the temporary container and its profile files.

## 4. Check for database connection contention

```powershell
docker compose run --rm --no-deps -e LOAD_TEST=1 api sh -c 'go test -count=1 -v -run TestWebhookLoad -blockprofile /tmp/block -o /tmp/load.test ./internal/api && go tool pprof -top -cum -focus=Acquire -nodecount=12 /tmp/load.test /tmp/block'
```

Find `pgxpool.(*Pool).Acquire` in the cumulative delay column. Compare it with `pool wait` from the **same run**. The original profile showed 168.56 seconds in acquisition and the pool recorded 170.73 seconds waiting for capacity.

With 16 clients competing for 8 connections, requests can block until another client releases a connection. Multiple goroutines wait simultaneously, so their combined delay can exceed elapsed time. If acquisition delay is low, record that finding before considering a pool size change.

## 5. Benchmark signature verification

```powershell
docker compose run --rm --no-deps api go test -run '^$' -bench BenchmarkVerify -benchmem ./internal/api
```

This isolates HMAC verification from signing, HTTP and database access. The original results were as follows.

| Payload | Time per operation (ns/op) | Bytes allocated (B/op) | Allocations (allocs/op) |
|---|---:|---:|---:|
| 1 KiB | 4,597 | 544 | 7 |
| 64 KiB | 193,629 | 544 | 7 |

## 6. Establish a repeatable local baseline

```powershell
1..5 | ForEach-Object {
    Write-Host "Run $_"
    docker compose run --rm --no-deps -e LOAD_TEST=1 api go test -count=1 -v -run TestWebhookLoad ./internal/api
    if ($LASTEXITCODE -ne 0) { throw "Load test failed on run $_" }
}
```

Record each run's throughput, p50, p95, p99, errors and pool wait. For each metric, sort the five values and take the middle one. Keep the range as a measure of variability. Compare future changes using the same Go version, Docker resources, workload and profiling settings.

## 7. Verification checklist

- [ ] All five runs completed 8,000 requests each with zero errors.
- [ ] Throughput and latency medians and ranges are recorded.
- [ ] CPU profile identifies the functions consuming the most CPU.
- [ ] Blocking profile and pool statistics were compared for the same run.
- [ ] Both signature benchmarks reported time and allocations.

# 1. Phase-by-Phase Delivery Plan

Each phase must end with: - Working code. - Automated tests. - Updated
README or phase documentation. - A short explanation of the Go concepts
learned. - A demo or manual verification procedure. - A clear list of
known limitations. - A phase review before starting the next phase.

------------------------------------------------------------------------

# Phase 0 --- Project Bootstrap and Engineering Baseline

## Goals

-   Inspect the development environment and repository.
-   Initialize the Go module.
-   Establish a repeatable local development workflow.
-   Create the initial architecture and decision records.

## Tasks

1.  Check the installed Go version and available tooling.
2.  Initialize `go.mod`.
3.  Create the initial directory structure.
4.  Add a minimal API entry point and a minimal worker entry point.
5.  Add configuration loading and validation.
6.  Add structured logging using `log/slog`.
7.  Add Docker Compose for PostgreSQL only.
8.  Add a Makefile with common commands.
9.  Add a README with setup and run instructions.
10. Add an architecture overview and an initial Architecture Decision
    Record (ADR).

## Go concepts to explain

-   Go modules and package layout.
-   `package main`.
-   `func main`.
-   Structs and configuration.
-   Environment variables.
-   Error handling and error wrapping.
-   Dependency construction and composition.

## Acceptance criteria

-   `go run ./cmd/api` starts the API process.
-   `go run ./cmd/worker` starts the worker process.
-   Invalid configuration produces a clear error and non-zero exit.
-   PostgreSQL starts locally through Docker Compose.
-   `go test ./...` succeeds.
-   `gofmt` has been applied.
-   A new developer can follow the README to run the project.

Do not implement business features in this phase.

------------------------------------------------------------------------

# Phase 1 --- Go Fundamentals and REST API

## Goals

Build the first usable API for managing integrations and receiving
webhooks. Persist data in PostgreSQL.

## Tasks

1.  Define integration and event domain models.
2.  Design and create database migrations.
3.  Implement database connection setup and health checking.
4.  Implement integration creation and retrieval endpoints.
5.  Implement webhook ingestion.
6.  Validate request bodies and required headers.
7.  Add provider webhook signature verification for a simple HMAC-SHA256
    example.
8.  Persist the event and return an appropriate HTTP response.
9.  Add pagination and filtering for event listing.
10. Add unit and HTTP handler tests.

## Suggested endpoints

  Method   Endpoint                          Purpose
  -------- --------------------------------- ------------------------
  `POST`   `/v1/integrations`                Create an integration
  `GET`    `/v1/integrations`                List integrations
  `GET`    `/v1/integrations/{id}`           Get an integration
  `POST`   `/v1/webhooks/{integration_id}`   Receive a webhook
  `GET`    `/v1/events`                      List and filter events
  `GET`    `/v1/events/{id}`                 Get event details
  `GET`    `/health/live`                    Liveness check
  `GET`    `/health/ready`                   Readiness check

## Go concepts to explain

-   Structs, methods, pointers, slices, and maps.
-   Interfaces and implicit interface satisfaction.
-   `net/http`, handlers, middleware, and `httptest`.
-   JSON encoding and decoding.
-   Error values, wrapping, and `errors.Is` / `errors.As`.
-   `context.Context` in HTTP and database operations.
-   SQL parameterization and transaction boundaries.
-   Dependency injection through constructors and explicit wiring.

## Important design requirements

-   Never concatenate untrusted values into SQL.
-   Set request body size limits.
-   Validate content type and JSON structure.
-   Set server read, write, and idle timeouts.
-   Verify webhook signatures using constant-time comparison where
    appropriate.
-   Never log secrets or full sensitive payloads.
-   Use UTC timestamps.
-   Return consistent error responses.
-   Define whether duplicate webhook requests return success, conflict,
    or the previously accepted result.

## Acceptance criteria

-   Integration CRUD works against PostgreSQL.
-   Valid webhook requests are persisted.
-   Invalid signatures and malformed payloads are rejected.
-   Event listing supports pagination and filters.
-   Database failures are handled without leaking internal details.
-   Unit and integration tests cover success and failure cases.
-   API documentation includes example requests and responses.

------------------------------------------------------------------------

# Phase 2 --- Concurrency, Goroutines, Channels, and Worker Pool

## Goals

Learn Go concurrency by implementing a bounded in-process worker pool.
Process accepted events asynchronously.

## Tasks

1.  Define a job type representing an event to process.
2.  Implement a worker pool with a configurable worker count.
3.  Use channels to distribute jobs.
4.  Ensure the number of active workers is bounded.
5.  Add per-job processing timeouts using context.
6.  Handle cancellation and graceful shutdown.
7.  Define what happens to jobs that are queued but not completed during
    shutdown.
8.  Add concurrency-focused tests and benchmarks.
9.  Add basic worker metrics such as jobs started, succeeded, and
    failed.

## Go concepts to explain deeply

-   Goroutines versus operating-system threads.
-   Go scheduler at a conceptual level.
-   G, M, and P model at a useful engineering level.
-   `GOMAXPROCS`.
-   Unbuffered and buffered channels.
-   Channel send, receive, and close semantics.
-   `select`.
-   `sync.WaitGroup`.
-   `sync.Mutex` and `sync.RWMutex`.
-   Data races and the race detector.
-   Context cancellation and deadlines.
-   Goroutine leaks and blocked goroutines.
-   Backpressure and bounded queues.

## Example learning exercise

Process 1,000 jobs with a maximum of 20 workers. Record: - Total jobs
submitted. - Maximum simultaneous jobs. - Successful and failed jobs. -
Total elapsed time. - Behavior when cancellation occurs.

The implementation must not spawn one goroutine per job without a
concurrency limit.

## Acceptance criteria

-   Worker count is configurable.
-   Maximum active workers never exceeds the configured limit.
-   Worker shutdown is graceful within a documented timeout.
-   Cancellation is propagated to job processing.
-   No data races are reported by `go test -race ./...`.
-   Tests cover worker failure, cancellation, queue closure, and
    shutdown.
-   A benchmark or repeatable load test demonstrates the worker pool
    behavior.

------------------------------------------------------------------------

# Phase 3 --- Message Queue, Transactional Outbox, and Reliability

## Goals

Replace the in-process job handoff with durable asynchronous processing
using RabbitMQ. Ensure events are not lost between database persistence
and message publication.

## Tasks

1.  Add RabbitMQ to Docker Compose.
2.  Define durable exchanges, queues, bindings, and routing keys.
3.  Implement a publisher and consumer.
4.  Implement the transactional outbox table and repository.
5.  Write the event and outbox message in the same PostgreSQL
    transaction.
6.  Implement an outbox publisher that safely claims unpublished
    records.
7.  Publish messages with persistent delivery settings.
8.  Use manual consumer acknowledgements.
9.  Acknowledge messages only after the corresponding processing outcome
    is safely recorded.
10. Implement retry scheduling with exponential backoff and jitter.
11. Implement a dead-letter strategy for exhausted messages.
12. Add tests for broker outages, duplicate messages, and process
    restarts.

## Go concepts to explain

-   Interfaces for broker abstractions where useful.
-   Resource lifecycle and connection management.
-   Context-aware operations.
-   Goroutine ownership and shutdown.
-   Mutexes and safe shared state.
-   Error classification: transient versus permanent.
-   Retry loops and timer management.
-   Transaction boundaries and the dual-write problem.

## Reliability requirements

-   A database transaction must atomically persist the event and its
    outbox record.
-   The publisher may publish a message more than once if it crashes
    after publishing but before marking the outbox record as published.
-   Consumers must therefore be idempotent.
-   Do not acknowledge a message before its outcome is durably recorded.
-   Retry only errors classified as retryable.
-   Use bounded retries and a documented dead-letter policy.
-   Add jitter to reduce synchronized retry spikes.
-   Make retry attempts observable.

## Acceptance criteria

-   A webhook event is stored and an outbox record is created
    atomically.
-   An outbox publisher can publish pending records after restart.
-   A worker consumes messages from RabbitMQ.
-   Duplicate deliveries do not cause duplicate business effects.
-   Retryable failures are retried according to policy.
-   Exhausted messages become inspectable dead-letter records/messages.
-   Tests simulate a crash or failure between database commit, publish,
    and outbox status update.

------------------------------------------------------------------------

# Phase 4 --- Idempotency, Redis, Rate Limiting, and Distributed Resilience

## Goals

Make processing safe under duplicate delivery, multiple worker
instances, slow destinations, and temporary infrastructure failures.

## Tasks

1.  Finalize idempotency key generation and uniqueness scope.
2.  Enforce idempotency with PostgreSQL constraints and transactions.
3.  Add Redis for caching only where justified.
4.  Implement a rate limiter for destination-specific limits.
5.  Support multiple worker instances.
6.  Add a distributed coordination mechanism only if a real race
    condition requires it.
7.  Implement circuit breaker behavior for unhealthy destinations.
8.  Add bulkheads or per-destination concurrency limits.
9.  Define event ordering requirements and document limitations.
10. Test behavior during Redis, database, broker, and destination
    outages.

## Go concepts to explain

-   Safe concurrent access.
-   Atomic operations and synchronization.
-   Context propagation across layers.
-   Timeouts and cancellation.
-   Resource limits and backpressure.
-   Error classification.
-   Designing for partial failure.

## Design requirements

-   PostgreSQL constraints are the final authority for durable
    idempotency.
-   Redis must not become the only source of truth for event
    correctness.
-   Define behavior if Redis is unavailable. Do not allow an unlimited
    fallback that overloads PostgreSQL or external providers.
-   Rate limits must be scoped correctly, for example per destination or
    provider account.
-   Circuit breakers must have explicit closed, open, and half-open
    behavior.
-   A circuit breaker must not silently discard durable events.
-   Document whether event ordering is required per integration,
    aggregate, or destination.

## Acceptance criteria

-   Repeated delivery of the same logical event does not duplicate its
    durable effect.
-   Rate limits are enforced under concurrent workers.
-   Destination concurrency can be bounded.
-   Circuit breaker transitions are covered by tests.
-   Redis outage behavior is bounded and documented.
-   Multiple worker instances can process events safely.
-   Operational logs and metrics explain throttling, retries, and
    circuit state.

------------------------------------------------------------------------

# Phase 5 --- Observability, Tracing, Profiling, and Performance

## Goals

Make the system diagnosable and measurable. Establish performance
baselines before attempting optimizations.

## Tasks

1.  Standardize structured logs.
2.  Propagate a correlation ID from incoming request through outbox,
    broker message, worker, and destination request.
3.  Add Prometheus metrics.
4.  Add OpenTelemetry traces.
5.  Create a Grafana dashboard.
6.  Add event lifecycle and delivery-attempt visibility through APIs.
7.  Add pprof endpoints in a protected development or operational
    configuration.
8.  Benchmark important code paths.
9.  Run load tests and identify bottlenecks.
10. Document service-level indicators and operational alerts.

## Suggested metrics

-   HTTP request count, latency, and error rate.
-   Webhook acceptance count.
-   Events pending, processing, succeeded, and failed.
-   Queue depth and oldest message age.
-   Outbox backlog and oldest unpublished record age.
-   Worker active count and processing duration.
-   Delivery attempt count and destination latency.
-   Retry and dead-letter counts.
-   Database connection pool usage.
-   Rate-limited request count.
-   Circuit breaker state.

Avoid high-cardinality metric labels such as raw event IDs, correlation
IDs, customer IDs, or arbitrary URLs. Put those identifiers in logs and
traces instead.

## Go concepts to explain

-   `log/slog` and structured logging.
-   Context propagation.
-   Metrics versus logs versus traces.
-   Profiling CPU, heap, goroutines, and mutex contention.
-   Benchmark design and `go test -bench`.
-   pprof interpretation.
-   Avoiding premature optimization.

## Acceptance criteria

-   One correlation ID can be used to follow an event across the full
    lifecycle.
-   Metrics are available from a Prometheus scrape endpoint.
-   Traces connect API acceptance, queue processing, and destination
    delivery where instrumentation permits.
-   Grafana shows queue backlog, throughput, errors, and latency.
-   A load test report includes workload, environment, throughput,
    latency percentiles, and error rate.
-   At least one bottleneck is investigated with profiling evidence
    rather than guesswork.

------------------------------------------------------------------------

# Phase 6 --- Production Readiness and Deployment

## Goals

Package, deploy, operate, and safely upgrade the system.

## Tasks

1.  Create production-oriented Dockerfiles for API and worker.
2.  Run services as non-root users where practical.
3.  Separate configuration from secrets.
4.  Add startup, liveness, and readiness behavior.
5.  Implement graceful shutdown for HTTP server, workers, database, and
    broker connections.
6.  Add migration execution as a controlled deployment step.
7.  Add CI checks for formatting, tests, lint, and build.
8.  Add deployment documentation.
9.  Add backup and restore guidance for PostgreSQL.
10. Add operational runbooks for common incidents.
11. Test rolling restarts and worker replacement.
12. Perform a final security and reliability review.

## Go concepts to explain

-   Signal handling with `os/signal`.
-   Graceful shutdown with `http.Server.Shutdown`.
-   Resource cleanup and lifecycle ownership.
-   Build flags and reproducible builds.
-   Configuration and secret management.
-   Health checks and readiness semantics.

## Acceptance criteria

-   API and worker images build successfully.
-   Services start with documented configuration.
-   Secrets are not committed or logged.
-   Readiness accurately reflects required dependencies.
-   Shutdown stops accepting new work and completes or safely releases
    in-flight work within a documented deadline.
-   Database migrations are repeatable and deployment-safe.
-   CI runs formatting, tests, lint, and builds.
-   A deployment and rollback procedure is documented.
-   Backup and restore steps are documented and, where possible, tested.

------------------------------------------------------------------------

# 2. Cross-Cutting Quality Requirements

Apply these throughout all phases.

## Code quality

-   Run `gofmt` on Go files.
-   Keep functions focused and names clear.
-   Prefer explicit errors and error wrapping.
-   Avoid global mutable state.
-   Avoid unnecessary abstractions and excessive interfaces.
-   Keep package dependencies acyclic.
-   Keep constructors explicit.
-   Document exported identifiers when appropriate.
-   Use `go vet ./...` and a suitable Go linter when available.

## Testing strategy

Use the appropriate level of test:

-   Unit tests for pure business logic.
-   Handler tests with `httptest`.
-   Repository integration tests against PostgreSQL.
-   Broker integration tests against RabbitMQ.
-   Concurrency tests for worker behavior.
-   Failure-injection tests for partial outages.
-   Benchmarks for performance-sensitive paths.
-   End-to-end tests for critical event lifecycle flows.

Tests must be deterministic. Avoid relying on arbitrary sleeps when
synchronization or controllable clocks can be used.

## Security

-   Verify webhook signatures.
-   Use TLS in production.
-   Validate and limit request bodies.
-   Use parameterized SQL.
-   Store secrets securely and never expose them in API responses.
-   Redact credentials and sensitive payload fields from logs.
-   Apply authentication and authorization to management APIs.
-   Protect metrics and profiling endpoints.
-   Set outbound HTTP timeouts.
-   Restrict destination URLs and consider SSRF protections.
-   Keep dependencies updated and scan them in CI.

## API and data consistency

-   Version public APIs.
-   Use consistent error response formats.
-   Define event status transitions explicitly.
-   Use database constraints for invariants.
-   Define retention and cleanup policies before production.
-   Document pagination behavior and filtering semantics.

# 3. Definition of Done for Every Phase

A phase is complete only when all applicable items below are satisfied:

-   [ ] Requirements are implemented.
-   [ ] Design decisions and trade-offs are documented.
-   [ ] Code is formatted.
-   [ ] Unit tests pass.
-   [ ] Relevant integration tests pass.
-   [ ] Race detector passes for concurrency-related changes.
-   [ ] Failure paths are tested.
-   [ ] README and API documentation are updated.
-   [ ] Example commands or requests are provided.
-   [ ] Important code is explained in learning notes.
-   [ ] Known limitations and follow-up work are recorded.
-   [ ] The phase acceptance criteria are demonstrated.

Do not mark a phase complete merely because the code was generated.

# 4. How to Start

Begin with **Phase 0 only**.

First inspect the current repository and environment. Then report:

1.  What already exists.
2.  What is missing.
3.  The proposed Phase 0 file tree.
4.  Any assumptions or decisions that need approval.
5.  A small ordered task list.

After that, implement Phase 0 in small steps. Explain the Go concepts as
they appear. Run the verification commands and show their actual output
or a concise, accurate summary.

Do not begin Phase 1 until Phase 0 meets its acceptance criteria and I
explicitly approve moving forward.

# 5. Initial Prompt to the AI

Use the following prompt when starting work in an AI coding agent:

> You are my Senior Go Engineer and mentor. Follow
> `GO_INTEGRATION_HUB_AI_PLAN.md` as the project execution contract.
>
> I am an experienced backend developer learning Go through this real
> project. Do not assume I understand Go-specific behavior just because
> I understand backend architecture.
>
> Start with Phase 0 only. Inspect the repository before changing
> anything. Explain the design and Go concepts, implement in small
> steps, add tests, run the relevant checks, and explain the code in
> detail.
>
> Do not skip phases, invent test results, introduce unnecessary
> abstractions, or implement future-phase infrastructure early. Keep the
> project runnable after every meaningful step.
>
> At the end of Phase 0, provide the completion checklist and wait for
> my approval before starting Phase 1.

> Docker is a mandatory part of this project. Maintain a working Docker Compose environment from Phase 0 onward. 
> Infrastructure services must be introduced incrementally according to the phase plan. 
> Explain Docker networking, volumes, health checks, profiles, multi-stage builds, and container lifecycle as they are introduced.
> Never break the existing local development workflow when adding new Docker services.

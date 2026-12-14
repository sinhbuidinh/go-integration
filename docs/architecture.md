# 1. Docker and Local Development Environment

## Phase 0 runtime

The host browser or HTTP client reaches the API through Compose's localhost
port mapping. The API wires its environment configuration, JSON logger, and
HTTP server at startup. `GET /healthz` reports process liveness. The worker
entry point wires logging and waits for a shutdown signal.

PostgreSQL runs as a separate Compose service with its own health check and
data volume. The API and PostgreSQL start independently in Phase 0. Database
connections begin in Phase 1, and a dedicated worker container begins in
Phase 2. See [ADR 0001](adr/0001-development-runtime.md) for the bootstrap
runtime decision.

## 1.1 Objective

Use Docker and Docker Compose as the standard development and local runtime environment for the entire Integration Hub project.

**Every application process and infrastructure dependency introduced by a project phase must run inside Docker during development.** Developers and AI coding agents must not need to install Go, PostgreSQL, RabbitMQ, Redis, or other project runtime dependencies directly on the host machine.

The host machine is used for:
- Editing source code with an IDE.
- Running Docker Compose and Make commands.
- Accessing application APIs and local dashboards through published ports.
- Attaching an IDE debugger to a development container.

The development environment must support:

1. Running all implemented application processes inside Docker.
2. Running all implemented infrastructure dependencies inside Docker.
3. Synchronizing source code through bind mounts.
4. Automatically rebuilding and restarting Go processes when relevant source files change.
5. Debugging the API and Worker with Delve.
6. Reading application logs through Docker Compose.
7. Running Go commands, tests, migrations, and database tools inside containers.
8. Persisting required data across container restarts and recreation.
9. Handling startup dependencies, process termination, and dependency failures.
10. Providing repeatable setup and commands across developer machines and AI coding environments.

Docker must be introduced incrementally alongside the implementation phases. Do not postpone application containerization until Phase 6.

Keep development and production images separate:
- `Dockerfile.dev` is for local development and contains Go and development tools.
- `Dockerfile.api` builds the production API image.
- `Dockerfile.worker` builds the production Worker image.

## 1.2 Application Services by Phase

Every application process must run inside Docker as soon as it is introduced.

| Phase | Services running through Docker Compose |
|---|---|
| Phase 0 | Go API + PostgreSQL |
| Phase 1 | Go API + PostgreSQL |
| Phase 2 | Go API + Go Worker + PostgreSQL |
| Phase 3 | Go API + Go Worker + PostgreSQL + RabbitMQ |
| Phase 4 | Go API + Go Worker + PostgreSQL + RabbitMQ + Redis |
| Phase 5 | All previous services + Prometheus + Grafana |
| Phase 6 | Production-optimized API and Worker images, plus deployment configuration |

The Compose configuration must evolve with the phases. Add a service only when its corresponding phase introduces it. Do not create placeholder services for future phases.

Development requirements:
- Run the API and Worker as separate containers, with independent commands and lifecycle.
- Use a shared development image where appropriate, but use separate Air configurations for API and Worker.
- Use bind mounts to synchronize source code from the host.
- Store the Go module/build caches in named Docker volumes where useful.
- Support interactive shell access to application containers.
- Run tests and migration commands inside containers.
- Support remote debugging with Delve.
- Do not require Go to be installed on the host.

## 1.3 Development Hot Reload and Debugging

The development environment must support automatic rebuilding and restarting when relevant source code changes.

### Hot reload

Use Air (`github.com/air-verse/air`) for Go live reload.

Requirements:
- Install Air inside `Dockerfile.dev`.
- Pin the Air version; do not install an unpinned `@latest` version.
- Mount the repository into the application container.
- Configure Air to watch Go source files and relevant development configuration files.
- Exclude `.git`, `tmp`, `vendor` (unless the project deliberately uses it), generated files, and other irrelevant directories.
- Configure API reload to rebuild and restart only the API process.
- Configure Worker reload to rebuild and restart only the Worker process.
- Preserve database and broker data when application containers restart.
- Ensure bind mounts do not hide Go, Air, Delve, or other tools installed in the image.
- Use polling when filesystem notifications are unreliable, especially with Docker Desktop.

Maintain separate configuration files:
- `.air.api.toml`
- `.air.worker.toml`

Source changes should not require rebuilding the development image. Rebuild the image only when the Go toolchain, pinned development tools, OS packages, or Dockerfile changes.

### Interactive development

Developers must be able to run commands inside application containers.

Examples:

```bash
docker compose exec api sh
docker compose exec worker sh

docker compose exec api go test ./...
docker compose exec worker go test ./...
docker compose exec api go test -race ./...
```

These commands are available once the corresponding service exists. Do not require developers to execute Go commands directly on the host.

### Remote debugging

Use Delve for remote debugging.

Requirements:
- Support debugging the API and Worker independently.
- Document the Delve port and IDE attach configuration for each process.
- Compile debug binaries with debug information and disable optimizations/inlining where required (for example, `-gcflags="all=-N -l"`).
- Bind published debugger ports to `127.0.0.1`; do not expose them to the local network.
- Enable additional Linux capabilities or relaxed security settings only in an explicit development-debug configuration and only when required by the chosen Delve mode.
- Never include or enable remote debugging in production images.
- Ensure the debugger attaches to the actual Go application process, not merely to the Air supervisor.

Air and Delve have different responsibilities: Air watches files and restarts the process; Delve provides breakpoints, variable inspection, and stack inspection. If hot reload and debugging are used together, configure Air to launch the application under Delve, or provide a documented debug mode that does so. Verify that a file change restarts the debugged process and that the IDE can attach again.

Document the workflow for supported IDEs such as VS Code and GoLand in `deployments/debug/README.md`.

### Logging

Write application logs to stdout and stderr using structured logging (`log/slog`).

Developers must be able to inspect logs without entering a container:

```bash
docker compose logs -f api
docker compose logs -f worker
docker compose logs -f postgres
```

Use correlation IDs and event IDs in relevant log records. Never log credentials, webhook secrets, access tokens, or unredacted sensitive payloads.

### Development acceptance criteria

- Editing an API Go file triggers an API rebuild and restart.
- Editing a Worker Go file triggers a Worker rebuild and restart.
- API and Worker reload independently.
- Database and broker data survive application-container restarts.
- Developers can run Go tests inside containers.
- Developers can attach an IDE debugger to the API and Worker.
- Application logs are available through Docker Compose.
- No Go installation is required on the host.
- Normal Go source changes do not require rebuilding the development image.

## 1.4 Docker Compose Structure

Maintain one primary `docker-compose.yml` file for the normal development environment.

The Compose file must contain only services introduced by the current implementation phase. The default `docker compose up -d` command must start the currently implemented, required development services, including the API and PostgreSQL from Phase 0.

Use Compose profiles only for genuinely optional capabilities, such as observability or debugging. Do not put the API or Worker behind a profile that prevents them from starting as part of the normal development environment.

A separate Compose override file is allowed when it provides a clear purpose, such as enabling Delve-specific capabilities and ports without weakening the normal development configuration. Avoid duplicating complete service definitions; use Compose overrides to change only the required settings.

Use predictable Compose service names (`api`, `worker`, `postgres`, `rabbitmq`, `redis`, `prometheus`, and `grafana`). Do not set `container_name` unless a documented technical requirement makes it necessary; fixed container names can prevent multiple project instances from running safely.

## 1.5 Docker Compose Requirements

Every service must have configuration appropriate to its role.

For infrastructure services:
- Use an explicit, deliberately selected image version. Do not use `latest`.
- Configure settings through environment variables or mounted configuration files.
- Add a named volume for data that must survive container recreation.
- Add a health check where supported.
- Use an appropriate restart policy for local development.
- Publish only the ports needed by developers, and bind them to localhost where practical.
- Attach the service to the project network.

Use a dedicated network named `integration-hub-network`.

Named volumes:
- `postgres_data`
- `rabbitmq_data`
- `redis_data` (only if Redis persistence is required by the chosen use case)
- `prometheus_data`
- `grafana_data`

Do not store persistent database or broker data inside the repository directory.

Do not assume every service needs durable storage. Redis is initially a cache/distributed-coordination component; define whether its data is disposable or must persist before enabling its volume and persistence settings.

## 1.6 Environment Configuration

The application must use Docker Compose service names for communication between containers.

The [Phase 0 environment example](../.env.example) lists the current
Compose settings. The example below covers settings for later phases.

```env
APP_ENV=development
APP_PORT=8080
APP_LOG_LEVEL=debug

DB_HOST=postgres
DB_PORT=5432
DB_NAME=integration_hub
DB_USER=app
DB_PASSWORD=change_me

RABBITMQ_HOST=rabbitmq
RABBITMQ_PORT=5672
RABBITMQ_USER=app
RABBITMQ_PASSWORD=change_me
RABBITMQ_VHOST=/

REDIS_HOST=redis
REDIS_PORT=6379
REDIS_PASSWORD=

PROMETHEUS_PORT=9090
GRAFANA_PORT=3000
```

Requirements:
- Provide `.env.example` with all required variables and safe local defaults.
- Ignore the real `.env` file in Git.
- Never commit production credentials or secrets.
- Validate required configuration during application startup.
- Do not hardcode credentials in Go source code.
- Do not use development credentials in production.
- Do not expose secrets through logs or API responses.
- Application containers must use Compose service names, such as `postgres:5432`, `rabbitmq:5672`, and `redis:6379`.
- Never use `localhost` to reach another container from inside an application container.
- Use `localhost` from the host only when connecting to a published container port.
- Do not require developers to switch application configuration manually between host execution and Docker execution. Docker is the supported development runtime.

Use a single documented configuration convention. Prefer a database connection URL or a clearly documented set of database variables; do not maintain conflicting sources of truth.

## 1.7 Docker Compose Profiles and Startup Dependencies

Add infrastructure services progressively:
- PostgreSQL is part of the default environment from Phase 0.
- RabbitMQ is added to the default required environment in Phase 3.
- Redis is added in Phase 4 if the implementation requires it.
- Prometheus and Grafana may use an `observability` profile in Phase 5.
- Delve-specific configuration may use a `debug` profile or a dedicated Compose override file.

Do not put a required dependency behind a profile that is not enabled when its dependent application process starts. Document exact commands for optional profiles.

Implement health checks for PostgreSQL, RabbitMQ, and Redis when those services are introduced. Use `depends_on` with `condition: service_healthy` for initial startup ordering where appropriate.

A healthy dependency at startup does not guarantee it will remain available. The Go application must still implement:
- Database connection timeouts.
- Bounded startup retries with backoff and cancellation.
- Broker reconnection and recovery.
- Appropriate Redis failure handling and fallback behavior.
- Graceful shutdown.
- Clear error reporting when required dependencies are unavailable.

Do not implement unbounded retry loops. Use `context.Context`, deadlines, cancellation, and bounded backoff.

The API should expose a lightweight health endpoint (for example, `/healthz`) once the HTTP server is implemented. Distinguish process liveness from dependency readiness where appropriate. Do not mark the API ready if a required dependency is unavailable.

The Worker should expose a health/readiness signal only when its runtime can report meaningful worker state. Do not add a fake health check that always succeeds.

## 1.8 Docker Development Commands

Provide a Makefile with commands that match the actual Compose configuration.

Suggested targets:

```makefile
.PHONY: up down ps logs logs-api logs-worker restart-api restart-worker \
        shell-api shell-worker test test-race build rebuild \
        migrate-up migrate-down migrate-version debug-up debug-down clean

# Start and stop the current development environment
up:
	docker compose up -d

down:
	docker compose down

ps:
	docker compose ps

# Logs
logs:
	docker compose logs -f

logs-api:
	docker compose logs -f api

logs-worker:
	docker compose logs -f worker

# Manual restart (Air handles normal source-code reload)
restart-api:
	docker compose restart api

restart-worker:
	docker compose restart worker

# Interactive shells
shell-api:
	docker compose exec api sh

shell-worker:
	docker compose exec worker sh

# Tests
test:
	docker compose exec api go test ./...

test-race:
	docker compose exec api go test -race ./...

# Image build
build:
	docker compose build

rebuild:
	docker compose build --no-cache api worker

# Database migrations
migrate-up:
	docker compose exec api sh -c 'migrate -path migrations -database "$$DATABASE_URL" up'

migrate-down:
	docker compose exec api sh -c 'migrate -path migrations -database "$$DATABASE_URL" down 1'

migrate-version:
	docker compose exec api sh -c 'migrate -path migrations -database "$$DATABASE_URL" version'

# Debug environment
debug-up:
	docker compose -f docker-compose.yml -f deployments/docker/docker-compose.debug.yml up -d

debug-down:
	docker compose -f docker-compose.yml -f deployments/docker/docker-compose.debug.yml down

# Destructive cleanup: removes named volumes and their data
clean:
	docker compose down -v
```

The migration targets above assume `golang-migrate` CLI is selected and available in the development image, and that `DATABASE_URL` is configured inside the API container. If another migration tool is selected, update these commands and document the exact replacement. Do not leave placeholder commands in the Makefile.

The AI must ensure every target refers to a service and file that actually exists in the current phase. If a target depends on a service not yet introduced (for example, `worker` in Phase 0), add that target when the service is implemented rather than leaving a broken command.

Command behavior:
- `up` starts all currently implemented default development services.
- `restart-api` and `restart-worker` are manual restart commands, not substitutes for Air.
- `build` builds configured images.
- `rebuild` rebuilds images without cache; it is not needed for ordinary Go source changes.
- `clean` removes persistent volumes and can permanently delete local data. It must be clearly documented as destructive.
- `debug-up` and `debug-down` must match the actual debug Compose override.
- Do not use `docker compose down -v` during normal development or routine testing.

## 1.9 Database Migration Management

Use version-controlled database migrations.

Requirements:
- Store migration files in the repository.
- Choose one migration tool and document the decision. The initial default is `golang-migrate`.
- Run migrations through a containerized command; do not require migration tooling on the host.
- Provide commands to apply migrations, roll back one migration where safe, and inspect the current migration version.
- Do not run migrations automatically every time an API or Worker container restarts.
- Run migrations as an explicit development or deployment operation.
- Document rollback limitations for migrations that cannot be safely reversed.
- Ensure migration execution is safe against accidental concurrent execution, using the migration tool's locking/serialization behavior or an explicit deployment safeguard.

The Makefile commands in Section 1.8 are the initial implementation contract for `golang-migrate`. The AI must verify the CLI, migration path, and database URL are available in the container before marking the targets complete.

## 1.10 Development and Production Docker Images

### Development image

`deployments/docker/Dockerfile.dev` must:
- Use a Go image version compatible with the repository's `go.mod` Go version.
- Pin the base image and development tool versions deliberately.
- Install Go, Air, Delve, and the selected migration CLI.
- Keep tools in paths that are not hidden by the source bind mount.
- Support running as a non-root user where practical; document any specific debugging requirement that needs different permissions.
- Be suitable for both API and Worker development commands.
- Avoid installing unnecessary tools.

Use separate Air configuration files for API and Worker. The API and Worker should share the development image where practical, but each must have its own Compose service and process lifecycle.

### Production images — Phase 6

Create separate production Dockerfiles for API and Worker.

Requirements:
- Use multi-stage builds.
- Compile the Go binaries in a builder stage.
- Use a minimal runtime image appropriate for the application's runtime needs.
- Run as a non-root user.
- Do not include source code, Go compiler, Air, Delve, or development-only dependencies in the final image unless a documented runtime requirement exists.
- Support environment-based runtime configuration.
- Handle SIGTERM and SIGINT and shut down gracefully.
- Expose only required application ports.
- Keep API and Worker images independently buildable.
- Use the same application codebase with different entry points.

The AI must explain:
- Why multi-stage builds are useful.
- How Go binaries are compiled.
- The difference between build-time and runtime configuration.
- Why containers should run as non-root.
- How graceful shutdown works inside Docker.

Do not defer development containerization to Phase 6. Phase 6 is for production image hardening and deployment configuration.

## 1.11 Docker Security Requirements

- Never commit secrets.
- Avoid privileged containers.
- Avoid host networking unless explicitly justified.
- Do not mount the Docker socket into application containers.
- Use read-only filesystems where practical and compatible with the process.
- Drop unnecessary Linux capabilities.
- Run application containers as non-root where practical.
- Keep base images and dependencies maintained.
- Do not expose PostgreSQL, RabbitMQ management UI, Redis, Prometheus, or Grafana publicly.
- Bind development-only published ports to localhost where practical.
- Bind Delve ports to localhost only.
- Do not enable remote debugging in production.
- Use separate development and production configurations; do not weaken production security to make local debugging easier.
- Redact secrets and sensitive payload fields from logs.

## 1.12 Docker Testing and Verification

For every Docker-related change, the AI must:

1. Validate the Compose configuration.
2. Build images when applicable.
3. Start the services required by the current phase.
4. Check container status and health.
5. Verify application-to-dependency connectivity.
6. Inspect logs when failures occur.
7. Verify persistence after container recreation for services that require persistence.
8. Verify hot reload by changing a Go source file and observing the corresponding process restart.
9. Verify that API and Worker can restart independently once both exist.
10. Verify the documented test, migration, and debugging commands.
11. Document commands executed and actual results. Never claim a check passed if it was not run.

Useful commands:

```bash
docker compose config
docker compose ps
docker compose logs -f
docker compose exec postgres pg_isready
docker compose down
docker compose up -d
```

Run the persistence test without deleting volumes:

```bash
docker compose down
docker compose up -d
```

Do not use `docker compose down -v` during normal development or testing unless deletion of all named-volume data is explicitly intended.

## 1.13 Docker Development Acceptance Criteria

### Containerization
- [ ] Go API runs inside Docker from Phase 0.
- [ ] Go Worker runs inside Docker from Phase 2.
- [ ] Every infrastructure service runs inside Docker when introduced.
- [ ] No Go installation is required on the host.
- [ ] API and Worker use the same development image where appropriate, with separate commands and lifecycle.

### Hot reload
- [ ] Air is configured for the API.
- [ ] Air is configured for the Worker when introduced.
- [ ] API source changes trigger API rebuild and restart.
- [ ] Worker source changes trigger Worker rebuild and restart.
- [ ] API and Worker restart independently.
- [ ] Ordinary source changes do not require rebuilding the development image.
- [ ] Go module/build caches persist in Docker volumes where configured.

### Debugging and logs
- [ ] API supports Delve debugging.
- [ ] Worker supports Delve debugging when introduced.
- [ ] IDE attach instructions are documented.
- [ ] Debugger ports are bound to localhost only.
- [ ] Debugging tools and settings are excluded from production images.
- [ ] Application logs are available through Docker Compose.
- [ ] Logs contain useful correlation identifiers and do not expose secrets.

### Developer experience
- [ ] Developers can access application shells.
- [ ] Developers can run Go tests inside containers.
- [ ] Developers can execute migrations inside containers.
- [ ] Makefile commands work for the services implemented in the current phase.
- [ ] No required command is left as a placeholder.

### Reliability and persistence
- [ ] Infrastructure health checks are configured where supported.
- [ ] Application startup handles dependencies that are not ready.
- [ ] Runtime dependency failures are handled after startup.
- [ ] PostgreSQL data survives container recreation.
- [ ] RabbitMQ data survives container recreation when durable broker state is required.
- [ ] Redis persistence behavior matches its documented purpose.
- [ ] Application shutdown is graceful.
- [ ] No destructive migration runs automatically on container restart.
- [ ] Normal development commands do not delete persistent volumes.

### Production readiness
- [ ] API has a dedicated production Dockerfile.
- [ ] Worker has a dedicated production Dockerfile.
- [ ] Production images use multi-stage builds.
- [ ] Production containers run as non-root.
- [ ] Production images exclude Air, Delve, and development-only tools.
- [ ] API and Worker handle SIGTERM and SIGINT gracefully.

The AI must verify these criteria with actual commands and record the results. Creating configuration files alone is not proof that a criterion has been satisfied.

# 2. Technology Choices

Use these defaults unless the repository or a documented constraint requires a change.

| Area | Initial choice | Notes |
|---|---|---|
| Language | Go | Select and pin a Go toolchain version compatible with `go.mod`; it is provided by the development container, not required on the host. |
| HTTP server | `net/http` | Learn and use the standard library first. |
| Router | `chi` | Keep routing lightweight. |
| Database | PostgreSQL | Source of truth for events and configuration. |
| Database access | `pgx` or `sqlc` | Prefer explicit SQL; explain the choice before adding an ORM. |
| Migrations | `golang-migrate` | Use versioned migrations and containerized migration commands. |
| Cache / distributed coordination | Redis | Introduce only when required. |
| Message broker | RabbitMQ | Use durable queues and explicit acknowledgements. |
| Testing | `testing`, `httptest` | Add Testcontainers only when integration tests need dependencies outside the standard Compose workflow. |
| Logging | `log/slog` | Use structured logs. |
| Metrics | Prometheus | Use for operational metrics. |
| Tracing | OpenTelemetry | Introduce instrumentation when the relevant application flows exist. |
| Local environment | Docker Compose | All application processes and dependencies run in containers. |
| Hot reload | Air | Watch and restart Go processes in development containers. |
| Debugging | Delve | Remote debugging in development only. |
| CI | GitHub Actions or the repository's existing CI | Format, test, lint, and build. |

Do not introduce all dependencies at the beginning. Add each one in the phase where it is needed and explain why.

# 3. High-Level Architecture

Start with a **modular monolith plus a separate Worker process**. Keep module boundaries clear without prematurely splitting the application into microservices.

```text
External Providers
       |
       v
Go API Server
  - Authentication
  - Webhook receiver
  - Input validation
  - Integration management
       |
       v
PostgreSQL
  - integrations
  - events
  - outbox_messages
  - delivery_attempts
       |
       v
Outbox Publisher (part of the background processing runtime)
       |
       v
RabbitMQ
       |
       v
Go Worker Pool
  - Consume messages
  - Load event
  - Check idempotency/state
  - Transform payload
  - Deliver to destination
  - Retry / dead-letter
       |
       v
External Destinations

Supporting components:
- Redis: caching and distributed rate limiting when introduced
- Prometheus: metrics
- OpenTelemetry: traces
- Structured logs: correlation_id and event_id
```

The outbox publisher must have an explicitly documented runtime owner. Keep it within the Worker/background-processing runtime unless a separate process is justified by measured operational needs. Do not imply a separate deployable process unless one is actually implemented.

## Architectural rules

- PostgreSQL is the source of truth for durable event state.
- A webhook should be acknowledged only after its event has been durably persisted.
- Use the transactional outbox to avoid the database-write/message-publish dual-write problem.
- Assume message delivery is **at least once**. Consumers must be idempotent.
- Do not claim exactly-once processing.
- Use bounded concurrency and explicit timeouts.
- Use `context.Context` for request-scoped cancellation and deadlines.
- Avoid unbounded goroutine creation.
- External HTTP calls must have timeouts and bounded response handling.
- Keep provider-specific behavior behind small, meaningful interfaces.
- Do not create an interface for every struct. Introduce interfaces where they enable substitution, isolation, or testing.

# 4. Suggested Repository Structure

Adjust this structure only when there is a clear reason. Explain any deviation.

```text
golang-integration/
├── cmd/
│   ├── api/
│   │   └── main.go
│   └── worker/
│       └── main.go
├── internal/
│   ├── integration/
│   ├── event/
│   ├── delivery/
│   ├── worker/
│   ├── connector/
│   ├── queue/
│   ├── outbox/
│   ├── middleware/
│   ├── config/
│   └── observability/
├── migrations/
├── deployments/
│   ├── docker/
│   │   ├── Dockerfile.dev
│   │   ├── Dockerfile.api
│   │   ├── Dockerfile.worker
│   │   └── docker-compose.debug.yml
│   ├── prometheus/
│   │   └── prometheus.yml
│   └── debug/
│       └── README.md
├── docs/
│   ├── architecture.md
│   ├── api.md
│   ├── decisions/
│   └── learning-notes/
├── scripts/
├── .air.api.toml
├── .air.worker.toml
├── .dockerignore
├── .gitignore
├── .env.example
├── docker-compose.yml
├── Makefile
├── go.mod
└── README.md
```

Keep business logic in `internal` packages. Keep `cmd` entry points small: load configuration, initialize dependencies, wire components, start the process, and handle graceful shutdown.

The debug Compose override is optional and should be added only when the normal Compose configuration cannot safely express the required Delve settings.

# 5. Domain Model — Initial Proposal

Refine the model during Phase 1 and document decisions.

## Integration

- `id`
- `name`
- `provider`
- `webhook_secret` (store securely; never return it in normal API responses)
- `status`
- `created_at`
- `updated_at`

## Event

- `id`
- `integration_id`
- `provider_event_id` (nullable if the provider does not supply one)
- `event_type`
- `idempotency_key`
- `correlation_id`
- `payload` (JSONB)
- `status`
- `attempt_count`
- `next_attempt_at`
- `last_error`
- `received_at`
- `processed_at`
- `created_at`
- `updated_at`

## Outbox message

- `id`
- `aggregate_type`
- `aggregate_id`
- `message_type`
- `payload`
- `status`
- `created_at`
- `published_at`

## Delivery attempt

- `id`
- `event_id`
- `destination_id`
- `attempt_number`
- `request_metadata` (redacted; do not store secrets)
- `response_status`
- `response_excerpt` (bounded and sanitized)
- `error_message`
- `started_at`
- `finished_at`

Use database constraints and indexes to enforce invariants. For example, define the correct uniqueness scope for an idempotency key. Do not assume a provider event ID is globally unique across all integrations.

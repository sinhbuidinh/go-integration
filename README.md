# Go Integration Hub

[Điều phối task ngày và đêm bằng Docker](.orchestrator/README.md) · [Kết quả kiểm thử và ví dụ đầu ra](.orchestrator/TEST_RESULTS.md)

[Phase 6 deployment, rollback, backup and incident runbooks](docs/deployment.md)

[Phase 5 monitoring, tracing, profiling and load report](docs/observability.md)

Phase 4 adds optional HTTP delivery with shared destination limits and circuit breakers. The hub connects [signed webhooks and event queries](docs/api.md) to a [RabbitMQ worker](docs/worker.md) through a PostgreSQL transactional outbox. See the [phase plan](docs/plan.md), [architecture](docs/architecture.md), and [bootstrap decision](docs/adr/0001-development-runtime.md).

**Contents · 3 sections**

1. [Run with Docker](#1-run-with-docker)
2. [Edit, test, and stop](#2-edit-test-and-stop)
3. [Run either Go command](#3-run-either-go-command)

## 1. Run with Docker

Use Docker with Linux containers and the Compose plugin. Run these commands from the repository root.

```sh
docker compose up -d --build --wait
docker compose run --rm api migrate -path migrations -database postgres://postgres:5432/?sslmode=disable up
docker compose ps
docker compose logs --tail 30 api worker postgres
curl http://127.0.0.1:8080/health/ready
docker compose exec postgres pg_isready -h 127.0.0.1 -U integration_hub -d integration_hub
```

On Windows use `curl.exe` in PowerShell. The HTTP response body is `{"status":"ok"}`. Compose waits for an HTTP response from the API and for PostgreSQL to accept connections. The first API compile can take longer than PostgreSQL startup. Follow `docker compose logs -f api` to see Air compile and start the program.

If the selected Buildx worker fails to connect and `docker buildx ls` shows a working builder named `default`, run `docker compose build --builder default` followed by `docker compose up -d --no-build --wait`. This selects the builder for that build only.

Defaults work without an environment file. To change published ports, logging, or local database credentials, copy [.env.example](.env.example) to `.env`. The example password is for local development. PostgreSQL initializes its user and database on an empty data volume. Changing those environment variables later requires updating the existing database separately.

The API listens on port 8080 inside its container. `API_PORT` controls the localhost port on the host. A container on the Compose network can reach PostgreSQL at `postgres:5432` through Docker service discovery. A host client uses `127.0.0.1` and the published `POSTGRES_PORT`.

## 2. Edit, test, and stop

```sh
docker compose exec api sh
docker compose run --rm --no-deps api gofmt -w cmd internal
docker compose run --rm --no-deps api go test ./...
docker compose run --rm --no-deps api go test -race ./...
docker compose run --rm --no-deps api go vet ./...
docker compose down
```

Exit the interactive shell before running the later commands. GNU Make users can use `make up`, `make shell`, `make fmt`, `make test`, `make race`, `make vet`, `make logs`, and `make down`.

The repository bind mount lets Air see host edits. Air polls for application Go and module file changes, compiles into `tmp/`, and restarts the API process inside the running container. Restart the API service after changing its Air configuration. Recreate the service after changing its Compose environment. Rebuild the image after changing the toolchain or development tools.

Named volumes keep PostgreSQL data and Go caches across `docker compose down` and subsequent startup. `down` removes containers and the project network. `stop` leaves containers available for `start`. The init process forwards termination to Air, which interrupts its child and allows it time to exit. PostgreSQL runs on its own lifecycle when the API reloads.

## 3. Run either Go command

With Go 1.25 or later installed on the host, run either command in its own terminal. Press Ctrl+C to stop it.

```sh
go run ./cmd/api
go run ./cmd/worker
```

You can also run the worker from the development image with `docker compose run --rm --no-deps api go run ./cmd/worker`. The worker logs startup and waits for a shutdown signal. Use a different `HTTP_PORT` if the Compose API has already published port 8080.

The Go processes read environment variables directly. Compose reads `.env` for interpolation. For host Go execution, set values in your shell.

| Variable | Applies to | Host default |
| --- | --- | --- |
| `HTTP_HOST` | API | `127.0.0.1` |
| `HTTP_PORT` | API | `8080` |
| `LOG_LEVEL` | Both commands | `INFO` |

Use `DEBUG`, `INFO`, `WARN`, or `ERROR` for `LOG_LEVEL`. An explicitly empty application setting is invalid. Startup failures are emitted as structured JSON on stderr and exit with status 1.

For breakpoints and IDE attachment, see the [Delve workflow](deployments/debug/README.md).

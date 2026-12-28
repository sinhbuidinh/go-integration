# Phase 6 local verification

From the repository root, Docker Desktop with Linux containers and Go 1.25.14 in the development image were used. No host Go installation was required.

## Checks passed

The following ran inside the development image with TEST_POSTGRES=1 and TEST_AMQP_URL pointing at a disposable phase3_test vhost. Formatting produced no filenames. The Go commands exited successfully.

```sh
gofmt -l cmd internal
go test -race -count=1 ./...
go vet ./...
go build ./...
```

PowerShell release checks used these image names and commands.

```powershell
foreach($role in 'migrate','worker','api'){docker build -q -f Dockerfile.$role -t p6$role .}
docker run --rm --entrypoint id p6api
docker run --rm --entrypoint id p6worker
powershell.exe -NoProfile -ExecutionPolicy RemoteSigned -File ./deployments/verify.ps1 -Prefix p6
docker run --rm -v "${PWD}:/repo:ro" -w /repo rhysd/actionlint:1.7.7 .github/workflows/ci.yml
git diff --check
```

Both runtimes reported UID and GID 65532. All four migrations applied, then the second run reported no change. Overlapping pairs passed readiness, exited cleanly on Docker stop and processed 200 events in aggregate. During the RabbitMQ outage worker readiness returned 503 while worker liveness and API readiness returned 200. Worker readiness recovered after restart. A custom-format dump restored into a new database with 200 processed events.

The production Compose file also passed a separate start and stop check using local image tags, per-service raw env files, disposable PostgreSQL and RabbitMQ containers attached to the project network, and host port 18086. The migration job exited successfully. Both Docker health checks passed and curl returned healthy JSON.

## Review scope

The drill used temporary credentials, plaintext isolated networking and synthetic events without a remote destination. It verifies replica overlap, process exit codes and final stored state. It does not establish uninterrupted proxy traffic, exactly-once external effects, production TLS trust or recovery objectives. Hosted CI was not run. Follow the [release and security checklist](../deployment.md) before deployment.

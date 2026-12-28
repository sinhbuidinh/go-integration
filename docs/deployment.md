# Phase 6 deployment and recovery

## Release boundary

Use Linux containers and modern Docker Compose with raw env file support. Provide persistent PostgreSQL 16 and RabbitMQ 4 independently. The production file publishes only the API on host loopback. Put an authenticated TLS proxy in front of it. Allow external POST requests only to intended webhook paths. Restrict all management and event routes to authorized operators. They expose sensitive data and have no built-in operator authentication. Restrict worker egress to approved destinations and infrastructure. Keep diagnostics private.

Build from a clean checkout. Each Dockerfile builds one executable. The Go builder resolves modules using go.sum. CGO_ENABLED=0 removes the libc dependency, -trimpath removes machine paths, -buildvcs=false suppresses local VCS metadata and -s -w strips debugging data. Only the binary and CA bundle cross into Alpine. The migration image includes SQL and the pinned migration CLI. UID 65532, dropped capabilities and a read-only filesystem limit writes. Base tags can move. For reproducible releases pin reviewed base digests, record the source revision and promote the same built images by immutable registry tag or digest. Scan images before promotion.

## Configuration

Keep the deployment environment separate from the development .env. Set RELEASE to an immutable version and HUB_IMAGE to a registry prefix such as registry.example.org/team/hub. SECRET_DIR points to a protected directory outside the checkout. Mount or provision the following raw KEY=value files through the deployment secret manager. Use unquoted single-line values. Docker administrators can inspect container environments. Never share rendered Compose output.

* Each of api.env, worker.env and migrate.env needs PGHOST, PGPORT, PGDATABASE, PGUSER, PGPASSWORD and PGSSLMODE=verify-full. Use a trusted server certificate and set PGSSLROOTCERT=/etc/ssl/certs/ca-certificates.crt. Mount a private CA if required. Use separate database identities. Only the migration identity needs DDL. Grant application roles schema usage, required table DML and sequence usage including future tables.
* api.env also needs WEBHOOK_KEY, exactly 32 random printable bytes (e.g. output of openssl rand -hex 16). Preserve the same value across replicas, upgrades and recovery. Changing it requires re-encrypting stored secrets.
* worker.env also needs AMQP_URL with amqps, URL-encoded credentials and a dedicated vhost with configure, write and read rights. Allow durable quorum queues. Never use development passwords.
* Ordinary settings include API_PORT (host port), LOG_LEVEL, WORKER_COUNT (1–64) and JOB_TIMEOUT (positive Go duration). Leave HTTP_HOST, HTTP_PORT and METRICS_ADDR at image defaults for the built-in probes. Keep ENABLE_PPROF off.

## Deploy and roll back

Run on a trusted host with these environment variables exported. Use an empty env file to avoid loading development defaults.

```sh
dc() { docker compose --env-file /dev/null -f docker-compose.prod.yml -p "hub-$SLOT" "$@"; }
export SLOT=green API_PORT=18080
dc --profile release config -q
dc --profile release build
# For prebuilt registry artifacts use dc --profile release pull instead of build.
dc run --rm migrate && dc up -d --no-build --wait --wait-timeout 120 api worker
curl -fsS http://127.0.0.1:18080/health/ready
```

Take a backup first. Serialize deployments. The one-shot migrate job uses postgres:/// to read PG variables without passwords in argv. It takes a migration lock and records schema_migrations. Require version 4 and dirty=false for this release. A second up is a no-op. Never edit applied migrations. For incompatible changes expand first, backfill, upgrade all processes and remove obsolete columns in a later release.

Keep blue running on a different port until green passes readiness and a signed test webhook reaches its expected final state. Both worker sets consume immediately, so require compatible messages and schema before starting green. Switch the proxy to green, drain blue and run the following with the old slot's environment.

```sh
export SLOT=blue API_PORT=18081
dc stop api worker
```

For rollback start the previous compatible images using their saved RELEASE, slot, credentials and port. Verify readiness, switch traffic back and stop the faulty slot. Keep additive schema changes. If incompatible, stop writers, reconcile external deliveries and restore a verified snapshot into a separate database before cutover. Avoid automatic down migrations.

## Lifecycle walkthrough

* internal/bootstrap.Main uses signal.NotifyContext to translate SIGTERM or Ctrl+C to cancellation. Exec-form entrypoints receive signals directly. A 10-second process watchdog bounds even stuck pool cleanup. Compose allows 15 seconds before forced termination.
* cmd/api.run owns the HTTP listener and pool. Shutdown closes listeners and waits five seconds for requests, then Close interrupts remaining connections. Clients should retry uncertain commits with the original event ID.
* cmd/worker.run cancels both sessions. session closes the underlying socket on cancellation, releasing unacknowledged messages. The worker waits up to five seconds for tasks and pool closure. Diagnostics stop and telemetry flush gets up to three seconds. Confirmed publishes with uncertain commits can repeat. Leases expire and downstream systems must deduplicate retries.
* GET /health/startup and /health/live report listener availability independently of upstream outages. GET /health/ready checks schema access with a bounded query. The API on 8080 can buffer through broker outages. Worker probes on loopback 9091 also require both AMQP channels. Health uses atomic pointers published after confirms and consumer registration and cleared on return. Detection follows broker heartbeats. Readiness cannot prove writes or downstream delivery. Monitor backlog separately. Docker marks failures unhealthy without automatically restarting an otherwise running process.

## Backups and incidents

Schedule encrypted off-host backups with retention and restore drills matched to recovery objectives. Use continuous WAL archiving for point-in-time recovery where required. Keep database credentials in a protected password file. Preserve role grants and the webhook key separately. From a trusted PostgreSQL client with PG connection settings pointing at the source run

```sh
umask 077
pg_dump -Fc -f hub.dump "$PGDATABASE"
pg_restore -l hub.dump
createdb hub_restore_check
pg_restore --exit-on-error --no-owner --no-acl -d hub_restore_check hub.dump
psql -d hub_restore_check -c 'TABLE schema_migrations' -c 'SELECT status,count(*) FROM events GROUP BY status'
```

Verify counts against the snapshot, permissions and webhook decryption in isolation. Reapply grants before use. Never connect a drill to live destinations. A database restore does not restore RabbitMQ. Before resuming writers reconcile published pending events against the surviving queue and downstream receipts. Republish only reviewed missing attempts with the same identifiers.

| Symptom | Operator response |
| --- | --- |
| Readiness fails | Check DNS, TLS, credentials, connection limits and schema version. For workers inspect both broker sessions and queue permissions. Leave liveness independent. |
| Dirty migration | Halt rollout, inspect actual DDL and backups. Repair or restore under maintenance. Only set migration metadata after confirming the exact schema. |
| Outbox age rising | Check broker disk alarms, confirms and routing. Restore connectivity, then watch backlog drain. Never purge the queue. |
| Repeated delivery failures | Inspect destination health, circuit state and attempt history. Reconcile ambiguous successes before replay. |
| Shutdown exceeds deadline | Check blocked handlers, pool usage and external timeouts. Verify redelivery and lease expiry before increasing concurrency. |
| Credential exposure | Restrict access, revoke affected credentials, provision replacements and roll both slots. Preserve access to encrypted records during key rotation. |

## Exercise and review

Build all three images with docker build -f Dockerfile.ROLE -t hub-ROLE . for api, worker and migrate. Run `./deployments/verify.ps1` in PowerShell with Docker access. It creates isolated short-lived services, checks repeated migrations, overlaps replicas, checks 200 stored events, interrupts RabbitMQ, checks recovery and restores a dump. It does not exercise a production proxy or remote destination.

1. Why can the API remain ready when RabbitMQ stops?
2. What happens if a publish succeeds and the transaction commit fails?
3. Why does a database backup also require separate key recovery?
4. Which schema changes would prevent an application rollback?

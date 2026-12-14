# ADR 0001 — Phase 0 development runtime

**Status** Accepted for Phase 0

The project needs repeatable local startup and separate executable entry points for HTTP and future background work. The phase plan specifies a worker entry point and PostgreSQL infrastructure. The architecture specifies a Compose API service in Phase 0 and a dedicated worker service in Phase 2.

Compose defaults to the API and PostgreSQL. The API and worker use the Go standard library and can run directly on the host. The shared development image installs pinned Air and Delve versions. The debug override publishes the debugger port only when explicitly enabled. PostgreSQL owns a named data volume and exposes a Docker health check. The API liveness handler checks that its own HTTP process responds. Database connection handling begins with Phase 1.

Host-only Go with Compose PostgreSQL would be smaller and would require each contributor to install Go. Running PostgreSQL and the API in Compose gives a shared Go toolchain and live reload, with an image build on first use. A single binary with API and worker subcommands would share distribution, while two `package main` directories let Go build and start each process independently.

The bootstrap module path is `integration-hub`. If the repository receives a canonical remote path, update the module path and internal imports together.

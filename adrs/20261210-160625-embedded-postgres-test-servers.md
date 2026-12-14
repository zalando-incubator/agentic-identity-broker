# Embedded PostgreSQL for Go Tests

**Status**: Accepted
**Date**: 2026-12-10
**Issue**: [#677](https://github.com/zalando-incubator/agentic-identity-broker/issues/677)
**Supersedes in part**: `20261204-150000-postgres-only-storage` §4, only these parts:
- The shared PostgreSQL container for integration and E2E suites, and the image that `build/docker/Dockerfile.postgres` pins for Go tests.
- The CI pre-pull of the PostgreSQL image for PostgreSQL-backed suites.
- The `tests/postgresimage` version check.
- The consequence that backend and frontend E2E tests require Docker.

The migrated template database, the clone for each test, and all other parts of that ADR stay binding.

## Context

Every PostgreSQL-backed Go test started a Docker container through testcontainers. Three results followed:

- A local machine without Docker skipped these tests. A reader can mistake a skip for a pass.
- The agentic workflow sandbox has no Docker socket. A Spec Kit implementation run could not execute the suites that verify its own change. It deferred them to a separate CI dispatch.
- Six CI jobs pulled the PostgreSQL image before they ran.

`github.com/fergusstrange/embedded-postgres/v2` starts a real PostgreSQL server as a child process of the test. It needs no container runtime.

### Spike result

The spike ran in a Linux amd64 container as `root`, with no Docker daemon.

- PostgreSQL 17.11 (`server_version_num` 170011) started in approximately 1.4 seconds under a non-root account.
- All 53 migrations applied through the `psql` of the distribution.
- The distribution contains `uuid-ossp` 1.1, and `uuid_generate_v4()` works.
- The distribution contains `psql`, `createdb`, and `dropdb`.
- The module pins the PostgreSQL archive by SHA-256 in its own source. It verifies the downloaded supervisor binary only against a `checksums.txt` file from the same GitHub release. That check does not protect against a changed release.
- No PostgreSQL process remained after the test process ended.
- The cache uses approximately 116 MB.

## Decision

### 1. One way to start PostgreSQL in Go tests

- Go tests start PostgreSQL only through `tests/postgrestest`. The package starts embedded PostgreSQL on `127.0.0.1` with a free port.
- There is no external database URL, no mode switch, and no fallback to a container.
- Docker stays for the containers that are not PostgreSQL: agentgateway and the AWS emulator.
- Docker Compose, the Helm chart validation, and native local development keep the image that `build/docker/Dockerfile.postgres` pins.

### 2. Version, locale, and server settings

- `tests/postgrestest` selects PostgreSQL 17 explicitly. After the start, it reads `server_version_num` and fails if the major version is not 17.
- A test in `tests/postgrestest` fails if the embedded major version, the image in `build/docker/Dockerfile.postgres`, the Helm chart's `postgresql.operator.version`, and the grants client image differ. The `tests/postgresimage` package is removed.
- The cluster uses locale `C`, encoding `UTF8`, and time zone `UTC` on every platform.
- The E2E suites keep `max_connections=400`, `fsync=off`, `synchronous_commit=off`, and `full_page_writes=off`. Integration packages use the PostgreSQL defaults.

### 3. Tests do not use the network

- A test never downloads PostgreSQL. It reads the distribution from the local cache in offline mode.
- `just postgres-prefetch` fills the cache. The recipe downloads the distribution, which the module verifies against its pinned SHA-256.
- The recipe builds the supervisor from the module source that `go.sum` pins. Tests do not use the supervisor binary from the GitHub release.
- The recipes that start PostgreSQL depend on `just postgres-prefetch`. The recipe does no work when the cache is complete.
- The cache is the default of the module: `embedded-postgres/v2` in the user cache directory.

### 4. No skip when PostgreSQL cannot start

- A PostgreSQL-backed test fails when PostgreSQL cannot start. The failure gives the cause.
- If the cache is incomplete, the failure names `just postgres-prefetch`.
- The `-short` skip stays.

### 5. Root callers

- PostgreSQL does not start as `root`. A `root` caller sets `TEST_POSTGRES_RUN_AS` to the name of a non-root account. The server process then runs as that account.
- If the caller is `root` and the variable is empty, the start fails and names the variable.
- A caller that is not `root` ignores the variable.

### 6. Server and database lifetime

- Each integration test process starts one server. Each E2E suite starts one server and shares its connection data with the Ginkgo workers through `E2E_SHARED_POSTGRES_JSON`.
- The first use applies all migrations to a template database. Each test clones the template and drops its clone on cleanup.
- Database administration uses `psql`, `createdb`, and `dropdb` from the embedded distribution on the host.
- A scenario gets a server of its own only when it needs server-wide state. The SC-004 ledger measurement is the only such scenario, because it measures with durable default settings. The storage-fault scenarios change only their own database and use a database on the suite server.

### 7. Recipes and labels

- `just test-integration-postgres` runs the packages that need only PostgreSQL. It needs no Docker.
- `just test-integration-infra` runs `tests/integration/infra/`, which also starts the AWS emulator with Docker.
- In `tests/e2e/`, the `docker` label marks only the agentgateway policy scenario. The other scenarios that had the label run in `just test-e2e-backend`.

### 8. CI and agentic workflows

- CI jobs do not pull the PostgreSQL image for Go tests. They restore the embedded PostgreSQL cache, keyed by operating system, architecture, and module version, and run `just postgres-prefetch`.
- The agentic workflows restore the cache and run `just postgres-prefetch` before the sandbox starts. Inside the sandbox, an implementation run executes the PostgreSQL-backed suites. It defers only the suites that need another container.
- The agentic workflows only restore the cache. They do not save it, because the agent can write to the cache directory.
- In the Spec Kit phases that run the suites, a prefetch failure stops the run. In `repo-assist`, it does not: a PostgreSQL-backed test then fails and names `just postgres-prefetch`.

## Consequences

### Positive

- The backend E2E, frontend E2E, and PostgreSQL integration suites run without Docker, also in a sandbox without network access after one prefetch.
- A missing PostgreSQL fails the test. It cannot look like a pass.
- A Spec Kit implementation run verifies persistence changes before it reports completion.

### Negative

- The test PostgreSQL build is not the Alpine image that Compose and the Helm validation use. The major version is the same, but the minor version, the C library, and the build options can differ.
- The PostgreSQL archives come from [theseus-rs/postgresql-binaries](https://github.com/theseus-rs/postgresql-binaries). The module pins them by SHA-256 in its own source, so a module update can change the PostgreSQL build, and our diff shows only `go.mod` and `go.sum`.
- A new machine needs one `just postgres-prefetch` with network access. The recipes that depend on it do this automatically.
- A `root` caller must supply a non-root account.
- The module supports Linux and macOS on amd64 and arm64, and Windows on amd64. Tests on another platform cannot start PostgreSQL.

## Alternatives Considered

1. **Keep testcontainers and add an external database URL (`TEST_POSTGRES_URL`)**: Rejected. Two start paths give two behaviors to maintain, and the sandbox would need a database service that it cannot start.
2. **A wire-compatible engine in the test process**: Rejected. The migrations and the repositories use PostgreSQL features such as `uuid-ossp`, `LISTEN`/`NOTIFY`, advisory locks, and template databases. A different engine brings back the drift that `20261204-150000-postgres-only-storage` removed.
3. **Use the supervisor binary from the module's GitHub release**: Rejected. Its integrity check depends on a file from the same release. The module source is pinned by `go.sum`.
4. **Download PostgreSQL on demand in the test**: Rejected. A test with a hidden network dependency fails in the sandbox with an unclear error and can hide behind a skip.

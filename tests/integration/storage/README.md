# Storage Integration Tests

## Scope

The [infra package](infra/) contains PostgreSQL adapter and third-party service tests under the `integration` build tag.
Additional PostgreSQL repository tests live in [internal/adapters/storage/postgres/](../../../internal/adapters/storage/postgres/).

Read the [integration instructions](../AGENTS.md) before you add tests.
The [justfile](../../../justfile) defines package selection and execution commands.

## Running tests

Run these commands from the repository root ([integration instructions](../AGENTS.md)).

PostgreSQL-backed storage tests start embedded PostgreSQL 17 through [tests/postgrestest](../../postgrestest/). They need no Docker.
Fill the local PostgreSQL cache once with network access. The tests do not use the network.
When the caller is `root`, set `TEST_POSTGRES_RUN_AS` to a non-root account name.

```bash
just postgres-prefetch
go test -count=1 -tags=integration -v ./tests/integration/storage/infra/...
go test -count=1 -tags=integration -v ./internal/adapters/storage/postgres/...
```

These commands select the storage packages from the [PostgreSQL recipe](../../../justfile).
The recipe uses `-count=1` to prevent cached results from replacing a live PostgreSQL run.

For all PostgreSQL-backed integration packages, use `just test-integration-postgres`. It also includes the migration tests.
For the encryption tests, which need Docker for the AWS emulator, use `just test-integration-infra`.
For all integration layers, use `just test-integration-all` ([recipes](../../../justfile)).
`INTEGRATION_INFRA_PACKAGE_PROCS` controls package parallelism and defaults to two ([package configuration](../../../justfile)).

## Coverage map

This map describes source coverage, not a test total or pass report:

| Source | Scope |
|---|---|
| [infra/postgres_test.go](infra/postgres_test.go) | Adapter error paths and CIMD signing-key persistence |
| [infra/thirdparty_service_test.go](infra/thirdparty_service_test.go) | Authorization parameters and protected-resource lookup behavior |
| [infra/refresh_token_session_postgres_test.go](infra/refresh_token_session_postgres_test.go) | Consent scope for refresh token revocation and grant identity |
| [infra/service_icons_test.go](infra/service_icons_test.go) | Icon persistence across reads, updates, and reconnects |
| [infra/service_account_test.go](infra/service_account_test.go) | Service account repository contract |
| [PostgreSQL repository package](../../../internal/adapters/storage/postgres/) | Repository-level integration tests |
| [infra/main_test.go](infra/main_test.go) | Shared PostgreSQL teardown after the package finishes |

The repository tests cover approval, permission-set, and grant transactions, expiry, conflicts, and failed writes.
[TestUserSessionReadsAfterSchemaExpansion](../../../internal/adapters/storage/postgres/user_session_reliability_test.go)
adds an unmapped `future_metadata` column. It checks that session reads and refresh writes preserve that column.
Keep this test column separate from production columns when you add migrations.

[TestProtectedResourceUpdatePreservesUnchangedCreatedAt](infra/thirdparty_service_test.go)
covers omitted resources, normalized-equivalent membership, replacement, empty membership, and stale CAS through the domain service.
For unchanged membership, it checks protected-resource ownership, creation timestamps, and the parent version increment.

Names alone do not prove coverage.
`TestPostgresAdapter_FullLifecycle_Integration` does not apply a schema or assert a successful full lifecycle ([test body](infra/postgres_test.go#L288-L342)).
`TestPostgresAdapter_CRUD_Operations_Simulation` exercises an uninitialized adapter, not successful persisted CRUD ([test body](infra/postgres_test.go#L344-L395)).
Use the migrated database harness in [thirdparty_service_test.go](infra/thirdparty_service_test.go) for an example of real persistence assertions.

## Database schema setup

For ordinary PostgreSQL tests, call `bootstrap.RequireSharedPostgres(t)`, then `(*SharedPostgres).SetupMigratedDatabase(t)`.
The [helper](../bootstrap/postgres.go) discovers every migration in `migrations/` with `golang-migrate`.
It prepares one fully migrated template per package and clones an isolated database for each test.
New migrations require no test fixture version or filename updates.
Application-level journeys must use the current adapter schema, including credential-source migration 041.
The PostgreSQL adapter package and PostgreSQL E2E fixture also apply all discovered migrations.

Only migration-specific upgrade and rollback tests can request a historical schema.
For those tests, use `SetupDatabaseFromTemplate` with `ApplyMigrationsUpTo(t, dbName, version)`.
Do not maintain SQL filename lists.
Connection-error and uninitialized-adapter tests deliberately do not provision a schema.

`just test-integration-postgres` includes the [bootstrap regression tests](../bootstrap/).
These tests cover current-schema discovery, clone isolation, and historical fixture upgrades, including concurrent-index migrations.

## Server lifecycle

The [shared bootstrap](../bootstrap/postgres.go) starts one embedded PostgreSQL server per test process.
Its template helper creates a database clone and returns a cleanup function.
The [third-party service harness](infra/thirdparty_service_test.go) uses that helper for isolated databases.

The [storage package's `TestMain`](infra/main_test.go) calls `TerminateSharedPostgres` after `m.Run()` and before `os.Exit`.
Stop errors go to stderr. They do not change the test exit code.
A supervisor process stops PostgreSQL if the test process ends without that call.

## Startup failures and troubleshooting

The [shared bootstrap](../bootstrap/postgres.go) fails the test when PostgreSQL cannot start. It does not skip.
The helper skips only in short mode, so do not use `-short` as evidence of PostgreSQL coverage.

| Failure message | Correction |
|---|---|
| `embedded PostgreSQL is not in the local cache` | Run `just postgres-prefetch` once with network access. |
| `PostgreSQL does not run as root` | Set `TEST_POSTGRES_RUN_AS` to the name of a non-root account, for example `TEST_POSTGRES_RUN_AS=nobody`. |

Then rerun the storage command with `-count=1 -tags=integration -v`, as shown in [the PostgreSQL recipe](../../../justfile).

For cleanup errors, inspect stderr for the message from [TestMain](infra/main_test.go).

## CI and result evidence

The [CI workflow](../../../.github/workflows/ci.yml) runs `just verify-integration-self-contained-junit`, not `just verify-integration-junit`.
That [recipe](../../../justfile) writes `test-results/integration-self-contained-junit.xml` without the `integration` build tag.
That report cannot establish coverage of tagged PostgreSQL or migration infrastructure tests.

The [container tests workflow](../../../.github/workflows/container-tests.yml) runs `just verify-integration-postgres-junit` for the tagged PostgreSQL packages.
For a local run of all integration layers, use `just verify-integration-junit` ([recipe](../../../justfile)).
It writes separate `integration-self-contained-junit.xml`, `integration-postgres-junit.xml`, and `integration-infra-junit.xml` reports, then merges them into `integration-junit.xml`, all under `test-results/`.
The `verify-integration-postgres-junit` recipe uses `INTEGRATION_POSTGRES_GO_TEST_ARGS`, which includes `-count=1 -tags=integration`.

Use the report from the relevant run for passed, failed, and skipped tests.
This guide does not claim a fixed test count, pass status, or execution time.

# PostgreSQL-Only Storage Backend

**Status**: Accepted
**Date**: 2026-12-04
**Issue**: [#636](https://github.com/zalando-incubator/agentic-identity-broker/issues/636)
**Supersedes in part**:
- `004-storage-layer-architecture` — removes the dual `memory`/`postgres` backend design, runtime backend selection, and `memory` default; retains hexagonal repository ports (`internal/ports/storage.go`), ISP interfaces, `sqlx`, `StorageError`, and storage timeouts.
- `007-e2e-testing-with-ginkgo` — replaces in-memory storage and the no-database-container decision with shared PostgreSQL testcontainers and cloned migrated databases; retains Ginkgo v2/Gomega, production `app.Builder` bootstrap, stable-vs-volatile layering, and per-test isolation.

**Effect on other accepted ADRs**:
- `009-envelope-encryption-design` — historical rationale note only; envelope encryption stays in domain services rather than storage adapters.
- `014-long-poll-listen-notify` — `ApprovalSyncSubscriber` is always wired for PostgreSQL; the memory-only in-process fallback branch is removed.
- `040-protected-resource-discovery-and-dcr` — removes the memory-adapter shared-gate note; PostgreSQL persistence and session-count invariants remain binding.
- `041-oauth2-client-secret-file-overrides` — removes in-memory repository persistence for credential sources; PostgreSQL persistence and transition invariants remain binding.
- `043-inbound-cimd-private-key-jwt` — client assertion replay protection is exclusively durable and atomic in PostgreSQL; the non-durable memory development/test note no longer applies.
- `047-unique-agent-external-id-reconcile` — removes the memory-adapter locked lookup index; PostgreSQL partial unique index and reconciliation invariants remain binding.
- `20261119-211813-service-icons-image-mode` — removes memory-adapter icon-source retention; PostgreSQL persistence of service icon source remains binding.
- `20261125-154231-service-accounts-stored-jwt` — removes memory-adapter contract tests and memory provider deletion count guard; PostgreSQL persistence, shared contract tests, and `RESTRICT` foreign-key enforcement remain binding.
- `20261127-130441-object-labels-annotations` — removes the memory-adapter note about clearing `ObjectMetadataProvided`; PostgreSQL is the sole persistence implementation.

> **Superseded in part by [20261210-160625-embedded-postgres-test-servers](./20261210-160625-embedded-postgres-test-servers.md)**: Go tests start embedded PostgreSQL, not a container. The CI pre-pull, the `tests/postgresimage` check, and the Docker requirement for backend and frontend E2E tests no longer apply. The migrated template database and the clone for each test remain binding.

## Context

The in-memory storage backend (`internal/adapters/storage/memory/`, ~11,200 lines across 41 Go files) was introduced for zero-dependency local development and testing. Maintaining two complete storage implementations duplicates every persisted feature and schema change, and the in-memory backend diverges from production PostgreSQL behavior:

- `noOpStorageTransactionManager` skips real ACID transactions.
- Client assertion replay protection is non-durable in memory.
- SQL uniqueness, foreign-key, and constraint semantics must be reimplemented manually in Go maps and drift from migrations.
- `ApprovalSyncSubscriber` (`LISTEN`/`NOTIFY`) is `nil` outside PostgreSQL.

Standardizing on PostgreSQL eliminates this parallel maintenance burden and ensures local development, integration suites, and E2E suites exercise the real persistence layer and SQL migrations.

### Out of Scope

- `encryption.memory` (`ports.MemoryConfig`, raw-key envelope encryption for local development and testing) is unaffected.
- Standalone test mocks under `mocks/` retain their own minimal in-memory stores.

## Decision

### 1. Single Production Storage Backend (PostgreSQL)

- Delete `internal/adapters/storage/memory/` and remove `storage.BackendMemory` from `internal/domain/storage/backend.go`.
- Remove `newMemoryAdapter` and `noOpStorageTransactionManager` from `internal/adapters/storage/factory.go`. `storage.NewAdapter` constructs only the PostgreSQL adapter.
- Remove the `Backend == "postgres"` conditional guard around `ApprovalSyncSubscriber` in `internal/app/builder.go`; PostgreSQL is always the active storage backend.

### 2. Configuration and Helm Breaking-Change Contract

- **Broker configuration (`internal/ports/config.go`, `internal/config/loader.go`, `internal/config/validator.go`)**:
  - `storage.backend` defaults to `"postgres"` and accepts only `"postgres"`. Existing production configs that declare `storage.backend: postgres` and configs that omit `storage.backend` continue to work.
  - Setting `storage.backend: memory` fails startup validation with an explicit migration error explaining that the in-memory storage backend has been removed and `storage.postgres.connection_url` is required.
  - `storage.postgres.connection_url` is always required.
- **Helm chart (`charts/agentic-identity-broker/`)**:
  - `storage.type` defaults to `"postgres"` in `values.yaml` and is constrained to `enum: ["postgres"]` in `values.schema.json`. Existing releases passing `--set storage.type=postgres` continue to pass schema validation, while `--set storage.type=memory` fails closed at schema validation.
  - `templates/configmap.yaml` always renders `storage.backend: postgres`.
  - `postgresql.external.enabled` and `postgresql.operator.enabled` remain mutually exclusive; enabling both fails template rendering.
  - Rendering fails closed when neither mode is enabled and `broker.extraEnv` does not name `IDENTITY_BROKER_STORAGE_POSTGRES_URL`. A release that relied on the former `memory` default therefore fails at `helm upgrade`, which leaves the running release unchanged, instead of rolling out pods that exit on an empty connection URL. `helm lint` and default render checks pass a PostgreSQL source.
  - `templates/deployment.yaml`, `templates/job-migrate.yaml`, and `templates/serviceaccount-migrate.yaml` render PostgreSQL secret references and migration jobs when either `postgresql.external.enabled` or `postgresql.operator.enabled` is true. This allows external `extraEnv` URL injection without rendering empty `secretKeyRef` names, while keeping `configmap-grants.yaml` available whenever `migration.enabled` and `migration.grants.enabled` are true.

### 3. Unit Tests (`internal/domain/**`, `internal/adapters/http/**`, `internal/app/**`)

- Domain and HTTP handler unit tests replace `internal/adapters/storage/memory` imports with focused, per-package or per-test port fakes implementing only the repository methods exercised by those tests, without recreating a shadow full-featured in-memory backend.
- The `depguard` domain rules in `.golangci.yml` keep domain tests on local port doubles; no domain test exception admits a storage adapter.
- `app.Builder.WithStorage` accepts a `Storage` interface (implemented by `*storage.Adapter`) so deterministic unit tests in `internal/app/` (including `testing/synctest` tests that cannot perform real network I/O inside a synctest bubble) can wire lightweight port fakes without a database container, while production code, integration tests, and E2E suites continue to pass `*storage.Adapter`.
- Tests that wire a whole `app.Storage` without PostgreSQL (`internal/app`, `cmd/agentic-identity-broker`, HTTP routing, and E2E bootstrap unit tests) share one fake, `tests/storagefake`. Its default repositories implement only the operations that builder wiring, startup, and background jobs use. Tests replace individual repositories with focused fakes. A new repository on `app.Storage` changes this one fake.

### 4. Integration Tests, E2E Suites, Local Dev, and CI Topology

- **PostgreSQL test isolation**: Integration and E2E suites use a shared PostgreSQL container (the PostgreSQL 17 image pinned by digest in `build/docker/Dockerfile.postgres`) per suite process (or Ginkgo `SynchronizedBeforeSuite` across parallel workers) with one migrated template database created once and cloned per test (`CREATE DATABASE <clone> TEMPLATE <template>`), dropping each clone on cleanup.
- **Integration suites**:
  - Memory-only storage tests (`tests/integration/agent_repository_service_requirements_memory_test.go`, `tests/integration/storage/lifecycle_test.go`, `tests/integration/storage/service_account_repository_test.go`) are removed because PostgreSQL integration suites in `tests/integration/storage/infra/` cover those contracts.
  - Memory-vs-PostgreSQL parity loops in `tests/integration/storage/infra/` become PostgreSQL-only assertions.
  - Self-contained integration tests in `tests/integration/` that verify non-storage boundaries (HTTP routing/handlers, configuration loading, Helm rendering, encryption AAD, agent resolution, consent audit logging) use focused port fakes so `just test-integration` stays fast and Docker-free.
- **E2E suites**:
  - `tests/e2e/bootstrap/storage.go` creates isolated PostgreSQL-backed `*storage.Adapter` instances cloned from the suite's shared migrated PostgreSQL container.
  - Backend E2E (`tests/e2e/e2e_suite_test.go`) and Frontend E2E (`tests/e2e/frontend/frontend_suite_test.go`) start one shared PostgreSQL container in `SynchronizedBeforeSuite` and share its base connection metadata across parallel Ginkgo workers, terminating it in `SynchronizedAfterSuite`.
  - E2E tests that previously type-asserted `*memory.UserGrantRepository` to seed expired/revoked grants use the PostgreSQL connection directly via bootstrap SQL helpers or production repositories.
- **Local development (`docker-compose.yml`, `configs/`, `examples/config/`)**:
  - `docker-compose.yml` runs a `postgres` service and a one-shot `migrate` service before starting `identity-broker` with `IDENTITY_BROKER_STORAGE_BACKEND=postgres` and `IDENTITY_BROKER_STORAGE_POSTGRES_URL`.
  - `examples/config/storage-memory.yaml` is removed; remaining development, test, and example configs use `storage.backend: postgres` with `storage.postgres.connection_url`.
- **CI workflows**:
  - `.github/workflows/container-tests.yml` (`integration-infra`, `e2e-backend`, `e2e-frontend`, `e2e-docker`, invoked by `.github/workflows/ci.yml` and dispatched by Spec Kit) and `.github/workflows/scheduled-coverage.yml` pre-pull the pinned PostgreSQL image for PostgreSQL-backed suites.
- **PostgreSQL image pin**: `build/docker/Dockerfile.postgres` is the only place that names the PostgreSQL image for Go test containers, Docker Compose, CI pre-pulls (`just postgres-image`), and `scripts/validate-helm-chart.sh`. Dependabot's Docker ecosystem updates its digest. Its major version matches the Helm chart's `postgresql.operator.version` and grants client image; `tests/postgresimage` enforces this.

## Consequences

### Positive

- Eliminates ~11,200 lines of duplicate storage implementation and tests.
- Every E2E test, local Compose stack, and production deployment runs against real PostgreSQL, SQL constraints, transactions, and migrations.
- Existing PostgreSQL configurations and Helm deployments (`storage.backend: postgres`, `storage.type: postgres`) continue working without migration churn, while legacy `memory` configs fail fast with actionable guidance.
- Unit tests remain fast, deterministic, and Docker-free using focused port fakes.

### Negative

- Running backend or frontend E2E tests locally and in CI now requires Docker (for the shared PostgreSQL container) or an explicit PostgreSQL test server.
- Local development via `docker-compose.yml` or direct binary invocation requires PostgreSQL instead of zero-dependency in-memory storage.

## Alternatives Considered

1. **Remove `storage.backend` and Helm `storage.type` outright**: Rejected because `charts/agentic-identity-broker/values.schema.json` enforces `additionalProperties: false`, which would immediately break every existing production Helm release setting `storage.type=postgres`. Constraining to `"postgres"` with a clear rejection of `"memory"` is fail-closed and non-disruptive for production users.
2. **Keep `internal/adapters/storage/memory` as a test-only package under `internal/testutil/`**: Rejected because maintaining a full shadow storage backend for tests recreates the same maintenance cost and drift from PostgreSQL semantics that motivates this change.
3. **Use `TRUNCATE` instead of template-database cloning for E2E isolation**: Rejected because Ginkgo runs backend and frontend E2E tests in parallel across multiple workers (`--procs=4` / `--procs=2`); per-test cloned databases provide full isolation across parallel workers and match the proven pattern in `tests/integration/bootstrap/postgres.go`.

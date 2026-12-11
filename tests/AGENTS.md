# Tests (`tests/`)

All paths in this file are relative to the repository root. Run commands from the repository root.

Read the changed tests and the nearest suite instructions before you write a test.

## Read First

| Source | Purpose |
|---|---|
| `.specify/memory/constitution.md` — Principles VIII and XIII | Test-first delivery, semantic failures, acceptance coverage |
| `ARCHITECTURE.md` — End-to-End Testing Architecture | Stable scenarios and production bootstrap |
| `adrs/007-e2e-testing-with-ginkgo.md` | Accepted E2E architecture |
| `adrs/20261204-150000-postgres-only-storage.md` | PostgreSQL storage and test isolation |
| `adrs/20261210-160625-embedded-postgres-test-servers.md` | Embedded PostgreSQL for Go tests, prefetch, and root callers |
| `tests/e2e/AGENTS.md` | Broker HTTP and ExtProc E2E rules |
| `tests/e2e/frontend/AGENTS.md` | Browser lifecycle, page objects, screenshots |
| `tests/integration/AGENTS.md` | Component tests, infrastructure helpers, commands |
| `justfile` | Suite boundaries, worker counts, report recipes |

Before you change behavior, read the governing feature's `spec.md`, `plan.md`, and `tasks.md` under `specs/`.
For HTTP assertions, read the relevant operation in `api/enduser/openapi.yaml` or `api/admin/openapi.yaml`.

Go tests start PostgreSQL only through `tests/postgrestest`, which runs embedded PostgreSQL 17 as a child process. PostgreSQL needs no Docker.
The backend HTTP and browser E2E suites each share one PostgreSQL server across workers.
The standard setup clones the migrated template for each test.
The ExtProc and backend agentgateway scenarios use Docker to start agentgateway.
`tests/integration/infra/` uses Docker to start the AWS emulator.

`just postgres-prefetch` downloads PostgreSQL and builds its supervisor into the local cache. The recipes that start PostgreSQL run it first.
Tests do not use the network. Before a direct `go test` or `ginkgo` run on a new machine, run `just postgres-prefetch` once.
If PostgreSQL cannot start, the test fails. It does not skip. A `root` caller must set `TEST_POSTGRES_RUN_AS` to a non-root account name.

## Choose the Suite

| Suite | Framework | Scope | Infrastructure | Command |
|---|---|---|---|---|
| `tests/e2e/` | Ginkgo v2 / Gomega | Broker HTTP acceptance scenarios | Production bootstrap and shared PostgreSQL | `just test-e2e-backend` |
| Docker-tagged `tests/e2e/` scenario | Ginkgo v2 / Gomega | Agentgateway policy acceptance | Production broker, PostgreSQL, and an agentgateway container | `just test-e2e-docker` |
| `tests/e2e/extproc/` | Ginkgo v2 / Gomega | ExtProc acceptance scenarios | Some agentgateway scenarios require Docker | `just test-e2e-extproc` |
| `tests/e2e/frontend/` | Ginkgo v2 / Playwright Go | Browser acceptance scenarios | Built frontend, Chromium, and shared PostgreSQL | `just test-e2e-frontend` |
| `tests/integration/` | Standard `go test` / testify assertions | Component behavior and configuration | Self-contained by default | `just test-integration` |
| Tagged PostgreSQL packages | Standard `go test` / testify assertions | Repositories, migrations, and credential files | Embedded PostgreSQL | `just test-integration-postgres` |
| `tests/integration/infra/` | Standard `go test` / testify assertions | Encryption, signing keys, and API journeys | Embedded PostgreSQL and an AWS emulator container | `just test-integration-infra` |

`just test` excludes E2E and integration suites.
`just test-e2e` runs the backend, Docker-tagged backend, ExtProc, and frontend recipes.
`just test-integration-all` runs the three integration layers.

Keep self-contained tests free of container dependencies.
Retain real infrastructure coverage for behavior that depends on PostgreSQL, KMS, or DynamoDB.
Do not add browser or screenshot work to non-frontend suites.

## Every Test Can Fail

Each test function `func TestXxx(t *testing.T)` (not `TestMain`) and each Ginkgo `It`, `FIt`, `Specify`, or `FSpecify` body needs a reachable failure call (Constitution Principle VIII).
A failure call is a failure method of `testing.T` or `testing.TB`, a testify `assert`, `require`, or `mock` assertion or `mock.Mock` `Called`, a Gomega assertion, Ginkgo `Fail`, `AbortSuite`, `RunSpecs`, or a failure method of `GinkgoT()`, or a helper that makes one of these calls.
Do not keep a placeholder test that has only comments. Write the test, or delete it.
Put a compile-time interface check in a package-level `var _ Interface = Type{}` declaration, not in a test function.
`just check` runs the `testcanfail` analyzer (`tools/repolint/testcanfail.go`) on the default build when `golangci-lint` is installed (`just install-tools`); without it, `just lint` runs only `go vet`.
`just check` lints only the root Go module; tests in nested modules, such as `infra/cdk/`, `mocks/`, and `tools/`, are outside it.
The analyzer checks only the default build; test files whose build constraints are inactive in the default build (such as `//go:build integration`) are outside that pass.
The analyzer reports only tests it can prove cannot fail (it skips tests with unresolved function-value calls, unresolved function-value arguments, non-framework interface calls, Gomega matcher methods, testify `suite.Run`, or Ginkgo callbacks that return an error or that it cannot resolve, including in called packages) and does not judge whether the assertions of a test are sufficient.

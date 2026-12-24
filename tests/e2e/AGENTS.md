# E2E Tests (`tests/e2e/`)

All paths in this file are relative to the repository root. Directory trees start at the named root.
Run commands from the repository root.

Read `tests/AGENTS.md` for the governing test rules.
Read these sources before you change E2E tests:

| Source | Purpose |
|---|---|
| `.specify/memory/constitution.md` — Principle XIII | Acceptance coverage, isolation, semantic assertions |
| `ARCHITECTURE.md` — End-to-End Testing Architecture | Stable HTTP scenarios and production bootstrap |
| `adrs/007-e2e-testing-with-ginkgo.md` | Accepted E2E architecture |
| `adrs/20261204-150000-postgres-only-storage.md` | Isolated database clones for backend and browser tests |
| `adrs/20261210-160625-embedded-postgres-test-servers.md` | Embedded PostgreSQL server for the suites, prefetch, and the `docker` label |
| `tests/e2e/README.md` | Structure, commands, positive examples, and anti-patterns |
| `tests/e2e/fixtures/README.md` | Fixture rules and categories |
| `api/enduser/openapi.yaml`, `api/admin/openapi.yaml` | HTTP operation contracts |

Read current source for helper signatures and feature coverage.
Read the governing feature's `spec.md`, `plan.md`, and `tasks.md` under `specs/` before you derive assertions.

## Acceptance Rules

1. Map each acceptance scenario to one `It()`. Keep unrelated behaviors in separate tests.
2. Put the specification path, user story, and actual scenario identifier next to each `It()`.
   For example: `// Scenario 1 from specs/024-approval-api-ui/spec.md (User Story 1)`.
   Do not rely on an ambiguous shared `Describe` comment.
3. Use concrete assertions against HTTP responses, rendered UI, or other observable production behavior.
4. Use production constructors and DI through the suite bootstrap. Do not duplicate application wiring in scenarios.
5. Keep setup in `BeforeEach` and cleanup in `AfterEach`. Use `Context` for variants with shared setup.
6. Create fresh mutable fixtures, a database clone, and servers for each broker test.
7. Close response bodies after each request.
8. Use reusable factories from `tests/e2e/fixtures/` instead of repeated hardcoded test data.
9. Declare shared scenario variables at `Describe` or `Context` scope. Initialize them in `BeforeEach`.

## Living Documentation Examples

A scenario with the decorator `example("<id>")` is the evidence for an example on a page under `docs/specification/`.
`tools/livingdoc` compares the page with the outcome of the scenario and, in the backend suite, with its HTTP exchanges.
If you change such a scenario or the behavior it covers, run `just living-docs` and update the page in the same change.
Read `.agents/skills/living-docs/SKILL.md` first. Do not remove or rename an example without the page.

## Directory Layout

```
tests/e2e/
  e2e_suite_test.go               Ginkgo suite entrypoint
  bootstrap/                      Volatile production-bootstrap wrappers
    test_server.go                TestServer wrapper — AuthenticatedGET/POST, PublicGET
    server_factory.go             Builds production app.App via DI
    storage.go                    Clones migrated databases and opens production storage adapters
    postgres_suite.go             Shared embedded PostgreSQL server and worker connection setup
    postgres.go                   Database fixtures for storage-fault and migration scenarios
    container.go                  Container runtime checks for agentgateway scenarios
    logger.go, telemetry.go       Quiet logging and telemetry helpers for parallel runs
    cimd.go                       CIMD-specific bootstrap helpers
    exchange_observer.go          Optional observer for TestServer client exchanges
  fixtures/                       Deterministic test data factories
    *.go                          Agents, grants, principals, OAuth2 config, services, sessions,
                                  encryption, and multi-agent fixtures
  helpers/                        Shared HTTP/JWT/upstream/JWKS/PKCE/signing-key utilities
  livingdoc/                      Example decorator and evidence recorder for docs/specification/
  matchers/                       Custom Gomega matchers for OAuth2, telemetry, and claims
  pages/                          Page objects for frontend E2E tests
    page.go                        Base navigation and screenshot methods
    approval_page.go               Tool-approval review interactions
    consent_page.go                Consent interactions
    sessions_page.go               Third-party session interactions
    tool_authorizations_page.go    Tool-authorization interactions
  extproc/                        Separate ExtProc Ginkgo suite
  frontend/                       Separate browser Ginkgo suite
  screenshots/                    Maintained screenshot artifacts
```

## Architecture: Stable vs Volatile Layers

### Performance-sensitive helpers

- Use `bootstrap.TestLogger(level)` for routine logs. It discards output unless `E2E_VERBOSE=1`.
- Keep the shared upstream in `tests/e2e/e2e_suite_test.go` read-only across workers.
- Use `Eventually` or polling helpers. Do not use fixed sleeps in new scenarios.

**Broker HTTP suite**: Assert HTTP contracts through `bootstrap.TestServer`, not routing or DI internals.
On broker wiring changes, update the thin wrappers in `tests/e2e/bootstrap/`.
The backend and browser suites each start one embedded PostgreSQL server in `SynchronizedBeforeSuite`. They need no Docker.
The first worker applies all migrations to a template database and shares connection data with the other workers.
Use `StorageFactory.NewTestStorage` to clone that template for each test. Close the server before `StorageFactory.CloseStorage` drops the clone.
`SynchronizedAfterSuite` stops the PostgreSQL server after all workers finish.
Use `bootstrap.NewPostgresFixture` when a scenario changes its database to cause a storage fault. It clones the template on the suite server.
Use `bootstrap.NewDedicatedPostgresFixture` only when a scenario needs server-wide state, such as the durable settings of the SC-004 measurement.
If PostgreSQL cannot start, the suite fails. Do not add a skip for it.

**ExtProc suite**: Reuse `tests/e2e/extproc/` bootstrap, fixtures, and helpers.
Read `internal/extproc/AGENTS.md` for standalone architecture and contracts.
Some agentgateway scenarios require Docker and use `Ordered` for container lifecycle.
Do not introduce dependencies between scenario outcomes.
For approval sync, read `specs/026-extproc-approval-sync/plan.md` — Testing Strategy.
It assigns broker response assertions to broker tests and cache behavior to ExtProc tests.

**Frontend suite**: Read `tests/e2e/frontend/AGENTS.md` for browser lifecycle and screenshots.

## Test Structure Pattern

Use the metadata test pattern with current bootstrap APIs:

```go
var _ = Describe("OAuth2 metadata", func() {
    var (
        server *bootstrap.TestServer
        testStorage *storageadapter.Adapter
        storageFactory *bootstrap.StorageFactory
    )

    BeforeEach(func() {
        logger := bootstrap.TestLogger(slog.LevelInfo)
        storageFactory = bootstrap.NewStorageFactory(logger)
        var err error
        testStorage, err = storageFactory.NewTestStorage()
        Expect(err).NotTo(HaveOccurred())
        config := fixtures.DefaultOAuth2Config()
        factory := bootstrap.NewServerFactory(config, logger)
        builder, err := bootstrap.NewTestServerBuilder(config, testStorage, factory, logger)
        Expect(err).NotTo(HaveOccurred())
        server, err = builder.Build()
        Expect(err).NotTo(HaveOccurred())
    })

    AfterEach(func() {
        if server != nil {
            server.Close()
        }
        if testStorage != nil {
            Expect(storageFactory.CloseStorage(testStorage)).To(Succeed())
        }
    })

    Context("when a client requests metadata", func() {
        // Scenario 1 from specs/009-oauth2-auth-server/spec.md (User Story 3)
        It("should return a JSON metadata document", func() {
            resp, err := server.PublicGET("/.well-known/oauth-authorization-server")
            Expect(err).NotTo(HaveOccurred())
            defer resp.Body.Close()
            Expect(resp.StatusCode).To(Equal(http.StatusOK))
            var metadata map[string]any
            Expect(json.NewDecoder(resp.Body).Decode(&metadata)).To(Succeed())
            Expect(metadata).To(HaveKey("issuer"))
        })
    })
})
```

Use descriptive `Describe` names, condition-based `Context` names, and `It("should …")` behavior names.
For longer scenarios, use `By` to separate actions and assertions.

## Anti-Patterns (Flag for Review)

- Missing or ambiguous specification references
- Setup inside `It()` instead of `BeforeEach`
- Repeated setup instead of a shared `BeforeEach` within `Describe` or `Context`
- Direct service wiring instead of suite bootstrap
- Mutable state or outcome dependencies across `It()` blocks
- Missing cleanup or unchecked request errors
- Multiple unrelated behaviors in one test.

Treat an `It()` longer than 15 lines as a review signal, not a limit on necessary assertions.

## Dual Server Pattern

Use separate servers that match the production architecture:

- `bootstrap.NewEndUserTestServer()` — OAuth2, consent UI, and end-user APIs (default production port 8000)
- `bootstrap.NewAdminTestServer()` — Agent and service APIs (default production port 14000).

Create both server instances for tests that need both route types.
If assertions depend on the actual public URL, use `bootstrap.NewTestServerBuilder`.
It sets the listener URL before production services initialize.

## Fixtures Rules

- Return production domain types. Do not return test-specific objects.
- Use deterministic principals and configuration.
- Generate new entity IDs for isolation.
- Pass domain validation.
- Do not use external files or network dependencies.

## Running E2E Tests

```bash
just test-e2e-backend          # Backend functional suite
just test-e2e-docker           # Agentgateway policy scenario
just test-e2e-backend-coverage # Backend coverage report
just test-e2e-backend-watch    # Backend watch mode
just test-e2e-extproc          # ExtProc suite
just test-e2e-performance      # Dedicated SC-001 and SC-004 measurements
just test-e2e                  # Backend, Docker-tagged backend, ExtProc, and frontend
ginkgo -v --label-filter="!performance && !docker" --focus="pattern" ./tests/e2e/
```

Use `just test-e2e-extproc` for the ExtProc suite. Some agentgateway scenarios require Docker.
Use `just test-e2e-docker` for the backend agentgateway `oauthTokenExchange` policy scenario.
It uses a real agentgateway container and the production broker. Use the `docker` label only for a scenario that starts a container.
`AGENTGATEWAY_IMAGE` overrides the pinned agentgateway image.
Default backend recipes exclude the Docker-tagged scenario.
The six domain-event ledger acceptance scenarios in `tests/e2e/domain_event_ledger_test.go` run in `just test-e2e-backend`.
They cover US1.1–US1.5 and US2.1 from `specs/20261118-125900-domain-event-ledger/spec.md`.
The recipes that start PostgreSQL run `just postgres-prefetch` first. Before a direct Ginkgo run on a new machine, run it once.
When the caller is `root`, set `TEST_POSTGRES_RUN_AS` to a non-root account name.

Backend functional recipes build the frontend first. Before a direct Ginkgo run that needs frontend assets, run `just web-build`.
`just test-e2e-performance` runs both measurements with one Ginkgo worker:

- The warmed, local-mode, signed-subject 100-request SC-001 measurement from `tests/e2e/impersonation_test.go`.
- The PostgreSQL-backed SC-004 ledger measurement from `tests/e2e/domain_event_ledger_performance_test.go`. It starts a PostgreSQL server of its own with default settings.

SC-001 reports successes plus p95, maximum, and minimum duration.
Record its verbose `SC-001: <ok>/100 succeeded; p95=<duration> max=<duration> min=<duration>` result in PR #464.
SC-004 compares enabled and disabled revocation latency and verifies committed rows for every block.
Do not run it on the E2E suite server, which sets `fsync=off`, `synchronous_commit=off`, and `full_page_writes=off`.
Follow the cycle, block, row-assertion, and 5 ms gate steps in `specs/20261118-125900-domain-event-ledger/plan.md` — SC-004 Measurement Protocol, with this current environment record for the dedicated embedded PostgreSQL server:

- Host or CI runner identity, CPU model and architecture, available CPU count, and memory.
- Host OS, Go version, and `GOMAXPROCS`.
- CPU and memory limits of the test process and its PostgreSQL child process (for example container or cgroup limits of the runner), or an explicit statement that no limits apply.
- PostgreSQL server version, the `github.com/fergusstrange/embedded-postgres/v2` module version from `go.mod`, storage type, and non-default server configuration (durable defaults apply), excluding credentials.
- Broker/database placement and connection path, pool configuration, and all five domain-event configuration values for each broker.

Record this environment, both p99 values, their difference, and both medians in the PR description, including failed runs.
Do not compare embedded-PostgreSQL runs directly with pre-`20261210-160625-embedded-postgres-test-servers` container runs.
Functional recipes exclude both machine-sensitive measurements.

### Parallelism expectations

- Keep backend specs isolated for parallel execution.
- Keep shared ExtProc containers within their existing lifecycle groups.
- Keep frontend browser state isolated per test.

`GINKGO_BACKEND_PROCS` and `GINKGO_EXTPROC_PROCS` override `GINKGO_PROCS`, which defaults to `4`.
`GINKGO_FRONTEND_PROCS` defaults to `2`.

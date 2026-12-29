# Implementation Plan: Per-agent service requirements sub-resource

**Branch**: `speckit/issue-771` | **Date**: 2026-12-24 | **Spec**: [spec.md](spec.md)

**Input**: Feature specification from `specs/20261222-090335-agent-service-requirements/spec.md` ([zalando-incubator/agentic-identity-broker#771](https://github.com/zalando-incubator/agentic-identity-broker/issues/771))

## Summary

Administrators list, add, read, set, and remove the service requirements of an agent one service at a time, without sending the rest of the agent definition.

- **API**: Five additive operations under `/api/agents/{agent-id}/service-requirements`, Admin API `4.5.0` ([contracts/admin-api.md](contracts/admin-api.md)).
- **Atomic change**: `agents.Service` runs each change under the existing capability-model write lock and a row lock on the agent. The rules run in a domain callback between the locked read and the write (research R1, R2).
- **Rules**: The written requirement gets the service and scope checks. The complete resulting set gets the existing coverage and grantability check, unchanged (research R4, R5).
- **Audit**: One existing `agents.agent.updated` record per stored change, with the before and after sets of exactly that change (research R9).
- **Storage**: The JSONB column stays. There is no migration and no new configuration.

## Technical Context

- **Language/Version**: Go, version from `go.mod`.
- **Primary Dependencies**: chi v5, sqlx and pgx v5, `log/slog`, OpenTelemetry API. No new dependency.
- **Storage**: PostgreSQL. `agents.service_requirements` (JSONB) and `agents.updated_at` are the only columns written.
- **Testing**: Go `testing` with testify; repository and concurrency tests on embedded PostgreSQL (`tests/postgrestest`); Ginkgo/Gomega backend E2E suite.
- **Target Platform**: Linux containers. Only the broker changes; ExtProc does not.
- **Project Type**: Go monorepo service. The React SPA does not change.
- **Performance Goals**: No runtime request path changes. A targeted change runs a fixed number of queries, independent of the number of requirements. 50 parallel changes to one agent all complete (SC-002).
- **Constraints**: Fail closed when a rule cannot be checked (SR-002). No client secret is decrypted (SR-003). The new log records contain no request value (FR-020). The full agent replacement keeps its behavior (FR-021).
- **Scale/Scope**: Five operations, one port with one method, one handler. Typically fewer than 20 requirements per agent.

There is no open clarification. [research.md](research.md) records the design choices.

## Constitution Check

*GATE: Must pass before Phase 0 research. Re-checked after Phase 1 design (below).*

**Design Preconditions (BLOCKING)**:

- [x] **Domain Model**: The spec and [data-model.md](data-model.md) keep the Service Requirement as a value object of the Agent aggregate.
- [x] **Domain Concepts**: No new term. The ServiceRequirement glossary entry in `ARCHITECTURE.md` gains the targeted operations.
- [x] **Entity IDs**: No new entity. `id.AgentID` and `id.ServiceID` are used.
- [x] **Configuration Design**: No parameter is added.
- [x] **Config Examples**: Not needed.
- [x] **Helm Deployment Contract**: No chart change.
- [x] **API Design First**: The contract and an OpenAPI fragment exist. They go into `api/admin/openapi.yaml` before any handler.
- [x] **API Documentation**: `api/admin/openapi.yaml` only.
- [x] **API Changes**: A1 was approved on 2026-12-24 (API-006). The maintainer confirmed its revision on 2026-12-29.
- [x] **Database Design**: No schema change.
- [x] **E2E Acceptance Tests**: All 24 scenarios are written before implementation.
- [x] **E2E Test Mapping**: The table below maps each scenario to one `It()`.
- [x] **E2E Red Phase**: Assertions check real statuses, headers, bodies, stored agents, and log records. There are no placeholders and no skipped tests.
- [x] **Frontend Playwright E2E**: Not applicable; no UI change.
- [x] **Frontend Screenshots**: Not applicable.

**Implementation Considerations**:

- [x] **Security-First**: The new paths use the existing administrator boundary and enforce the same coverage rules as the full replacement. A failed lookup rejects the change.
- [x] **Architecture Docs**: `ARCHITECTURE.md` gains the endpoints, the version entry, the port, the glossary sentence, and the ADR index row.
- [x] **ADRs**: One new ADR, status Accepted, written in Phase 2 (research R11). It supersedes nothing.
- [x] **Library-First Security**: No cryptography.
- [x] **Zalando Guidelines**: Kebab-case paths, snake_case members, idempotent `PUT`, and `Location` on `201`. The existing error envelope stays.
- [x] **End-User Docs**: The end-user API does not change. The administrator guide gets one section (API-005).
- [x] **Migration Testing**: Not applicable.
- [x] **Hexagonal Architecture**: Target reference resolution, existence checks, and rules are in `agents.Service`. The adapter locks, reads, and writes. The handler decodes, formats responses, and maps errors.
- [x] **Persistence Patterns**: One focused port, `StorageError` wrapping, explicit columns, and tests on production migrations.

**Gate result**: The design passes. Nothing blocks implementation.

### Post-design re-check

- [x] Phase 1 added no configuration, migration, UI, end-user API, metric, or attribute key.
- [x] No accepted ADR is superseded. Decision 3 of `20261127-190555-capability-model` permits writes on their own transactions under the write lock and requires reads from storage; this design does both.
- [x] The logging and telemetry standards are met. `coding-standards/LOGGING.md` gets one scoped exception for the existing key set of `agents.agent.updated` ([contracts/observability.md](contracts/observability.md) § 1).
- [x] The spec flowchart had the wrong order for an identical but outdated requirement. It now agrees with scenario 5.6.

## Approval Items

The user approved A1 and D1 in the planning session on 2026-12-24. A1 was revised on 2026-12-29 for the review of [zalando-incubator/agentic-identity-broker#787](https://github.com/zalando-incubator/agentic-identity-broker/pull/787), and the maintainer confirmed the revision on the same day. Another change to the contract needs a new approval.

| ID | Type | Proposal | Details |
|---|---|---|---|
| A1 | API | Admin API `4.5.0` with five operations, their check order, statuses, messages, 64 KiB body limit, and tolerance for unknown members | [contracts/admin-api.md](contracts/admin-api.md), [contracts/openapi-fragment.yaml](contracts/openapi-fragment.yaml) |
| D1 | Decision | Lock the agent row with `FOR NO KEY UPDATE`, not `FOR UPDATE` as the issue suggests. Writers are excluded in the same way, but token refreshes, authorization codes, and tool approvals do not wait. Grant writes wait with both modes, because they take the capability-model write lock | [research.md](research.md), R2 |
| ADR1 | ADR | New ADR `<UTC creation time>-agent-service-requirement-subresource`. Merging the pull request accepts it | [research.md](research.md), R11 |

## Project Structure

### Documentation (this feature)

```text
specs/20261222-090335-agent-service-requirements/
├── spec.md
├── plan.md
├── research.md
├── data-model.md
├── quickstart.md
├── contracts/
│   ├── admin-api.md
│   ├── openapi-fragment.yaml
│   └── observability.md
├── checklists/requirements.md
└── tasks.md                       # /speckit-tasks
```

### Source Code (repository root)

```text
adrs/<timestamp>-agent-service-requirement-subresource.md   new
api/admin/openapi.yaml                                      4.5.0, five operations
internal/
├── domain/
│   ├── storage/service_requirement.go                      Equal, ServiceRequirementsWrite
│   ├── agents/service_requirements.go                      new: five operations, outcomes, errors
│   ├── agents/service.go, reconcile.go                     shared audit function, Equal, wiring method
│   └── thirdparty/service.go                               single-requirement validator, GetByIDsWithoutSecrets
├── ports/storage.go, AGENTS.md                             AgentServiceRequirementRepository, sentinel, catalog
├── adapters/
│   ├── storage/postgres/agent_repository.go                snapshot read usable in a transaction
│   ├── storage/postgres/agent_service_requirements.go      new: locked change
│   ├── storage/factory.go                                  accessor
│   └── http/
│       ├── handlers/admin/agent_service_requirements_handler.go   new
│       ├── handlers/admin/agents_handler.go                shared response mapping
│       └── routing/admin.go                                five routes
└── app/builder.go, handlers.go                             wiring
tests/e2e/agent_service_requirements*_test.go               new
docs/guides/manage-agents-and-services.md                   one section
docs/reference/telemetry-descriptions.yaml, telemetry.md    two spans
ARCHITECTURE.md, AGENTS.md                                  endpoints, version, glossary, ADR index
```

**Structure Decision**: The feature extends the `agents` bounded context and the existing adapters. It adds no package. The handler is separate from `AgentsHandler`, like the self-grant handler.

## Implementation Phase Overview

*[tasks.md](tasks.md) holds the detailed breakdown.*

| Phase | Content |
|---|---|
| **Phase 0** | Refactoring without a behavior change, in its own commits (below) |
| **Phase 1** | No setup is needed |
| **Phase 2** | ADR, OpenAPI `4.5.0`, `ARCHITECTURE.md`, and all E2E tests in the red state |
| **Phase 2.5** | Declarations that let the tests compile, then the port, PostgreSQL adapter with integration tests, validator, factory accessor, and wiring |
| **Phase 3+** | One phase per user story. US1 to US3 add the operations; US4 and US5 prove concurrency and rules; US6 proves audit and compatibility |
| **Phase N** | Administrator guide, telemetry reference, constitution compliance, `just verify` |

- [x] **Phase 0 (refactoring): include.** Four extractions, with existing tests unchanged: the audit call of `persistUpdate`; the requirement comparison of `sameDefinition`; the requirement response mapping of `AgentsHandler`; and the scope check and the snapshot query, so that the new code can call them.
- [ ] **Phase 2.7 (entity boilerplate): skip.** There is no new entity.

## Testing Strategy

### End-to-End (E2E) Acceptance Tests

**Framework**: Ginkgo/Gomega in `tests/e2e/`, following `tests/e2e/AGENTS.md`. Each `It()` has a comment with the spec path, the user story, and the scenario number.

| File | Scenarios |
|---|---|
| `agent_service_requirements_test.go` | 1.1–1.5, 2.1–2.4, 3.1–3.3 |
| `agent_service_requirements_concurrency_test.go` | 4.1–4.3 |
| `agent_service_requirements_rules_test.go` | 5.1–5.6 |
| `agent_service_requirements_audit_test.go` | 6.1–6.3 |
| `agent_service_requirements_support_test.go` | Shared fixture and request helpers |

| Scenario | `It(...)` |
|---|---|
| 1.1 | should add a requirement last and leave every other agent field unchanged |
| 1.2 | should list and read requirements as in the full agent representation |
| 1.3 | should answer a second addition for a service with a conflict |
| 1.4 | should accept UUIDs and canonical IDs and honor the reference preference |
| 1.5 | should say whether the agent, the service, or the requirement is missing |
| 2.1 | should report an addition when the requirement is absent |
| 2.2 | should replace the complete requirement in its position |
| 2.3 | should store nothing when the requirement is already equal |
| 2.4 | should reject a body that names another service |
| 3.1 | should return the removed requirement and the remaining set |
| 3.2 | should report a repeated removal as not found |
| 3.3 | should remove the last requirement and let the permission sets alone limit access |
| 4.1 | should keep every accepted parallel addition |
| 4.2 | should accept exactly one of two parallel additions for one service |
| 4.3 | should never accept two parallel changes that together break coverage |
| 5.1 | should reject an unknown service or scope and name it |
| 5.2 | should reject an invalid type, an empty scope name, and conflicting scope members |
| 5.3 | should reject a service that no permission set covers |
| 5.4 | should reject a removal that a mandatory permission set depends on |
| 5.5 | should reject a first requirement that blocks another mandatory set and accept a full replacement |
| 5.6 | should not let an outdated requirement block changes to other requirements |
| 6.1 | should write one audit record per change with the sets before and after |
| 6.2 | should write no audit record and log no rejected value for other requests |
| 6.3 | should still clear requirements in a full replacement without the field |

**Specific points**:

- 1.1 runs its check for two agents in the same `It()`, one with `client_id` and one with `client_uris`, because an agent cannot have both. All other optional fields are set, including `icon_svg`, metadata, and links. It compares the complete `GET` response before and after, without `updated_at` and `service_requirements` (SC-003).
- 3.3 checks access through the consent view of a user, not only through the stored list.
- 4.1 sends 50 parallel changes for 50 services (SC-002).
- 2.3 repeats the request 10 times (SC-005). It also sends back the `GET` response of a requirement whose scope list a full replacement stored as `null`.
- 1.5 includes requests in which both the agent UUID and the service are unknown. The response is `agent not found`.
- 6.3 covers replacement by ID and by External ID.

**Red phase**: The tests compile against the existing helpers and use only HTTP. Before implementation, they fail because the routes return `404` without the contract body. Scenario 6.3 describes existing behavior, so it passes from the start; it protects FR-021 and is not a new behavior.

**Test data**: Fixtures from `tests/e2e/fixtures/` for agents, services, and capabilities. One new fixture creates the shared cast of the spec through the Admin API.

**Bootstrap**: `bootstrap.NewStorageFactory`, `NewServerFactory`, and `NewAdminTestServer`, with a fresh database clone for each test. Audit tests use the log capture of `grant_diagnostics_test.go`. No mock upstream and no new matcher is needed.

### Unit & Integration Tests

| Layer | Location | Coverage |
|---|---|---|
| Domain | `internal/domain/agents/service_requirements_test.go` | State table, check order, positions, unchanged `PUT`, failed lookups, audit key set |
| Domain | `internal/domain/thirdparty/service_test.go` | Shared scope check, clean messages, no log from the new validator, no decryption |
| Domain | `internal/domain/storage/service_requirement_test.go` | `Equal`: nil and empty lists, scope order |
| Handler | `internal/adapters/http/handlers/admin/agent_service_requirements_handler_test.go` | Error table, body limits, reference preference, `Location`, log reasons |
| Repository | `internal/adapters/storage/postgres/agent_service_requirements_integration_test.go` | Columns written, `NULL` for an empty set, missing agent and service, rollback on a callback error, timeout of the lock wait, spans |
| Concurrency | same package, two adapters on one database | DB-003: parallel targeted changes, full replacement, agent deletion, permission-set update, capability-group update, service deletion; refresh rotation is not blocked (R2) |

Tests are written first (Principle VIII). Concurrency tests use channels and `pg_stat_activity`, not fixed sleeps. Coverage goals: every error path of the contract in unit tests, and 100% of the acceptance scenarios in E2E tests.

## Risks

| Risk | Mitigation |
|---|---|
| A full replacement overwrites a targeted change when the write lock ends early ([zalando-incubator/agentic-identity-broker#688](https://github.com/zalando-incubator/agentic-identity-broker/issues/688)) | Known and accepted in the spec. Targeted changes stay safe among themselves through the row lock |
| An administrator removes the last requirement and widens access without noticing | The response shows the empty set. The API description and the guide state the effect |
| A change makes an agent's self-grant stale | Same effect as a full replacement. The API description and the guide state it |
| The two write paths drift apart | Shared scope check, coverage check, audit function, and response mapping; the ADR records the one deliberate difference |

## Complexity Tracking

There is no constitution violation to justify.

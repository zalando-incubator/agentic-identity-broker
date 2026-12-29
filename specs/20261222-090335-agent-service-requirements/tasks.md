# Tasks: Per-agent service requirements sub-resource

**Input**: [spec.md](spec.md), [plan.md](plan.md), [research.md](research.md), [data-model.md](data-model.md), [contracts/](contracts/), [quickstart.md](quickstart.md)

**Prerequisites**: A1 (Admin API 4.5.0) and D1 (`FOR NO KEY UPDATE`) are approved; see plan.md § Approval Items.

**Tests**: Mandatory (Principles VIII and XIII). Write each test before the code that makes it pass, and see it fail for the expected reason. A test must compile: if it needs a function or type that does not exist, add the declaration without its behavior first. Do not use skips, pending markers, or placeholder failures.

**Organization**: Tasks are grouped by user story. Task IDs follow the execution order. Paths are relative to the repository root. T021 declares the names that the later tests use. Names such as `research.md` R4 refer to this feature directory.

**Format**: `[ID] [P?] [Story?] Description`. `[P]` means that the task changes other files than the tasks next to it and does not need their results.

## 🔒 Feature Scope [MANDATORY]

- Each task cites a requirement, an acceptance scenario, or a binding constraint.
- The full agent replacement keeps its behavior, messages, and logs (FR-021). Do not correct them here.
- Out of scope: replacing the whole set, a separate table, conditional requests, UI, and sub-resources for other agent fields (spec, Assumptions).

---

## Phase 0: Pre-implementation Refactoring

**Purpose**: Make existing code callable from the second write path, without a behavior change. Commit this phase separately, before the feature commits. Existing tests stay unchanged.

- [X] T001 Add `ServiceRequirement.Equal` to `internal/domain/storage/service_requirement.go`, with table tests in `internal/domain/storage/service_requirement_test.go`, and use it in `sameDefinition` in `internal/domain/agents/reconcile.go` (FR-007; data-model.md § ServiceRequirement)
- [X] T002 Extract the `agents.agent.updated` audit call from `persistUpdate` into one function in `internal/domain/agents/service.go`; keep the event, message, level, and exact key set (FR-019; research.md R9)
- [X] T003 [P] Extract the pure check that finds the first scope a service does not define from `ValidateServiceRequirements` in `internal/domain/thirdparty/service.go`; keep the existing messages and log record (FR-012; research.md R5)
- [X] T004 [P] Extract the mapping from `storage.ServiceRequirement` to `ServiceRequirementResponse` from `toResponseWithServiceMap` in `internal/adapters/http/handlers/admin/agents_handler.go` into a function that a second handler can call (FR-009; research.md R7)
- [X] T005 [P] Make the snapshot query of `GetWithServiceAccountLinks` in `internal/adapters/storage/postgres/agent_repository.go` run on a given executor, so that it can also run in a transaction (DB-002; research.md R1)
- [X] T006 Run `just check`, `just test`, and `just test-integration-postgres`; confirm that no existing test changed, and commit Phase 0 (SC-007)

**Checkpoint**: All existing tests pass unchanged, and behavior is the same.

---

## Phase 1: Setup

No setup is necessary. The feature adds no dependency, tool, or configuration.

---

## 🔒 Phase 2: Design Preconditions (Blocking Prerequisites) [MANDATORY]

**⚠️ CRITICAL**: Production code for the feature starts after this phase.

### Phase 2a: Domain Model & Glossary [MANDATORY]

- [X] T007 Create `adrs/<UTC creation time>-agent-service-requirement-subresource.md` with status Accepted and the four decisions of `research.md` R11, and add it to the ADR indexes in `AGENTS.md` and `ARCHITECTURE.md` (Principle II; plan ADR1)
- [X] T008 Extend the ServiceRequirement glossary entry in `ARCHITECTURE.md` with the targeted operations and their check order, as in `data-model.md` § Operations; no new term is needed (Principle V)

### Phase 2b: Configuration Design [MANDATORY]

- [X] T009 Confirm that no parameter is added to `internal/ports/config.go`; `examples/config/`, `docs/configuration.md`, and `charts/agentic-identity-broker/` stay unchanged (Principle VII)

### Phase 2c: API Design [MANDATORY]

- [X] T010 Add `contracts/openapi-fragment.yaml` and the version entry of `contracts/admin-api.md` to `api/admin/openapi.yaml` without a change to an existing schema, set version `4.5.0` or the next free minor version, and run `just openapi-validate` (API-001 to API-005)
- [X] T011 Add the Admin API version entry and the five endpoints to `ARCHITECTURE.md` (Principles II, IV)

`just openapi-routes`, and therefore `just check`, reports operations without a route until T041 is complete. Do not add an exception for them.

### Phase 2d: PostgreSQL Schema Design [MANDATORY]

- [X] T012 Confirm that `migrations/` needs no change: the column and the GIN index of migration `005` are sufficient, and an empty set is stored as SQL `NULL` (DB-001; research.md R3)

### Phase 2e: Frontend/Design System Review

Not applicable. There is no UI change.

### Phase 2f: E2E Acceptance Test Design [MANDATORY]

Each `It()` maps to one scenario, uses the text of plan.md § Testing Strategy, and has a comment with the spec path, user story, and scenario number. Use `Describe` → `Context` → `It`, a new database for each test, and only HTTP requests for the behavior under test.

- [X] T013 Create the shared fixture and request helpers in `tests/e2e/agent_service_requirements_support_test.go`: the shared cast of the spec, created through the Admin API, requests for the five operations, and a comparison of all other agent fields (SC-003)
- [X] T014 [P] Write scenarios 1.1–1.5, 2.1–2.4, and 3.1–3.3 in `tests/e2e/agent_service_requirements_test.go`; 1.1 checks one agent with `client_id` and one with `client_uris`, each with every other optional field set, 1.5 includes requests with an unknown agent UUID and an unknown service, 2.3 repeats the request 10 times and sends back a `GET` response with `null` scopes that a full replacement stored, and 3.3 checks the consent view of a user (SC-001, SC-003, SC-005)
- [X] T015 [P] Write scenarios 4.1–4.3 in `tests/e2e/agent_service_requirements_concurrency_test.go`; 4.1 sends 50 parallel changes for 50 services (SC-002)
- [X] T016 [P] Write scenarios 5.1–5.6 in `tests/e2e/agent_service_requirements_rules_test.go`; after each rejection, compare the stored agent with its earlier state (SC-004)
- [X] T017 [P] Write scenarios 6.1–6.3 in `tests/e2e/agent_service_requirements_audit_test.go` with the log capture of `tests/e2e/grant_diagnostics_test.go`; assert `actor`, the exact key set, that no record contains a rejected value from a request body, and that the rejection record contains no value from the request (FR-020, SC-006)
- [X] T018 Run the four new `tests/e2e/agent_service_requirements*_test.go` files with the backend E2E suite: 23 scenarios fail because the operations do not exist, and 6.3 passes because it protects existing behavior (Principle XIII)
- [X] T019 Compare the four journeys in `spec.md` with `contracts/admin-api.md` and the scenarios; correct any difference before implementation (Principle XIV)

### Phase 2g: Observability Design [MANDATORY]

- [X] T020 Read `coding-standards/LOGGING.md` and `coding-standards/OPENTELEMETRY.md` and confirm `contracts/observability.md`: one reused audit event, one rejection record, one failure record, two spans, no metric, and no new attribute key. Add the exception of its section 1 to `coding-standards/LOGGING.md` section 8, in the same pull request as T002, and state it in the pull request description (Principle XV)

**Checkpoint**: The contract, the ADR, and all acceptance tests exist.

---

## Phase 2.7: Entity Boilerplate

Skipped. There is no new entity.

---

## Phase 2.5: Foundational Infrastructure

**Purpose**: The locked storage change and the credential-free lookups that every story uses.

### Declarations

- [X] T021 Add the declarations that the tests of Phases 2.5 to 8 need, without behavior and without a route, and run `just build` (Principle VIII; data-model.md §§ Operations and Ports):
  - `internal/ports/storage.go`: `AgentServiceRequirementRepository` with `//repolint:drivenport`, and `ErrRequiredServiceNotFound`; add the catalog row to `internal/ports/AGENTS.md`
  - `internal/domain/storage/service_requirement.go`: `ServiceRequirementsWrite` with the fields `ServiceRequirementsWrite.Requirements`, `ServiceRequirementsWrite.Written`, and `ServiceRequirementsWrite.UpdatedAt` as defined in `data-model.md` § Ports
  - `internal/domain/agents/service_requirements.go`: the errors (including `ErrServiceReferenceMismatch` and `ServiceRequirementError`), `WithServiceRequirements`, the five operations taking raw references, and `ServiceRequirementChange` with the fields `ServiceRequirementChange.AgentID`, `ServiceRequirementChange.Requirement`, `ServiceRequirementChange.Requirements`, and `ServiceRequirementChange.Outcome` as defined in `data-model.md` § Operations
  - `internal/adapters/storage/postgres/agent_service_requirements.go`: `WithLockedServiceRequirements`
  - `internal/domain/thirdparty/service.go`: `ValidateServiceRequirement`, `ResolveExistingServiceID`, and `GetByIDsWithoutSecrets`
  - `internal/adapters/http/handlers/admin/agent_service_requirements_handler.go`: `AgentServiceRequirementsHandler` with its consumer interfaces and five methods that return `501`

### Tests first

- [X] T022 [P] Write repository tests in `internal/adapters/storage/postgres/agent_service_requirements_integration_test.go` (build tag `integration`): only `service_requirements` and `updated_at` change; an empty set is SQL `NULL`; a nil write or a callback error stores nothing; a missing agent and a missing written service return their documented errors; both spans have the documented names and outcomes (FR-006, DB-002; data-model.md § Ports; contracts/observability.md § 3)
- [X] T023 [P] Write lock tests with two adapters on one database in `internal/adapters/storage/postgres/agent_service_requirements_concurrency_integration_test.go`: a second locked change waits and then reads the first result; a deletion that comes first gives "not found"; a deletion that comes second waits; the written service cannot be deleted before the commit; `RefreshTokenSessionRepo.MarkUsed` does not wait; a change that waits for the row lock longer than the write timeout returns a timeout error and stores nothing (FR-017, DB-003, API-002; Principle IX; research.md R1, R2, R6, R12)
- [X] T024 [P] Write tests in `internal/domain/thirdparty/service_test.go` for `ValidateServiceRequirement`, `ResolveExistingServiceID`, and `GetByIDsWithoutSecrets`: same undefined scope as the list validator, message without an index, no log record, UUID and canonical-ID resolution with existence verification, `ports.ErrRequiredServiceNotFound` for an unknown service, and no call to decryption (FR-008, FR-011, FR-012, FR-016, FR-020, SR-003; research.md R5, R7, R8)

### Implementation

- [X] T025 Implement `WithLockedServiceRequirements` in `internal/adapters/storage/postgres/agent_service_requirements.go` with the transaction steps of `data-model.md` § Transaction of one change; run the callback with the caller's context between the two spans, limit each storage step with the timeouts of that section, and lock the service only when `ServiceRequirementsWrite.Written` (`data-model.md` § Ports) is set (DB-002, Principle IX; research.md R1, R2, R3, R6)
- [X] T026 Expose the repository in `internal/adapters/storage/factory.go` and in the storage interface of `internal/app/builder.go` (Principle XII)
- [X] T027 [P] Implement `ValidateServiceRequirement`, `ResolveExistingServiceID`, and `GetByIDsWithoutSecrets` in `internal/domain/thirdparty/service.go` on the shared check of T003 (research.md R5, R7, R8)
- [X] T028 Add `ValidateServiceRequirement` and `ResolveExistingServiceID` to `agents.ServiceRequirementValidator` in `internal/domain/agents/service.go` and to its test doubles in `internal/domain/agents/service_test.go`, `internal/domain/agents/review_validation_test.go`, `internal/app/builder_test.go`, `internal/adapters/storage/postgres/agent_grant_concurrency_integration_test.go`, and `tests/integration/agent_resolver_test.go` (research.md R5, R7)
- [X] T029 Describe both spans in `docs/reference/telemetry-descriptions.yaml`, run `just telemetry-doc`, and commit `docs/reference/telemetry.md` (Principle XV)

**Checkpoint**: T022 to T024 pass. No route exists yet.

---

## Phase 3: User Story 1 - Add and read single requirements (Priority: P1) 🎯 MVP

**Goal**: List requirements, read one, and add one, with all locks, rules, and audit in place from the start.

**Independent Test**: Add a requirement to an agent with `client_id` and to one with `client_uris`, each with every other optional field set. Read each agent before and after: only the requirement and the update time differ.

### Tests for User Story 1 ⚠️

- [X] T030 [P] [US1] Write domain tests in `internal/domain/agents/service_requirements_test.go` for `ListServiceRequirements`, `GetServiceRequirement`, and `AddServiceRequirement`: UUID and canonical-ID resolution with agent-before-service precedence (including unknown agent UUID with unknown service), `ServiceRequirementError` carrying resolved `AgentID`, last position, conflict, invalid requirement, unknown service, uncovered and ungrantable resulting sets, a failed permission-set or capability lookup, unchanged other requirements, and one audit record after the commit (FR-001, FR-002, FR-005, FR-006, FR-008, FR-011, FR-012 to FR-014, FR-019, SR-002; research.md R4, R7)
- [X] T031 [P] [US1] Write handler tests in `internal/adapters/http/handlers/admin/agent_service_requirements_handler_test.go` for `GET` and `POST`: the applicable rows and the order of the error table, the 64 KiB limit, unknown members, `Location`, `Prefer`, `Vary`, an empty list as `[]`, a `null` scope list in the request and in a stored requirement, `agent not found` when the agent UUID and the service are both unknown, response bodies that match `AgentServiceRequirement` with UUIDs, canonical IDs, and the UUID fallback, and `500` and `504` without details (FR-008, FR-009, FR-011, API-002, API-003; contracts/admin-api.md)

### Implementation for User Story 1

- [X] T032 [US1] Implement both reads and `AddServiceRequirement` in `internal/domain/agents/service_requirements.go`, including agent-before-service reference resolution and `ServiceRequirementError` wrapping after agent resolution. One private function runs every change: write lock, row lock, and check order of `research.md` R4, with the audit function of T002. Apply the rules of `ServiceRequirement.ServiceID`, `ServiceRequirement.RequirementType`, `ServiceRequirement.RequiredScopes`, and `ServiceRequirement.RequireAllScopes`, each defined in `data-model.md` § ServiceRequirement, and store an absent scope list as an empty array. Fill `ServiceRequirementChange.AgentID`, `ServiceRequirementChange.Requirements`, and `ServiceRequirementChange.Outcome` as defined in `data-model.md` § Operations (FR-001, FR-002, FR-005, FR-006, FR-008, FR-011, FR-012 to FR-019; research.md R7)
- [X] T033 [US1] Implement list, read, and add of `AgentServiceRequirementsHandler` in `internal/adapters/http/handlers/admin/agent_service_requirements_handler.go`: pass raw path/body references to `agents.Service` without probing target existence, decode bodies, call `FinalizeRequestSecurityContext` before the write, use the response mapping of T004, load names through `GetByIDsWithoutSecrets`, map errors from the error table, read `AgentID` from `ServiceRequirementChange` for `Location` and from `ServiceRequirementError` for rejection records, and write rejection and failure records (FR-008, FR-009, FR-011, FR-016, FR-020, SR-003, SR-004; research.md R7, R8; contracts/observability.md § 2)
- [X] T034 [US1] Wire the repository and the handler in `internal/app/builder.go` and `internal/app/handlers.go`, and register the two `GET` routes and `POST` next to the self-grant routes in `internal/adapters/http/routing/admin.go`; extend `internal/adapters/http/routing/admin_test.go` (API-001, SR-001, Principle XII)
- [X] T035 [US1] Run scenarios 1.1–1.5 in `tests/e2e/agent_service_requirements_test.go` until they pass

**Checkpoint**: An administrator can add and read requirements. The operation is as safe as a full replacement.

---

## Phase 4: User Story 2 - Set a requirement to a desired state (Priority: P1)

**Goal**: One repeatable request adds, replaces, or leaves a requirement.

**Independent Test**: Send the same `PUT` twice. The first one returns `201`. The second one returns `200` and stores nothing.

### Tests for User Story 2 ⚠️

- [X] T036 [P] [US2] Extend `internal/domain/agents/service_requirements_test.go` for `SetServiceRequirement`: the "Set" columns of the state table in `data-model.md`, matching `bodyServiceRef`, unknown or mismatched `bodyServiceRef` returning `ErrServiceReferenceMismatch` (not `ports.ErrRequiredServiceNotFound`), position kept, complete replacement, nil and empty scope lists equal, changed scope order stored, and an outdated identical requirement rejected (FR-003, FR-006, FR-007, FR-010)
- [X] T037 [P] [US2] Extend `internal/adapters/http/handlers/admin/agent_service_requirements_handler_test.go` for `PUT`: `201` and `200`, absent, `null`, matching, and different `service_id` as UUID and canonical ID, and a body copied from a `GET` response, also with `null` scopes (FR-003, FR-007, FR-010)

### Implementation for User Story 2

- [X] T038 [US2] Implement `SetServiceRequirement` in `internal/domain/agents/service_requirements.go` and `PUT` in `internal/adapters/http/handlers/admin/agent_service_requirements_handler.go`, register the route in `internal/adapters/http/routing/admin.go`, and run scenarios 2.1–2.4 until they pass (FR-003, FR-007, FR-010)

**Checkpoint**: Automation can declare a requirement repeatedly without extra writes or audit records.

---

## Phase 5: User Story 3 - Remove a requirement (Priority: P1)

**Goal**: Remove one requirement and see the remaining set.

**Independent Test**: Remove one of two requirements. The response has the removed one and the remaining set, and a second request returns `404`.

### Tests for User Story 3 ⚠️

- [X] T039 [P] [US3] Extend `internal/domain/agents/service_requirements_test.go` for `RemoveServiceRequirement`: order of the others, missing requirement, last requirement, and removal of a requirement with outdated scopes (FR-004, FR-006, FR-015)
- [X] T040 [P] [US3] Extend `internal/adapters/http/handlers/admin/agent_service_requirements_handler_test.go` for `DELETE`: `200` with the removed requirement and `[]`, and the three different `404` responses (FR-004, FR-005, FR-011)

### Implementation for User Story 3

- [X] T041 [US3] Implement `RemoveServiceRequirement` in `internal/domain/agents/service_requirements.go` and `DELETE` in `internal/adapters/http/handlers/admin/agent_service_requirements_handler.go`, register the route in `internal/adapters/http/routing/admin.go`, run `just openapi-routes`, and run scenarios 3.1–3.3 until they pass (FR-004, FR-005, FR-015, API-001)

**Checkpoint**: All five operations exist, and `just check` passes.

---

## Phase 6: User Story 4 - Keep every parallel change (Priority: P1)

**Goal**: Prove that concurrent changes lose nothing and store no invalid state. The locks exist since T025 and T032.

**Independent Test**: Send 50 parallel changes for different services. All accepted ones are in the final set.

### Tests for User Story 4 ⚠️

- [X] T042 [US4] Extend `internal/adapters/storage/postgres/agent_service_requirements_concurrency_integration_test.go` with `agents.Service` on two adapters: 50 parallel additions; two additions of one service; a targeted change with a full replacement, with an agent deletion, and with a permission-set update that together would break coverage; and a targeted change with a capability-group update, which are applied one after the other. Order the steps with channels and `pg_stat_activity`, not with sleeps (FR-017, FR-018, DB-003, SC-002; research.md R12)

### Implementation for User Story 4

- [X] T043 [US4] Run T042 and scenarios 4.1–4.3 until they pass; correct lock order or lock scope only in `internal/domain/agents/service_requirements.go` and `internal/adapters/storage/postgres/agent_service_requirements.go` (FR-017, FR-018)

**Checkpoint**: The concurrency promises hold across two replicas.

---

## Phase 7: User Story 5 - Refuse changes that break the agent (Priority: P1)

**Goal**: Prove that no targeted operation is weaker than a full replacement.

**Independent Test**: Send each kind of invalid change. Each is refused with a message that names the cause, and the agent stays the same.

### Tests for User Story 5 ⚠️

- [X] T044 [US5] Add a table test to `internal/domain/agents/service_requirements_test.go` that sends the same resulting set through the targeted operations and through `UpdateAgent`, and expects the same decision for each rule; include shared coverage by one capability and an outdated scope in another requirement as the one permitted difference (FR-012 to FR-016, SC-004)

### Implementation for User Story 5

- [X] T045 [US5] Run T044 and scenarios 5.1–5.6 until they pass; correct rule order or messages only in `internal/domain/agents/service_requirements.go`, `internal/domain/thirdparty/service.go`, and the error mapping of `internal/adapters/http/handlers/admin/agent_service_requirements_handler.go` (FR-012 to FR-016)

**Checkpoint**: Both write paths reach the same decisions, except for the approved difference.

---

## Phase 8: User Story 6 - Trace changes and keep existing clients working (Priority: P2)

**Goal**: Complete audit records, no rejected values in logs, and no change for existing clients.

**Independent Test**: Make one change of each kind and rebuild it from its audit record. Run the existing agent tests unchanged.

### Tests for User Story 6 ⚠️

- [X] T046 [P] [US6] Add audit tests to `internal/domain/agents/service_requirements_test.go`: exact key set without `operator_principal`, sets before and after a sequence of add, set, and remove, and no record for reads, rejections, unchanged requests, and failed commits (FR-019, FR-020)
- [X] T047 [P] [US6] Add log tests to `internal/adapters/http/handlers/admin/agent_service_requirements_handler_test.go`: each `reason` value, `agent_id` only after the agent is resolved, and no request value, body, or client secret in any record (FR-020, SR-003; contracts/observability.md §§ 2 and 4)

### Implementation for User Story 6

- [X] T048 [US6] Run T046, T047, scenarios 6.1–6.3, and the existing agent E2E tests until they pass without a change to an existing test; correct records only in `internal/domain/agents/service_requirements.go` and `internal/adapters/http/handlers/admin/agent_service_requirements_handler.go` (FR-019 to FR-021, SC-006, SC-007)

**Checkpoint**: All 24 scenarios pass.

---

## 🔒 Phase 9: Constitution Compliance Verification [MANDATORY]

### Documentation

- [X] T049 [P] Add one section to `docs/guides/manage-agents-and-services.md`: the five operations with one example, the effect of the first and the last requirement, the full replacement for requirements that depend on each other, a self-grant that becomes stale, and reading the current state before a request is repeated after `500` or `504`; keep it end-user documentation (API-005)
- [X] T050 [P] Compare `ARCHITECTURE.md`, `internal/ports/AGENTS.md`, and the new ADR with the final code and correct differences (Principle II)

### Design Phase Verification [MANDATORY]

- [X] T051 Verify that each task in `specs/20261222-090335-agent-service-requirements/tasks.md` traces to a requirement, scenario, or binding constraint, and that no unrelated correction is in the diff (Feature Scope)
- [X] T052 Verify the glossary in `ARCHITECTURE.md`, the unchanged `examples/config/` and `migrations/`, the approval in plan.md, and the journeys in spec.md (Principles V, VII, IX, X, XIV; API-006)

### Implementation Phase Verification [MANDATORY]

- [X] T053 Verify that the responses match `api/admin/openapi.yaml` for all five operations, including headers, and that `docs/api/` needs no change because it covers only the End-User API (Principles IV, X)
- [X] T054 Verify in `internal/domain/agents/`, `internal/adapters/`, and `internal/app/` that the rules are in the domain, the handler calls no driven port, wiring is only in the builder, and unit tests use focused port fakes (Principles VI, IX, XII)
- [X] T055 Verify in `internal/adapters/http/routing/admin.go` that the new routes use the administrator boundary, and in the new code that no secret is decrypted, no failed check is ignored, and no cryptography is added (Principles I, III; SR-001 to SR-003)
- [X] T056 Apply the review checklists of `coding-standards/LOGGING.md` and `coding-standards/OPENTELEMETRY.md`; verify that the exception of T020 is the only amendment, that no lint check is suppressed, and that `docs/reference/telemetry.md` is current (Principle XV)
- [X] T057 Verify that the 24 `It()` blocks in `tests/e2e/agent_service_requirements*_test.go` each map to one scenario with a comment, without skips or pending markers, and changed only in fixtures during implementation (Principles VIII, XIII)
- [X] T058 Follow `specs/20261222-090335-agent-service-requirements/quickstart.md`, including the manual check, and correct the guide where it differs from the result
- [X] T059 Run `just verify` from the root `justfile` and report every failure or skipped step (CONTRIBUTING.md)

---

## Dependencies & Execution Order

```text
Phase 0 → Phase 2 → Phase 2.5 → US1 → US2 → US3 → US4, US5, US6 → Phase 9
```

- **Phase 0** has no dependency. Its commit comes first.
- **Phase 2** blocks all production code. T013 comes before T014 to T017.
- **Phase 2.5** needs T003 and T005. T021 comes before all other tasks of the phase, so that the tests compile. T025 comes before T026 and T029. T027 comes before T028, because the builder passes the provider service as the extended interface.
- **US1** implements the first operations and the wiring in the files of T021. US2 and US3 extend the same files, so run them one after the other.
- **US4, US5, and US6** check all three write operations and need US1 to US3. Their tests can be written in parallel. Corrections touch the same files, so apply them one after the other.
- **Phase 9** needs all stories. T059 is last.

## Parallel Opportunities

| Phase | Parallel tasks |
|---|---|
| Phase 0 | T003, T004, T005 |
| Phase 2 | T014, T015, T016, T017 after T013 |
| Phase 2.5 | T022, T023, T024 after T021; later T027 next to T025 |
| US1 | T030, T031 |
| US2 | T036, T037 |
| US3 | T039, T040 |
| US4 to US6 | T042, T044, and T047 |
| Phase 9 | T049, T050 |

Example for User Story 1:

```text
Task: "T030 domain tests in internal/domain/agents/service_requirements_test.go"
Task: "T031 handler tests in internal/adapters/http/handlers/admin/agent_service_requirements_handler_test.go"
```

## Implementation Strategy

1. **MVP**: Phase 0, Phase 2, Phase 2.5, and US1. Administrators can then add and read requirements safely. Locks, rules, and audit are part of US1, so no intermediate state is weaker than the full replacement.
2. **Increments**: Add US2, then US3. Validate each story with its scenarios.
3. **Proof**: US4, US5, and US6 add the tests that show concurrency, equal rules, and audit across all operations.
4. **Merge unit**: Ship all phases in one pull request. The OpenAPI document describes all five operations, and `just openapi-routes` fails until each one has a route.
5. **Commits**: One commit for Phase 0, one or more for Phase 2, and at least one per later phase. Sign each commit off.

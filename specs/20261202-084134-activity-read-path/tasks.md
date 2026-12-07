# Tasks: Activity Read Path

**Input**: Design documents from `specs/20261202-084134-activity-read-path/`.
**Prerequisites**: `spec.md`, `plan.md`, `research.md`, `data-model.md`, `contracts/`, `quickstart.md`.
**Delivery**: One branch and one pull request, [PR 675](https://github.com/zalando-incubator/agentic-identity-broker/pull/675). The phases below are the order of work and of commits.
**Tests**: Mandatory red-green-refactor under Principles VIII and XIII. A test is written before the behavior that it exercises. A red test compiles and fails on a real assertion.
**Format**: `- [ ] T001 [P?] [USn?] Description with file path`. Paths are repository-relative.
**Organization**: Phase 2 and Phase N keep the required template sections. User Stories 1 and 2 share Phase 3, because the spec states that the two cannot ship apart.
**Skipped phases**: Phase 0 (no refactoring: the feature adds methods and packages) and Phase 2.7 (no new entity). Phase 2e does not apply: the feature changes no frontend file.
**Parallel rule**: `[P]` applies only after the task's stated prerequisites and only between tasks that change different files.

## 🔒 Feature Scope [MANDATORY]

Every task cites a requirement, an acceptance scenario, a success criterion, or a binding
principle. The feature ends with `GET /api/me/activity` for the one event `consent.grant.revoked`.

Out of scope, by `spec.md`: a second event type, filters, a UI, an administrator read, erasure,
SSF, and any change to the ledger's write path, schema, or retention.

A finding outside this scope is reported to the user and is not fixed here.

**Validation ownership**: Do not run container-backed recipes (`just test-integration-infra`) in a
sandbox without Docker. Such tests can first run in CI. Until they run, report them as
unvalidated.

---

## Phase 1: Setup — approvals

**Purpose**: Record the confirmations that implementation depends on (plan.md, Approval Items).

- [ ] T001 Record the maintainer's confirmation of the API contract in `specs/20261202-084134-activity-read-path/plan.md` (Approval Items, API-ACTIVITY) and in the description of PR 675: the operation, schemas, error bodies, version `2.1.0`, and the three points of `contracts/activity-api.md` (API-005, Principle X)
- [ ] T002 Record the maintainer's answer to SPEC-US3.6 and DOC-ENABLED in `specs/20261202-084134-activity-read-path/plan.md` (Approval Items) (Principle X, research R6, research R15)

**Checkpoint**: API-ACTIVITY is approved. No task of Phase 2c or later starts before T001.

---

## 🔒 Phase 2: Design Preconditions (Blocking Prerequisites) [MANDATORY]

**Purpose**: Complete domain, configuration, API, database, journey, and E2E design before implementation.

### Phase 2a: Domain Model & Glossary [MANDATORY]

- [ ] T003 Check `specs/20261202-084134-activity-read-path/data-model.md` against the Key Entities of `spec.md`: Activity Entry, Supported Activity Event, Activity Cursor, and their invariants. Correct a difference in `data-model.md` (Principle V)
- [ ] T004 [P] Add the terms Activity Entry, Supported Activity Event, Activity Cursor, and Owner-Matchable Principal Policy to the glossary of `ARCHITECTURE.md`. Add to section 4.3 the owner-scoped reader, the rule for a principal policy change (research R3), and the pagination convention of the end-user API (research R11) (Principles II and V, FR-007)
- [ ] T005 [P] Add the same four terms to the Domain Glossary of `AGENTS.md` (Principle V)

**Checkpoint**: Domain model and glossary are complete.

### Phase 2b: Configuration Design [MANDATORY]

- [ ] T006 Confirm that the feature adds no configuration parameter (SC-007). Extend the description of `domain_events.enabled` in `docs/configuration.md`: the setting also controls the activity API (FR-019, Principle VII)
- [ ] T007 [P] Extend the comment of `domain_events.enabled` in `examples/config/domain-events.yaml` in the same way, and check that the entry in `examples/config/README.md` is still correct (FR-019, Principle VII)
- [ ] T008 [P] Extend the description of `broker.domainEvents.enabled` in `charts/agentic-identity-broker/values.yaml` and `charts/agentic-identity-broker/README.md`. Change no value, template, or schema (FR-019, Principle VII)

**Checkpoint**: Configuration text is complete. No key, default, or template changed.

### Phase 2c: API Design [MANDATORY]

- [ ] T009 Write the operation `listMyActivity`, the schemas, and the examples of `contracts/activity-api.md` into `api/enduser/openapi.yaml`, and raise `info.version` to `2.1.0`. Requires T001 (API-001 to API-006, Principles IV and X)
- [ ] T010 [P] Confirm that `api/admin/openapi.yaml` needs no change (API-001)

**Checkpoint**: The confirmed contract is in the OpenAPI file.

### Phase 2d: Database Design [MANDATORY]

- [ ] T011 Confirm that the feature needs no migration: `migrations/053_create_domain_events.up.sql` already creates `idx_domain_events_principal (principal, occurred_at DESC, id DESC)`, which the query of research R7 uses. Add no file to `migrations/` (DB-001, DB-002, SC-007)

**Checkpoint**: No schema change.

### Phase 2f: E2E Acceptance Test Design [MANDATORY]

- [ ] T012 Add a configuration fixture with in-memory storage and a parameter for `domain_events.enabled` to `tests/e2e/fixtures/domain_events.go` (plan.md Test Data Strategy, Principle XIII)
- [ ] T013 [P] Add a helper to `tests/e2e/helpers/domain_events.go` that builds an occurrence with a given principal, identifier, event time, and attributes, and stores it through the production port `DomainEvents().Append` (plan.md Test Data Strategy; no test-only production API)
- [ ] T014 Create `tests/e2e/activity_read_path_test.go` with `Describe("Activity read path")` and one `It` for each of US1.1 to US1.6, with the descriptions of the plan's scenario mapping and a comment that names each scenario (Principle XIII)
- [ ] T015 Add one `It` for each of US2.1 to US2.5 to `tests/e2e/activity_read_path_test.go` (Principle XIII)
- [ ] T016 Add one `It` for each of US3.1 to US3.6 to `tests/e2e/activity_read_path_test.go` (Principle XIII)
- [ ] T017 Add the `It` for US4.1, in a `Context` with the ledger disabled, to `tests/e2e/activity_read_path_test.go` (Principle XIII)
- [ ] T018 Run `ginkgo -v --focus "Activity read path" ./tests/e2e/`. Check that the scenarios fail on their assertions, with no `XIt`, `PIt`, or `Skip()`. State the observed result of US1.4, which can pass from the start (plan.md, E2E Red Phase). Write the line numbers into the scenario mapping of `specs/20261202-084134-activity-read-path/plan.md` (Principle XIII)
- [ ] T019 Review Journeys 1 to 5 of `specs/20261202-084134-activity-read-path/spec.md` against the scenarios and against `api/enduser/openapi.yaml`: links, HTTP exchanges, and bodies. The feature has no UI wireframe and no JWT output (Principle XIV)

**Checkpoint**: The 18 scenarios are written before the implementation.

### Phase 2g: Observability Design [MANDATORY IF TELEMETRY]

- [ ] T020 Check `specs/20261202-084134-activity-read-path/contracts/observability.md` against `coding-standards/LOGGING.md` and `coding-standards/OPENTELEMETRY.md`: one span, two log records, no metric, no new span attribute namespace. Confirm the two safety tests that it names: a failed read logs no cursor and no `error` value, and the span has no principal (Principle XV, FR-005)

**Checkpoint**: The observability contract agrees with the binding standards.

---

## Phase 2.5: Foundational Infrastructure

**Purpose**: The read port in both adapters, the principal policy port, and the cursor. All user stories need them.

### Read port (contracts/ports.md section 1)

- [ ] T021 Add `DomainEventPosition`, `DomainEventOwnerQuery`, `DomainEventOwnerRecord`, and `DomainEventOwnerReader` to `internal/ports/storage.go` (FR-006, FR-013, FR-016, Principle IX)
- [ ] T022 Add a compiling scaffold: `ListByPrincipal` that returns a storage error in `internal/adapters/storage/memory/domain_event.go` and `internal/adapters/storage/postgres/domain_event.go`, a compile-time assertion in each, and the accessor `DomainEventOwners()` in `internal/adapters/storage/factory.go` (Principle IX, contracts/ports.md section 1)
- [ ] T023 Write the shared contract `tests/integration/storage/contract/domain_event_owner_reader.go`: literal principal comparison (case, `%`, `_`, surrounding spaces), rows without a principal, the event filter, an empty event list, descending order with equal instants, the exclusive position, the limit, input validation, and isolation of returned attributes. Use microsecond instants (data-model.md, Timestamp precision) (FR-006, FR-013, FR-016, FR-018, DB-003)
- [ ] T024 [P] Run the contract against the memory adapter in `tests/integration/storage/domain_event_owner_reader_test.go` (FR-018)
- [ ] T025 [P] Run the contract against PostgreSQL in `tests/integration/storage/infra/domain_event_owner_reader_test.go`. Add tests for the read timeout, a transaction in the context, and the query plan: it uses `idx_domain_events_principal` and has no sort node (FR-018, DB-002, DB-003, research R7)
- [ ] T026 [P] Add same-package tests for `ListByPrincipal` to `internal/adapters/storage/memory/domain_event_test.go`: a change to a returned attribute map does not change the stored row, and an empty stored document gives an empty, non-nil map (contracts/ports.md section 1)
- [ ] T027 [P] Add `ListByPrincipal` to the storage span tests in `internal/adapters/storage/postgres/span_test.go`: span name `storage.list_by_principal.domain_event`, client kind, error status, no principal attribute (contracts/observability.md, Principle XV)
- [ ] T028 [P] Implement `ListByPrincipal` in `internal/adapters/storage/memory/domain_event.go` (research R8). Requires T023, T024, T026 (FR-006, FR-013, FR-016, FR-018)
- [ ] T029 [P] Implement `ListByPrincipal` in `internal/adapters/storage/postgres/domain_event.go` with the query of research R7, explicit columns, the pool, the read timeout, and `startStorageSpan`. Requires T023, T025, T027 (FR-006, FR-013, FR-016, FR-018, DB-002)
- [ ] T030 Add the description of `storage.list_by_principal.domain_event` to `docs/reference/telemetry-descriptions.yaml`, run `just telemetry-doc`, and commit `docs/reference/telemetry.md` (Principle XV, contracts/observability.md)
- [ ] T031 Run `just test-integration`, and `just test-integration-infra` where Docker is available. The contract passes on both adapters (FR-018, SC-005)

### Principal policy port (contracts/ports.md section 2)

- [ ] T032 [P] Add `PrincipalPolicy` with `Render` and `OwnerMatchable` to the new file `internal/ports/principal_policy.go` (FR-006, FR-007, Principle VI)
- [ ] T033 Write the guard test `internal/adapters/telemetry/principal_policy_test.go`: with the declaration `true`, the policy returns every value of a table of principals unchanged (mixed case, surrounding spaces, non-ASCII, `%`, `_`, long values). The guard fails for a lower-casing policy while the declaration stays `true` (SR-006, FR-007)
- [ ] T034 Add the constant `principalPolicyOwnerMatchable`, with a comment that states the rule for a policy change (research R3), and the constructor `PrincipalPolicy()` to `internal/adapters/telemetry/principal_handler.go`. `Render` calls the `principalPolicy` function that the handler uses (FR-006, FR-007, SR-005)

### Cursor (data-model.md, Activity Cursor)

- [ ] T035 [P] Write `internal/domain/activity/cursor_test.go` for data-model.md `position.OccurredAt`, `position.ID`, and the wire form table: the round trip, every length other than 34, non-canonical base64url, padding, an unknown version, and the fuzz target `FuzzParseCursor`, which never panics and accepts only a value that encodes to itself again (FR-016, FR-017)
- [ ] T036 Implement the position, its encoding, and the strict parser in `internal/domain/activity/cursor.go`. Add `FuzzParseCursor` to the matrix of `.github/workflows/fuzz.yml` (FR-016, FR-017, Principle III: standard library only)

**Checkpoint**: The storage contract passes, the guard passes, and the cursor tests pass. T021 to T031, T032 to T034, and T035 to T036 are three independent groups.

---

## Phase 3: User Story 1 and User Story 2 (Priority: P1) 🎯 MVP

**Goal**: A signed-in user reads their own grant revocations with the documented fields only (US1). Nobody receives an event that is not theirs to see (US2).

**Independent Test**: Enable the ledger, create and revoke a grant through the end-user API, and read `GET /api/me/activity` as the same user and as another user. Store events that are not eligible and read again.

**Scope of this phase**: The service returns the newest entries up to the default limit of 50. The handler rejects every query parameter, `limit` and `cursor` included. Phase 4 adds the two parameters.

### Tests for User Stories 1 and 2 [MANDATORY - Principle VIII] ⚠️

- [ ] T037 [P] [US1] Write `internal/domain/activity/projection_test.go` for each row of data-model.md "Projection of `consent.grant.revoked`": `agent_id`, `grant_id`, `granted_permission_sets`, and every other key, with `valid_until`, `updated_at`, `revoked_at`, `refresh_cleanup`, and `references_truncated` never copied, and an extra member of a stored element not copied (FR-004, FR-011, FR-012, SR-004)
- [ ] T038 [P] [US2] Write `internal/domain/activity/references_test.go` for data-model.md "References": the members `type`, `id`, and `display_name`, the three supported types, the 255-byte and UTF-8 rule, the limit of 64, stored order kept, an invalid element omitted, and the attribute omitted when no element remains (FR-022, SR-008)
- [ ] T039 [P] [US1] Write `internal/domain/activity/service_test.go` with local doubles of `ports.DomainEventOwnerReader` and `ports.PrincipalPolicy`: the rendered principal and only eligible identifiers reach the port, a zero principal is an error, no eligible identifier gives an empty page without a storage call, a storage error is returned unchanged, and the result meets the invariants of data-model.md `Entry.ID`, `Entry.Event`, `Entry.OccurredAt`, `Entry.Attributes`, and `Page.Entries` (FR-001 to FR-003, FR-006, FR-009, FR-010, FR-020)
- [ ] T040 [US2] Add to `internal/domain/activity/service_test.go`: a supported identifier without a definition is not eligible, a definition that is not owner-visible is not eligible, and a policy that is not owner-matchable gives `ErrUnavailable` before any read (FR-007, FR-009, SR-001, SR-002)
- [ ] T041 [P] [US1] Write `internal/adapters/http/handlers/activity/list_handler_test.go`: `401` without a principal, `200` with the body form of `contracts/activity-api.md` (`data` always a list, `attributes` always an object, `occurred_at` in UTC with `time.RFC3339Nano`), and `500` with the generic body, no partial page, and the record `activity.read.failed` without a cursor and without an `error` value (FR-001, FR-003, FR-020, contracts/observability.md)
- [ ] T042 [US2] Add to `internal/adapters/http/handlers/activity/list_handler_test.go`: any query key, a repeated key, or an empty value gives `400` with `query parameter is not supported`, `ErrUnavailable` gives `404` with `activity is not available`, and no error message repeats a parameter name or value (FR-002, FR-021, SR-003, SR-007)
- [ ] T043 [P] [US1] Add a test to `internal/adapters/http/routing/enduser_test.go`: `GET /api/me/activity` is registered inside the authenticated router and answers `401` without a principal (FR-001, FR-002)
- [ ] T044 [P] [US1] Write `internal/app/activity_test.go`: the builder constructs the activity handler with in-memory storage, and construction fails when the storage accessor is nil (Principle XII, contracts/ports.md section 5)
- [ ] T045 [US2] Add to `internal/app/activity_test.go`: the unexported builder step that receives the policy logs `activity is unavailable` one time, with `event` `activity.read.unavailable` and `reason` `principal_policy`, when the ledger is enabled and the policy is not owner-matchable, and logs nothing otherwise (FR-007, contracts/observability.md)

### Implementation for User Stories 1 and 2

- [ ] T046 [US1] Implement `supportedEvents` and `projectGrantRevoked` in `internal/domain/activity/projection.go` for data-model.md "Projection of `consent.grant.revoked`": `agent_id`, `grant_id`, `granted_permission_sets` (FR-010, FR-011, FR-012, SR-004)
- [ ] T047 [US2] Implement the projection of `references` in `internal/domain/activity/projection.go` for data-model.md "References": `type`, `id`, `display_name` (FR-022, SR-008)
- [ ] T048 [US1] Implement `Entry`, `Page`, `ListRequest`, `NewService`, and `List` in `internal/domain/activity/service.go`: eligibility at construction from the supplied definitions, ownership through `PrincipalPolicy.Render`, one port call with the default limit of 50, and the projection of each record (data-model.md `Entry.Attributes`, `Page.Entries`; FR-001 to FR-006, FR-009, FR-010, FR-014)
- [ ] T049 [US2] Add `ErrUnavailable` and the owner-matchable check, before any read, to `internal/domain/activity/service.go` (FR-007, SR-001)
- [ ] T050 [US1] Implement `ListHandler` in `internal/adapters/http/handlers/activity/list_handler.go`: principal from the context, the service call, the JSON response, the generic `500`, and the record `activity.read.failed` with `error_kind`. The handler holds no rule (FR-001, FR-003, FR-020, Principle VI)
- [ ] T051 [US2] Add the strict query check and the `404` mapping of `ErrUnavailable` to `internal/adapters/http/handlers/activity/list_handler.go` (FR-021, SR-007)
- [ ] T052 [US1] Wire the feature: `EnduserHandlers.Activity` in `internal/app/handlers.go`, construction in `internal/app/builder.go` with `DomainEventOwners()`, `telemetry.PrincipalPolicy()`, and `domainevent.Definitions()`, and `authRouter.Get("/me/activity", ...)` in `internal/adapters/http/routing/enduser.go` (Principle XII, FR-001)
- [ ] T053 [US2] Add the start-time warning for a policy that is not owner-matchable to `internal/app/builder.go` (FR-007, contracts/observability.md)
- [ ] T054 [US1] Run the E2E scenarios US1.1 to US1.6 in `tests/e2e/activity_read_path_test.go`. They pass with unchanged assertions (Principle XIII, SC-001, SC-008)
- [ ] T055 [US2] Run the E2E scenarios US2.1 to US2.5 in `tests/e2e/activity_read_path_test.go`. They pass with unchanged assertions (Principle XIII, SC-002)

**Checkpoint**: US1 and US2 pass together. No commit serves entries without the ownership and eligibility rules.

---

## Phase 4: User Story 3 - A user pages through a long history (Priority: P2)

**Goal**: A client reads bounded pages, newest first, and follows an opaque cursor to the end.

**Independent Test**: Store more events than one page holds and follow the cursors to the end. Every entry appears one time.

### Tests for User Story 3 [MANDATORY - Principle VIII] ⚠️

- [ ] T056 [US3] Add paging tests to `internal/domain/activity/service_test.go`: an absent limit means 50, a limit outside 1 to 100 gives `ErrInvalidLimit`, a cursor that does not parse gives `ErrInvalidCursor` and never the first page, the port receives the position and limit + 1, and data-model.md `Page.NextCursor` is set exactly when a further record exists and holds the stored position of the last returned entry (FR-008, FR-013 to FR-017)
- [ ] T057 [P] [US3] Add paging tests to `internal/adapters/http/handlers/activity/list_handler_test.go`: `limit` and `cursor` are accepted, a `limit` that does not match `^[1-9][0-9]{0,2}$` or `ErrInvalidLimit` gives `400` with `limit must be between 1 and 100`, `ErrInvalidCursor` gives `400` with `cursor is not valid`, and `next_cursor` is absent on the last page (FR-014, FR-015, FR-017, FR-021)
- [ ] T058 [P] [US3] Write `tests/integration/activity_paging_test.go`: `activity.Service` on the memory adapter returns 250 events in five requests of 50, each one time, newest first, with no cursor on the last page and never more than the limit (SC-003, SC-004)

### Implementation for User Story 3

- [ ] T059 [US3] Add `ListRequest.Limit`, `ListRequest.Cursor`, `ErrInvalidLimit`, `ErrInvalidCursor`, the lookahead read, and `Page.NextCursor` (data-model.md `Page.NextCursor`) to `internal/domain/activity/service.go` (FR-008, FR-013 to FR-017)
- [ ] T060 [US3] Add the parsing of `limit` and `cursor`, their `400` responses, and `next_cursor` to `internal/adapters/http/handlers/activity/list_handler.go` (FR-014, FR-015, FR-017, FR-021)
- [ ] T061 [US3] Run the E2E scenarios US3.1 to US3.6 in `tests/e2e/activity_read_path_test.go` and `just test-integration`. They pass with unchanged assertions (Principle XIII, SC-003, SC-004)

**Checkpoint**: US1, US2, and US3 pass.

---

## Phase 5: User Story 4 - Activity is unavailable when the ledger is off (Priority: P3)

**Goal**: A client can tell "activity is not offered" from "nothing happened".

**Independent Test**: Start the broker with the ledger disabled and read activity.

### Tests for User Story 4 [MANDATORY - Principle VIII] ⚠️

- [ ] T062 [US4] Add to `internal/domain/activity/service_test.go`: a disabled ledger gives `ErrUnavailable` before any read (FR-019)
- [ ] T063 [P] [US4] Add to `internal/app/activity_test.go`: the builder passes `domain_events.enabled` to the service, and the route stays registered when the ledger is disabled (FR-019, Principle XII)

### Implementation for User Story 4

- [ ] T064 [US4] Add the `enabled` parameter to `NewService` and the disabled check to `internal/domain/activity/service.go`, as in contracts/ports.md section 3 (FR-019)
- [ ] T065 [US4] Pass `b.config.DomainEvents.Enabled` to `NewService` in `internal/app/builder.go` (FR-019, Principle VII)
- [ ] T066 [US4] Run the E2E scenario US4.1 in `tests/e2e/activity_read_path_test.go`. It passes with unchanged assertions (Principle XIII)

**Checkpoint**: All 18 scenarios pass.

---

## 🔒 Phase N: Constitution Compliance Verification [MANDATORY COMPLIANCE SECTION]

**Purpose**: Complete the documents and verify constitution and feature-scope compliance.

### Documents

- [ ] T067 [P] Add the section "Activity" to `docs/api/enduser-api.md`: what a user gets and how to page. End-user text only (API-002, AGENTS.md Documentation Scope)
- [ ] T068 [P] Add `internal/domain/activity` and `internal/adapters/http/handlers/activity` to the package map of `ARCHITECTURE.md`, and check that section 4.3 agrees with the code (Principle II)
- [ ] T069 [P] Add the package `internal/domain/activity` to `internal/AGENTS.md` (Principle II)
- [ ] T070 [P] Add `DomainEventOwnerReader` and `PrincipalPolicy` to the port catalogue of `internal/ports/AGENTS.md` (Principle II)
- [ ] T071 [P] Add the activity handler package and the `ListByPrincipal` adapter methods to `internal/adapters/AGENTS.md` (Principle II)

### Design Phase Verification [MANDATORY]

- [ ] T072 Verify that every task of `specs/20261202-084134-activity-read-path/tasks.md` cites a requirement, a scenario, or a binding constraint (Feature Scope)
- [ ] T073 Verify that the four glossary terms are in `ARCHITECTURE.md` (Principle V)
- [ ] T074 Verify that `examples/config/domain-events.yaml` and `examples/config/README.md` are consistent and that no configuration key was added (Principle VII, SC-007)
- [ ] T075 Verify that `api/enduser/openapi.yaml` holds the confirmed design and that the confirmation is referenced in PR 675 (Principles IV and X, API-005)
- [ ] T076 Verify that `migrations/` has no new file (Principle IX, DB-001)
- [ ] T077 Verify that `specs/20261202-084134-activity-read-path/spec.md` links each journey to its scenarios and that the HTTP exchanges match `api/enduser/openapi.yaml` (Principle XIV)
- [ ] T078 Verify that `tests/e2e/activity_read_path_test.go` has one `It` for each of the 18 scenarios, with realistic assertions, no `XIt`, `PIt`, or `Skip()`, and no "red phase" comment (Principle XIII)
- [ ] T079 Verify that `specs/20261202-084134-activity-read-path/contracts/observability.md` lists every log record and span that the code adds, and that the code adds no metric (Principle XV)

### Implementation Phase Verification [MANDATORY]

**Feature Scope**:

- [ ] T080 Verify that the diff of PR 675 holds no unrelated remediation, no second event, no filter, and no file under `web/` (Feature Scope, spec.md Scope)

**API & Documentation** (Principles IV, X):

- [ ] T081 Verify that the implementation matches `api/enduser/openapi.yaml` exactly: status codes, error bodies, members, and the examples (API-002, API-003)
- [ ] T082 Verify that `docs/api/enduser-api.md` describes the operation without operational or implementation text (AGENTS.md Documentation Scope)

**Architecture & Documentation** (Principle II):

- [ ] T083 Verify that `ARCHITECTURE.md` states the rule for a principal policy change and the pagination convention, and that the feature adds no ADR (research R16)

**Configuration** (Principle VII):

- [ ] T084 Verify that the only configuration text changes are the descriptions of `domain_events.enabled` in `docs/configuration.md`, `examples/config/domain-events.yaml`, and the chart (SC-007)

**Database & Persistence** (Principle IX):

- [ ] T085 Verify that `ListByPrincipal` exists in both adapters, lists explicit columns, uses `sqlx`, and returns `StorageError` values, and that the PostgreSQL side of `tests/integration/storage/infra/domain_event_owner_reader_test.go` ran. If it did not run, report it as unvalidated (DB-003, FR-018)

**Security** (Principles I, III):

- [ ] T086 Verify that the read path has no switch that widens ownership, eligibility, or attributes, and that `401` precedes every other result (SR-001, SR-003, SR-007)
- [ ] T087 [P] Verify that `internal/domain/activity/cursor.go` uses only `encoding/base64` and `encoding/binary` and that the feature adds no cryptography (Principle III)
- [ ] T088 [P] Verify that no log record of the feature holds a cursor, a parameter value, an event ID, a stored attribute, or a `principal` attribute (contracts/observability.md, `coding-standards/LOGGING.md`)

**Coding Standards** (Principle XV):

- [ ] T089 Verify the added code against the review checklists of `coding-standards/LOGGING.md` and `coding-standards/OPENTELEMETRY.md`, and that no lint rule is disabled or suppressed (Principle XV)
- [ ] T090 Run `just telemetry-doc` and verify that `docs/reference/telemetry.md` has no uncommitted change (AGENTS.md Development Workflow)

**Architecture Patterns** (Principle VI):

- [ ] T091 Verify that `internal/domain/activity` imports only `internal/domain/domainevent`, `internal/domain/id`, `internal/ports`, and the standard library, and that the handler in `internal/adapters/http/handlers/activity` holds no rule about ownership, eligibility, or attributes (contracts/ports.md sections 3 and 4)

**Testing** (Principle VIII):

- [ ] T092 Verify that each behavior in `internal/domain/activity`, `internal/adapters/http/handlers/activity`, and the two storage adapters has a test that was written before it, and that no Bash script checks code correctness (Principle VIII)
- [ ] T093 Run `just check` and `just test`. Both pass (Principle VIII, AGENTS.md Development Workflow)

**E2E Acceptance Testing** (Principle XIII):

- [ ] T094 Verify that the assertions of `tests/e2e/activity_read_path_test.go` changed only in fixtures since T018, and that each `It` maps to exactly one scenario with a comment reference (Principle XIII)
- [ ] T095 Run `just test-e2e-backend`. All scenarios pass (Principle XIII)
- [ ] T096 Follow `specs/20261202-084134-activity-read-path/quickstart.md` sections 1 to 6 with test data (SC-001, SC-008)
- [ ] T097 Run the full gate of `CONTRIBUTING.md` (`just verify`). Report every container-backed check that did not run (AGENTS.md Development Workflow)

---

## Dependencies & Execution Order

### Phase Dependencies

- **Phase 1**: no dependency. T001 blocks Phase 2c and everything after it.
- **Phase 2**: 2a, 2b, 2d, and 2g can proceed in parallel. 2c needs T001. 2f needs 2c, so that the tests follow the confirmed contract. All of Phase 2 completes before Phase 2.5.
- **Phase 2.5**: three independent groups: read port (T021 to T031), principal policy port (T032 to T034), cursor (T035 to T036).
- **Phase 3**: needs all of Phase 2.5.
- **Phase 4** and **Phase 5**: each needs Phase 3. They are independent of each other, but both change `service.go`, so one person does them in sequence.
- **Phase N**: last.

### User Story Dependencies

- **US1 and US2 (P1)**: one increment. US2 tasks follow the US1 task on the same file.
- **US3 (P2)**: needs the service and handler of Phase 3.
- **US4 (P3)**: needs the service and builder wiring of Phase 3.

### Within Each Phase

- Tests before the code that they exercise.
- Port before adapters, adapters before service, service before handler, handler before wiring.
- Tasks on the same file run in ID order.

### Parallel Opportunities

- Phase 2: T004 and T005; T007 and T008; T012 and T013.
- Phase 2.5: T024 to T027 after T023; T028 and T029; the three groups against each other.
- Phase 3: T037, T038, T039, T041, T043, and T044 are in six different files.
- Phase 4: T057 and T058 beside T056.
- Phase N: T067 to T071.

## Parallel Example: Phase 3 tests

```text
Task: "T037 projection tests in internal/domain/activity/projection_test.go"
Task: "T038 reference tests in internal/domain/activity/references_test.go"
Task: "T039 service tests in internal/domain/activity/service_test.go"
Task: "T041 handler tests in internal/adapters/http/handlers/activity/list_handler_test.go"
Task: "T043 route test in internal/adapters/http/routing/enduser_test.go"
Task: "T044 builder test in internal/app/activity_test.go"
```

## Implementation Strategy

### MVP (User Stories 1 and 2)

1. Phase 1: get the API confirmation.
2. Phase 2: documents, OpenAPI, and the 18 E2E scenarios.
3. Phase 2.5: read port, policy port, cursor.
4. Phase 3: US1 and US2 together.
5. Stop and validate: US1.1 to US1.6 and US2.1 to US2.5 pass. The API serves the newest 50 entries and rejects every query parameter.

### Incremental Delivery

1. Add Phase 4: paging. US3.1 to US3.6 pass.
2. Add Phase 5: the disabled ledger gives `404`. US4.1 passes.
3. Phase N: documents and the full gate.

The pull request merges only after Phase N. The MVP stop is a validation point, not a release:
without Phase 5, a deployment with a disabled ledger would serve stale rows.

## Notes

- `[P]` tasks change different files and have no open prerequisite.
- Commit after each task or logical group, with tests before or with the behavior.
- A task that cannot run a container-backed check reports it as unvalidated and does not mark the check as passed.

# Tasks: Activity Read Path

**Input**: Design documents from `specs/20261202-084134-activity-read-path/`.
**Prerequisites**: `spec.md`, `plan.md`, `research.md`, `data-model.md`, `contracts/`, `quickstart.md`.
**Delivery**: One branch and one pull request, [PR 675](https://github.com/zalando-incubator/agentic-identity-broker/pull/675). The phases below are the order of work and of commits.
**Tests**: Mandatory red-green-refactor under Principles VIII and XIII. A test is written before the behavior that it exercises. A red test compiles and fails on a real assertion. Each group of tests follows a compiling scaffold. Red-run evidence is not required.
**Format**: `- [ ] T001 [P?] [USn?] Description with file path`. Paths are repository-relative.
**Organization**: Phase 2 and Phase N keep the required template sections. User Stories 1 and 2 share Phase 3, because the spec states that the two cannot ship apart. Phase 3 also holds the availability check of User Story 4, so that no commit serves the rows of a disabled ledger. Phase 5 is the acceptance run of that story.
**Skipped phases**: Phase 0 (no refactoring: the feature adds methods and packages) and Phase 2.7 (no new entity). Phase 2e does not apply: the feature changes no frontend file.
**Parallel rule**: `[P]` applies only after the task's stated prerequisites and only between tasks that change different files.

## 🔒 Feature Scope [MANDATORY]

Every task cites a requirement, an acceptance scenario, a success criterion, or a binding
principle. The feature ends with `GET /api/me/activity` for the one event `consent.grant.revoked`.

Out of scope, by `spec.md`: a second event type, filters, a UI, an administrator read, erasure,
SSF, and any change to the ledger's write path, schema, or retention.

A finding outside this scope is reported to the user and is not fixed here.

**Validation ownership**: The PostgreSQL-backed recipes (`just test-integration-postgres`,
`just test-e2e-backend`) start embedded PostgreSQL and need no Docker. Only
`just test-integration-infra` needs Docker, for the AWS emulator. No test of this feature is in
that suite. If a recipe cannot run, report its tests as unvalidated.

---

## Phase 1: Setup — approvals

**Purpose**: Record the confirmations that implementation depends on (plan.md, Approval Items).

- [X] T001 Record the maintainer's confirmation of the API contract in `specs/20261202-084134-activity-read-path/plan.md` (Approval Items, API-ACTIVITY) and in the description of PR 675: the operation, schemas, error bodies, version `2.4.0` (the contract today is `2.3.0`), and the six points of `contracts/activity-api.md` (API-005, Principle X)
- [X] T002 Record the maintainer's answer to SPEC-US3.6, DOC-ENABLED, and SPEC-RULES in `specs/20261202-084134-activity-read-path/plan.md` (Approval Items) (Principle X, research R6, research R10, research R15)

**Checkpoint**: Each approval item has an answer. No task of Phase 2 or later starts before T001 and T002. No approval is inferred.

---

## 🔒 Phase 2: Design Preconditions (Blocking Prerequisites) [MANDATORY]

**Purpose**: Complete domain, configuration, API, database, journey, and E2E design before implementation.

### Phase 2a: Domain Model & Glossary [MANDATORY]

- [X] T003 Check `specs/20261202-084134-activity-read-path/data-model.md` against the Key Entities and the Other terms of `spec.md`: Activity Entry, Supported Activity Event, Activity Cursor, Owner-Matchable Principal Policy, and their invariants. Correct a difference in `data-model.md` (Principle V)
- [X] T004 [P] Add the terms Activity Entry, Supported Activity Event, Activity Cursor, and Owner-Matchable Principal Policy to the glossary of `ARCHITECTURE.md`. Rewrite the Domain Event Ledger glossary entry ("not updates or reads") and the sentence of section 4.3 ("without a reader API"), which say that the ledger has no reader. Add to section 4.3 the owner-scoped reader with its packages `internal/domain/activity` and `internal/adapters/http/handlers/activity`, the rule for a principal policy change covering both forward changes and rollback (research R3), and the pagination convention of the end-user API (research R11). Add the End-User API `2.4.0` paragraph to section 5 (Principles II, IV, and V, FR-007, spec.md Domain Model)
- [X] T005 [P] Add the same four terms to the Domain Glossary of `AGENTS.md` (Principle V)

**Checkpoint**: Domain model and glossary are complete.

### Phase 2b: Configuration Design [MANDATORY]

- [X] T006 Confirm that the feature adds no configuration parameter (SC-007). Extend the description of `domain_events.enabled` in `docs/configuration.md` and its CLI flag help text in `cmd/agentic-identity-broker/root.go`: the setting also controls the activity API (FR-019, Principle VII)
- [X] T007 [P] Extend the comment of `domain_events.enabled` in `examples/config/domain-events.yaml` in the same way, and check that the entry in `examples/config/README.md` is still correct (FR-019, Principle VII)
- [X] T008 [P] Extend the description of `broker.domainEvents.enabled` in `charts/agentic-identity-broker/values.yaml`, `charts/agentic-identity-broker/values.schema.json` (description text only), and `charts/agentic-identity-broker/README.md` (including replacing the sentence "There is no principal-erasure operation or ledger-read API."). Change no value, template, or schema constraint (FR-019, Principle VII)

**Checkpoint**: Configuration text is complete. No key, default, or template changed.

### Phase 2c: API Design [MANDATORY]

- [X] T009 Write the operation `listMyActivity`, the schemas, and the examples of `contracts/activity-api.md` into `api/enduser/openapi.yaml`, and raise `info.version` from `2.3.0` to `2.4.0`. Requires T001 (API-001 to API-006, Principles IV and X)
- [X] T010 [P] Confirm that `api/admin/openapi.yaml` needs no change (API-001)

**Checkpoint**: The confirmed contract is in the OpenAPI file.

### Phase 2d: PostgreSQL Schema Design [MANDATORY]

- [X] T011 Confirm that the feature needs no migration: `migrations/053_create_domain_events.up.sql` already creates `idx_domain_events_principal (principal, occurred_at DESC, id DESC)`, which the query of research R7 uses. Add no file to `migrations/` (DB-001, DB-002, SC-007)

**Checkpoint**: No schema change.

### Phase 2f: E2E Acceptance Test Design [MANDATORY]

- [X] T012 Add a helper to `tests/e2e/helpers/domain_events.go` that builds an occurrence with a given principal, identifier, event time, and attributes, and stores it through the production port `DomainEvents().Append` (plan.md Test Data Strategy; no test-only production API)
- [X] T013 Create `tests/e2e/activity_read_path_test.go` with `Describe("Activity read path")` and one `It` for each of US1.1 to US1.6, with the descriptions of the plan's scenario mapping and a comment that names each scenario. Each test uses `bootstrap.NewPostgresFixture` and the existing `fixtures.DomainEventConfig`, as `tests/e2e/domain_event_ledger_test.go` does. The file uses no production symbol that Phase 2 does not have. The `It` of US1.1 reads two times, gets the same single entry, and asserts that `helpers.CommittedDomainEvents(db)` returns the same rows before and after the reads (FR-005). The `It` of US1.2 takes the stored principal, actor, trace ID, storage time, and granted capability IDs from `helpers.CommittedDomainEvents(db)` and asserts that the raw body holds none of them. The `It` of US1.4 asserts both that an anonymous request gets the middleware's `401` body with no event data and that an authenticated request to the same path gets `200` with `data`, so the scenario fails red before the route exists (Principle XIII, FR-005)
- [X] T014 Add one `It` for each of US2.1 to US2.5 to `tests/e2e/activity_read_path_test.go` (Principle XIII)
- [X] T015 Add one `It` for each of US3.1 to US3.6 to `tests/e2e/activity_read_path_test.go`. The value table of US3.6 holds `limit=050`, `limit=+5`, an empty and a repeated value of `limit` and of `cursor`, and undecodable query strings (`?limit=5&x=%`, `?limit=5;x=1`, `?limit=%ZZ`) (Principle XIII, FR-014, FR-021)
- [X] T016 Add the `It` for US4.1, in a `Context` with the ledger disabled, to `tests/e2e/activity_read_path_test.go` (Principle XIII)
- [X] T017 Run `ginkgo -v --focus "Activity read path" ./tests/e2e/`. Check that all 18 scenarios fail on their assertions, with no `XIt`, `PIt`, or `Skip()`. Record no run output. Write the line numbers into the scenario mapping of `specs/20261202-084134-activity-read-path/plan.md` (Principles VIII and XIII)
- [X] T018 Review Journeys 1 to 5 of `specs/20261202-084134-activity-read-path/spec.md` against the scenarios and against `api/enduser/openapi.yaml`: links, HTTP exchanges, and bodies. The feature has no UI wireframe and no JWT output (Principle XIV)

**Checkpoint**: The 18 scenarios are written before the implementation.

### Phase 2g: Observability Design [MANDATORY IF TELEMETRY]

- [X] T019 Check `specs/20261202-084134-activity-read-path/contracts/observability.md` against `coding-standards/LOGGING.md` and `coding-standards/OPENTELEMETRY.md`: one span, two log records, no metric, no new span attribute namespace. Confirm the two safety tests that it names: a failed read logs no cursor and no `error` value, and the span has no principal (Principle XV, FR-005)

**Checkpoint**: The observability contract agrees with the binding standards.

---

## Phase 2.5: Foundational Infrastructure

**Purpose**: The read port in the PostgreSQL adapter, the principal policy port, and the cursor. All user stories need them.

### Read port (contracts/ports.md section 1)

- [X] T020 Add `DomainEventPosition`, `DomainEventOwnerQuery`, `DomainEventOwnerRecord`, and `DomainEventOwnerReader` to `internal/ports/storage.go`. In the ledger row of `internal/ports/AGENTS.md`, replace the statement "No ledger read or update port": the ledger has the owner-scoped read port `DomainEventOwnerReader` and no update port (FR-006, FR-013, FR-016, Principles II and IX)
- [X] T021 Add a compiling scaffold: `ListByPrincipal` that returns a storage error in `internal/adapters/storage/postgres/domain_event.go` with a compile-time assertion, and the accessor `DomainEventOwners()` on `storage.Adapter` (`internal/adapters/storage/factory.go`), on the `app.Storage` interface (`internal/app/builder.go`), and on the shared fake (`tests/storagefake/storagefake.go`), whose reader returns no record. In `internal/adapters/AGENTS.md`, replace the rule "Keep ledger ports … write-only": `DomainEventAppender` and `DomainEventRetention` stay write-only, and `DomainEventOwnerReader` is the read-only ledger port (Principles II and IX, contracts/ports.md section 1)
- [X] T022 Write the adapter cases in the new file `tests/integration/storage/infra/domain_event_owner_reader_test.go` (build tag `integration`, PostgreSQL with the production migrations, through the accessor `DomainEventOwners()`): literal principal comparison (case, `%`, `_`, surrounding spaces), rows without a principal, a row with the queried principal as actor and a different principal, the event filter, an empty event list, descending order with equal instants, the exclusive position (also below the oldest row and at a row that no longer exists), the limit, input validation (also a position with a sub-microsecond remainder), an empty stored document as an empty, non-nil map, and isolation of returned attributes (data-model.md, Timestamp precision) (FR-006, FR-013, FR-016, DB-003)
- [X] T023 Add tests to `tests/integration/storage/infra/domain_event_owner_reader_test.go` for the read timeout, a transaction in the context, and the query plan using `EXPLAIN (ANALYZE, BUFFERS, FORMAT JSON)` (as `internal/adapters/storage/postgres/user_session_test.go` does for the session expiry index): the first-page statement and the cursor-page statement use `idx_domain_events_principal` with no `Sort` node, and the cursor-page statement seeks past the cursor bound in the scan's `Index Cond` (`ROW(occurred_at, id) < ROW(`) (DB-002, DB-003, research R7)
- [X] T024 [P] Add `ListByPrincipal` to the ledger span tests in `internal/adapters/storage/postgres/domain_event_test.go`: span name `storage.list_by_principal.domain_event`, client kind, error status, no principal attribute (contracts/observability.md, Principle XV)
- [X] T025 Implement `ListByPrincipal` in `internal/adapters/storage/postgres/domain_event.go` with the two explicit SQL statements of research R7 (first page, cursor page), explicit columns, the pool, the read timeout, and `startStorageSpan`. A position with a sub-microsecond remainder is a validation error. Requires T022, T023, T024 (FR-006, FR-013, FR-016, DB-002)
- [X] T026 Add the description of `storage.list_by_principal.domain_event` to `docs/reference/telemetry-descriptions.yaml`, run `just telemetry-doc`, and commit `docs/reference/telemetry.md` (Principle XV, contracts/observability.md)
- [X] T027 Run `just test-integration-postgres`. The adapter cases pass on PostgreSQL (DB-003)

### Principal policy port (contracts/ports.md section 2)

- [X] T028 [P] Add `PrincipalPolicy` with `Render` and `OwnerMatchable` to the new file `internal/ports/principal_policy.go`. Add a compiling scaffold to `internal/adapters/telemetry/principal_handler.go`: the constant `principalPolicyOwnerMatchable` with the value `false`, and the constructor `PrincipalPolicy()`, whose `Render` returns an empty string (FR-006, FR-007, Principles VI and VIII)
- [X] T029 Write the guard test `internal/adapters/telemetry/principal_policy_test.go`: `PrincipalPolicy()` reports the declaration `true` and renders with `principalPolicy`. With the declaration `true`, the policy returns every value of a table of principals unchanged (mixed case, surrounding spaces, non-ASCII, `%`, `_`, long values). The guard fails for a lower-casing policy while the declaration stays `true` (SR-006, FR-007)
- [X] T030 Set the constant `principalPolicyOwnerMatchable` to `true`, with a comment that states the rule for a policy change (research R3), and implement the constructor `PrincipalPolicy()` in `internal/adapters/telemetry/principal_handler.go`. `Render` calls the `principalPolicy` function that the handler uses (FR-006, FR-007, SR-005)

### Cursor (data-model.md, Activity Cursor)

- [X] T031 [P] Add a compiling scaffold to `internal/domain/activity/cursor.go`: the position type, and the encode and parse functions, which return zero values. Then write `internal/domain/activity/cursor_test.go` for data-model.md `position.OccurredAt`, `position.ID`, and the wire form table: the round trip in whole microseconds, every length other than 34, non-canonical base64url, padding, an unknown version, a negative microsecond count, and the fuzz target `FuzzParseCursor`, which never panics and accepts only a value that encodes to itself again (FR-016, FR-017, Principle VIII)
- [X] T032 Implement the position (data-model.md `position.OccurredAt`, `position.ID`), its encoding with `OccurredAt.UnixMicro()` (data-model.md, Activity Cursor, wire form table), and the strict parser in `internal/domain/activity/cursor.go`. Add `FuzzParseCursor` to the matrix of `.github/workflows/fuzz.yml`, as the other parser fuzz targets have (FR-016, FR-017, Principle III: standard library only)

**Checkpoint**: The adapter cases pass, the guard passes, and the cursor tests pass. T020 to T027, T028 to T030, and T031 to T032 are three independent groups. Each group starts with its scaffold (T021, T028, T031).

---

## Phase 3: User Story 1 and User Story 2 (Priority: P1) 🎯 MVP

**Goal**: A signed-in user reads their own grant revocations with the documented fields only (US1). Nobody receives an event that is not theirs to see (US2). Activity is unavailable while the ledger is disabled (the check of US4).

**Independent Test**: Enable the ledger, create and revoke a grant through the end-user API, and read `GET /api/me/activity` as the same user and as another user. Store events that are not eligible and read again.

**Scope of this phase**: The service returns the newest entries up to the default limit of 50. The handler rejects every query parameter, `limit` and `cursor` included. Phase 4 adds the two parameters. The tests of this phase assert the rejection only for parameters that the operation does not define, so Phase 4 reverses no assertion. `NewService` has its four parameters from the start, so Phase 5 changes no signature.

### Scaffold

- [X] T033 Add a compiling scaffold without behavior, from contracts/ports.md sections 3 to 5. In `internal/domain/activity/projection.go`: `supportedEvents` and `projectGrantRevoked`. In `internal/domain/activity/service.go`: `Entry`, `Page`, `ListRequest`, `Service`, `NewService` with its four parameters, `Available`, `List`, and the three typed errors. In `internal/adapters/http/handlers/activity/list_handler.go`: `ListHandler` and its constructor. In `internal/app/handlers.go`: the field `EnduserHandlers.Activity`. In `internal/app/builder.go`: the unexported step that receives the policy. Each function returns zero values (Principle VIII: a red test compiles)

### Tests for User Stories 1 and 2 [MANDATORY - Principle VIII] ⚠️

- [X] T034 [P] [US1] Write `internal/domain/activity/projection_test.go` for each row of data-model.md "Projection of `consent.grant.revoked`": `agent_id`, `grant_id`, `granted_permission_sets`, and every other key, with non-canonical UUID forms (uppercase, braced, `urn:uuid:`) omitted, and `valid_until`, `updated_at`, `revoked_at`, `refresh_cleanup`, and `references_truncated` never copied. Each element of `granted_permission_sets` keeps `permission_set_id` only, for a stored element with `granted_capability_ids` and for one with `included_service_ids`. No other member of a stored element is copied (FR-004, FR-011, FR-012, SR-004)
- [X] T035 [P] [US2] Write `internal/domain/activity/references_test.go` for data-model.md "References": the members `type`, `id` (canonical lowercase UUID only; uppercase/braced/URN omitted), and `display_name`, the three supported types, the 255-byte and UTF-8 rule, the limit of 64, stored order kept, an invalid element omitted, and the attribute omitted when no element remains (FR-022, SR-008)
- [X] T036 [P] [US1] Write `internal/domain/activity/service_test.go` with local doubles of `ports.DomainEventOwnerReader` and `ports.PrincipalPolicy`: the rendered principal and only eligible identifiers reach the port, a zero principal is an error, no eligible identifier gives an empty page without a storage call, a storage error is returned unchanged, and the result meets the invariants of data-model.md `Entry.ID`, `Entry.Event`, `Entry.OccurredAt`, `Entry.Attributes`, and `Page.Entries` (FR-001 to FR-003, FR-006, FR-009, FR-010, FR-020)
- [X] T037 [US2] Add to `internal/domain/activity/service_test.go`: a supported identifier without a definition is not eligible, a definition that is not owner-visible is not eligible, and a policy that is not owner-matchable makes `Available()` return `false` and `List` return `ErrUnavailable` before any read (FR-007, FR-009, SR-001, SR-002)
- [X] T038 [US4] Add to `internal/domain/activity/service_test.go`: a disabled ledger makes `Available()` return `false` and `List` return `ErrUnavailable` before any read (FR-019)
- [X] T039 [P] [US1] Write `internal/adapters/http/handlers/activity/list_handler_test.go`: `401` with the body `unauthorized` and `authentication required` when the context has no principal, `200` with the body form of `contracts/activity-api.md` (`data` always a list, `attributes` always an object, `occurred_at` in UTC with `time.RFC3339Nano`), `500` with the generic body, no partial page, and the record `activity.read.failed` with the authenticated reader as `actor` (not `anonymous`), without a cursor, and without an `error` value; assert with a capturing `slog.Handler` that no log record on any response path carries a `domainevent.Definition` (FR-001, FR-003, FR-005, FR-020, contracts/observability.md)
- [X] T040 [US2] Add to `internal/adapters/http/handlers/activity/list_handler_test.go`: a query key that the operation does not define (also when repeated or empty) and an undecodable raw query (`?limit=5&x=%`, `?limit=5;x=1`, `?limit=%ZZ`) give `400` with `query parameter is not supported`. When `!service.Available()` or `ErrUnavailable`, every authenticated request (including `?foo=1`, `?limit=0`, `?cursor=garbage`) gives `404` with `activity is not available` before query validation. No error message repeats a value of the request or the name of an unsupported key. A user identifier in another request header or in a request body does not change the principal that the service double receives. The tests assert no result for valid `limit` and `cursor`, which Phase 4 defines (FR-002, FR-019, FR-021, SR-003, SR-007)
- [X] T041 [P] [US1] Add a test to `internal/adapters/http/routing/enduser_test.go`: `GET /api/me/activity` is registered inside the authenticated router — without a principal it answers `401` with the middleware's error body, and with a principal it reaches the activity handler (`200` with `data`, or contract `404` when disabled) (FR-001, FR-002)
- [X] T042 [P] [US1] Write `internal/app/activity_test.go`: the builder constructs the activity handler with the shared fake `tests/storagefake`, and construction fails when the storage accessor is nil (Principle XII, contracts/ports.md section 5)
- [X] T043 [US2] Add to `internal/app/activity_test.go`: the unexported builder step that receives the policy logs `activity is unavailable` one time, with `event` `activity.read.disabled` and `reason` `principal_policy`, when the ledger is enabled and the policy is not owner-matchable, and logs nothing otherwise (FR-007, contracts/observability.md)
- [X] T044 [US4] Add to `internal/app/activity_test.go`: with `domain_events.enabled` false, the built handler answers `404` with `activity is not available` for both plain and invalid-query requests (`?foo=1`, `?limit=0`, `?cursor=garbage`), and the route stays registered (FR-019, Principle XII)

### Implementation for User Stories 1 and 2

- [X] T045 [US1] Implement `supportedEvents` and `projectGrantRevoked` in `internal/domain/activity/projection.go` for data-model.md "Projection of `consent.grant.revoked`": `agent_id`, `grant_id`, and `granted_permission_sets` with `permission_set_id` only (FR-010, FR-011, FR-012, SR-004)
- [X] T046 [US2] Implement the projection of `references` in `internal/domain/activity/projection.go` for data-model.md "References": `type`, `id`, `display_name` (FR-022, SR-008)
- [X] T047 [US1] Implement `Entry`, `Page`, `ListRequest`, `NewService`, and `List` in `internal/domain/activity/service.go`: eligibility at construction from the supplied definitions, ownership through `PrincipalPolicy.Render`, one port call bounded by the default limit of 50, and the projection of each record (data-model.md `Entry.ID`, `Entry.Event`, `Entry.OccurredAt`, `Entry.Attributes`, `Page.Entries`; FR-001 to FR-006, FR-009, FR-010, FR-014)
- [X] T048 [US2] Implement `Available()` and the owner-matchable check, which returns `ErrUnavailable` before any read, in `internal/domain/activity/service.go` (FR-007, SR-001)
- [X] T049 [US4] Implement the disabled check in `Available()` and `List`, returning `ErrUnavailable` before any read, in `internal/domain/activity/service.go`, as in contracts/ports.md section 3 (FR-019, SR-001)
- [X] T050 [US1] Implement `ListHandler` in `internal/adapters/http/handlers/activity/list_handler.go`: principal from the context, the service call, the JSON response with `occurred_at` in UTC and `time.RFC3339Nano` (data-model.md `Entry.OccurredAt`, Timestamp precision), `FinalizeRequestSecurityContext` before logging `activity.read.failed` with `error_kind`, and the generic `500`. The handler holds no business rule (FR-001, FR-003, FR-020, Principle VI)
- [X] T051 [US2] Add the `service.Available()` check before query parsing, strict `url.ParseQuery(r.URL.RawQuery)` parsing (never `r.URL.Query()`), and the `404` mapping of `ErrUnavailable` to `internal/adapters/http/handlers/activity/list_handler.go` (FR-019, FR-021, SR-007)
- [X] T052 [US1] Wire the feature: construction in `internal/app/builder.go` with `DomainEventOwners()`, `telemetry.PrincipalPolicy()`, `domainevent.Definitions()`, and `b.config.DomainEvents.Enabled`, the assignment of `EnduserHandlers.Activity` (`internal/app/handlers.go`), and `authRouter.Get("/me/activity", ...)` in `internal/adapters/http/routing/enduser.go` (Principles VII and XII, FR-001, FR-019)
- [X] T053 [US2] Add the start-time warning for a policy that is not owner-matchable to `internal/app/builder.go` (FR-007, contracts/observability.md)
- [X] T054 [US1] Run the E2E scenarios US1.1 to US1.6 in `tests/e2e/activity_read_path_test.go`. They pass with unchanged assertions (Principle XIII, SC-001, SC-008)
- [X] T055 [US2] Run the E2E scenarios US2.1 to US2.5 in `tests/e2e/activity_read_path_test.go`. They pass with unchanged assertions (Principle XIII, SC-002)

**Checkpoint**: US1 and US2 pass together. No commit serves entries without the ownership, eligibility, and availability rules.

---

## Phase 4: User Story 3 - A user pages through a long history (Priority: P2)

**Goal**: A client reads bounded pages, newest first, and follows an opaque cursor to the end.

**Independent Test**: Store more events than one page holds and follow the cursors to the end. Every entry appears one time.

### Tests for User Story 3 [MANDATORY - Principle VIII] ⚠️

- [X] T056 [US3] Add paging tests to `internal/domain/activity/service_test.go`: an absent limit means 50, a limit outside 1 to 100 gives `ErrInvalidLimit`, a cursor that does not parse gives `ErrInvalidCursor` and never the first page, the port receives the position and limit + 1, and data-model.md `Page.NextCursor` is set exactly when a further record exists and holds the stored position of the last returned entry, and a cursor past the oldest entry gives an empty page without a cursor (FR-008, FR-013 to FR-017)
- [X] T057 [P] [US3] Add paging tests to `internal/adapters/http/handlers/activity/list_handler_test.go`: `limit` and `cursor` are accepted. A `limit` that is repeated, is empty, or does not match `^[1-9][0-9]{0,2}$` (including `050` and `+5`), or `ErrInvalidLimit`, gives `400` with `limit must be between 1 and 100`. A `cursor` that is repeated or empty, or `ErrInvalidCursor`, gives `400` with `cursor is not valid`. `next_cursor` is absent on the last page (FR-014, FR-015, FR-017, FR-021)
- [X] T058 [P] [US3] Write `tests/integration/storage/infra/activity_paging_test.go` (build tag `integration`): `activity.Service` on the PostgreSQL adapter returns 250 events in five requests of 50, each one time, newest first, with no cursor on the last page and never more than the limit (SC-003, SC-004)

### Implementation for User Story 3

- [X] T059 [US3] Implement the limit rules of `ListRequest.Limit`, the parsing of `ListRequest.Cursor`, `ErrInvalidLimit`, `ErrInvalidCursor`, the lookahead read, and `Page.NextCursor` (data-model.md `Page.NextCursor`) in `internal/domain/activity/service.go` (FR-008, FR-013 to FR-017)
- [X] T060 [US3] Add the parsing of `limit` and `cursor`, their `400` responses (also for a repeated or an empty value), and `next_cursor` to `internal/adapters/http/handlers/activity/list_handler.go` (FR-014, FR-015, FR-017, FR-021)
- [X] T061 [US3] Run the E2E scenarios US3.1 to US3.6 in `tests/e2e/activity_read_path_test.go` and `just test-integration-postgres`. They pass with unchanged assertions (Principle XIII, SC-003, SC-004)

**Checkpoint**: US1, US2, and US3 pass.

---

## Phase 5: User Story 4 - Activity is unavailable when the ledger is off (Priority: P3)

**Goal**: A client can tell "activity is not offered" from "nothing happened".

**Independent Test**: Start the broker with the ledger disabled and read activity.

### Tests for User Story 4 [MANDATORY - Principle VIII] ⚠️

The tests of this story are in Phase 3, before the check that they exercise: T038 (service) and T044 (builder and route).

### Implementation for User Story 4

The check is in Phase 3 (T049, wired in T052). This phase adds no code.

- [X] T062 [US4] Run the E2E scenario US4.1 in `tests/e2e/activity_read_path_test.go`. It passes with unchanged assertions (Principle XIII)

**Checkpoint**: All 18 scenarios pass.

---

## 🔒 Phase N: Constitution Compliance Verification [MANDATORY COMPLIANCE SECTION]

**Purpose**: Complete the documents and verify constitution and feature-scope compliance.

### Documents

- [X] T063 [P] Add the section "Activity" to `docs/api/enduser-api.md`: what a user gets and how to page. End-user text only (API-002, AGENTS.md Documentation Scope)
- [X] T064 [P] Check that section 4.3 of `ARCHITECTURE.md` (T004) agrees with the code: the packages, the read port, and the availability rule. Correct a difference in `ARCHITECTURE.md` (Principle II)
- [X] T065 [P] Add the package `internal/domain/activity` to `internal/AGENTS.md` (Principle II)
- [X] T066 [P] Add `PrincipalPolicy` to the port catalogue of `internal/ports/AGENTS.md`, and check that its ledger row names `DomainEventOwnerReader` (T020) (Principle II)
- [X] T067 [P] Add the activity handler package to `internal/adapters/AGENTS.md`, and check that its ledger rule names `DomainEventOwnerReader` as the read-only port (T021) (Principle II)

### Design Phase Verification [MANDATORY]

- [X] T068 Verify that every task of `specs/20261202-084134-activity-read-path/tasks.md` cites a requirement, a scenario, or a binding constraint (Feature Scope)
- [X] T069 Verify that the four glossary terms are in `ARCHITECTURE.md` and that the Domain Event Ledger entry names the owner-scoped read (Principle V)
- [X] T070 Verify that `examples/config/domain-events.yaml` and `examples/config/README.md` are consistent and that no configuration key was added (Principle VII, SC-007)
- [X] T071 Verify that `api/enduser/openapi.yaml` holds the confirmed design and that the confirmation is referenced in PR 675 (Principles IV and X, API-005)
- [X] T072 Verify that `migrations/` has no new file (Principle IX, DB-001)
- [X] T073 Verify that `specs/20261202-084134-activity-read-path/spec.md` links each journey to its scenarios and that the HTTP exchanges match `api/enduser/openapi.yaml` (Principle XIV)
- [X] T074 Verify that `tests/e2e/activity_read_path_test.go` has one `It` for each of the 18 scenarios, with realistic assertions, no `XIt`, `PIt`, or `Skip()`, and no "red phase" comment (Principle XIII)
- [X] T075 Verify that `specs/20261202-084134-activity-read-path/contracts/observability.md` lists every log record and span that the code adds, and that the code adds no metric (Principle XV)

### Implementation Phase Verification [MANDATORY]

**Feature Scope**:

- [X] T076 Verify that the diff of PR 675 holds no unrelated remediation, no second event, no filter, and no file under `web/` (Feature Scope, spec.md Scope)

**API & Documentation** (Principles IV, X):

- [X] T077 Verify that the activity handler's error bodies (`400`, `404`, `500`), status codes, members, and examples match `api/enduser/openapi.yaml` exactly, and that authentication middleware responses (`401`, `400`, `503`) match the shared `RequirePrincipalMiddleware` contract documented on the operation (API-002, API-003)
- [X] T078 Verify that `docs/api/enduser-api.md` describes the operation without operational or implementation text (AGENTS.md Documentation Scope)

**Architecture & Documentation** (Principle II):

- [X] T079 Verify that `ARCHITECTURE.md` states the rule for a principal policy change (forward and rollback), the pagination convention, and End-User API `2.4.0`, that no text (including `charts/agentic-identity-broker/README.md`) still says that the ledger has no reader, and that the feature adds only ADR `20261216-071624-activity-owner-matching-and-pagination` (research R16)

**Configuration** (Principle VII):

- [X] T080 Verify that the only configuration text changes are the descriptions of `domain_events.enabled` in `docs/configuration.md`, `examples/config/domain-events.yaml`, `cmd/agentic-identity-broker/root.go`, and the chart (`values.yaml`, `values.schema.json` description only, and `README.md`) (SC-007)

**Database & Persistence** (Principle IX):

- [X] T081 Verify that `ListByPrincipal` in the PostgreSQL adapter lists explicit columns, uses `sqlx`, and returns `StorageError` values, and that `tests/integration/storage/infra/domain_event_owner_reader_test.go` ran against PostgreSQL with the production migrations. If it did not run, report it as unvalidated (Principle IX, DB-003)

**Security** (Principles I, III):

- [X] T082 Verify that the read path has no switch that widens ownership, eligibility, or attributes, and that `401` precedes every other result (SR-001, SR-003, SR-007)
- [X] T083 [P] Verify that `internal/domain/activity/cursor.go` uses only `encoding/base64` and `encoding/binary` and that the feature adds no cryptography (Principle III)
- [X] T084 [P] Verify that no log record of the feature holds a cursor, a parameter value, an event ID, a stored attribute, or a `principal` attribute (contracts/observability.md, `coding-standards/LOGGING.md`)

**Coding Standards** (Principle XV):

- [X] T085 Verify the added code against the review checklists of `coding-standards/LOGGING.md` and `coding-standards/OPENTELEMETRY.md`, and that no lint rule is disabled or suppressed (Principle XV)
- [X] T086 Run `just telemetry-doc` and verify that `docs/reference/telemetry.md` has no uncommitted change (AGENTS.md Development Workflow)

**Architecture Patterns** (Principle VI):

- [X] T087 Verify that `internal/domain/activity` imports only `internal/domain/domainevent`, `internal/domain/id`, `internal/ports`, and the standard library, and that the handler in `internal/adapters/http/handlers/activity` holds no rule about ownership, eligibility, or attributes (contracts/ports.md sections 3 and 4)

**Testing** (Principle VIII):

- [X] T088 Verify that the tests drove the design of `internal/domain/activity`, `internal/adapters/http/handlers/activity`, and `ListByPrincipal` of the PostgreSQL adapter, that they changed minimally during implementation, and that no Bash script checks code correctness (Principle VIII)
- [X] T089 Run `just check` and `just test`. Both pass (Principle VIII, AGENTS.md Development Workflow)

**E2E Acceptance Testing** (Principle XIII):

- [X] T090 Verify that the assertions of `tests/e2e/activity_read_path_test.go` changed only in fixtures since T017, and that each `It` maps to exactly one scenario with a comment reference (Principle XIII)
- [X] T091 Run `just test-e2e-backend`. All scenarios pass (Principle XIII)
- [X] T092 Follow `specs/20261202-084134-activity-read-path/quickstart.md` sections 1 to 6 with test data (SC-001, SC-008)
- [X] T093 Run the full gate of `CONTRIBUTING.md` (`just verify`). Report every check that did not run. Only the AWS emulator suite needs Docker (AGENTS.md Development Workflow)

---

## Dependencies & Execution Order

### Phase Dependencies

- **Phase 1**: no dependency. T001 and T002 block Phase 2 and everything after it.
- **Phase 2**: 2a, 2b, 2c, 2d, and 2g can proceed in parallel. 2f needs 2c, so that the tests follow the confirmed contract. All of Phase 2 completes before Phase 2.5.
- **Phase 2.5**: three independent groups: read port (T020 to T027), principal policy port (T028 to T030), cursor (T031 to T032).
- **Phase 3**: needs all of Phase 2.5. It starts with the scaffold T033.
- **Phase 4** and **Phase 5**: each needs Phase 3. They are independent of each other. Phase 5 changes no file.
- **Phase N**: last.

### User Story Dependencies

- **US1 and US2 (P1)**: one increment. US2 tasks follow the US1 task on the same file.
- **US3 (P2)**: needs the service and handler of Phase 3.
- **US4 (P3)**: its tests and its check are in Phase 3. Phase 5 runs its acceptance scenario.

### Within Each Phase

- Tests before the code that they exercise.
- Port before adapter, adapter before service, service before handler, handler before wiring.
- Tasks on the same file run in ID order.

### Parallel Opportunities

- Phase 2: T004 and T005; T007 and T008.
- Phase 2.5: T024 beside T022 and T023; the three groups against each other.
- Phase 3: after T033, T034, T035, T036, T039, T041, and T042 are in six different files.
- Phase 4: T057 and T058 beside T056.
- Phase N: T063 to T067.

## Parallel Example: Phase 3 tests

```text
Task: "T034 projection tests in internal/domain/activity/projection_test.go"
Task: "T035 reference tests in internal/domain/activity/references_test.go"
Task: "T036 service tests in internal/domain/activity/service_test.go"
Task: "T039 handler tests in internal/adapters/http/handlers/activity/list_handler_test.go"
Task: "T041 route test in internal/adapters/http/routing/enduser_test.go"
Task: "T042 builder test in internal/app/activity_test.go"
```

## Implementation Strategy

### MVP (User Stories 1 and 2)

1. Phase 1: get the API confirmation.
2. Phase 2: documents, OpenAPI, and the 18 E2E scenarios.
3. Phase 2.5: read port, policy port, cursor.
4. Phase 3: US1 and US2 together.
5. Stop and validate: US1.1 to US1.6 and US2.1 to US2.5 pass. The API serves the newest 50 entries, rejects every query parameter, and gives `404` while the ledger is disabled.

### Incremental Delivery

1. Add Phase 4: paging. US3.1 to US3.6 pass.
2. Add Phase 5: the acceptance run of the disabled ledger. US4.1 passes.
3. Phase N: documents and the full gate.

The pull request merges only after Phase N. The MVP stop is a validation point, not a release.
It is fail closed: a disabled ledger already gives `404`.

## Notes

- `[P]` tasks change different files and have no open prerequisite.
- Commit after each task or logical group, with tests before or with the behavior.
- A task that cannot run a check reports it as unvalidated and does not mark the check as passed.

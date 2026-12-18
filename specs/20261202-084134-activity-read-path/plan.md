# Implementation Plan: Activity Read Path

**Date**: 2026-12-07, revised 2026-12-11 | **Spec**: [spec.md](./spec.md)

**Input**: Feature specification from `/specs/20261202-084134-activity-read-path/spec.md`

## Summary

A signed-in user reads their own events from the domain event ledger through
`GET /api/me/activity`. The feature adds the ledger's first reader: one read port, one domain
service, one HTTP handler, and one route. The service decides ownership, eligibility, and the
attributes that leave the broker. The handler only parses the request and writes the response.

Ownership is the exact equality of the stored principal with the policy rendering of the
authenticated principal. Paging is keyset paging on `(occurred_at, id)`, newest first, with an
opaque cursor. The first and only supported event is `consent.grant.revoked`, with the display
names that the ledger records. [research.md](./research.md) holds the design decisions. The
feature follows the two Accepted ledger ADRs and adds ADR
`20261216-071624-activity-owner-matching-and-pagination` for the owner-matching contract and the end-user
pagination convention ([research R16](./research.md#r16--one-adr-for-owner-matching-and-pagination)).

The feature adds no migration, no configuration key, no dependency, and no UI.

## Technical Context

**Language/Version**: Go (version from `go.mod`)
**Primary Dependencies**: chi v5, `github.com/jmoiron/sqlx` with pgx v5, `log/slog`, OpenTelemetry (all existing). No new dependency.
**Storage**: PostgreSQL table `domain_events` of migration `053_create_domain_events`, read through the existing index `idx_domain_events_principal`. PostgreSQL is the only storage backend (ADR `20261204-150000-postgres-only-storage`). No schema change.
**Testing**: Go `testing` with table-driven tests, Ginkgo/Gomega E2E (`tests/e2e/`), PostgreSQL adapter tests in `tests/integration/storage/infra/`. The PostgreSQL-backed tests use embedded PostgreSQL through `tests/postgrestest` and need no Docker (ADR `20261210-160625-embedded-postgres-test-servers`).
**Target Platform**: Linux server (broker Deployment). ExtProc is not changed.
**Project Type**: single (Go backend). No frontend change.
**Performance Goals**: No latency gate ([research R14](./research.md#r14--performance)). One request makes one indexed storage read.
**Constraints**: A response holds at most 100 entries. A page returns at most 101 rows from storage; the scan can examine more (research R14). The read never joins a transaction. Activity is served only while the ledger is enabled and the principal policy is declared owner-matchable; otherwise `404`.
**Scale/Scope**: One event type, well below one event for each user and day ([data-model.md](./data-model.md#volume))

No item is marked NEEDS CLARIFICATION. [research.md](./research.md) resolves every design question
(R1 to R16).

## Approval Items

| ID | Item | Where | Status |
|---|---|---|---|
| ADR | The feature adds one ADR, `20261216-071624-activity-owner-matching-and-pagination`. It records the rule for a principal policy change and the end-user pagination convention, which `ARCHITECTURE.md` also states. | [research R16](./research.md#r16--one-adr-for-owner-matching-and-pagination) | Decided by the maintainer on 2026-12-07 (no ADR); revised by the maintainer on 2026-12-16 after the architecture review (findings F1 and F5) |
| API-ACTIVITY | Confirm the operation, the schemas, the error bodies, and version `2.4.0` (API-005). The contract today is `2.3.0`. Six points need an explicit answer: the list form of `granted_permission_sets`, its elements with `permission_set_id` only, the open `attributes` object, the tag `User`, the messages for a repeated or an empty `limit` or `cursor`, and the availability-before-validation precedence, undecodable-query rejection, and inline middleware error responses (`401`, `400`, `503`). | [contracts/activity-api.md](./contracts/activity-api.md#points-for-the-maintainers-confirmation) | Confirmed by the maintainer on 2026-12-11: the operation, the schemas, the error bodies, version `2.4.0`, and all six points, without a change |
| SPEC-US3.6 | US3.6 and Journey 2, Step 3 reject any cursor value that the broker cannot read, any limit outside `1..100` or not written in canonical decimal, any repeated or empty `limit` or `cursor`, and any query string that cannot be decoded (FR-014, FR-017, FR-021, [research R6](./research.md#r6--cursor-format), [research R10](./research.md#r10--http-handler)). | [spec.md](./spec.md) | Confirmed by the maintainer on 2026-12-11, without a change |
| DOC-ENABLED | The description of `domain_events.enabled` in `docs/configuration.md`, `examples/config/domain-events.yaml`, `cmd/agentic-identity-broker/root.go`, and the Helm chart (`values.yaml`, `values.schema.json` description only, and `README.md`) also names the activity API. No key, default, schema constraint, or template changes. | [research R15](./research.md#r15--documents-that-change) | Confirmed by the maintainer on 2026-12-11, without a change |
| SPEC-RULES | Confirm the spec precision rules: Owner-Matchable Principal Policy naming and rollback requirement (FR-007), canonical lowercase UUID spelling (FR-012, FR-022), canonical decimal `limit` spelling (FR-014), availability (`404`) preceding query validation (`400`) on authenticated requests (FR-019, FR-021), Journey 2 wire-form cursor example, and the microsecond precision of the cursor ([research R6](./research.md#r6--cursor-format)). | [spec.md](./spec.md) | Confirmed by the maintainer on 2026-12-11, without a change |

No approval is inferred. The maintainer gave each answer explicitly on 2026-12-11, and the
description of [PR 675](https://github.com/zalando-incubator/agentic-identity-broker/pull/675)
records the confirmation of API-ACTIVITY (API-005).

## Constitution Check

*GATE: Must pass before Phase 0 research. Re-check after Phase 1 design.*

A checked item records a completed design artifact, a planned task with a named owner phase, or a
confirmed non-applicable requirement.

**Design Preconditions (BLOCKING)**:

- [x] **Domain Model**: [data-model.md](./data-model.md) documents the value objects Activity Entry, Supported Activity Event, and Activity Cursor, and the declared property Owner-Matchable Principal Policy. The feature adds no entity and no aggregate.
- [x] **Domain Concepts**: Phase 2 adds the terms Activity Entry, Supported Activity Event, Activity Cursor, and Owner-Matchable Principal Policy to the `ARCHITECTURE.md` glossary and the `AGENTS.md` glossary.
- [x] **Entity IDs**: Not applicable. No new entity. `id.DomainEventID` identifies an entry.
- [x] **Configuration Design**: No new key. `domain_events.enabled` is the only switch ([research R9](./research.md#r9--availability)). Only its description changes.
- [x] **Config Examples**: `examples/config/domain-events.yaml` gets the extended description. No new example file.
- [x] **Helm Deployment Contract**: No value, template, or schema-constraint change. The description of `domainEvents.enabled` in the chart `values.yaml`, `values.schema.json` (description only), and `README.md` (including replacing the sentence that says there is no ledger-read API) reflects the activity API.
- [x] **API Design First**: [contracts/activity-api.md](./contracts/activity-api.md) is the proposed contract. Phase 2 writes it into `api/enduser/openapi.yaml` before any handler code.
- [x] **API Documentation**: `api/enduser/openapi.yaml`, version `2.4.0`.
- [x] **API Changes**: Approval item API-ACTIVITY, confirmed by the maintainer on 2026-12-11 and recorded in [PR 675](https://github.com/zalando-incubator/agentic-identity-broker/pull/675).
- [x] **Database Design**: Not applicable. No migration (DB-001).
- [x] **E2E Acceptance Tests**: Phase 2 writes all 18 scenarios before the implementation.
- [x] **E2E Test Mapping**: One `It()` for each scenario (table in Testing Strategy).
- [x] **E2E Red Phase**: Before the implementation all 18 scenarios fail on a real assertion: the route does not exist, so the response is the router's `404` where each scenario expects `200`, `400`, or the contract's `404` body. US1.4 sends both an anonymous request (asserting the middleware's `401` body and no event data) and an authenticated request on the same path (asserting `200` with `data`), so it also fails red before the route is registered behind the middleware. No run output is recorded (Principle VIII).
- [x] **Frontend Playwright E2E**: Not applicable. No UI change.
- [x] **Frontend Screenshots**: Not applicable.

**Implementation Considerations**:

- [x] **Security-First**: The reader fails closed. It serves nothing when the ledger is off or the principal policy is not declared owner-matchable. It has no switch that widens ownership, eligibility, or attributes. Authentication runs before every other check.
- [x] **Architecture Docs**: `ARCHITECTURE.md` section 4.3 naming the new packages with the rule for a principal policy change (forward and rollback), glossary, the pagination convention, and the End-User API `2.4.0` paragraph in section 5 (research R15). The texts that say today that the ledger has no reader change: the Domain Event Ledger glossary entry, section 4.3, `charts/agentic-identity-broker/README.md`, `internal/ports/AGENTS.md`, and `internal/adapters/AGENTS.md`.
- [x] **ADRs**: `20261216-071624-activity-owner-matching-and-pagination` extends `20261118-125900-domain-events-as-typed-log-records` Decision 7. The feature follows that ADR (Decisions 7 and 10) and `20261202-115313-domain-event-references` (Decision 9) and deviates from neither ([research R16](./research.md#r16--one-adr-for-owner-matching-and-pagination)).
- [x] **Library-First Security**: No cryptography. The cursor is validated input, not a credential ([research R6](./research.md#r6--cursor-format)). `encoding/base64` and `encoding/binary` only.
- [x] **Zalando Guidelines**: Cursor-based pagination, `snake_case` members, the existing `data` envelope and `ErrorResponse` of the end-user API.
- [x] **End-User Docs**: `docs/api/enduser-api.md` gets a section "Activity": what a user gets and how to page. No operational or implementation text.
- [x] **Migration Testing**: Not applicable. No migration.
- [x] **Hexagonal Architecture**: Handler → `activity.Service` → `ports.DomainEventOwnerReader` and `ports.PrincipalPolicy`. The service holds every rule. It imports no adapter and no emitting package.
- [x] **Persistence Patterns**: ISP port in `internal/ports/storage.go`, the PostgreSQL adapter, `sqlx`, explicit columns, `StorageError`, an accessor on `storage.Adapter` and on `app.Storage`, compile-time assertions, and tests against PostgreSQL with the production migrations.

**Principle VI detail**: `internal/domain/activity` is a new bounded context. It is a consumer of
the ledger with its own allow-list, as Decision 10 of
`20261118-125900-domain-events-as-typed-log-records` requires. It is not part of
`domainevent`, which owns declaration and storage shape, and not part of `consent`, which is one of
several future emitters ([research R1](./research.md#r1--where-the-reader-lives)).

**Principle XV (coding standards)**: [contracts/observability.md](./contracts/observability.md)
lists the one new span and the two new log records. No metric, no principal in a span, no cursor or
parameter value in a record. The telemetry description file and the generated reference change with
the span.

**Result before Phase 0**: Pass. No violation.

**Result after Phase 1 design**: Pass. The design added one port for the principal policy
(`ports.PrincipalPolicy`, [research R3](./research.md#r3--how-the-service-learns-the-stored-form-of-a-principal)).
It keeps the domain free of the telemetry adapter and needs no entry in Complexity Tracking.

## Project Structure

### Documentation (this feature)

```text
specs/20261202-084134-activity-read-path/
├── spec.md
├── plan.md
├── research.md
├── data-model.md
├── quickstart.md
├── contracts/
│   ├── activity-api.md
│   ├── ports.md
│   └── observability.md
├── checklists/
│   └── requirements.md
└── tasks.md             # /speckit-tasks output, not created by this plan
```

### Source Code (repository root)

```text
api/enduser/openapi.yaml
internal/ports/storage.go                               # DomainEventOwnerReader and its types
internal/ports/principal_policy.go                      # new: PrincipalPolicy
internal/adapters/telemetry/
├── principal_handler.go                                # principalPolicyOwnerMatchable, PrincipalPolicy()
└── principal_policy_test.go                            # new: guard test for the declaration
internal/adapters/storage/factory.go                    # DomainEventOwners()
internal/adapters/storage/postgres/domain_event.go      # ListByPrincipal
internal/adapters/storage/postgres/domain_event_test.go # storage span of ListByPrincipal
internal/domain/activity/                               # new package
├── service.go
├── cursor.go
├── projection.go
└── *_test.go
internal/adapters/http/handlers/activity/               # new package
├── list_handler.go
└── list_handler_test.go
internal/adapters/http/routing/enduser.go               # authRouter.Get("/me/activity", ...)
internal/adapters/http/routing/enduser_test.go          # route behind the principal middleware
internal/app/{builder.go,handlers.go}                   # app.Storage gets DomainEventOwners()
internal/app/activity_test.go                           # new: builder wiring, start-time warning
.github/workflows/fuzz.yml                              # matrix entry for FuzzParseCursor
cmd/agentic-identity-broker/root.go                     # domain_events.enabled flag help text
docs/api/enduser-api.md
docs/configuration.md
docs/reference/{telemetry-descriptions.yaml,telemetry.md}
examples/config/domain-events.yaml
charts/agentic-identity-broker/{values.yaml,values.schema.json,README.md}
ARCHITECTURE.md
AGENTS.md, internal/AGENTS.md, internal/ports/AGENTS.md, internal/adapters/AGENTS.md
tests/e2e/activity_read_path_test.go
tests/e2e/helpers/                                      # seeding helper
tests/storagefake/storagefake.go                        # DomainEventOwners() of the shared fake
tests/integration/storage/infra/domain_event_owner_reader_test.go  # adapter cases, query plan
tests/integration/storage/infra/activity_paging_test.go            # 250 events in five pages (SC-003, SC-004)
```

**Structure Decision**: Single Go project in the existing hexagonal layout. The new packages are
`internal/domain/activity` and `internal/adapters/http/handlers/activity`. Everything else extends
existing files.

## Delivery

One branch and one pull request,
[PR 675](https://github.com/zalando-incubator/agentic-identity-broker/pull/675). Commit reviewable
groups of tests and implementation in the dependency order below. Tests precede the behavior that
they exercise.

## Implementation Phase Overview

*`tasks.md` (from `/speckit-tasks`) holds the task breakdown.*

| Phase | Purpose | Required? | Content for this feature |
|-------|---------|-----------|--------------------------|
| **Phase 0** | Pre-implementation refactoring | Skipped | none |
| **Phase 1** | Setup: approvals | Customizable | Approval items API-ACTIVITY, SPEC-US3.6, DOC-ENABLED, SPEC-RULES |
| **Phase 2** | Design Preconditions | **MANDATORY** | OpenAPI change, glossary and architecture text, configuration descriptions, E2E tests for all 18 scenarios |
| **Phase 2.7** | Entity Boilerplate | Skipped | none |
| **Phase 2.5** | Foundational Infrastructure | Customizable | Read port in the PostgreSQL adapter with its integration tests, principal policy port and guard, cursor. Each group starts with a compiling scaffold |
| **Phase 3** | User Story 1 (P1) and User Story 2 (P1), with the availability rule of User Story 4 | Customizable | Compiling scaffold, service, projection, handler, route, wiring, and the two availability checks (principal policy, disabled ledger) |
| **Phase 4** | User Story 3 (P2) | Customizable | Paging through the service and the handler |
| **Phase 5** | User Story 4 (P3) | Customizable | Acceptance run of US4.1. The check is in Phase 3 |
| **Phase N** | Constitution Compliance verification | **MANDATORY** | Documents of research R15, `just check`, `just telemetry-doc`, the full gate |

- [x] Phase 0 (refactoring): skip. The feature adds methods and packages. It restructures no existing code. The only touched production logic is one constant and one constructor beside `principalPolicy`.
- [x] Phase 2.7 (entity boilerplate): skip. The feature adds no entity, no CRUD handler, and no repository for a new table. Phase 2 adds only the scaffold that the E2E file needs to compile, which is nothing beyond existing test helpers: the tests use HTTP, the existing `DomainEvents().Append` port, and the existing `helpers.CommittedDomainEvents`.

## Detailed Implementation Phases

Each phase writes its tests before the behavior. Names follow [contracts/ports.md](./contracts/ports.md).

### Phase 2: design preconditions

**Entry**: Each open approval item has an answer.

1. Write the operation, the schemas, and the examples into `api/enduser/openapi.yaml` and raise
   the version from `2.3.0` to `2.4.0`.
2. Add the glossary terms and the section 4.3 text to `ARCHITECTURE.md`, with the rule for a
   principal policy change ([research R3](./research.md#r3--how-the-service-learns-the-stored-form-of-a-principal))
   and the end-user pagination convention ([research R11](./research.md#r11--response-format)).
   Rewrite the Domain Event Ledger glossary entry and the sentence of section 4.3 that say that
   the ledger has no reader. Add the End-User API `2.4.0` paragraph to section 5.
   Add the terms to the `AGENTS.md` glossary.
3. Extend the description of `domain_events.enabled` in `docs/configuration.md`,
   `examples/config/domain-events.yaml`, `cmd/agentic-identity-broker/root.go`, and the chart
   (`values.yaml`, `values.schema.json` description only, and `README.md`).
4. Write `tests/e2e/activity_read_path_test.go` with all 18 scenarios and the seeding helper.
   The file uses the existing `fixtures.DomainEventConfig` and no new production symbol.

**Exit**: The E2E file compiles. All 18 scenarios fail on a real assertion (see the
E2E Red Phase item). No behavior of the feature exists. The only production change is the help
text of the `domain_events.enabled` flag.

### Phase 2.5a: read port and adapter

Add `DomainEventOwnerReader` and its types to `internal/ports/storage.go`, and a compiling
scaffold of `ListByPrincipal` in the PostgreSQL adapter. Add the accessor `DomainEventOwners()`
to `storage.Adapter`, to the `app.Storage` interface, and to the shared fake `tests/storagefake`
([research R8](./research.md#r8--one-storage-adapter-and-the-shared-fake)). In the same steps, correct
the ledger rules of `internal/ports/AGENTS.md` ("No ledger read or update port") and
`internal/adapters/AGENTS.md` ("Keep ledger ports … write-only"), so that no instruction file
contradicts the new port. Write the adapter cases in
`tests/integration/storage/infra/domain_event_owner_reader_test.go`, then implement
`ListByPrincipal` in the PostgreSQL adapter.

The cases cover: literal principal comparison (case, `%`, `_`, surrounding spaces), rows
without a principal, a row whose actor is the queried principal and whose principal is a
different value, the event filter, an empty event list, descending order with equal instants,
the exclusive position (also below the oldest row and at a deleted row), the limit, input
validation (also a position with a sub-microsecond remainder), and isolation of returned
attributes. The cases also cover the read timeout, a transaction in the context, and the query
plan of [research R7](./research.md#r7--postgresql-query-and-index): `EXPLAIN (ANALYZE, BUFFERS, FORMAT JSON)`
uses `idx_domain_events_principal` for both statements, has no `Sort` node, and for a cursor page
seeks past the cursor bound in the scan's `Index Cond` (`ROW(occurred_at, id) < ROW(`). A
same-package test in `internal/adapters/storage/postgres/domain_event_test.go` covers the storage
span.

**Exit**: The adapter cases pass in `just test-integration-postgres`.

### Phase 2.5b: principal policy port

Add `ports.PrincipalPolicy`. In `internal/adapters/telemetry`, add the constant
`principalPolicyOwnerMatchable` next to `principalPolicy`, the constructor `PrincipalPolicy()`, and
the guard test (SR-006). The scaffold declares the constant as `false`, so that the tests of the
constructor start red. A comment at the constant states the rule for a policy change. The guard
fails when the constant is `true` and the policy changes any value of its table of principals.

**Exit**: The guard passes for the identity policy and fails in a test that swaps in a
lower-casing policy while the declaration stays `true`.

### Phase 2.5c: cursor

Implement the position, its encoding, and its strict parser in `internal/domain/activity`
([data-model.md](./data-model.md#activity-cursor)). Table tests cover the round trip in whole microseconds, every length
other than 34, non-canonical base64url, padding, an unknown version, a negative microsecond
count, and a fuzz target that never
panics and never accepts a value that does not re-encode to itself. The fuzz target gets an entry
in the matrix of `.github/workflows/fuzz.yml`, as the other parser targets have.

**Exit**: Cursor tests pass. Phases 2.5a, 2.5b, and 2.5c are independent of each other.

### Phase 3: User Stories 1 and 2 — own events only, documented fields only

The phase starts with a compiling scaffold: the declarations of
[contracts/ports.md](./contracts/ports.md) sections 3 to 5 without behavior, so that each test
compiles and fails on an assertion. Then implement `activity.Service` with eligibility at
construction, the ownership rendering, and the projection of `consent.grant.revoked` with its
reference rules. Then the handler, the route, and the builder wiring.

This phase holds both availability checks with their `404`: the principal policy (FR-007), with
the start-time warning, and the disabled ledger (FR-019). `NewService` has its four parameters
from the start, and the builder passes `domain_events.enabled`. As a result, no commit serves the
rows of a disabled ledger, and Phase 5 changes no signature.

In this phase the service returns the newest entries up to the default limit, and the handler
rejects every query parameter, `limit` and `cursor` included. Phase 4 adds the two parameters. The
tests of this phase assert the rejection only for parameters that the operation does not define,
so Phase 4 reverses no assertion.

Service tests use local doubles of the two ports. They cover every row of the projection table,
each reference rule of FR-022, the not-owner-visible and the not-declared branch of FR-009, and that
only eligible identifiers and the rendered principal reach the port. Handler tests cover each row
of the status table, availability (`404`) preceding query validation (`400`), strict `RawQuery`
parsing (`url.ParseQuery`), `FinalizeRequestSecurityContext` and `actor` on `activity.read.failed`,
and a capturing `slog.Handler` asserting no log record carries a `domainevent.Definition` (FR-005).
Handler tests also cover that a user identifier in another request header or in a request body
has no effect (FR-002). A builder test covers construction with the shared fake
`tests/storagefake`, the failure when the accessor is nil, and the `404` of a disabled ledger
(including for invalid queries) with the route still registered. The adapter cases of Phase 2.5a
cover the PostgreSQL adapter through the same accessor.

**Exit**: US1.1 to US1.6 and US2.1 to US2.5 pass. A service test covers the policy case, which no
E2E scenario can reach with the production policy. The two stories ship together: no commit serves
entries without the ownership, eligibility, and availability rules.

### Phase 4: User Story 3 — paging

Add the limit rules, the lookahead read of limit + 1, and `next_cursor` to the service and the
handler. Service tests cover the default, the bounds, the cursor exactly when a further eligible
record exists, a cursor from stored values, and a cursor past the oldest entry. Handler tests
cover a repeated and an empty `limit` or `cursor`, which get the message of that parameter.

**Exit**: US3.1 to US3.6 pass.

### Phase 5: User Story 4 — unavailable

Phase 3 already returns `ErrUnavailable` when the ledger is disabled, before any read (FR-019),
and when the policy is not owner-matchable. The route stays registered in both cases, behind the
principal middleware, so `401` precedes `404`. This phase adds no code. It runs the acceptance
scenario of the story.

**Exit**: US4.1 passes.

### Phase N: compliance

Complete the documents of [research R15](./research.md#r15--documents-that-change), including
`docs/api/enduser-api.md`, `ARCHITECTURE.md` section 4.3, `internal/AGENTS.md`, and the port
catalogue. Add the span description and run `just telemetry-doc`. Run `just check`, the matching
test recipes, the [quickstart](./quickstart.md), and the full gate of `CONTRIBUTING.md`. Check
that `ARCHITECTURE.md` and the code agree. Report every check that did not run.

**Exit**: All 18 scenarios pass, the adapter cases pass on PostgreSQL, and the compliance
checks are complete. The feature includes no second event, no filter, no UI, and no
administrator read.

### Dependencies

Phase 2 precedes everything. Phases 2.5a to 2.5c are independent. Phase 3 needs all three. Phases 4
and 5 need Phase 3 and are independent of each other. Phase N is last.

## Testing Strategy

### End-to-End (E2E) Acceptance Tests

**Test Location**: `tests/e2e/activity_read_path_test.go`

**Framework**: Ginkgo/Gomega BDD framework following patterns in [tests/e2e/README.md](../../tests/e2e/README.md)

**Test Organization**: `Describe("Activity read path")` → one `Context` for each user story and
precondition (ledger enabled, ledger disabled) → one `It` for each scenario.

**Scenario Mapping**:

| Spec Scenario | Test Description | Data | Line |
|---|---|---|---|
| US1.1 | `It("returns the revocation with IDs and recorded names after the grant is gone")` | Real revocation through the consent API. Two reads give the same single entry, and `helpers.CommittedDomainEvents(db)` before and after the reads returns the same rows (FR-005) | `181` |
| US1.2 | `It("returns only the documented members of the entry")` | Real revocation; `helpers.CommittedDomainEvents(db)` gives the stored principal, actor, trace ID, storage time, and granted capability IDs, and the raw body is searched for each of them and for every other excluded value | `222` |
| US1.3 | `It("returns an empty list without a cursor when the user has no events")` | None | `336` |
| US1.4 | `It("returns 401 without event data when no user is authenticated")` | Real revocation; asserts anonymous request gets middleware `401` body without event data and authenticated request to the same path gets `200` with `data` | `268` |
| US1.5 | `It("keeps the recorded agent name after the agent is renamed and deleted")` | Real revocation, then Admin API rename and delete | `324` |
| US1.6 | `It("returns an entry without references when none were recorded")` | Seeded occurrence without `references` | `349` |
| US2.1 | `It("returns only the reader's own revocation")` | Real revocations of two users | `373` |
| US2.2 | `It("rejects a request that names another user")` | Real revocations of two users | `386` |
| US2.3 | `It("returns neither an event without a principal nor one with a different-case principal")` | Seeded occurrences | `398` |
| US2.4 | `It("hides an event that is not a supported activity event")` | Seeded occurrence with another identifier | `415` |
| US2.5 | `It("returns only the defined members of valid references of a supported type")` | Seeded occurrence with three references | `438` |
| US3.1 | `It("returns each entry one time when the cursor is followed to the end")` | Seeded occurrences at set instants | `459` |
| US3.2 | `It("pages events of the same instant in descending ID order")` | Seeded occurrences with one instant | `501` |
| US3.3 | `It("fills the page with eligible events only")` | Seeded eligible and hidden occurrences | `527` |
| US3.4 | `It("keeps isolation on every page and for a cursor of another user")` | Seeded occurrences of two users | `550` |
| US3.5 | `It("returns the same second page after a new revocation")` | Seeded occurrences, then a real revocation | `479` |
| US3.6 | `It("rejects a cursor that cannot be read and a limit outside 1 to 100")` | Seeded occurrence; a table of values inside the one `It`, with `050`, `+5`, an empty and a repeated value of each parameter, and undecodable query strings (`?limit=5&x=%`, `?limit=5;x=1`, `?limit=%ZZ`) | `573` |
| US4.1 | `It("returns 404 without event data when the ledger is disabled")` | Seeded occurrence, ledger disabled | `605` |

The column Line gives the line of each `It` in `tests/e2e/activity_read_path_test.go`.

**Red Phase Requirements**: As in the plan template. No `XIt`, `PIt`, or `Skip()`. Assertions
target the status, the decoded body, the raw body for values that must be absent, and the
`next_cursor` member.

**Test Data Strategy**:

- Existing fixtures for agents, permission sets, services, grants, and principals from
  `tests/e2e/fixtures/`.
- The existing `fixtures.DomainEventConfig` gives the configuration. Its parameters are the
  connection URL of the test database and the value of `domain_events.enabled`. No new fixture.
- Scenarios that need an occurrence that a real revocation cannot produce (no principal, another
  identifier, set instants, hidden or malformed references) seed it through the production port
  `DomainEvents().Append` of the storage adapter that the test passes to the builder. A new helper
  in `tests/e2e/helpers/` builds such an occurrence. No test-only production API is added.
- The existing `helpers.CommittedDomainEvents` reads the stored rows for the comparisons of
  US1.1 and US1.2.
- US4.1 seeds through the same port and starts the broker with the ledger disabled.

**Test Execution Flow**:

1. **Phase 2**: Write the 18 scenarios with detailed expectations.
2. **Verify Red Phase**: `ginkgo -v --focus "Activity read path" ./tests/e2e/`. All 18 scenarios fail on their assertions.
3. **Implementation**: Phases 2.5 to 5.
4. **Verify Green Phase**: The scenarios turn green by story, with unchanged assertions.

**Bootstrap Strategy**:

- Production bootstrap through `tests/e2e/bootstrap/`. Each test gets a fresh server and a
  migrated PostgreSQL database from `bootstrap.NewPostgresFixture`, as
  `tests/e2e/domain_event_ledger_test.go` does. The scenarios run in `just test-e2e-backend` on
  embedded PostgreSQL, without Docker.
- US1.5 needs the admin server beside the end-user server (the dual-server pattern of
  `tests/e2e/AGENTS.md`).

**Helper Utilities**:

- Custom matchers: none. Gomega matchers on the decoded body are enough.
- HTTP helpers: the existing `AuthenticatedGET` and `DirectRequest`.
- Mock services: none.

### Unit & Integration Tests

**Unit Tests**:

- `internal/domain/activity/*_test.go`: eligibility, availability, limit, cursor, projection, references, and the port call.
- `internal/adapters/http/handlers/activity/list_handler_test.go`: status mapping, strict query parsing, response form, log record.
- `internal/adapters/telemetry/principal_policy_test.go`: the owner-matchable guard.
- `internal/adapters/storage/postgres/domain_event_test.go`: the storage span of `ListByPrincipal`.
- `internal/adapters/http/routing/enduser_test.go`: the route is behind the principal middleware.
- `internal/app/activity_test.go`: builder wiring, the disabled ledger, and the start-time warning.
- Strategy: TDD. Write each test first and see it fail.

**Integration Tests**:

- `tests/integration/storage/infra/domain_event_owner_reader_test.go`: the adapter cases on PostgreSQL with the production migrations, with the read timeout and the query plan (DB-003).
- `tests/integration/storage/infra/activity_paging_test.go`: the service on the PostgreSQL adapter reads 250 events in five pages (SC-003, SC-004).
- Both files have the `integration` build tag and run in `just test-integration-postgres`.

**Requirements without an E2E scenario** (covered by the tests above):

| Requirement | Test |
|---|---|
| FR-002: only the authenticated user selects the events | US2.2 for query parameters. Handler test: a user identifier in another header or in a body does not change the principal that the service receives |
| FR-005: a read adds no ledger row | US1.1 compares `helpers.CommittedDomainEvents(db)` before and after two reads. A handler test asserts with a capturing `slog.Handler` that no record carries a `domainevent.Definition`. The static guard test is a supplementary check |
| FR-006: the actor gives no ownership | Adapter case in `tests/integration/storage/infra/domain_event_owner_reader_test.go`: a row with the queried principal as actor and a different principal is not returned |
| FR-007, SR-006: policy not owner-matchable | Service test and the telemetry guard test |
| FR-009: declared but not owner-visible | Service test with supplied definitions |
| FR-012: form checks of each attribute | Projection table tests |
| FR-020: storage failure gives `500` and no partial page | Handler test with a failing service |
| FR-021: a repeated or an empty `limit` or `cursor` | Handler test, and the value table of US3.6 |
| SC-003, SC-004: 250 events in five pages, never more than the limit | `tests/integration/storage/infra/activity_paging_test.go` |

**Test Coverage Goals**:

- Unit tests: every branch of the service, the cursor parser, the projection, and the handler.
- Integration tests: `ListByPrincipal` on the PostgreSQL adapter.
- E2E tests: 100% of the 18 acceptance scenarios (Principle XIII).
- Frontend E2E: not applicable.

## Complexity Tracking

No violation. The table is empty.

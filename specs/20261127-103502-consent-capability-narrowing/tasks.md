---

description: "Task list for read-only mode and capability-level consent"
---

# Tasks: Read-Only Mode and Capability-Level Consent

**Input**: Design documents from `specs/20261127-103502-consent-capability-narrowing/`

**Prerequisites**: [plan.md](plan.md), [spec.md](spec.md), [research.md](research.md), [data-model.md](data-model.md), [contracts/](contracts/), [quickstart.md](quickstart.md)

**Tests**: Per Constitution Principle VIII, automated tests are mandatory and written first. Each implementation phase starts with its tests. E2E tests for every acceptance scenario are written in Phase 2f.

**Organization**: Tasks are grouped by user story. US1–US3 are P1 and US4–US5 are P2.
The shared backend (Full intent storage, resolution, selection validation, read models and End-User API 2.3.0) is foundational, because US1, US2, US4 and US5 all read or write it.
The user story phases then add the consent-screen behavior, enforcement checks, the delegation detail and the fail-closed rule.

## Format: `[ID] [P?] [Story] Description`

- **[P]**: Can run in parallel (different files, no dependencies on incomplete tasks)
- **[Story]**: User story label (US1–US5)
- Requirement, scenario, decision (D1–D9 in plan.md) and research (R1–R15) references in parentheses give each task's traceability
- Constrained fields cite `data-model.md` and their exact `Entity.field`

## 🔒 Feature Scope [MANDATORY]

- Every task cites an approved requirement or acceptance scenario of `spec.md`, a plan decision, or a binding constraint applicable to the affected path. Tasks include only the work that makes that path functional, secure and compliant.
- If a finding blocks safe or compliant delivery, only the minimum necessary correction is included. For unrelated findings, ask the user before filing an issue, and record only user-approved issue URLs in the non-checkbox Future Work note below.
- Expanding scope requires explicit user approval and updates to `spec.md` and `tasks.md` before implementation.

**Future Work** (not tasks): the user approved filing the pre-existing findings of research.md § Deferred findings as issues:

- https://github.com/zalando-incubator/agentic-identity-broker/issues/646: the agent-detail response does not match the end-user OpenAPI (field casing, `available_services`, `service_requirements`)
- https://github.com/zalando-incubator/agentic-identity-broker/issues/647: the design-system `Checkbox` claims indeterminate support it does not implement
- https://github.com/zalando-incubator/agentic-identity-broker/issues/648: the empty-object grant revoke documented in the end-user OpenAPI is not implemented

**Implementation gate**: Principles IV and X require stakeholder confirmation of D1–D9 (T014) before any task after Phase 2 starts.

---

## Phase 0: Pre-implementation Refactoring

**Purpose**: Give Full intent resolution one owner before feature work (plan.md, Design and Implementation Approach step 1; research R2). Commit this phase separately, ahead of the feature commits.

- [ ] T001 Move `effectiveWithinRequirements` from `internal/domain/consent/service.go` into `internal/domain/capability/rules.go` as exported `EffectiveWithinRequirements(agent, set, agentEntry, defs)`, unchanged in behavior, update its callers in `internal/domain/consent/`, and move its existing tests into `internal/domain/capability/rules_test.go` (research R2, data-model.md § Pure rules)
- [ ] T002 Run `just check` and `just test` and confirm that no existing test changed beyond the import move; commit as a behavior-neutral refactor (Phase 0 review discipline)

**Checkpoint**: Refactor committed on its own, all existing tests pass, no behavior change.

---

## Phase 1: Setup (Shared Infrastructure)

**Purpose**: Confirm the toolchain and feature selection. The feature adds no dependency (plan.md, Technical Context).

- [ ] T003 Confirm `.specify/feature.json` selects `specs/20261127-103502-consent-capability-narrowing`, that the branch contains the capability model (migrations `055`–`057`, `internal/domain/capability/`), and that `just install-tools` provides Ginkgo and the Wireloom renderer (plan.md, Summary)

---

## 🔒 Phase 2: Design Preconditions (Blocking Prerequisites) [MANDATORY]

**Purpose**: Complete domain, configuration, API, database, design-system, spec-journey, E2E and observability design before implementation.

**⚠️ CRITICAL**: No implementation code (Phase 2.5 onward) can begin until this phase is complete and T014 records stakeholder confirmation.

### Phase 2a: Domain Model & Glossary [MANDATORY]

**Constitution Reference**: Principles II, V

- [ ] T004 Create `adrs/<UTC YYYYMMDD-HHMMSS>-consent-capability-selection.md` with status Proposed, recording the Full intent marker and its resolution rule and how it differs from ADR `20261127-190555-capability-model` § 1, the SR-004 exception with the operator's agent-entry change as the authorizing act and audit of Full intent, the FR-012 fail-closed rule, End-User API 2.3.0 with the deprecated service-array form and the mixing rule, the guarded `058` down migration with its remediation (revoke affected grants or have users approve again) as upgrade notes, and the SR-002 bound on consent-screen claims; it extends the capability-model ADR and supersedes nothing (research R11, SR-002, SR-004, D2, D3)
- [ ] T005 [P] Update `ARCHITECTURE.md`: add Read-only Mode, Capability Preset and Full Intent to the glossary; revise GrantedPermissionSetEntry (explicit IDs or Full intent, never both) and Effective Capability (the within-requirements form used by consent and Full intent); describe the replaced `user_grant_included_services` view; set the End-User API version to 2.3.0 (data-model.md § Glossary, plan.md § Constitution Check)
- [ ] T006 [P] Update the root `AGENTS.md`: add the new ADR row to the ADR Decision Index by its full file stem, and add or revise the Domain Glossary rows to match T005 (Principle V; AGENTS.md ADR naming rule)
- [ ] T007 Document the invariants in the ADR from T004: an entry holds exactly one form (`data-model.md` `GrantedPermissionSetEntry.Full`, `GrantedPermissionSetEntry.GrantedCapabilityIDs`); Full resolves at read time for every reader; a resolved Full entry can never be undeclared or stale while its set is declared; a missing mandatory capability in an explicit entry fails closed; no migration converts explicit entries (FR-004, FR-011, FR-012, research R1, R2, R7)

**Checkpoint**: ADR Proposed, glossary and architecture updated.

### Phase 2b: Configuration Design [MANDATORY]

**Constitution Reference**: Principle VII

- [ ] T008 Confirm that the feature adds no configuration parameter, so `internal/ports/config.go`, `docs/configuration.md`, `examples/config/`, `configs/` and `charts/agentic-identity-broker/` do not change; record the confirmation in the PR description (research R14, plan.md § Constitution Check)

**Checkpoint**: No configuration, example or Helm change, confirmed.

### Phase 2c: API Design [MANDATORY]

**Constitution Reference**: Principles IV, X

- [ ] T009 Update `api/enduser/openapi.yaml` from `2.2.0` to `2.3.0` per [contracts/enduser-api.md](contracts/enduser-api.md) §§ 1–3: add `PermissionSetWithRequirement.capabilities` and the `CapabilityOffer` schema, `CoveringPermissionSet.covering_capabilities`, the `oneOf` grant-request value with the array form marked `deprecated: true` and the new `CapabilitySelection` schema, the required `UserGrant.capability_selections`, and the `400 invalid capability selection` error with its example (API-001, API-003, FR-008–FR-010, D1)
- [ ] T010 [P] Update `docs/api/enduser-api.md` with a 2.3.0 section: capability offers, both request forms and the mixing rule, the deprecation of the service-array form, `capability_selections`, `covering_capabilities`, and the two `400` rows (API-001, contracts/enduser-api.md § 2)
- [ ] T011 [P] Add the `invalid capability selection` error value to `docs/reference/api.md` (contracts/enduser-api.md § 2)
- [ ] T012 [P] Change `tests/integration/incremental_authorization_contract_test.go` to assert `info.version` `2.3.0` (contracts/enduser-api.md § 5)
- [ ] T013 [P] Create `internal/adapters/http/handlers/consent/capability_selection_shapes_test.go`, replacing the capability-model pin in `capability_shapes_test.go` that grant responses never carry capability IDs: assert the 2.3.0 key sets of `UserGrant` (with `capability_selections`), `CapabilityOffer` and `CoveringPermissionSet`, and the decoding of `CapabilitySelection` including every `400` row of contracts/enduser-api.md § 2 (contracts/enduser-api.md § 5, US2.4)
- [ ] T014 Obtain and record stakeholder confirmation of D1–D9 in plan.md § Stakeholder decisions and the PR description; on D4 approval add to spec.md FR-001 the sentence that a requested-service group heading names the requested service as the one exception (Principles IV, X; research R9; plan.md gate)

**Checkpoint**: OpenAPI 2.3.0 designed, contract tests red, D1–D9 confirmed.

### Phase 2d: Database Design [MANDATORY]

**Constitution Reference**: Principle IX

- [ ] T015 Create `migrations/058_user_grant_full_intent.up.sql` and `.down.sql` per [contracts/migration-058.md](contracts/migration-058.md): up replaces `user_grant_included_services` with the two-branch view and rewrites no data; down raises a count-only exception while any `granted_permission_sets` element has `"full": true`, otherwise restores the `057` view exactly; both atomic, no `-- migrate:no-transaction`, explicit columns (DB-001, FR-004, FR-011, research R3, R4, D2; `data-model.md` `GrantedPermissionSetEntry.Full`)
- [ ] T016 [P] Write `tests/integration/migrations/full_intent_migration_test.go` with `TestMigration058KeepsExplicitGrants`, `TestMigration058ViewResolvesFullIntent` (Go/SQL parity against `capability.IncludedServices(capability.ResolveGrantEntries(…))` for an entry with a capability list, one without, service requirements excluding a capability's service, and an undeclared set), `TestMigration058DownRefusesFullIntent` and `TestMigration058DownUpRoundTrip` (contracts/migration-058.md § Integration tests, DB-001)
- [ ] T017 [P] Document the schema change (no table change, the `full` JSONB member, the replaced view, the refusing down migration) in the ADR from T004 and the `ARCHITECTURE.md` storage section from T005 (DB-001, research R1)

**Checkpoint**: Migration `058` written and its tests red.

### Phase 2e: Frontend/Design System Review [MANDATORY IF FRONTEND]

**Constitution Reference**: Principle XI

- [ ] T018 Review `web/src/design-system/docs/INDEX.md`, `DECISION_TREES.md`, `COMMON_MISTAKES.md` and `DESIGN_PRINCIPLES.md`, and confirm the component choices of research R10: `Switch` for the global switch and the optional-set include toggle (accessible name "Toggle {set}" kept), `Badge` for Partly, Custom and Keeps write access, `Accordion` for the expand control, `Checkbox` under `h4` group headings, and a new `SegmentedControl` (FR-002, FR-003, FR-005, D6)
- [ ] T019 [P] Specify the `SegmentedControl` primitive for `web/src/design-system/components/inputs/SegmentedControl/`: radiogroup semantics, roving focus, arrow keys, CVA variants, semantic tokens only, and a Storybook story under `Design System/Inputs/SegmentedControl` (research R10, spec § Frontend/Design System Requirements)
- [ ] T020 [P] Document the accessibility patterns: the Partly badge linked to the switch through `aria-describedby` as the equivalent of `aria-checked="mixed"`, locked mandatory checkboxes described as "Required by this agent", and keyboard reachability of every control; list the semantic tokens for the success and warning accents of the wireframes (spec § Frontend/Design System Requirements, D6)

**Checkpoint**: Components chosen, one new primitive specified, accessibility patterns documented.

### Phase 2f: E2E Acceptance Test Design [MANDATORY]

**Constitution Reference**: Principles XIII, XIV

- [ ] T021 Extend `tests/e2e/fixtures/capabilities.go` with the Workspace Assistant cast (the eight capabilities in three groups with the UUIDs and canonical IDs of spec § Concrete Example Journeys, *View events* mandatory in the agent's entry), the Ops Copilot cast with the mandatory-write *Slack Notifications* set, *Manage spaces* (`google-chat-spaces`), the Zoom capability (`zoom-meetings-join`), and a storage fixture that seeds an explicit eight-ID grant as stored before this feature (US1–US5, plan.md § Test data)
- [ ] T022 [P] Add capability and preset helpers to `tests/e2e/pages/consent_page.go` (global switch state and Partly badge, preset control, row state, expand, check and uncheck a capability, locked state, Keeps write access text, Connect Your Accounts services) and remove `ExcludePermissionSetService` and `IsPermissionSetServiceExcluded` once T026 migrates their callers (research R15, D7)
- [ ] T023 [P] Create `tests/e2e/pages/delegation_detail_page.go` for State E: set rows with preset state, group lines, the "Not granted" line, the "Fixed at approval" note, connected accounts with "Not connected" and Login, Revoke All Access and Change permissions (US4, US5.2, US5.4, D5)
- [ ] T024 Write `tests/e2e/consent_capability_selection_test.go` (`Label("capability-selection")`) with one `It()` each, by the titles in plan.md § Testing Strategy, for US2.4, US3.3, US5.3 and US5.4, asserting real status codes, `error`/`error_uri` values, stored grants through `GET …/grants` and requested scopes at the mock provider (Principle XIII)
- [ ] T025 Extend `tests/e2e/capability_policy_journey_test.go` (`Label("grant-context")`, plus `capability-selection`) with one `It()` each for US3.1, US3.2 and US5.1, asserting OPA input `granted_capabilities` sorted by canonical ID, forwarding or denial before the MCP target, and the consent error URI (US3.1, US3.2, US5.1, SC-003)
- [ ] T026 Write `tests/e2e/frontend/capability_selection_test.go` (`Label("capability-selection")`) with one `It()` each for US1.1–US1.5, US2.1–US2.3, US4.1, US4.2 and US5.2; each asserts the stored grant through `GET …/grants` and SC-002 (no service name or scope string on any permission-set row), and captures the screenshots of plan.md § Frontend Playwright and screenshots to `tests/e2e/screenshots/` (SC-002, SC-004)
- [ ] T027 [P] Migrate the per-service-switch tests to capability checkboxes, keeping each spec reference and stating the capability equivalent, or replace one whose behavior no longer exists by the US1.5 test with a reference to this spec: "Mixed Service Requirements" and "ServiceScope requirement_type overrides optional SR" in `tests/e2e/frontend/permission_sets_frontend_test.go`, `tests/e2e/frontend/selection_preservation_test.go`, and the `IsPermissionSetServiceExcluded` assertions in `tests/e2e/frontend/service_icons_test.go` (research R15, D7; minimum correction for the removed switches)
- [ ] T028 [P] Change `tests/e2e/frontend/revoke_grant_flow_test.go` to follow the My Agent Delegations card to `/delegations/:agentId` and revoke there (D5, research R15)
- [ ] T029 Review spec § Concrete Example Journeys against the scenarios and contracts: each journey links its scenarios, the HTTP exchanges match OpenAPI 2.3.0, Journey 1 and Journey 2 policy inputs match API-002, and `just render-wireframes specs/20261127-103502-consent-capability-narrowing/spec.md` reproduces `wireframes/state-{a,b,c,d,e}*.svg` (Principle XIV)
- [ ] T030 Verify that the E2E tests from T024–T028 fail semantically where they run locally, with detailed expectations, no placeholder failures, no `XIt`/`PIt`/`Skip()` and no red-phase comments; container-backed suites may first run in CI (Principle XIII)

**Checkpoint**: Every scenario US1.1–US5.4 has exactly one E2E `It()`, migrated UI tests compile, journeys reviewed.

### Phase 2g: Observability Design [MANDATORY IF TELEMETRY]

**Constitution Reference**: Principle XV

- [ ] T031 Read `coding-standards/LOGGING.md` and `coding-standards/OPENTELEMETRY.md` and confirm [contracts/observability.md](contracts/observability.md): no span, span attribute or metric changes; `consent.grant.created`, `.updated` and `.revoked` serialize a Full entry as `{"permission_set_id", "full": true}`; FR-012 failures use the existing diagnostic with `capability_id`; rejected selections are not logged (SR-004, research R13)
- [ ] T032 [P] Write buffer-logger tests through `consent.NewService` in `internal/domain/consent/service_domain_event_test.go` asserting that a `{"full": true}` selection and an explicit selection equal to Full both log `full: true` with no `granted_capability_ids`, and that `TestLoggedPrincipalsAreTyped` stays green (contracts/observability.md § Required tests, SR-004, FR-004)

**Checkpoint**: Audit behavior confirmed, logging tests red.

---

## Phase 2.7: Entity Boilerplate

Skipped (plan.md, Implementation Phase Overview). The feature adds no entity, port or route on the broker.

---

## Phase 2.5: Foundational Infrastructure

**Purpose**: Full intent storage and resolution in every reader, and the shared selection backend that US1, US2, US4 and US5 use.

**⚠️ CRITICAL**: No user story work can begin until this phase is complete.

### Tests (write first)

- [ ] T033 [P] Add table tests in `internal/domain/storage/user_grant_test.go` for `UserGrant.Validate` and `ValidateForCreate` with both entry forms and every invalid combination, and for `Copy` copying `Full` (`data-model.md` `GrantedPermissionSetEntry.PermissionSetID`, `GrantedPermissionSetEntry.GrantedCapabilityIDs`, `GrantedPermissionSetEntry.Full`; research R1)
- [ ] T034 [P] Add table tests in `internal/domain/capability/rules_test.go` for `ValidateSelection` (empty, duplicate, outside effective, missing mandatory, valid), `IsFullSelection` (set equality regardless of order) and `ResolveGrantEntries` (explicit unchanged; Full with and without an agent capability list; Full with service requirements excluding a capability's service; Full for a missing or undeclared set returns no IDs; set order) (FR-004, FR-008, FR-011, SR-003, research R2, R6)
- [ ] T035 [P] Add cases to `internal/domain/servicescope/grant_coverage_test.go` and `evaluate_test.go`: `Cover`, `FirstUndeclaredCapability` and `FirstStaleCapability` over resolved Full entries, an undeclared Full entry, and a Full entry whose resolution drops a removed capability without failing closed (FR-011, spec Edge Cases "Operator removes a capability")
- [ ] T036 [P] Add cases to `internal/domain/tokenexchange/grant_resolver_test.go` and `evaluation_test.go`: a Full entry is resolved before coverage checks, definitions are loaded before the undeclared check, and `project` lists the resolved capabilities in `granted_capabilities` without exposing the marker (FR-011, API-002, research R2)
- [ ] T037 [P] Add cases to `internal/domain/consent/check_test.go` for `CheckConsent` with Full entries, including `ConsentIncludedSessionMissing` when Full resolves to a service without a session (FR-011, FR-013, research R8)
- [ ] T038 [P] Add consent selection tests in `internal/domain/consent/service_test.go`: the three forms of `SetSelection` (`data-model.md` `SetSelection.IncludedServiceIDs`, `SetSelection.Full`, `SetSelection.CapabilityIDs`, exactly one per entry); validation before every existing check; `ErrInvalidCapabilitySelection` naming the set and the first offending ID; Full-equal explicit IDs stored as Full intent; `{full: true}` always stored as Full intent; Read-only and Custom stored as explicit IDs; an omitted optional set has no entry and an omitted mandatory set returns `ErrMissingMandatoryPS`; included services for `ValidateSubmission` and `validateRequestedServices` taken from the resolved selection; `grantMatchesRequest` treating re-approval of an unchanged Full selection as a no-op; the deprecated service form keeping capability-model FR-010 meaning (FR-004, FR-008, FR-009, SR-003, research R6; `data-model.md` `GrantedPermissionSetEntry.Full`)
- [ ] T039 [P] Add read-model tests in `internal/domain/consent/service_read_model_test.go`: `CapabilityOffer` per effective capability within requirements in set order (`data-model.md` `CapabilityOffer.ID`, `CapabilityOffer.Name`, `CapabilityOffer.Description`, `CapabilityOffer.ReadOnly`, `CapabilityOffer.RequirementType`, `CapabilityOffer.GroupID`, `CapabilityOffer.GroupName`, `CapabilityOffer.ServiceIDs`), and `CapabilitySelectionView` with resolved IDs (`data-model.md` `CapabilitySelectionView.Full`, `CapabilitySelectionView.GrantedCapabilityIDs`); a capability the agent entry does not list is never offered (FR-001, FR-010, spec Edge Cases "A capability the agent entry does not list")
- [ ] T040 [P] Add `GroupNames` tests in `internal/domain/capability/service_test.go`: names for requested group IDs over `CapabilityGroupRepository.Get`, served from the 60 s TTL cache on repeat (data-model.md § Read models)
- [ ] T041 [P] Add handler tests in `internal/adapters/http/handlers/consent/grants_handler_test.go` and `agent_detail_handler_test.go`: decoding of both request forms, rejection of mixed forms, of an object with both, neither or an unknown member, and of `full: false` with `400 invalid request`; mapping of `ErrInvalidCapabilitySelection` to `400 invalid capability selection`; rendering of `capability_selections` and `capabilities[]` (contracts/enduser-api.md §§ 1–3, data-model.md § Error mapping, US2.4)
- [ ] T042 [P] Add a Full-intent case to the memory adapter tests in `internal/adapters/storage/memory/user_grants_test.go` for `CountAgentsByPrincipalAndServiceID` and `ListByPrincipalAndServiceID` (FR-011, research R3)
- [ ] T043 [P] Add a `full` round-trip case and Full-intent cases for `CountAgentsByPrincipalAndServiceID`, `ListByPrincipalAndServiceID` and the dependent-agents query of `thirdparty_provider.go` to `internal/adapters/storage/postgres/user_grants_test.go` and `thirdparty_provider_test.go` (contracts/migration-058.md, research R3)

### Implementation

- [ ] T044 Add `Full bool` with JSON `full,omitempty` to `GrantedPermissionSetEntry` in `internal/domain/storage/user_grant.go`, enforce the two-form invariant in `UserGrant.Validate` and `ValidateForCreate`, and copy it in `Copy` (`data-model.md` `GrantedPermissionSetEntry.PermissionSetID`, `GrantedPermissionSetEntry.GrantedCapabilityIDs`, `GrantedPermissionSetEntry.Full`; FR-004, research R1)
- [ ] T045 Implement `ValidateSelection`, `IsFullSelection` and `ResolveGrantEntries` in `internal/domain/capability/rules.go` on top of `EffectiveWithinRequirements` (data-model.md § Pure rules; FR-004, FR-008, FR-011, SR-003)
- [ ] T046 Make `internal/domain/servicescope/grant_coverage.go` and `evaluate.go` callers pass resolved entries to `Cover`, `FirstUndeclaredCapability` and `FirstStaleCapability` for token exchange and every Virtual Service Scope consumer (FR-011, research R2)
- [ ] T047 Resolve grant entries in `internal/domain/tokenexchange/grant_resolver.go` and `evaluation.go` before coverage checks and before projection, loading definitions first in `resolveGrantCoverage` (FR-011, API-002, research R2)
- [ ] T048 Resolve grant entries in `consent.CheckConsent` in `internal/domain/consent/check.go` (FR-011, FR-013, research R2, R8)
- [ ] T049 Implement `GroupNames(ctx, []id.CapabilityGroupID)` with the 60 s TTL cache in `internal/domain/capability/service.go`, declare the narrow `capability.GroupNames` interface, and inject it into `consent.Service` in `internal/app/builder.go` (data-model.md § Read models, Principle XII)
- [ ] T050 Implement the per-set selection union in `internal/domain/consent/service.go`: `SetSelection` with exactly one form (`data-model.md` `SetSelection.IncludedServiceIDs`, `SetSelection.Full`, `SetSelection.CapabilityIDs`), `ErrInvalidCapabilitySelection`, validation before every existing check, Full-equal storage as Full intent, included services from the resolved selection, and `grantMatchesRequest` comparing stored forms (FR-004, FR-008, FR-009, SR-003, research R6)
- [ ] T051 Implement the read models `CapabilityOffer` and `CapabilitySelectionView` in `internal/domain/consent/service.go`, with `IncludedServices` and the grant response computed from resolved entries (`data-model.md` `CapabilityOffer.ServiceIDs`, `CapabilityOffer.RequirementType`, `CapabilitySelectionView.GrantedCapabilityIDs`; FR-010, API-001)
- [ ] T052 Resolve Full entries in `grantReferencesService` in `internal/adapters/storage/memory/user_grants.go` through `capability.ResolveGrantEntries` (FR-011, research R3)
- [ ] T053 Encode and decode the `full` member in `internal/adapters/storage/postgres/user_grants.go` without changing any query (`data-model.md` `GrantedPermissionSetEntry.Full`; research R1, R3)
- [ ] T054 Decode both request forms and reject mixed or malformed objects in `internal/adapters/http/handlers/consent/grants_handler.go`, map `ErrInvalidCapabilitySelection` to `400 invalid capability selection`, and render `capability_selections`; render `capabilities[]` in `agent_detail_handler.go`; handlers decode and render only (contracts/enduser-api.md §§ 1–3, Principle VI)
- [ ] T055 Run `just check`, `just test` and `go test -count=1 -tags=integration ./tests/integration/migrations/... -run 'TestMigration058'` and confirm T012, T013, T016, T032–T043 pass (quickstart.md §§ 1–2)

**Checkpoint**: Full intent stored and resolved by every reader in Go and SQL; the 2.3.0 backend accepts and validates selections. US2.4 E2E passes.

---

## Phase 3: User Story 1 - Grant an Agent Read-Only Access with One Switch (Priority: P1) 🎯 MVP

**Goal**: One Read-only mode switch narrows every included set; accounts to connect follow the selection; no service or scope appears on the permissions card.

**Independent Test**: Seed the Workspace Assistant cast, open the consent screen, switch Read-only mode on, and approve. The stored grant holds the three read-only IDs and the exchange requests only their scopes (US1.1–US1.5 E2E).

### Tests for User Story 1 ⚠️

- [ ] T056 [P] [US1] Write table tests in `web/src/components/consent/capabilitySelection.test.ts` for the derived views of data-model.md § Derived views: Full and Read-only presets, row state with Full winning when presets are equal, Read-only Mode state including the all-equal case, Read-only mode on and off, Keeps write access with named capabilities, services to connect, and the explicit-ID request body (FR-002, FR-003, FR-005, FR-006)
- [ ] T057 [P] [US1] Write Vitest tests in `web/src/design-system/components/inputs/SegmentedControl/SegmentedControl.test.tsx`: radiogroup roles, roving focus, arrow keys, selection callback, disabled state (research R10)
- [ ] T058 [P] [US1] Extend `web/src/components/consent/PermissionSetsList.test.tsx` and `PermissionSetCard.test.tsx`: global switch on and off, Partly badge linked by `aria-describedby`, preset control per included set, include toggle as design-system `Switch` named "Toggle {set}", Keeps write access naming the capability, and no service chip or scope on a row (FR-001–FR-003, FR-005, SC-002)
- [ ] T059 [P] [US1] Extend `web/src/pages/AgentGrantDetailPage.test.tsx`: Connect Your Accounts lists exactly the services of the selected capabilities, Approve waits only for those, a switched-off optional set sends no entry, and approval posts the explicit-ID form (FR-006, US1.4, US1.5)
- [ ] T060 [P] [US1] Extend `web/src/services/storage/session.test.ts` and `web/src/services/api/consent.test.ts` for storing the capability selection across the login round trip and for the 2.3.0 request and response types (research R10)

### Implementation for User Story 1

- [ ] T061 [P] [US1] Implement `SegmentedControl` with CVA variants and semantic tokens, a Storybook story that passes the a11y addon, and an export in the design-system index under `web/src/design-system/components/inputs/SegmentedControl/` (T019, Principle XI)
- [ ] T062 [P] [US1] Add the 2.3.0 types (`CapabilityOffer`, `CapabilitySelection`, `capability_selections`, `covering_capabilities`) to `web/src/types/consent.ts` and the request body to `web/src/services/api/consent.ts` (API-001)
- [ ] T063 [US1] Implement `web/src/components/consent/capabilitySelection.ts` as the pure module for every derived view of data-model.md § Derived views (FR-002–FR-006)
- [ ] T064 [US1] Rewrite `web/src/components/consent/PermissionSetsList.tsx` with the global Read-only mode `Switch` and the Partly `Badge`, and `PermissionSetCard.tsx` with the preset `SegmentedControl`, the design-system include `Switch`, the Keeps write access badge and sentence, and no service chips or per-service switches (FR-001–FR-003, FR-005, D6, D7)
- [ ] T065 [US1] Derive Connect Your Accounts and the Approve gate from the selection in `web/src/pages/AgentGrantDetailPage.tsx`, start first consent at each set's Full preset with mandatory capabilities locked, and post the explicit-ID form for every included set (FR-004, FR-006, US1.1)
- [ ] T066 [US1] Store and restore the capability selection instead of the included-service map in `saveConsentSelections` and `loadConsentState` in `web/src/services/storage/session.ts` (research R10)
- [ ] T067 [US1] Run `npm --prefix web run lint`, `npm --prefix web test -- --run` and the US1 E2E scenarios (`ginkgo -v ./tests/e2e/frontend/ --label-filter='capability-selection'`) and confirm US1.1–US1.5 pass with screenshots for States A, B and D (SC-001, SC-002, SC-004)

**Checkpoint**: Read-only mode works end to end; US1.1–US1.5 green.

---

## Phase 4: User Story 2 - Choose Individual Capabilities Inside a Permission Set (Priority: P1)

**Goal**: Users choose capabilities under group headings; the row shows Custom when the selection matches neither preset; hand-checked presets are stored like the preset.

**Independent Test**: Expand Google Workspace, add *Create and edit events* to the read-only preset, approve, and verify four stored IDs (US2.1–US2.4 E2E).

### Tests for User Story 2 ⚠️

- [ ] T068 [P] [US2] Extend `web/src/components/consent/PermissionSetCard.test.tsx` for the expanded row: `h4` group headings in set order, one `Checkbox` per offered capability, the locked mandatory capability described as "Required by this agent", Custom badge, and hand-checked presets deriving Read-only or Full (FR-001, FR-003, US2.1–US2.3)
- [ ] T069 [P] [US2] Extend `web/src/components/consent/requestedServiceGate.test.ts` and `RequestedServiceGroup.test.tsx`: the Save gate unions `covering_capabilities[].supplied_required_scopes` over checked capabilities in included covering sets, and the group heading still names the requested service (research R9, D4)
- [ ] T070 [P] [US2] Add covering-capability tests to `internal/domain/consent/service_requested_services_test.go` and `internal/domain/servicescope/evaluate_test.go`: per-capability `supplied_required_scopes` by the `ForIncludedServices` contribution rule, and `validateRequestedServices` evaluating the resolved selection (`data-model.md` `CoveringCapability.CapabilityID`, `CoveringCapability.SuppliedRequiredScopes`; research R9)

### Implementation for User Story 2

- [ ] T071 [US2] Compute covering capabilities in `internal/domain/servicescope/evaluate.go` and `internal/domain/consent/requested_services.go`, and render `covering_capabilities` in the requested-services coverage of `internal/adapters/http/handlers/consent/agent_detail_handler.go` (`data-model.md` `CoveringCapability.CapabilityID`, `CoveringCapability.SuppliedRequiredScopes`; research R9, D1)
- [ ] T072 [US2] Add the expanded row to `web/src/components/consent/PermissionSetCard.tsx`: `Accordion` expand control ("Show what {preset} includes" / "Hide details"), group headings, capability checkboxes with locked mandatory entries, and the Custom badge (FR-001, FR-003, US2.1, US2.2)
- [ ] T073 [US2] Apply the capability-level Save gate in `web/src/components/consent/requestedServiceGate.ts` and keep the requested-service heading in `RequestedServiceGroup.tsx` (research R9, D4)
- [ ] T074 [US2] Run the web tests and the US2 E2E scenarios and confirm US2.1–US2.4 pass with the State C screenshot (SC-004)

**Checkpoint**: Per-capability choice works; US2.1–US2.4 green.

---

## Phase 5: User Story 3 - Withheld Capabilities Are Denied at the Gateway (Priority: P1)

**Goal**: The narrowed grant reaches the upstream token and policy, so tools behind withheld capabilities are denied. No ExtProc change (plan.md step 5).

**Independent Test**: With the ExtProc E2E suite and Feature 1's sample policy, exchange a token for the US2.2 grant and send `calendar_create_event` and `drive_share_file`.

### Tests for User Story 3 ⚠️

- [ ] T075 [P] [US3] Add a narrowed-grant case to `internal/domain/tokenexchange/evaluation_test.go`: for the US2.2 explicit IDs, the requested Google scopes are `calendar.readonly calendar.events drive.readonly chat.messages.readonly` capped by the service-requirement ceiling, and `granted_capabilities` holds the four references sorted by canonical ID (US3.1, US3.3, SR-001)

### Implementation for User Story 3

- [ ] T076 [US3] Correct `internal/domain/tokenexchange/` only if T075 fails after Phase 2.5, keeping the permit, OPA input and token-exchange response shapes unchanged (API-002, SR-001)
- [ ] T077 [US3] Run `ginkgo -v --label-filter='capability-selection && grant-context' ./tests/e2e/` and `--label-filter='capability-selection'` and confirm US3.1–US3.3 pass, with every mapped tool of a withheld capability denied and every granted one allowed (SC-003, quickstart.md § 3)

**Checkpoint**: Enforcement verified at the gateway; US3.1–US3.3 green.

---

## Phase 6: User Story 4 - Review and Change a Delegation (Priority: P2)

**Goal**: A delegation detail at `/delegations/:agentId` summarises granted and withheld capabilities by group, shows connected accounts, and **Change permissions** reopens the consent screen as left (D5).

**Independent Test**: Approve the US2.2 grant, open it from My Agent Delegations, then choose Change permissions (US4.1, US4.2 E2E).

### Tests for User Story 4 ⚠️

- [ ] T078 [P] [US4] Write `web/src/components/consent/DelegationSummary.test.tsx`: per set, the derived preset, group lines of granted capabilities, the "Not granted" line of withheld capabilities, and a separate connected-accounts list (FR-007, US4.1)
- [ ] T079 [P] [US4] Write `web/src/pages/DelegationDetailPage.test.tsx`: loads agent detail and grant, renders validity, Revoke All Access and Change permissions navigating to `/agents/:agentId` (FR-007, D5)
- [ ] T080 [P] [US4] Extend `web/src/pages/ConsentOverviewPage.test.tsx` and `web/src/components/consent/DelegationCard.test.tsx` so a card links to `/delegations/:agentId`, and `web/src/pages/AgentGrantDetailPage.test.tsx` so the screen rebuilds checkboxes, presets, Custom and Partly from `capability_selections` (US4.2, D5)

### Implementation for User Story 4

- [ ] T081 [P] [US4] Implement `web/src/components/consent/DelegationSummary.tsx` (State E body) using the derived views of `capabilitySelection.ts` (FR-007)
- [ ] T082 [US4] Implement `web/src/pages/DelegationDetailPage.tsx` with revoke and Change permissions, add the `/delegations/:agentId` route in `web/src/App.tsx`, and link the cards in `web/src/pages/ConsentOverviewPage.tsx` and `web/src/components/consent/DelegationCard.tsx` (FR-007, D5)
- [ ] T083 [US4] Rebuild the selection from `capability_selections` in `web/src/pages/AgentGrantDetailPage.tsx` (US4.2, FR-007)
- [ ] T084 [US4] Run the web tests and the US4 E2E scenarios, including the migrated `revoke_grant_flow_test.go`, and confirm US4.1–US4.2 pass with the State E screenshot (SC-004)

**Checkpoint**: Review and change work; US4.1–US4.2 green.

---

## Phase 7: User Story 5 - A Grant Follows Later Changes to the Agent as Alice Chose (Priority: P2)

**Goal**: Full intent widens with the agent's entry; a fixed list does not; a fixed list lacking a newly mandatory capability fails closed; a new unconnected service waits for a login.

**Independent Test**: Approve at Full and at Read-only for two users, change the agent's entry through the Admin API, then exchange tokens and open the delegation detail (US5.1–US5.4 E2E).

### Tests for User Story 5 ⚠️

- [ ] T085 [P] [US5] Add `MissingMandatory` table tests to `internal/domain/capability/rules_test.go` (FR-012)
- [ ] T086 [P] [US5] Add `FirstMissingMandatoryCapability` tests to `internal/domain/servicescope/grant_coverage_test.go`: explicit entries lacking a newly mandatory capability yield `CoveragePermissionSetMissing`; Full entries never trip it (FR-011, FR-012, research R7)
- [ ] T087 [P] [US5] Add a case to `internal/domain/tokenexchange/grant_resolver_test.go` and `service_diagnostic_test.go`: the failure maps to `access_denied` with detail `grant_permission_set_missing`, the consent `error_uri` and `Diagnostic.WithCapability` set to the missing ID (FR-012, contracts/observability.md § Diagnostics)
- [ ] T088 [P] [US5] Add cases to `internal/domain/consent/check_test.go`, `internal/domain/oauth2/service_test.go` and `internal/domain/impersonation/service_test.go`: `CheckConsent` returns `ConsentMandatoryCapabilityMissing` after the undeclared check; OAuth2 authorize sends the user to consent; impersonation treats it as consent required (FR-012, research R7, D3)
- [ ] T089 [P] [US5] Extend `web/src/components/consent/DelegationSummary.test.tsx`: an explicit entry equal to Full shows **Full** with the note "Fixed at approval. New capabilities need your approval", the same entry after an added capability shows **Custom** with it under "Not granted", and a service without a connection shows "Not connected" with a Login action (FR-007, US5.2, US5.4)

### Implementation for User Story 5

- [ ] T090 [US5] Implement `MissingMandatory(effective, ids)` in `internal/domain/capability/rules.go` (data-model.md § Pure rules, FR-012)
- [ ] T091 [US5] Implement `FirstMissingMandatoryCapability` in `internal/domain/servicescope/grant_coverage.go` and treat it in `Cover` like a stale capability (FR-012, research R7)
- [ ] T092 [US5] Map the missing-mandatory coverage result in `resolveGrantCoverage` in `internal/domain/tokenexchange/grant_resolver.go` to the existing stale-capability response with `WithCapability`; the broker never adds the capability to the grant (FR-012)
- [ ] T093 [US5] Add `ConsentMandatoryCapabilityMissing` to `ConsentReason` in `internal/ports/oauth2.go`, return it from `CheckConsent` in `internal/domain/consent/check.go`, and handle it like `ConsentPermissionSetUndeclared` in `internal/domain/oauth2/service.go` and `internal/domain/impersonation/service.go` (FR-012, D3)
- [ ] T094 [US5] Add the "Fixed at approval" note and the "Not connected" Login action, reusing the consent page's login flow, to `web/src/components/consent/DelegationSummary.tsx` (FR-007, FR-013, US5.2, US5.4)
- [ ] T095 [US5] Run the unit, web and US5 E2E scenarios and confirm US5.1–US5.4 pass with the `consent_capabilities_fixed_full_note.png` screenshot (FR-011–FR-013, quickstart.md §§ 3–4)

**Checkpoint**: All user stories independently functional; US5.1–US5.4 green.

---

## Feature-Specific Finishing Work

- [ ] T096 [P] Update `docs/concepts/delegation-and-consent.md` for end users: Read-only mode, presets and Custom, Full intent (including that Full grants pick up capabilities an operator adds later), the delegation detail and Change permissions; keep claims within SR-002 (plan.md § End-User Docs, SR-002, SR-004)
- [ ] T097 Move the ADR from T004 to Accepted after final review, and reconcile it with the implementation (Principle II, D8)
- [ ] T098 Run `just telemetry-doc` and commit `docs/reference/telemetry.md` if it changed (AGENTS.md Development Workflow, contracts/observability.md)

---

## 🔒 Phase N: Constitution Compliance Verification [MANDATORY COMPLIANCE SECTION]

**Purpose**: Verify constitution requirements and feature-scope compliance.

### Design Phase Verification

- [ ] T099 Verify every task traces to an approved requirement, scenario, plan decision or binding constraint (Feature Scope)
- [ ] T100 Verify Read-only Mode, Capability Preset and Full Intent are in the `ARCHITECTURE.md` glossary and revised terms match the root `AGENTS.md` glossary (Principle V)
- [ ] T101 Verify no configuration change, so no `examples/config/` or `examples/config/README.md` entry is needed, and the PR records it (Principle VII)
- [ ] T102 Verify `api/enduser/openapi.yaml` 2.3.0 documents every change of contracts/enduser-api.md (Principles IV, X)
- [ ] T103 Verify the PR references the stakeholder confirmation of D1–D9 (Principle X)
- [ ] T104 Verify migration `058` and its design are documented (Principle IX)
- [ ] T105 Verify the design-system review was completed and `SegmentedControl` is the only new universal component (Principle XI)
- [ ] T106 Verify spec.md links concrete journeys for every user-facing flow, with HTTP exchanges, Wireloom sources, rendered SVGs and policy inputs matching the contracts (Principle XIV)
- [ ] T107 Verify E2E tests exist in `tests/e2e/` for US1.1–US5.4, were written before implementation with realistic expectations, and contain no placeholder failures, `XIt`/`PIt`/`Skip()` or red-phase comments (Principle XIII)
- [ ] T108 Verify Playwright tests were added or migrated in `tests/e2e/frontend/` and screenshots captured for States A–E and US5.2 (Principle XIII, SC-004)
- [ ] T109 Verify the observability contract holds: no new span, attribute or metric; audit events record Full intent (Principle XV, SR-004)

### Implementation Phase Verification

**Feature Scope**:
- [ ] T110 Verify unrelated remediation is excluded and user-approved issue URLs appear only under Future Work

**API & Documentation** (Principles IV, X):
- [ ] T111 [P] Verify the handlers match OpenAPI 2.3.0 exactly, including every `400` row (contract test T013 green)
- [ ] T112 [P] Verify `docs/api/enduser-api.md` and `docs/reference/api.md` describe 2.3.0 and the deprecation

**Architecture & Documentation** (Principle II):
- [ ] T113 Verify `ARCHITECTURE.md` reflects the grant entry shape, the view and the API version
- [ ] T114 [P] Verify the ADR is Accepted, named `YYYYMMDD-HHMMSS-consent-capability-selection.md`, referenced by full file stem, and agrees with the code

**Configuration** (Principle VII):
- [ ] T115 [P] Verify no broker or ExtProc configuration and no Helm value changed

**Database & Persistence** (Principle IX):
- [ ] T116 [P] Verify migration `058` follows sequential numbering after `057`, is atomic in both directions, and lists explicit columns
- [ ] T117 [P] Verify the migration integration tests (apply, refused down, round trip, Go/SQL parity) pass
- [ ] T118 [P] Verify the PostgreSQL repository paths that read the view and the `full` member are integration-tested, and the memory adapter has parity

**Security** (Principles I, III):
- [ ] T119 Verify every invalid selection fails closed without widening, Full intent arises only from a Full marker or a Full-equal selection, and a missing mandatory capability fails closed (SR-003, FR-012)
- [ ] T120 [P] Verify no cryptography was added
- [ ] T121 [P] Verify grant audit events log Full intent as such, following `coding-standards/LOGGING.md` (SR-004)

**Coding Standards** (Principle XV):
- [ ] T122 Verify added or modified code follows each applicable standard in `coding-standards/` and its review checklist
- [ ] T123 Verify the required tests exist (Full-intent logging, `TestLoggedPrincipalsAreTyped`)
- [ ] T124 Verify no automated standard check is disabled or suppressed

**Architecture Patterns** (Principle VI):
- [ ] T125 Verify the selection rules and Full resolution live only in `internal/domain/capability/rules.go`, `consent.Service` enforces the selection invariants, handlers only decode and render, and `GroupNames` is wired in `internal/app/builder.go`

**Testing** (Principle VIII):
- [ ] T126 Verify unit tests were written first in red-green cycles and drive the design
- [ ] T127 Verify tests changed minimally during implementation
- [ ] T128 Verify unit, integration and Vitest suites cover every rule, resolution path and derived view
- [ ] T129 Verify no Bash script validates code correctness

**E2E Acceptance Testing** (Principle XIII):
- [ ] T130 Verify each `It()` maps to exactly one scenario and carries a comment reference to it, in a `Describe` → `Context` → `It` hierarchy following `tests/e2e/README.md`
- [ ] T131 Verify E2E tests changed minimally during implementation (fixture adjustments only) and turned green
- [ ] T132 Run the full E2E suite: `just test-e2e` (backend, ExtProc and frontend; all must pass)

**Frontend** (Principle XI):
- [ ] T133 Verify the consent components use design-system primitives and semantic tokens with no custom CSS bypassing tokens
- [ ] T134 Verify `SegmentedControl` has a Storybook story with no a11y addon violations
- [ ] T135 Verify WCAG 2.1 AA: contrast, the Partly description, announced locked checkboxes and keyboard operation of every control

**Full gate**:
- [ ] T136 Run `just verify` (quickstart.md § 6, CONTRIBUTING.md)

---

## Dependencies & Execution Order

### Phase Dependencies

- **Phase 0** (T001–T002): first, committed separately.
- **Phase 1** (T003): no dependencies.
- **Phase 2** (T004–T032): after Phase 0. Sub-phases 2a–2g can proceed in parallel. T014 (stakeholder confirmation) gates every later phase.
- **Phase 2.5** (T033–T055): after Phase 2. Blocks all user stories.
- **US1** (T056–T067), **US2** (T068–T074), **US3** (T075–T077): after Phase 2.5. US2 extends `PermissionSetCard.tsx` from US1 (T064 before T072). US3 is independent of the SPA.
- **US4** (T078–T084): after Phase 2.5; uses `capabilitySelection.ts` from T063.
- **US5** (T085–T095): after Phase 2.5; T094 extends `DelegationSummary.tsx` from T081. The backend part (T085–T093) is independent of US1–US4.
- **Finishing** (T096–T098) and **Phase N** (T099–T136): after all stories.

### User Story Dependencies

- **US1 (P1)**: Phase 2.5 only.
- **US2 (P1)**: Phase 2.5; shares `PermissionSetCard.tsx` with US1.
- **US3 (P1)**: Phase 2.5 only.
- **US4 (P2)**: Phase 2.5; reuses `capabilitySelection.ts` (US1).
- **US5 (P2)**: Phase 2.5 for the backend; US4 for the delegation-detail UI.

### Within Each Story

Tests first and failing, then domain rules, services, adapters, handlers, and finally the SPA.

---

## Parallel Examples

```bash
# Phase 2.5 tests (different files):
Task: "T033 UserGrant.Validate tests in internal/domain/storage/user_grant_test.go"
Task: "T034 rules tests in internal/domain/capability/rules_test.go"
Task: "T041 handler tests in internal/adapters/http/handlers/consent/"
Task: "T043 PostgreSQL Full-intent cases in internal/adapters/storage/postgres/user_grants_test.go"

# User Story 1 tests:
Task: "T056 capabilitySelection.test.ts"
Task: "T057 SegmentedControl.test.tsx"
Task: "T059 AgentGrantDetailPage.test.tsx"

# User Story 5 backend tests:
Task: "T085 MissingMandatory tests"
Task: "T088 CheckConsent, oauth2 and impersonation tests"
```

---

## Implementation Strategy

### MVP First (User Story 1)

1. Phase 0 refactor in its own commit.
2. Phase 2 design, with stakeholder confirmation (T014).
3. Phase 2.5 backend: storage, resolution, selection, 2.3.0 handlers.
4. Phase 3 (US1): Read-only mode on the consent screen. Stop and validate US1.1–US1.5.

### Incremental Delivery

1. Add US2 (per-capability choice) and US3 (enforcement verification): all P1 scenarios green.
2. Add US4 (delegation detail and Change permissions).
3. Add US5 (fail closed on a newly mandatory capability, fixed-at-approval note, Not connected).
4. Finishing documentation, ADR acceptance, Phase N, then `just verify`.

---

## Notes

- [P] tasks touch different files and depend on no incomplete task.
- Commit after each task or logical group; Phase 0 stays a separate commit.
- ExtProc code, the Admin API, the permit and the token-exchange response do not change (API-002).

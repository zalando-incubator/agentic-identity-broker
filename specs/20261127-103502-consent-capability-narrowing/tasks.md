---

description: "Task list for read-only mode and capability-level consent"
---

# Tasks: Read-Only Mode and Capability-Level Consent

**Input**: Design documents from `specs/20261127-103502-consent-capability-narrowing/`

**Prerequisites**: [plan.md](plan.md), [spec.md](spec.md), [research.md](research.md), [data-model.md](data-model.md), [contracts/](contracts/), [quickstart.md](quickstart.md)

**Tests**: Per Constitution Principle VIII, automated tests are mandatory and written first. Each implementation phase starts with its tests. E2E tests for every acceptance scenario are written in Phase 2f.

**Organization**: Tasks are grouped by user story. US1–US3 are P1 and US4–US6 are P2.
The shared backend is foundational, because every story reads or writes it: Full intent storage and resolution, selection validation, read models, End-User API 2.6.0, and the agent's Consent Granularity with Admin API 4.3.0.
The story phases then add the capability screen, enforcement checks, the delegation detail, the fail-closed rule and the per-agent rollout.

## Format: `[ID] [P?] [Story] Description`

- **[P]**: Can run in parallel (different files, no dependencies on incomplete tasks)
- **[Story]**: User story label (US1–US6)
- Requirement, scenario, decision (D1–D11 in plan.md) and research (R1–R16) references in parentheses give each task's traceability
- Constrained fields cite `data-model.md` and their exact `Entity.field`

## 🔒 Feature Scope [MANDATORY]

- Every task cites an approved requirement or acceptance scenario of `spec.md`, a plan decision, or a binding constraint applicable to the affected path. Tasks include only the work that makes that path functional, secure and compliant.
- If a finding blocks safe or compliant delivery, only the minimum necessary correction is included. For unrelated findings, ask the user before filing an issue, and record only user-approved issue URLs in the non-checkbox Future Work note below.
- Expanding scope requires explicit user approval and updates to `spec.md` and `tasks.md` before implementation. The per-agent Consent Granularity (User Story 6) was approved by the user on 2026-12-05 and is reflected in both.

**Future Work** (not tasks): the user approved filing the pre-existing findings of research.md § Deferred findings as issues:

- https://github.com/zalando-incubator/agentic-identity-broker/issues/646: the agent-detail response does not match the end-user OpenAPI (field casing, `available_services`, `service_requirements`)
- https://github.com/zalando-incubator/agentic-identity-broker/issues/647: the design-system `Checkbox` claims indeterminate support it does not implement
- https://github.com/zalando-incubator/agentic-identity-broker/issues/648: the empty-object grant revoke documented in the end-user OpenAPI is not implemented

**Implementation gate**: Principles IV and X require stakeholder confirmation of D1–D11 (T016) before any task after Phase 2 starts. The maintainer confirmed D1–D11 on 2026-12-05.

---

## Phase 0: Pre-implementation Refactoring

**Purpose**: Give Full intent resolution one owner before feature work (plan.md, Design and Implementation Approach step 1; research R2). Commit this phase separately, ahead of the feature commits.

- [X] T001 Move `effectiveWithinRequirements` from `internal/domain/consent/service.go` into `internal/domain/capability/rules.go` as exported `EffectiveWithinRequirements(agent, set, agentEntry, defs)`, unchanged in behavior, update its callers in `internal/domain/consent/`, and move its existing tests into `internal/domain/capability/rules_test.go` (research R2, data-model.md § Pure rules)
- [X] T002 Run `just check` and `just test` and confirm that no existing test changed beyond the import move; commit as a behavior-neutral refactor (Phase 0 review discipline)

**Checkpoint**: Refactor committed on its own, all existing tests pass, no behavior change.

---

## Phase 1: Setup (Shared Infrastructure)

**Purpose**: Confirm the toolchain and feature selection. The feature adds no dependency (plan.md, Technical Context).

- [X] T003 Confirm `.specify/feature.json` selects `specs/20261127-103502-consent-capability-narrowing`, that the branch contains the capability model (migrations `055`–`057`, `internal/domain/capability/`), and that `just install-tools` provides Ginkgo and the Wireloom renderer (plan.md, Summary)

---

## 🔒 Phase 2: Design Preconditions (Blocking Prerequisites) [MANDATORY]

**Purpose**: Complete domain, configuration, API, database, design-system, spec-journey, E2E and observability design before implementation.

**⚠️ CRITICAL**: No implementation code (Phase 2.5 onward) can begin until this phase is complete and T016 records stakeholder confirmation.

### Phase 2a: Domain Model & Glossary [MANDATORY]

**Constitution Reference**: Principles II, V

- [X] T004 Create `adrs/<UTC YYYYMMDD-HHMMSS>-consent-capability-selection.md` with status Proposed. It records:
      - the Full intent marker and its resolution rule, which replaces the marker sketch of ADR `20261127-190555-capability-model` § 4;
      - the SR-004 exception, with its two authorizing acts (an agent-entry change, and a capability added to a set that an agent entry without a capability list uses), their audit records, and audit of Full intent;
      - that the Grant Context grant version (ADR `048-authzen-delegation-pip`) versions the stored grant, not its resolution, and why scope-set binding keeps result reuse safe (research R12);
      - the FR-012 fail-closed rule;
      - End-User API 2.6.0, with the permanently kept service-array form, the capability views as the authoritative ones, and the mixing rule;
      - the SPA route `/delegations/:agentId` as an addition to the canonical routes of ADR `035-root-mounted-spa`, opened for `capabilities` agents only;
      - the per-agent Consent Granularity, its derivation rule, Admin API 4.3.0, migration `063`, and FR-015;
      - that switching an agent back to `services` is the operator's responsibility, with no warning or block, although approving again there can include capabilities the user withheld;
      - the guarded `062` down migration, with its remediation (revoke affected grants or have users approve again) as upgrade notes;
      - the SR-002 bound on consent-screen claims;
      - that `{"full": true}` and a Full-equal capability list both store Full intent while the included-service form never does (FR-015), the one place where the request form decides whether a grant widens later.
      Keep the word "narrow" out of the ADR's terms, because the glossary reserves Narrowing for Service Accounts.
      It extends the capability-model ADR and supersedes in part its § 4 marker sketch and its "until #580" limit on the included-service form (research R5, R10, R11, R12, R16, SR-002, SR-004, D2, D3, D5, D10, D11)
- [X] T005 [P] Update `ARCHITECTURE.md`:
      - add Read-only Mode, Capability Preset, Full Intent, Consent Granularity, Offered Capability and Capability Selection to the glossary;
      - revise GrantedPermissionSetEntry: explicit IDs or Full intent, never both, and `grant_permission_set_missing` also fires when an explicit entry lacks a now-mandatory capability;
      - keep Effective Capability unchanged and add Offered Capability, the within-requirements form owned by `EffectiveWithinRequirements` that consent, the presets and Full intent use;
      - add Capability Selection, distinct from permission-set inclusion (Grant Coverage, `not_selected`) and from the SPA's preserved consent selection, and add Delegation as the user-facing name of a UserGrant;
      - revise Candidate Usability: on the capability screen a candidate is the contribution of the selected capabilities;
      - define the Full preset (a screen state) and Full Intent (the stored widening contract) as separate entries;
      - revise Capability: `read_only` stays unverified, but Read-only Mode now acts on it, and Read-only Mode withholds optional write capabilities only, so mandatory ones that write stay granted;
      - add the agent's Consent Granularity to the agent description;
      - describe the replaced `user_grant_included_services` view;
      - set the End-User API version to 2.6.0 and the Admin API version to 4.3.0.
      (data-model.md § Glossary, plan.md § Constitution Check)
- [X] T006 [P] Update the root `AGENTS.md`: add the new ADR row to the ADR Decision Index by its full file stem, and add or revise the Domain Glossary rows to match T005 (Principle V; AGENTS.md ADR naming rule)
- [X] T007 Document the invariants in the ADR from T004:
      - an entry holds exactly one form (`data-model.md` `GrantedPermissionSetEntry.Full`, `GrantedPermissionSetEntry.GrantedCapabilityIDs`);
      - Full resolves at read time for every reader, and a resolved Full entry can never be undeclared or stale while its set is declared;
      - a missing mandatory capability in an explicit entry fails closed;
      - no migration converts explicit entries;
      - only the capability form produces Full intent;
      - the Consent Granularity never changes grant meaning (`data-model.md` `Agent.ConsentGranularity`);
      - every reader sees resolved entries through `consent.Service.VerifyAgentAccess` or `servicescope.Evaluator.Evaluate`, and no resolved copy is ever written back.
      (FR-004, FR-011, FR-012, FR-015, FR-016, research R1, R2, R7, R16)

**Checkpoint**: ADR Proposed, glossary and architecture updated.

### Phase 2b: Configuration Design [MANDATORY]

**Constitution Reference**: Principle VII

- [X] T008 Confirm that the feature adds no configuration parameter. The Consent Granularity is agent data, not configuration. So `internal/ports/config.go`, `docs/configuration.md`, `examples/config/`, `configs/` and `charts/agentic-identity-broker/` do not change. Record the confirmation in the PR description (research R14, R16, plan.md § Constitution Check)

**Checkpoint**: No configuration, example or Helm change, confirmed.

### Phase 2c: API Design [MANDATORY]

**Constitution Reference**: Principles IV, X

- [X] T009 Update `api/enduser/openapi.yaml` from `2.3.0` to `2.6.0` per [contracts/enduser-api.md](contracts/enduser-api.md) §§ 1–3:
      - the required agent-detail member `consent_granularity`;
      - `PermissionSetWithRequirement.capabilities` and the `CapabilityOffer` schema;
      - `CoveringPermissionSet.covering_capabilities`;
      - the `oneOf` grant-request value, with the array form kept (not deprecated) and the new `CapabilitySelection` schema;
      - the required `UserGrant.capability_selections`;
      - the `400 invalid capability selection` error with its example.
      (API-001, API-003, FR-008–FR-010, FR-015, FR-016, D1)
- [X] T010 [P] Update `api/admin/openapi.yaml` from `4.0.0` to `4.3.0` per [contracts/admin-api.md](contracts/admin-api.md): the `ConsentGranularity` schema, the optional member on `AgentCreateRequest` and `AgentUpdateRequest`, the required member on `Agent`, the row in the reconcile `PUT /api/agents` field policy table, the `PUT /api/agents/{agent-id}` update semantics, and the two Journey 5 examples (FR-014, API-002, D10)
- [X] T011 [P] Update `docs/api/enduser-api.md` with a 2.6.0 section: `consent_granularity` in the agent detail, capability offers, both request forms and the mixing rule, FR-015, `capability_selections`, `covering_capabilities`, and the two `400` rows (API-001, contracts/enduser-api.md §§ 1–3)
- [X] T012 [P] Add the `invalid capability selection` error value and the Admin API 4.3.0 agent member `consent_granularity` to `docs/reference/api.md` (contracts/enduser-api.md § 2, contracts/admin-api.md)
- [X] T013 [P] Change `tests/integration/incremental_authorization_contract_test.go` to assert `info.version` `2.6.0` (contracts/enduser-api.md § 5)
- [X] T014 [P] Create `internal/adapters/http/handlers/consent/capability_selection_shapes_test.go`, replacing the capability-model pin in `capability_shapes_test.go` that grant responses never carry capability IDs. It asserts:
      - the 2.6.0 key sets of `UserGrant` (with `capability_selections`), the agent detail (with `consent_granularity`), `CapabilityOffer` and `CoveringPermissionSet`;
      - the decoding of `CapabilitySelection`, including every `400` row of contracts/enduser-api.md § 2.
      (contracts/enduser-api.md § 5, US2.4)
- [X] T015 [P] Add Admin contract tests to `internal/adapters/http/handlers/admin/agents_handler_test.go` and `agents_reconcile_test.go`:
      - the derived value for a definition with and without capability lists;
      - the explicit value;
      - re-derivation when a `PUT` omits the member;
      - `400 validation failed` for `null` and unknown values;
      - the `Agent` response key set with `consent_granularity`.
      (contracts/admin-api.md §§ 2, 5, FR-014; `data-model.md` `Agent.ConsentGranularity`)
- [X] T016 Obtain and record stakeholder confirmation of D1–D11 in plan.md § Stakeholder decisions and the PR description. Spec FR-001 and SC-002 already state the D4 exception for requested-service group headings. If D4 is not approved, remove that exception from FR-001 and SC-002, the heading from T082 and T086, and the allowance from T030 before Phase 2.5 starts. Likewise, spec FR-003, FR-008, FR-011 and the Domain Model already bound Full by the agent's service requirements (D2); if D2 is not approved, revise them, data-model.md § Pure rules and T040 together (Principles IV, X; research R9; plan.md gate)

**Checkpoint**: OpenAPI 2.6.0 and Admin 4.3.0 designed, contract tests red, D1–D11 confirmed.

### Phase 2d: Database Design [MANDATORY]

**Constitution Reference**: Principle IX

- [X] T017 Create `migrations/062_user_grant_intent.up.sql` and `.down.sql` per [contracts/migration-062.md](contracts/migration-062.md):
      - up replaces `user_grant_included_services` with the two-branch view and rewrites no data;
      - down raises a count-only exception while any `granted_permission_sets` element has `"full": true`, and otherwise restores the `057` view exactly;
      - both are atomic, with no `-- migrate:no-transaction` and explicit columns.
      (DB-001, FR-004, FR-011, research R3, R4, D2; `data-model.md` `GrantedPermissionSetEntry.Full`)
- [X] T018 [P] Write `tests/integration/migrations/grant_intent_migration_test.go` with:
      - `TestMigration062KeepsExplicitGrants`;
      - `TestMigration062ViewResolvesFullIntent`, a Go/SQL parity test against `capability.IncludedServices(capability.ResolveGrantEntries(…))` for an entry with a capability list, one without, service requirements that exclude a capability's service, an undeclared set, and a capability added to a set whose agent entry lists none (US5.5);
      - `TestMigration062DownRefusesFullIntent`;
      - `TestMigration062DownUpRoundTrip`.
      (contracts/migration-062.md § Integration tests, DB-001)
- [X] T019 Create `migrations/063_agent_consent_granularity.up.sql` and `.down.sql` per [contracts/migration-063.md](contracts/migration-063.md): add the column, backfill it with the derivation rule, then set `NOT NULL` and the `CHECK`. Down drops the column. Both are atomic (DB-002, FR-014, D10; `data-model.md` `Agent.ConsentGranularity`)
- [X] T020 [P] Write `tests/integration/migrations/agent_consent_granularity_migration_test.go` with `TestMigration063DerivesExistingAgents` (Go/SQL parity against `agents.DeriveConsentGranularity`), `TestMigration063RejectsUnknownValues` and `TestMigration063DownUpRoundTrip` (contracts/migration-063.md § Integration tests, DB-002)
- [X] T021 [P] Document the schema changes in the ADR from T004 and the `ARCHITECTURE.md` storage section from T005: the `full` JSONB member, the replaced view, the refusing `062` down migration, and the `agents.consent_granularity` column (DB-001, DB-002, research R1, R16)

**Checkpoint**: Migrations `062` and `063` written and their tests red.

### Phase 2e: Frontend/Design System Review [MANDATORY IF FRONTEND]

**Constitution Reference**: Principle XI

- [X] T022 Review `web/src/design-system/docs/INDEX.md`, `DECISION_TREES.md`, `COMMON_MISTAKES.md` and `DESIGN_PRINCIPLES.md`, and confirm the component choices of research R10 for the capability screen:
      - `Switch` for the global switch and the optional-set include toggle, keeping the accessible name "Toggle {set}";
      - `Badge` for Partly, Custom and Keeps write access;
      - `Accordion` for the expand control;
      - `Checkbox` under `h4` group headings;
      - a new `SegmentedControl`.
      Confirm also that the new `CapabilitySetsList` and `CapabilitySetCard` leave `PermissionSetsList` and `PermissionSetCard` unchanged for the `services` screen (FR-002, FR-003, FR-005, FR-016, D6, D7)
- [X] T023 [P] Specify the `SegmentedControl` primitive for `web/src/design-system/components/inputs/SegmentedControl/`: radiogroup semantics, roving focus, arrow keys, CVA variants, semantic tokens only, and a Storybook story under `Design System/Inputs/SegmentedControl` (research R10, spec § Frontend/Design System Requirements)
- [X] T024 [P] Document the accessibility patterns:
      - the Partly badge linked to the switch through `aria-describedby`, as the equivalent of `aria-checked="mixed"`;
      - locked mandatory checkboxes described as "Required by this agent";
      - keyboard reachability of every control.
      List the semantic tokens for the success and warning accents of the wireframes (spec § Frontend/Design System Requirements, D6)

**Checkpoint**: Components chosen, one new primitive specified, accessibility patterns documented.

### Phase 2f: E2E Acceptance Test Design [MANDATORY]

**Constitution Reference**: Principles XIII, XIV

- [X] T025 Extend `tests/e2e/fixtures/capabilities.go` with the casts of spec § Concrete Example Journeys:
      - Workspace Assistant: eight capabilities in three groups with their UUIDs and canonical IDs, *View events* mandatory in the agent's entry;
      - Ops Copilot, created with `consent_granularity: capabilities`, including the mandatory-write *Slack Notifications* set, and *Acknowledge incidents* (`pagerduty-incidents-ack`) for US5.5;
      - Docs Helper, without capability lists;
      - *Manage spaces* (`google-chat-spaces`) and the Zoom capability (`zoom-meetings-join`);
      - a storage fixture that seeds an explicit eight-ID grant as stored before this feature.
      (US1–US6, plan.md § Test data)
- [X] T026 [P] Add capability and preset helpers to `tests/e2e/pages/consent_page.go`: global switch state and Partly badge, preset control, row state, expand, check and uncheck a capability, locked state, Keeps write access text, and Connect Your Accounts services. Keep `ExcludePermissionSetService` and `IsPermissionSetServiceExcluded` for the `services` screen (research R10, R15, D7)
- [X] T027 [P] Create `tests/e2e/pages/delegation_detail_page.go` for State E: set rows with preset state, group lines, the "Not granted" line, the "Fixed at approval" note, connected accounts with "Not connected" and Login, Revoke All Access, and Change permissions (US4, US5.2, US5.4, D5)
- [X] T028 Write `tests/e2e/consent_capability_selection_test.go` (`Label("capability-selection")`) with one `It()` each, titled as in plan.md § Testing Strategy, for US2.4 and US3.3. Assert real status codes, `error` values, stored grants through `GET …/grants`, and the scopes requested at the mock provider (Principle XIII)
- [X] T029 Extend `tests/e2e/capability_policy_journey_test.go` (`Label("grant-context")`, plus `capability-selection`) with one `It()` each for US3.1, US3.2, US5.1 and US5.5. Assert the OPA input `granted_capabilities` sorted by canonical ID, forwarding or denial before the MCP target, and the consent error URI. US5.1 also asserts that `GET …/grants` lists *Manage spaces* in the set's `capability_selections`. US5.5 adds the capability to the set through the Admin API without changing Ops Copilot, and asserts the `permissionset.permission_set.updated` record (US3.1, US3.2, US5.1, US5.5, SR-004, SC-003)
- [X] T030 Write `tests/e2e/frontend/capability_selection_test.go` (`Label("capability-selection")`) with one `It()` each for US1.1–US1.5, US2.1–US2.3, US4.1, US4.2, US5.2–US5.4, US6.1–US6.3 and US6.5.
      - Each test asserts the stored grant through `GET …/grants`.
      - Each capability-screen test asserts SC-002: no scope string anywhere on the permissions card, and no service name outside a requested-service group heading.
      - US5.3 posts the token exchange to `/oauth2/token` as `incremental_authorization_test.go` does and asserts `403 access_denied` with the consent `error_uri`, opens that URI, asserts *Create and edit events* checked and locked, approves, and asserts that the next exchange succeeds.
      - US5.4 asserts that exchange for Google succeeds, that exchange for Zoom returns `400 invalid_grant` with the session-recovery `error_uri`, and that the delegation detail lists Zoom as "Not connected" with a Login action.
      - US6.5 approves Docs Helper through the per-service screen, switches it to `capabilities` through the Admin API, asserts that the exchange is unchanged, and asserts that the capability screen rebuilds the selection from the stored IDs.
      - US1.4 asserts that the selection survives the PagerDuty login round trip.
      - US4.1 revokes from `/delegations/:agentId` after its assertions.
      - Screenshots go to `tests/e2e/screenshots/`, as listed in plan.md § Frontend Playwright and screenshots.
      (SC-002, SC-004, FR-012, FR-013, FR-016, research R15)
- [X] T031 [P] Write `tests/e2e/agent_consent_granularity_test.go` (`Label("capability-selection")`) with one `It()` for US6.4. Create Docs Helper through the Admin API, approve through the included-service form, add a capability to the set, and assert the stored explicit entries and that the added capability is neither requested nor in the policy input (FR-015)
- [X] T032 [P] Confirm that every existing Playwright test in `tests/e2e/frontend/` that drives the consent screen stays valid unchanged, including `permission_sets_frontend_test.go`, `selection_preservation_test.go`, `service_icons_test.go`, `revoke_grant_flow_test.go`, `consent_flow_test.go`, `incremental_authorization_test.go`, `cimd_consent_test.go`, `cimd_flow_test.go` and `csrf_grant_save_test.go`. They use agents without capability lists, so they derive `services`. Where a fixture lists capabilities, set `consent_granularity: services` explicitly instead of rewriting the test (research R15, D7)
- [X] T033 Review spec § Concrete Example Journeys against the scenarios and contracts:
      - each journey links its scenarios;
      - the HTTP exchanges match End-User 2.6.0 and Admin 4.3.0;
      - the Journey 1 and Journey 2 policy inputs match API-002;
      - `just render-wireframes specs/20261127-103502-consent-capability-narrowing/spec.md` reproduces `wireframes/state-{a,b,c,d,e}*.svg`.
      (Principle XIV)
- [X] T034 Verify that the E2E tests from T028–T031 fail semantically where they run locally: detailed expectations, no placeholder failures, no `XIt`/`PIt`/`Skip()` and no red-phase comments. Container-backed suites may first run in CI (Principle XIII)

**Checkpoint**: Every scenario US1.1–US6.5 has exactly one E2E `It()`, per-service tests stay valid, journeys reviewed.

### Phase 2g: Observability Design [MANDATORY IF TELEMETRY]

**Constitution Reference**: Principle XV

- [X] T035 Read `coding-standards/LOGGING.md` and `coding-standards/OPENTELEMETRY.md` and confirm [contracts/observability.md](contracts/observability.md):
      - no span, span attribute or metric changes;
      - `consent.grant.created`, `.updated` and `.revoked` serialize a Full entry as `{"permission_set_id", "full": true}`;
      - `agents.agent.created` and `.updated` gain the Consent Granularity fields;
      - FR-012 failures use the existing diagnostic with `capability_id`;
      - rejected selections are not logged.
      (SR-004, research R13, R16)
- [X] T036 [P] Write buffer-logger tests through `consent.NewService` in `internal/domain/consent/service_domain_event_test.go`. They assert that a `{"full": true}` selection and an explicit selection equal to Full both log `full: true` with no `granted_capability_ids`, that an included-service request equal to Full logs explicit IDs, and that `TestLoggedPrincipalsAreTyped` stays green (contracts/observability.md § Required tests, SR-004, FR-004, FR-015)
- [X] T037 [P] Write buffer-logger tests in `internal/domain/agents/service_test.go` asserting `consent_granularity` on `agents.agent.created`, and `consent_granularity` with `previous_observed_consent_granularity` on `agents.agent.updated` (contracts/observability.md, research R16)

**Checkpoint**: Audit behavior confirmed, logging tests red.

---

## Phase 2.7: Entity Boilerplate

Skipped (plan.md, Implementation Phase Overview). The feature adds no entity, port or route on the broker.

---

## Phase 2.5: Foundational Infrastructure

**Purpose**: Full intent storage and resolution in every reader, the agent's Consent Granularity, and the shared selection backend that every story uses.

**⚠️ CRITICAL**: No user story work can begin until this phase is complete.

### Tests (write first)

- [X] T038 [P] Add table tests in `internal/domain/storage/user_grant_test.go` for `UserGrant.Validate` and `ValidateForCreate` with both entry forms and every invalid combination, and for `Copy` copying `Full` (`data-model.md` `GrantedPermissionSetEntry.PermissionSetID`, `GrantedPermissionSetEntry.GrantedCapabilityIDs`, `GrantedPermissionSetEntry.Full`; research R1)
- [X] T039 [P] Add tests in `internal/domain/storage/agent_test.go`: `Agent.Validate` accepts only `services` and `capabilities`, and `Copy` copies `ConsentGranularity` (`data-model.md` `Agent.ConsentGranularity`; FR-014)
- [X] T040 [P] Add table tests in `internal/domain/capability/rules_test.go`:
      - `ValidateSelection`: empty, duplicate, outside effective, missing mandatory, valid;
      - `IsFullSelection`: set equality regardless of order;
      - `ValidateSelection` also rejects a listed capability that needs a service outside the agent's service requirements (FR-008, D2);
      - `ResolveGrantEntries`: an explicit entry is unchanged; Full with and without an agent capability list; Full with service requirements that exclude a capability's service; Full for a missing or undeclared set returns no IDs; set order.
      (FR-004, FR-008, FR-011, SR-003, research R2, R6)
- [X] T041 [P] Add cases to `internal/domain/servicescope/grant_coverage_test.go` and `evaluate_test.go`: `Cover`, `FirstUndeclaredCapability` and `FirstStaleCapability` over resolved Full entries, an undeclared Full entry, and a Full entry whose resolution drops a removed capability without failing closed. Add `internal/domain/servicescope/evaluator_test.go` cases asserting that `Evaluator.Evaluate` resolves a Full selection itself and passes an already resolved one through unchanged, and a Full-entry case to `internal/domain/oauth2server/service_scopes_safety_test.go` for refresh-scope narrowing (FR-011, research R2, spec Edge Cases "Operator removes a capability")
- [X] T042 [P] Add cases to `internal/domain/tokenexchange/grant_resolver_test.go` and `evaluation_test.go`: a Full entry is resolved before coverage checks, definitions are loaded before the undeclared check, and `project` lists the resolved capabilities in `granted_capabilities` without exposing the marker (FR-011, API-002, research R2)
- [X] T043 [P] Add cases to `internal/domain/consent/check_test.go` for `CheckConsent` with Full entries, including `ConsentIncludedSessionMissing` when Full resolves to a service without a session. Add `VerifyAgentAccess` cases to `internal/domain/consent/service_test.go`: a Full entry comes back resolved, the stored grant keeps `full: true`, and a later re-approval compares against the stored form (FR-011, FR-013, research R2, R8)
- [X] T044 [P] Add consent selection tests in `internal/domain/consent/service_test.go`:
      - the three forms of `SetSelection`, exactly one per entry (`data-model.md` `SetSelection.IncludedServiceIDs`, `SetSelection.Full`, `SetSelection.CapabilityIDs`);
      - validation runs before every existing check;
      - `ErrInvalidCapabilitySelection` names the set and the first offending ID;
      - capability-form IDs equal to Full are stored as Full intent, and `{full: true}` is always stored as Full intent;
      - Read-only and Custom selections are stored as explicit IDs;
      - an included-service request is stored as its derived explicit IDs, even when they equal Full, keeps capability-model FR-010 meaning, and its derived IDs go through `ValidateSelection`;
      - an omitted optional set has no entry, and an omitted mandatory set returns `ErrMissingMandatoryPS`;
      - `ValidateSubmission` and `validateRequestedServices` take included services from the resolved selection;
      - `grantMatchesRequest` treats re-approval of an unchanged Full selection as a no-op.
      (FR-004, FR-008, FR-009, FR-015, SR-003, research R6, R16; `data-model.md` `GrantedPermissionSetEntry.Full`)
- [X] T045 [P] Add read-model tests in `internal/domain/consent/service_read_model_test.go`. A capability that the agent entry does not list is never offered (FR-001, FR-010, FR-016, spec Edge Cases "A capability the agent entry does not list"). The tests cover:
      - `CapabilityOffer` per effective capability within requirements, in set order (`data-model.md` `CapabilityOffer.ID`, `CapabilityOffer.Name`, `CapabilityOffer.Description`, `CapabilityOffer.ReadOnly`, `CapabilityOffer.RequirementType`, `CapabilityOffer.GroupID`, `CapabilityOffer.GroupName`, `CapabilityOffer.ServiceIDs`);
      - `CapabilitySelectionView` with resolved IDs (`data-model.md` `CapabilitySelectionView.Full`, `CapabilitySelectionView.GrantedCapabilityIDs`);
      - the agent's Consent Granularity in the agent detail (`data-model.md` `Agent.ConsentGranularity`).
- [X] T046 [P] Add `GroupNames` tests in `internal/domain/capability/service_test.go`: names for the requested group IDs come from `CapabilityGroupRepository.Get` on a miss, a repeat request is served from the existing capability cache, and a group rename is visible after the group update's existing invalidation (data-model.md § Read models)
- [X] T047 [P] Add tests in `internal/domain/agents/service_test.go` and `reconcile_test.go`:
      - `DeriveConsentGranularity` returns `capabilities` when any entry lists capabilities, and `services` otherwise, including for no entries;
      - create and replace store an explicit value and derive an omitted one;
      - the reconcile no-op comparison includes the value, and a changed value is an update.
      (FR-014, research R16; `data-model.md` `Agent.ConsentGranularity`)
- [X] T048 [P] Add handler tests in `internal/adapters/http/handlers/consent/grants_handler_test.go` and `agent_detail_handler_test.go` (contracts/enduser-api.md §§ 1–3, data-model.md § Error mapping, US2.4):
      - both request forms decode;
      - mixed forms, an object with both, neither or an unknown member, and `full: false` are rejected with `400 invalid request`;
      - `ErrInvalidCapabilitySelection` maps to `400 invalid capability selection`;
      - `capability_selections`, `capabilities[]` and `consent_granularity` are rendered.
- [X] T049 [P] Add a Full-intent case to `internal/adapters/storage/memory/user_grants_test.go` for `CountAgentsByPrincipalAndServiceID` and `ListByPrincipalAndServiceID` (FR-011, research R3)
- [X] T050 [P] Add Full-intent cases to `internal/adapters/storage/postgres/user_grants_test.go` and `thirdparty_provider_test.go` (contracts/migration-062.md, research R3):
      - a `full` round-trip case;
      - `CountAgentsByPrincipalAndServiceID`;
      - `ListByPrincipalAndServiceID`;
      - the dependent-agents query of `thirdparty_provider.go`.
- [X] T051 [P] Add `consent_granularity` round-trip cases through `Create`, `Update` and every read path to `internal/adapters/storage/memory/agent_repository_test.go` and `internal/adapters/storage/postgres/agent_repository_test.go` (contracts/migration-063.md, DB-002; `data-model.md` `Agent.ConsentGranularity`)

### Implementation

- [X] T052 Add `Full bool` with JSON `full,omitempty` to `GrantedPermissionSetEntry` in `internal/domain/storage/user_grant.go`. Enforce the two-form invariant in `UserGrant.Validate` and `ValidateForCreate`, and copy the flag in `Copy` (`data-model.md` `GrantedPermissionSetEntry.PermissionSetID`, `GrantedPermissionSetEntry.GrantedCapabilityIDs`, `GrantedPermissionSetEntry.Full`; FR-004, research R1)
- [X] T053 Add the `ConsentGranularity` type and the `Agent.ConsentGranularity` field to `internal/domain/storage/agent.go`, with validation in `Validate` and copying in `Copy` (`data-model.md` `Agent.ConsentGranularity`; FR-014)
- [X] T054 Implement `ValidateSelection`, `IsFullSelection` and `ResolveGrantEntries` in `internal/domain/capability/rules.go` on top of `EffectiveWithinRequirements` (data-model.md § Pure rules; FR-004, FR-008, FR-011, SR-003)
- [X] T055 Resolve the selection inside `servicescope.Evaluator.Evaluate` in `internal/domain/servicescope/evaluator.go`, which already loads the sets and definitions, so `Cover`, `FirstUndeclaredCapability` and `FirstStaleCapability` see resolved entries for every Virtual Service Scope consumer, including refresh-scope narrowing in `internal/domain/oauth2server/service_scopes.go` (FR-011, research R2)
- [X] T056 Resolve grant entries in `internal/domain/tokenexchange/grant_resolver.go` and `evaluation.go` before coverage checks and before projection, loading definitions first in `resolveGrantCoverage` (FR-011, API-002, research R2)
- [X] T057 Return resolved entries from `consent.Service.VerifyAgentAccess` in `internal/domain/consent/service.go`, and resolve them in `consent.CheckConsent` in `internal/domain/consent/check.go`. Keep every grant write on the stored grant read from the repository (FR-011, FR-013, research R2, R8)
- [X] T058 Implement `GroupNames(ctx, []id.CapabilityGroupID)` in `internal/domain/capability/service.go` from the existing capability cache entries, with no second cache, declare the narrow `capability.GroupNames` interface, and inject it into `consent.Service` in `internal/app/builder.go` (data-model.md § Read models, Principle XII)
- [X] T059 Implement the per-set selection union in `internal/domain/consent/service.go` (FR-004, FR-008, FR-009, FR-015, SR-003, research R6):
      - `SetSelection` with exactly one form (`data-model.md` `SetSelection.IncludedServiceIDs`, `SetSelection.Full`, `SetSelection.CapabilityIDs`);
      - `ErrInvalidCapabilitySelection`, with validation before every existing check;
      - Full-equal storage as Full intent for the capability form only;
      - the IDs derived from the included-service form validated through the same `ValidateSelection`, so form-specific code only decodes and derives;
      - included services from the resolved selection;
      - `grantMatchesRequest` comparing stored forms.
- [X] T060 Implement the read models `CapabilityOffer` and `CapabilitySelectionView` and expose the agent's Consent Granularity in the agent-detail read model in `internal/domain/consent/service.go`. Compute `IncludedServices` and the grant response from resolved entries (`data-model.md` `CapabilityOffer.ServiceIDs`, `CapabilityOffer.RequirementType`, `CapabilitySelectionView.GrantedCapabilityIDs`, `Agent.ConsentGranularity`; FR-010, FR-016, API-001)
- [X] T061 Implement `DeriveConsentGranularity` in the `agents` domain. Apply it in `internal/domain/agents/service.go` and `reconcile.go` when the value is omitted on create or replace, include the value in the no-op comparison, and add `consent_granularity` and `previous_observed_consent_granularity` to the `agents.agent.created` and `.updated` records (FR-014, research R16, contracts/observability.md; `data-model.md` `Agent.ConsentGranularity`)
- [X] T062 Resolve Full entries in `grantReferencesService` in `internal/adapters/storage/memory/user_grants.go` through `capability.ResolveGrantEntries`. Give the memory `UserGrantRepository` `WithAgentRepository(ports.AgentRepository)` and `WithPermissionSetRepository(ports.PermissionSetRepository)`, and wire them in `newMemoryAdapter` in `internal/adapters/storage/factory.go` as the memory `PermissionSetRepository` is wired (FR-011, research R2, R3)
- [X] T063 Encode and decode the `full` member in `internal/adapters/storage/postgres/user_grants.go` without changing any query (`data-model.md` `GrantedPermissionSetEntry.Full`; research R1, R3)
- [X] T064 Store and read `consent_granularity` in `internal/adapters/storage/memory/agent_repository.go` and `internal/adapters/storage/postgres/agent_repository.go`, listing the column explicitly in every agent query (DB-002, AGENTS.md explicit SQL columns; `data-model.md` `Agent.ConsentGranularity`)
- [X] T065 Decode the three-state `consent_granularity` member and render it in `internal/adapters/http/handlers/admin/agents_handler.go`, mapping `null` and unknown values to `400 validation failed` (contracts/admin-api.md, FR-014, Principle VI)
- [X] T066 Update the end-user consent handlers. Handlers decode and render only (contracts/enduser-api.md §§ 1–3, Principle VI):
      - `internal/adapters/http/handlers/consent/grants_handler.go`: decode both request forms, reject mixed or malformed objects, map `ErrInvalidCapabilitySelection` to `400 invalid capability selection`, and render `capability_selections`;
      - `agent_detail_handler.go`: render `capabilities[]` and `consent_granularity`.
- [X] T067 [P] Add the Consent Granularity fields to the agent audit table in `docs/reference/token-exchange.md` (contracts/observability.md, research R16)
- [X] T068 Run the checks and confirm that T013–T015, T018, T020 and T036–T051 pass (quickstart.md §§ 1–2):
      - `just check`;
      - `just test`;
      - `go test -count=1 -tags=integration ./tests/integration/migrations/... -run 'TestMigration05[89]'`.

**Checkpoint**: Full intent is stored and resolved by every reader in Go and SQL. Every agent has a stored Consent Granularity. The 2.6.0 and 4.3.0 backends accept and validate their inputs. The US2.4 E2E passes.

---

## Phase 3: User Story 1 - Grant an Agent Read-Only Access with One Switch (Priority: P1) 🎯 MVP

**Goal**: For agents in the `capabilities` granularity, one Read-only mode switch narrows every included set, the accounts to connect follow the selection, and no service or scope appears on the permissions card. Agents in the `services` granularity keep today's screen.

**Independent Test**: Seed the Workspace Assistant cast, open the consent screen, switch Read-only mode on, and approve. The stored grant holds the three read-only IDs, and the exchange requests only their scopes (US1.1–US1.5 E2E).

### Tests for User Story 1 ⚠️

- [X] T069 [P] [US1] Write table tests in `web/src/components/consent/capabilitySelection.test.ts` for the derived views of data-model.md § Derived views (FR-002, FR-003, FR-005, FR-006):
      - the Full and Read-only presets;
      - the row state, with Full winning when the presets are equal;
      - the Read-only Mode state, including the all-equal case;
      - switching Read-only mode on and off, including that switching it on re-checks an optional read-only capability the user had unchecked, so the state is `on` and not Partly;
      - Keeps write access, with the named capabilities, and the global state `on` when a set keeps a mandatory write capability at its read-only preset (spec Edge Cases "A capability that is mandatory and writes, inside a mandatory set");
      - the services to connect;
      - the explicit-ID request body.
- [X] T070 [P] [US1] Write Vitest tests in `web/src/design-system/components/inputs/SegmentedControl/SegmentedControl.test.tsx`: radiogroup roles, roving focus, arrow keys, the selection callback and the disabled state (research R10)
- [X] T071 [P] [US1] Write `web/src/components/consent/CapabilitySetsList.test.tsx` and `CapabilitySetCard.test.tsx` (FR-001–FR-003, FR-005, SC-002):
      - the global switch on and off;
      - the Partly badge linked by `aria-describedby`;
      - the preset control per included set;
      - the include toggle as a design-system `Switch` named "Toggle {set}";
      - Keeps write access naming the capability, with the global switch on and no Partly badge for a mandatory set whose only write capability is mandatory;
      - no service chip or scope on a row.
- [X] T072 [P] [US1] Extend `web/src/pages/AgentGrantDetailPage.test.tsx` (FR-006, FR-016, US1.4, US1.5):
      - a `services` agent renders `PermissionSetsList` unchanged;
      - a `capabilities` agent renders the capability screen;
      - Connect Your Accounts lists exactly the services of the selected capabilities, and Approve waits only for those;
      - a switched-off optional set sends no entry;
      - approval posts the explicit-ID form.
- [X] T073 [P] [US1] Extend `web/src/services/storage/session.test.ts` and `web/src/services/api/consent.test.ts`: each granularity's selection survives the login round trip, and the 2.6.0 request and response types are covered (research R10)

### Implementation for User Story 1

- [X] T074 [P] [US1] Implement `SegmentedControl` under `web/src/design-system/components/inputs/SegmentedControl/`, with CVA variants, semantic tokens, a Storybook story that passes the a11y addon, and an export in the design-system index (T023, Principle XI)
- [X] T075 [P] [US1] Add the 2.6.0 types (`consent_granularity`, `CapabilityOffer`, `CapabilitySelection`, `capability_selections`, `covering_capabilities`) to `web/src/types/consent.ts`, and the request body to `web/src/services/api/consent.ts` (API-001)
- [X] T076 [US1] Implement `web/src/components/consent/capabilitySelection.ts` as the pure module for every derived view of data-model.md § Derived views (FR-002–FR-006)
- [X] T077 [US1] Implement the capability screen in two new components, leaving `PermissionSetsList.tsx` and `PermissionSetCard.tsx` unchanged (FR-001–FR-003, FR-005, FR-016, D6, D7):
      - `web/src/components/consent/CapabilitySetsList.tsx`: the global Read-only mode `Switch` and the Partly `Badge`;
      - `CapabilitySetCard.tsx`: the preset `SegmentedControl`, the design-system include `Switch`, and the Keeps write access badge and sentence, with no service chips.
- [X] T078 [US1] Update `web/src/pages/AgentGrantDetailPage.tsx` (FR-004, FR-006, FR-016, US1.1):
      - branch on `consent_granularity`: `services` renders today's components unchanged, and `capabilities` renders the capability screen;
      - for `capabilities`, derive Connect Your Accounts and the Approve gate from the selection;
      - start first consent at each set's Full preset, with mandatory capabilities locked;
      - post the explicit-ID form for every included set.
- [X] T079 [US1] Store the capability selection next to the included-service map in `saveConsentSelections` and `loadConsentState` in `web/src/services/storage/session.ts`, and restore the form of the agent's granularity (research R10)
- [X] T080 [US1] Run `npm --prefix web run lint`, `npm --prefix web test -- --run` and `ginkgo -v ./tests/e2e/frontend/ --label-filter='capability-selection'`. Confirm that US1.1–US1.5 pass with screenshots for States A, B and D, and that the per-service tests of T032 stay green (SC-001, SC-002, SC-004)

**Checkpoint**: Read-only mode works end to end for `capabilities` agents, `services` agents are unchanged, and US1.1–US1.5 pass.

---

## Phase 4: User Story 2 - Choose Individual Capabilities Inside a Permission Set (Priority: P1)

**Goal**: Users choose capabilities under group headings. The row shows Custom when the selection matches neither preset. Hand-checked presets are stored like the preset.

**Independent Test**: Expand Google Workspace, add *Create and edit events* to the read-only preset, approve, and verify four stored IDs (US2.1–US2.4 E2E).

### Tests for User Story 2 ⚠️

- [X] T081 [P] [US2] Extend `web/src/components/consent/CapabilitySetCard.test.tsx` for the expanded row (FR-001, FR-003, US2.1–US2.3):
      - `h4` group headings in set order;
      - one `Checkbox` per offered capability;
      - the locked mandatory capability, described as "Required by this agent";
      - the Custom badge;
      - hand-checked presets deriving Read-only or Full.
- [X] T082 [P] [US2] Extend `web/src/components/consent/requestedServiceGate.test.ts` and `RequestedServiceGroup.test.tsx` (research R9, D4):
      - the capability-level gate unions `covering_capabilities[].supplied_required_scopes` over the checked capabilities in included covering sets;
      - the per-set gate of the `services` screen is unchanged;
      - the group heading still names the requested service.
- [X] T083 [P] [US2] Add covering-capability tests to `internal/domain/consent/service_requested_services_test.go` and `internal/domain/servicescope/evaluate_test.go`: per-capability `supplied_required_scopes` follow the `ForIncludedServices` contribution rule, and `validateRequestedServices` evaluates the resolved selection (`data-model.md` `CoveringCapability.CapabilityID`, `CoveringCapability.SuppliedRequiredScopes`; research R9)

### Implementation for User Story 2

- [X] T084 [US2] Compute covering capabilities in `internal/domain/servicescope/evaluate.go` and `internal/domain/consent/requested_services.go`, and render `covering_capabilities` in the requested-services coverage of `internal/adapters/http/handlers/consent/agent_detail_handler.go` (`data-model.md` `CoveringCapability.CapabilityID`, `CoveringCapability.SuppliedRequiredScopes`; research R9, D1)
- [X] T085 [US2] Add the expanded row to `web/src/components/consent/CapabilitySetCard.tsx`: the `Accordion` expand control ("Show what {preset} includes" / "Hide details"), group headings, capability checkboxes with locked mandatory entries, and the Custom badge (FR-001, FR-003, US2.1, US2.2)
- [X] T086 [US2] Add the capability-level gate to `web/src/components/consent/requestedServiceGate.ts` next to the per-set gate, use it on the capability screen, and keep the requested-service heading in `RequestedServiceGroup.tsx` (research R9, D4)
- [X] T087 [US2] Run the web tests and the US2 E2E scenarios, and confirm that US2.1–US2.4 pass with the State C screenshot (SC-004)

**Checkpoint**: Per-capability choice works, and US2.1–US2.4 pass.

---

## Phase 5: User Story 3 - Withheld Capabilities Are Denied at the Gateway (Priority: P1)

**Goal**: The narrowed grant reaches the upstream token and policy, so tools behind withheld capabilities are denied. ExtProc does not change (plan.md step 5).

**Independent Test**: With the ExtProc E2E suite and Feature 1's sample policy, exchange a token for the US2.2 grant and send `calendar_create_event` and `drive_share_file`.

### Tests for User Story 3 ⚠️

- [X] T088 [P] [US3] Add a narrowed-grant case to `internal/domain/tokenexchange/evaluation_test.go`. For the US2.2 explicit IDs, the requested Google scopes are `calendar.readonly calendar.events drive.readonly chat.messages.readonly`, capped by the service-requirement ceiling, and `granted_capabilities` holds the four references sorted by canonical ID (US3.1, US3.3, SR-001)

### Implementation for User Story 3

- [X] T089 [US3] Correct `internal/domain/tokenexchange/` only if T088 fails after Phase 2.5. Keep the permit, OPA input and token-exchange response shapes unchanged (API-002, SR-001)
- [X] T090 [US3] Run `ginkgo -v --label-filter='capability-selection && grant-context' ./tests/e2e/` and `--label-filter='capability-selection'`. Confirm that US3.1–US3.3 pass, with every mapped tool of a withheld capability denied and every granted one allowed (SC-003, quickstart.md § 3)

**Checkpoint**: Enforcement is verified at the gateway, and US3.1–US3.3 pass.

---

## Phase 6: User Story 4 - Review and Change a Delegation (Priority: P2)

**Goal**: For `capabilities` agents, a delegation detail at `/delegations/:agentId` summarises granted and withheld capabilities by group and shows connected accounts. **Change permissions** reopens the consent screen as the user left it (D5).

**Independent Test**: Approve the US2.2 grant, open it from My Agent Delegations, then choose Change permissions (US4.1, US4.2 E2E).

### Tests for User Story 4 ⚠️

- [X] T091 [P] [US4] Write `web/src/components/consent/DelegationSummary.test.tsx`: per set, the derived preset, group lines of granted capabilities, the "Not granted" line of withheld capabilities, and a separate connected-accounts list (FR-007, US4.1)
- [X] T092 [P] [US4] Write `web/src/pages/DelegationDetailPage.test.tsx`: it loads the agent detail and grant, renders validity and Revoke All Access, and Change permissions navigates to `/agents/:agentId` (FR-007, D5)
- [X] T093 [P] [US4] Extend the overview and consent-screen tests (US4.2, FR-016, D5):
      - `web/src/pages/ConsentOverviewPage.test.tsx` and `web/src/components/consent/DelegationCard.test.tsx`: a card links to `/delegations/:agentId` for a `capabilities` agent and to `/agents/:agentId` for a `services` agent;
      - `web/src/pages/AgentGrantDetailPage.test.tsx`: the capability screen rebuilds checkboxes, presets, Custom and Partly from `capability_selections`.

### Implementation for User Story 4

- [X] T094 [P] [US4] Implement `web/src/components/consent/DelegationSummary.tsx` (the State E body) with the derived views of `capabilitySelection.ts` (FR-007)
- [X] T095 [US4] Implement `web/src/pages/DelegationDetailPage.tsx` with revoke and Change permissions, add the `/delegations/:agentId` route in `web/src/App.tsx`, and choose the card link target by Consent Granularity in `web/src/pages/ConsentOverviewPage.tsx` and `web/src/components/consent/DelegationCard.tsx` (FR-007, FR-016, D5)
- [X] T096 [US4] Rebuild the capability selection from `capability_selections` in `web/src/pages/AgentGrantDetailPage.tsx` (US4.2, FR-007)
- [X] T097 [US4] Run the web tests and the US4 E2E scenarios, including the unchanged `revoke_grant_flow_test.go`, and confirm that US4.1–US4.2 pass with the State E screenshot (SC-004)

**Checkpoint**: Review and change work, and US4.1–US4.2 pass.

---

## Phase 7: User Story 5 - A Grant Follows Later Changes to the Agent as Alice Chose (Priority: P2)

**Goal**: Full intent widens with the agent's entry, and a fixed list does not. A fixed list that lacks a newly mandatory capability fails closed. A new unconnected service waits for a login.

**Independent Test**: Approve at Full and at Read-only for two users, change the agent's entry through the Admin API, then exchange tokens and open the delegation detail (US5.1–US5.5 E2E).

### Tests for User Story 5 ⚠️

- [X] T098 [P] [US5] Add `MissingMandatory` table tests to `internal/domain/capability/rules_test.go` (FR-012)
- [X] T099 [P] [US5] Add `FirstMissingMandatoryCapability` tests to `internal/domain/servicescope/grant_coverage_test.go`: explicit entries that lack a newly mandatory capability yield `CoveragePermissionSetMissing`, and Full entries never trip it (FR-011, FR-012, research R7)
- [X] T100 [P] [US5] Add a case to `internal/domain/tokenexchange/grant_resolver_test.go` and `service_diagnostic_test.go`: the failure maps to `access_denied` with detail `grant_permission_set_missing`, the consent `error_uri`, and `Diagnostic.WithCapability` set to the missing ID. Add the same case to `internal/domain/tokenexchange/evaluation_test.go` for the AuthZEN permit path: the decision is a consent denial with `ConsentURL` `/agents/{agent-id}` and no permit, and to `internal/adapters/http/enduser/authzen_evaluation_test.go` for the deny response (FR-012 permit resolution, contracts/observability.md § Diagnostics)
- [X] T101 [P] [US5] Add cases to `internal/domain/consent/check_test.go`, `internal/domain/oauth2/service_test.go` and `internal/domain/impersonation/service_test.go`: `CheckConsent` returns `ConsentMandatoryCapabilityMissing` after the undeclared check, OAuth2 authorize sends the user to consent, and impersonation treats it as consent required (FR-012, research R7, D3)
- [X] T102 [P] [US5] Extend `web/src/components/consent/DelegationSummary.test.tsx` (FR-007, FR-015, US5.2, US5.4):
      - an explicit entry equal to Full shows **Full** with the note "Fixed at approval. New capabilities need your approval";
      - after a capability is added, the same entry shows **Custom**, with that capability under "Not granted";
      - a service without a connection shows "Not connected" with a Login action.

### Implementation for User Story 5

- [X] T103 [US5] Implement `MissingMandatory(effective, ids)` in `internal/domain/capability/rules.go` (data-model.md § Pure rules, FR-012)
- [X] T104 [US5] Implement `FirstMissingMandatoryCapability` in `internal/domain/servicescope/grant_coverage.go`, and treat its result in `Cover` like a stale capability (FR-012, research R7)
- [X] T105 [US5] In `resolveGrantCoverage` in `internal/domain/tokenexchange/grant_resolver.go`, map the missing-mandatory coverage result to the existing stale-capability response with `WithCapability`. The broker never adds the capability to the grant (FR-012)
- [X] T106 [US5] Add `ConsentMandatoryCapabilityMissing` to `ConsentReason` in `internal/ports/oauth2.go`, return it from `CheckConsent` in `internal/domain/consent/check.go`, and handle it like `ConsentPermissionSetUndeclared` in `internal/domain/oauth2/service.go` and `internal/domain/impersonation/service.go` (FR-012, D3)
- [X] T107 [US5] Add the "Fixed at approval" note and the "Not connected" Login action to `web/src/components/consent/DelegationSummary.tsx`, reusing the consent page's login flow (FR-007, FR-013, US5.2, US5.4)
- [X] T108 [US5] Run the unit, web and US5 E2E scenarios, and confirm that US5.1–US5.5 pass with the `consent_capabilities_fixed_full_note.png` screenshot (FR-011–FR-013, quickstart.md §§ 3–4)

**Checkpoint**: Later agent changes behave as the user chose, and US5.1–US5.5 pass.

---

## Phase 8: User Story 6 - Operators Choose the Consent Granularity per Agent (Priority: P2)

**Goal**: Agents defined with capability lists get the capability screen automatically. Every other agent keeps the per-service screen until the operator switches it. Grants stay valid across a switch.

**Independent Test**: Create Workspace Assistant and Docs Helper through the Admin API, open both consent screens, switch Docs Helper explicitly, approve, and switch it back (US6.1–US6.5 E2E).

The granularity itself (field, derivation, migration, Admin API, SPA branch and card link) lands in Phase 2.5, T078 and T095, because every other story's screen depends on it. This phase verifies the rollout behavior across granularities.

### Tests for User Story 6 ⚠️

- [X] T109 [P] [US6] Extend `web/src/pages/AgentGrantDetailPage.test.tsx` for a granularity switch: a grant stored through the included-service form rebuilds on the capability screen from `capability_selections`, and a grant stored through the capability form rebuilds on the per-service screen from `granted_permission_sets` (FR-016, US6.5, spec Edge Cases "An operator switches an agent from `capabilities` to `services`")

### Implementation for User Story 6

- [X] T110 [US6] Correct `web/src/pages/AgentGrantDetailPage.tsx` only if T109 fails after T078 and T096 (FR-016)
- [X] T111 [US6] Run `ginkgo -v --label-filter='capability-selection' ./tests/e2e/ ./tests/e2e/frontend/` and confirm that US6.1–US6.5 pass and that the per-service tests of T032 stay green (FR-014–FR-016)

**Checkpoint**: All user stories work independently, and US6.1–US6.5 pass.

---

## Feature-Specific Finishing Work

- [X] T112 [P] Update `docs/concepts/delegation-and-consent.md` for end users: Read-only mode, presets and Custom, Full intent (including that Full grants pick up capabilities an operator adds later), the delegation detail, Change permissions, and that some agents show the per-service screen. Keep the claims within SR-002 (plan.md § End-User Docs, SR-002, SR-004, FR-016)
- [X] T113 Move the ADR from T004 to Accepted after final review, and reconcile it with the implementation (Principle II, D8)
- [X] T114 Run `just telemetry-doc` and commit `docs/reference/telemetry.md` if it changed (AGENTS.md Development Workflow, contracts/observability.md)

---

## Architecture Review Follow-up (plan.md § Architecture review decisions, R1–R7)

**Purpose**: apply the maintainer's 2026-12-07 decisions on the PR #650 architecture review findings F1–F7.

- [X] T153 [R1] Write failing tests, then replace `GrantedPermissionSetEntry.Full` with `Intent storage.GrantIntent` (`full`, `read_only`) in `internal/domain/storage/user_grant.go`; add `capability.ReadOnly`, `capability.ReadOnlyPreset` and `capability.ResolveIntents` in `internal/domain/capability/rules.go`; store Read-only intent in `consent.grantedEntries`, or the Read-only preset explicitly when a write capability is mandatory
- [X] T154 [R1] Change End-User API 2.6.0 in place (`api/enduser/openapi.yaml`, `docs/api/enduser-api.md`, contracts/enduser-api.md): request `{"intent": "full" | "read_only"}`, response `capability_selections` with `intent` and `resolved_capability_ids`; update `internal/adapters/http/handlers/consent/grants_handler.go` and its tests
- [X] T155 [R1] Rewrite migration `062_user_grant_intent` (renamed from `058_user_grant_full_intent`) so the view resolves both intents, the down guard counts intent entries, and `tests/integration/migrations/grant_intent_migration_test.go` checks parity for a Read-only intent grant
- [X] T156 [R1] SPA: send Read-only intent for a set at its read-only preset (also for equal presets while Read-only mode is on or the stored grant holds Read-only intent), Full intent at Full, explicit IDs otherwise; show the stored intent as the preset and the Read-only note on the delegation detail (`web/src/components/consent/capabilitySelection.ts`, `DelegationSummary.tsx`, `AgentGrantDetailPage.tsx`, `web/src/types/consent.ts`) with Vitest coverage
- [X] T157 [R3] Add `servicescope.ResolveGrant`, `NewResolvedGrantEntries` and `ResolvedGrantEntries` (`internal/domain/servicescope/resolved_grant.go`); make `Cover` and `Evaluate` accept only a `ResolvedGrantEntries`; switch token exchange, `consent.CheckConsent`, `consent.Service` read paths, `servicescope.Evaluator` and the memory adapter to it
- [X] T158 [R5] Add `ResolvedGrantEntries.Validity` with one check order and use it in token exchange, coverage and `CheckConsent`; test that a missing mandatory capability invalidates every set of the grant
- [X] T159 [R7] Remove the Consent Granularity derivation from the memory and PostgreSQL agent repositories, reject an agent without a valid value, and give test fixtures explicit values
- [X] T160 [Naming] Rename `EffectiveWithinRequirements` to `capability.Offered`, `IsFullSelection` to `capability.EqualsOffered` and `consent.SetSelection` to `consent.SetGrantRequest`; list only Offered Capabilities in `covering_capabilities`
- [X] T161 [R6] Add `tests/e2e/capability_authorize_journey_test.go`: OAuth2 authorize → code → token for Full intent (also after widening), custom and Read-only intent grants; consent redirect after a write capability becomes mandatory and after Full intent widens to unconnected Zoom
- [X] T162 [R6] Send the Playwright Read-only grant of US1.2 through the ExtProc gateway in `tests/e2e/frontend/capability_selection_test.go`: a read tool is forwarded, a write tool is denied
- [X] T163 [R2, R4, R5] Update the ADR (Supersedes in part of § 1/`057`, decisions 1, 2, 4, 5, 7, 8, invariants, alternatives), spec (clarifications 2026-12-07, FR-004, FR-008, FR-011–FR-013, FR-015), plan.md, data-model.md, contracts, `ARCHITECTURE.md`, `AGENTS.md` and `docs/concepts/delegation-and-consent.md`
- [X] T164 [R3] Drop `user_grant_included_services` in migration `062` instead of resolving intents in SQL: replace `CountAgentsByPrincipalAndServiceID` and `ListByPrincipalAndServiceID` with `UserGrantRepository.ListIncludingExpiredByPrincipal` and resolution in `internal/domain/oauth2session/dependent_agents.go`, guard service deletion on `capability_service_scopes`, and update the migration tests, contracts, research R3, the ADR and `ARCHITECTURE.md`
- [X] T165 [R9] Mark covering capabilities **Asked for** in requested-service groups on the capability screen, open a covering set while its request is unmet, word the group status and Save reason by capability without scopes (`CapabilitySetCard.tsx`, `CapabilitySetsList.tsx`, `RequestedServiceGroup.tsx`, `requestedServiceGate.ts`), keep the accordion's `aria-expanded` in step with `defaultOpen`, and add US1.6 with Vitest, Playwright and the `consent_capabilities_requested_service_*` screenshots
- [X] T166 [Review] Address the PR #650 review: reject a capability selection whose `intent` or `granted_capability_ids` is sent as `null` beside the other member; start first consent with an optional set that offers nothing switched off; document the audit entry as `{permission_set_id, intent}`; assert the exchange response (the session's token and scopes, never downscoped) separately from the narrowed permit (US3.3); list the services an agent without service requirements needs in the agent detail (US1.7); require a mandatory set for every mandatory service requirement (US6.6)
- [X] T167 [Review] Reject `{"intent": "read_only"}` for a set with a mandatory write capability with `409 read-only intent conflict` instead of storing the Read-only preset explicitly (`consent.ErrReadOnlyIntentConflict`, `grants_handler.go`); send a preset that keeps write access as explicit IDs from the SPA (`capabilityGrantRequest`); mark a service required whenever a mandatory set needs it for agents without service requirements; update the End-User API, ADR, glossaries, spec (US1.8), plan and contracts
- [X] T168 [Review] Match requested-service groups to the service screen: rows inside a group draw no rail of their own, and **Asked for** stays an amber badge beside the capability name (`Checkbox` `labelAddon`, `CapabilitySetCard` `inGroup`)
- [X] T169 [Review] On a `409` grant save, show "This agent's permissions changed after you opened this page. Reload the page to review them, then save again." with a **Reload page** action instead of Try again (`useToggleGrant` `isConflict`, `AgentGrantDetailPage.tsx`); add US1.9 with Vitest, Playwright and the `consent_capabilities_save_conflict_reload` screenshot
- [X] T170 [Review] Reject a capability-form selection that omits a capability mandatory for the agent with `409 capability selection conflict` instead of `400 invalid capability selection` (`consent.ErrCapabilitySelectionConflict`, `grants_handler.go`), so a consent screen opened before the operator made a capability mandatory asks for a reload and keeps the stored grant; update FR-008, US2.4, add US2.5 with Go, Ginkgo and Playwright tests, and update the End-User API, ADR, glossaries and contracts
- [X] T170 [Architecture review F1] Keep an explicit selection equal to both the Full and the Read-only preset in explicit form instead of Full intent (`consent.grantedEntries`), so a Read-only approval with a mandatory write capability never widens; add US1.10 with domain and backend E2E tests, and update FR-004, the ADR, the End-User API, the glossaries, the plan and the contract
- [X] T171 [Architecture review F3–F6] Fix stale contracts and docs (Admin `deleteService` guard, `ARCHITECTURE.md` view and referential-integrity text, `grant_permission_set_missing` meaning, ADR index supersessions); list every operator change that widens an intent grant in the ADR, SR-004, research and the audit table; record the removed and added `user_grant` storage spans in `contracts/observability.md`; add the Read-only intent audit test, seed US5.3 with Read-only intent, and correct US3.2 to the policy-denial response it returns
- [X] T172 [Architecture review F7] Rename `servicescope.ResolvedGrant` to `ResolvedGrantEntries` (and `NewResolvedGrant` to `NewResolvedGrantEntries`), and the grant response member `approval_required` to `reconsent_required` in End-User API 2.6.0, the handler, the SPA, docs and tests; add both terms to the glossaries
- [X] T173 [Architecture review F2] Return each set's `read_only_preset` and `required_service_ids` in the agent detail (End-User API 2.6.0, `capability.RequiredServices`, `consent.ResolvedPermissionSetEntry`, `agent_detail_handler.go`) and apply them in `capabilitySelection.ts` instead of the screen's copies of the preset and mandatory-service rules; add domain, handler, Vitest and page tests

---

## 🔒 Phase N: Constitution Compliance Verification [MANDATORY COMPLIANCE SECTION]

**Purpose**: Verify constitution requirements and feature-scope compliance.

### Design Phase Verification

- [X] T115 Verify every task traces to an approved requirement, scenario, plan decision or binding constraint (Feature Scope)
- [X] T116 Verify Read-only Mode, Capability Preset, Full Intent and Consent Granularity are in the `ARCHITECTURE.md` glossary, and the revised terms match the root `AGENTS.md` glossary (Principle V)
- [X] T117 Verify there is no configuration change, so no `examples/config/` or `examples/config/README.md` entry is needed, and the PR records it (Principle VII)
- [X] T118 Verify `api/enduser/openapi.yaml` 2.6.0 and `api/admin/openapi.yaml` 4.3.0 document every change of contracts/enduser-api.md and contracts/admin-api.md (Principles IV, X)
- [ ] T119 Verify the PR references the stakeholder confirmation of D1–D11 (Principle X)
- [X] T120 Verify migrations `062` and `063` and their design are documented (Principle IX)
- [X] T121 Verify the design-system review was completed and `SegmentedControl` is the only new universal component (Principle XI)
- [X] T122 Verify spec.md links concrete journeys for every user-facing flow, with HTTP exchanges, Wireloom sources, rendered SVGs and policy inputs matching the contracts (Principle XIV)
- [X] T123 Verify E2E tests exist in `tests/e2e/` for US1.1–US6.5, were written before implementation with realistic expectations, and contain no placeholder failures, `XIt`/`PIt`/`Skip()` or red-phase comments (Principle XIII). Note: the backend and Playwright scenarios were written after the backend implementation.
- [X] T124 Verify Playwright tests were added in `tests/e2e/frontend/`, the per-service tests stay green, and screenshots were captured for States A–E and US5.2 (Principle XIII, SC-004)
- [X] T125 Verify the observability contract holds: no new span, attribute or metric; grant audit records Full intent; agent audit records the Consent Granularity (Principle XV, SR-004)

### Implementation Phase Verification

**Feature Scope**:
- [X] T126 Verify unrelated remediation is excluded and user-approved issue URLs appear only under Future Work

**API & Documentation** (Principles IV, X):
- [X] T127 [P] Verify the handlers match OpenAPI 2.6.0 and Admin 4.3.0 exactly, including every `400` row (contract tests T014 and T015 pass)
- [X] T128 [P] Verify `docs/api/enduser-api.md` and `docs/reference/api.md` describe 2.6.0 and 4.3.0

**Architecture & Documentation** (Principle II):
- [X] T129 Verify `ARCHITECTURE.md` reflects the grant entry shape, the agent's Consent Granularity, the view and both API versions
- [X] T130 [P] Verify the ADR is Accepted, named `YYYYMMDD-HHMMSS-consent-capability-selection.md`, referenced by its full file stem, and agrees with the code

**Configuration** (Principle VII):
- [X] T131 [P] Verify that no broker or ExtProc configuration and no Helm value changed

**Database & Persistence** (Principle IX):
- [X] T132 [P] Verify migrations `062` and `063` follow sequential numbering after `058`, are atomic in both directions, and list explicit columns
- [X] T133 [P] Verify the migration integration tests pass (apply, refused `062` down, round trips, both Go/SQL parity tests)
- [X] T134 [P] Verify the PostgreSQL repository paths for the view, the `full` member and `consent_granularity` are integration-tested, and the memory adapters match them

**Security** (Principles I, III):
- [X] T135 Verify fail-closed behavior (SR-003, FR-012, FR-015):
      - every invalid selection fails closed without widening;
      - Full intent arises only from a Full marker or a Full-equal capability-form selection, never from an included-service request;
      - a missing mandatory capability fails closed.
- [X] T136 [P] Verify no cryptography was added
- [X] T137 [P] Verify grant and agent audit events record Full intent and the Consent Granularity as such, following `coding-standards/LOGGING.md` (SR-004)

**Coding Standards** (Principle XV):
- [X] T138 Verify added or modified code follows each applicable standard in `coding-standards/` and its review checklist
- [X] T139 Verify the required tests exist: Full-intent logging, Consent Granularity audit fields, and `TestLoggedPrincipalsAreTyped`
- [X] T140 Verify no automated standard check is disabled or suppressed

**Architecture Patterns** (Principle VI):
- [X] T141 Verify the domain boundaries:
      - selection rules and Full resolution live only in `internal/domain/capability/rules.go`, and Consent Granularity derivation lives only in the `agents` domain;
      - `consent.Service` enforces the selection invariants;
      - handlers only decode and render;
      - `GroupNames` is wired in `internal/app/builder.go`.

**Testing** (Principle VIII):
- [X] T142 Verify unit tests were written first in red-green cycles and drive the design. Note: most unit tests were written first; a few (the Admin `consent_granularity` handler, parts of the consent selection) alongside the code.
- [X] T143 Verify tests changed minimally during implementation
- [X] T144 Verify the unit, integration and Vitest suites cover every rule, resolution path, derivation and derived view
- [X] T145 Verify no Bash script validates code correctness

**E2E Acceptance Testing** (Principle XIII):
- [X] T146 Verify each `It()` maps to exactly one scenario and carries a comment reference to it, in a `Describe` → `Context` → `It` hierarchy following `tests/e2e/README.md`
- [X] T147 Verify E2E tests changed minimally during implementation (fixture adjustments only) and now pass
- [ ] T148 Run the full E2E suite with `just test-e2e` (backend, ExtProc and frontend; all must pass)

**Frontend** (Principle XI):
- [X] T149 Verify the capability-screen components use design-system primitives and semantic tokens, with no custom CSS that bypasses tokens
- [ ] T150 Verify `SegmentedControl` has a Storybook story with no a11y addon violations
- [ ] T151 Verify WCAG 2.1 AA: contrast, the Partly description, announced locked checkboxes, and keyboard operation of every control

**Full gate**:
- [ ] T152 Run `just verify` (quickstart.md § 6, CONTRIBUTING.md)

---

## Dependencies & Execution Order

### Phase Dependencies

- **Phase 0** (T001–T002): first, committed separately.
- **Phase 1** (T003): no dependencies.
- **Phase 2** (T004–T037): after Phase 0. Sub-phases 2a–2g can proceed in parallel. T016 (stakeholder confirmation) gates every later phase.
- **Phase 2.5** (T038–T068): after Phase 2. Blocks all user stories.
- **US1** (T069–T080), **US2** (T081–T087) and **US3** (T088–T090): after Phase 2.5. US2 extends `CapabilitySetCard.tsx` from US1, so T077 comes before T085. US3 does not depend on the SPA.
- **US4** (T091–T097): after Phase 2.5. It uses `capabilitySelection.ts` from T076.
- **US5** (T098–T108): after Phase 2.5. T107 extends `DelegationSummary.tsx` from T094. The backend part (T098–T106) does not depend on US1–US4.
- **US6** (T109–T111): after US1 (T078) and US4 (T095, T096).
- **Finishing** (T112–T114) and **Phase N** (T115–T152): after all stories.
- **Architecture review follow-up** (T153–T163): after the review of PR #650; Phase N re-runs over it.

### User Story Dependencies

- **US1 (P1)**: Phase 2.5 only.
- **US2 (P1)**: Phase 2.5, and shares `CapabilitySetCard.tsx` with US1.
- **US3 (P1)**: Phase 2.5 only.
- **US4 (P2)**: Phase 2.5, and reuses `capabilitySelection.ts` from US1.
- **US5 (P2)**: Phase 2.5 for the backend, and US4 for the delegation-detail UI.
- **US6 (P2)**: Phase 2.5 for the granularity, US1 for the screen branch, and US4 for the card link and rebuild.

### Within Each Story

Write the tests first and see them fail. Then implement in this order: domain rules, services, adapters, handlers, and finally the SPA.

---

## Parallel Examples

```bash
# Phase 2.5 tests (different files):
Task: "T038 UserGrant.Validate tests in internal/domain/storage/user_grant_test.go"
Task: "T039 Agent.ConsentGranularity tests in internal/domain/storage/agent_test.go"
Task: "T040 rules tests in internal/domain/capability/rules_test.go"
Task: "T047 DeriveConsentGranularity tests in internal/domain/agents/"
Task: "T050 PostgreSQL Full-intent cases in internal/adapters/storage/postgres/user_grants_test.go"

# User Story 1 tests:
Task: "T069 capabilitySelection.test.ts"
Task: "T070 SegmentedControl.test.tsx"
Task: "T072 AgentGrantDetailPage.test.tsx"

# User Story 5 backend tests:
Task: "T098 MissingMandatory tests"
Task: "T101 CheckConsent, oauth2 and impersonation tests"
```

---

## Implementation Strategy

### MVP First (User Story 1)

1. Commit the Phase 0 refactor on its own.
2. Complete the Phase 2 design, including stakeholder confirmation (T016).
3. Build the Phase 2.5 backend: storage, resolution, Consent Granularity, selection, and the 2.6.0 and 4.3.0 handlers.
4. Build Phase 3 (US1): Read-only mode for `capabilities` agents, with `services` agents unchanged. Stop and validate US1.1–US1.5.

### Incremental Delivery

1. Add US2 (per-capability choice) and US3 (enforcement checks), so that every P1 scenario passes.
2. Add US4 (delegation detail and Change permissions).
3. Add US5 (fail closed on a newly mandatory capability, the fixed-at-approval note, Not connected).
4. Verify US6 (per-agent rollout across granularities).
5. Write the finishing documentation, accept the ADR, complete Phase N, then run `just verify`.

Because existing agents derive `services`, shipping after US1 changes nothing for users of upgraded agents until an operator adds capability lists or sets `consent_granularity: capabilities`.

---

## Notes

- [P] tasks touch different files and depend on no incomplete task.
- Commit after each task or logical group. Phase 0 stays a separate commit.
- ExtProc code, the permit and the token-exchange response do not change (API-002). The Admin API changes only by the additive `consent_granularity` member.

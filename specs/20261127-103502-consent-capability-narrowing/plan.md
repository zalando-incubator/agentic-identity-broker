# Implementation Plan: Read-Only Mode and Capability-Level Consent

**Branch**: `speckit/issue-580` | **Date**: 2026-12-04 | **Spec**: [spec.md](spec.md)

**Input**: Feature specification from `specs/20261127-103502-consent-capability-narrowing/spec.md` (issue #580, part 2 of #285). It builds on the capability model, `specs/20261127-140720-capability-model/`, which is implemented on the branches this feature is stacked on.

## Summary

The consent screen lets users narrow an agent per capability. It offers:

- one Read-only mode switch;
- a Read-only / Full preset per permission set;
- checkboxes under capability-group headings.

No service or scope appears on a permission-set row.

**Grant storage**: a set approved at Full, or at a selection equal to Full, is stored as **Full intent**: a `full` flag on the granted entry. Every other selection is stored as explicit capability IDs, as the capability model already does.

**Resolution**: one pure rule in `internal/domain/capability/rules.go` resolves Full intent to the agent's current effective capabilities within its service requirements. It is applied by:

- token exchange, the AuthZEN permit and policy input;
- the consent check and read models;
- the memory adapter;
- migration `058`'s replacement of the `user_grant_included_services` view.

**Fail-closed rule**: an explicit entry that lacks a capability now mandatory for the agent fails closed with the existing stale-capability response.

**API and UI**: end-user API moves to `2.3.0`, additively:

- capability offers in the agent detail;
- a per-set selection object in the grant request, with the service array kept as deprecated;
- `capability_selections` in the grant response.

The SPA keeps `/agents/:agentId` as the consent screen, adds a delegation detail at `/delegations/:agentId` with **Change permissions**, and adds a `SegmentedControl` design-system primitive.

## Technical Context

- **Language/Version**: Go (version from `go.mod`); TypeScript with React, Vite and Tailwind v4 in `web/`.
- **Primary Dependencies**: chi v5, sqlx and pgx v5, the embedded OPA SDK (ExtProc, unchanged), Headless UI and CVA in the design system. No new dependency.
- **Storage**: PostgreSQL. No table change: the JSONB element of `user_grants.granted_permission_sets` gains an optional `full` member, and migration `058` replaces one view. In-memory adapter parity is required.
- **Testing**: Go `testing` with testify, `tests/integration/migrations` (testcontainers), Ginkgo/Gomega backend and ExtProc-policy E2E in `tests/e2e/`, Playwright in `tests/e2e/frontend/`, Vitest and Storybook a11y in `web/`.
- **Target Platform**: Linux containers (broker, migration image, standalone ExtProc) and evergreen browsers for the SPA.
- **Project Type**: Go monorepo service with a React SPA. ExtProc code is unchanged.
- **Performance Goals**: Exchange and permit latency stay within today's budgets. Full resolution uses definitions that the one existing `GetByIDs` call already loads (research R2). The replaced view adds one join to `agents` for Full entries only.
- **Constraints**: Fail closed on every invalid selection and every missing mandatory capability (SR-003, FR-012). Policy input, the permit and the token-exchange response keep their shape (API-002). Migrations are atomic. Queries list explicit columns. WCAG 2.1 AA in the single light theme.
- **Scale/Scope**: No bound on capabilities per set (capability-model FR-003). The consent screen renders all offered capabilities of a set in one expanded row.

No technical unknowns remain. Phase 0 recorded every design choice in [research.md](research.md).

## Constitution Check

*GATE: Must pass before Phase 0 research. Re-checked after Phase 1 design (below).*

**Design Preconditions (BLOCKING)**:

- [x] **Domain Model**: The changed value object, the selection input, the pure rules, the read models and the SPA's derived views are in [data-model.md](data-model.md) and the spec's Domain Model.
- [x] **Domain Concepts**: Read-only Mode, Capability Preset and Full Intent are added to the `ARCHITECTURE.md` glossary. GrantedPermissionSetEntry and Effective Capability are revised (Phase 2a).
- [x] **Entity IDs**: No new entity, so no typed ID (ADR `013-strongly-typed-entity-ids`).
- [x] **Configuration Design**: No new parameter (research R14).
- [x] **Config Examples**: Not applicable; no parameter.
- [x] **Helm Deployment Contract**: No chart-managed parameter changes.
- [x] **API Design First**: [contracts/enduser-api.md](contracts/enduser-api.md) goes into `api/enduser/openapi.yaml` in Phase 2c, before handlers.
- [x] **API Documentation**: `api/enduser/openapi.yaml` (2.3.0), `docs/api/enduser-api.md` (2.3.0 section and deprecation of the service array), `docs/reference/api.md` (new error code).
- [ ] **API Changes**: Stakeholder confirmation of D1 is pending (see Stakeholder decisions).
- [x] **Database Design**: `058_user_grant_full_intent.{up,down}.sql` uses go-migrate naming ([contracts/migration-058.md](contracts/migration-058.md)).
- [x] **E2E Acceptance Tests**: Every scenario from US1.1 to US5.4 is written before implementation (Phase 2f).
- [x] **E2E Test Mapping**: Each scenario maps 1:1 to one `It()` (table below).
- [x] **E2E Red Phase**: Assertions target real responses, stored grants, policy decisions and rendered states. There are no placeholder failures and no `Skip`, `XIt` or `PIt`.
- [x] **Frontend Playwright E2E**: Added for States A–E, US1.3–US1.5, US2.1–US2.3, US4.x and US5.2 in `tests/e2e/frontend/capability_selection_test.go`. Existing tests that drive per-service switches are migrated (research R15).
- [x] **Frontend Screenshots**: One per wireframed state plus US5.2 (quickstart § 4).

**Implementation Considerations**:

- [x] **Security-First**: The selection is validated in the domain before any existing check, with no widening on bad data. Full intent is the only widening path and is an explicit user choice recorded in audit. A missing mandatory capability fails closed. The down migration refuses Full intent rather than rewrite it.
- [x] **Architecture Docs**: `ARCHITECTURE.md` changes the glossary, the GrantedPermissionSetEntry storage shape, the derived-included-services view and the end-user API version.
- [x] **ADRs**: A new ADR `YYYYMMDD-HHMMSS-consent-capability-selection` (Proposed) is created in Phase 2a and Accepted in this feature's PR (research R11). It extends ADR `20261127-190555-capability-model` and supersedes nothing.
- [x] **Library-First Security**: No cryptography is added.
- [x] **Zalando Guidelines**: snake_case members, additive minor version, deprecation marked in the schema and documented, the existing error envelope.
- [x] **End-User Docs**: `docs/concepts/delegation-and-consent.md` explains Read-only mode, presets, Full intent and Change permissions. The API docs are as above.
- [x] **Migration Testing**: Up, down, refusal and parity tests in `tests/integration/migrations/`.
- [x] **Hexagonal Architecture**:
  - Selection rules and Full resolution are pure domain functions with one owner (`capability/rules.go`).
  - `consent.Service` enforces the selection invariants.
  - Handlers decode and render read models only.
  - Adapters re-check nothing but the stored shape.
  - Group names reach consent through a narrow domain interface wired in `internal/app/builder.go`.
- [x] **Persistence Patterns**: No new repository. The changed JSONB shape is handled in both adapters and integration-tested.

**Gate result**: Every design gate passes except stakeholder confirmation of the API contract and decisions D1–D9. Principles IV and X require that confirmation **before implementation**, not before planning. Planning may continue to `/speckit-tasks`, but implementation must not start until confirmation is recorded.

### Post-design re-check

- [x] No configuration, chart or ExtProc change was introduced in Phase 1.
- [x] The permit, OPA input and token-exchange response keep their shape. Full intent is resolved before projection (research R2, contracts/enduser-api.md § 4).
- [x] Migration `058` is atomic, with no ADR `039-concurrent-session-expiry-index` exception.
- [x] Every new failure path reuses an existing wire response, except the one new `400` error value, which is documented in the contract.
- [x] No span, span attribute or metric is added ([contracts/observability.md](contracts/observability.md)).

## Stakeholder decisions before implementation

| # | Decision for approval | Where |
|---|---|---|
| D1 | End-user API 2.3.0: capability offers in the agent detail; per-set `CapabilitySelection` in the grant request, with the service array kept but deprecated and mixed forms rejected; `capability_selections` in the grant response; `covering_capabilities` in requested-service coverage; the new `invalid capability selection` error (resolves FR-009) | [contracts/enduser-api.md](contracts/enduser-api.md), research R5 |
| D2 | Full intent resolves to the agent's effective capabilities *within its service requirements*, in Go and in the `058` view. `058` down refuses while any Full entry exists | research R2–R4, [contracts/migration-058.md](contracts/migration-058.md) |
| D3 | A missing mandatory capability returns the existing `grant_permission_set_missing` response; OAuth2 authorize and impersonation treat it as consent required | research R7 |
| D4 | Requested-service groups keep naming the requested service above the permission-set rows, as an explicit exception added to FR-001 | research R9 |
| D5 | A new SPA route `/delegations/:agentId` shows the delegation detail (State E), and My Agent Delegations links there. `/agents/:agentId` stays the consent screen for every entry point (`error_uri`, `session_token`, login return), and **Change permissions** opens it | research R10 |
| D6 | The global switch stays a boolean switch, with a visible "Partly" badge instead of a tri-state control | research R10 |
| D7 | Per-service include switches are removed; their Playwright tests are migrated to capability checkboxes or replaced by the US1.5 test | research R15 |
| D8 | ADR `…-consent-capability-selection` moves from Proposed to Accepted | `adrs/` |
| D9 | Spec additions made during planning: User Story 5 (US5.1–US5.4) and Journey 4 for FR-011–FR-013; FR-013 cites ADR `20261106-141214-service-session-recovery-return`; US2.4 says "error response" | spec.md |

## Project Structure

### Documentation (this feature)

```text
specs/20261127-103502-consent-capability-narrowing/
├── spec.md
├── plan.md              # this file
├── research.md          # Phase 0
├── data-model.md        # Phase 1
├── quickstart.md        # Phase 1
├── contracts/
│   ├── enduser-api.md
│   ├── migration-058.md
│   └── observability.md
├── checklists/requirements.md
├── wireframes/          # States A–E (Wireloom sources rendered to SVG)
└── tasks.md             # /speckit-tasks (not created here)
```

### Source code and documentation affected

```text
adrs/YYYYMMDD-HHMMSS-consent-capability-selection.md     # new ADR
ARCHITECTURE.md                                          # glossary, grant entry shape, view, API version
api/enduser/openapi.yaml                                 # 2.3.0
migrations/058_user_grant_full_intent.{up,down}.sql

internal/domain/storage/user_grant.go                    # Full flag, two-form invariant, Copy
internal/domain/capability/rules.go                      # EffectiveWithinRequirements (moved), ValidateSelection,
                                                         # IsFullSelection, ResolveGrantEntries, MissingMandatory
internal/domain/capability/service.go                    # GroupNames (cached)
internal/domain/consent/service.go                       # selection forms, ErrInvalidCapabilitySelection, read models
internal/domain/consent/check.go                         # resolve entries, ConsentMandatoryCapabilityMissing
internal/domain/consent/requested_services.go            # coverage per capability, resolved selection
internal/domain/servicescope/grant_coverage.go           # resolve entries, FirstMissingMandatoryCapability
internal/domain/servicescope/evaluate.go                 # covering capabilities
internal/domain/tokenexchange/grant_resolver.go, evaluation.go   # resolve before checks and projection
internal/domain/oauth2/service.go                        # handle ConsentMandatoryCapabilityMissing
internal/ports/oauth2.go                                 # new ConsentReason value
internal/adapters/storage/memory/user_grants.go          # resolve Full in grantReferencesService
internal/adapters/storage/postgres/user_grants.go        # decode/encode the Full flag (no query change)
internal/adapters/http/handlers/consent/grants_handler.go, agent_detail_handler.go   # decode forms, render read models
internal/app/builder.go                                  # inject GroupNames into consent

web/src/design-system/components/inputs/SegmentedControl/  # new primitive, story, tests
web/src/components/consent/capabilitySelection.ts (+ .test.ts)   # derived views and request body
web/src/components/consent/PermissionSetsList.tsx, PermissionSetCard.tsx   # global switch, presets, checkboxes
web/src/components/consent/DelegationSummary.tsx (new)   # State E body
web/src/pages/DelegationDetailPage.tsx (new)             # /delegations/:agentId, revoke, Change permissions
web/src/pages/AgentGrantDetailPage.tsx                   # consent form from capability selections, Connect Your Accounts
web/src/pages/ConsentOverviewPage.tsx, web/src/App.tsx   # card link and route
web/src/types/consent.ts, services/api/consent.ts, services/storage/session.ts

docs/api/enduser-api.md, docs/reference/api.md, docs/concepts/delegation-and-consent.md
docs/reference/telemetry.md                              # regenerated by just telemetry-doc if it changes

tests/integration/migrations/full_intent_migration_test.go (new)
tests/integration/incremental_authorization_contract_test.go     # version 2.3.0
tests/e2e/consent_capability_selection_test.go (new)     # API-level scenarios
tests/e2e/capability_policy_journey_test.go              # US3.x and US5.x policy cases
tests/e2e/frontend/capability_selection_test.go (new)    # UI scenarios and screenshots
tests/e2e/frontend/permission_sets_frontend_test.go, selection_preservation_test.go   # migrated (R15)
tests/e2e/pages/consent_page.go                          # capability and preset helpers
tests/e2e/pages/delegation_detail_page.go (new)          # State E page object
tests/e2e/frontend/revoke_grant_flow_test.go             # revoke from /delegations/:agentId (D5)
tests/e2e/fixtures/capabilities.go                       # Workspace Assistant and Ops Copilot casts
```

**Structure Decision**: This uses the existing hexagonal monorepo layout. No bounded context is added: the rules extend `capability`, the selection extends `consent`, and the UI extends `web/src/components/consent`.

## Design and Implementation Approach

1. **Phase 0 refactor**: move `effectiveWithinRequirements` into `capability/rules.go` unchanged, with its tests. This is a behavior-neutral PR.
2. **Model and storage**: the `Full` flag and the two-form invariant; both adapters; migration `058` and its tests.
3. **Resolution everywhere (US5)**: `ResolveGrantEntries` and `MissingMandatory`, then switch every reader to resolve first (research R2, R7). The PostgreSQL view lands with step 2, and the Go/SQL parity test guards both.
4. **Selection and API (US1, US2, US4)**: the domain selection forms and validation (R6); the read models; OpenAPI 2.3.0; handlers that only decode and render.
5. **Policy outcomes (US3)**: no ExtProc change. The existing capability-policy journey gains the narrowed-grant cases.
6. **SPA (US1, US2, US4)**:
   - `SegmentedControl` in the design system;
   - the pure selection module;
   - card and list rewrite;
   - Connect Your Accounts from the selection;
   - the delegation detail route and Change permissions;
   - selection preservation across login.
7. **Documentation**: the ADR, ARCHITECTURE.md, the API docs and the consent concept page.

## Implementation Phase Overview

| Phase | Purpose | Applies |
|-------|---------|---------|
| **Phase 0** | Pre-implementation refactoring | **Include.** Move `effectiveWithinRequirements` into `capability/rules.go` so that Full resolution has one owner; there is no behavior change |
| **Phase 1** | Setup | None beyond the existing toolchain |
| **Phase 2** | Design Preconditions | **MANDATORY**: 2a (ADR, glossary), 2b (no-config confirmation), 2c (OpenAPI 2.3.0), 2d (migration `058`), 2e (design-system review, SegmentedControl), 2f (E2E red phase), 2g (audit-field tests) |
| **Phase 2.7** | Entity boilerplate | **Skip.** There is no new entity |
| **Phase 2.5** | Foundational infrastructure | Storage shape, both adapters, migration `058`, `ResolveGrantEntries`, and readers switched to resolve first. Every user story depends on these |
| **Phase 3** | User Story 1: Read-only mode (P1) | |
| **Phase 4** | User Story 2: individual capabilities (P1) | |
| **Phase 5** | User Story 3: gateway enforcement (P1) | |
| **Phase 6** | User Story 4: review and change (P2) | |
| **Phase 7** | User Story 5: later agent changes (P2) | |
| **Phase N** | Constitution compliance verification | **MANDATORY** |

- [x] Phase 0 (refactoring): include, as above.
- [x] Phase 2.7 (entity boilerplate): skip, because there is no new entity, port or route.

## Testing Strategy

### End-to-end acceptance tests

- **Backend**: Ginkgo v2 and Gomega, following `tests/e2e/AGENTS.md`, with dual servers and `Label("capability-selection")`.
- **Policy**: scenarios run with the real broker and ExtProc with embedded OPA, as `capability_policy_journey_test.go` does under `Label("grant-context")`.
- **UI**: scenarios run in `tests/e2e/frontend/` with page objects in `tests/e2e/pages/consent_page.go`. Each UI test also asserts the stored grant through `GET …/grants`.

| Spec Scenario | E2E Test Location | Test Description |
|---|---|---|
| US1.1 | `tests/e2e/frontend/capability_selection_test.go` | `It("shows one Google Workspace row at Full with no service or scope name and waits for the Google login")` |
| US1.2 | `tests/e2e/frontend/capability_selection_test.go` | `It("unchecks optional write capabilities when Read-only mode is switched on and stores exactly the three read-only IDs")` |
| US1.3 | `tests/e2e/frontend/capability_selection_test.go` | `It("keeps a mandatory write capability under Read-only mode and names it with Keeps write access")` |
| US1.4 | `tests/e2e/frontend/capability_selection_test.go` | `It("withholds a switched-off optional set entirely, removes its login and requests none of its scopes")` |
| US1.5 | `tests/e2e/frontend/capability_selection_test.go` | `It("removes a service from Connect Your Accounts when no checked capability needs it")` |
| US2.1 | `tests/e2e/frontend/capability_selection_test.go` | `It("shows capabilities under group headings with a locked required capability")` |
| US2.2 | `tests/e2e/frontend/capability_selection_test.go` | `It("shows Custom and Partly after adding a write capability and stores four IDs")` |
| US2.3 | `tests/e2e/frontend/capability_selection_test.go` | `It("derives Read-only from a hand-checked selection and stores the same grant as the preset")` |
| US2.4 | `tests/e2e/consent_capability_selection_test.go` | `It("rejects a selection that omits a mandatory, adds an unoffered or repeats a capability with 400 and keeps the grant")` |
| US3.1 | `tests/e2e/capability_policy_journey_test.go` | `It("forwards calendar_create_event for the custom grant and passes its four capability references")` |
| US3.2 | `tests/e2e/capability_policy_journey_test.go` | `It("denies drive_share_file for the custom grant before it reaches the MCP target")` |
| US3.3 | `tests/e2e/consent_capability_selection_test.go` | `It("requests the Calendar write scope with only the Drive and Chat read scopes, capped by the ceiling")` |
| US4.1 | `tests/e2e/frontend/capability_selection_test.go` | `It("summarises granted capabilities by group, lists withheld ones and shows connected accounts")` |
| US4.2 | `tests/e2e/frontend/capability_selection_test.go` | `It("reopens the consent screen from Change permissions with the stored selection")` |
| US5.1 | `tests/e2e/capability_policy_journey_test.go` | `It("widens a Full intent grant when the operator adds a capability to the agent's entry")` |
| US5.2 | `tests/e2e/frontend/capability_selection_test.go` | `It("keeps a fixed Full-equal grant, notes it and shows the added capability as not granted")` |
| US5.3 | `tests/e2e/consent_capability_selection_test.go` | `It("fails closed with the consent error URI when a fixed grant lacks a newly mandatory capability")` |
| US5.4 | `tests/e2e/consent_capability_selection_test.go` | `It("keeps a Full intent grant valid and returns the session-recovery error for a new unconnected service")` |

**Red phase**: Tests are written in Phase 2f against the contracts. They fail on real status codes, stored grants, policy outcomes and rendered elements. There is no `Skip`, `XIt` or `PIt`, and there are no red-phase comments.

**Test data**:

- `tests/e2e/fixtures/capabilities.go` gains the Workspace Assistant cast (eight capabilities in three groups, *View events* mandatory in the agent's entry), the Ops Copilot cast with the mandatory-write Slack set, *Manage spaces* and the Zoom capability for US5.
- US5.2 seeds an explicit eight-ID grant through the storage fixture, as a grant approved before this feature would be stored.
- The mock Google, Slack, PagerDuty and Zoom OAuth2 providers come from the existing mocks.

**Bootstrap**: production bootstrap (`app.Builder`) with the in-memory adapter. The PostgreSQL form of Full resolution, the `058` view, is covered by the migration parity test and the repository integration tests.

### Frontend Playwright and screenshots

| UI Scenario | Playwright Test Location | Screenshot |
|---|---|---|
| State A (US1.1) | `tests/e2e/frontend/capability_selection_test.go` | `consent_capabilities_state_a_full.png` |
| State B (US1.2) | same | `consent_capabilities_state_b_read_only.png` |
| State C (US2.2) | same | `consent_capabilities_state_c_custom.png` |
| State D (US1.3) | same | `consent_capabilities_state_d_keeps_write.png` |
| State E (US4.1) | same | `consent_capabilities_state_e_detail.png` |
| US5.2 | same | `consent_capabilities_fixed_full_note.png` |

Each state also asserts SC-002: no permission-set row contains a service display name or a scope string.

### Unit tests

- **Domain**:
  - table tests for every `capability/rules.go` function in data-model.md;
  - consent selection validation, including every `400` row and Full-equal storage;
  - `grantMatchesRequest` with Full entries;
  - `servicescope.Cover` with Full, undeclared-Full and missing-mandatory entries;
  - `CheckConsent` and `oauth2.Service` handling of the new reason;
  - `tokenexchange.project` with Full entries (permit lists resolved capabilities).
- **Storage**: `UserGrant.Validate` for both forms and `Copy`; the memory adapter's Full resolution.
- **Handlers**: decoding of both request forms and every `400`; response key sets (contracts/enduser-api.md § 5).
- **SPA**:
  - Vitest for `capabilitySelection.ts`, `SegmentedControl`, `PermissionSetCard`, `PermissionSetsList`, `DelegationSummary`, `DelegationDetailPage` and the overview link;
  - accessibility checks for the switch's Partly description, the locked checkboxes and keyboard operation of the preset control.

### Integration tests

- The migration tests in [contracts/migration-058.md](contracts/migration-058.md), including Go/SQL parity.
- The PostgreSQL repository tests for the three view readers gain a Full-intent case, and `user_grants` round-trips the `full` member.

**Coverage goals**: 100% of acceptance scenarios; every selection rule and resolution path table-tested; every changed repository path integration-tested.

## Complexity Tracking

| Violation | Why Needed | Simpler Alternative Rejected Because |
|---|---|---|
| None | | |

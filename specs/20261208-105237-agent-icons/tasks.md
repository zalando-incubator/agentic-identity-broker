# Tasks: Configurable Icons for Agents

**Input**: Design documents in `specs/20261208-105237-agent-icons/`.
**Prerequisites**: [spec.md](spec.md), [plan.md](plan.md), [research.md](research.md), [data-model.md](data-model.md), [contracts/agent-icons.md](contracts/agent-icons.md), [contracts/openapi-fragments.yaml](contracts/openapi-fragments.yaml), [quickstart.md](quickstart.md).
**Tests**: Mandatory, test-first (Constitution VIII, XIII). Write compiling tests with realistic assertions, observe semantic failure where the suite can run, implement, then refactor with assertions unchanged. Minimal compiling structure is permitted; placeholder assertions, pending tests, skips, and red-phase comments are not. No run evidence belongs in feature files.
**Organization**: Setup → isolated refactoring → design preconditions and all acceptance tests → foundations → US1 (P1) → US2 (P1) → US3 (P2) → compliance.

## Format: `[ID] [P?] [Story] Description`

`[P]` identifies disjoint-file work eligible for parallel execution after its prerequisites. Story tasks carry `[US1]`, `[US2]`, or `[US3]`. Paths outside links are repository-root-relative; design citations such as `spec.md:45-68` are relative to this feature directory. A task may cover several related assertions but each canonical acceptance `It` maps to exactly one scenario. Preserve completed markers for their original scope; they do not imply runtime validation or newly added corrections. T061–T071 retain completed corrections. T072–T075 own the latest ADR, contract, consent-comment, and glossary corrections and precede final T057 validation. Task IDs remain stable for resumability.

## 🔒 Feature Scope [MANDATORY]

Every task below traces to a requirement, scenario, or binding constitutional constraint. AP-01–AP-05 in [plan.md](plan.md#approval-items) require the implementation session's supplied maintainer approval covering the exact item text; these checkboxes do not grant approval. AP-03 covers one full ADR revision, not separate approvals for divergent copies. Implement only what the supplied approval covers. Preserve existing authentication, unrelated field policies, caches, page layout, service-icon behavior, and configuration. Do not repair unrelated AgentDetail casing drift or legacy identity-member presence checks, and do not remove `logoUrl` or rename icon members in 3.2.0. AP-02 includes 3.x deprecation, the 4.0.0 logo removal and wire-alignment target, SVG-or-initial on the three identity blocks, removal of the CIMD section's remote-logo path, and informational-only `CIMDMetadata.logo_uri` with unchanged delivery and no deprecation. No workflow, skill, hook, constitution, or automation change is needed.

## Phase 1: Setup (Shared Infrastructure)

- [X] T001 After verifying the implementation session's supplied approval covers AP-03, move `specs/20261208-105237-agent-icons/20261210-150016-agent-icons-image-mode.md` unchanged to `adrs/20261210-150016-agent-icons-image-mode.md`, retaining Status Accepted; register its full stem in the root `AGENTS.md` ADR index. Do not edit an ADR already on the default branch. Scope: Constitution II; plan.md:61-69. This is the first implementation task, not authorization to move it during task generation. If already moved, retain the destination and completed marker. Later feature-local revisions of this PR's unmerged ADR are published through T068 and T072 with supplied approval for the corresponding text; never revise an ADR already on the default branch.
- [X] T002 Read the scoped instructions in `internal/AGENTS.md`, `internal/domain/AGENTS.md`, `internal/adapters/AGENTS.md`, `web/AGENTS.md`, `tests/AGENTS.md`, `tests/e2e/AGENTS.md`, `tests/e2e/frontend/AGENTS.md`, and `tests/integration/AGENTS.md`; confirm the reserved `migrations/065_agent_icon_svg.{up,down}.sql` slot is still available before schema work. Scope: Constitution II, IX, XV; plan.md:13-23, research.md:24-28. If it is occupied, reconcile the feature's migration references before implementation under the approved schema decision; do not overwrite another migration.

## Phase 0: Pre-implementation Refactoring

**Purpose**: The two changes required by research.md R1/R8, with no behavior change. Execute after Setup and before Phase 2. Commit each refactor separately, ahead of all feature-behavior commits; no separate PR. T001 is a documentation prerequisite and does not change runtime behavior.

- [X] T003 Rename `internal/domain/model/service_icon.go` to `internal/domain/model/icon_svg.go` and `ValidateServiceIcon` to `ValidateIconSVG`; update callers in `internal/domain/model/thirdparty_oauth2_provider.go` and mechanical test/benchmark references in `internal/domain/model/service_icon_test.go` without changing assertions, cases, or validation. Run the existing model/thirdparty tests, `just check`, and `just telemetry-doc`, and commit this refactor alone. Scope: SR-001–SR-002, Constitution VIII; research.md:5-9.
- [X] T004 Extract the source-keyed image composition from `web/src/components/services/ServiceIcon.tsx` into `web/src/components/icons/SvgIcon.tsx`; leave ServiceIcon a thin wrapper and its existing `web/src/components/services/ServiceIcon.test.tsx` assertions unchanged. Run `just web-test` and `just web-build`, and commit this refactor alone. Scope: FR-006, SR-001, Constitution VIII/XI; research.md:50-54. Read the design guides named in T010 before this extraction.

**Checkpoint**: Existing tests pass unchanged except mechanical symbol references. Neither refactor adds Agent behavior.

## 🔒 Phase 2: Design Preconditions (Blocking Prerequisites) [MANDATORY]

**Purpose**: Complete the constitution PRECONDITIONS before feature behavior. All sub-phases below must finish before Phase 2.5. Acceptance test writing in 2f precedes implementation, including foundations.

### Phase 2a: Domain Model & Glossary [MANDATORY]

- [X] T005 Verify the Agent aggregate, icon value, ownership, copy isolation, transitions, and current-value read models in `specs/20261208-105237-agent-icons/data-model.md`; add its SVG Icon and Agent Icon definitions to the glossaries in `ARCHITECTURE.md` and root `AGENTS.md`; retain the existing architecture Service Icon definition and add the missing Service Icon entry to root `AGENTS.md`. Document the shared image-only trust boundary beside Service Icon in `ARCHITECTURE.md`. No new entity, repository, ID, or domain event. Scope: FR-007–FR-008, Constitution II/V; data-model.md:3-86; plan.md:27-58.

### Phase 2b: Configuration Design [MANDATORY]

- [X] T006 Verify the no-runtime-configuration decision in `specs/20261208-105237-agent-icons/plan.md:31-35` against the proposed implementation: no keys, defaults, feature flag, environment/CLI inputs, configuration examples, or Helm/deployment changes. Keep `examples/config/README.md` and `charts/agentic-identity-broker/` unchanged. Scope: spec.md:459-466, Constitution VII. Configuration-example and deployment-update tasks are not applicable because icons are resource data, not configuration.

### Phase 2c: API Design [MANDATORY]

- [X] T007 Verify supplied stakeholder approval covers AP-01, AP-02, and AP-05; publish the approved Admin schemas, three write policies, exact errors, examples, no-op behavior, and PUT body cap in `api/admin/openapi.yaml` (4.4.0), following `specs/20261208-105237-agent-icons/contracts/agent-icons.md:5-58` and `contracts/openapi-fragments.yaml:4-97`. Preserve unrelated fields and POST body-read behavior. Scope: API-001–API-003, Constitution IV/X. Do this before handler behavior, not by self-recording approval in spec.md or plan.md.
- [X] T008 Publish the approved three end-user members, optional/null-tolerant read semantics, detail-only approval rule, authorization, and image-only guidance in `api/enduser/openapi.yaml` (3.2.0) with an Agent icon changelog distinct from the existing 2.3.0 capabilities entry; add end-user examples to `docs/api/enduser-api.md`. Use `specs/20261208-105237-agent-icons/contracts/agent-icons.md:60-112` and `contracts/openapi-fragments.yaml:99-207`; add `ToolApprovalSingleDetail` as `allOf ToolApprovalDetail` plus optional `agent_icon_svg`, and reference it only from the single-detail response. Pending/permanent lists keep the unchanged base schema. Mark `AgentDelegation.logoUrl` and `AgentDetail.logoUrl` deprecated in favor of `iconSvg`/`icon_svg` without removing them in 3.2.0; document unpopulated 3.x compatibility and removal targeted at 4.0.0. Introduce neutral `IconSvg` in both OpenAPI documents, retain compatible `ServiceIconSvg`/`AgentIconSvg` wrappers, and reference `IconSvg` from the three end-user Agent members. Label AgentDetail's mixed-casing compatibility exception; leave unrelated casing alone. T069 owns these review revisions. Scope: API-001–API-004, Constitution IV/X.

### Phase 2d: PostgreSQL Schema Design [MANDATORY]

- [X] T009 Verify AP-04 coverage and the atomic migration design in `specs/20261208-105237-agent-icons/data-model.md:40-56`, including nullable column, named octet-length check, pre-existing rows and timestamps, no backfill/default, and rollback losing only artwork. Read `adrs/20261204-150000-postgres-only-storage.md` and plan the production migration pair `migrations/065_agent_icon_svg.{up,down}.sql`; implementation is T019 after tests. Scope: DB-001–DB-002, Constitution IX.

### Phase 2e: Frontend/Design System Review [MANDATORY IF FRONTEND]

- [X] T010 Review `web/src/design-system/docs/INDEX.md`, `DECISION_TREES.md`, `COMPONENT_PAIRING_GUIDE.md`, `COMMON_MISTAKES.md`, and `DESIGN_PRINCIPLES.md`; confirm the existing Avatar/initial compositions, semantic tokens, sizes, decorative semantics, and single-light-theme direction for all three surfaces. Confirm SvgIcon and AgentIcon are application composition, not new universal design-system primitives (no new catalog component or Storybook story). Scope: spec.md:434-440, contracts/agent-icons.md:102-112, Constitution XI.

### Phase 2f: E2E Acceptance Test Design [MANDATORY]

Use `tests/e2e/README.md`, `tests/e2e/bootstrap/`, existing fixtures, and the service-icon tests as harness patterns. Fresh migrated PostgreSQL clone and production broker bootstrap per scenario; dual servers where needed, teardown in AfterEach. Use `Describe → Context → It`, Given/When/Then, and `// Scenario X.Y from specs/20261208-105237-agent-icons/spec.md` references. Browser tests use the built frontend and existing page objects. All 13 canonical cases are written here; story phases finish them without duplicating their acceptance `It` blocks.

- [X] T011 Review the linked chronological journeys, HTTP exchanges, four editable Wireloom blocks and rendered SVGs in `specs/20261208-105237-agent-icons/spec.md:119-378` against the scenarios and approved contract. Configuration and output JWT examples are not applicable. If changing a wireframe, run `just render-wireframes specs/20261208-105237-agent-icons/spec.md` and commit its rendered SVGs. Scope: Constitution XIV; API-002.
- [X] T012 Write the three US1 backend acceptance cases in `tests/e2e/agent_icons_test.go`: 1.1 exact create/get/list source and restart durability without reseeding on embedded PostgreSQL (no `docker` label), retaining an untouched peer's source and identity; 1.5 reconciliation UUID/no-op replay, 1.6 omission through ID update and reconcile/replay with exact source, timestamps and no mutation audit, then fresh end-user response checks for retained artwork. Use the canonical mapping in plan.md:161-173. Scope: spec.md:67-72, FR-001/FR-003/FR-004/FR-008, Constitution XIII. Replacement and NULL-removal durability for SC-005 is additionally exercised through same-database adapter reopen in T021; keep the 13 canonical scenario-to-It mapping.
- [X] T013 Write the two US3 backend acceptance cases in `tests/e2e/agent_icons_test.go`: 3.1 all invalid/oversized/prohibited classes over POST, ID PUT, and both reconcile branches with no partial state or new Agent; 3.3 existing 401/ownership-403 without source and approval-list source omission. Scope: spec.md:103-105, FR-009, API-004, SR-004; contracts/agent-icons.md:114-118. Depends on T012 (same file).
- [X] T014 [P] Create `tests/e2e/pages/agent_icons_page.go` using `service_icons_page.go` patterns for source decoding, complete/naturalWidth observations, deterministic image failure, identity-scoped selectors and focus checks; reuse ConsentPage/ApprovalPage/ToolAuthorizationsPage for ordinary actions. Scope: spec.md:434-440, Constitution XIII; plan.md:175-184. This can run alongside T012–T013.
- [X] T015 Write the three US1 Playwright acceptance cases in `tests/e2e/frontend/agent_icons_test.go` (built-frontend): 1.2 set then overview/detail with unchanged identity and controls, 1.3 approval detail with unchanged arguments/actions, 1.4 replacement across all surfaces and a peer Agent retaining its own artwork. Compare exact API/data-URI source separately from positive image-load observations; assert approval list cards retain their initial. Scope: spec.md:68-70, FR-005/FR-007/FR-008; plan.md:161-173. Depends on T014.
- [X] T016 Write the four US2 Playwright acceptance cases in `tests/e2e/frontend/agent_icons_test.go`: 2.1 legacy Agent plus POST and reconcile-create omit/null variants, 2.2 forced image failure with a normal page action still working, 2.3 replacement after failure, 2.4 null removal on ID PUT and reconcile with fresh data on all surfaces. Include replayed removal no-op assertions without creating another canonical `It`. Scope: spec.md:86-89, FR-002/FR-003/FR-006/FR-007. Depends on T015 (same file).
- [X] T017 Write the US3.2 Playwright acceptance case in `tests/e2e/frontend/agent_icons_test.go` with accepted synthetic attribute/CSS/animated external-reference artwork on all three surfaces; observe zero artwork-driven requests, executions, navigation or interactive focus while the name and controls remain available. Configure descriptive screenshots for every meaningful state exercised by T015–T017, including plan.md:192-201, through the existing capture helpers; capture publication remains the existing screenshots workflow. Scope: spec.md:104, SR-001–SR-003, Constitution XIII/XIV. Depends on T016.

**Checkpoint**: 5 backend and 8 browser `It` blocks, exactly one per specification scenario. Tests compile and target actual behavior, with no pending markers or test-only production APIs. Container-backed red runs may first occur in CI on the pushed implementation commit; no local Docker setup and no waiting for container evidence before independent work.

### Phase 2g: Observability Design [MANDATORY IF TELEMETRY]

- [X] T018 Review `coding-standards/LOGGING.md` and `coding-standards/OPENTELEMETRY.md` against the affected Agent write/read paths; verify the no-new-log/span/metric decision in `specs/20261208-105237-agent-icons/research.md:62-66` and identify accepted/rejected-write sentinel tests. No new instrument, attribute namespace, or observability contract is needed under this design; retain existing value-free mutation logs and put no source in errors, logs, traces, metrics, or event references. Scope: SR-004, Constitution XV. Tests are T042.

## Phase 2.5: Foundational Infrastructure

No Phase 2.7: Agent is an existing aggregate, so no CRUD scaffold, port, or builder wiring is added.

- [X] T019 Write migration lifecycle coverage in `tests/integration/migrations/agent_icons_migration_test.go` with the existing shared PostgreSQL/migration framework: up/down/up against production migrations, pre-existing Agent identity/fields/timestamps unchanged, icons intentionally lost on down, NULL and octet-length boundaries 0/1/65,536/65,537 including multibyte values. Then create atomic `migrations/065_agent_icon_svg.up.sql` and `.down.sql` exactly per `data-model.md:40-56` (Agent.IconSVG persisted shape). Scope: DB-001–DB-002, Constitution IX. Run through `just test-integration-postgres`; embedded PostgreSQL requires no container. If startup reports an incomplete distribution, run `just postgres-prefetch` once and report a persistent startup failure rather than skipping coverage.
- [X] T020 [P] Write table-driven Agent validation/copy/JSON-exclusion tests in `internal/domain/storage/agent_icon_test.go`, then add and validate `Agent.IconSVG` in `internal/domain/storage/agent.go` via the shared validator and deep-copy it in Copy. Canonical constraints: [data-model.md:3-24](data-model.md#agent-existing-aggregate-root), `Agent.IconSVG` and [data-model.md:14-24,68-78](data-model.md#agent-icon-value-object), `AgentIcon.svg_source` (the value represented by that pointer, not a second stored field). Test exact preservation, absent state, decoded-byte boundaries, no aliasing, and source absence from generic JSON. Scope: FR-004, SR-002/SR-004, Constitution V/VIII. Can run alongside T019 after Phase 2.
- [X] T021 After T019–T020, write real PostgreSQL repository coverage in `internal/adapters/storage/postgres/agent_icons_integration_test.go`, then extend every explicit create/get/GetByIDs/list/external-ID/client-ID/client-URI/canonical lookup/update column list and binding in `internal/adapters/storage/postgres/agent_repository.go`. Round-trip exact non-ASCII source, replacements, NULL, and preserved unrelated fields; assert rejected SQL shape constraints. After committing a replacement, close and reopen the PostgreSQL adapter against the same migrated database and assert the exact replacement and an untouched peer's source and identity. Then commit NULL removal, close/reopen again, and assert absence plus the same untouched peer. Do not remigrate, reseed, or reuse in-memory results between these SC-005 checks; no new canonical E2E scenario is added. Canonical constraints: [data-model.md:3-24,40-56](data-model.md#postgresql), `Agent.IconSVG`. Keep the existing repository port and error/timeout conventions. Scope: FR-004, DB-001–DB-002, Constitution IX; plan.md:128.

**Checkpoint**: Agent's storage value and production migrations are implemented; no parallel in-memory backend or icon repository exists.

## Phase 3: User Story 1 — Give an agent a recognizable icon (Priority: P1) 🎯 MVP

**Goal**: Operator-defined artwork reaches all three authorized UI surfaces without changing identity, permissions, or controls.
**Independent Test**: Scenarios 1.1–1.6: set, retrieve/list, restart, reconcile/replay, omit, replace one of two Agents, and view fresh data on the overview/detail/approval detail. Canonical acceptance tests are T012 and T015, already written before foundations.

### Tests for User Story 1 [MANDATORY - Principle VIII]

- [X] T022 [P] [US1] Add table-driven domain tests in `internal/domain/agents/agent_icons_test.go` and `internal/domain/agents/reconcile_test.go` for omit/null/value on creation, ID update and both reconciliation branches, exact icon equality in no-op comparison, unchanged UUID/stored times/no repository write/no mutation record on replay, and existing ID PUT timestamp behavior. Use focused port fakes. Scope: FR-001–FR-004/FR-008, spec.md:67-72; data-model.md:27-38; research.md:17-22.
- [X] T023 [P] [US1] Add Admin handler contract tests in `internal/adapters/http/handlers/admin/agent_icons_test.go` for exact icon create/update/reconcile/get/list responses and absent omission; cover mixed-case and duplicate icon keys (including value→null and null→value ordering), consistent presence/value decoding, unchanged legacy identity-member presence checks, and untouched strict metadata decoding. Test both PUT bodies at exactly 1 MiB and one byte over, and maximum fully escaped annotations plus icon accepted together. Also test valid Capability Group writes at exactly 512 KiB and refusal at one byte over through an independent cap, with unchanged error behavior (T070 owns this revision). Scope: API-001–API-003, FR-001/FR-003/FR-004; contracts/agent-icons.md:5-44,114-118; research.md:17-34.
- [X] T024 [P] [US1] Add projection tests in `internal/domain/consent/agent_icons_test.go`, `internal/domain/approval/agent_icons_test.go`, and `internal/adapters/http/handlers/consent/agent_detail_icons_test.go`: present/replaced/absent current source, exact wire keys, existing batched delegation load, single approval enrichment only, pending/permanent list omission, and Agent-lookup-failure fallback. Scope: FR-005/FR-007, API-004; data-model.md:58-66; research.md:36-40.
- [X] T025 [P] [US1] Add Vitest cases in `web/src/components/icons/AgentIcon.test.tsx`, `web/src/components/consent/DelegationCard.test.tsx`, `web/src/pages/AgentGrantDetailPage.test.tsx`, `web/src/components/approvals/ApprovalRequestSummary.test.tsx`, and `web/src/services/api/consent.test.ts` for optional/null source mapping, exact encoded image, visible name/decorative semantics, unchanged controls/sizes, source-only memo rerender and peer isolation. Scope: FR-005/FR-007/FR-008, spec.md:434-440; plan.md:130,205-210. Keep shared image-state test work for T035 to avoid same-file parallel conflicts.

### Implementation for User Story 1

- [X] T026 [US1] Add IconSVGPresent to UpdateInput/ReconcileInput and preserve/clear/replace semantics in `internal/domain/agents/service.go` and `reconcile.go`; pass presence through reconcileExisting, validate the effective candidate, and include exact pointer-value equality in sameDefinition with no changes to other fields. Canonical constraints/transitions: [data-model.md:3-38](data-model.md#write-transitions), `Agent.IconSVG`; research.md:11-22; plan.md:126. Scope: FR-001–FR-003/FR-008/FR-009. Depends on T022.
- [X] T027 [US1] Implement icon request value and presence decoding in one `AgentRequest.UnmarshalJSON` using the ServiceRequest `**string` pattern; keep `canonical_id`, `client_id`, and `external_id` on their existing raw-map presence mechanism per research R3 and the ADR alternative (do not change their contract). Add toAgent mapping, response omission and both approved PUT body caps in `internal/adapters/http/handlers/admin/agents_handler.go`; pass presence to domain inputs without deciding merge policy in the handler. Preserve POST read behavior and strict metadata behavior; Capability Groups must not reuse the raised Agent cap (T070). Canonical value constraints: [data-model.md:3-38](data-model.md#agent-existing-aggregate-root), `Agent.IconSVG`; contracts/agent-icons.md:5-44; plan.md:127. Scope: FR-001/FR-003/FR-004, API-001–API-003. Depends on T023/T026.
- [X] T028 [P] [US1] Project `AgentDelegation.IconSVG` in `internal/domain/consent/service.go` from the already batch-loaded Agent; omit nil and add no query or snapshot. Canonical definition: [data-model.md:58-66](data-model.md#read-models-current-values-no-snapshots), `AgentDelegation.IconSVG`. Scope: FR-005/FR-007, API-001; plan.md:129. Depends on T024/T026.
- [X] T029 [P] [US1] Add `AgentMetadata.IconSVG` and its detail mapping in `internal/adapters/http/handlers/consent/agent_detail_handler.go`, using the existing authorized Agent load and snake_case wire name. Canonical definition: [data-model.md:58-66](data-model.md#read-models-current-values-no-snapshots), `AgentMetadata.IconSVG`. Scope: FR-005/FR-007, API-001/API-004. Depends on T024/T026.
- [X] T030 [P] [US1] Add `ApprovalDetail.AgentIconSVG` in `internal/domain/approval/service.go` and fill it only in enrichApproval; leave enrichApprovals list responses empty and retain lookup-failure behavior. Canonical definition: [data-model.md:58-66](data-model.md#read-models-current-values-no-snapshots), `ApprovalDetail.AgentIconSVG`. Scope: FR-005/FR-007, API-004. Depends on T024/T026.
- [X] T031 [US1] Add optional nullable icon fields to `web/src/types/consent.ts`; in `web/src/types/approval.ts` introduce `ToolApprovalSingleDetail extends ToolApprovalDetail` with optional nullable `agent_icon_svg`, and use it for `ApprovalDetailResponse` and `getApproval` in `web/src/services/api/approvals.ts` while list methods retain the base. Propagate the subtype through detail-page and summary props as needed; its optional addition remains compatible with list callers that supply only the base. Map Agent detail `icon_svg` to `iconSvg` in `web/src/services/api/consent.ts` without retaining stale fields or changing cache lifetimes. Canonical read constraints: [data-model.md:58-66](data-model.md#read-models-current-values-no-snapshots), `AgentDelegation.IconSVG`, `AgentMetadata.IconSVG`, and `ApprovalDetail.AgentIconSVG`; contracts/agent-icons.md:60-88. Scope: FR-004/FR-007. Depends on T025.
- [X] T032 [US1] Create the thin `web/src/components/icons/AgentIcon.tsx` wrapper over SvgIcon and compose it in `web/src/components/consent/DelegationCard.tsx`, `web/src/pages/AgentGrantDetailPage.tsx`, and `web/src/components/approvals/ApprovalRequestSummary.tsx`; add iconSvg to DelegationCard's memo comparison. Keep existing fallback space/shape/sizes and names/actions; consume the current read-model values, not snapshots. Use operator SVG or initial only: ignore legacy `logoUrl` and client `cimd_metadata.logo_uri`, including absent/loading/failed states. Keep the CIMD section's non-artwork information unchanged, add no SVG, and remove its legacy `agentLogoUrl` input/pass-through and remote-image branch through T071. Scope: FR-005–FR-008, SR-001/SR-003, spec.md:434-440; contracts/agent-icons.md:102-112; plan.md:130. Depends on T004/T025/T031.
- [X] T033 [US1] Run the affected container-free Go tests and `just web-test` for T022–T032, completing the US1 red-green-refactor cycle without relaxing assertions. Check Scenario 1.1–1.6 implementation against `tests/e2e/agent_icons_test.go` and `tests/e2e/frontend/agent_icons_test.go`; run their PostgreSQL/browser/restart coverage without Docker through the recipes in T067. This unit-validation task does not substitute for T067. Scope: Constitution VIII/XIII; spec.md:67-72.

**Checkpoint**: US1 is independently testable as the functional MVP. It is not a release cut: US2/US3 security and fallback requirements remain mandatory.

## Phase 4: User Story 2 — Recognize agents when artwork is absent or unavailable (Priority: P1)

**Goal**: Names and normal actions survive absent, failed, replaced, and removed icons.
**Independent Test**: Scenarios 2.1–2.4 on all three surfaces, with existing fallback visible, normal actions working, fresh replacement/removal honored, and no broken-image indicator. Canonical browser acceptance tests were written in T016.

### Tests for User Story 2 [MANDATORY - Principle VIII]

- [X] T034 [P] [US2] Extend `web/src/components/icons/AgentIcon.test.tsx`, `web/src/components/consent/DelegationCard.test.tsx`, `web/src/pages/AgentGrantDetailPage.test.tsx`, and `web/src/components/approvals/ApprovalRequestSummary.test.tsx` for absent/null, loading, failure, same-instance failed-source replacement, explicit removal, and source-state isolation. Cover SVG-or-initial only, including conflicting legacy `logoUrl` and client `cimd_metadata.logo_uri`: neither may replace operator artwork or supply an absent/loading/failed fallback. Assert the separate CIMD section retains existing content with neither a new SVG nor a client-logo fetch; page actions remain usable. Scope: FR-002/FR-006/FR-007, spec.md:86-89,444-450; research.md:43-60.
- [X] T035 [P] [US2] Add shared-component tests in `web/src/components/icons/SvgIcon.test.tsx` for per-source loading/load/error transitions, reset on source change, unmount/removal, URI encoding and hidden decorative semantics; keep existing `web/src/components/services/ServiceIcon.test.tsx` regression coverage passing unchanged. Scope: FR-006, SR-001, Constitution VIII; research.md:50-54.

### Implementation for User Story 2

- [X] T036 [US2] Complete any missing source-keyed error/loading/reset behavior in `web/src/components/icons/SvgIcon.tsx` and `AgentIcon.tsx`, and surface fallback composition in `web/src/components/consent/DelegationCard.tsx`, `web/src/pages/AgentGrantDetailPage.tsx`, and `web/src/components/approvals/ApprovalRequestSummary.tsx` until T034–T035 pass. Reuse working behavior from T004 rather than introducing a second state machine; preserve the SVG-or-initial rule in every state, without a legacy or CIMD remote-logo fallback. Scope: FR-002/FR-006/FR-007; contracts/agent-icons.md:102-112.
- [X] T037 [US2] Extend `internal/domain/agents/agent_icons_test.go` and `reconcile_test.go`, then close any gaps in `internal/domain/agents/service.go` and `reconcile.go` for null removal, replayed removal without a write/audit/timestamp change, and omitted/null icons on POST and reconcile creation without affecting other data. Canonical rules: [data-model.md:3-38](data-model.md#write-transitions), `Agent.IconSVG`. Scope: FR-002/FR-003/FR-008, Scenario 2.1/2.4. Reuse T022's coverage where already complete.
- [X] T038 [US2] Run the affected domain tests and `just web-test`; verify the T016 cases in `tests/e2e/frontend/agent_icons_test.go` use fresh data without changing consent cache policy, exercise normal actions, and configure screenshots for unset/failed/recovered/removed states. Execute the browser scenarios without Docker through T067; screenshot configuration here does not substitute for capture there. Scope: FR-006/FR-007, Constitution VIII/XIII; plan.md:192-201.

**Checkpoint**: All states are independently testable without requiring an operator to repair artwork before user decisions.

## Phase 5: User Story 3 — Manage artwork without changing the trust boundary (Priority: P2)

**Goal**: Every write path fails atomically on invalid input; accepted artwork remains isolated image content under unchanged authorization.
**Independent Test**: Scenarios 3.1–3.3 plus fixed-message and telemetry sentinel tests. No new source disclosure, active embedding, or external reference fetching. Canonical acceptance tests are T013 and T017.

### Tests for User Story 3 [MANDATORY - Principle VIII]

- [X] T039 [P] [US3] Extend table-driven validation tests in `internal/domain/storage/agent_icon_test.go` and no-write tests in `internal/domain/agents/agent_icons_test.go` for invalid decoded sizes, malformed roots/XML, empty/whitespace, URLs/paths/data URIs and the shared policy's prohibited constructs/DOCTYPE cases; assert fixed errors and unchanged complete Agent state on every domain write branch, using port fakes that allow required reads but reject every `Create`/`Update` on an invalid candidate. Reuse the shared validator's policy matrix instead of inventing a sanitizer. Scope: FR-009, SR-001/SR-002; data-model.md:14-38; research.md:5-15.
- [X] T040 [P] [US3] Extend `internal/adapters/http/handlers/admin/agent_icons_test.go` for invalid JSON value types, malformed/oversized/prohibited strings, all Admin write paths/branches, fixed non-echoing error envelopes, unchanged entire persisted definition, and no created record on refusal. Scope: FR-009, SR-002/SR-004, API-001; contracts/agent-icons.md:32-44,114-118.
- [X] T041 [P] [US3] Add authorization regression coverage in `internal/adapters/http/handlers/consent/agent_detail_icons_test.go` and `internal/domain/approval/agent_icons_test.go` for existing principal/ownership checks and no icon disclosure on refusal, approval list omission, and detail lookup failure without an icon. Do not invent a grant-owner restriction on authenticated Agent detail. Scope: API-004, SR-004; contracts/agent-icons.md:60-88; specs/20261208-105237-agent-icons/20261210-150016-agent-icons-image-mode.md:61-67. Coordinate with T024 before touching those files.
- [X] T042 [US3] Add captured-log sentinel assertions to `internal/domain/agents/agent_icons_logging_test.go` and the Admin handler tests after T040, covering accepted and rejected create/update/reconcile writes and reconciliation no-op logs. Verify source absence from existing spans/attributes/events as well as errors; if a touched path emits a signal, add the applicable safety assertion using production-injected test capture, not a test-only API. Scope: SR-004, Constitution XV; research.md:62-66; coding-standards/LOGGING.md and OPENTELEMETRY.md. Run its disjoint domain test file alongside T039–T041, but serialize the shared Admin test-file edit after T040.

### Implementation for User Story 3

- [X] T043 [US3] Complete any remaining pre-persistence validation and fixed-error mapping gaps in `internal/domain/storage/agent.go`, `internal/domain/agents/service.go`, `reconcile.go`, and `internal/adapters/http/handlers/admin/agents_handler.go` until T039–T042 pass. Keep the shared validator policy unchanged and do not log source or introduce signals. Canonical constraints: [data-model.md:3-38](data-model.md#agent-icon-value-object), `Agent.IconSVG`/`AgentIcon.svg_source`. Scope: FR-009, SR-001–SR-004. Existing coverage already satisfied in earlier phases must not be reimplemented.
- [X] T044 [US3] Verify and close only feature-caused image-boundary gaps in `web/src/components/icons/SvgIcon.tsx`, `AgentIcon.tsx`, and their unit tests: exact URI-encoded img source, empty alt, hidden decorative semantics, no focus/inline markup/object/embed/iframe or navigation. Retain the existing SPA response security headers without introducing a new policy. Use T017's actual-image network/execution checks, not a sanitizer claim. Scope: SR-001/SR-003, spec.md:434-440; contracts/agent-icons.md:102-112.
- [X] T045 [US3] Run the affected Go tests and `just web-test` through all invalid/authorization/sentinel/component cases; review `tests/e2e/agent_icons_test.go` and `tests/e2e/frontend/agent_icons_test.go` for the precise Scenario 3.1–3.3 observables and no weakened assertions. Obtain actual network/execution browser evidence from `just test-e2e-frontend` in T067; embedded PostgreSQL and Chromium need no Docker. Scope: Constitution VIII/XIII/XV, SR-001–SR-004.

**Checkpoint**: All three stories are implemented; isolation is not equated with sanitization or a browser resource budget.

## 🔒 Phase N: Constitution Compliance Verification [MANDATORY COMPLIANCE SECTION]

**Purpose**: Verify constitution requirements and feature-scope compliance. This maps the template's mandatory design and implementation checks to this feature without requiring unrelated changes. Record run output, failures, deferrals and remaining work only in the implementation session's result, never this directory.

### 🔒 Constitution Compliance Verification [MANDATORY]

#### Design Phase Verification [MANDATORY]

- [X] T046 Verify every task and change traces to the feature, AP-01–AP-05 were covered by the supplied approval before dependent behavior, and `ARCHITECTURE.md`, root `AGENTS.md`, and `adrs/20261210-150016-agent-icons-image-mode.md` agree with the domain/glossary and trust boundary. Keep `specs/20261208-105237-agent-icons/spec.md` and `plan.md` unchanged during implementation. Scope: Constitution II/V/X; Feature Scope & Deferred Findings.
- [X] T047 Verify the no-configuration decision still holds: `examples/config/`, its README, broker configuration and `charts/agentic-identity-broker/` require no changes; verify `api/admin/openapi.yaml`, `api/enduser/openapi.yaml`, and `docs/api/enduser-api.md` contain the approved contract and correct versions, and the migration design matches `migrations/065_agent_icon_svg.{up,down}.sql`. Scope: Constitution IV/VII/IX/X; API-001–API-004, DB-002.
- [X] T048 Verify design-system review/composition, all linked concrete journeys and editable/rendered wireframes in `specs/20261208-105237-agent-icons/spec.md`, and the 13-case mapping in `tests/e2e/agent_icons_test.go` and `tests/e2e/frontend/agent_icons_test.go`. Check exact 1:1 scenario references, Ginkgo hierarchy, fixtures, isolated production bootstrap, concrete assertions, no skips/pending/red-phase comments, and configured screenshots for every meaningful state. Scope: Constitution XI/XIII/XIV.

#### Implementation Phase Verification [MANDATORY]

**Feature Scope** (Development Requirements):

- [X] T049 Verify the complete diff against `specs/20261208-105237-agent-icons/spec.md` excludes unrelated remediation, AgentDetail casing cleanup, logoUrl removal, new dependencies/settings, and workflow/tool changes. Any user-approved out-of-scope issues appear only as Future Work, not implementation tasks. Scope: Constitution Feature Scope & Deferred Findings; research.md:82-86.

**API & Documentation** (Principles IV, X):

- [X] T050 Verify all Admin and end-user wire representations, omission/null/value semantics, fixed errors, PUT body caps, no-op timestamps and list exclusions exactly match `api/admin/openapi.yaml`, `api/enduser/openapi.yaml`, and `docs/api/enduser-api.md`, using T023/T024/T040/T041 tests. No public image route or new endpoint. Scope: API-001–API-004; Constitution IV/X.

**Architecture & Documentation** (Principle II):

- [X] T051 Verify `ARCHITECTURE.md` documents the current-value read paths and Agent Icon trust boundary, the SVG Icon, Agent Icon, and Service Icon entries are consistent across both glossaries (including the formerly missing root Service Icon entry), and both `ARCHITECTURE.md` §10 and root `AGENTS.md` index `adrs/20261210-150016-agent-icons-image-mode.md` by full stem with its partial supersession of `20261127-130441-object-labels-annotations`. T068 owns the §10 index revision. Confirm no default-branch ADR was edited, the new ADR retains Accepted, and implementation agrees with its partial supersession of `20261127-130441-object-labels-annotations`. The later addition of the partial supersession of `20261211-142229-capability-object-metadata` decision 5 and corresponding index updates is owned by T072, not this completed marker. Scope: Constitution II/V; SR-001.

**Configuration** (Principle VII):

- [X] T052 Verify no ad-hoc configuration or hidden toggle appears in `internal/ports/config.go`, `internal/config/`, or the frontend icon path, and no irrelevant examples/Helm settings were added. Existing workload ownership and deployment contracts remain unchanged. Scope: Constitution VII; spec.md:459-466.

**Database & Persistence** (Principle IX):

- [X] T053 Verify sequential atomic migration naming, explicit SQL projections, real PostgreSQL up/down/up and data-integrity/constraint coverage in `tests/integration/migrations/agent_icons_migration_test.go`, and exact source/NULL coverage for all Agent lookup/write paths in `internal/adapters/storage/postgres/agent_icons_integration_test.go`, including close/reopen on the same migrated database after replacement and again after removal, with an untouched peer verified at both stages (SC-005). Keep domain services on the existing focused port and unit tests on focused fakes; no new entity/repository or memory adapter. Scope: Constitution VI/IX; DB-001–DB-002.

**Security** (Principles I, III):

- [X] T054 Verify validation is unconditional before writes, library-based with no new crypto/resolver/fetcher, browser rendering uses image mode only, and existing authorization, page security headers and value-free mutation auditing remain intact in `internal/domain/agents/`, the affected HTTP handlers and `web/src/components/icons/`. Verify rejected requests do not alter any stored field and no source leaks in errors or telemetry. Scope: Constitution I/III; FR-009, API-004, SR-001–SR-004.

**Coding Standards** (Principle XV):

- [X] T055 Verify changed paths satisfy both review checklists in `coding-standards/LOGGING.md` and `OPENTELEMETRY.md`, existing event names/attributes remain unchanged and value-free, and T042's safety assertions pass; confirm no instrument/namespace/observability-contract addition is required and no automated check was disabled/narrowed/suppressed. Run `just telemetry-doc` after all internal Go changes and include `docs/reference/telemetry.md` only if regeneration changes it. Scope: Constitution XV; SR-004; research.md:62-66.

**Architecture Patterns** (Principle VI):

- [X] T056 Verify field policy/validation remain in `internal/domain/agents/service.go` and `reconcile.go`, handlers only parse/map, and PostgreSQL implements the unchanged repository port. Verify `internal/app/builder.go` and routing require no new construction; do not instantiate services in handlers or routing. Scope: Constitution VI/XII; plan.md:124-130.

**Testing** (Principle VIII - Unit & Integration Tests):

- [X] T057 Run `just check`, `just test`, `just web-test`, `just web-build`, and `just test-integration`; also run every other container-free `just verify` component: `just lint-plugin-test`, `just cdk-test`, `just mock-sample-agent-test`, and `just mock-upstream-oauth2-test`. Run `bash "$SECURITY_SCAN_SCRIPT" .` instead of rebuilding scanners via `just security`. Read `CONTRIBUTING.md` and `justfile` for the current gate before execution; do not rerun tool installation unless tool versions change. Resolve feature-caused failures without weakening checks; verify tests drove implementation, assertions changed minimally, and no Bash script validates code correctness. Scope: Constitution VIII; CONTRIBUTING.md full gate. Targeted Go commands from quickstart.md supplement, not replace, these recipes.

**E2E Acceptance Testing** (Principle XIII):

- [X] T058 Complete the implementation-side acceptance review of `tests/e2e/agent_icons_test.go` and `tests/e2e/frontend/agent_icons_test.go`: exactly 5 backend/8 browser cases covering all 13 scenarios, semantic assertions, unchanged test intent, proper fixtures/bootstrap/cleanup and no pending markers. Run PostgreSQL migration/repository, backend, and frontend coverage locally through T067; none needs Docker under `20261210-160625-embedded-postgres-test-servers`. Assign only actual container-backed coverage (`just test-integration-infra`, `just test-e2e-docker`, and the ExtProc suite with agentgateway scenarios) to pushed-commit container tests. Never run/enable Docker locally or claim deferred suites passed. This completed acceptance-review task does not substitute for runtime validation; leave T067 unchecked until its suites and captures succeed, and report pending container suites only in the session result. Scope: Constitution VIII/XIII; plan.md:149-208.

**Frontend** (Principle XI - if applicable):

- [X] T059 Verify the three changed surfaces and `web/src/components/icons/` use the existing design-system primitives/semantic tokens, fixed placeholder geometry, single light theme and unchanged name/control layout; verify empty alt/aria-hidden/no extra focus targets and retained WCAG 2.1 AA text/UI contrast and keyboard actions. Confirm no new universal design-system component needs Storybook. Scope: Constitution XI; spec.md:434-440.
- [X] T060 Verify screenshot calls for every meaningful configured/unset/loading-failure/recovered/replaced/removed/security state in `tests/e2e/frontend/agent_icons_test.go`, using descriptive `agent_icons_*.png` names and existing page helpers. Use existing serial capture (`E2E_CAPTURE_SCREENSHOTS=true`, one worker) and publication into `tests/e2e/screenshots/` through CI, with no workflow change. Do not assert screenshots were captured before artifact output exists. T067 runs local capture without containers and verifies output in `tests/e2e/frontend/coverage/screenshots/`; the existing workflow owns tracked screenshot publication. This task covers screenshot configuration, not runtime capture. Scope: Constitution XIII; plan.md:186-201; tests/e2e/frontend/AGENTS.md.

## Dependencies & Execution Order

### Phase Dependencies

1. Setup T001–T002 precedes everything; T001 is only executable with the supplied ADR approval.
2. Phase 0 T003/T004 follows Setup; each refactor has its own passing-regression commit before feature-behavior commits. Read T010's guides before T004; reading is not dependent on feature behavior.
3. Phase 2 T005–T018 blocks all feature implementation. T007–T009 additionally require the corresponding supplied approvals. Acceptance authoring order is T012 → T013 and T014 → T015 → T016 → T017. No test file is concurrently edited.
4. Foundations T019/T020 may proceed independently after Phase 2, then T021. No new-entity boilerplate phase applies.
5. US1 tests T022–T025 precede behavior. Domain T026 precedes the Admin adapter T027 and projections T028–T030; frontend data T031 precedes surfaces T032. T033 validates the increment.
6. US2 follows US1's working paths, adds tests T034–T035 before any completion work T036–T037, then T038. US3 tests T039–T042 precede T043–T044 and T045.
7. Phase N T046–T060 follows all story work. Retained corrections T061–T071 precede latest corrections T072–T075 and the final T057 full gate. T072 publishes the reviewed ADR before T073 documents AP-02 contract revisions; T074 corrects the consent deprecation comment and T075 aligns the Service Icon glossary. T067 retains its completed acceptance-validation scope; rerun the smallest affected tests for new corrections, without repeating unrelated implementation. Leave any change outside supplied approval unimplemented. Only actual container-backed validation and tracked screenshot publication remain with the existing CI owners after push.

### User Story Dependencies

```text
Setup → two isolated refactoring commits → all design/E2E prerequisites
  → foundations → US1 (assign/read/display/replay)
                   ├→ US2 (fallback/recover/remove)
                   └→ US3 (rejection/isolation/access)
                         → Constitution compliance + embedded-PostgreSQL/browser validation
                           → pushed-commit container tests
```

US2 and US3 have independently testable outcomes over US1's working end-to-end path, not separate deployments. They may overlap only on disjoint test files; the normal execution remains task order. Security validation is already required in foundations/US1, not postponed until US3. US3 adds defense-in-depth cases and closes feature-caused gaps, not a permissive intermediate write path.

### Acceptance Coverage

| Story | Scenario | Canonical test task | Behavior/support tasks |
| --- | --- | --- | --- |
| US1 | 1.1 create/read/list/restart | T012 | T019–T023, T026–T027 |
| US1 | 1.2 overview/detail | T015 | T024–T025, T028–T029, T031–T032 |
| US1 | 1.3 approval detail | T015 | T024–T025, T030–T032 |
| US1 | 1.4 replacement/peer isolation | T015 | T021–T032 |
| US1 | 1.5 External-ID replay | T012 | T022–T023, T026–T027 |
| US1 | 1.6 omitted-icon preservation | T012 | T022–T023, T026–T027 |
| US2 | 2.1 absent/create omit/null | T016 | T020, T022–T032, T034–T037 |
| US2 | 2.2 image failure/actions | T016 | T034–T036 |
| US2 | 2.3 failed-source replacement | T016 | T032, T034–T036 |
| US2 | 2.4 removal/current fallbacks | T016 | T021, T026–T032, T034–T037 |
| US3 | 3.1 reject without mutation | T013 | T020, T026–T027, T039–T043 |
| US3 | 3.2 browser isolation | T017 | T004, T032, T035–T036, T044 |
| US3 | 3.3 authorization/no disclosure | T013 | T024, T028–T030, T041 |

Additional non-scenario constraints: body-cap/decoding T023/T027; persistence/migration T019–T021/T053; no source in signals T020/T042/T055; no new settings/dependencies T006/T049/T052; API contracts T007–T008/T050; accessibility/tokens T010/T025/T044/T059. Success criteria SC-001–SC-006 are checked by the corresponding scenario rows, not separate duplicate acceptance tests; SC-005 additionally requires the same-database replacement/removal reopen checks in T021/T053.

### Parallel Opportunities and Examples

- Foundations: T019 migration files/tests and T020 Agent value/tests use disjoint files; T021 waits for both.
- US1: T022 domain, T023 Admin, T024 projections, T025 SPA tests are parallel after foundations. Later, T028 delegation projection, T029 detail projection, T030 approval projection are disjoint after their tests/domain prerequisite. Example: implement those three projections in parallel, then integrate them through T031–T033.
- US2: T034 Agent/surface tests and T035 SvgIcon tests can be authored in parallel after US1; do not overlap T036 implementation with either. Example: finish both test sets before completing shared image-state gaps.
- US3: T039 domain/storage and T040 Admin tests are disjoint; T041 read-boundary tests are disjoint from both. T042's domain log test may overlap them but its Admin test edit waits for T040. Example: finish T039–T041 together, then integrate T042 before T043.

## Implementation Strategy

### MVP First (User Story 1 Only)

Complete Setup, both isolated refactors, all design preconditions/acceptance authoring, foundations, then US1. Demonstrate operator assignment through authorized current-data display and exact persistence/no-op behavior. US1 is a reviewable milestone, not permission to drop US2/US3 or their tests.

### Incremental Delivery

Finish US2 fallback/recovery/removal, then US3 rejection/access/isolation, keeping earlier tests green. Do not duplicate functioning shared behavior merely to fill a task; verify existing assertions and complete only missing behavior. Run Phase N, push permitted progress, and list outstanding work and container deferrals only in the implementation session result. A checkbox records completed implementation-side work, never fabricated runtime evidence or maintainer approval.

### Additional Reanalysis Corrections

- [X] T061 Correct I1 in `data-model.md:21` to prohibit non-whitespace text outside the root without tightening the shared validator's comment/declaration/DOCTYPE policy. Scope: SR-001–SR-002; reanalysis finding I1.
- [X] T062 Reconcile I2's four successful Agent response examples in `spec.md` with the existing `canonical_id: null` serialization, preserving runtime behavior. Scope: API-002; reanalysis finding I2. Requires a planning phase because implementation keeps `spec.md` frozen.

### Additional Acceptance Integration Corrections

- [X] T063 Keep Scenario 1.1 in `tests/e2e/agent_icons_test.go` in the container-free backend suite by removing its historical Docker label; it only reopens storage and broker servers on embedded PostgreSQL. Scope: Constitution XIII; `20261210-160625-embedded-postgres-test-servers`.
- [X] T064 Use the existing overview revoke page action in Scenario 2.2 in `tests/e2e/frontend/agent_icons_test.go` while retaining its keyboard-reach, failed-image, dialog and cancellation assertions. Scope: FR-006; Constitution XIII.

- [X] T065 Extend the historical External-ID migration compatibility up/down lists in `tests/e2e/agent_external_id_upsert_test.go` with the Agent icon migration so the current broker can still exercise the historical upgrade journeys. Preserve all snapshots and migration assertions. Scope: Constitution VIII/IX; T057 regression compatibility.
- [X] T066 Isolate the page-transition animation in `web/src/pages/AgentGrantDetailPage.test.tsx` while retaining all artwork, visibility and control assertions; actual animations remain covered by production browser journeys. Scope: Constitution VIII/XI; T057 deterministic feature tests.

### Remaining Acceptance Validation

- [X] T067 Complete container-free persistence and acceptance validation for `tests/integration/migrations/agent_icons_migration_test.go`, `internal/adapters/storage/postgres/agent_icons_integration_test.go`, `tests/e2e/agent_icons_test.go`, and `tests/e2e/frontend/agent_icons_test.go`: run `just test-integration-postgres`, `just test-e2e-backend`, and `E2E_CAPTURE_SCREENSHOTS=true GINKGO_FRONTEND_PROCS=1 just test-e2e-frontend`. Verify all 13 canonical cases execute, including the same-database broker restart, replacement/removal reopen checks, and browser network/execution isolation. Confirm descriptive `agent_icons_*.png` captures exist in `tests/e2e/frontend/coverage/screenshots/` for the meaningful states in plan.md:186-201; leave tracked publication to the existing screenshots workflow. Use embedded PostgreSQL through `tests/postgrestest` with production migrations, never Docker. If startup names `just postgres-prefetch`, run it once; a repeated failure is a blocker, not a skip or a container deferral. Resolve feature-caused failures without weakening assertions, and record results only in the implementation session result. Scope: DB-001–DB-002, SC-001–SC-006, Constitution VIII/IX/XIII; `adrs/20261210-160625-embedded-postgres-test-servers.md`.

### Architecture Review Corrections

- [X] T068 Verify supplied approval covers revised AP-03, then publish the feature-local `specs/20261208-105237-agent-icons/20261210-150016-agent-icons-image-mode.md` over this PR's unmerged `adrs/20261210-150016-agent-icons-image-mode.md`, retaining Status Accepted and correcting relative links for the destination. If that ADR has since merged into the default branch, do not overwrite it; obtain approval for a superseding ADR first. Add the missing `ARCHITECTURE.md` §10 row with its full stem and partial supersession of `20261127-130441-object-labels-annotations`; verify the existing root `AGENTS.md` index row too (T051). Scope: review F1–F6, Constitution II/V; plan.md Approval Items AP-03. No approval is implied by this task.
- [X] T069 Verify supplied approval covers revised AP-01/AP-02, then update `api/enduser/openapi.yaml` to 3.2.0 with a new Agent icon changelog while retaining the existing 2.3.0 capabilities changelog. Publish neutral `IconSvg` in both `api/admin/openapi.yaml` and `api/enduser/openapi.yaml` per `contracts/openapi-fragments.yaml`; retain `ServiceIconSvg` in both APIs and Admin `AgentIconSvg` as compatible wrappers with unchanged effective constraints, and reference `IconSvg` from all three end-user Agent members. Document the mixed-casing AgentDetail exception and unpopulated 3.x `logoUrl` deprecation with removal targeted at 4.0.0; remove no wire member now. Update `docs/api/enduser-api.md` consistently. Extend existing contract tests first to assert the three refs, unchanged service constraints, correct version/changelog, and deprecation target. Scope: review F1/F5/F6, API-001–API-004, Constitution IV/V/X; research R1/R6/R7 and contracts/agent-icons.md. Depends on T068; revises T008. New review F4/F5 requirements: document `CIMDMetadata.logo_uri` as client-asserted informational metadata, never Agent identity artwork, and the Agent Icon wire-alias table with 4.0.0 alignment target, without deprecation, value changes, or renaming 3.2.0 fields. These added obligations are owned by unchecked T073, not this completed marker.
- [X] T070 After revised AP-05 approval, write independent 512 KiB/512 KiB + 1 byte Capability Group write-limit regression tests in `internal/adapters/http/handlers/admin/capability_groups_handler_test.go` alongside the Agent 1 MiB cases in `agent_icons_test.go`; verify the smaller Capability Group limit fails semantically before the fix. Then add `maxCapabilityGroupWriteBody = 512 << 10` in `capability_groups_handler.go` and stop reusing `maxAgentWriteBody`. Preserve existing body-read errors, decode behavior, strict metadata handling and valid exact-boundary acceptance. Run affected Admin handler tests, `just check`, and `just telemetry-doc`; T057/T067 own final validation. Scope: review F2, API-003, research R5, revised ADR Admin write semantics; revises T023/T027. Depends on T068/T069.
- [X] T071 After revised AP-02 approval, add failing Vitest regressions in `AgentGrantDetailPage.test.tsx`, `CIMDSection.test.tsx`, and `CIMDConsentSummary.test.tsx` showing conflicting legacy `logoUrl` and CIMD `logo_uri` cannot cause remote artwork for present/absent/loading/failed operator icons; keep assertions on domain, name, access target, service information and page actions. Remove `agentLogoUrl` from `AgentGrantDetailPage`'s CIMDSection call, from `CIMDSection` props/pass-through, and from `CIMDConsentSummary` props/remote-image branch. Replace only the obsolete direct remote-logo-rendering test with the new no-artwork contract, retaining unrelated assertions. Extend existing Scenario 1.2/2.2 browser journeys as needed to observe no logo fetch while preserving the 13-case mapping, then run `just web-test` and `just web-build`; T067 owns browser validation/screenshots. Scope: review F4, FR-005–FR-008/SR-003, research R7, contracts/agent-icons.md Browser contract; revises T032/T034. Depends on T068/T069.

### Latest Planning Reconciliation

- [X] T072 Publish the full AP-03 revision from `specs/20261208-105237-agent-icons/20261210-150016-agent-icons-image-mode.md` over this PR's unmerged `adrs/20261210-150016-agent-icons-image-mode.md`, retaining Status Accepted and requiring byte-identical working and published copies before merge (`cmp`); keep the root-relative reference paths unchanged. Name all three partial supersessions in this ADR's `ARCHITECTURE.md` §10 and root `AGENTS.md` index rows: `20261127-130441-object-labels-annotations` only on Agent PUT caps; `20261211-142229-capability-object-metadata` decision 5 only on sharing that cap with Agent writes (Capability Groups remain 512 KiB); `20261119-211813-service-icons-image-mode` only on its statement that existing agent images keep their present behavior, for `logoUrl` deprecation and removal of the CIMD remote-logo path. Verify existing independent-cap behavior and T070 assertions agree; change no body-limit behavior, service artwork, user avatars, acceptance policy, or SPA headers. Do not edit the superseded ADRs. If the destination has merged into the default branch, obtain approval for a new superseding ADR instead of overwriting it. Keep `spec.md` and `plan.md` unchanged during implementation. Depends on completed T068–T071; precedes T073–T075 and final T057. Scope: review F1–F3, Constitution II/V/X; AP-03/AP-05, research R5/R7/R12. No sign-off is implied by this task.

- [X] T073 After supplied approval covers the revised AP-02, extend the existing contract tests first to assert `CIMDMetadata.logo_uri` remains optional URI data, non-deprecated, and described as client-asserted informational metadata, never Agent identity artwork. Then publish that description in `api/enduser/openapi.yaml` and update `docs/api/enduser-api.md` with the canonical Agent Icon wire-alias table (`iconSvg`, `icon_svg`, `agent_icon_svg`) and alignment on `agent_icon_svg` with the 4.0.0 `logoUrl` removal target. Follow `contracts/agent-icons.md` Canonical concept and wire aliases / CIMD information authority and `contracts/openapi-fragments.yaml` CIMDMetadata fragment. Change no type, optionality, response value, 3.2.0 wire key, or browser behavior; implement no 4.0.0 rename/removal. Run the smallest existing contract-test suite and include it in final T057 validation. Depends on T072; extends T069 without implying these new obligations were completed. Scope: review F4/F5; API-001–API-004, Constitution IV/V/X; research R6/R7.
- [X] T074 Replace the stale `TODO: add logo_url field to Agent entity` in `internal/domain/consent/service.go` with a concise deprecation note: `logoUrl` stays unpopulated in 3.x in favor of IconSVG, with removal targeted at 4.0.0. Add no artwork field, log, or runtime behavior. Run the affected consent package tests, `just check`, and `just telemetry-doc`; include any generated reference change only if needed. Depends on T072/T073; precedes final T057. Scope: review F6; AP-02, Constitution II/V; research R7.
- [X] T075 Rewrite the `ARCHITECTURE.md` §12 Service Icon glossary entry as an SVG Icon owned by a ThirdpartyOAuth2Service, using `data-model.md` Glossary entry. Retain current-value consent/session use, no independent identity/lifecycle, independence from sessions and connection state, and URI-encoded image-only rendering; align with root `AGENTS.md` and the SVG Icon entry. Change no service behavior or accepted service-icons ADR. Depends on T072; precedes final T057. Scope: review F7; Constitution II/V, SR-001; plan.md Domain Concepts. This corrects the completed T005/T051 glossary scope rather than repeating implementation.

### Notes

No follow-up issue is required to implement this design. The existing unrelated findings in research.md stay outside implementation unless the maintainer separately authorizes an issue. Do not amend spec.md/plan.md during implementation or append run evidence anywhere in this feature directory.

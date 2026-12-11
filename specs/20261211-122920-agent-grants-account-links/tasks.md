# Tasks: Agent Grants and Service-Account Links

**Input**: [spec.md](spec.md), [plan.md](plan.md), [research.md](research.md), [data-model.md](data-model.md), [contracts/](contracts/), [quickstart.md](quickstart.md).

**Prerequisites**: Implementation requires the maintainer's approval of A1, D1, D2, D3, D4 and ADR1 in `plan.md` § Approval Items. These tasks do not record approval. T001 moves only an approved draft; keep its existing Accepted status, since merging the PR accepts it. The constitution also requires a separate Phase 2.7 scaffold PR. This worker cannot create it: implementation remains blocked until the maintainer arranges that prerequisite outside this worker or separately authorized governance changes the rule. Feature approval cannot waive it (C1/G1; plan § Scaffold prerequisite).

**Tests**: Mandatory red–green–refactor under Principles VIII and XIII. Write each test before its implementation, add only compiling scaffolding when necessary, and verify a meaningful failure before implementing the behavior. Keep assertions stable while implementing. No skips, pending markers, placeholder failures or red-phase comments. Report run evidence only in the implementation session's result, never in feature files.

**Organization**: All four stories are P1. US2 precedes US1 because grant checks need explicit links. Story numbers remain those of `spec.md`. Paths are relative to the repository root; design citations below are relative to this feature directory unless prefixed with a repository path. The reading routes below resolve those sections to line ranges for implementation handoffs. Task IDs follow execution order, including the shared-rule refactoring and transition tests. Every task cites a requirement, scenario or binding principle. No task is already complete merely because planning describes its design.

## 🔒 Feature Scope [MANDATORY]

Implement only administrative self-grants, agent-owned account links and kind-qualified grant/session identity. Preserve existing human behavior and the runtime rejection of detected agent subjects. Machine token exchange, machine session creation, new policy inputs and new credential kinds remain outside this feature (FR-017, SR-005). Do not add a dependency, configuration parameter, chart setting or UI. Exclude unrelated remediation; user-approved follow-up issue links belong in a non-checkbox Future Work note, not feature tasks.

T017 extracts shared declaration/mandatory-set checks as a behavior-preserving refactoring in a separate commit before AgentGrantSelection calls them, with existing human tests passing unchanged. Keep this commit in this PR; do not arrange another PR (Principles II, VIII).

## Phase 1: Setup

- [ ] T001 Move the maintainer-approved `specs/20261211-122920-agent-grants-account-links/adrs/20261211-130600-agent-self-grants-and-service-account-links.md` to `adrs/20261211-130600-agent-self-grants-and-service-account-links.md`, preserve Accepted status and adjust its relative links; do not amend any ADR already merged on the default branch (Principle II; plan § Approval Items, ADR1).

## 🔒 Phase 2: Design Preconditions (Blocking Prerequisites) [MANDATORY]

**Purpose**: Establish domain, API, schema, observability and acceptance-test preconditions before production behavior. Only minimal compiling scaffolding may precede the semantic red check; Phase 2.7 must meet the separate-PR requirement, not a same-PR commit substitute. Production migrations are created in Phase 2.5, after the new HTTP tests can reach the scaffold using the existing schema.

### Phase 2a: Domain Model & Glossary [MANDATORY]

- [ ] T002 Verify the approved model in `data-model.md` §§ Value objects, Entities, Ports and Rule ownership against FR-002–FR-017: Agent owns links, consent owns Agent Grant, existing capability rules own selection, and no new UUID entity or bounded context is needed (Principles V, VI).
- [ ] T003 Add canonical Agent Grant (self-grant is only its admin-resource alias), Account Link, Principal Kind and kind-qualified ownership to `ARCHITECTURE.md` § Glossary; redefine Principal/UserGrant as kind-qualified owner identifier/shared persisted record while request authentication stays human, disambiguate Principal Kind from Subject Category and Service Account Kind, and explicitly rewrite **User Delegation (UserGrant)** and **Resolved Grant** as human-kind runtime concepts, distinguish administrative self-grant from **Self-Agent Issuance** under `045-agent-subject-impersonation` (no Agent Grant consumed for issuance here), revise UserSession and Service Account definitions, and replace account-delete binding wording with link wording in the ServiceAccountService section (not unrelated cryptographic/credential bindings) and add the approved ADR index/glossary entries to `AGENTS.md` without duplicating implementation instructions (Principles II, V; data-model.md §§ Entities, Relationships).

### Phase 2b: Configuration Design [MANDATORY]

- [ ] T004 Verify the no-configuration decision in `research.md` § R14 against `internal/ports/config.go`, `examples/config/README.md` and `charts/agentic-identity-broker/`; leave them unchanged because no parameter or deployment boundary changes (Principle VII; spec § Assumptions).

### Phase 2c: API Design [MANDATORY]

- [ ] T005 Confirm the implementation session's supplied approval covers A1, D1, D2, D3, D4 and ADR1 from `plan.md` § Approval Items before changing `api/admin/openapi.yaml` or production code; do not infer approval from this task list or ADR status (Principles II, IV, X; API-005).
- [ ] T006 Apply `contracts/admin-api.md` §§ 1–4 to `api/admin/openapi.yaml` as Admin API 4.2.0, retaining its OpenAPI 3.0.3 dialect: no `propertyNames` keyword; UUID map-key rules stay in descriptions and handler tests (T038). Include link replacement/null semantics, self-grant schemas, examples, statuses, opaque ETags, conditional headers, UUID/canonical input references and UUID-only self-grant output (ignore canonical preference; no Preference-Applied or preference-related Vary), admin authentication and account-delete conflict wording. Validate the entire assembled OpenAPI document (schemas, resolved references and examples) with a 3.0.3-aware validator before handlers and again after contract edits; use repository tooling if present or report a missing validator, not a YAML-only substitute. Leave the end-user contract unchanged (API-001–API-005; analysis I1; review F7).

### Phase 2d: PostgreSQL Schema Design [MANDATORY]

- [ ] T007 Write migration tests in `tests/integration/migrations/agent_grants_migration_test.go` for every test in `contracts/migrations-059-061.md` § Tests, using the existing migration framework and embedded PostgreSQL: historical 058 rows, content/ciphertext preservation, kind uniqueness/checks/no default, guarded rollback, version constraints, composite link ownership, RESTRICT, cascade and up–down–up behavior (DB-001–DB-004; Principle IX). Exercise grant-only and session-only rollback guards separately, both synchronized grant-insert/down and session-insert/down races in each ordering, and generated session-owner integrity/canonical UUID/cascade with same-text human preservation.
- [ ] T008 Write stopped-broker transition/rollback tests in `tests/integration/migrations/agent_grants_migration_test.go` from `contracts/migrations-059-061.md` § Tests and `research.md` § R18 before T026: historical 058 fixture shutdown before 059–061, only kind-aware Builder startup afterward, same-text human preservation, compatible kind-aware restart at 061, preflight/guard refusal with agent data and stopped-broker 061/060/059 down-to-058 restart after cleanup. Keep legacy/new fixture servers from overlapping; document that the migration cannot enforce the operational drain (DB-004; analysis U1; D3).
- [ ] T009 Verify the atomic SQL design in `contracts/migrations-059-061.md` against migrations `003`, `004`, `023`, `036`, `050`, `057` and accepted `058_capability_metadata`, preserving `20261211-142229-capability-object-metadata` and its Admin API 4.1.0; require that accepted baseline to be integrated before production migration/API edits, without rewriting PR history; including exact constraint/index restoration on 059 down and loss of account choices on 061 down; reserve `059_principal_kind`, `060_user_grant_version` and `061_agent_service_account_links` up/down filenames in `migrations/` for T026 (DB-002–DB-004; Principle IX).

### Phase 2e: Frontend/Design System Review

Not applicable: no frontend, Wireloom, screenshot or design-system change is in scope. Existing frontend human-flow regressions are validated in Phase N (Principles XI, XIII).

### Phase 2f: E2E Acceptance Test Design [MANDATORY]

- [ ] T010 Create the shared Admin API fixture cast in `tests/e2e/fixtures/agent_self_grant.go`, and add test-only agent-kind session SQL seeding in `tests/e2e/fixtures/sessions.go` per `research.md` § R17; reuse suite clocks/helpers and real account-creation paths without exposing production test APIs or decrypting credentials (Scenarios 1.1–4.3; Principles I, XIII).
- [ ] T011 Review `spec.md` § Concrete Example Journeys against `contracts/admin-api.md` and create the historical-058 upgrade setup in `tests/e2e/principal_kind_isolation_test.go` using `bootstrap.NewPostgresFixtureAtVersion`; reuse `tests/e2e/capability_model_upgrade_test.go` patterns and production Builder startup only after old fixture servers/jobs are stopped and all migrations finish, per research R18/T008; no mixed-version coexistence or private migration list (Scenario 4.3; Principles IX, XIII, XIV).
- [ ] T012 [P] Write eight scenario-mapped `It()` blocks in `tests/e2e/agent_self_grant_test.go` for Scenarios 1.1–1.8: mandatory filling, read-to-write no-op with identical response bytes/ETags under both absent and canonical Prefer and after permission-set canonical-ID rename (replay saved UUIDs), ineligible selections, stale/unconditional writes, expiry lifecycle, old-incarnation PUT/DELETE after identical-body recreation, both access boundaries and mandatory/optional empty-set repairs (FR-001–FR-008; plan § Testing Strategy).
- [ ] T013 [P] Write five scenario-mapped `It()` blocks in `tests/e2e/agent_service_account_links_test.go` for Scenarios 2.1–2.5: create/read/update/reconcile/replay, no fallback and atomic invalid writes, incident link changes, last-link deletion protection and stable account UUID after rename (FR-009–FR-011; plan § Testing Strategy).
- [ ] T014 [P] Write six scenario-mapped `It()` blocks in `tests/e2e/agent_self_grant_validation_test.go` for Scenarios 3.1–3.6: mandatory missing-link repair, optional unlinked capability, literal ceiling repair, saved-ID stability, declaration repair and ceiling/capability tightening, including two production Builder servers sharing a database with A's cache warmed before B widens scopes and A rewrites (FR-012–FR-015; plan § Testing Strategy).
- [ ] T015 [P] Finish three scenario-mapped `It()` blocks in `tests/e2e/principal_kind_isolation_test.go` for Scenarios 4.1–4.3, including human refresh-token/ledger side effects and agent-kind session fixtures; use both production server boundaries and assert the unchanged counterpart's stored state after each mutation (FR-016; SR-001; research §§ R2, R3, R17).

All 22 tests use `Describe` → `Context` → `It`, per-scenario spec comments, `BeforeEach` fixtures and fresh cloned databases, real HTTP requests, response cleanup and `AfterEach` shutdown. T011 and T015 share a file and run sequentially. T012–T015 require T010, and T015 also requires T011. Do not start production behavior until T021 confirms the runnable red tests. Upgraded-schema-only tests may reach their semantic red after the foundational schema exists, but are authored here before that implementation.

### Phase 2g: Observability Design [MANDATORY IF TELEMETRY]

- [ ] T016 Read `coding-standards/LOGGING.md` and `coding-standards/OPENTELEMETRY.md`, then verify `contracts/observability.md` §§ 1–3 identifies the three post-commit self-grant audit identifiers, agent link fields, closed refusal reasons and five storage spans; identify safety/key-set assertions and confirm no new metric, attribute family, namespace or owner-visible ledger event is introduced (FR-018; SR-003–SR-004; Principle XV).

**Checkpoint**: Approved contracts, model, migration design, journeys and all acceptance assertions are ready. No UI/config task is fabricated. T018–T021 add only the structure needed to run tests, not grant/link behavior.

## Phase 0: Required Behavior-Preserving Refactoring

- [ ] T017 Extract shared pure declared-set membership and mandatory-set presence checks into `internal/domain/capability/rules.go`, with table tests in `rules_test.go`, then route `consent.Service.validateGrantStructureWithResolved` through them without changing its errors, required-entry behavior, included-service validation or mandatory-omission rejection. Add red tests for the shared helper, keep existing human tests unchanged and passing, and commit this behavior-preserving refactor separately before T045/T050. AgentGrantSelection later calls the same helpers after mandatory filling (FR-003–FR-004; Principles V, VIII; research R5; review F4).

Existing tests pass unchanged and the refactoring is committed separately before feature code, in this PR. No new runtime or API behavior is introduced here.

## Phase 2.7: Entity Boilerplate (New Admin Resource)

**Blocked external prerequisite (C1)**: T018–T021 describe the constitution-required separate scaffold PR, not permission to publish stubs in this feature PR. They cannot execute in this worker, which may only update this PR. No business-logic phase may proceed until the maintainer supplies that reviewed prerequisite and reconciles its integration/order, or separately authorized governance changes `.specify/memory/constitution.md:830-833`. Keep these tasks unchecked; a feature approval is not constitutional authorization. Do not silently turn this into a same-PR batch.

- [ ] T018 Add compiling field/type and method scaffolding in `internal/domain/id/principal_kind.go`, `internal/domain/storage/user_grant.go`, `internal/domain/storage/user_session.go`, `internal/domain/storage/agent.go` and `internal/domain/consent/agent_grant.go` following `data-model.md` §§ Value objects and Entities; reuse `id.GrantID`, and do not implement validation/selection yet (FR-002, FR-009, FR-016; Principles VIII, XIII).
- [ ] T019 Declare the three-method `AgentGrantRepository`, one-method `ServiceAccountLinkRepository` and sentinels plus `storage.GrantRevision` scaffolding in `internal/ports/storage.go` / `internal/domain/storage/user_grant.go`; declare `ServiceAccountCeilingReader` and extract the three-method `OwnershipReferenceCounter` from human repositories; add compiling adapters/accessors in `internal/adapters/storage/postgres/agent_grant_repository.go`, `service_account_link_repository.go` and `adapter.go`, following `data-model.md` § Ports; include the extracted counter adapter/accessor in `internal/adapters/storage/postgres/ownership_reference_counter.go` / `internal/adapters/storage/factory.go`, without implementing persistence yet (FR-002, FR-011; Principles VI, IX). Mark each new/extracted driven port with `//repolint:drivenport` at the end of its doc comment and preserve changed existing port markers (review F3).
- [ ] T020 Scaffold `internal/adapters/http/handlers/admin/agent_self_grant_handler.go` with 501 methods, add the handler to `internal/app/handlers.go`, wire the minimal service/handler in `internal/app/builder.go`, and register only the admin routes in `internal/adapters/http/routing/admin.go`; run `just build` (FR-001; Principles VIII, XII, XIII).
- [ ] T021 Run `just test-e2e-backend` against the authored tests and scaffold, before T026 introduces the new migrations; verify lifecycle/link assertions reach real routes and fail on feature outcomes rather than compilation or setup. Run remaining upgrade/kind-specific semantic red checks when the schema becomes available in T026, before their corresponding production behavior (Principles VIII, XIII; `tests/e2e/agent_self_grant_test.go`, `agent_service_account_links_test.go`, `principal_kind_isolation_test.go`).

**Checkpoint**: A separate scaffold PR, as required by the constitution, has supplied compiling structure and meaningfully red acceptance assertions before business logic. This prerequisite is unresolved; no same-PR exception is proposed. No stubs may remain at feature completion. T017's behavior-preserving refactoring is a distinct same-PR commit rule, not this scaffold rule (C1/G1).

## Phase 2.5: Foundational Infrastructure

**Purpose**: Required owner identity/schema support and unchanged human behavior. Complete before any user-story implementation. Tests precede each corresponding behavior.

- [ ] T022 Write stale-cache tests before changing every locked writer in `internal/domain/agents/{service,reconcile}_test.go`, `internal/domain/permissionset/service_test.go`, `internal/domain/capability/service_test.go`, `internal/domain/consent/service_test.go` and `internal/app/` wiring tests. Require storage-backed definitions for agent create/update/reconciliation, permission-set writes, group update/delete and human grant locked checks; retain cached ordinary reads. Include human consent releasing the lock and repeating pre-lock session checks when definitions change, without provider calls under lock (research R4; ADR1; DB-003; review F2).
- [ ] T023 Make T022 green by injecting separate storage-backed current-definition readers in `internal/app/builder.go` and the affected agents, permission-set, capability and human-consent services. Use them for every `CapabilityModelWriteLock` validation, while ordinary runtime/read paths keep the shared TTL resolver. Preserve human consent's existing bounded session-check retries and no-provider-call-under-lock rule; reject missing definitions. Include cross-instance regressions before T034, not merely the new Agent Grant path (research R4; ADR1; DB-003; review F2).
- [ ] T024 Add table-driven validation/copy tests in `internal/domain/id/principal_kind_test.go`, `internal/domain/storage/user_grant_test.go` and `internal/domain/storage/user_session_test.go` for missing/unknown kinds, agent grant principal mismatch, canonical agent-session principal UUID validation, the unchanged required/length boundaries of UserSession.Principal and nonzero UserSession.ServiceID, ownership preservation on copy and future-expiry checks at the write boundary (FR-002, FR-008, FR-016; data-model.md §§ Value objects, UserGrant, UserSession).
- [ ] T025 Implement and document `id.PrincipalKind` in `internal/domain/id/principal_kind.go` and `internal/domain/id/AGENTS.md`; extend validation/copy behavior in `internal/domain/storage/user_grant.go` and `user_session.go` from **data-model.md § Value objects (`id.PrincipalKind`)**, **data-model.md § UserGrant (`UserGrant.PrincipalKind`, `UserGrant.Principal`, `UserGrant.ValidUntil`, `UserGrant.GrantedPermissionSets`, `UserGrant.Version`)** and **data-model.md § UserSession (`UserSession.PrincipalKind`, `UserSession.Principal`, `UserSession.ServiceID`, canonical agent-principal validation and kind-qualified uniqueness)**. Version is repository-assigned; reads must retain expired grants. Do not expose kind/version in unchanged human response contracts (FR-002, FR-008, FR-016; SR-001).
- [ ] T026 Create `migrations/059_principal_kind.up.sql`, `059_principal_kind.down.sql`, `060_user_grant_version.up.sql`, `060_user_grant_version.down.sql`, `061_agent_service_account_links.up.sql` and `061_agent_service_account_links.down.sql` from `contracts/migrations-059-061.md`, enforcing **data-model.md § UserGrant (`UserGrant.PrincipalKind`, `UserGrant.Principal`, `UserGrant.Version` and uniqueness)**, **data-model.md § UserSession (`UserSession.PrincipalKind`, `UserSession.Principal`, `UserSession.ServiceID`, uniqueness and database-only `user_sessions.principal_agent_id` generated owner CHECK/FK/index)** and **data-model.md §§ Relationships, Database changes (`agent_service_account_links.agent_id`, `agent_service_account_links.service_id`, `agent_service_account_links.service_account_id`)**. Acquire both ACCESS EXCLUSIVE ownership-table locks before down guard reads and hold them through DDL/transaction end; implement both synchronized rollback-race cases. Run T007 tests red before the relevant DDL and green afterward (DB-001–DB-004; Principle IX).
- [ ] T027 Document the fixed-kind contracts (including by-ID Get/Update/Delete behavior) and extract all-kind deletion counts into OwnershipReferenceCounter in `internal/ports/storage.go` and `internal/ports/thirdparty_provider.go` per `research.md` § R2; reject nonhuman entity input on existing human writers rather than silently normalizing it (FR-016; SR-002; Principle IX). Require `//repolint:drivenport` at the end of every new/extracted driven-port doc comment and preserve existing directives (review F3).
- [ ] T028 Write same-text grant repository tests in `internal/adapters/storage/postgres/user_grants_test.go` and new `principal_kind_test.go` for every human read/write/delete path, ID-addressed access, upserts/version changes, joined included-service queries and all-kind deletion-protection counts (FR-016; SR-001; research § R2). Before T029, add a reflection-based port-method inventory guard and executed-case registry for UserGrantRepository; fail if an interface/method lacks a real same-text agent-row matrix case or a stale case remains (review F2).
- [ ] T029 Implement explicit human-kind filtering, inserts, kind-qualified conflict targets and record scanning/version updates in `internal/adapters/storage/postgres/user_grants.go`, including ID-addressed mutations, joins and DeleteByAgent; extract/wire all-kind protection via `OwnershipReferenceCounter` and preserve internal all-kind checks in `permission_set_repository.go` and `thirdparty_provider.go` per `research.md` § R2 (FR-016; DB-002; data-model.md § Ports, UserGrantRepository).
- [ ] T030 Write same-text session repository tests in `internal/adapters/storage/postgres/user_session_test.go` and `principal_kind_test.go` for every method, including CreateIfAbsent, ID lookup/update/delete, WithLockedSession, expiry pagination, health counts and the separately extracted all-kind CountByService protection; wrong-kind input must fail (FR-016; SR-001–SR-002; research § R2). Before T031, extend that reflection guard and executed-case registry to UserSessionRepository, UserSessionRefreshRepository, UserSessionExpiryRepository and UserSessionHealthRepository; enumerate every method, including callbacks/mutations, and fail for missing or stale cases (review F2).
- [ ] T031 Implement human-kind session SQL/scanning, conflict targets and locked updates in `internal/adapters/storage/postgres/user_session.go`, extracting/wiring all-kind CountByService through OwnershipReferenceCounter and preserving the existing `service_id` encryption context from **data-model.md § UserSession (`UserSession.PrincipalKind`, `UserSession.Principal`, `UserSession.ServiceID`, uniqueness, canonical agent-owner validation, Encryption)**; expiry/background/health readers must never load agent-kind credentials (FR-016; SR-001–SR-003).
- [ ] T032 Write key-shape/coalescing and human-writer tests in `internal/domain/oauth2session/background_refresh_test.go`, `service_refresh_concurrency_test.go` and `internal/domain/consent/service_test.go`; verify kind distinguishes owners without enabling an agent refresh path, and normal human writes explicitly set human (FR-016–FR-017; research §§ R1–R3).
- [ ] T033 Set human kind at grant/session creation in `internal/domain/consent/service.go` and `internal/domain/oauth2session/service.go`; include kind in refreshGroup/background keys in `service.go` and `background_refresh.go`. Update affected entity constructors/test fixtures under `internal/` and `tests/e2e/fixtures/` to state human kind, retaining all pre-existing behavioral assertions (FR-016; data-model.md §§ UserGrant, UserSession; research § R2).
- [ ] T034 Run `just test`, `just test-integration-postgres` and the existing human scenarios in `just test-e2e-backend`; distinguish still-red new link/grant assertions from regressions, repair foundational regressions without weakening tests, and confirm T007 migrations are green before stories begin (`internal/adapters/storage/postgres/principal_kind_test.go`; FR-016; Principles VIII, IX, XIII).

## Phase 3: User Story 2 — Choose the Service Account on the Agent (P1)

**Goal**: Persist explicit links as desired Agent state with ownership validation and deletion protection.

**Independent test**: Create/read/update/reconcile an agent, replay unchanged, rename the account and clear links; account deletion fails until the final link is gone (Scenarios 2.1–2.5; Journey 1).

### Tests for User Story 2 [MANDATORY — Principle VIII]

- [ ] T035 [P] [US2] Add map validation/deep-copy tests in `internal/domain/storage/agent_test.go`, covering zero IDs, shared-map mutation and nil/empty equality (FR-009–FR-010; data-model.md § Agent).
- [ ] T036 [P] [US2] Add PostgreSQL link tests in `internal/adapters/storage/postgres/agent_repository_test.go` and `service_account_link_repository_test.go`: all read forms including batched list/GetByIDs, atomic replacement/rollback, foreign-service/missing-account rejection, agent cascade, IsLinked and concurrent link-insert/account-delete integrity/error classification (FR-009–FR-011, FR-018; DB-003).
- [ ] T037 [P] [US2] Add focused-port tests in `internal/domain/agents/service_test.go` and `reconcile_test.go` for account ownership, missing dependencies failing closed, exact desired-state replacement, unchanged timestamps/no audit on replay and map audit keys; do not validate saved grants during link changes (FR-009–FR-010, FR-015, FR-018; research § R10).
- [ ] T038 [P] [US2] Add agent wire-contract tests in `internal/adapters/http/handlers/admin/agents_handler_test.go` for UUID-only map keys/values, malformed maps, omission/null/empty clearing, always-present response map and canonical preference leaving link UUIDs unchanged across create/update/reconciliation/list/read (API-002, API-004; contracts/admin-api.md § 1).
- [ ] T039 [P] [US2] Add service-account link-protection tests in `internal/domain/thirdparty/service_account_service_test.go` and `internal/adapters/storage/postgres/service_account_repository_test.go` for linked accounts with absent/expired grants, last-link removal, the 409 message and the FK-race conflict sentinel; rejected deletes emit no mutation audit (FR-011, FR-018; contracts/observability.md § 1).

### Implementation for User Story 2

- [ ] T040 [US2] Implement **data-model.md § Agent (`Agent.ServiceAccountLinks`)** validation, deep copy and nil/empty map behavior in `internal/domain/storage/agent.go`; implement transactional child-row replacement and batched reads in `internal/adapters/storage/postgres/agent_repository.go`, enforcing **data-model.md § Relationships (`agent_service_account_links.agent_id`, `agent_service_account_links.service_id`, `agent_service_account_links.service_account_id`)** and mapping FK failures through ErrServiceAccountLinkInvalid (FR-009–FR-010; DB-003).
- [ ] T041 [US2] Add account-reader injection, ownership validation under the existing write lock, map comparison and post-commit audit fields in `internal/domain/agents/service.go` and `reconcile.go`, enforcing **data-model.md § Agent (`Agent.ServiceAccountLinks`, Domain rules)** and `contracts/observability.md` § 1; keep stored grants untouched (FR-009–FR-010, FR-015, FR-018).
- [ ] T042 [US2] Encode/decode service_account_links in `internal/adapters/http/handlers/admin/agents_handler.go` and wire its dependencies in `internal/app/builder.go`; keep reference/ownership business rules in the agents service, not the handler (API-002; contracts/admin-api.md § 1; Principles VI, XII).
- [ ] T043 [US2] Implement IsLinked in `internal/adapters/storage/postgres/service_account_link_repository.go`, map the account-delete FK race to ErrServiceAccountLinked in `service_account_repository.go`, map it to the renamed thirdparty.ErrServiceAccountLinked in `internal/domain/thirdparty/service_account_service.go` and replace the null checker via `internal/app/builder.go`; rename ServiceAccountBindingChecker and its null type, IsBound method, bindings fields/parameters and affected tests/call sites to ServiceAccountLinkChecker, link terminology and IsLinked, with no internal compatibility aliases (FR-011; data-model.md § ServiceAccount, Deletion; research § R9; contracts/observability.md § 3).
- [ ] T044 [US2] Run `just test`, `just test-integration-postgres` and `just test-e2e-backend` for the link increment, verifying Scenarios 2.1, 2.2, 2.4 and 2.5 in `tests/e2e/agent_service_account_links_test.go`; Scenario 2.3 remains authored and runnable but its green checkpoint is T055 after US1 creates a real self-grant, with full validation at T064. Keep its saved-grant assertions unchanged, not skipped or weakened; retain expected red self-grant/dependent cases until then, with no independent link or human regression (Scenarios 2.1–2.5; SC-005).

## Phase 4: User Story 1 — Grant an Agent Capabilities for Its Own Use (P1)

**Goal**: Admin-only create/read/replace/delete with explicit saved selections, expiry and conditional concurrency.

**Independent test**: With suitable links, exercise the complete lifecycle, read-body replay, stale and unconditional mutations, ineligible/empty selections, expiry inspection and both access boundaries (Scenarios 1.1–1.8; Journeys 1–2). This increment is not shippable until US3's write-time checks and US4's isolation validation are complete.

### Tests for User Story 1 [MANDATORY — Principle VIII]

- [ ] T045 [P] [US1] Write table-driven AgentGrantSelection tests in `internal/domain/capability/rules_test.go` for omitted agent lists, EffectiveForAgent service-requirement exclusions (including absent requirements), effective tightening, mandatory filling, duplicate/unknown/ineligible entries, repeated mandatory inputs, nonempty sets, deterministic ordering and no implicit optional selection (FR-003–FR-006; research § R5).
- [ ] T046 [P] [US1] Write PostgreSQL self-grant tests in `internal/adapters/storage/postgres/agent_grant_repository_test.go` for agent-only Get/Save/Delete, expired reads, fresh GrantID/version assignment/change, create/read/delete/recreate with identical-body version reset and stale PUT/DELETE from the old incarnation, absent-row preconditions, atomic ID-plus-version predicates, insert-only nil expectation, concurrent creates and human-counterpart preservation; assert StorageError kinds/sentinels and canceled/failed writes. In `internal/adapters/storage/postgres/service_account_repository_test.go`, author the prerequisite GetCeilings tests before T051: exact linked-pair projection without credential columns, empty input, missing/mismatched pairs and synchronized two-account changes proving one statement snapshot; seed a non-empty unsupported kind directly in the test database and require the credential-free projection to retain it for domain refusal rather than drop the row or validate it as a complete account. Include the contracted span assertions (FR-002, FR-007–FR-008, FR-013, FR-016; DB-003; research §§ R6, R9).
- [ ] T047 [US1] Add `internal/domain/consent/agent_grant_dependencies_test.go` enforcing R3/R4's closed dependency allow-list for AgentGrantService constructor/options, receiver fields and service-owned helper dependencies, checking interface method sets as well as type names. Prove a human refresh revoker/ledger dependency (including one wrapped by a helper), embedded consent.Service, storage factory or unrestricted interface/callback is rejected. Permit only the listed repositories/readers, lock, clock and logger. Implement this alongside T048 before T052, and keep it passing through final wiring; #473 must extend the same guard with kind-aware identity or a continuing prohibition (FR-016–FR-017; SR-001; review F1).
- [ ] T048 [P] [US1] Write service tests with narrow port fakes and a controllable clock in `internal/domain/consent/agent_grant_test.go` for lifecycle/expiry, no-op/unchanged version and timestamps, no audit on failed/unchanged writes, stale/old-incarnation no-op rejection, unconditional Save/delete-recreate races with full fresh-validation retries up to three attempts and 412 on exhaustion, validation-before-precondition errors, absent/unknown agent handling and exact post-commit audit key sets. Use the repository fake and clock to return two changed grants with equal `UpdatedAt` but distinct `(GrantID, Version)` revisions; assert distinct ETags and stale-precondition refusal rather than timestamp-based equality (data-model.md § Strong grant version; D4). (FR-001–FR-008, FR-018; research §§ R4–R7; contracts/observability.md §§ 1–2).
- [ ] T049 [P] [US1] Write handler tests in `internal/adapters/http/handlers/admin/agent_self_grant_handler_test.go` for strict object decoding/unknown members/wrong types, 64 KiB limit, malformed UUIDs, UUID/canonical resolution and duplicate-after-resolution detection, future/null expiry, incarnation-plus-version strong/weak/malformed/stale If-Match (including well-formed old-incarnation tags), all status/error envelopes, ETag/Location and ignored self-grant canonical preferences (no Preference-Applied or preference-related Vary). Assert exact equal body bytes and ETags for GET/PUT with/without preference and after permission-set canonical-ID rename, UUID-only output and successful saved-body replay after rename (analysis I1). Include the unsupported-account-kind service error mapping to the exact `400` message naming the service, unchanged grant state and the closed `unsupported_account_kind` diagnostic, without returning/logging the unknown kind or a raw dependency error (FR-014; SR-002–SR-004; API-001, API-003–API-004; contracts/admin-api.md § 2; contracts/observability.md §§ 1–2).

### Implementation for User Story 1

- [ ] T050 [US1] After T017, implement AgentGrantSelection and SelectionError in `internal/domain/capability/rules.go` using capability.EffectiveForAgent, with **data-model.md § UserGrant (`UserGrant.GrantedPermissionSets`)** and `research.md` § R5 as the explicit-selection/nonempty/order rules; call T017's shared declared-set and mandatory-presence checks after filling, include mandatory entries without duplication and never grant an unselected optional set (FR-003–FR-006).
- [ ] T051 [US1] Implement Get/Save/Delete in `internal/adapters/storage/postgres/agent_grant_repository.go` per `data-model.md` § Ports and `research.md` § R6, persisting **data-model.md § UserGrant (`UserGrant.PrincipalKind`, `UserGrant.Principal`, `UserGrant.AgentID`, `UserGrant.ValidUntil`, `UserGrant.GrantedPermissionSets`, `UserGrant.Version` and uniqueness)**. Implement **data-model.md § Strong grant version (`GrantRevision.GrantID`, `GrantRevision.Version`)**; enforce ID-plus-version predicates atomically, generate a fresh GrantID on each incarnation, keep nil Save insert-only and surface insert conflicts for service-level retries, return the actual deleted row, use explicit SQL columns/timeouts/StorageError and the contracted storage spans. Also implement the prerequisite ServiceAccountCeilingReader.GetCeilings in `internal/adapters/storage/postgres/service_account_repository.go` and its factory accessor in `internal/adapters/storage/factory.go`, per **data-model.md § Ports (`ServiceAccountCeilingReader.GetCeilings`, selecting `ServiceAccount.ID`, `ServiceAccount.ServiceID`, `ServiceAccount.Kind`, `ServiceAccount.Scopes` only)**: one SELECT/snapshot for the exact linked pairs, no credential columns. Make T046's reader tests green here so T054 wires a working adapter, not a stub; domain link/ceiling validation remains T060–T062 (FR-002, FR-005, FR-007–FR-008, FR-013; DB-003; Principle IX).
- [ ] T052 [US1] Implement the lifecycle, selection, expiry and revision portions of Get/Replace/Delete and AgentGrantView in `internal/domain/consent/agent_grant.go` from `research.md` §§ R4–R7 and **data-model.md § Agent Grant (`AgentGrantView.Grant`, `AgentGrantView.ETag`)**, deriving identity exclusively from the target agent and enforcing **data-model.md § UserGrant (`UserGrant.ValidUntil`, `UserGrant.GrantedPermissionSets`, `UserGrant.Version`)**. Always Save against the revision read under the lock (nil for insert-only), repeat full fresh validation up to three attempts for unconditional races with 412 on exhaustion, preserve the write lock, no-op and revision/error ordering, and emit the three audit records only after committed changes with no principal key or human revocation side effects. Keep the fresh-definition and retry structure ready for US3's selected-service projection and link/ceiling checks in T060–T062; this lifecycle increment must not be delivered without them (FR-001–FR-008, FR-018; contracts/observability.md §§ 1–2).
- [ ] T053 [US1] Replace the scaffold with strict decoding, reference resolution, deterministic stored-order UUID-only result rendering (ignore canonical preferences, never read names/current declaration order for output), strong-ETag parsing and closed-reason refusal diagnostics in `internal/adapters/http/handlers/admin/agent_self_grant_handler.go`; keep all selection/expiry/ownership decisions in AgentGrantService and follow `contracts/admin-api.md` § 2 plus `contracts/observability.md` §§ 1–2 (API-001, API-003–API-004; SR-003–SR-004).
- [ ] T054 [US1] Complete production dependency wiring in `internal/app/builder.go` and `handlers.go`, passing the storage permission-set reader, **storage-backed `b.storage.Capabilities()` capability.Resolver** (never the TTL-cached service), write lock, **ServiceAccountCeilingReader** snapshot reader, clock and logger to AgentGrantService; keep `internal/adapters/http/routing/admin.go` registration-only and expose no end-user self-grant routes (FR-001, FR-017; Principles VI, XII). Inject consent.AgentGrantService for lifecycle calls and only existing `agentService` (agents.Service), PermissionSetService and CapabilityService for input reference resolution into the self-grant handler; never a repository, storage factory or driven-port resolver. Test this wiring boundary (review F3).
- [ ] T055 [US1] Run `just test`, `just test-integration-postgres` and `just test-e2e-backend` for `tests/e2e/agent_self_grant_test.go`, checking all eight lifecycle/access scenarios, Scenario 2.3 with a real self-grant (no persisted-row shortcut), and the existing human tests; US3 write-time validation cases remain the next increment (Scenarios 1.1–1.8; SC-001, SC-003).

## Phase 5: User Story 3 — Catch Unusable Grants Without Blocking Incident Changes (P1)

**Goal**: Check current mandatory links and linked ceilings on each grant write, while preserving incident-driven tightening and explicit saved membership.

**Independent test**: Fail a missing-link/ceiling write, repair it and save, then tighten declarations/links/ceilings or widen capability scopes; inspect unchanged stored IDs and reject an invalid rewrite (Scenarios 3.1–3.6; Journeys 2–3).

### Tests for User Story 3 [MANDATORY — Principle VIII]

- [ ] T056 [US3] Write selected-entry ServiceView composition tests in `internal/domain/consent/agent_grant_test.go`, reusing existing `internal/domain/capability/rules_test.go` coverage, for mandatory status within selected sets only, multi-service capabilities, shared capabilities across sets, deduplicated raw unions, optional unlinked and scope-less services; include `[read, write]` selected / `[read]` agent required scopes / `[read]` account ceiling refusing the write, without altering runtime Cover (FR-012–FR-014; research § R5).
- [ ] T057 [P] [US3] Write CeilingContains tests in `internal/domain/model/service_account_test.go` for literal containment, drive versus drive.readonly, colon scopes, empty required scopes, and undefined or empty kinds returning `ErrServiceAccountKindUnsupported` (never a missing-scope list) for both empty and non-empty required scopes, following `data-model.md` § ServiceAccount without introducing a future kind (FR-013–FR-014; SR-002).
- [ ] T058 [US3] Extend `internal/domain/consent/agent_grant_test.go` with lock-held cache-bypassing definition reads and a single all-linked-ceilings snapshot, missing definitions/pairs failing closed, a linked unsupported-kind account refusing the write with `400` naming the service even when its service is scope-less, optional or outside the selected view (research § R8); reuse T046's synchronized one-statement ceiling-snapshot adapter tests and add service-composition tests before T062 for deterministic missing-service error order, linked-scope union checks, no account auto-selection, no decryption, failure atomicity and 400-before-412 assertions; prove validation is repeated even for a request equal to stale stored selections (FR-012–FR-015; research §§ R7–R9).
- [ ] T059 [P] [US3] Extend `internal/domain/agents/reconcile_test.go`, `internal/domain/thirdparty/service_account_service_test.go` and `internal/domain/capability/rules_test.go` for link removal/rebinding to a smaller ceiling, declaration drops/new mandatory capabilities, catalogue expansion and otherwise-permitted scope widening; saved grants must not gate these operations or acquire new IDs (FR-005, FR-015; Scenarios 2.3, 3.4–3.6).

### Implementation for User Story 3

- [ ] T060 [US3] Compose existing capability.ServiceView over selected-set granted EffectiveForAgent entries in `internal/domain/consent/agent_grant.go` per `data-model.md` § Rule ownership and `research.md` § R5, merging mandatory flags and deduplicating raw scopes. Reject missing definitions first. Add no MandatoryServices/ScopesByService and never reuse the uncapped view as #473 runtime authorization (FR-012–FR-013).
- [ ] T061 [US3] Implement ServiceAccount.CeilingContains in `internal/domain/model/service_account.go` per **data-model.md § ServiceAccount (`ServiceAccount.Kind` dispatch and `ServiceAccount.CeilingContains(required []string)`)** and `research.md` § R8; return `(missing, err)` with literal flat-scope semantics for `jwt_bearer` and an error wrapping the new `ErrServiceAccountKindUnsupported` for every other kind regardless of required scopes, without provider or permission-hierarchy inference (FR-013–FR-014).
- [ ] T062 [US3] Integrate the working ServiceAccountCeilingReader from T051, injected by `internal/app/builder.go` in T054, into `internal/domain/consent/agent_grant.go`. Complete storage-backed capability.Resolve, current declaration/link reads, selected-set ServiceView and snapshot ceiling checks under CapabilityModelWriteLock in the exact order of `research.md` § R7; verify complete exact pair coverage and validate every snapshot row's kind with `model.ValidateServiceAccountKind` before selection and containment, treat a CeilingContains error as a `400` refusal naming the service (log reason `unsupported_account_kind`), and use **one SELECT/snapshot** for all linked ceilings. Never call a provider or decrypt a credential, never rewrite on GET, and do not add grant-based vetoes to agent/account/capability updates (FR-012–FR-015; SR-003, SR-005; approved D2).
- [ ] T063 [US3] Run the synchronized PostgreSQL-backed concurrency tests authored in T036/T046/T058/T014 in `internal/adapters/storage/postgres/agent_grant_repository_test.go`, `agent_repository_test.go` and `service_account_repository_test.go` for grant writes versus agent/link/capability changes under the shared lock and account-delete/link-insert races. Run Scenario 3.6 in `tests/e2e/agent_self_grant_validation_test.go` with two production Builder servers sharing one test database: warm A's capability cache through an ordinary read, widen scopes through B, then require A's rewrite to reject using fresh storage definitions. Keep Builder imports out of internal adapter tests. Synchronize two-account ceiling changes so independently read passing ceilings never coexist, and require validation to use one snapshot (reject the impossible combination); also accept a coherent snapshot followed by later tightening without veto. Include Save/delete/recreate CAS retries. Do not lock ceiling updates or claim serializable commits/permanent authorization (DB-003; research § R9; D2; SR-005).
- [ ] T064 [US3] Run `just test`, `just test-integration-postgres` and `just test-e2e-backend`, verifying all six cases in `tests/e2e/agent_self_grant_validation_test.go` and all US1/US2 cases are green with no test weakening (Scenarios 3.1–3.6; SC-002–SC-003, SC-006).

## Phase 6: User Story 4 — Keep Human and Agent Identities Separate (P1)

**Goal**: Prove the foundational kind changes cover every human path and that neither self-grant side effects nor runtime consumers cross owner namespaces.

**Independent test**: Seed identical principal text for both kinds, perform human and admin lifecycle operations and an upgrade from 058, and verify the other identity's grants, sessions, refresh tokens and visible audit history stay unchanged (Scenarios 4.1–4.3; Journey 4).

### Tests and completion for User Story 4 [MANDATORY — Principles VIII, XIII]

- [ ] T065 [P] [US4] Add no-human-side-effect tests in `internal/domain/consent/agent_grant_test.go` and `internal/app/domain_events_test.go`, proving self-grant deletion never calls the human refresh-session revoker, never emits consent.grant.revoked and never creates an owner-visible ledger record for the same-text human (FR-016, FR-018; research § R3; contracts/observability.md § 1).
- [ ] T066 [P] [US4] Extend existing tests in `internal/domain/tokenexchange/agent_subject_service_test.go`, `internal/domain/tokenexchange/human_subject_test.go`, `internal/domain/tokenexchange/grant_resolver_test.go` and `internal/domain/impersonation/subject_category_test.go`, plus approval-authentication tests in `internal/adapters/http/handlers/approval/create_handler_test.go` to prove detected agent subjects remain rejected before human-state/provider access and ordinary human resolution still uses human-kind grants; do not enable new machine resolution, claims or OPA/AuthZEN members (FR-017; SR-001, SR-005; ADR `045-agent-subject-impersonation`).
- [ ] T067 [US4] Complete a method-by-method same-text isolation matrix in `internal/adapters/storage/postgres/principal_kind_test.go`, with reflection enumeration enforcing exact interface/method coverage by executed cases (not a claimed-coverage list), covering all human repository methods listed in `data-model.md` § Ports, including ID-addressed writes and locked-refresh callbacks; fix only missing kind guards in `user_grants.go` and `user_session.go` revealed by these tests, keeping all-kind counts on the separately injected OwnershipReferenceCounter (FR-016; SR-001–SR-002; research § R2).
- [ ] T068 [US4] Verify all-kind protection in `internal/adapters/storage/postgres/principal_kind_test.go` and `tests/integration/storage/infra/service_account_test.go` for service/session/grant references, permission-set deletion and active capability deletion; retain current active/expired semantics while ensuring an agent-kind row cannot bypass a protection count (FR-016; DB-002–DB-003; research § R2).
- [ ] T069 [US4] Run `just test`, `just test-integration-postgres` and `just test-e2e-backend`, verifying the three cases in `tests/e2e/principal_kind_isolation_test.go`, upgrade preservation and all 22 new acceptance scenarios are green; if T065–T068 expose a regression, repair the owning path before marking this task complete (Scenarios 4.1–4.3; SC-004).

## Phase N: Constitution Compliance Verification [MANDATORY COMPLIANCE SECTION]

**Purpose**: Finish documentation and verify every applicable design/implementation condition. These are implementation tasks, not results from task generation.

### 🔒 Constitution Compliance Verification [MANDATORY]

#### Design Phase Verification [MANDATORY]

- [ ] T070 Verify `tasks.md`, `spec.md` and `plan.md` scope traceability and all design preconditions: glossary/model, supplied approval for A1/D1/D2/D3/D4/ADR1 and satisfaction of the separate scaffold PR/governance prerequisite, approved API in `api/admin/openapi.yaml`, atomic schema, all 22 authored scenarios and observability inventory; verify no configuration/Helm or UI work became necessary without approval (Principles II, IV, V, VII, IX–XI, XIII, XV).
- [ ] T071 Verify all four linked journeys in `spec.md` against the implemented `api/admin/openapi.yaml` and the 22 scenario comments in `tests/e2e/agent_*test.go` and `principal_kind_isolation_test.go`; ensure realistic expectations, isolated fixtures, production Builder, Given/When/Then organization, no placeholder/skipped/pending tests and only minimal fixture changes to existing tests (Principles VIII, XIII, XIV).

#### Implementation Phase Verification [MANDATORY]

**Feature Scope** (Development Requirements):

- [ ] T072 Review the changed paths against `spec.md` §§ Requirements, Assumptions and `plan.md` § Approval Items; exclude unrelated fixes and optional improvements, confirm no unapproved new external dependency/configuration/policy input, and keep any user-approved follow-up issue URLs only as Future Work notes (Feature Scope & Deferred Findings; FR-017).

**API & Documentation** (Principles IV, X):

- [ ] T073 Update `docs/guides/manage-agents-and-services.md` with self-grant/link usage, UUID routing, ETag/read-to-write examples, omission-clears-links warning, explicit optional selections, advisory-only write checks and the loss of saved account choices on migration 061 rollback; validate the walkthrough against `api/admin/openapi.yaml` and `quickstart.md`. End-user API documentation remains unchanged because its contract is unchanged (API-001–API-005; SR-005).

**Architecture & Documentation** (Principle II):

- [ ] T074 Update `ARCHITECTURE.md` storage tables, API version/endpoints, kind-qualified refresh key, self-grant service/ownership, every locked writer's storage-backed resolver, dependency allow-list and #473's inherited session-owner shape. Explicitly keep User Delegation (UserGrant) and Resolved Grant human-kind, separate self-grant from Self-Agent Issuance, and replace the ServiceAccountService account-delete binding wording with link wording while preserving unrelated bindings. Document `(GrantID, Version)` as authoritative persisted revision and #473 agent permit/result identity, leaving current human runtime/wire projections unchanged. Document research R18's mandatory drain/stop of all old brokers/jobs before 059–061, planned downtime, no mixed-version coexistence, schema-compatible kind-aware binary rollback and stopped-broker full rollback to 058 before old binaries restart. Put transition validation instructions in feature quickstart (no new operational runbook in docs/); check glossary/index references in `AGENTS.md` and `internal/domain/id/AGENTS.md`, the relocated `adrs/20261211-130600-agent-self-grants-and-service-account-links.md` and its links, without changing merged ADRs or the approval-frozen `spec.md`/`plan.md` (Principles II, V; FR-002, FR-009, FR-016).

**Configuration** (Principle VII):

- [ ] T075 Verify the diff leaves `internal/ports/config.go`, `examples/config/`, `docs/configuration.md` and `charts/agentic-identity-broker/` unchanged; no feature parameter was designed, and existing broker-owned settings must remain the only configuration path (Principle VII; research § R14).

**Database & Persistence** (Principle IX):

- [ ] T076 Verify T008's stopped-broker upgrade/rollback tests and the documented D3 no-coexistence boundary, including the operator-enforced drain rather than an insert-failure safety claim. Verify the six `migrations/059_*`, `060_*`, `061_*` files and PostgreSQL tests cover atomic up/down/re-up, both rollback-guard cases and synchronized grant/session insert races through guard-to-DDL completion, generated session-owner canonical UUID/existence/cascade, human content/ciphertext preservation, required kinds, version checks, uniqueness, composite FK/RESTRICT/cascade and races; verify every new/extracted driven-port doc comment ends with `//repolint:drivenport`, existing directives are retained, the human-port reflection inventory and executable same-text matrix agree exactly, and `internal/ports/storage.go` stays ISP-focused and repository SQL uses sqlx, explicit columns, configured timeouts and StorageError without adapter leakage (Principles VI, IX; DB-001–DB-004).

**Security** (Principles I, III):

- [ ] T077 Review `internal/domain/consent/agent_grant.go`, `internal/domain/agents/service.go`, `internal/adapters/http/handlers/admin/agent_self_grant_handler.go` and runtime rejection regressions: no kind inference, human fallback, implicit account choice, credential decryption/provider call or new crypto; all admin Host/browser/auth protections remain, and safe ownership failures cannot commit partial state (SR-001–SR-005; FR-018).

**Coding Standards** (Principle XV):

- [ ] T078 Add/finish exact audit key-set and secret-absence tests in `internal/domain/consent/agent_grant_test.go`, `internal/domain/agents/service_test.go` and `internal/adapters/http/handlers/admin/agent_self_grant_handler_test.go`; add storage-span status/name assertions in `internal/adapters/storage/postgres/agent_grant_repository_test.go` and `service_account_link_repository_test.go`, plus the ceiling-snapshot span and credential-free query assertions in `service_account_repository_test.go`. Assert no self-grant principal key, credential/summary/raw dependency error, duplicate failure audit or unchanged-write audit, and ensure the session gauge sees only human rows (contracts/observability.md §§ 1–3; Principles I, XV).
- [ ] T079 Add descriptions of the five new spans to `docs/reference/telemetry-descriptions.yaml`, run `just telemetry-doc`, and include any generated `docs/reference/telemetry.md` changes; check both coding standards' review checklists, required safety tests and registries against the changed paths, without adding metrics/namespaces or disabling/narrowing any automated check (Principle XV; contracts/observability.md § 3).

**Architecture Patterns** (Principles VI, XII):

- [ ] T080 Verify `internal/app/builder.go`, `internal/app/handlers.go`, `internal/adapters/http/routing/admin.go`, new repositories and domain services follow Builder-only wiring, registration-only routing and domain-owned invariants with focused port fakes; remove all 501/not-implemented scaffolding and production test helpers (Principles VI, IX, XII).

**Testing** (Principles VIII, XIII):

- [ ] T081 Run `just fmt`, `just check`, `just test`, `just test-integration` and `just test-integration-postgres` from the repository root; fix feature-caused failures without weakening checks/tests, confirm every new Go/Ginkgo test has a reachable failure, and keep validation evidence only in the session result (`quickstart.md` §§ 1–2; Principles VIII, IX).
- [ ] T082 Run `just test-e2e-backend` and `just test-e2e-frontend` to verify every new scenario and the unchanged human consent/session browser flows; audit 1:1 scenario coverage and ensure all applicable tests are green with stable assertions (`tests/e2e/agent_self_grant_test.go`, `agent_service_account_links_test.go`, `agent_self_grant_validation_test.go`, `principal_kind_isolation_test.go`; Principles VIII, XIII; SC-001–SC-006).
- [ ] T083 Complete the other container-free `just verify` components from `CONTRIBUTING.md`/`justfile`: `just lint-plugin-test`, `just web-test`, `just cdk-test`, `just mock-sample-agent-test` and `just mock-upstream-oauth2-test`, plus the implementation workflow's prepared `bash "$SECURITY_SCAN_SCRIPT" .` in place of `just security`. Defer `just test-e2e-extproc` (its recipe includes agentgateway container scenarios), `just test-integration-infra` and `just test-e2e-docker` to the pushed-commit container tests; existing ExtProc package/unit tests still run through `just test`. Report those as deferred, never locally validated; do not make container-free work wait for them (Principles VIII, XIII; `justfile` § verify; no workflow changes).

**Frontend** (Principle XI — if applicable): No frontend implementation was designed. T082 validates regression behavior; do not add UI components, CSS, screenshots or Wireloom work to this backend feature.

## Dependencies & Execution Order

### Design reading routes for implementation handoffs

Resolve these paths under `specs/20261211-122920-agent-grants-account-links/`. Read only the cited sections needed by the assigned task, plus the nearest repository instructions and relevant source. The task descriptions select the exact subsection within each route; the ranges are not a direction to reload every artifact for every task. Use `plan.md:104-115` for all approval-gated work and `plan.md:46-48` for the unresolved scaffold prerequisite.

**ADR relocation route**: T001 moves the feature-local ADR before later tasks read it. After that move, resolve every design/task reference to `adrs/20261211-130600-agent-self-grants-and-service-account-links.md` under the repository root, not this feature directory. T001 preserves its content and section order while fixing relative links, so the cited line ranges remain applicable; confirm them against the relocated file before each handoff. Do not edit the approval-frozen `spec.md` or `plan.md` merely to rewrite their draft-path references.

| Tasks | Authoritative sections |
|---|---|
| T001 | `adrs/20261211-130600-agent-self-grants-and-service-account-links.md:1-71` |
| T002–T003 | `spec.md:439-495`; `spec.md:519-521`; `data-model.md:5-125` |
| T004 | `research.md:205-207`; `plan.md:20-44` |
| T005–T006 | `contracts/admin-api.md:1-357`; `plan.md:104-115` |
| T007–T009 | `contracts/migrations-059-061.md:1-150`; `research.md:234-244` |
| T010–T015, T021 | `spec.md:57-135`; journey corresponding to the task at `spec.md:136-414`; `plan.md:222-261`; `research.md:227-244` |
| T016 | `contracts/observability.md:1-63` |
| T017 | `research.md:83-102`; `data-model.md:154-165` |
| T018–T020 | `plan.md:46-48`; `data-model.md:5-82`; `data-model.md:127-152`; `contracts/admin-api.md:52-334` |
| T022–T023 | `research.md:66-81`; `spec.md:506-509` |
| T024–T034 | `data-model.md:7-68`; `data-model.md:127-142`; `research.md:15-64`; `contracts/migrations-059-061.md:13-98` |
| T035–T044 | `spec.md:76-90`; `data-model.md:70-82`; `data-model.md:84-125`; `research.md:164-176`; `contracts/admin-api.md:7-50`; `contracts/admin-api.md:336-347`; `contracts/observability.md:33-43` |
| T045, T050 | `research.md:83-102`; `data-model.md:36-49`; `data-model.md:154-165` |
| T046, T051 | `research.md:104-120`; `research.md:151-162`; `data-model.md:26-49`; `data-model.md:127-142`; `contracts/observability.md:51-63` |
| T047 | `research.md:43-81`; `data-model.md:144-152`; `adrs/20261211-130600-agent-self-grants-and-service-account-links.md:19-28` |
| T048, T052 | `research.md:104-139`; `data-model.md:51-60`; `data-model.md:167-187`; `contracts/observability.md:9-49` |
| T049, T053 | `contracts/admin-api.md:52-334`; `contracts/observability.md:41-49` |
| T054–T055 | `research.md:66-81`; `research.md:178-189`; `plan.md:194-198`; `plan.md:255-261`; `plan.md:292-296`; `spec.md:57-90` |
| T056–T064 | `spec.md:92-135`; `data-model.md:76-82`; `data-model.md:154-165`; `research.md:83-102`; `research.md:122-176`; `contracts/observability.md:41-63` |
| T065–T069 | `spec.md:109-121`; `spec.md:406-414`; `research.md:15-81`; `research.md:234-244`; `data-model.md:127-152` |
| T070–T083 | Task-specific requirement in `spec.md:416-542`; `plan.md:46-115`; `quickstart.md:7-77`; `contracts/observability.md:1-63`; transition details for T074/T076 in `research.md:234-244` |

### Phase dependencies

```text
T001 approved ADR relocation
  → Phase 2 (model/API/schema/acceptance/observability design)
  → Phase 0 (T017 shared-rule extraction, separate behavior-preserving commit)
  → BLOCKED: Phase 2.7 (separate scaffold PR prerequisite; maintainer/governance action required)
  → Phase 2.5 (schema + explicit human-kind infrastructure)
  → US2 (account links)
  → US1 (self-grant lifecycle)
  → US3 (mandatory links/ceilings + tightening)
  → US4 (full owner-isolation verification)
  → Phase N (documentation + complete applicable verification)
```

- All production changes are approval-gated by T005; T001 itself requires approved ADR1. Nothing here asks for or records sign-off on the maintainer's behalf.
- T017 is a separate behavior-preserving refactoring commit before T045/T050; T022 tests precede T023 and T034. T047 is authored with T048 before T052, despite its US4 safety purpose. T008 is authored with T007 before T026 and extends T011/T015 transition coverage.
- T007 tests precede T026 migrations. T012–T015 are authored before scaffold/foundation/behavior; T021 checks HTTP red on the existing schema, and upgrade/isolation checks become runnable with T026.
- T024 precedes T025; T028 precedes T029; T030 precedes T031; T032 precedes T033. All foundation work finishes before US2 behavior.
- Each story's unit/repository/handler tests precede the corresponding implementation. US2's link persistence and validation precede US1's real writes. T044 verifies only the four independent account-link scenarios; Scenario 2.3's unchanged runnable test needs a real grant from US1 and turns green at T055, then is revalidated by T064. US3 completes write-time checks before feature delivery.
- US4's guards are implemented in foundation/US1 and verified throughout; its final phase expands the full matrix, not a late permission to add unsafe paths.
- T046's ceiling-reader tests precede its T051 adapter implementation; T054 can therefore wire a real reader. T052 implements the lifecycle/selection increment only; T056–T059 precede the remaining link/ceiling behavior in T060–T062. No lifecycle checkpoint authorizes delivery without US3 and US4.
- T063 requires T060–T062 and US2's completed link persistence. T065 and T066 can run together after US3, but T067/T068 share `principal_kind_test.go` and are sequential.
- T078 safety tests can be authored with their owning story tests and must precede the corresponding log/span behavior. T079 regeneration follows every change under `internal/` or `cmd/` and is rerun before final commit if later edits affect the reference.
- T081–T083 require all stories and documentation to be complete. Container suites are delegated to the pushed-commit runner, not attempted through Docker in the sandbox.

### User-story coverage

| Story | Scenarios | Acceptance tests authored | Story tasks | Independent outcome |
|---|---|---|---|---|
| US1 (P1) | 1.1–1.8 | T012 | T045–T055; shared prerequisite T017 | Admin lifecycle, exact selections, expiry and concurrency |
| US2 (P1) | 2.1–2.5 | T013 | T035–T044 | Explicit links, reconciliation and safe account deletion |
| US3 (P1) | 3.1–3.6 | T014 | T056–T064 | Repair feedback without blocking incident changes |
| US4 (P1) | 4.1–4.3 | T008, T011, T015 | T065–T069; shared guards T008, T047 | Same-text namespaces and safe historical upgrade |

### Requirement coverage

| Requirements | Main implementation/test tasks |
|---|---|
| FR-001–FR-002 | T018–T021, T025–T029, T046, T048–T054 |
| FR-003–FR-006 | T012, T017, T045, T048–T050, T052–T053 |
| FR-007–FR-008 | T024–T026, T046, T048–T049, T051–T053 |
| FR-009–FR-011 | T013, T035–T044, T063 |
| FR-012–FR-014 | T014, T046, T049, T051, T053, T056–T058, T060–T064 |
| FR-015 | T014, T037, T041, T059, T062–T064 |
| FR-016 | T007–T008, T011, T015, T024–T034, T046–T047, T065–T069 |
| FR-017 | T047, T054, T066, T072, T077 |
| FR-018 | T036–T043, T048, T052–T053, T065, T078 |
| API-001–API-005 | T005–T006, T038, T049, T053–T054, T073 |
| DB-001–DB-004 | T007–T009, T022–T023, T026–T031, T036, T040, T046, T051, T063, T068, T076 |
| SR-001–SR-005 | T015–T016, T027–T033, T048–T054, T058, T062, T065–T069, T077–T079 |
| SC-001–SC-006 | T044, T055, T064, T069, T081–T083 |

### Constrained-field coverage

Canonical rules remain in `data-model.md`; this index points to the implementing tasks rather than restating or changing those rules.

| Canonical definition | Implementing tasks | Test tasks |
|---|---|---|
| `data-model.md:7-20` — `id.PrincipalKind`, kind-qualified ownership | T025, T029, T031, T033 | T024, T028, T030, T032, T067 |
| `data-model.md:26-28` — `GrantRevision.GrantID`, `GrantRevision.Version` | T051, T052 | T046, T048–T049 |
| `data-model.md:36-49` — `UserGrant.PrincipalKind`, `UserGrant.Principal`, `UserGrant.AgentID`, kind-qualified uniqueness | T025, T026, T029, T051 | T007, T024, T028, T046 |
| `data-model.md:44` — `UserGrant.ValidUntil` | T025, T052 | T024, T048, T049 |
| `data-model.md:45` — `UserGrant.GrantedPermissionSets` | T050–T052 | T045–T046, T048–T049 |
| `data-model.md:46` — `UserGrant.Version` | T026, T029, T051, T052 | T007, T028, T046, T048 |
| `data-model.md:51-60` — `AgentGrantView.Grant`, `AgentGrantView.ETag` | T052, T053 | T048, T049 |
| `data-model.md:62-68` — `UserSession.PrincipalKind`, `UserSession.Principal`, `UserSession.ServiceID`, uniqueness, generated `user_sessions.principal_agent_id` and unchanged encryption | T025, T026, T031, T033 | T007, T024, T030, T032, T067 |
| `data-model.md:70-74` — `Agent.ServiceAccountLinks` | T040–T042 | T035–T038 |
| `data-model.md:76-82` — `ServiceAccount.Kind` dispatch, `ServiceAccount.CeilingContains(required []string)` and deletion protection | T043, T061, T062 | T039, T057, T058 |
| `data-model.md:84-125` — `agent_service_account_links.agent_id`, `agent_service_account_links.service_id`, `agent_service_account_links.service_account_id` and relationship constraints | T026, T040, T043 | T007, T036, T039 |
| `data-model.md:132` — ceiling-reader projection of `ServiceAccount.ID`, `ServiceAccount.ServiceID`, `ServiceAccount.Kind`, `ServiceAccount.Scopes` | T051, T062 | T046, T058, T063 |

### Increment validation rules

T021 is intentionally red. At T034, T044 and T055, run the named suites and inspect individual outcomes: every existing regression and each scenario assigned to that checkpoint must pass. Failures are expected only in explicitly later, unfinished feature scenarios, and are not suite passes. Never hide them with skips, changed assertions, disabled checks or a shell command that masks the exit status. Report the exact outstanding scenarios in the session result; claim a full command in `checks` only after it exits successfully. T064 and T069 require their full assigned acceptance coverage green; T081–T083 require all applicable container-free gates green (Principles VIII, XIII).

### Parallel opportunities and per-story examples

`[P]` means disjoint file sets once prerequisites are complete, not permission to bypass test-first order. Do not parallelize tasks that edit the same file or global test provider. In an implementation session, handoffs remain sequential as required by that workflow.

- **Acceptance design**: After T010/T011, T012, T013, T014 and T015 may be authored independently in their four scenario files.
- **US2**: T035 model tests, T036 repository tests, T037 service/reconciliation tests, T038 wire tests and T039 link-protection tests touch separate files. Then implement T040 → T041 → T042 → T043 and validate T044. The agent repository work and IsLinked share link semantics, so coordinate fixtures before integration.
- **US1**: T045 selection rules, T046 self-grant/ceiling-reader repository behavior, T048 service behavior and T049 wire behavior can be specified independently. After tests, T050 and T051 can be implemented independently, then T052 → T053 → T054 → T055 integrates them.
- **US3**: T056 selected-entry service-view composition and T058 grant-service behavior share `agent_grant_test.go` and run sequentially. T057 account-kind containment and T059 tightening regressions can run independently. T060 and T061 may proceed independently after their own red tests; T062 integrates both plus the batched ceiling adapter, then T063/T064 verify snapshot/cache concurrency and journeys.
- **US4**: T065 side-effect/ledger tests and T066 runtime rejection regressions may proceed independently. T067 then T068 expand the shared repository matrix; T069 validates both server boundaries and the upgrade.

## Implementation Strategy

1. Resolve the separate-scaffold-PR/governance prerequisite before implementation. Establish approval, contracts and all acceptance assertions; obtain the reviewed scaffold before grant/link behavior. Do not substitute a same-PR commit.
2. Deliver the schema and kind-explicit human infrastructure first; preserve existing test expectations and encryption context.
3. Build US2 as the first independently demonstrable increment. The smallest useful administrative delegation MVP is **US2 + US1 + US3**, with US4's isolation guarantees required before any release; US1 alone would omit required write-time safety checks.
4. Add exact self-grant lifecycle semantics, then complete fresh write-time validation without blocking incident tightening or implying runtime authorization.
5. Finish owner-isolation/upgrade proof and documentation, remove scaffolding, regenerate telemetry reference and pass all container-free gates. Keep container-backed validation accurately deferred to the pushed commit.
6. Mark a task complete only after its work and applicable validation pass. Keep per-run failures, red/green output, remaining task explanations and status in the session report, not this file or `quickstart.md`.

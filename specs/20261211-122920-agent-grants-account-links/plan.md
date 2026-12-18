# Implementation Plan: Agent Grants and Service-Account Links

**Branch**: `speckit/issue-472` | **Date**: 2026-12-11 | **Spec**: [spec.md](spec.md)

**Input**: Feature specification from `specs/20261211-122920-agent-grants-account-links/spec.md` (issue #472, step 2 of #478)

## Summary

Administrators grant an agent capabilities for its own use, and choose explicitly which service account the agent uses at each service.

- **Self-grant**: The admin resource `/api/agents/{agent-id}/self-grant` (`PUT`, `GET`, `DELETE`, strong ETag, optional `If-Match`) stores the self-grant as a `user_grants` row of a new **principal kind** `agent`, whose principal is the agent UUID. Responses always encode saved UUID references in stored order, ignoring canonical-reference preferences; canonical input references still resolve (Proposed A1, analysis I1).
- **Selection**: The pure capability rules add mandatory sets and capabilities, reject empty sets (FR-006, accepted) and store explicit capability IDs. Fully validated no-ops compare UUID membership independent of order and preserve original saved arrays/bytes, timestamps and revision after declaration/entry reordering.
- **Account links**: Links are part of the agent definition (`service_account_links`) and are stored in `agent_service_account_links`. A composite `RESTRICT` foreign key keeps every link inside its service and blocks deletion of a linked account.
- **Write-time checks**: Under the capability-model write lock, read agent/sets/capabilities directly from storage, reuse `EffectiveForAgent` and selected-entry `ServiceView`, then check raw granted scopes against all linked ceilings from one statement snapshot. Checks never block later tightening; runtime coverage stays with `servicescope.Cover`.
- **Human isolation**: `principal_kind` becomes part of grant and session identity. Every existing human path selects `human` in SQL. A reflection-backed integration inventory requires an executed same-text agent-row case for every human grant/session port method. An executable dependency allow-list excludes human side-effect/ledger dependencies from AgentGrantService; #473 must extend that boundary before enabling any agent facility.
- **Revision authority (Proposed D4)**: `(GrantID, Version)` is the authoritative persisted revision; `updated_at` is timestamp metadata. #473 must bind agent permits/results to the pair. Existing human runtime/wire timestamp projections do not change in this feature.
- **Upgrade boundary (Proposed, D3)**: Drain/stop every old broker and broker job before 059–061; start only schema-compatible kind-aware binaries afterward. This accepts downtime rather than mixed-version coexistence. Old-binary rollback requires a stopped-broker guarded schema rollback to 058; kind-aware compatible binary rollback can retain schema 061.
- **Out of scope**: No runtime path uses agent grants or links until #473. Proposed D5/ADR1 fixes future precedence: saved membership bounds current eligibility/links/ceilings; any mismatch denies requested access until repair, never silently trims or auto-fills. Admin API moves to `4.2.0` (additive), and migrations `059`–`061` are atomic.

### Selected architecture-review remediation

The [selected proposal](https://github.com/zalando-incubator/agentic-identity-broker/pull/725#issuecomment-7789645882) narrows this remediation to F1, F2 and F4:

- Align `contracts/observability.md` with the handler: only lifecycle-resolved targets supply `agent_id`; malformed bodies and `If-Match` headers produce `400` without rejection diagnostics (F1).
- Pass the concrete selection-reference kind into `agentGrantReferenceError`, returning permission-set or capability wording. Keep exact handler and lifecycle E2E assertions for both kinds (F2).
- Classify UUID syntax with the existing type-neutral `uuid.Parse` library, preserving malformed-reference versus dependency-outage behavior. `GrantID` remains appropriate only for the grant revision in `If-Match` (F4).

No expiry normalization, ETag-parser consolidation, constructor rewiring, schema or runtime authorization change is included.

## Technical Context

- **Language/Version**: Go (version from `go.mod`).
- **Primary Dependencies**: chi v5, sqlx and pgx v5, `log/slog`, OpenTelemetry. No new dependency.
- **Storage**: PostgreSQL.
  - New columns: `user_grants.principal_kind`, `user_grants.version`, `user_sessions.principal_kind` and generated `user_sessions.principal_agent_id` with canonical-owner check/FK/cascade/index. This fixes the ownership shape #473 inherits; no production agent session writer is added.
  - New table: `agent_service_account_links`.
  - New constraint: `UNIQUE (id, service_id)` on `service_accounts`.
- **Testing**:
  - Go `testing` with testify assertions;
  - `tests/integration/migrations` and PostgreSQL repository tests on embedded PostgreSQL (`tests/postgrestest`);
  - the Ginkgo/Gomega backend E2E suite on the PostgreSQL clone.
- **Target Platform**: Linux containers (broker and migration image). ExtProc is unchanged.
- **Project Type**: Go monorepo service. The React SPA is unchanged.
- **Performance Goals**: Human request paths keep their latency. The kind filter uses the rebuilt `(principal_kind, principal, …)` indexes. A self-grant write performs a locked check with one batched credential-free SELECT for every linked ceiling. Agent reads add one batched link query.
- **Constraints**:
  - Fail closed (SR-002).
  - No credential is decrypted or logged (SR-003).
  - Atomic migrations (Principle IX).
  - Explicit SQL columns.
  - Principals appear only as `id.Principal`.
  - No end-user API change.
- **Scale/Scope**: One self-grant per agent. Links: at most one per agent and service.

[research.md](research.md) records the design choices. Implementation is blocked on the scaffold/governance prerequisite below; technical design choices do not waive it.

### Scaffold prerequisite — governance blocker (C1/G1)

The constitution's Task List Requirements require Phase 2.7 scaffolding in a **separate PR** before business logic (`.specify/memory/constitution.md:830-833`). This workflow can update only this feature PR and cannot create that scaffold PR. Phase 2.7 therefore requires a separately authorized scaffold PR and integration of its reviewed result before Phase 2.5. No same-PR exception is proposed or authorized by Approval Items. The maintainer must either arrange that prerequisite outside this worker or amend the rule through separately authorized governance work before implementation; this worker cannot change the constitution or substitute an isolated commit. T017/T084 are different: each behavior-preserving refactoring stays a separate commit in this PR under the constitution's Phase 0 rule.

## Constitution Check

*GATE: Must pass before Phase 0 research. Re-checked after Phase 1 design (below).*

**Design Preconditions (BLOCKING)**:

- [x] **Domain Model**: [data-model.md](data-model.md) and the spec's Domain Model document the entities, the aggregate ownership (Agent owns links, Agent Grant owns selections) and the value objects (`id.PrincipalKind`, account link, grant version).
- [x] **Domain Concepts**: `ARCHITECTURE.md` and `AGENTS.md` gain Agent Grant, Account Link, Principal Kind and Grant Revision; revise Principal, UserGrant, UserSession, Service Account and Grant Context, explicitly retaining human timestamp-based wire/runtime projections (Phase 2a).
- [x] **Entity IDs**: No new UUID-keyed entity. The self-grant reuses `GrantID`, and links have a composite key. `id.PrincipalKind` is a string value type documented in `internal/domain/id/AGENTS.md` (ADR `013-strongly-typed-entity-ids`).
- [x] **Configuration Design**: No parameter is added (research R14).
- [x] **Config Examples**: None needed, because there is no parameter.
- [x] **Helm Deployment Contract**: No chart-managed parameter changes.
- [x] **API Design First**: [contracts/admin-api.md](contracts/admin-api.md) goes into `api/admin/openapi.yaml` (4.2.0) in Phase 2c, before handlers.
- [x] **API Documentation**: Changes go to `api/admin/openapi.yaml` only. `docs/guides/manage-agents-and-services.md` gains the self-grant and link usage.
- [ ] **API Changes**: These need maintainer approval of items A1 and ADR1 (§ Approval Items) before implementation.
- [x] **Database Design**: Migrations `059_principal_kind`, `060_user_grant_version` and `061_agent_service_account_links` follow go-migrate naming ([contracts/migrations-059-061.md](contracts/migrations-059-061.md)). This needs approval item D1.
- [x] **E2E Acceptance Tests**: Every scenario 1.1–4.3 is written in Phase 2f, before implementation.
- [x] **E2E Test Mapping**: The table below maps one `It()` to each scenario.
- [x] **E2E Red Phase**: Assertions target real status codes, headers, bodies and stored state. No `Skip`, `XIt` or `PIt`, and no red-phase comments.
- [x] **Frontend Playwright E2E**: Not applicable, because there is no UI change.
- [x] **Frontend Screenshots**: Not applicable.

**Implementation Considerations**:

- [x] **Security-First**:
  - The kind is required, with no default.
  - Human paths filter by kind in SQL.
  - Deletion protection counts every kind.
  - A linked service account of an unsupported kind fails the self-grant write closed, independently of the required scopes; containment returns an error, never a missing-scope list, for such a kind (research R8).
  - A same-text self-grant delete triggers no human side effect (research R3).
  - Write-time checks are documented as advisory, and #473 owns request-time enforcement (SR-005).
- [x] **Architecture Docs**: `ARCHITECTURE.md` updates the glossary, the storage tables, the admin endpoint list, the refresh-coalescing key `(principal_kind, principal, service_id)` and the API version.
- [x] **ADRs**: The new ADR draft [adrs/20261211-130600-agent-self-grants-and-service-account-links.md](adrs/20261211-130600-agent-self-grants-and-service-account-links.md) has status Accepted and is merged with this PR. It supersedes in part decision 8 of `20261125-154231-service-accounts-stored-jwt`, the cached-reader rule of `20261127-190555-capability-model` decision 5 for every writer's locked checks, and `048-authzen-delegation-pip` §10 only for future agent-kind revision binding. Runtime caches and current human bindings remain unchanged. It needs approval item ADR1.
- [x] **Library-First Security**: No cryptography is added.
- [x] **Zalando Guidelines**: Kebab-case path, snake_case members, full-replacement `PUT`, strong ETag with `If-Match`, and the existing error envelope.
- [x] **End-User Docs**: Not applicable, because the end-user API is unchanged. The admin guide is updated.
- [x] **Migration Testing**: Up, down, re-up and guard tests per contract.
- [x] **Hexagonal Architecture**: `consent.AgentGrantService` and `agents.Service` depend on ports. The rules are pure functions in `capability/rules.go` and `model.ServiceAccount`. Handlers decode, resolve references and map errors only.
- [x] **Persistence Patterns**:
  - ISP ports `AgentGrantRepository` (3 methods) and `ServiceAccountLinkRepository` (1 method) in `internal/ports/storage.go`;
  - one-method `ServiceAccountCeilingReader` (shared snapshot), read-only `AgentGrantAgentReader` (`Get`/`GetByCanonicalID` only), and three distinct one-method all-kind protection counters; human grant core/query interfaces have 6/5 methods and session core/query interfaces 6/4, with separate one-method refresh/expiry/health ports and no oversized recombination (data-model Ports; C2/F7);
  - the PostgreSQL adapter with sqlx and `StorageError` wrapping;
  - integration tests on embedded PostgreSQL.

**Gate result**: API/schema/ADR sign-off remains required before implementation. The separate-scaffold-PR prerequisite is also unresolved and cannot be waived through feature approval (C1/G1).

### Post-design re-check

- [x] Phase 1 introduced no configuration, chart, UI or end-user API change.
- [x] Every new error path reuses the admin error envelope and existing statuses (`400`, `404`, `409`, `412`).
- [x] Migrations stay atomic, and ADR `039-concurrent-session-expiry-index` is not extended.
- [x] The observability contract adds storage spans only. No metric or span attribute is added, and audit records follow LOGGING.md ([contracts/observability.md](contracts/observability.md)).
- [x] ADR `045-agent-subject-impersonation` decision 6 stays in force until #473. ADR1 explicitly supersedes `048-authzen-delegation-pip` §10 only for #473's future agent-kind revision binding; current human exchange/AuthZEN bindings and wire/runtime behavior stay unchanged (F1).

## Approval Items

| ID | Type | Decision | Details |
|---|---|---|---|
| A1 | API | **Proposed** — Admin API 4.2.0: the `/api/agents/{agent-id}/self-grant` resource (`PUT` 201/200, `GET`, `DELETE` 204, opaque incarnation-safe strong ETag, deterministic saved-UUID-only responses ignoring canonical preferences while accepting canonical input references, fully validated order-independent no-ops retaining saved arrays/bytes/timestamps/revision, optional `If-Match`, `400`/`404`/`412` including a fail-closed `400` naming the service for a linked account of an unsupported kind, bounded unconditional-write retries ending in `412`); `service_account_links` (service UUID → account UUID) on agent reads, creates, updates and reconciliation, where an omitted or `null` member clears links; the account-delete `409` reason changes to "linked by an agent" | specs/20261211-122920-agent-grants-account-links/contracts/admin-api.md:1-361 |
| D1 | Decision | **Proposed** — Persisted schema: required `principal_kind` (`human`/`agent`, no default) in grant/session identity with existing rows migrated as human; generated session agent-owner UUID with canonical-principal check, FK and cascade on owner deletion that #473 must inherit (or supersede via ADR/migration); `user_grants.version`; `agent_service_account_links` with composite `RESTRICT` FK (061 rollback loses account choices); 059 down locks both ownership tables before checking and refuses agent-kind rows | specs/20261211-122920-agent-grants-account-links/contracts/migrations-059-061.md:13-150 |
| D2 | Decision | **Proposed** — Ceiling updates do not take the capability-model write lock. Validate all linked ceilings in one statement snapshot with cache-bypassing locked definitions; later/concurrent post-snapshot tightening remains possible under FR-015. This promises a coherent validation point, not serializable grant/account commits or permanent validity | specs/20261211-122920-agent-grants-account-links/research.md:151-162 |
| D3 | Decision | **Proposed** — Drain/stop all old brokers and broker jobs before 059–061, accepting a planned availability interruption and no mixed-version coexistence. Binary rollback at 061 requires a compatible kind-aware binary; return to a kind-unaware release requires stopped-broker cleanup/preflight and 061/060/guarded 059 down to 058. SQL does not enforce the operational drain | specs/20261211-122920-agent-grants-account-links/research.md:234-244 |
| D4 | Decision | **Proposed** — `(GrantID, Version)` is the authoritative persisted grant revision, with `updated_at` only timestamp metadata. #473 must bind agent permits/exchange-result reuse to that pair; ADR1 supersedes `048-authzen-delegation-pip` §10 only for that future agent-kind revision component. Human runtime/wire projections and all other principal/agent/scope binding checks remain unchanged here. Alternative: timestamp authority with same-tick collision risk | specs/20261211-122920-agent-grants-account-links/data-model.md:30 |
| D5 | Decision | **Proposed** — #473 must authorize only the intersection of saved explicit membership, current EffectiveForAgent eligibility, current links and current ceilings, with expiry/current mandatory conditions satisfied; any mismatch denies requested access until repair rather than silently trimming stale entries, auto-filling mandatory capabilities or adding declared access. Runtime scopes stay with servicescope.Cover. Alternative: defer precedence to #473's ADR | specs/20261211-122920-agent-grants-account-links/research.md:246-250 |
| ADR1 | ADR | New ADR `20261211-130600-agent-self-grants-and-service-account-links` (Status: Accepted; merging this PR accepts it): principal kind, human-only CRUD and separate all-kind protection counts, self-grant incarnation/CAS, agent-owned links and session integrity, cache-bypassing advisory raw-scope checks and common ceiling snapshot. It supersedes in part decision 8 of `20261125-154231-service-accounts-stored-jwt` and the cached-reader rule of `20261127-190555-capability-model` decision 5 for every locked writer; also supersedes `048-authzen-delegation-pip` §10 for future agent-kind revision binding only, and records saved-versus-current denial precedence (D5), capability-only required links, focused core/query ports, one-method protection counters and read-only agent-reader injection, the closed dependency allow-list/principal-state inventory, executable isolation coverage, UUID-only strong-validator rendering, authoritative grant revision, #473 session-ownership inheritance and drained upgrade/rollback boundary | specs/20261211-122920-agent-grants-account-links/adrs/20261211-130600-agent-self-grants-and-service-account-links.md:1-73 |

The clarification on empty selections (FR-006) was accepted through the clarification comment and needs no approval item. ADR1 already has Status Accepted; the PR is its proposal and merging accepts it under Principle II, with no later status transition or standalone ADR-acceptance vote. The pipeline's pre-implementation sign-off still covers A1, consequential choices D1–D5 and the ADR text before relocation; it does not claim that they have been approved or amend Principle II (F6).

## Project Structure

### Documentation (this feature)

```text
specs/20261211-122920-agent-grants-account-links/
├── spec.md
├── plan.md              # this file
├── research.md          # Phase 0
├── data-model.md        # Phase 1
├── quickstart.md        # Phase 1
├── contracts/
│   ├── admin-api.md
│   ├── migrations-059-061.md
│   └── observability.md
├── adrs/
│   └── 20261211-130600-agent-self-grants-and-service-account-links.md   # moved to adrs/ by the first task
├── checklists/requirements.md
└── tasks.md             # dependency-ordered implementation and validation checklist
```

### Source code and documentation affected

```text
adrs/20261211-130600-agent-self-grants-and-service-account-links.md     # moved from the feature directory
ARCHITECTURE.md                                    # glossary, storage, admin endpoints, refresh key, API version
AGENTS.md                                          # ADR index row, glossary rows (Agent Grant, Account Link, Principal Kind)
api/admin/openapi.yaml                             # 4.2.0
migrations/059_principal_kind, 060_user_grant_version, 061_agent_service_account_links ({up,down}.sql)

internal/domain/id/principal_kind.go (new), AGENTS.md            # id.PrincipalKind
internal/domain/storage/user_grant.go, user_session.go, agent.go # PrincipalKind, Version, ServiceAccountLinks
internal/domain/model/service_account.go                         # CeilingContains
internal/domain/capability/rules.go                              # AgentGrantSelection, SelectionError, shared declared/mandatory-set checks; reuse EffectiveForAgent/ServiceView
internal/domain/consent/agent_grant.go (new)                     # AgentGrantService
internal/domain/consent/service.go                               # human kind, shared set checks, fresh locked definitions
internal/domain/permissionset/service.go, capability/service.go  # storage-backed locked definition checks
internal/domain/consent/agent_grant_dependencies_test.go (new)    # closed dependency allow-list
internal/domain/agents/service.go, reconcile.go                  # link validation, comparison, audit
internal/domain/thirdparty/service_account_service.go            # link-protection message
internal/domain/oauth2session/service.go, background_refresh.go  # kind in coalescing keys
internal/ports/storage.go                                        # AgentGrantRepository, ServiceAccountLinkRepository, ceiling/agent readers, three one-method counters, split human core/query ports
internal/adapters/storage/factory.go                            # new narrow-port accessors
internal/adapters/storage/postgres/user_grants.go, user_session.go, agent_repository.go,
  service_account_repository.go, agent_grant_repository.go (new), service_account_link_repository.go (new),
  ownership_reference_counter.go (new), adapter.go
internal/adapters/http/handlers/admin/agent_self_grant_handler.go (new), agents_handler.go
internal/adapters/http/routing/admin.go                          # self-grant routes
internal/app/builder.go                                          # wiring (Principle XII)

docs/guides/manage-agents-and-services.md                        # self-grant and links
docs/reference/telemetry-descriptions.yaml, docs/reference/telemetry.md   # storage spans

tests/integration/migrations/agent_grants_migration_test.go (new)
internal/adapters/storage/postgres/*_test.go                     # repository and kind-isolation tests
tests/e2e/agent_self_grant_test.go (new), agent_service_account_links_test.go (new),
  agent_self_grant_validation_test.go (new), principal_kind_isolation_test.go (new)
tests/e2e/fixtures/agent_self_grant.go (new), sessions.go       # cast from the spec, agent-kind session seeding
```

**Structure Decision**: This is the existing hexagonal monorepo layout. No new `domain/X/` package is added: Agent Grant joins the `consent` context, and links join the `agents` context.

## Design and Implementation Approach

0. **Transition safety**: Document and test research R18's drained upgrade, compatible kind-aware binary rollback and guarded full-schema rollback. Never admit old readers/deleters after 059.
1. **Kind foundation (Phase 2.5)**:
   - Add `id.PrincipalKind`, the entity fields and migration `059`.
   - First split human core/query ports and extract per-consumer one-method protection counters with accessors/consumer/fake wiring in T084's separate behavior-preserving commit. Then make every human repository method write and filter `human`, and put the kind into the refresh keys.
   - Rerun the existing test suites unchanged as the regression proof.
2. **Version and links (Phase 2.5)**:
   - Add migrations `060` and `061`.
   - Persist `ServiceAccountLinks` in the agent repository transaction.
   - Add `ServiceAccountLinkRepository.IsLinked` and map the foreign-key violations (research R9).
3. **User Story 2, links**:
   - `agents.Service` validates links and includes them in reconciliation and audit records.
   - The agents handler encodes and decodes the member.
   - `ServiceAccountService` is wired with the link checker.
4. **User Story 1, self-grant**:
   - Add the pure selection rules (research R5), `AgentGrantRepository` and the lifecycle/selection portions of `consent.AgentGrantService` (research R7).
   - Test and implement the prerequisite one-snapshot ceiling-reader adapter before wiring it into the service (tasks T046/T051 before T054). Its selected-service validation is the next increment, not a stub dependency for the lifecycle checkpoint.
   - Add the handler and routes. Builder injects `consent.AgentGrantService` for lifecycle calls and only existing `PermissionSetService` and `CapabilityService` for selection-reference resolution into the self-grant handler; AgentGrantService resolves the UUID/canonical target path and owns unknown-agent errors; never storage ports or a repository-backed resolver. Response rendering uses saved UUIDs only. This increment is not deliverable until US3's write-time checks and US4's isolation validation are complete.
5. **User Story 3, write-time checks**: Compose existing selected-entry `ServiceView`, use the storage-backed capability resolver and the already implemented one-snapshot ceiling reader, validate every linked account's kind (unsupported kinds fail closed), then call `CeilingContains`, treating its error as a refusal. All existing capability-model writers also use storage-backed definitions for locked checks, with distinct cached runtime readers; human pre-lock provider/session checks and bounded rechecking stay unchanged. Keep raw feedback scopes distinct from `servicescope.Cover` runtime caps. Prove that valid agent/link/ceiling/capability changes are never refused because of a stored Agent Grant.
6. **User Story 4, isolation**: Add the repository and E2E tests for same-text identities, no human side effects, and the dependency allow-list test from research R3. Reuse shared declaration/mandatory-set checks in human and agent callers without changing human errors or omission behavior.
7. **Documentation**: ARCHITECTURE.md, AGENTS.md, the admin guide, the telemetry reference, and moving the ADR into `adrs/`.

## Implementation Phase Overview

| Phase | Purpose | Applies |
|-------|---------|---------|
| **Phase 0** | Required pre-implementation refactoring | **Include.** T017 extracts shared declaration/mandatory-set checks and T084 splits human ports/accessors/consumer wiring, each behavior-preserving in a separate commit with existing tests unchanged and passing before feature behavior in this PR; follow ADR relocation and Phase 2 approval/contract preconditions. |
| **Phase 1** | Setup | Move the approved ADR into `adrs/` first; perform Phase 2 design preconditions and Phase 0 before feature code |
| **Phase 2** | Design preconditions: domain model, config, API, DB, E2E, observability | **MANDATORY**: 2a glossary, 2b config (none), 2c OpenAPI 4.2.0, 2d migration design and tests, 2f authored E2E assertions, 2g observability. 2e skipped: no UI |
| **Phase 2.7** | Entity boilerplate | **Include; blocked prerequisite.** The constitution requires a separate scaffold PR before business logic. This worker cannot create it; see Scaffold prerequisite above. Do not execute it as a same-PR commit batch |
| **Phase 2.5** | Foundational infrastructure | Principal kind, version, the links table and the human-only repository contracts. Every story depends on them |
| **Phase 3** | User Story 2: account links (P1) | Comes first because self-grant checks need links |
| **Phase 4** | User Story 1: self-grant lifecycle (P1) | |
| **Phase 5** | User Story 3: write-time checks and tightening (P1) | |
| **Phase 6** | User Story 4: identity isolation (P1) | |
| **Phase N** | Constitution compliance verification | **MANDATORY** |

- [x] Phase 0 (refactoring): include T017's shared declaration/mandatory-set extraction and T084's human-port/accessor/consumer split as distinct behavior-preserving commits before their feature behavior.
- [x] Phase 2.7 (entity boilerplate): include, because there is a new admin resource with a new port and adapter; its separate-PR prerequisite is not yet satisfied.

## Testing Strategy

### End-to-end acceptance tests

- **Framework**: Ginkgo v2 and Gomega, following `tests/e2e/AGENTS.md`.
- **Servers**: The dual servers come from `bootstrap.NewAdminTestServer` and `bootstrap.NewEndUserTestServer` on a cloned, migrated PostgreSQL database.
- **Spec references**: Each file names its scenarios with `// Scenario X.Y from specs/20261211-122920-agent-grants-account-links/spec.md`.

| Spec Scenario | E2E Test Location | Test Description |
|---|---|---|
| 1.1 | `tests/e2e/agent_self_grant_test.go` | `It("adds the mandatory set and capabilities to a requested optional selection")` |
| 1.2 | `tests/e2e/agent_self_grant_test.go` | `It("accepts a read body back unchanged with the same selections and ETag")` |
| 1.3 | `tests/e2e/agent_self_grant_test.go` | `It("refuses an undeclared set or an ineligible capability and keeps the previous grant")` |
| 1.4 | `tests/e2e/agent_self_grant_test.go` | `It("refuses stale replacements and deletions including a recreated grant and lets unconditional writes win")` |
| 1.5 | `tests/e2e/agent_self_grant_test.go` | `It("keeps an expired grant readable until deletion and treats an omitted expiry as indefinite")` |
| 1.6 | `tests/e2e/agent_self_grant_test.go` | `It("exposes no self-grant operation to a caller without operator access or on the end-user server")` |
| 1.7 | `tests/e2e/agent_self_grant_test.go` | `It("requires an explicit capability for a mandatory set without mandatory capabilities")` |
| 1.8 | `tests/e2e/agent_self_grant_test.go` | `It("refuses an explicitly selected optional set that would be empty and stores an explicit choice")` |
| 2.1 | `tests/e2e/agent_service_account_links_test.go` | `It("keeps the agent UUID and the exact links across create, read, update and reconciliation")` |
| 2.2 | `tests/e2e/agent_service_account_links_test.go` | `It("selects no account by itself and refuses missing or foreign accounts without a partial write")` |
| 2.3 | `tests/e2e/agent_service_account_links_test.go` | `It("allows changing or removing a link without changing the saved grant")` |
| 2.4 | `tests/e2e/agent_service_account_links_test.go` | `It("refuses to delete a linked account with 409 until every link is removed")` |
| 2.5 | `tests/e2e/agent_service_account_links_test.go` | `It("keeps the link to the same account UUID after a rename")` |
| 3.1 | `tests/e2e/agent_self_grant_validation_test.go` | `It("refuses a mandatory capability on an unlinked service and accepts it once linked")` |
| 3.2 | `tests/e2e/agent_self_grant_validation_test.go` | `It("saves an optional capability on an unlinked service without creating a link")` |
| 3.3 | `tests/e2e/agent_self_grant_validation_test.go` | `It("refuses scopes outside the linked ceiling literally and accepts the exact scope")` |
| 3.4 | `tests/e2e/agent_self_grant_validation_test.go` | `It("returns the saved capability IDs after a set or declaration broadens")` |
| 3.5 | `tests/e2e/agent_self_grant_validation_test.go` | `It("allows a declaration change that makes the grant stale and refuses the stale rewrite")` |
| 3.6 | `tests/e2e/agent_self_grant_validation_test.go` | `It("allows lowering the ceiling or widening a capability and refuses the next rewrite")` |
| 4.1 | `tests/e2e/principal_kind_isolation_test.go` | `It("leaves a same-text human grant unchanged through self-grant create, replace and delete")` |
| 4.2 | `tests/e2e/principal_kind_isolation_test.go` | `It("shows and changes only human-kind grants and sessions in human flows")` |
| 4.3 | `tests/e2e/principal_kind_isolation_test.go` | `It("keeps grants and sessions from before the upgrade as human")` |

**Red phase**: The tests are written in Phase 2f against [contracts/admin-api.md](contracts/admin-api.md). Phase 2.7 adds only compiling structure, and the HTTP lifecycle/link assertions run against the existing schema before Phase 2.5 introduces the production migrations. They fail on real status codes, ETags, bodies and stored state, not setup or compilation. Upgrade/kind-specific assertions become runnable with the foundational schema and are exercised before their corresponding behavior. Each migration, repository and domain behavior also follows its own test-first cycle; no recorded red-run evidence is required.

**Test data**:

- **New fixture**: `tests/e2e/fixtures/agent_self_grant.go` holds the spec's shared cast: the Platform service, the triage account, the Reader and Operator sets, and the Read, Write and Drive-read capabilities. It seeds them through the Admin API.
- **Changed fixture**: `fixtures/sessions.go` gains `SeedAgentKindSession`, a test-only SQL helper naming an existing Agent's canonical UUID under the production owner FK/check. No API creates agent-kind sessions before #473.
- **Pre-upgrade data**: Scenario 4.3 uses `bootstrap.NewPostgresFixtureAtVersion(ctx, 58)` to seed/read pre-upgrade rows, then closes every old fixture server/job before migration and starts only kind-aware production servers after 059–061. T008 adds compatible restart and guarded down-to-058 rollback checks (research R18).

**Bootstrap**: The tests use the production `app.Builder`. No mock upstream is needed, because no provider call happens.

### Unit tests

- **`capability`**: table-driven `AgentGrantSelection` over FR-003–FR-006 and every edge case (omitted agent list, duplicates, repeated mandatory entries, empty mandatory and optional sets, ordering). Compose existing `ServiceView` over granted `EffectiveForAgent` entries; test mandatory multi-service coverage, a mandatory Agent ServiceRequirement alone adding no required link, shared-capability raw-union deduplication and the intentional distinction from `Cover`'s scope cap.
- **`model.ServiceAccount.CeilingContains`**: literal, colon, `drive`/`drive.readonly`; an unknown or empty kind returns `ErrServiceAccountKindUnsupported` for both empty and non-empty required scopes.
- **`AgentGrantService` kind check**: a linked unsupported-kind account refuses the write with `400` naming the service even when its service is scope-less, optional or outside the selected view, and nothing changes (research R8).
- **`consent.AgentGrantService`**:
  - error order, with `400` before `412`;
  - full validation before order-independent membership/expiry equality, retaining original arrays/bytes, timestamps and version after unchanged declaration/capability-entry reordering and request permutations;
  - domain-owned duplicate-after-resolution, future-expiry and unknown-agent errors, including pre-lock UUID/canonical resolution and pinned-UUID reread after locking;
  - `If-Match` on an absent grant;
  - no human side effect on delete (same-text human refresh-token state stays unchanged; no revoker dependency is injected);
  - the closed dependency allow-list rejects forbidden human-state/ledger dependencies, including service-owned helper dependencies;
  - audit key sets without `principal`.
- **`agents.Service`**: link validation, reconcile unchanged with equal links, audit fields.
- **`thirdparty.ServiceAccountService`**: linked account `409` through `ServiceAccountLinkChecker.IsLinked`.
- **Shared rules/locked writers**: human and agent callers share declaration and mandatory-set checks without changing human errors; each locked writer's stale-cache regression proves it uses storage-backed definitions while ordinary readers keep the cache.
- **Handlers**: strict decoding, domain-service input reference resolution, ETag and `If-Match` parsing, deterministic UUID-only self-grant rendering. Assert identical response bytes and ETags for GET/PUT with and without canonical preference and after permission-set canonical-ID rename; replay the UUID body after rename and unchanged declaration/capability-entry reordering. Assert typed service-error mapping rather than handler-owned duplicate/future-expiry/existence checks. Agent responses retain existing preference behavior outside the UUID link map.

### Integration tests

- Migration tests per [contracts/migrations-059-061.md](contracts/migrations-059-061.md).
- Interface/accessor/consumer tests: split human grant core/query ports (6/5 methods), session core/query ports (6/4), three one-method protection counters and two-method read-only AgentGrantAgentReader; no oversized recombination, no mutable AgentRepository in AgentGrantService, unchanged existing behavior before kind filtering.
- PostgreSQL repository tests:
  - every human-kind method ignores a same-text agent-kind row (grants and sessions, including `WithLockedSession`, the expiry listing and the health counts), with reflection enumeration including both extracted query ports enforcing exact executed-case coverage;
  - `CountByService` and the deletion counts include agent-kind rows;
  - `AgentGrantRepository` incarnation/version predicates, create races and Save versus unlocked delete/recreate retries;
  - two-instance cache-warm/scope-change/rewrite freshness and coherent two-account ceiling snapshots under concurrent changes;
  - rollback-guard grant/session inserts in both lock orderings and generated session-owner integrity/cascade;
  - links replace, cascade and map foreign-key violations;
  - `IsLinked`.

**Increment checkpoints**: US2/T044 makes Scenarios 2.1, 2.2, 2.4 and 2.5 green. Scenario 2.3 is authored early but stays runnable and expected red until US1/T055 supplies a real self-grant; US3/T064 verifies all US1–US3 scenarios without skips or assertion changes.

**Coverage goals**: 100% of acceptance scenarios, every new repository method, and every human-kind query filter.

**Every test can fail**: Each new Go test and Ginkgo `It` has a reachable failure call, as `tests/AGENTS.md` (Every Test Can Fail) requires. Interface conformance checks for the new ports and adapters are package-level `var _ Interface = Type{}` declarations, not test functions. The default branch's `testcanfail` analyzer (#721) enforces this through `just check` once the branch includes it.

## Complexity Tracking

| Violation | Why Needed | Simpler Alternative Rejected Because |
|---|---|---|
| None | | |

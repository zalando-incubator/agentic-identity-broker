# Implementation Plan: Configurable Icons for Agents

**Branch**: `speckit/issue-520` | **Date**: 2026-12-10 | **Spec**: [spec.md](spec.md)

**Input**: Feature specification from `specs/20261208-105237-agent-icons/spec.md`

## Summary

Store optional SVG source on the existing Agent aggregate. Accept it through the three existing Admin Agent write operations. Omission preserves it on updates, and `null` removes it. Return it from the Admin `Agent` representation. Project the current value into three existing authenticated end-user responses: the delegation overview, Agent detail, and the single-approval detail. The SPA renders it only as a URI-encoded `<img>` data image, through the source-keyed image component of the service-icon feature. Each surface uses its existing initial as the sole fallback, never a legacy remote logo. The separate CIMD information section keeps its non-artwork information but loses its legacy remote-logo path.

The feature reuses the accepted service-icon document policy and rendering boundary. It adds no endpoint, dependency, configuration, or asset service. The design is in [contracts/agent-icons.md](contracts/agent-icons.md), and the rationale is in [research.md](research.md). The decision record is ADR [20261210-150016-agent-icons-image-mode](20261210-150016-agent-icons-image-mode.md), the feature-local working copy of the unmerged ADR already introduced in this PR. T072 publishes the reviewed text and requires byte-identical working and published copies before merge; AP-03 covers the one full revision (research R12).

## Technical Context

**Language/Version**: Go (version from `go.mod`), React 19 + TypeScript (versions from `web/package.json`).
**Primary Dependencies**: Existing only: standard library `encoding/xml`, `encoding/json`, `unicode/utf8`; chi v5, sqlx/pgx v5, React, Vitest, Ginkgo/Gomega, Playwright. No new dependency.
**Storage**: PostgreSQL only (`20261204-150000-postgres-only-storage`). Migration `065_agent_icon_svg` adds a nullable `agents.icon_svg` text column with an octet-length check.
**Testing**: Go unit tests (validator, domain write semantics, handlers, read models). PostgreSQL integration (migration up/down/up, repository round-trip). Ginkgo backend E2E, including a broker restart case on embedded PostgreSQL (`20261210-160625-embedded-postgres-test-servers`). Playwright browser E2E with screenshots. Vitest for components and API mappings.
**Target Platform**: The broker binary and the root-mounted SPA (`035-root-mounted-spa`). Browser isolation is verified in the existing Chromium suite.
**Project Type**: Web application (Go backend + React SPA in one repository).
**Performance Goals**: No new query. Each surface reuses its existing Agent load: `GetByIDs` for delegations, the detail load, and `enrichApproval`. No extra HTTP request for an image. Approval lists do not grow.
**Constraints**: 65,536 decoded UTF-8 bytes per icon. Exact source is kept. Image-only rendering. Fixed validation messages. No source in any telemetry signal. Agent PUT body caps rise to 1 MiB; Capability Group writes retain a separate 512 KiB cap.
**Scale/Scope**: 13 acceptance scenarios. Three Admin write paths and two reads. Three end-user projections and three SPA surfaces. No editor, upload UI, raster formats, or changes to approval lists.

## Constitution Check

*GATE: Must pass before Phase 0 research. Re-check after Phase 1 design.*

**Design Preconditions (BLOCKING)**:

- [x] **Domain Model**: The Agent aggregate owns the Agent Icon value object (see [data-model.md](data-model.md)). There is no new entity or event.
- [x] **Domain Concepts**: The implementation adds the owner-neutral "SVG Icon" and owner-specific "Agent Icon" terms from data-model.md to both glossaries. Rebase the `ARCHITECTURE.md` §12 Service Icon definition on SVG Icon and align it with the root `AGENTS.md` entry (T075). Owner-specific schema names share one policy via proposed neutral `IconSvg`; retain `ServiceIconSvg` as a compatible wrapper (research R1).
- [x] **Entity IDs**: Not applicable. There is no new entity and no new UUID key.
- [x] **Configuration Design**: Not applicable. The feature has no runtime configuration. Icons are Admin API data.
- [x] **Config Examples**: Not applicable. `examples/config/` does not change.
- [x] **Helm Deployment Contract**: Not applicable. The chart and its values do not change.
- [x] **API Design First**: The contract drafts are [contracts/agent-icons.md](contracts/agent-icons.md) and [contracts/openapi-fragments.yaml](contracts/openapi-fragments.yaml). The OpenAPI documents are updated before any handler change.
- [x] **API Documentation**: Implementation updates `api/admin/openapi.yaml` (4.3.0 → 4.4.0), `api/enduser/openapi.yaml` (3.1.0 → 3.2.0, with its own Agent icon changelog), and `docs/api/enduser-api.md`.
- [ ] **API Changes**: Waiting for the maintainer's sign-off on AP-01 and AP-02 (see Approval Items).
- [x] **Database Design**: Migration pair `migrations/065_agent_icon_svg.{up,down}.sql`. Migrations `055`–`058` implement the capability model and capability metadata, which leaves `054` unused, `059`–`061` implement agent self-grants and service-account links, `062`–`063` implement client-ID session invalidation, and `064` implements service-account sessions (research R4).
- [x] **E2E Acceptance Tests**: All 13 scenarios are mapped below. The tests are written before behavior.
- [x] **E2E Test Mapping**: Each scenario maps to exactly one `It`.
- [x] **E2E Red Phase**: The assertions target response members, stored values, and rendered `img` attributes and states.
- [x] **Frontend Playwright E2E**: `tests/e2e/frontend/agent_icons_test.go` with page object `tests/e2e/pages/agent_icons_page.go`.
- [x] **Frontend Screenshots**: `tests/e2e/screenshots/agent_icons_*.png` for each meaningful state.

**Implementation Considerations**:

- [x] **Security-First**: Validation always runs and has no toggle. Delivery is image-only. Authentication does not change. Source never enters any signal.
- [x] **Architecture Docs**: `ARCHITECTURE.md` gets the glossary term, the Agent Icon trust-boundary note next to Service Icon, and a §10 ADR index row naming the partial supersession.
- [x] **ADRs**: ADR `20261210-150016-agent-icons-image-mode` (status Accepted, approval item AP-03): publish one reviewed feature-local working copy over the unmerged copy in `adrs/`, require byte-identical copies before merge, and name all three narrow partial supersessions in both `ARCHITECTURE.md` §10 and root `AGENTS.md` ADR indexes (T072).
- [x] **Library-First Security**: The validator uses only the standard library. The feature has no cryptography.
- [x] **Zalando Guidelines**: Changes are additive optional members, follow current wire casing (explicitly document AgentDetail's legacy mixed-casing exception), and bump the minor versions.
- [x] **End-User Docs**: `docs/api/enduser-api.md` gets an Agent icon section beside the service-icon section.
- [x] **Migration Testing**: `tests/integration/migrations/agent_icons_migration_test.go` covers up, down, up again, existing rows, and the check constraint.
- [x] **Hexagonal Architecture**: Handlers parse presence. The `agents` domain service enforces the merge and validation. The repository persists. Read models come from domain services.
- [x] **Persistence Patterns**: Explicit SQL columns in every Agent query. The existing `AgentRepository` port is unchanged.

**Post-design re-check (Phase 1)**: All gates pass except the sign-off gate. The feature needs no constitutional exception. The 1 MiB body cap partly supersedes `20261127-130441-object-labels-annotations`, and the separate Capability Group constant partly supersedes the shared-cap statement of `20261211-142229-capability-object-metadata` decision 5 while keeping its 512 KiB value. ADR `20261210-150016-agent-icons-image-mode` records both and deliberately partly supersedes the `20261119-211813-service-icons-image-mode` statement that existing agent images keep their present behavior, only for `logoUrl` deprecation and removal of the CIMD remote-logo path; its acceptance policy, service artwork, user avatars, and SPA headers are unchanged (Principle II).

## Approval Items

| ID | Type | Decision | Details |
|----|------|----------|---------|
| AP-01 | API | Proposed: Admin `icon_svg` on Agent create, ID-addressed update, reconcile, detail, and list. Omission preserves the icon on updates, `null` removes it, the no-op comparison includes it, the neutral `IconSvg` base retains compatible owner-specific schemas, and the Admin API becomes 4.4.0 | specs/20261208-105237-agent-icons/contracts/agent-icons.md:5-58 |
| AP-02 | API | Proposed: end-user `AgentDelegation.iconSvg`, Agent detail `data.agent.icon_svg`, and `agent_icon_svg` only on `GET /api/approvals/{id}` through `ToolApprovalSingleDetail` (lists retain the base). Use neutral `IconSvg`; deprecate both unpopulated `logoUrl` members throughout 3.x with removal targeted at 4.0.0, not this feature, and document AgentDetail mixed casing. SVG-or-initial on the three identity blocks; remove the CIMD section's legacy logo path. Retain `CIMDMetadata.logo_uri` as client-asserted informational metadata, never identity artwork, without deprecation or value changes. Document the three Agent Icon wire aliases and their alignment on `agent_icon_svg` with the 4.0.0 logo removal target, with no rename now. The End-User API becomes 3.2.0 | specs/20261208-105237-agent-icons/contracts/agent-icons.md:60-112 |
| AP-03 | ADR | `20261210-150016-agent-icons-image-mode`: reuse the service-icon policy and image-only boundary for Agents. Partly supersedes `20261127-130441-object-labels-annotations` on the Agent body cap, and `20261211-142229-capability-object-metadata` decision 5 only on the Capability Group cap being shared with Agent writes (its 512 KiB value is retained). Also partly supersedes only the agent-image-behavior statement of `20261119-211813-service-icons-image-mode` for `logoUrl` deprecation and removal of the CIMD remote-logo path; acceptance policy, service artwork, user avatars, and SPA headers are unchanged | specs/20261208-105237-agent-icons/20261210-150016-agent-icons-image-mode.md:1-102 |
| AP-04 | Decision | Proposed persisted schema change: migration `065_agent_icon_svg` adds a nullable `agents.icon_svg` with a 1–65,536 octet check. A rollback drops the icons | specs/20261208-105237-agent-icons/data-model.md:40-56 |
| AP-05 | Decision | Proposed: raise only Agent ID-addressed and collection `PUT` body caps from 512 KiB to 1 MiB; keep Capability Groups independently capped at 512 KiB | specs/20261208-105237-agent-icons/research.md:30-34 |

## Project Structure

### Documentation (this feature)

```text
specs/20261208-105237-agent-icons/
├── spec.md
├── plan.md                                   # this file
├── 20261210-150016-agent-icons-image-mode.md   # working copy; byte-identical to published ADR before merge
├── research.md
├── data-model.md
├── quickstart.md
├── contracts/
│   ├── agent-icons.md
│   └── openapi-fragments.yaml
├── checklists/
│   └── requirements.md
├── wireframes/
└── tasks.md                                  # /speckit-tasks
```

### Source Code (repository root)

```text
internal/domain/model/icon_svg.go(+_test)            # renamed shared validator (Phase 0)
internal/domain/model/service_icon.go                # removed by the rename; callers updated
internal/domain/storage/agent.go(+_test)             # IconSVG field, Copy, validateFields
internal/domain/agents/service.go, reconcile.go      # IconSVGPresent merge, sameDefinition
internal/domain/consent/service.go                   # AgentDelegation.IconSVG
internal/domain/approval/service.go                  # ApprovalDetail.AgentIconSVG (detail only)
internal/adapters/http/handlers/admin/agents_handler.go       # request presence, response, body cap
internal/adapters/http/handlers/admin/capability_groups_handler.go # independent unchanged 512 KiB cap
internal/adapters/http/handlers/consent/agent_detail_handler.go # AgentMetadata.IconSVG
internal/adapters/storage/postgres/agent_repository.go        # explicit icon_svg column
migrations/065_agent_icon_svg.{up,down}.sql
api/admin/openapi.yaml, api/enduser/openapi.yaml, docs/api/enduser-api.md
ARCHITECTURE.md, AGENTS.md (glossary + ADR index), adrs/20261210-150016-agent-icons-image-mode.md
web/src/components/icons/SvgIcon.tsx(+test)          # extracted image-state component (Phase 0)
web/src/components/services/ServiceIcon.tsx          # thin wrapper (Phase 0)
web/src/components/icons/AgentIcon.tsx(+test)
web/src/components/consent/DelegationCard.tsx(+test)
web/src/pages/AgentGrantDetailPage.tsx(+test)
web/src/components/consent/{CIMDSection,CIMDConsentSummary}.tsx(+test) # remove legacy logo path
web/src/components/approvals/ApprovalRequestSummary.tsx(+test)
web/src/types/consent.ts, web/src/types/approval.ts, web/src/services/api/{consent,approvals}.ts
tests/e2e/agent_icons_test.go
tests/e2e/frontend/agent_icons_test.go
tests/e2e/pages/agent_icons_page.go
tests/integration/migrations/agent_icons_migration_test.go
```

**Structure Decision**: The existing monorepo layout. The backend follows the hexagonal layers in `internal/`, and the SPA lives in `web/src/`. No new package is added except `web/src/components/icons/`. That directory holds the shared image composition, which is not a design-system primitive.

### Design notes per layer

- **Domain** (`internal/domain/storage`, `internal/domain/agents`): `validateFields` calls `model.ValidateIconSVG(a.IconSVG)`. `UpdateInput` and `ReconcileInput` gain `IconSVGPresent`. `updateCandidate` copies `existing.IconSVG` when the member is absent. `reconcileExisting` passes the flag through. `sameDefinition` adds `samePointer(a.IconSVG, b.IconSVG)`. The `agents.agent.created` and `agents.agent.updated` log calls stay unchanged.
- **Admin adapter**: `AgentRequest` gets `IconSVG *string` and an unexported `iconSVGProvided`, decoded in `AgentRequest.UnmarshalJSON` through the `**string` pattern of `ServiceRequest.UnmarshalJSON`. Only icon value and presence move to that decoder; existing `canonical_id`, `client_id`, and `external_id` raw-map presence checks stay unchanged (research R3 and Out-of-scope findings). Icon duplicates are case-insensitive, document-order last-wins, including final null; strict metadata scanning is unchanged. Reconcile uses the same decoding for icon presence that it uses for the value. `toAgent` copies the value. `AgentResponse` gets `IconSVG *string json:"icon_svg,omitempty"`. `maxAgentWriteBody` becomes `1 << 20`, and its comment cites both maxima. Decouple `capability_groups_handler.go` with its own `maxCapabilityGroupWriteBody = 512 << 10` so that resource retains its existing bound.
- **Storage adapter**: `icon_svg` is added to the explicit column lists of create, get, get-by-IDs, list, external-ID, client-ID and canonical lookups, and update. Repository tests check round-trip, `NULL`, and the check constraint; after persisting a replacement and again after NULL removal, close/reopen the adapter on the same migrated database and verify the exact current value and an untouched peer's source and identity (SC-005).
- **End-user read models**: `GetAgentDelegations` sets `IconSVG` from the batch-loaded Agent. The Agent detail handler sets `AgentMetadata.IconSVG`. `enrichApproval` sets `AgentIconSVG`. `enrichApprovals` leaves it nil.
- **SPA**: Extract `SvgIcon` (source-keyed load/error state, `alt=""`, `aria-hidden`, `object-contain`). `ServiceIcon` and `AgentIcon` wrap it. The three surfaces pass their existing placeholder as the fallback, with the size of that placeholder. `DelegationCard`'s memo comparison adds `iconSvg`. The consent API mapping adds `iconSvg: responseData.agent.icon_svg`. The types add `iconSvg?: string | null` to `AgentDelegation` and `AgentDetail`, and `agent_icon_svg?: string | null` to a new `ToolApprovalSingleDetail` extending `ToolApprovalDetail`; only the detail API uses the subtype. Mark the legacy logo members deprecated with removal targeted at 4.0.0, keep them unpopulated in 3.x, and do not pass them as fallbacks. Operator SVG or initial is the rule even when CIMD `logo_uri` is present. Remove the `agentLogoUrl` input from `CIMDSection`, its page call, and `CIMDConsentSummary`, including the summary's remote-image branch. Keep non-artwork CIMD information unchanged and add no artwork there. T073 documents `CIMDMetadata.logo_uri` as client-asserted informational metadata, never Agent identity artwork, without deprecation or delivery changes, and publishes the canonical Agent Icon wire-alias table and 4.0.0 alignment target without renaming any 3.2.0 field. T074 replaces the stale consent `logo_url` TODO with a concise `logoUrl` deprecation note pointing to IconSVG, without adding another field.

## Implementation Phase Overview

| Phase | Purpose | Required? |
|-------|---------|-----------|
| **Phase 0** | Behavior-preserving refactoring: rename `ValidateServiceIcon` → `ValidateIconSVG`, and extract `SvgIcon` from `ServiceIcon`. Existing tests pass unchanged | Included |
| **Phase 1** | Setup: first publish the approved ADR draft to `adrs/` (if already moved, publish only the approved feature-local revision), read the scoped `AGENTS.md` files and the design-system documents, and confirm migration slot `059` | Included |
| **Phase 2** | Design preconditions: add the glossary and architecture notes, publish OpenAPI and docs, and write the 13 E2E cases before behavior; foundations then write the migration test before the migration | **MANDATORY** |
| **Phase 2.7** | Entity boilerplate | Skipped: no new entity |
| **Phase 2.5** | Foundations: domain field, validation, migration, repository columns | Included |
| **Phase 3 (US1)** | Admin write and read semantics, three projections, and three SPA surfaces | Included |
| **Phase 4 (US2)** | Fallbacks, failed-load recovery, and removal on all surfaces | Included |
| **Phase 5 (US3)** | Rejections on every path, browser isolation, and the authorization boundary | Included |
| **Phase N** | Compliance: `just check`, telemetry doc, logging review, screenshots, full gate | **MANDATORY** |

- [x] Phase 0 (refactoring): included. Two small renames or extractions stop the shared policy and the image composition from carrying service-only names. Each is a separate commit with no behavior change.
- [x] Phase 2.7 (entity boilerplate): skipped. The feature adds no entity, handler, or repository.

## Testing Strategy

### End-to-End (E2E) Acceptance Tests

**Test Location**: `tests/e2e/agent_icons_test.go` (backend) and `tests/e2e/frontend/agent_icons_test.go` (browser, `built-frontend` label)

**Framework**: Ginkgo/Gomega following [tests/e2e/README.md](../../tests/e2e/README.md). Fixtures come from `tests/e2e/fixtures/`. Production bootstrap via `tests/e2e/bootstrap/`.

**Scenario Mapping**:

| Spec Scenario | E2E Test Location | Test Description |
|---------------|-------------------|------------------|
| 1.1 | `tests/e2e/agent_icons_test.go:225` | `It("should return exact Agent SVG source on create get and list and retain it after a PostgreSQL-backed broker restart")` |
| 1.2 | `tests/e2e/frontend/agent_icons_test.go:339` | `It("should show a newly set icon beside the unchanged name on the delegation overview and Agent detail [US1.2]")` |
| 1.3 | `tests/e2e/frontend/agent_icons_test.go:358` | `It("should show the requesting Agent icon on the tool-approval detail with unchanged arguments and decisions [US1.3]")` |
| 1.4 | `tests/e2e/frontend/agent_icons_test.go:373` | `It("should replace one Agent icon on every surface while another Agent keeps its own [US1.4]")` |
| 1.5 | `tests/e2e/agent_icons_test.go:252` | `It("should keep UUID and icon on external-ID reconciliation and treat its replay as a no-op")` |
| 1.6 | `tests/e2e/agent_icons_test.go:281` | `It("should preserve an omitted icon on ID-addressed update reconciliation and replay without reconciliation writes")` |
| 2.1 | `tests/e2e/frontend/agent_icons_test.go:387` | `It("should show existing initial fallbacks for Agents created or reconciled without an icon [US2.1]")` |
| 2.2 | `tests/e2e/frontend/agent_icons_test.go:418` | `It("should show the existing fallback and keep page actions working after an image load failure [US2.2]")` |
| 2.3 | `tests/e2e/frontend/agent_icons_test.go:444` | `It("should load a replacement icon after an earlier load failure [US2.3]")` |
| 2.4 | `tests/e2e/frontend/agent_icons_test.go:465` | `It("should return every surface to its fallback after explicit removal [US2.4]")` |
| 3.1 | `tests/e2e/agent_icons_test.go:310` | `It("should refuse invalid oversized and prohibited icons on every Agent write path without creating or changing an Agent")` |
| 3.2 | `tests/e2e/frontend/agent_icons_test.go:511` | `It("should keep accepted external references inert with no requests script execution or navigation [US3.2]")` |
| 3.3 | `tests/e2e/agent_icons_test.go:381` | `It("should withhold icon bytes from unauthenticated and non-owning callers and from approval lists")` |

**Red Phase Requirements**: Every `It` asserts concrete members (`icon_svg`, `iconSvg`, `agent_icon_svg`), stored state, `updated_at` equality, log absence, or rendered `img` `src`, `alt`, `complete`, and `naturalWidth`. No placeholder assertions, no `XIt`, `PIt`, or `Skip()`, and no red-phase comments.

**Test Data Strategy**:

- Fixtures: Agents, permission sets, grants, principals, and a pending tool approval from the existing `tests/e2e/fixtures/` builders, as `approval_api_test.go` and `tests/e2e/frontend/` approval tests use them.
- New fixtures: original synthetic SVG constants (square, circle, an external-reference variant with attribute, CSS, and animated references, and a prohibited variant) in the test files. No third-party artwork.

**Bootstrap Strategy**: Fresh broker and cloned migrated PostgreSQL database per test (`20261204-150000-postgres-only-storage`). Scenario 1.1 stops the broker servers, closes and reopens the storage adapter on the same embedded PostgreSQL database without reseeding, and starts the servers again. It runs in the container-free backend suite (`20261210-160625-embedded-postgres-test-servers`).

**Helper Utilities**: Reuse the log capture of the service-icon suites for sentinel absence. `tests/e2e/pages/agent_icons_page.go` holds the image observations (`src` decoding, `complete`, `naturalWidth`, a deterministic `FailImage`, focus traversal), modelled on `service_icons_page.go`. Ordinary actions use the existing `ConsentPage`, `ApprovalPage`, and `ToolAuthorizationsPage` objects.

### Frontend Playwright E2E Tests

**Test Location**: `tests/e2e/frontend/agent_icons_test.go`

**Screenshot Location**: `tests/e2e/screenshots/`

| UI Scenario | Screenshot Filename |
|-------------|---------------------|
| 1.2 configured overview and detail | `agent_icons_configured_delegations.png`, `agent_icons_configured_agent_detail.png` |
| 1.3 configured approval detail | `agent_icons_configured_approval_detail.png` |
| 1.4 replaced and peer retained | `agent_icons_replaced_delegations.png`, `agent_icons_replaced_approval_detail.png` |
| 2.1 no icon | `agent_icons_unset_delegations.png`, `agent_icons_unset_approval_detail.png` |
| 2.2 failed load | `agent_icons_failed_agent_detail.png` |
| 2.3 recovered | `agent_icons_recovered_agent_detail.png` |
| 2.4 removed | `agent_icons_removed_delegations.png` |
| 3.2 external references inert | `agent_icons_external_references_inert_approval_detail.png` |

### Unit & Integration Tests

- **Go unit**: `model` validator rename (existing cases unchanged). `storage.Agent` validation and `Copy` independence. `agents` service: omit, null, and value on update and on both reconcile branches, `sameDefinition` with the icon, rejected icons before repository mutations (fake permits required reads and records no `Create`/`Update`). Admin handler: case-variant and duplicate keys, independent Agent 1 MiB and Capability Group 512 KiB boundaries, response omission, log sentinel absence. Consent and approval read models: member present, absent, and detail-only.
- **PostgreSQL integration**: migration `065` up, down, and up again with an existing Agent row, the constraint at 0, 1, 65,536, and 65,537 octets, and repository round-trip of exact source including non-ASCII bytes. Reopen the adapter against the same database after replacement and again after NULL removal, verifying the current value and an untouched peer's source/identity after each reopen; this supplements, rather than duplicates, the 13 canonical scenarios.
- **Vitest**: `SvgIcon` (moved `ServiceIcon` cases), `AgentIcon`, `DelegationCard` memo re-render on an `iconSvg` change, `AgentGrantDetailPage` header, `ApprovalRequestSummary` with and without `agent_icon_svg`, consent API mapping of `icon_svg`, and page/CIMDSection/CIMDConsentSummary regression tests with conflicting remote logo values and no remote-image branch or fetch.
- **Coverage goals**: All 13 scenarios in E2E. Domain merge and validation paths fully covered.

## Complexity Tracking

No constitutional violation. The only deviations from accepted ADRs concern request body caps: the Agent cap rises to 1 MiB (`20261127-130441-object-labels-annotations`), and the Capability Group cap, unchanged at 512 KiB, no longer shares the Agent constant (`20261211-142229-capability-object-metadata` decision 5). ADR `20261210-150016-agent-icons-image-mode` records both as partial supersessions (AP-03, AP-05), plus the narrow supersession of the service-icons ADR's agent-image-behavior statement. No other service-icon behavior changes.

## Design Review — 2026-12-10

| Risk | Control | Verification |
|---|---|---|
| Active SVG gains page privileges | Image-only `<img>` data URI through the shared component, plus the named upload rejections | Chromium network and execution observation (Scenario 3.2) |
| Server fetches a DTD or reference | Same standard-library strict decoder, no resolver | Existing validator tests and shared-function rename |
| Icon erased by an older writer or an inconsistent presence check | Presence through the `**string` decode, and a domain merge from the stored Agent | Unit cases for case-variant and duplicate keys, Scenario 1.6 |
| Rejected icon leaves partial state | Domain validation before repository mutations on every path; required reads allowed | Unit tests with a fake repository permitting reads but recording no Create/Update, Scenario 3.1 |
| Source disclosure | Existing principal and ownership checks. Approval lists omit the icon. No public route | Scenario 3.3 |
| Source in signals | No new signals. Existing logs exclude definitions beyond permission sets and service requirements. `json:"-"` on the storage field | Log sentinel tests |
| Payload growth | Approval lists unchanged. Delegations carry one icon per listed Agent | Accepted cost recorded in the ADR |
| Valid definitions exceed the body cap | Cap raised to 1 MiB | Handler boundary test |

Out-of-scope findings (the AgentDetail OpenAPI casing drift and legacy identity-member presence-detection gap) are recorded in [research.md](research.md#out-of-scope-findings). They are not tasks for this feature. The unused `logoUrl` members are proposed for deprecation under AP-02 with a 4.0.0 removal target, not removal in 3.2.0. Review F7's separate identity-presence follow-up topic remains subject to maintainer opt-in (research R3 and Out-of-scope findings).

# Research: Configurable Icons for Agents

All Technical Context unknowns are resolved. Each entry gives the decision, the reason, and the alternatives considered. The [contract](contracts/agent-icons.md) and ADR [20261210-150016-agent-icons-image-mode](../../adrs/20261210-150016-agent-icons-image-mode.md) contain the resulting design.

## R1 — Acceptance policy

- **Decision**: Reuse the service-icon document policy of `20261119-211813-service-icons-image-mode` unchanged. A behavior-preserving refactoring renames `model.ValidateServiceIcon` (`internal/domain/model/service_icon.go`) to `model.ValidateIconSVG` in `internal/domain/model/icon_svg.go`. Services and Agents call the same function. The fixed messages already name `icon_svg`, which is also the Agent member name.
- **Rationale**: SR-001 and SR-002 require the established policy. One validator prevents the policies from drifting apart. The Agent and service packages already import `internal/domain/model`. Service Icon and Agent Icon remain owner-specific terms for the same SVG icon value policy, not separate validation concepts. `AgentIconSvg` references the existing `ServiceIconSvg` schema without changing its public name or constraints.
- **Alternatives**: Copy the validator for Agents (two policies that can drift apart). Add a sanitizer or rewrite source (SR-002 forbids rewriting, and the ADR rejects a sanitizer). Introduce a neutral `IconSvg` OpenAPI base now: unnecessary schema churn for service consumers; the shared domain validator and direct schema reference already keep one policy. Retain the parallel owner names and existing base schema for compatibility.

## R2 — Where validation runs

- **Decision**: `storage.Agent.validateFields` (`internal/domain/storage/agent.go`) calls the validator. `Create` runs `ValidateForCreate`, and `updateCandidate` runs `Validate`. Validation precedes every repository mutation (`Create`/`Update`), not every repository call: ID updates first read the stored Agent, and reconciliation first calls `GetByExternalID` to select its branch. Reconciliation uses the same two validation paths for its branches.
- **Rationale**: FR-009 requires refusal before any creation or mutation, while permitting reads needed to build the effective candidate. No second validation path is added. The error becomes a `StorageError` of kind validation with the fixed message. `handleDomainError` returns it as `400 validation failed` and does not log the message.
- **Alternatives**: Validate in the handler. That would let a later domain caller bypass the check (Principle VI, anemic domain).

## R3 — Omission, null, and value

- **Decision**: `AgentRequest` decodes `icon_svg` through a `**string` field, as `ServiceRequest.UnmarshalJSON` does. Presence then follows `encoding/json` key matching, including case-insensitive and last-wins duplicate keys. The handler passes `IconSVGPresent` in `agents.UpdateInput` and `agents.ReconcileInput`. `updateCandidate` copies `existing.IconSVG` when the member is absent. Explicit null clears it. On creation, nil means no icon. `sameDefinition` compares the icon with `samePointer`.
- **Rationale**: This follows the accepted clarification (spec.md:19). A presence check through `map[string]json.RawMessage` is case-sensitive, but struct decoding is not. With that check, `{"ICON_SVG": "..."}` would set a value while it counted as omitted. The service handler test `service_icons_test.go` covers this case. Comparing the icon in `sameDefinition` keeps replays and repeated removals as no-ops (FR-003, FR-008).
- **Alternatives**: Clear on omission, or preserve only on ID-addressed updates. The clarification rejected both. Consolidate every Agent presence flag into one decoder: that would change existing identity-member handling beyond the additive icon policy, so keep the `**string` decoder limited to `icon_svg` and record the legacy gap below.
- **Duplicate-key policy**: Only `icon_svg` gains value and presence decoding together in `AgentRequest.UnmarshalJSON`. Case-insensitive `encoding/json` matching and document-order last-wins duplicates apply to it, including a final null. Strict `metadata` scanning remains separate and unchanged: duplicate or case-variant metadata keys are refused under `20261127-130441-object-labels-annotations`. Other identity-member presence checks remain unchanged.

## R4 — Persistence

- **Decision**: Add migration pair `058_agent_icon_svg.{up,down}.sql`. The up migration adds nullable `agents.icon_svg TEXT` with constraint `chk_agents_icon_svg` (`icon_svg IS NULL OR octet_length(icon_svg) BETWEEN 1 AND 65536`). The down migration drops the constraint and the column. Every Agent `SELECT`, `INSERT`, and `UPDATE` in `internal/adapters/storage/postgres/agent_repository.go` lists the column explicitly. `storage.Agent.IconSVG` has the tag `json:"-" db:"icon_svg"`, and `Copy()` copies the pointer target.
- **Rationale**: Migrations `055`–`057` implement the capability model, and `20261127-190555-capability-model` reserves `054` as unused, so `058` is the next sequential migration number. The pattern matches migration `049_service_icon_svg`. A single `ALTER TABLE` is atomic (Principle IX). Existing rows read as absent (DB-001). Reads must load the column. `updateCandidate` preserves an omitted icon from the Agent that it reads, and `UPDATE` writes the column from the candidate. A read without the column would erase the icon. The JSON exclusion keeps the source out of any generic serialization.
- **Alternatives**: A separate `agent_icons` table (a new repository and join for one optional value). Storing the icon in annotations (the object-metadata ADR excludes runtime use of annotations, and the annotation value budget is shared).

## R5 — Body size

- **Decision**: Raise `maxAgentWriteBody` for Agent ID-addressed `PUT` and collection `PUT` from 512 KiB to 1 MiB. Leave `POST /api/agents`, which reads without a cap today, unchanged.
- **Rationale**: Under `20261127-130441-object-labels-annotations`, the cap admits the fully escaped maximum annotation map (393,216 bytes). A fully escaped maximum icon needs another 393,216 bytes. 1 MiB leaves about 256 KiB for the remaining members. This partly supersedes the earlier ADR, so `20261210-150016-agent-icons-image-mode` records it as a decision.
- **Alternatives**: Keep 512 KiB and document the limit (rejects some valid definitions). Remove the cap (removes an existing protection).

## R6 — End-user projections and names

- **Decision**: `consent.AgentDelegation` gains `IconSVG *string` with JSON name `iconSvg`. `consent.AgentMetadata` gains `icon_svg`. `approval.ApprovalDetail` gains `agent_icon_svg`. Only `enrichApproval`, which serves `GET /api/approvals/{id}`, fills `agent_icon_svg`. `enrichApprovals`, which serves the pending and permanent lists, leaves it empty. Every member is omitted when absent. In OpenAPI, only a new `ToolApprovalSingleDetail` schema (`allOf ToolApprovalDetail` plus `agent_icon_svg`) exposes the icon, and only the single-detail response references that schema. Pending and permanent lists keep the unchanged `ToolApprovalDetail` base.
- **Rationale**: Each name follows the casing of its object on the wire. `AgentDelegation` uses camelCase (`displayName`, `logoUrl`). The `data.agent` object of Agent detail uses snake_case (`display_name`, `governance_url`), and so does `ToolApprovalDetail`, which also prefixes Agent data (`agent_display_name`). `GetAgentDelegations` already batch-loads Agents (`agentRepo.GetByIDs`), and `enrichApproval` already loads the Agent, so no query is added. Values come from the current Agent, so replacement and removal show after fresh data (FR-007).
- **Alternatives**: A shared `agent_icon_svg` name everywhere (breaks object casing). Icon on approval lists (64 KiB per entry for surfaces outside FR-005). A standalone icon endpoint (API-004 forbids it).

## R7 — Legacy `logoUrl`

- **Decision (Proposed, AP-02)**: Retain `logoUrl` on `AgentDelegation` and `AgentDetail` for compatibility, but mark it deprecated in favor of `iconSvg` and `icon_svg`, respectively. The broker never fills it (`internal/domain/consent/service.go` sets it to nil, and `AgentMetadata` has no such member). Each in-scope SPA identity block uses only operator SVG or its existing initial, including while loading and after failure; it never consults `logoUrl`.
- **Rationale**: One artwork authority avoids competing fallback branches without removing an existing API member. Deprecation makes the supported replacement explicit.
- **Alternatives**: Keep the unused member undeprecated and preserve its remote-image fallback (leaves two artwork authorities). Remove `logoUrl`, as the service-icon feature removed the service member (unnecessary API removal).
- **CIMD authority**: `cimd_metadata.logo_uri` is client-asserted data and never replaces or supplies the Agent header icon, whether operator artwork is present, absent, loading, or failed. The CIMD information section remains outside the three changed identity blocks and keeps its existing behavior: `CIMDSection` does not read `logo_uri`; no operator SVG is added there. Its legacy `agentLogoUrl` input is not newly populated or mapped from CIMD data. Test conflicting operator SVG and client `logo_uri`, and absent/failed operator artwork, without adding a remote fetch or a fourth icon surface.

## R8 — SPA composition

- **Decision**: A behavior-preserving refactoring moves the source-keyed image-state logic of `web/src/components/services/ServiceIcon.tsx` into `web/src/components/icons/SvgIcon.tsx`. `ServiceIcon` stays as a thin wrapper, and its tests do not change. A new `web/src/components/icons/AgentIcon.tsx` wraps the same component for Agents. `DelegationCard`, the Agent header in `AgentGrantDetailPage`, and `ApprovalRequestSummary` render `AgentIcon` with their existing placeholders as the fallback and keep their sizes (`Avatar size="lg"`, the 80 px header box, and `Avatar size="sm"`). The `DelegationCard` memo comparison adds `iconSvg`. Otherwise a replaced icon would not render again.
- **Rationale**: The specification requires reuse of the existing image and fallback mechanism and decorative semantics. The memo comparison skips changes it does not check, which would break Scenarios 1.4 and 2.3. `ApprovalRequestSummary` also renders the approval list cards. Their data has no icon, so they keep the initial (FR-005).
- **Alternatives**: Use `ServiceIcon` for Agents (misleading name). Extend the design-system `Avatar` with SVG source (changes a shared primitive for all callers).

## R9 — Fresh data and caches

- **Decision**: Keep the existing caches. The consent API caches Agent detail for five minutes in memory. A full page load resets that cache. Acceptance tests observe fresh data through a page reload or the existing invalidation.
- **Rationale**: The specification adds no live updates or cache changes.
- **Alternatives**: Shorter cache lifetimes or push updates (out of scope).

## R10 — Telemetry and logging

- **Decision**: Add no log, span, or metric. Review the existing Agent write logs: `agents.agent.created` and `agents.agent.updated` log only permission sets and service requirements. Reconcile validation logs use fixed text, and `handleDomainError` does not log validation messages. Tests assert that an icon sentinel does not appear in captured logs for rejected and accepted writes.
- **Rationale**: SR-004 and the logging and OpenTelemetry standards.
- **Alternatives**: None needed.

## R11 — Acceptance harness

- **Decision**: Backend Ginkgo cases go in `tests/e2e/agent_icons_test.go`, and browser cases go in `tests/e2e/frontend/agent_icons_test.go` (`built-frontend` label) with a new `tests/e2e/pages/agent_icons_page.go`. Scenario 1.1 restart durability stops the broker servers and reopens the storage adapter on the same embedded PostgreSQL database without reseeding, so it runs in the container-free backend suite (`20261210-160625-embedded-postgres-test-servers`). Repository integration coverage also closes and reopens the adapter against the same migrated database after replacement and again after NULL removal, checking the exact current source or NULL and an untouched peer after each reopen (SC-005), without adding a canonical scenario. A PostgreSQL migration integration test goes in `tests/integration/migrations/agent_icons_migration_test.go`.
- **Rationale**: Principle XIII requires one `It` per scenario, and the existing service-icon suites provide tested patterns for isolation, network observation, and screenshots.
- **Alternatives**: Add restart support to the browser harness (the service-icon feature also chose not to).

## Out-of-scope findings

These were observed during planning. They are not tasks for this feature.

1. The End-User `AgentDetail` schema in `api/enduser/openapi.yaml` documents camelCase members (`displayName`, `governanceUrl`). The handler sends `display_name` and `governance_url`, and the SPA reads those names (`web/src/services/api/consent.ts:127`). The new `icon_svg` member follows the wire format. The maintainer decides whether to open an issue for the existing drift.
2. `AgentDelegation.logoUrl` and `AgentDetail.logoUrl` are documented but never filled. R7 proposes deprecation for this feature, not removal.
3. Existing `canonical_id`, `client_id`, and `external_id` presence checks use case-sensitive `map[string]json.RawMessage` lookups beside case-insensitive struct decoding. Case-variant identity keys can therefore disagree with presence detection. This pre-existing gap is not needed to deliver additive `icon_svg`; changing identity semantics is outside API-003. The icon uses consistent value/presence decoding. A later identity-contract change requires its own approval.

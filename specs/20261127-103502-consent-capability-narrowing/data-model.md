# Data Model: Read-Only Mode and Capability-Level Consent

**Feature**: `specs/20261127-103502-consent-capability-narrowing` | **Spec**: [spec.md](spec.md) | **Research**: [research.md](research.md)

This feature adds no entity and no typed ID. It changes one value object of the capability model (`specs/20261127-140720-capability-model/data-model.md`), adds one attribute to `Agent`, adds pure rules, and defines derived views used by the SPA.

## GrantedPermissionSetEntry (changed, `internal/domain/storage/user_grant.go`)

| Field | Type | JSON | Rules |
|---|---|---|---|
| `PermissionSetID` | `id.PermissionSetID` | `permission_set_id` | Non-zero (unchanged) |
| `GrantedCapabilityIDs` | `[]id.CapabilityID` | `granted_capability_ids,omitempty` | Explicit form: at least one, non-zero, no duplicates. Intent form: empty |
| `Intent` | `storage.GrantIntent` | `intent,omitempty` | **New.** `full` (Full intent, FR-004) or `read_only` (Read-only intent, plan.md R1); empty for the explicit form |

**Invariant**: exactly one form per entry. A non-empty `Intent` must be a known value and requires `GrantedCapabilityIDs` to be empty; an empty `Intent` requires at least one ID. `UserGrant.Validate` and `ValidateForCreate` enforce it, and `Copy` copies `Intent`.

Existing rows have no `intent` member and stay explicit (clarification 2026-12-04, Q3).

## Agent (changed, `internal/domain/storage/agent.go`)

| Field | Type | JSON / column | Rules |
|---|---|---|---|
| `ConsentGranularity` | `storage.ConsentGranularity` | `consent_granularity` / `agents.consent_granularity` | **New.** Required, one of `services` and `capabilities` (database `CHECK`). Set as given when supplied; derived by `agents.DeriveConsentGranularity` in the agents domain service when omitted on create or replace, and rejected by both repositories when missing (plan.md R7); `null` or another value is `400 validation failed` (FR-014). Selects the consent screen only and never changes grant meaning (FR-016) |

`agents.DeriveConsentGranularity(entries []AgentPermissionSetEntry)` is pure: `capabilities` when any entry's `Capabilities` is non-empty, otherwise `services`. Migration `063` applies the same rule to existing rows (DB-002). `Agent.Copy` copies the field, and the reconcile no-op comparison includes it.

## Selection (domain input, `internal/domain/consent`)

`consent.GrantRequest.GrantedPermissionSets` becomes a list of `SetGrantRequest`. Each has a `PermissionSetID` and exactly one of:

| Form | Field | Source |
|---|---|---|
| Service inclusion | `IncludedServiceIDs []id.ServiceID` | API array form, sent by the `services` granularity; capability-model FR-010 derivation; never an intent (FR-015) |
| Intent | `Intent storage.GrantIntent` | API `{"intent": "full"}` or `{"intent": "read_only"}` |
| Explicit | `CapabilityIDs []id.CapabilityID` | API `{"granted_capability_ids": [...]}` |

All entries of one request use the same API form (research R5). The handler rejects a mixed request before calling the domain.

## Pure rules (`internal/domain/capability/rules.go`)

Every rule below is pure and has one owner. Consumers never re-implement one.

| Function | Rule | Callers |
|---|---|---|
| `Offered(agent, set, agentEntry, defs)` | The agent's Offered Capabilities for the set: its effective capabilities minus those that need a service outside the agent's service requirements. Moved from `consent` (Phase 0) | `consent`, `ResolveIntents`, `servicescope` (coverage, candidates) |
| `ReadOnly(offered, defs)` / `ReadOnlyPreset(offered, defs)` | The read-only offered capabilities; the Read-only preset (read-only or mandatory) | `ResolveIntents`, `consent.GrantConsent` |
| `ValidateSelection(effective, ids) error` | Non-empty, no duplicates, subset of `effective`, includes every mandatory capability of `effective` (FR-008) | `consent.GrantConsent` |
| `EqualsOffered(offered, ids) bool` | `ids` equals `offered` as a set (FR-004, Q2). Applied to the explicit form only (FR-015) | `consent.GrantConsent` |
| `ResolveIntents(agent, entries, sets, defs)` | Lists each intent entry's resolved capabilities in set order and keeps its intent: Full to `Offered`, Read-only to `ReadOnly(Offered)` (FR-011) | `servicescope.NewResolvedGrantEntries` only |

`servicescope.ResolveGrant(ctx, permissionSets, capabilities, agent, entries)` is the one read path for stored entries (plan.md R3). It loads the sets and definitions and returns a `ResolvedGrantEntries`; `servicescope.Cover` and `servicescope.Evaluate` accept only that type. `ResolvedGrantEntries.Validity(agent)` applies the validity rules in one order (undeclared set, undeclared capability, stale capability, missing mandatory capability) and invalidates the whole grant (plan.md R5). Callers: token exchange, `consent.CheckConsent`, the consent read models, `servicescope.Evaluator`. `consent.Service.VerifyAgentAccess` returns the stored grant; its callers resolve the entries themselves when they read them.
| `MissingMandatory(effective, ids) (id.CapabilityID, bool)` | First mandatory capability of `effective` absent from `ids` (FR-012) | `servicescope.ResolvedGrantEntries.Validity` |

`servicescope.ResolvedGrantEntries.Validity` applies `MissingMandatory` to each resolved entry of a declared set (an explicit entry, or a Read-only intent entry lacking a mandatory write capability) and, on a failure, invalidates the whole grant (FR-012, plan.md R5). A resolved Full intent entry never trips it.

## Read models (`internal/domain/consent`, rendered by handlers only)

| Read model | Fields | Feeds |
|---|---|---|
| `CapabilityOffer` (per effective capability of a set) | `ID`, `Name`, `Description`, `ReadOnly`, `RequirementType` (effective), `GroupID`, `GroupName`, `ServiceIDs` | Agent detail `permission_sets[].capabilities[]` |
| `CapabilitySelectionView` (per granted set) | `Intent`, `ResolvedCapabilityIDs` | Grant response `capability_selections` |
| `CoveringCapability` (per requested service and covering set) | `CapabilityID`, `SuppliedRequiredScopes` | `requested_service_coverage[].covering_permission_sets[].covering_capabilities[]` |

Group names come from a narrow domain interface `capability.GroupNames` (`GroupNames(ctx, []id.CapabilityGroupID) (map[id.CapabilityGroupID]string, error)`). `capability.Service` implements it from its existing `Resolver` cache: each cached capability entry also holds its group's name, loaded through `CapabilityGroupRepository.Get` on a miss and dropped by the same invalidation that a group update already applies to its capabilities. There is no second cache. `internal/app/builder.go` injects it into `consent.Service`. No repository method is added.

## Derived views (SPA only, never stored)

Computed in `web/src/components/consent/capabilitySelection.ts` from the agent detail and the current selection:

| View | Rule |
|---|---|
| **Full preset** of a set | Every offered capability (`capabilities[]` of the set) |
| **Read-only preset** of a set | Offered capabilities with `read_only` or `requirement_type == mandatory` |
| **Capability Preset** of an included set | `Full` if the selection equals the Full preset, otherwise `Read-only` if it equals the read-only preset, otherwise `Custom` (FR-003). When both presets are equal, the row shows `Full` |
| **Read-only Mode state** | `on` if every included set is at its read-only preset, `off` if every included set is at Full, `Partly` otherwise (FR-002). When every included set's presets are equal, the state is `off` |
| **Keeps write access** | An included set whose selection under Read-only mode keeps a mandatory capability with `read_only == false`; names those capabilities (FR-005) |
| **Services to connect** | Union of `service_ids` of the selected capabilities in included sets (FR-006) |
| **Fixed at approval** | Delegation detail: a stored selection without an intent that equals the Full preset (FR-007, Q3) |
| **Stored preset** | Delegation detail: the stored intent decides (Read-only or Full), otherwise the Capability Preset of the resolved IDs |
| **Withheld** | Offered capabilities of a granted set that the resolved selection lacks; shown under the label "Not granted" (FR-007) |

```mermaid
stateDiagram-v2
  [*] --> Full: first consent
  Full --> ReadOnly: preset control or global switch on
  ReadOnly --> Full: preset control or global switch off
  Full --> Custom: check or uncheck a capability
  ReadOnly --> Custom: check or uncheck a capability
  Custom --> ReadOnly: selection equals read-only preset
  Custom --> Full: selection equals Full preset
```

## PostgreSQL (migrations `062_user_grant_intent` and `063_agent_consent_granularity`)

`063` adds `agents.consent_granularity` ([contracts/migration-063.md](contracts/migration-063.md)). `062` changes no table. It drops the view `user_grant_included_services`, so `servicescope.ResolveGrant` is the only resolver of included services. The SQL and the down guard are in [contracts/migration-062.md](contracts/migration-062.md).

## Error mapping

| Condition | Domain error | HTTP |
|---|---|---|
| Admin agent write with `consent_granularity` `null` or not `services`/`capabilities` | Admin validation error | `400`, `error: "validation failed"` |
| Selection empty, duplicated, or outside the offered capabilities | `consent.ErrInvalidCapabilitySelection` | `400`, `error: "invalid capability selection"` |
| Capability-form selection missing a capability mandatory for the agent | `consent.ErrCapabilitySelectionConflict` | `409`, `error: "capability selection conflict"` |
| Request mixes the array and object forms, or an object has both or neither of `intent` and `granted_capability_ids`, or `intent` is neither `full` nor `read_only` | handler decode error | `400`, `error: "invalid request"` |
| Explicit entry lacks a capability now mandatory for the agent (exchange, permit) | `access_denied`, detail `grant_permission_set_missing` | `403` or AuthZEN deny with consent URL |
| Same (OAuth2 authorize, impersonation) | `ports.ConsentMandatoryCapabilityMissing` | consent required |

## Glossary (`ARCHITECTURE.md`)

- **Add**: Read-only Mode, Capability Preset (with the Full preset as a screen state), Full Intent and Read-only Intent (the stored contracts), Consent Granularity, Offered Capability (the output of `Offered`), Capability Selection.
- **Revise**: GrantedPermissionSetEntry (explicit IDs or an intent; `grant_permission_set_missing` also covers a missing mandatory capability), Candidate Usability (per selected capabilities on the capability screen), UserGrant (Delegation as its user-facing name), Capability (`read_only` stays unverified, but Read-only Mode acts on it and withholds optional write capabilities only).

# Research: Read-Only Mode and Capability-Level Consent

**Feature**: `specs/20261127-103502-consent-capability-narrowing` | **Spec**: [spec.md](spec.md) | **Plan**: [plan.md](plan.md)

## Sources read

- This feature's spec, its clarifications (2026-11-27, 2026-12-04) and the capability model in this tree: `specs/20261127-140720-capability-model/` (spec, plan, research R4–R7 and R18, data-model, migration and observability contracts) and ADR `20261127-190555-capability-model` (Accepted).
- Backend: `internal/domain/storage/user_grant.go`, `internal/domain/capability/rules.go`, `internal/domain/consent/` (`service.go`, `check.go`, `requested_services.go`), `internal/domain/servicescope/grant_coverage.go`, `internal/domain/tokenexchange/grant_resolver.go`, `evaluation.go`, `service.go`, `internal/domain/oauth2/service.go`, `internal/adapters/storage/{memory,postgres}/user_grants.go`, `migrations/057_user_grant_capabilities.*.sql`, `migrations/005_add_agent_service_requirements.up.sql`.
- End-user API: `api/enduser/openapi.yaml` (2.3.0), `internal/adapters/http/handlers/consent/`, `docs/api/enduser-api.md`, `docs/reference/api.md`, `docs/concepts/delegation-and-consent.md`.
- Frontend: `web/src/pages/AgentGrantDetailPage.tsx`, `web/src/components/consent/`, `web/src/types/consent.ts`, `web/src/services/api/consent.ts`, the design-system components and docs (`INDEX.md`, `DECISION_TREES.md`, `COMMON_MISTAKES.md`, `DESIGN_PRINCIPLES.md`), `tests/e2e/frontend/` and `tests/e2e/pages/consent_page.go`.
- ADRs `20261106-141214-service-session-recovery-return`, `20261106-141214-virtual-service-scopes` and its revisions, `048-authzen-delegation-pip`, `012-extproc-in-memory-token-cache`.

## R1. Storing Full intent (FR-004, DB-001)

**Decision**: `storage.GrantedPermissionSetEntry` gains `Full bool` with JSON `full,omitempty`. An entry holds exactly one of two forms:

- `{"permission_set_id": "…", "full": true}`, with no `granted_capability_ids`;
- `{"permission_set_id": "…", "granted_capability_ids": ["…"]}`, with at least one ID and `full` absent.

`UserGrant.Validate` and `ValidateForCreate` enforce this. `Copy` copies the flag. The column `user_grants.granted_permission_sets` stays JSONB, so no table changes.

**Rationale**: A boolean is the smallest form of the one stored preset, and absent-when-false keeps every existing row valid without a data rewrite (Q3: no migration converts explicit entries). The two forms cannot mix, so a reader never has to choose between them.

**Alternatives considered**:

- A `selection` enum (`full`, `explicit`) would add a value with no meaning of its own, because Read-only and Custom are never stored (FR-004).
- Storing Full intent *and* a resolved snapshot would let readers skip resolution, but the snapshot would contradict the intent as soon as the agent changes, and readers would disagree on which form wins.

## R2. One resolution rule for Full intent (FR-011)

**Decision**: Full intent resolves to the capabilities the consent screen offered as Full: the agent's effective capabilities for that set (capability-model R4), minus those that need a service outside the agent's service requirements. This is exactly what `consent.effectiveWithinRequirements` computes today.

- **Phase 0 move**: `effectiveWithinRequirements` moves unchanged into `internal/domain/capability/rules.go` as `EffectiveWithinRequirements(agent, set, agentEntry, defs)`. Consent calls it from there. This is behavior-neutral.
- **New pure rule** `capability.ResolveGrantEntries(agent, entries, sets, defs) []storage.GrantedPermissionSetEntry`: it returns every entry in explicit form. An explicit entry is returned unchanged. A Full entry becomes the IDs of `EffectiveWithinRequirements` for its set in set order. A Full entry whose set is missing or no longer declared is returned with no IDs, so the existing undeclared and missing checks still reject it.
- **Resolution at two central seams**, so no reader can see an unresolved Full entry:
  - `consent.Service.VerifyAgentAccess` returns the grant with resolved entries. Its four callers therefore receive them unchanged: token exchange (`tokenexchange/grant_resolver.go`, and through it `project` for the permit and `granted_capabilities`), the OAuth2 authorize and refresh storage (`oauth2server/fosite_storage.go`), and the refresh-scope narrowing in `oauth2server/service_scopes.go`, which passes them to `servicescope.UndeclaredPermissionSet` and `Evaluator.Evaluate`. The resolved copy is never written back: every grant write (`GrantConsent`, revoke) reads the stored grant from the repository.
  - `servicescope.Evaluator.Evaluate` resolves the selection it receives itself, because it already loads the sets and definitions. Resolution is idempotent on explicit entries, so a resolved selection passes through unchanged. This covers every Virtual Service Scope consumer, including requested-service validation in consent.
  - `consent.CheckConsent` and the consent read models (`IncludedServices`, grant response) resolve through the same rule; `consent.Service` already has the permission-set querier and the capability resolver.
  - The memory adapter's `grantReferencesService` resolves too. The storage factory gives the memory `UserGrantRepository` the agent and permission-set repositories as port interfaces (`ports.AgentRepository`, `ports.PermissionSetRepository`), as it already wires the memory `PermissionSetRepository`.
  Each passes the resolved entries to the unchanged checks.
- **Definitions**: `capability.ReferencedIDs(sets, entries)` already returns every capability of the resolved sets, so one `GetByIDs` call still covers Full entries. `resolveGrantCoverage` resolves definitions before the undeclared check, because resolution needs them.

**Rationale**: Full must mean the same set of capabilities on the consent screen, at exchange, in policy and in SQL (Q2: "Full" means one thing wherever Alice sees it). One owner in `capability/rules.go` follows the capability model's rule-ownership table. A resolved Full entry is by construction inside the effective list, so it can never be undeclared or stale while its set is declared.

**Alternatives considered**:

- Resolve to `capability.Effective` without the service-requirement filter. Rejected: an agent with requirements would then receive capabilities that the consent screen never showed as part of Full.
- Resolve to every capability the *set* offers, as ADR `20261127-190555-capability-model` § 1 sketched ("every capability the set offers"). Rejected by the spec: Full is "every capability that the agent's entry lists" (FR-003, FR-011). The new ADR records the difference (R11).

## R3. SQL readers of included services (FR-011, DB-001)

**Decision**: Migration `059_user_grant_intent` drops the view `user_grant_included_services`. Its three readers stop deriving services in SQL:

- the dependent agents of a session (`CountAgentsByPrincipalAndServiceID`, `ListByPrincipalAndServiceID`) are resolved in the OAuth2 session service. It lists the user's grants, expired ones included, with `ListIncludingExpiredByPrincipal`, loads their agents, permission sets and capabilities in one batched lookup each, and resolves every grant with `servicescope.NewResolvedGrantEntries`;
- the service-deletion guard in `postgres/thirdparty_provider.go` refuses a service any capability is scoped to.

**Rationale**: Resolving intents in SQL would copy the Offered Capability rule into the view, a second implementation that only a parity test could keep aligned with `servicescope.ResolveGrant`. A user holds at most one grant per agent, so resolving them costs four queries per request regardless of the number of sessions; the session list previously ran one count query per session. The deletion guard needs no resolution: a grant reaches a service only through a capability, and a capability an active grant holds cannot be deleted.

**Alternatives considered**: Replacing the view with one that also resolves intents in SQL, checked by a Go/SQL parity integration test. It was the first implementation of this feature and was dropped to keep one owner of the rule.

**Capability deletion**: `CountActiveGrantsReferencingCapability` still matches explicit IDs only, and that is correct. A capability can be deleted only after no set includes it (`RESTRICT` on `permission_set_capabilities`), and a Full entry then resolves without it (spec edge case "Operator removes a capability"). No change is needed.

## R4. Down migration (DB-001)

**Decision**: `059` down refuses, with `RAISE EXCEPTION` and a count-only message, when any `user_grants.granted_permission_sets` element has `"full": true`. Otherwise it restores the `057` view.

**Rationale**: This rule came from planning, not from a clarification answer, so it is decision D2 and needs explicit approval. Converting intent to its current resolution would freeze a widening contract into a fixed list, and dropping the entry would narrow. Either would silently change a grant, so the down migration refuses, as capability-model D6 does for unrepresentable data. The remediation (revoke the affected grants, or have users approve again) goes in the upgrade notes.

## R5. End-user API version and request shape (FR-008, FR-009, API-001)

**Decision**: End-user API `2.3.0` → `2.5.0`, additive. The full contract is in [contracts/enduser-api.md](contracts/enduser-api.md).

- **Grant request**: each value of `granted_permission_sets` is either the existing array of service IDs (kept, not deprecated, because the `services` Consent Granularity sends it; it keeps capability-model FR-010 meaning including both rules, R16) or a new `CapabilitySelection` object, `{"full": true}` or `{"granted_capability_ids": [...]}`. A request that mixes the two forms across sets is rejected with `400`.
- **Two request forms, permanently**: ADR `20261127-190555-capability-model` § 4 kept the included-service form "until #580". This feature keeps it for good, because the `services` Consent Granularity sends it, and the new ADR records that decision. The capability views are authoritative for both granularities: `capability_selections` in the grant response and `capabilities[]` in the agent detail. `granted_permission_sets`, `service_scopes` and the per-set `supplied_required_scopes` are derived projections of the same stored entries, kept for the per-service screen.
- **Grant response**: `UserGrant.granted_permission_sets` keeps its meaning (derived included services, now with Full resolved). A new required member `capability_selections` maps each granted set to `{full, granted_capability_ids}`, where the IDs are the resolved capabilities.
- **Agent detail**: `PermissionSetWithRequirement` gains `capabilities[]`. Each entry has `id`, `name`, `description`, `read_only`, `requirement_type` (effective, for this agent), `group` (`id`, `name`) and `service_ids`, in set order. Only capabilities that the agent may request are listed (FR-001, FR-010).
- **Requested-service coverage**: `CoveringPermissionSet` gains `covering_capabilities[]` of `{capability_id, supplied_required_scopes}`, so the SPA's Save gate can judge a capability selection (R9).
- **Errors**: a new `error` value `invalid capability selection`, `400`, whose `message` names the permission set and the offending capability ID (US2.4). The envelope is the existing `ErrorResponse`, not RFC 7807, so the spec's US2.4 says "error response".

**Rationale**: Every change is a new member or a new alternative of an existing value, so 2.3.0 clients keep working. ARCHITECTURE.md § 5 and the 2.1.0 and 2.3.0 precedents treat that as a minor bump. Keeping the array form costs one branch in the handler. It is safe because capability-model FR-010 never grants a capability that needs an excluded service. Since the 2026-12-05 clarification it is also the form of the `services` Consent Granularity, so it is not deprecated (spec FR-009, R16).

**Alternatives considered**:

- **3.0.0**, replacing the array form: clean, but breaks any client that still posts service IDs, with no security gain.
- **Allow mixing forms per set**: makes the stored grant depend on two validators in one request and gives no client a benefit, because the SPA sends one form.
- **Expose canonical IDs in the consent API**: unnecessary. The SPA needs UUIDs only, and canonical IDs are policy keys (capability model).

## R6. Selection validation and storage (FR-004, FR-008, SR-003)

**Decision**: `consent.Service.GrantConsent` takes a per-set selection union. Selection-form requests are validated in the domain, before every existing check (mandatory sets, requested services, active sessions):

1. The set must be declared by the agent (existing `ErrGrantValidation`).
2. `effective := capability.EffectiveWithinRequirements(...)`.
3. Explicit IDs must be non-empty, have no duplicates, be a subset of `effective`, and include every capability in `effective` that is mandatory. Otherwise the request fails with `ErrInvalidCapabilitySelection`, naming the set and the first offending ID.
4. When capability-form IDs equal `effective` as a set, the stored entry is Full intent (Q2). `{"full": true}` is always stored as Full intent. An included-service request is stored as its derived explicit IDs, even when they equal `effective` (FR-015, R16).
5. An optional set with no entry in the request is switched off. A mandatory set must be present (existing `ErrMissingMandatoryPS`).
6. The included-service form derives its explicit IDs with the capability model's FR-010 rule and then passes them through the same `ValidateSelection`. Its form-specific code only decodes and derives, so the subset and mandatory invariant has one grant-time implementation for both forms.

The included services that later checks need (`ValidateSubmission`, `validateRequestedServices`) are taken from the resolved selection, through `capability.IncludedServices`. `grantMatchesRequest` compares the stored forms, so re-approving an unchanged Full selection is still a no-op.

**Rationale**: The rules are domain invariants (Principle VI). Placing them in `consent` next to the existing derivation keeps the handler a decoder. The pure parts — equality to Full and subset and mandatory checks — go in `capability/rules.go` as `ValidateSelection` and `IsFullSelection`, so the SPA's logic has one server-side owner to mirror in tests.

## R7. Missing mandatory capability (FR-012)

**Decision**:

- **Exchange and permit**: a new pure check `servicescope.FirstMissingMandatoryCapability(agent, resolvedEntries, sets, defs)` returns the first capability that is mandatory in `EffectiveWithinRequirements` and absent from an explicit entry. `Cover` treats it like a stale capability: `CoveragePermissionSetMissing`. `resolveGrantCoverage` maps it to the existing `access_denied` with detail `grant_permission_set_missing`, the consent `error_uri` and `Diagnostic.WithCapability(missing ID)`.
- **OAuth2 authorize and impersonation**: `consent.CheckConsent` runs the same check after the undeclared check and returns a new internal reason `ports.ConsentMandatoryCapabilityMissing`. `oauth2.Service` handles it like `ConsentPermissionSetUndeclared`, so the user goes to the consent screen. Impersonation treats it as consent required, as for an undeclared set.

**Wire meaning**: `grant_permission_set_missing` now means "a grant entry no longer satisfies its set": a capability has left the set, or an explicit entry lacks a capability that is now mandatory. The GrantedPermissionSetEntry glossary entry lists both triggers (T005).

**Rationale**: FR-012 requires the stale-capability response. Reusing `grant_permission_set_missing` keeps the AuthZEN denial enum and the `/oauth2/token` contract unchanged, which is the capability model's R7 precedent. A Full entry never trips the check, because it resolves to the current effective list.

**Alternatives considered**: A new detail code (`grant_capability_required_missing`) would extend the AuthZEN denial enum and ExtProc's denial mapping, an end-user API change the spec does not ask for.

## R8. A Full-intent service without a session (FR-013)

**Decision**: No new code path. After R2, coverage succeeds for every service of the resolved grant. Exchange for a service without a usable session already fails at token-exchange step 10 with `invalid_grant` and `oauth2session.ServiceAuthorizeURL(service)`, under ADR `20261106-141214-service-session-recovery-return`, which governs the return target since it superseded the fixed `/sessions` return of ADR `044-service-specific-session-recovery-url`. Exchange for other services is unaffected, because coverage and session checks are per requested service.

- `CheckConsent` reports `ConsentIncludedSessionMissing` for the new service once Full resolves to it. The OAuth2 authorize flow already treats that as a login to complete, not as new consent. This matches FR-013, which forbids requiring new consent but not a login.
- The delegation detail lists every service of the resolved capabilities and marks those without an active session "Not connected" with a Login action (FR-007), reusing the consent page's login flow.

**Spec correction**: FR-013 and its edge case cited ADR `044-service-specific-session-recovery-url`. They now cite `20261106-141214-service-session-recovery-return`.

## R9. Requested services (Virtual Service Scopes) on a capability screen

**Context**: When an agent asks for a service through a Virtual Service Scope, the consent page groups the permission-set rows under "{agent} is asking for {service}". The Save gate needs the selected covering sets' `supplied_required_scopes`. Both ADR `20261106-141214-virtual-service-scopes` and its revisions are Accepted.

**Decision**:

- The requested-service group keeps its heading, which names the requested service. That is the agent's own request and the user must know which login it needs. It is an explicit exception to FR-001's "no service names on the permissions card", which applies to permission-set rows and capability checkboxes. The exception needs approval (decision D4), and FR-001 then gets one sentence naming it.
- Coverage moves to capability granularity. The broker computes `covering_capabilities[].supplied_required_scopes` with the same `ForIncludedServices` contribution rule per capability. The SPA's gate unions the supplied scopes of the checked capabilities in included covering sets. The server-side `validateRequestedServices` stays authoritative and evaluates the resolved selection (R6).

- The capabilities that supply a requested scope (`covering_capabilities[]`) carry an **Asked for** badge in their set's capability list, and a covering set opens that list while the request is not allowed yet. The group's status reads "Not allowed yet", "More capabilities needed" or "Allowed", and the reason under Save points to the marked capabilities. The badge names no service or scope, so FR-001 holds for the rows.
- **Candidate Usability**: on the capability screen, a covering set's candidate is the contribution of its selected capabilities, not of the whole set. The glossary entry is revised to say so (T005); on the per-service screen it keeps its per-set meaning.

**Rationale**: Removing the heading would hide which login the agent requested. Keeping per-set coverage would let a user uncheck the one capability that supplies the requested scope while the gate still showed "Permission set on".

## R10. Consent screen and delegation detail in the SPA (FR-001–FR-007)

**Decision**:

- **Consent Granularity** (R16): everything in this section applies to agents in the `capabilities` granularity. For `services` agents, `AgentGrantDetailPage` renders today's per-service screen unchanged, and the My Agent Delegations card keeps opening `/agents/:agentId`.
- **Naming**: "Delegation" is the user-facing name of a UserGrant, as in My Agent Delegations, so the summary page is the delegation detail (`DelegationDetailPage`) while `AgentGrantDetailPage` stays the consent screen. The derived view is called *withheld* in the design; its on-screen label is "Not granted".
- **Separate delegation detail route** (decision D5): a new SPA route `/delegations/:agentId` (`DelegationDetailPage`) renders State E: granted capabilities by group, the derived preset, "Not granted", the "Fixed at approval" note, connected accounts with Login for "Not connected" services, the validity, **Revoke All Access** and **Change permissions** (FR-007). My Agent Delegations (`ConsentOverviewPage`) links the cards of `capabilities` agents there.
  - `/agents/:agentId` (`AgentGrantDetailPage`) stays the consent screen in every case. **Change permissions** navigates to it, and it rebuilds the selection from `capability_selections` (US4.2), as it pre-fills from the stored grant today.
  - **Rationale**: every flow that sends a user to consent already targets `/agents/:agentId` and needs the form, not a summary: the consent `error_uri` of token exchange and the permit (including US5.3), the incremental-authorization `session_token` entry, and the return from an account login with a restored selection. A summary mode on that route would need fragile rules about when to skip it.
  - **Alternative rejected**: one route with a summary mode when a grant exists. Every consent entry point would need an exception, and a user sent by an `error_uri` would land one click away from what US5.3 expects.
  - The SPA is root-mounted (ADR `035-root-mounted-spa`), so the new route needs no broker change and calls no new endpoint.
- **Components**: the `capabilities` screen gets new components `CapabilitySetsList.tsx` and `CapabilitySetCard.tsx` in `web/src/components/consent/`. `PermissionSetsList.tsx` and `PermissionSetCard.tsx` stay unchanged for the `services` screen (R16), so neither screen can regress the other.
- **Selection state**: a pure module `web/src/components/consent/capabilitySelection.ts` computes the presets, the derived row state (Read-only, Full, Custom), the global state (on, off, Partly), Read-only mode on and off, "Keeps write access", the services needed and the request body. Vitest covers it table-driven, mirroring the server rules of R6.
- **Global switch**: the design-system `Switch` stays boolean. When the derived state is Partly, the switch shows off, and a visible `Badge` "Partly" with an icon is linked through `aria-describedby`. Switching it on applies Read-only mode. ARIA `role="switch"` does not support `aria-checked="mixed"`, so this is the "equivalent pattern" the spec allows. No tri-state primitive is added (decision D6).
- **Preset control**: a new design-system primitive `SegmentedControl` in `web/src/design-system/components/inputs/` with radiogroup semantics, roving focus, arrow keys, CVA variants, a Storybook story that passes the a11y addon, and Vitest tests. No existing primitive fits: `Tabs` has tab semantics, and `Radio` has no group. It is reusable beyond consent, so Principle XI puts it in the design system.
- **Capabilities**: the existing `Accordion` for the expand control; the design-system `Checkbox` per capability under a group heading (`h4`). A locked mandatory capability is a disabled checkbox with the description "Required by this agent", announced through `aria-describedby`. On the capability screen, the include toggle of optional sets uses the design-system `Switch`, keeping the accessible name "Toggle {set}" that the page objects use.
- **Removed from the card of `capabilities` agents**: the service chips and per-service include switches (FR-001). The `services` card keeps both. `components/consent/ScopeList.tsx` is already unused, so it is left alone (scope rule).
- **Selection preservation**: `saveConsentSelections` and `loadConsentState` store the capability selection next to the included-service map, and each screen restores its own form, so a selection survives the OAuth login round trip in both granularities.

## R11. Architecture decision record

**Decision**: A new ADR `adrs/YYYYMMDD-HHMMSS-consent-capability-selection.md`, created in Phase 2a with status Proposed and Accepted in this feature's PR (Principle II). It records:

- the Full intent marker and its resolution rule (R2), which replaces the "every capability the set offers" sketch in ADR `20261127-190555-capability-model` § 4;
- the exception to the capability model's "no user gains access they did not grant": operator changes authorize the widening of an intent grant: a change to the agent's entry, a service requirement added or widened, for an entry without a capability list a capability added to the permission set, and, for Read-only intent, a capability reclassified as `read_only`; each is attributed by its audit record (`agents.agent.updated`, `permissionset.permission_set.updated`, `capability.capability_group.updated`), and grant audit events record Full intent (SR-004);
- that the Grant Context grant version versions the stored grant, not its resolution (R12);
- the fail-closed rule for a missing mandatory capability (R7);
- end-user API 2.5.0, the permanently kept service-array form with the capability views as the authoritative ones, and the mixing rule (R5);
- the new SPA route `/delegations/:agentId`, added to the canonical routes of ADR `035-root-mounted-spa`, and that My Agent Delegations opens it for `capabilities` agents and `/agents/:agentId` for `services` agents (R10);
- the per-agent Consent Granularity, its derivation rule, Admin API 4.2.0, migration `060` and FR-015 (R16);
- the guarded down migration (R4);
- the consent-screen claims bound to the capability model's gateway-enforcement assumption (SR-002).

It extends ADR `20261127-190555-capability-model` and supersedes it in part: the marker meaning sketched in § 4 ("every capability the set offers") and § 4's "until #580" limit on the included-service request form. Every other decision of that ADR stays binding.

## R12. Caches and widening latency (FR-011)

**Decision**: No cache change. A Full intent widening reaches policy and the upstream token within the existing bounds:

- the capability resolver and permission-set caches (60 s TTL);
- the ExtProc permit freshness (≤60 s, ADR `048-authzen-delegation-pip`);
- the ExtProc token cache entry lifetime (ADR `012-extproc-in-memory-token-cache`).

`ExchangeResultBinding` includes the resource scope set, so a widened scope set never reuses a narrower result. The grant's `updated_at` does not change on a widening, because the stored grant does not change. The spec's "next token exchange" wording means the first exchange after these caches expire.

**Grant version** (ADR `048-authzen-delegation-pip`): the Grant Context's grant version is `grant.updated_at`, so it versions the stored grant, not its resolution. Two permits for the same Full grant can carry the same version and different `granted_capabilities`. That is safe for result reuse because `ExchangeResultBinding` also binds the sorted resource scope set, so a widened grant never reuses a narrower result. The new ADR records this, and that a policy must not treat an unchanged grant version as an unchanged delegation.

## R13. Observability and audit (SR-004, Principle XV)

**Decision**: [contracts/observability.md](contracts/observability.md).

- `consent.grant.created`, `.updated` and `.revoked` already log the stored `granted_permission_sets`. An intent entry serializes as `{"permission_set_id", "intent"}` with `"full"` or `"read_only"`, which records the intent as such (SR-004). No new event.
- A rejected selection is not logged, matching other consent validation failures.
- FR-012 failures use the existing grant-authorization diagnostic with `capability_id`.
- `agents.agent.created` and `.updated` gain `consent_granularity`, and `.updated` gains `previous_observed_consent_granularity` (R16).
- No new span, span attribute or metric. Migrations `059` and `060` add no repository method.

## R14. Configuration

**Decision**: No configuration parameter, so `internal/ports/config.go`, `docs/configuration.md`, `examples/config/`, `configs/` and the Helm chart do not change.

## R15. Tests that exercise the per-service screen

**Decision** (revised 2026-12-05 by R16, replacing the first form of decision D7): the per-service screen stays for agents in the `services` granularity, so its Playwright tests and the page-object methods `ExcludePermissionSetService` and `IsPermissionSetServiceExcluded` stay.

- `permission_sets_frontend_test.go`, `selection_preservation_test.go`, `service_icons_test.go` and `revoke_grant_flow_test.go` define agents without capability lists, so their agents derive `services` and the tests keep passing unchanged. A test whose fixture lists capabilities sets `consent_granularity: services` explicitly instead of being rewritten.
- The capability screen gets its own tests (`capability_selection_test.go`). Revoking from `/delegations/:agentId` is covered there (US4).
- The selection-preservation behavior of the capability screen is covered by a new case in `capability_selection_test.go`, not by rewriting `selection_preservation_test.go`.

## R16. Consent Granularity per agent (FR-014–FR-016, DB-002)

**Context**: Clarification 2026-12-05. The new screen should not switch on for every agent at once. The end-user API accepts both grant forms, so the granularity can stay on the agent and need not be recorded on the grant.

**Decision**:

- **Storage**: `storage.Agent` gains `ConsentGranularity` (`services` | `capabilities`), stored in a new required column `agents.consent_granularity` with a `CHECK`. Migration `060_agent_consent_granularity` adds it, sets existing rows with the rule below and adds the constraint, in one transaction. Down drops the column. Both adapters store the field, and the postgres agent queries list the column explicitly.
- **Derivation rule** (`agents` domain, pure): `capabilities` when any `AgentPermissionSetEntry.Capabilities` is non-empty, otherwise `services`. It is applied when the field is omitted on `POST /api/agents`, `PUT /api/agents/{agent-id}` and the external-ID reconcile `PUT /api/agents`. That matches the replace semantics of other optional members, which are reset when omitted. `null` and unknown values are `400 validation failed`. The reconcile no-op comparison includes the stored value.
- **Exposure**: Admin API 4.2.0 → 4.2.0, additive: `consent_granularity` is optional on writes and required on `Agent` responses. The end-user agent detail gains the required `consent_granularity` member (2.5.0).
- **Grant meaning**: the granularity chooses the screen only. Both grant forms stay accepted for every agent (FR-009). Only the capability form can produce Full intent (FR-015), so an approval on the per-service screen never widens later. The stored `full` flag therefore records whether a capability-granularity Full approval happened, and no per-grant granularity field is needed.
- **SPA**: `AgentGrantDetailPage` branches on the granularity: `services` renders today's components, and `capabilities` renders this feature's. `DelegationCard` links to `/delegations/:agentId` for `capabilities` and to `/agents/:agentId` for `services`. Switching granularity needs no grant change, because the capability screen rebuilds any grant from `capability_selections` and the per-service screen from `granted_permission_sets`, which both responses carry.
- **Switching back to `services`**: allowed without a warning or block (clarification 2026-12-05). Approving again on the per-service screen can include capabilities that the user withheld on the capability screen. Choosing the granularity is the operator's responsibility, and the agent audit record attributes the switch.
- **Audit**: `agents.agent.created` and `agents.agent.updated` gain `consent_granularity`, and `.updated` also gains `previous_observed_consent_granularity`, so a granularity change is attributable to the operator.

**Rationale**: Derivation means that the operator who writes capability lists, and so has modelled the agent for the new screen, gets it without a second setting. Every agent upgraded from the capability model keeps the per-service screen until its operator acts. FR-015 removes the one case in which the per-service screen could create a widening grant that the user never saw as "Full".

**Alternatives considered**:

- **Derive on every read, with no stored field**: simplest, but an operator could not opt in an agent that uses whole sets without listing their capabilities. They would have to restate every capability.
- **Keep the stored value when the field is omitted on replace**: inconsistent with the documented replace semantics of the other optional members, and a reconcile `PUT` could not reset a granularity to its derived value.
- **Record the granularity on each grant**: redundant once FR-015 holds. The grant meaning is identical for both granularities, and the `full` flag already marks the only difference.
- **A broker configuration switch**: global, so it cannot roll out per agent.

## Deferred findings (not tasks of this feature)

These predate the feature. Under Feature Scope rules, ask the user whether to file issues.

- `agent_detail_handler.go` emits snake_case agent metadata, `service_requirements[]` and no `available_services`, while `api/enduser/openapi.yaml` documents camelCase fields and `available_services` (end-user API report, 2026-12-04).
- `Checkbox.tsx` claims indeterminate support in its header comment but implements none.
- The empty-object grant revoke documented in the OpenAPI has no handler branch (already deferred by the capability model).

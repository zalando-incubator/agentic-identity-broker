# Capability Selection on the Consent Screen, Grant Intents and Consent Granularity

**Status**: Accepted
**Date**: 2026-12-05
**Feature**: `20261127-103502-consent-capability-narrowing` (issue #580, part 2 of #285)
**Extends**: `20261127-190555-capability-model`
**Supersedes in part**: `20261127-190555-capability-model`, only these points:

- § 4: the per-set marker sketched there as "every capability the set offers" is replaced by Full Intent as defined in decision 1 below, and the "until #580" limit on the included-service request form is lifted, so that form stays accepted permanently (decision 5).
- § 1 and § 3 (migration `057`): the property that a grant never extends to services its user never included. § 1 states it as the reason a capability's services are fixed at creation, and `057` as "no grant is broadened". An intent entry (decision 1) extends to the services of capabilities the operator adds later, including services the user never included or connected (decision 2). The § 1 rule itself stays binding: a capability's services are still fixed at creation, so no existing capability gains a service, and explicit entries keep the property.
- § 4: "Token exchange keeps using the granted capabilities until the user consents again" for a set that lacks a capability made mandatory after consent (its FR-023). A resolved entry that lacks a capability now mandatory for the agent fails the whole grant closed for token exchange and permit resolution too (decision 4). Otherwise a Read-only Intent grant would keep exchanging after a write capability became mandatory. The consent check still asks for consent again, as § 4 requires.
- § 3: a service requirement counts as covered by a capability of any declared set. A mandatory service requirement now counts as covered only by a capability of a mandatory set (see Invariants). Agent writes return `400` and permission-set updates `409` as before.
- § 5: "SQL readers use one database view, `user_grant_included_services`, for derived included services." Migration `059` drops the view (decision 8). Derived included services have one implementation, `servicescope.ResolveGrant`, and no SQL form.

Every other decision of `20261127-190555-capability-model` stays binding, including its enforcement boundary (§ 10).
**Builds on**: `048-authzen-delegation-pip`, `035-root-mounted-spa`, `20261106-141214-service-session-recovery-return`, `20261106-141214-virtual-service-scopes`

## Context

ADR `20261127-190555-capability-model` stores explicit granted capability IDs per permission set and keeps the included-service consent request. Users still cannot choose capabilities: the consent screen offers whole services, and a grant cannot follow later changes to the agent.

Issue #580 adds a Read-only mode switch, a Read-only / Full preset per permission set and capability checkboxes. Users who approve a set at Full expect the agent to keep "everything it asks for in this set", including capabilities the operator adds later. Users who approve a set at Read-only expect the agent never to gain write access without them, even when every capability it asks for today is read-only. Users who approve a fixed selection expect it to stay fixed. Operators need to introduce the new screen per agent, not for every agent at once.

The stakeholder approved decisions D1–D11 of the feature plan on 2026-12-05, and the architecture review decisions R1–R7 on 2026-12-07 (plan.md § Architecture review decisions).

## Decision

1. **Grant intents: Full Intent and Read-only Intent.**
   - A granted set entry holds exactly one of two forms: `{"permission_set_id", "intent": "full" | "read_only"}` with no capability IDs (intent form), or `{"permission_set_id", "granted_capability_ids": [...]}` with at least one unique ID and no `intent` member (explicit form). One attribute holds the intent, so a future intent is a new enum value, not a new member.
   - Full Intent resolves to the Offered Capabilities of the set: the agent's Effective Capabilities for the set (`20261127-190555-capability-model` § 2), minus every capability that needs a service outside the agent's service requirements when the agent has any. An agent entry without a capability list therefore resolves to every capability of the set. One pure rule owns this, `capability.Offered`.
   - Read-only Intent resolves to the Offered Capabilities classified `read_only` (`capability.ReadOnly`). It never resolves to a write capability. A write capability that becomes mandatory for the agent is therefore missing from the resolved entry, and the grant fails closed until the user approves again (decision 4).
   - Intents resolve at read time, in set order (`capability.ResolveIntents`). Capabilities later added to the agent's entry, or to the set when the entry lists none, are granted without new consent: every one for Full Intent, the read-only ones for Read-only Intent. Removed capabilities drop out without failing closed.
   - The broker stores Full Intent when the request carries `{"intent": "full"}`, or when an explicit capability selection equals the Offered Capabilities as a set and the Read-only preset does not. A selection equal to both presets may be a Read-only approval that keeps a mandatory write capability, so it stays in explicit form and never widens. It stores Read-only Intent when the request carries `{"intent": "read_only"}`, even when the Read-only and Full presets are equal, so a Read-only approval never widens to write access. When a write capability is mandatory for the agent at approval, Read-only Intent could not hold it, so the broker rejects `{"intent": "read_only"}` with `409 read-only intent conflict` and keeps the stored grant; the client sends the Read-only preset (read-only and mandatory capabilities) in explicit form instead. The broker never turns a requested intent into a different stored form. Every other selection is stored in explicit form. The Read-only, Full and Custom presets are screen states and are never stored.
   - The capability screen sends Read-only Intent for a set at its Read-only preset, Full Intent for a set at its Full preset, and explicit IDs otherwise. Where both presets are equal, it sends Read-only Intent while Read-only mode is on or when the stored grant already holds Read-only Intent.
   - No migration converts explicit entries to an intent. An explicit entry that equals a preset stays fixed until the user approves again.

2. **Widening without user action (exception).**
   - An intent is an exception to "no user gains access they did not grant" of `20261127-190555-capability-model`. The user's Full or Read-only approval authorizes later additions within that intent. The widening can reach a service the user never included or connected, which the Supersedes clause above records. These operator changes are the authorizing acts:
     - a change to the agent's permission-set entry, recorded by `agents.agent.updated`. It widens Full Intent, and Read-only Intent when the added capability is read-only;
     - a service requirement added to the agent, or widened to more scopes, recorded by `agents.agent.updated`. An effective capability needing that service becomes an Offered Capability, which widens Full Intent, and Read-only Intent when the capability is read-only;
     - for an agent entry without a capability list, a capability added to the permission set, recorded by `permissionset.permission_set.updated` (its `capabilities` and `previous_observed_capabilities` fields). It widens Full Intent, and Read-only Intent when the capability is read-only;
     - a capability reclassified from write to `read_only`, recorded by `capability.capability_group.updated` (its `capabilities[].read_only` field). It widens every Read-only Intent that offers the capability. Full Intent already holds it.
   - Each record identifies the operator through the existing request-security `actor` and the change through its snapshot fields.
   - `consent.grant.created`, `.updated` and `.revoked` serialize the stored entries, so an intent appears as `{"permission_set_id": "…", "intent": "full"}` or `"read_only"`. No field is added.
   - A capability added to a shared set reaches the intent grants of every agent whose entry for that set lists no capabilities. Operators who need a stable set for an agent list its capabilities in the agent entry.

3. **Grant version and result reuse.**
   - The Grant Context grant version of `048-authzen-delegation-pip` stays `grant.updated_at`. It versions the stored grant, not its resolution. Two permits for one intent grant can carry the same version and different `granted_capabilities`.
   - Result reuse stays safe because `ExchangeResultBinding` also binds the sorted resource scope set, so a widened scope set never reuses an earlier result.
   - A policy must not treat an unchanged grant version as an unchanged delegation.
   - A widening reaches policy and the upstream token within the existing bounds: the capability resolver and permission-set caches (60 s), the permit freshness (≤60 s) and the ExtProc token cache entry lifetime (`012-extproc-in-memory-token-cache`). No cache changes.
   - The permit's `granted_capabilities` lists the resolved capabilities of an intent entry and never the intent. The token-exchange response, the permit and the OPA input keep their shape.

4. **Grant validity fails closed for the whole grant.**
   - A resolved entry that lacks a capability now mandatory for the agent fails closed: an explicit entry, or a Read-only Intent entry when the mandatory capability writes. Token exchange and permit resolution return the existing `access_denied` with detail `grant_permission_set_missing` and the consent `error_uri`, with the diagnostic `capability_id` set to the missing capability. OAuth2 authorize and local impersonation treat it as consent required (`ports.ConsentMandatoryCapabilityMissing`).
   - The failure invalidates the whole grant, not only the entry's set: requests for a service that only another, unaffected set grants fail too, until the user approves again. One rule owns the check and its order, `servicescope.ResolvedGrantEntries.Validity`: a permission set the agent no longer declares, a granted capability the agent no longer declares, a granted capability its set no longer includes or that has no definition, then a missing mandatory capability. Token exchange, coverage and the consent check all call it.
   - An intent entry that resolves to no capability, because the operator removed or reclassified every capability it covered, is not a failure: it grants nothing, and the rest of the grant stays usable.
   - `grant_permission_set_missing` therefore means "a grant entry no longer satisfies its set": a granted capability has left the set, or an entry lacks a capability that is now mandatory. The AuthZEN denial enum does not change.
   - The broker never adds the missing capability to a grant. A Full Intent entry never trips this check, because it resolves to the current Offered Capabilities.
   - An intent entry that resolves to a capability needing a service the user never connected stays valid for token exchange: exchange for that service fails with the existing missing-session `invalid_grant` and the recovery `error_uri` of `20261106-141214-service-session-recovery-return`, and exchange for the other services keeps working. OAuth2 authorize and local impersonation check the sessions of every service the resolved grant includes, so they report `included_session_missing` for the new service and require the user to connect it first: authorize sends the user to the consent page, where the screen offers the login, and local impersonation returns `consent_required`. The stored grant stays unchanged.

5. **End-User API 2.4.0.** The change is additive.
   - Agent detail gains the required `consent_granularity` and, per permission set, `capabilities[]` (`CapabilityOffer`: ID, name, description, `read_only`, effective requirement type, group and service IDs), listing the Offered Capabilities in set order.
   - Each value of the grant request's `granted_permission_sets` is either the included-service array or a `CapabilitySelection` object, `{"intent": "full"}`, `{"intent": "read_only"}` or `{"granted_capability_ids": [...]}`. Both forms are accepted for agents of either Consent Granularity. All values of one request use one form; a mixed request returns `400 invalid request`.
   - The included-service array is kept permanently and is not deprecated, because the `services` Consent Granularity sends it. It keeps the derivation of `20261127-190555-capability-model` § 4: a service counts as required when a capability mandatory for the agent needs it, and including a service grants every listed capability whose services are all included.
   - An included-service request never produces an intent. Its derived capabilities are stored in explicit form even when they equal the Offered Capabilities. This is the one place where the request form decides whether a grant widens later.
   - A capability selection must be non-empty, have no duplicates, contain only Offered Capabilities and include every capability mandatory for the agent. For each service that the agent's service requirements make mandatory and that an Offered Capability of the set needs, it must keep one such capability, as the included-service form must include that service. Otherwise the request returns `400 invalid capability selection`, naming the set and the capability or service, and changes nothing. Validation runs in the domain before every existing grant check, and the included-service form passes its derived IDs through the same check.
   - The grant response gains the required `reconsent_required`, true when the grant fails validity and authorizes nothing until the user approves again, and the required `capability_selections`: per granted set, the stored `intent`, if any, and the `resolved_capability_ids` it resolves to now. The response name differs from the request's `granted_capability_ids`, so a client does not send a resolved intent back as a fixed list. It and the agent detail's `capabilities[]` are the authoritative views for both Consent Granularities. `granted_permission_sets`, `service_scopes` and `supplied_required_scopes` are derived projections of the same stored entries, kept for the per-service screen.
   - `CoveringPermissionSet` gains `covering_capabilities[]`, the Offered Capabilities of the set that need the requested service, with the required scopes each supplies, so a capability selection can satisfy a requested service. Server-side requested-service validation stays authoritative and evaluates the resolved selection.

6. **Delegation detail route.** The SPA adds `/delegations/:agentId` to the canonical routes of `035-root-mounted-spa`. It shows the delegation detail of an agent in the `capabilities` Consent Granularity: granted capabilities by group, the derived preset, the capabilities not granted, connected accounts and **Change permissions**. My Agent Delegations opens it for `capabilities` agents and `/agents/:agentId` for `services` agents. `/agents/:agentId` stays the consent screen for every entry point (`error_uri`, `session_token`, login return). The route needs no broker change and calls no new endpoint.

7. **Consent Granularity.**
   - Every agent has a Consent Granularity, `services` or `capabilities`. `capabilities` shows the capability screen and the delegation detail. `services` shows the per-service consent screen of `20261127-190555-capability-model`.
   - When the Admin API request omits it on create, replace or external-ID reconcile, it is derived: `capabilities` when any permission-set entry lists capabilities, `services` otherwise (`agents.DeriveConsentGranularity`). `null` and unknown values return `400 validation failed`. The reconcile no-op comparison includes the resulting value.
   - The agents domain service sets the value before every write. Both agent repositories reject an agent without a valid value with a validation error and never derive it, so the default lives in one layer and every stored agent has one.
   - Admin API 4.2.0 adds `consent_granularity`, optional on agent writes and required on agent responses. `agents.agent.created` and `.updated` carry it, and `.updated` also carries `previous_observed_consent_granularity`.
   - The Consent Granularity selects the screen only. It never changes how a grant is stored, what it means, token exchange or policy input. Both screens rebuild any stored grant: the capability screen from `capability_selections`, the per-service screen from `granted_permission_sets`.
   - Switching an agent back to `services` is the operator's responsibility. The broker neither warns nor blocks. Stored grants keep working, but a user who approves again on the per-service screen can receive capabilities withheld on the capability screen, because that screen cannot show them.

8. **Schema changes.**
   - `user_grants.granted_permission_sets[]` JSONB elements gain the optional `intent` member. No table changes, and no existing element is rewritten.
   - Migration `059_user_grant_intent` drops the view `user_grant_included_services(grant_id, permission_set_id, service_id)`. Resolving intents in SQL would make the view a second implementation of decision 1 that could drift from `servicescope.ResolveGrant`. Its readers change instead:
     - The dependent agents of a third-party session (the session list count, the session and service session pages, on-demand refresh) come from the OAuth2 session service. It lists the user's grants, expired ones included, through `UserGrantRepository.ListIncludingExpiredByPrincipal`, and resolves them with `servicescope.NewResolvedGrantEntries` after one batched lookup each of agents, permission sets and capabilities. A user holds at most one grant per agent, so this costs four queries per request, independent of the number of sessions. Expired and invalid grants still count: the user can extend them or approve again, and they then rely on the session.
     - Service deletion refuses a service any capability is scoped to, in place of a service an active grant includes. A grant reaches a service only through a capability, and a capability an active grant holds cannot be deleted, so this protects every service a grant relies on. It matches the `ON DELETE RESTRICT` foreign key from `capability_service_scopes`.
   - `059` down refuses with a count-only `RAISE EXCEPTION` while any entry holds an intent, because explicit IDs cannot represent it without widening or shrinking the grant. Otherwise it restores the `057` view.
   - Migration `060_agent_consent_granularity` adds `agents.consent_granularity TEXT NOT NULL` with `CHECK (consent_granularity IN ('services', 'capabilities'))` and no default, after backfilling existing rows with the derivation rule of decision 7. Its down migration drops the column.
   - Both migrations are atomic (Constitution IX) and list explicit columns.

9. **Consent-screen claims.** The screen's labels, including "Read-only mode", describe which capabilities the grant holds. They claim no more than `20261127-190555-capability-model` § 10 states: tool-level enforcement exists only in ExtProc policy under its three deployment controls, and `read_only` is the operator's classification, which the broker never verifies against scopes. Read-only mode withholds optional capabilities that are not `read_only`; mandatory capabilities that write stay granted, and the screen names them ("Keeps write access").

### Invariants

- A mandatory service requirement is covered by an Offered Capability of a mandatory set. Consent lets the user switch an optional set off, while the authorization consent check requires a usable session for every mandatory requirement. Without this rule a user could save a delegation that leaves out the only set using the service, and authorization would then send the user back to a consent page that offers no login for it. Within a mandatory set, a selection must already keep a capability for each mandatory service the set can supply, so the login always shows.

- An entry holds exactly one form: a known `Intent` with no `GrantedCapabilityIDs`, or no intent with at least one unique ID. `UserGrant.Validate`, `ValidateForCreate` and `Copy` enforce and preserve it.
- Intents resolve at read time for every reader. A resolved intent entry lies inside the agent's Effective Capabilities by construction, so it can never be undeclared or stale while its set is declared.
- Read-only Intent never resolves to a write capability.
- An entry that lacks a mandatory capability invalidates the whole grant (decision 4).
- No migration converts explicit entries.
- Only the capability form produces an intent.
- The Consent Granularity never changes grant meaning.
- One domain read path resolves stored entries: `servicescope.ResolveGrant` loads the sets and definitions and returns a `servicescope.ResolvedGrantEntries`. Coverage (`servicescope.Cover`) and evaluation (`servicescope.Evaluate`) accept only a `ResolvedGrantEntries`, so no reader applies them to unresolved stored entries. Token exchange (and through it the permit), the consent check, the consent read models, `servicescope.Evaluator` (and through it the refresh-scope check) all use it, each once per request. `consent.Service.VerifyAgentAccess` returns the stored grant: its OAuth2 storage callers need only its identity and validity, and its other callers resolve the entries themselves. No resolved copy is ever written back: every grant write reads the stored grant from the repository.
- No SQL form of the rule exists. Migration `059` drops `user_grant_included_services`, so derived included services have no second implementation to keep aligned. Session dependency counts resolve in the OAuth2 session service, and the service-deletion guard checks capability references, which needs no grant resolution.

## Consequences

- Users can withhold individual capabilities, and Read-only mode does so in one action. Gateway policy denies the withheld capabilities' tools under the § 10 controls of `20261127-190555-capability-model`.
- A Full Intent grant can gain write capabilities without the user acting, and an intent grant can gain services the user never connected. The operator's audit records attribute every such widening. A Read-only Intent grant gains only read-only capabilities.
- An operator who makes a capability mandatory sends users with explicit grants back to consent, and users with Read-only Intent grants when the capability writes. Every service of the grant is blocked until they approve again.
- A Full Intent grant widened to a service the user never connected keeps working for token exchange, but OAuth2 authorize and local impersonation require the user to connect the service first.
- Agents upgraded from the capability model derive `services`, because migration `057` adds no capability lists. Nothing changes for their users until an operator lists capabilities or sets the granularity.
- Downgrading below `059` requires revoking the grants that hold an intent, or having their users approve again with a fixed selection, before the down migration runs. The upgrade notes state this remediation.
- Clients of End-User API 2.3.0 and Admin API 4.0.0 keep working unchanged.
- No span, span attribute or metric is added.

## Alternatives considered

- **Resolve Full to every capability the set offers**, as `20261127-190555-capability-model` § 4 sketched. Rejected: an agent entry with a capability list would receive capabilities the consent screen never showed.
- **Resolve Full without the service-requirement filter.** Rejected: an agent with service requirements would receive capabilities that Full never showed.
- **Store Full Intent and a resolved snapshot.** Rejected: the snapshot contradicts the intent once the agent changes, and readers would disagree on which wins.
- **Convert or drop Full Intent on down migration.** Rejected: either silently changes a grant.
- **Store a Read-only approval equal to Full as Full Intent.** Rejected: a write capability added later would reach a user who chose Read-only mode.
- **Store every Read-only approval in explicit form.** Rejected: a Read-only approval would not follow read-only capabilities the operator adds, unlike a Full approval.
- **A separate `read_only` boolean beside `full`.** Rejected: two members would allow contradictory entries, and each later intent would add another.
- **Block only the set that lacks a mandatory capability.** Rejected: the three readers would need a per-service check order, and a partly valid delegation is harder to explain than one that needs approving again.
- **Skip the sessions of services added only by widening in the consent check.** Rejected for now: authorize and impersonation would hand out tokens for a grant whose services the user cannot use; connecting the service first is explicit.
- **Keep the view and resolve intents in SQL, checked by a Go/SQL parity test.** Rejected: every change to decision 1 would need a Go change, a view-replacing migration and a parity-test update. The service-deletion guard needs no grant resolution and stays atomic with the deletion by checking capability references. The dependent-agent counts resolve in Go with four queries per request.
- **Derive a missing Consent Granularity in the repositories as well.** Rejected: the domain default would live in two layers, and the storage adapters would depend on the agents service package.
- **A new denial code for a missing mandatory capability.** Rejected: it extends the AuthZEN denial enum and the ExtProc mapping without a user-visible need.
- **End-User API 3.0.0 without the included-service form.** Rejected: it breaks existing clients and the per-service screen with no security gain.
- **Allow mixing request forms per set.** Rejected: two validators would shape one stored grant, and no client needs it.
- **A summary mode on `/agents/:agentId`.** Rejected: every consent entry point would need an exception to reach the form.
- **Derive the Consent Granularity on every read, or keep it on replace when omitted, or store it per grant, or configure it globally.** Rejected: an operator could not opt in an agent without restating every capability; replace semantics would differ from other optional members; the grant meaning is identical for both granularities; a global switch cannot roll out per agent.

# Capability Model for Permission Sets and Capability-Based Policy Input

**Status**: Accepted (approved by the stakeholder on 2026-12-03, decision D7)
**Date**: 2026-11-27
**Feature**: `20261127-140720-capability-model` (issue #579, part 1 of #285)
**Supersedes in part**: `048-authzen-delegation-pip` §§ 4–5, only these points: the Grant Context gains the required member `granted_capabilities`, so ExtProc treats a permit without it as malformed and fails closed with the §4 resolution error (503); and enabled-mode `input.context` receives six permit members instead of five, `granted_capabilities` being the sixth. The §4 ordering and precedence, the other §5 members, disabled mode and every other decision of `048-authzen-delegation-pip` stay in force.
**Builds on**: ADR `20261106-141214-virtual-service-scopes` and revisions `20261107-143056-virtual-service-scopes-revision-1`, `20261122-103452-virtual-service-scopes-revision-2` (keeps every decision; changes how a set's per-service contribution is computed)

## Context

Permission sets bundle OAuth2 scopes per service. A user grant records, for each set, which of the set's services the user included. Policy can therefore distinguish services but not what an agent does with a service. An operator cannot express "may read calendar events but not create them" in a grant, and ExtProc policy cannot tell which tool a grant covers.

Issue #285 asks for read-only mode and capability-level choice on the consent screen. Both need a unit that is finer than a service, that the operator names, and that policy can match. Feature 1 (#579) adds that unit without any user-visible change. Feature 2 (#580) adds the consent changes.

ADR `048-authzen-delegation-pip` makes the AuthZEN permit the source of enabled-mode policy context and deprecates `TokenExchangeResponse.granted_permission_sets`. ADR `029-token-exchange-client-assertion-trust-anchor` is Proposed, so the broker cannot yet prove that a token-exchange caller is the gateway.

## Decision

1. **Capability and Capability Group.**
   - A capability group is an aggregate root that owns capabilities.
   - A capability has a required, globally unique canonical ID (canonical-ID format), a name, a description, a `read_only` flag, and at least one service scope `{service_id, scopes[]}`, each service at most once. Scopes are required for a service that defines scopes and may be empty only for a scope-less service, as for the former permission-set scopes.
   - Its canonical ID is the policy key and never replaces its UUID in storage or references. It is fixed at creation: a group update that changes it is rejected (`400`), because a rename would silently change what operator policies allow for existing grants.
   - The set of services a capability needs is fixed at creation. A group update that adds or removes a service of an existing capability is rejected (`400`); scopes within a service may change. Grants store capability IDs, so a mutable service set would silently extend existing grants to services their users never included.
   - `read_only` is the operator's classification. The broker stores it, never verifies it against the scopes, and does not act on it in this feature.
   - A capability group is the operator's catalogue unit with no runtime meaning. The permission set stays the unit that agents declare and users consent to.
2. **Composition.**
   - A permission set includes one or more capability entries `{capability_id, requirement_type}`, with no upper bound. These entries replace its service scopes.
   - An agent's permission-set entry may list a subset of the set's entries. It may tighten optional to mandatory but never relax mandatory to optional. A relaxing entry is rejected.
   - An agent entry without a list means every set entry.
   - A capability is mandatory for an agent when either entry says so.
3. **Referential protection.**
   - A capability that a set includes or an active grant references cannot be deleted (`409`).
   - A set update that would invalidate an agent entry, newly leave an agent's service requirement without a covering capability, or newly leave a mandatory set ungrantable for the agent, is rejected (`409`). An agent already in such a state, for example from before the upgrade, does not block set updates. The permission-set service evaluates this rule over the agents that declare the set; the PostgreSQL adapter then writes the set in a serializable transaction that re-checks that those agents are unchanged (ID and `updated_at`) and returns `409` otherwise, retrying serialization failures up to three times. Group updates and deletes re-check set and grant references the same way.
   - A set update may drop a capability that grants hold. Token exchange and permit resolution for those grants then fail closed with the existing missing-permission-set response and consent URL.
   - A granted capability that the agent entry no longer lists fails closed with the existing undeclared-set response.
   - Agent creates and updates, permission-set updates, group updates and deletes, and grant writes run under one capability-model write lock (port `CapabilityModelWriteLock`). The PostgreSQL adapter takes a transaction-scoped advisory lock, so the lock holds across replicas. Each check under the lock reads permission sets from storage, not from the resolver cache. Without it, two set updates could each leave an agent requirement covered by the other's capability and both commit, an agent write could pass against a set an update is changing, and a grant write could store a capability that a concurrent group update removes. A grant write checks the user's sessions, which can refresh provider tokens, before it takes the lock. Under the lock it repeats its capability checks. If the granted capabilities or their service scopes changed in between, it releases the lock and checks the sessions again, at most three times, so no provider call holds the lock.
   - The writes under the lock run on their own transactions, not on the transaction that holds the lock. Cancelling a request does not release the lock early. If PostgreSQL ends the holding session during the locked section (connection loss, administrative termination, or an idle-in-transaction timeout), the lock is released while those writes continue, and another replica can write concurrently. This decision accepts that gap. Issue #688 tracks binding the writes to the holding transaction.
4. **Grants.**
   - Each granted set entry stores explicit granted capability IDs. #580 may add a per-set marker meaning "every capability the set offers"; this decision stores no such marker.
   - The consent check before an authorization code or a local impersonation token requires consent again when a granted set lacks a capability that is now mandatory for the agent and whose services its service requirements allow. This happens when an operator makes a capability mandatory after consent for an agent entry without a list. It also applies to grants from before the upgrade that lack a service their set marks mandatory, which the previous version accepted; the upgrade runbook lists them. Token exchange keeps using the granted capabilities until the user consents again.
   - Until #580, the end-user grant request keeps its included-service shape. The broker stores every effective capability whose services are all included. It rejects the request when a mandatory capability needs an excluded service, or when an included service would yield no capability.
5. **Rule ownership.** The capability rules (effective capabilities, the capabilities an included-service request grants, the derived service view, derived included services and service-requirement coverage) are pure functions of the `capability` bounded context. Every consumer calls them, with definitions from one cached resolver (`capability.Resolver`, 60-second TTL). The resolver is injected into the permission-set, agent, consent and token-exchange services and into the `servicescope` evaluator and requested-service resolver; the pure `servicescope` coverage functions take the definitions as a parameter. SQL readers use one database view, `user_grant_included_services`, for derived included services.
6. **Token exchange and Virtual Service Scopes.** A service's scopes are the union of the granted capabilities' scopes for that service, capped by the agent's service-requirement ceiling as today. `servicescope` stays the only owner of coverage, so the same per-service union decides Virtual Service Scope coverage and usability at authorization, consent, refresh, local issuance and token exchange. A set covers a service through the capabilities that need it.
7. **Policy input.**
   - The AuthZEN permit gains the required member `context.granted_capabilities`: one `{id, canonical_id}` reference per granted capability, de-duplicated and sorted by `canonical_id`, in the reference shape of the permit's `agent` and `permission_sets` entries.
   - Enabled-mode ExtProc copies it to `input.context.granted_capabilities`.
   - The token-exchange response does not change.
   - Disabled-mode input stays unchanged byte for byte and carries no capability list.
   - Every existing ADR `048-authzen-delegation-pip` member keeps its meaning.
   - An ExtProc that receives a permit without the member fails closed. The broker is upgraded first.
8. **Migration.**
   - Three atomic migrations run in order. `055_capability_catalogue` creates the capability tables. `056_permission_set_capabilities` converts each permission set into a group of the same name, with one capability per former service scope. Each capability keeps its scopes and requirement type and gets `read_only: false`. `057_user_grant_capabilities` rewrites each grant's included services to the capabilities of its set whose services it includes, so no grant is broadened.
   - Each migration is atomic on its own. Migration `054` is not used: Feature 055 withdrew it before merge, and some development databases may have applied it.
   - Canonical IDs are `<set key>-<service key>`, with a deterministic `cap-<md5>` fallback. When that fallback is already taken, the capability's own generated UUID, without hyphens, follows `cap-`.
   - Migrations `056` and `057` abort, changing nothing, when a grant includes a service that its permission set no longer defines; operators revoke such grants before upgrading. `056` checks before converting any permission set, so the upgrade stops at `055`.
   - The down migration refuses data whose rollback would change what a grant allows.
9. **APIs.**
   - Admin API `4.0.0` adds `/api/capability-groups`, replaces permission-set `service_scopes` with `capabilities[]` (a request without `capabilities[]` returns `400`; responses keep `service_scopes` as a deprecated, read-only field derived from the capabilities, which writes ignore) and adds agent-entry `capabilities[]`. Permission sets keep their Object Metadata unchanged (ADR `20261127-130441-object-labels-annotations`); capability groups carry none.
   - A capability reference on a write accepts a UUID or a capability canonical ID. Permission-set responses always carry each capability's canonical ID; `Prefer: reference-id=canonical` also renders `capability_id` and nested service references canonically.
   - End-user API `2.3.0` adds the permit member.
10. **Enforcement boundary.**
   - Capabilities narrow OAuth2 scopes in the broker. Tool-level enforcement happens only in ExtProc policy.
   - Deployments that rely on capabilities MUST meet three controls:
     - enable `grant_context.enabled` and `authorization.enabled` with a deny-by-default policy;
     - register only the gateway's ExtProc client as the privileged token-exchange client;
     - keep agents away from the broker token endpoint and from upstream provider APIs by network policy.
   - The broker cannot verify these controls until an accepted successor to ADR `029-token-exchange-client-assertion-trust-anchor` exists.

## Consequences

- Observability follows the existing patterns: each new repository method has a storage span, capability-group changes emit `capability.capability_group.*` audit events, permission-set and grant events carry capability entries and granted capability IDs, and the AuthZEN evaluation log names the first stale or undeclared capability by UUID (`capability_id`). No metric, span attribute or non-storage span is added.

- Operators can write Rego that maps each MCP tool to one capability and test it before users can narrow.
- Once migration `056` commits, broker pods of the previous version fail closed on permission-set reads, because it drops `permission_set_service_scopes`; once `057` commits, they also fail closed on grant reads. This lasts until the rollout replaces them. The upgrade guide says how to avoid that window. A compatibility path for old pods is not provided, because they would keep writing the replaced service-based shape.
- Admin consumers must migrate to Admin API 4.0.0. Migrated permission sets keep working without changes, but their generated capabilities are named after services, not behaviors, until operators remodel them.
- Capability-based policy needs grant-context mode, and therefore an extra broker call per permit cache miss (ADR `048-authzen-delegation-pip` freshness of 60 seconds or less).
- A grant can become unusable when an operator drops a granted capability from a set. The user is sent to the consent page, as for a deleted set.
- #580 can add capability selection and a set-wide marker without another change to policy input.
- Operators who need a capability on a different set of services create a new capability and move set entries to it.

## Alternatives considered

- **Inclusion mask or re-consent for legacy grants.** These were rejected in clarification. A mask keeps a second scope model alive, and re-consent interrupts every user.
- **Canonical ID strings instead of references.** Rejected in document review: it deviates from the `{id, canonical_id}` shape that the permit's other references use.
- **Capability list in the token-exchange response.** Rejected: it extends a deprecated field's response and duplicates the ADR `048-authzen-delegation-pip` source.
- **Optional permit member.** Rejected: a version mismatch would silently drop all capabilities.
- **New denial codes for stale capabilities.** Rejected: they change the AuthZEN denial enum without a user-visible need.
- **Mutable capability services guarded only by active grants.** Rejected: a capability reused by an expired or later grant would still widen, and agent coverage would need a second check on group updates.
- **Consented services stored next to capability IDs.** Rejected: it keeps the second scope model that capability IDs replace.
- **Unguarded down migration.** Rejected: merging capabilities back into services would broaden narrowed grants.

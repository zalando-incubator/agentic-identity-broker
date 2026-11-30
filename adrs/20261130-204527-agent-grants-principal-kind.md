# Agent Grants and Principal Kind

**Status**: Accepted
**Date**: 2026-11-30

## Context

Issue #478 designs agents acting on their own behalf in seven steps. Step 1, issue #471, added service accounts ([20261125-154231-service-accounts-stored-jwt.md](20261125-154231-service-accounts-stored-jwt.md)). Step 2, issue #472, adds the **agent grant**: an administrator's delegation of permission sets to an agent for its own use, with each covered service bound explicitly to one of that service's service accounts. No agent obtains a token with it yet; the machine branch of token exchange and of the delegation check comes with #473.

#472 requires the agent grant to be stored as a `UserGrant` whose principal is the agent's UUID, so that the shared grant model, effective-scope resolution and the gateway's permission-set input read it unchanged. The same records hold every person's consents, and every human path reads them by principal text. A person whose principal text equals an agent's UUID would therefore see, or be decided by, the agent's grant unless the records say whose they are.

The specification is [specs/20261127-144837-agent-grants/spec.md](../specs/20261127-144837-agent-grants/spec.md); its research records the alternatives. This decision changes the identity of every grant and session record, adds a repository port and two tables, and changes the binding-checker port that `20261125-154231-service-accounts-stored-jwt` introduced.

## Decision

1. **An agent grant is a `UserGrant` of principal kind `agent`.** It is one `user_grants` row with `principal_kind = 'agent'` and `principal` equal to the agent's UUID, so at most one exists per agent. The aggregate `storage.AgentGrant` owns the agent-only rules, a `version` and the service-account bindings; `UserGrant` gains only the `PrincipalKind` field. The domain service `consent.AgentGrantService` lives in the consent bounded context and reuses its structure rules; no new `domain/X/` package is created. The broker adds the agent's mandatory permission sets itself and resolves coverage when the grant is written (copy on write).

2. **Principal kind is part of grant and session identity.** `user_grants` and `user_sessions` gain `principal_kind` (`human` or `agent`). Grants are unique per (principal kind, principal, agent) and sessions per (principal kind, principal, service). The kind is set by the writing operation and never inferred from the principal's text. Every record from before this decision is `human`.

3. **The existing grant and session ports are human-scoped.** Every method of `ports.UserGrantRepository`, `ports.UserSessionRepository` and `UserSessionRefreshRepository.WithLockedSession` reads, writes and deletes only `human` rows; `Create` and `CreateIfAbsent` write `human` and refuse any other kind. The adapters name the kind in every statement, so every current and future human caller, including `consent.CheckConsent` for `/oauth2/authorize` and OAuth2 user impersonation, cannot see an agent grant without a call-site change. These methods stay kind-agnostic on purpose because they serve cross-cutting guards, not human decisions: `UserGrantRepository.DeleteByAgent`, `UserGrantRepository.CountGrantsReferencingPermissionSet` and the permission-set delete-transaction count, the service-deletion active-grant guard, `UserSessionRepository.CountByService`, and the expiry and health readers.

4. **Agent rows have their own port.** `ports.AgentGrantRepository` (`Get`, `Save`, `Delete`, `ListAgentsBindingServiceAccount`) is the only way to read or write an agent-kind grant. `Save` and `Delete` take an optional expected version and write the grant row, its version and its binding set in one transaction. Missing references answer `not_found` wrapping `ErrAgentGrantReferenceMissing`; version mismatches answer `conflict` wrapping `ErrAgentGrantVersionMismatch`. Memory and PostgreSQL pass one shared contract (`adrs/004-storage-layer-architecture.md`).

5. **Bindings are stored beside the grant, enforced by the database.** `agent_grants (grant_id, version)` and `agent_grant_service_account_bindings (grant_id, service_id, service_account_id)` with `PRIMARY KEY (grant_id, service_id)` and the composite foreign key `(service_account_id, service_id) → service_accounts (id, service_id) ON DELETE RESTRICT`. The database refuses a binding to an account of another service and the deletion of a bound account, expired grants included. Bindings are removed with their grant, and so with their agent. The memory store runs account deletion inside a binding guard of the agent-grant store, taking the agent-grant lock before the service-account lock.

6. **One effective-scope definition.** `storage.EffectiveScopes` is the per-service union of the granted sets' scopes, limited by the agent's service requirements. The shared `tokenexchange.GrantResolver` and the write-time ceiling check both call it. The ceiling check compares byte strings and refuses a write whose effective scopes on a bound service exceed the account's ceiling. It is a convenience; the authoritative check runs per request in #473.

7. **The binding checker names the binding agents.** `thirdparty.ServiceAccountBindingChecker` returns `BindingAgents(ctx, accountID) ([]id.AgentID, error)` instead of `IsBound`. A refused service-account delete keeps the `409`, `error` and `message` of `20261125-154231-service-accounts-stored-jwt` decision 8 and adds `bound_by_agents`, the sorted agent UUIDs. This is the replacement that decision foresaw, not a deviation from it.

8. **Migration `053`.** `053_agent_grants_principal_kind` is one atomic pair without `-- migrate:no-transaction`. Rolling it back deletes every agent-kind grant row first, because the restored `UNIQUE (principal, agent_id)` could otherwise collide with a human grant whose principal text equals the agent's UUID. **Rolling back erases every agent grant and its bindings.**

9. **Admin API `3.1.0`.** `GET`, `PUT` and `DELETE /api/agents/{agent-id}/self-grant` on the admin server only, with a strong ETag of the stored version and an optional `If-Match`. The change is additive and ships in the unreleased Admin API `3.1.0` on `release/v0.2`, as the Service Account metadata of `20261127-130441-object-labels-annotations` did. The admin member `granted_permission_sets` follows the consent API's name; it is unrelated to the `TokenExchangeResponse.granted_permission_sets` member that `048-authzen-delegation-pip` deprecates.

## Consequences

- Administrators have one auditable record per agent of what it may do for itself and which account it uses on each service; no agent can use it until #473.
- No human path can read or be decided by an agent grant, also for a person whose principal text equals an agent's UUID. Human-path queries gain one equality predicate on an indexed column.
- A service account bound by any agent grant, including an expired one, cannot be deleted until the grant is deleted or rewritten without it.
- Decision paths, including the rejection of agent-subject tokens under `045-agent-subject-impersonation` decision 6, decide exactly as before. The ADR superseding that decision belongs to #473.
- Rolling back migration `053` erases every agent grant.
- No accepted ADR is superseded. `adrs/004-storage-layer-architecture.md`, `adrs/013-strongly-typed-entity-ids.md` (no new typed ID; the grant keeps its `id.GrantID`), `20261125-154231-service-accounts-stored-jwt` and `045-agent-subject-impersonation` decision 6 are followed.

# Agent Self-Grants, Principal Kinds and Service-Account Links

**Status**: Accepted
**Date**: 2026-12-11
**Feature**: `specs/20261211-122920-agent-grants-account-links` (issue #472, step 2 of #478)
**Extends**: `20261127-190555-capability-model` (grant identity and the capability-model write lock) and `20261125-154231-service-accounts-stored-jwt` (binding check on account deletion).
**Supersedes in part**: `20261125-154231-service-accounts-stored-jwt` decision 8, only its last sentence: a service account is bound by an **agent link**, not by an agent grant, and PostgreSQL enforces the binding with a `RESTRICT` foreign key in addition to the domain check. Every other decision of that ADR stays in force.

## Context

Issue #478 lets an agent act on its own behalf with a service account. Step 1 (#471, ADR `20261125-154231-service-accounts-stored-jwt`) stores service accounts. This step (#472) records **what** an administrator delegates to an agent for itself, and **which** account the agent uses at each service. Step 3 (#473) later resolves both at request time and supersedes decision 6 of ADR `045-agent-subject-impersonation`.

The broker stores delegation in `user_grants` and third-party sessions in `user_sessions`, both keyed by a `principal` string. An agent acting as itself is identified by its UUID. A human principal string can equal an agent UUID by accident or by design, so keying a second kind of owner by the same string would let one identity read, overwrite or revoke the other's grants and sessions. ADR `20261127-190555-capability-model` stores explicit capability IDs per granted set, which an agent grant must also use (FR-017).

## Decision

1. **Principal kind.** `user_grants` and `user_sessions` gain a required `principal_kind` column, `human` or `agent`. It is part of every uniqueness constraint and index that contains the principal: one grant per `(principal_kind, principal, agent_id)` and one session per `(principal_kind, principal, service_id)`. The migration classifies every existing row as `human` and then drops the column default, so every insert states its kind. The broker never infers a kind from the principal's text.

2. **Kind by repository contract.** Every existing grant and session repository method serves human-kind rows only and filters on `principal_kind = 'human'` in SQL. These are the methods that the human consent, session, token-exchange, AuthZEN, impersonation, refresh, sweep and session-health paths use. Agent-kind grants are read and written only through a new `ports.AgentGrantRepository`. This feature adds no agent-kind session operation; #473 adds one. Deletion protection counts every kind: the service-session count that blocks service deletion, and the grant counts that block permission-set and capability deletion. The refresh coalescing key and the locked-refresh lookup include the kind.

3. **Agent self-grant.** An administrator manages one self-grant per agent at `/api/agents/{agent-id}/self-grant` on the admin server (`PUT`, `GET`, `DELETE`). The self-grant is a `user_grants` row with `principal_kind = 'agent'` and `principal` equal to the agent UUID's text. A `CHECK` constraint enforces this equality, and the caller cannot choose the principal or the kind. The self-grant never appears in end-user grant listings, consent results or the domain-event ledger as an owner-visible event. Deleting it does not revoke OAuth2 refresh tokens, tool approvals or sessions, because those are human state. A human with the same principal text owns them.

4. **Explicit selection.** A self-grant write is a full replacement. The broker adds every mandatory permission set of the agent and every mandatory effective capability of each granted set (`capability.Effective`). Mandatory selections that the request repeats have no further effect. Optional sets stay ungranted unless selected. Every resulting set must hold at least one capability. Otherwise the write fails and names the set, and the broker never selects an optional capability by itself (FR-006). The stored entries are explicit capability IDs, in the agent's declaration order and the set's capability order. Later changes to sets, capabilities or agent declarations never add an ID to a stored grant.

5. **Account links on the agent.** The agent definition owns a map from service UUID to service-account UUID, at most one account per service. Agent create, update and External ID reconciliation write the map, and agent reads return it. The table `agent_service_account_links` stores it. Its composite foreign key `(service_account_id, service_id) → service_accounts(id, service_id)` is `ON DELETE RESTRICT`, so a link always names an account of the same service. Account deletion fails while an agent links the account, even under concurrent writes. The links cascade with their agent. The broker never selects an account by itself, never falls back to a service's only account and never links by the renamable canonical name. The null binding checker of ADR `20261125-154231-service-accounts-stored-jwt` decision 8 is replaced with a link checker, and the foreign-key violation maps to the same `409`.

6. **Write-time checks are advisory.** Each self-grant write requires a link for every service that a mandatory granted capability needs. For every linked service, the union of the granted capabilities' scopes must be contained in the account's ceiling under the grammar of the account's kind. All current kinds (`jwt_bearer`) use literal set containment. The checks run under the capability-model write lock of ADR `20261127-190555-capability-model` §3, against permission sets and agents read from storage. Ceiling updates do not take the lock: a ceiling change that commits during a grant write gives the same state as the same change committed after the write, and FR-015 permits that state. Agent changes, link changes and removals, ceiling reductions and capability-scope changes are never refused because they make a stored self-grant stale or exceed a ceiling. These checks are convenience feedback, not authorization. #473 must re-check declarations, links, ceilings and expiry at request time.

7. **Concurrency.** `user_grants` gains a `version` column that starts at 1 and increments with every committed change to the row, for both kinds. The self-grant's strong ETag is `"<version>"`. `If-Match` is optional on replacement and deletion. A stale value answers `412` and changes nothing. Without `If-Match`, the last writer wins. A replacement that yields the stored selection and expiry writes nothing and keeps the version.

8. **Migrations.** `058_principal_kind`, `059_user_grant_version` and `060_agent_service_account_links` are atomic up/down pairs. The down migration of `058` raises an exception and changes nothing while any agent-kind grant or session exists, because dropping the kind would turn an agent's delegation into a human's. `059` and `060` drop their column and table. Dropping links removes no access, because no runtime path uses links before #473.

9. **Audit.** Self-grant writes emit `consent.agent_grant.created`, `consent.agent_grant.updated` and `consent.agent_grant.revoked` after commit. They carry `agent_id`, `grant_id`, the granted capability IDs and the expiry. They carry no `principal` attribute, so the ledger never attributes them to the human with the same principal text. They are operational audit records, not typed domain events. Agent audit records gain `service_account_links` and `previous_observed_service_account_links` with UUIDs only. No record contains a credential.

10. **Admin API 4.1.0.** The changes are additive: the self-grant resource, `service_account_links` on agent representations and requests, and the revised `409` reason on account deletion. The end-user API does not change.

## Consequences

- Administrators can delegate capabilities to an agent and choose its accounts without a human identity. No agent can use either until #473.
- Human state stays separate from agent state even with identical principal text. Every human-facing query states its kind, and a new query that omits the kind fails review.
- Agent PUT and reconciliation are full replacements. A client that omits `service_account_links` clears the agent's links, as for other optional members. A registry sync that does not yet know the member must add it before administrators set links that the sync should keep.
- Rebuilding the grant and session unique indexes takes an `ACCESS EXCLUSIVE` lock for the length of the index build during migration `058`.
- A stored self-grant can become stale or exceed a lowered ceiling. Reads show the saved selection, and a rewrite re-checks it.
- ADR `045-agent-subject-impersonation` decision 6 stays in force: third-party exchange still rejects detected agent subjects. #473 owns its superseding ADR.

## Alternatives considered

- **Infer the kind from a UUID-shaped principal.** Rejected: a human principal can be any string. Inference would reclassify existing human state (FR-016).
- **A separate `agent_grants` table.** Rejected: the spec requires the shared grant record and representation, so that #473 reuses grant resolution (FR-002, FR-017). A second store would duplicate the capability-model invariants.
- **Account links on the grant.** Rejected by the 2026-12-11 issue revision: links are part of the agent definition, so revoking a grant does not change routing, and account deletion stays protected without a grant.
- **JSONB links on `agents`.** Rejected: JSONB cannot carry the composite `RESTRICT` foreign key that keeps account deletion safe under concurrency.
- **A kind parameter on every existing repository method.** Rejected for this step: it changes dozens of human call sites without a second caller. Human-only method contracts with SQL filters keep the kind explicit, and #473 adds agent-kind methods where it needs them.
- **Taking the write lock on service-account updates.** Rejected as unnecessary (decision 6). The lock would couple the service-account workflow to the capability model without changing a reachable outcome.

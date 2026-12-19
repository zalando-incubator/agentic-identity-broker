# Token Exchange for Agent-Subject Tokens

**Status**: Accepted
**Date**: 2026-12-18
**Feature**: `specs/20261218-123735-agent-token-exchange` (issue #473, step 3 of #478)
**Extends**: `20261211-130600-agent-self-grants-and-service-account-links` (request-time use of agent grants, account links and agent-kind sessions; principal-state inventory), `20261125-154231-service-accounts-stored-jwt` (hand-out of the stored JWT), `048-authzen-delegation-pip` (delegation check and permit for agent subjects), `038-proactive-token-refresh` (session sweep), `036-extproc-approval-cache-and-gate` (an agent-subject request has no principal, so the gate denies).
**Supersedes in part**:

- `045-agent-subject-impersonation` decision 6, for RFC 8693 third-party exchange and for the delegation check: a detected agent-subject token is no longer rejected; it enters the agent-subject branch. Detection itself, decision 6a and every other decision of that ADR stay in force. The non-goal "third-party service identities for agents" is withdrawn.
- `048-authzen-delegation-pip` § 1 and § 6, only for agent subjects: a denial carries no `reason_user.consent_url`, a verified agent-subject token is answered with a decision instead of `400`, and the audit identity is the agent ID, not a principal. § 4 changes for agent subjects: a permit has no `subject`. § 5 gains the input member `subject_category`. § 10 is applied to agent subjects with the Grant Revision, as `20261211-130600-agent-self-grants-and-service-account-links` decision 7 already decided.
- `033-request-security-context-propagation` § 3, only for agent subjects: the request security context is finalized with the anonymous actor and the calling peer, not with the subject claim.

Human behaviour and every human wire contract are unchanged, except for the added member `subject_category: human`.

## Context

Steps 1 and 2 of #478 store service accounts, agent grants and account links, and no runtime path uses them. ADR `045-agent-subject-impersonation` decision 6 rejects every agent-subject token at third-party exchange, so that an agent can never reach a human's credentials through an identifier collision. This step gives an agent access to a third-party service as itself, with the service account an administrator linked, and must keep that collision protection.

Step 2 lets administrators tighten configuration under a saved grant: a declaration, a link or a ceiling can change without the grant. Its write-time checks are advisory by decision. The authoritative check therefore has to run on every request.

## Decision

1. **One branch in the shared resolution.** `tokenexchange.GrantResolver` classifies the subject with the unchanged detector `token_exchange.claim_extraction.agent_subject_expression`. A detected agent subject takes the agent-subject branch; any other subject takes the human path unchanged. Token exchange and the delegation check both call this resolver, so they decide by the same rules. A detection failure stays a terminal server error and is never "not an agent". A configured detector that does not match broker self tokens removes the agent-subject path for those tokens and leaves the operator responsible, as in ADR `045-agent-subject-impersonation`.

2. **The owner is the registered agent.** In the agent-subject branch the owner of all state is the agent loaded from the token's agent ID, with principal kind `agent`. The branch reads agent-kind grants and sessions only; the human path reads human-kind ones only. The subject claim's text is never an ownership key, also when it equals a human principal. The agent is chosen by `agent_id_expression`, the same configured CEL extraction that selects the agent for a human subject, not by comparing `sub` with the agent UUID. This is deliberate: a deployment's own workload tokens, matched by a detector the operator configures, identify their agent through whatever claim the issuer puts it in. Detection and agent extraction are therefore the operator's two trust statements about a validated token, and a token the detector matches receives the linked account's token of the agent that `agent_id_expression` names, as far as that agent's grant, link and ceiling allow. The broker adds no check of `sub` against the agent UUID. Broker self tokens satisfy `sub == agent_id ==` agent UUID anyway; an operator who widens the detector, or derives the agent from a claim such as `azp`, accepts that every token it matches speaks for the agent it names.

3. **Request-time checks, in this order.** (a) The agent grant exists and has not expired. (b) The grant is not stale: it names only permission sets the agent declares and only capabilities that are effective for the agent's entry, and it holds every currently mandatory set and every currently mandatory capability of a granted set. A stale grant is denied for every service. The broker never trims, fills or widens a saved selection. (c) The existing coverage rule `servicescope.Cover`, with the agent's scope cap, yields the effective scopes for the requested service. (d) The agent links an account for the requested service; no other account is used, including the service's only one. (e) The effective scopes are within the linked account's ceiling under the grammar of the account's kind; a kind without a grammar is denied. These checks run on every exchange and every delegation check, before any service-account session is considered. They are authoritative; the write-time checks of step 2 stay advisory.

4. **Denials never ask for consent.** An agent-subject denial is `access_denied` without `error_uri` and without `scope` on the exchange, and `decision: false` with `reason_admin.code` and without `reason_user` on the delegation check. The codes are `grant_missing`, `grant_expired`, `grant_stale`, the existing coverage codes, `account_link_missing`, `account_ceiling_exceeded` and `account_kind_unsupported`. A denial is never retried as a human request.

5. **The delegation check stops after the ceiling.** It reads the linked account through a credential-free reader and never reads, decrypts or evaluates a credential, a credential summary or a status. An account whose stored JWT has expired is permitted by the check and refused by the exchange. This is the one documented difference between the two.

6. **Exchange.** After decision 3 the exchange reads the full account once and repeats the ceiling check on that snapshot. An account that is not `ready` is denied (`account_not_ready`). The exchange then uses the service-account session of (agent, service) when it came from the same account at the same account version, was obtained for the same effective scopes and has not expired. Otherwise it obtains a token from the Token Source of the account's kind and replaces the session. An expired stored JWT is never returned, from the account or from a session.

7. **Token Source.** A source receives the account and the effective scopes and returns the access token, its type, its expiry when known and the scopes the token carries. Sources are registered by account kind. The stored-JWT source for `jwt_bearer` decrypts the credential with the encryption port under the owning service's context and returns the JWT unchanged, with the expiry stored for the account and the ceiling as the scopes carried. It verifies nothing, signs nothing, calls nothing and cannot narrow. When the scopes carried exceed the effective scopes, the exchange succeeds and its audit record lists the excess.

8. **Service-account session.** A service-account session is a `user_sessions` row of kind `agent` in the ownership shape of step 2, encrypted under the service's context. Migration `062` adds `service_account_id`, `service_account_version` and `requested_scopes`, required on agent rows and forbidden on human rows, forbids a refresh token on an agent row, and ties the row to its account with a composite foreign key that cascades. Its down direction deletes service-account sessions and never changes a row's kind. A service-account session is a cache: it never grants access, and deleting one loses nothing. Replacement is serialized per (kind, agent, service) in process and with a transaction-scoped advisory lock.

9. **Refresh and sweep.** Background refresh and the sweep's refresh pass select human sessions only. The operator's session sweep additionally removes a service-account session when its agent has no agent grant, the grant has expired, or the agent no longer links the account the session came from. A stale grant removes nothing. A service-account session is never renewed in this step; renewal waits for an account kind that can mint (#474). A service-account session is never refreshed with a provider refresh token. Deleting an agent grant changes no session by itself.

10. **Wire contract.** `subject_category` (`human`, `agent`) is added to the permit, to the denial of the delegation check and to the third-party exchange response. `subject_category` states the outcome of agent-subject detection, not the impersonation classification. An agent permit carries no `subject`, the agent as `agent.id` and the grant version as `grant.version`. An agent-subject exchange carries the agent UUID as `agent_id`, `granted_permission_sets` as for a user, and neither `principal` nor `scope`. The agent UUID never travels in a principal member, so a consumer that does not know `subject_category` cannot read an agent as a human with the same text. The OAuth error body of every `access_denied` for an agent subject carries `subject_category: agent`, which lets the gateway tell it from other denials. This includes a denial by the privileged-client policy (`client_policy_denied`) after the subject was detected: the gateway answers it with `403 access_denied` and the broker's description, where the same denial for a human subject becomes the gateway's generic `500 token_exchange_failed`. The marker states whose request was refused, not which check refused it. End-User API `2.5.0`, Admin API `4.3.0` (`service_account_sessions_removed` on the sweep result).

11. **Gateway.** The gateway passes `subject_category` into `input.context` from the permit when grant context is enabled and from the exchange response when it is disabled; it never defaults or derives it, and on a header-only request with grant context disabled the member is absent. An agent-subject denial reaches the caller as `403 access_denied` with the broker's reason, without a consent link or challenge, in both modes. For an agent subject the reuse of an exchange result is bound to subject category, agent, effective scopes and the Grant Revision `(GrantID, Version)`. A policy outcome that requires approval is denied by the approval gate, because an agent-subject request has no principal (ADR `036-extproc-approval-cache-and-gate`); no agent-specific check is added.

12. **Principal-state inventory.** This ADR extends the inventory of `20261211-130600-agent-self-grants-and-service-account-links` decision 2:

    | Facility | Status for agents | Key or control |
    |---|---|---|
    | Agent grant read at request time | opened | `AgentGrantRepository.Get` by agent UUID |
    | `user_sessions` of kind `agent` | opened, with the first production writer | `ServiceAccountSessionRepository`, `ServiceAccountSessionSweepRepository`; coalescing key starts with `agent\|<agent>\|<service>` and holds the account, its version and the scopes; advisory lock includes the kind |
    | Permit and permit cache | opened | `subject_category`, agent as `agent.id`, no subject, Grant Revision |
    | Exchange result binding | opened | category, agent, scopes, Grant Revision; no principal |
    | Gateway token cache | unchanged | keyed by subject token and resource; no principal key |
    | Tool approvals: CRUD, rate limits, sync, gateway approval cache | human-only | approval endpoints reject agent-subject tokens; the gateway's gate denies for lack of a principal |
    | `refresh_token_sessions` | human-only | never read or written by the agent-subject branch or the sweep's service-account pass |
    | Authorization codes, sealed continuations, Virtual Service Scopes | human-only | a self token cannot request a service scope |
    | Owner-visible domain-event ledger | human-only | agent-subject records carry no principal key and are not typed domain events |
    | Request principal and profile context | human-only | never set from an agent UUID |

    The dependency allow-list test covers `oauth2session.ServiceAccountSessionService` and the agent-subject dependencies of the resolver. The reflection-backed isolation matrix covers every method of the new agent-kind session ports with a same-text human row.

13. **Audit.** Exchange and delegation-check records gain the subject category for every subject. For an agent subject they carry `agent_id`, the grant ID and version, the service-account ID once resolved and the denial reason; they carry no `principal`, and the `actor` of the request is anonymous. No record contains a credential or a credential fingerprint. `coding-standards/LOGGING.md` § 8 is amended accordingly in the same PR.

## Consequences

- An agent with a grant, a link and a ready stored-JWT account reaches a company-built MCP with the token its own issuer signed. The MCP sees which agent called only when each agent has its own account.
- The broker cannot narrow a stored JWT. An agent whose grant covers less than the ceiling receives the whole token; the audit record states the excess, and the gateway policy enforces the finer line.
- A rotation, a changed link or a lowered ceiling takes effect on the next exchange that reaches the broker. A gateway keeps an already exchanged token for the lifetime of its own cache (ADR `012-extproc-in-memory-token-cache`). With grant context enabled, a deleted or stale grant stops requests within the permit freshness of at most 60 seconds.
- A rotated stored JWT that states no expiry stays valid at the MCP until its issuer revokes it; the broker only stops handing it out.
- Migration `062` adds nullable columns, so the upgrade can roll. An older broker rejects agent subjects, and an older gateway with grant context enabled treats an agent permit and the new denial shape as invalid; both fail closed. An older gateway with grant context disabled forwards an agent's request as its policy allows, without `principal` and `subject_category` in the policy input, and denies any approval.
- A non-matching custom detector sends self tokens down the human path. The agent then needs a human grant under the same text to get anything, and never receives a service-account token. The operator keeps the responsibility stated in ADR `045-agent-subject-impersonation`.
- The rejected agent-subject request no longer shows the agent UUID as `actor`; operators find the agent under `agent_id`.

## Alternatives considered

- **A separate endpoint or grant type for agents.** Rejected: the gateway would need to know the category before it asks, and the two paths could decide differently.
- **Trim a stale grant to what is still valid.** Rejected by step 2: saved membership is an upper bound, and silent trimming hides a configuration error from the administrator.
- **Check the account's status in the delegation check.** Rejected: it would make the credential-free check depend on credential data. The exchange refuses in that case.
- **Refuse when the token carries more than the grant.** Deferred (strict mode is out of scope in #478): with stored JWTs it would refuse every agent whose account is shared or broader than its grant.
- **Use the credential fingerprint as the session's source revision.** Rejected: it exists for one format only and is a digest of a bearer credential.
- **Delete service-account sessions when the grant is deleted.** Rejected: step 2 decided that deleting a grant changes no session. Every exchange checks the grant first, so the session is unreachable, and the sweep removes it.
- **Map every broker `access_denied` without `error_uri` to `403` in the gateway.** Rejected: it would change the answer for human caller-policy denials.
- **Exchange before policy on header-only requests with grant context disabled.** Rejected by the maintainer on 2026-12-18: the ordering of ADR `028-opa-extproc-authorization` stays.

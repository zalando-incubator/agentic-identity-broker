# Research: Token exchange for agent-subject tokens

**Feature**: `specs/20261218-123735-agent-token-exchange` (issue #473, step 3 of #478)
**Date**: 2026-12-18

The Technical Context of [plan.md](plan.md) has no open NEEDS CLARIFICATION. Each entry below records one design choice with the code or decision it rests on. "Step 2" means ADR `20261211-130600-agent-self-grants-and-service-account-links`.

## R1 — Where the branch sits

- **Decision**: The branch is inside `tokenexchange.GrantResolver.Resolve`, directly after subject classification (today's steps 4–5). `CELEvaluator` gains `ResolveSubject`, which returns the category, the extracted principal and the agent ID, and fails on a detection error as today. `ResolveHumanSubject` stays and keeps rejecting agent subjects; approval authentication (`internal/adapters/http/middleware/approval_auth.go`) is its only remaining caller.
- **Rationale**: `Resolve` is the one function that token exchange (`TokenExchangeService.Exchange`) and the delegation check (`AccessEvaluationService.Evaluate`) both call (FR-004). Subject and caller validation, the caller policy, resource resolution, agent loading and the `ExpectedAgentID` anchor run before the branch and do not change. Keeping `ResolveHumanSubject` leaves ADR `045-agent-subject-impersonation` decision 6a untouched without a second code path (SR-006).
- **Alternatives considered**: A branch in the HTTP handler (rejected: port bypass and two decisions that can diverge). A separate resolver type for agents (rejected: the steps before the branch would be duplicated).

## R2 — Owner of agent state

- **Decision**: The owner in the agent-subject branch is the `storage.Agent` loaded from the token's agent ID (`ExtractAgentID`), with `id.PrincipalKindAgent`. The principal text extracted from `sub` is passed to the caller policy as today and is then dropped: it is never a lookup key and `ResolvedGrant.Principal` is empty for an agent.
- **Rationale**: FR-005 and Step 2 decision 1: a kind is never inferred from text. With an operator-replaced detector, `sub` can differ from the agent UUID; the registered agent is the only safe owner.
- **Alternatives considered**: Using `sub` as the owner (rejected: it would make a custom detector choose whose state is read).

## R3 — Reading the agent grant

- **Decision**: The resolver reads the grant through a one-method consumer interface `AgentGrantReader { Get(ctx, id.AgentID) }` that `ports.AgentGrantRepository` satisfies. The expiry check uses the resolver's clock. A missing grant is `grant_missing`, an expired one `grant_expired`. `consent.AgentGrantService` is not used.
- **Rationale**: `AgentGrantService` is the administrative lifecycle service with a closed dependency allow-list (Step 2 decision 2). The runtime path needs one read and must not gain that service's write lock or audit behaviour. A domain service that depends on a port is the normal hexagonal direction.
- **Alternatives considered**: `consent.Service.VerifyAgentAccess` with a kind parameter (rejected by Step 2 "Alternatives": human-only contracts keep their SQL filter).

## R4 — Staleness is one pure rule

- **Decision**: `capability/rules.go` gains `AgentGrantStale(agent, sets, definitions, entries) bool`. It is true when the grant names a set the agent does not declare, names a capability outside `EffectiveForAgent` of that entry, misses a declared mandatory set, or misses a mandatory effective capability of a granted set. A granted set or capability whose definition no longer exists also counts as stale. The resolver maps every stale case to the one detail `grant_stale`; it does not report the human details `grant_permission_set_undeclared` or `grant_permission_set_missing` for an agent.
- **Rationale**: FR-007 denies a stale grant as a whole and names one reason. Step 2 already keeps the selection rules in `capability/rules.go` and reuses `EffectiveForAgent`, so the request-time rule is the write-time rule read in the other direction. The human path today detects only the first two cases and never the "newly mandatory" ones; its behaviour stays as it is.
- **Definitions source**: the TTL-cached permission-set service and capability resolver that the human path uses. Step 2 keeps the cache for runtime readers. A declaration change therefore reaches the agent-subject branch within the same bound as it reaches a human exchange.
- **Alternatives considered**: Storage-backed definitions on every request (rejected: it adds lookups that the human path does not pay and that Step 2 reserves for locked writers).

## R5 — Coverage, link and ceiling

- **Decision**: After the staleness rule, the existing `resolveGrantCoverage` computes the effective scopes with `servicescope.Cover`; its denials keep their details (`grant_empty`, `grant_service_omitted`, `grant_service_requirement_excluded`, `grant_scope_intersection_empty`). The resolver then loads the agent's links with `ports.AgentServiceAccountLinkLoader` (one query, agent-subject branch only), requires a link for the requested service (`account_link_missing`), and reads that one account through `ports.ServiceAccountCeilingReader`, which selects no credential column. `model.ServiceAccount.CeilingContains` decides: an error is `account_kind_unsupported`, a non-empty result is `account_ceiling_exceeded`. `resolveGrantCoverage` builds two denials itself, `grant_permission_set_undeclared` and `grant_permission_set_missing`, each with a consent link. In the agent-subject branch both are reported as `grant_stale` without `error_uri`: they mean that the declaration changed between the staleness rule and the coverage step.
- **Rationale**: FR-008 to FR-010 and Step 2 decision 6: runtime uses `Cover` with the agent cap; the uncapped write-time view is not authorization. Agent reads do not load links (`agent_repository.go`), so a human exchange pays no extra query (SC-009). The ceiling reader makes SR-004 structural: the delegation check has no way to see a credential or an expiry. An account the reader does not return for an existing link means the link changed between the two reads; that is `account_link_missing`.
- **Scope-less service**: `CeilingContains(nil)` returns no missing scope, so the check passes vacuously, and the link requirement before it still applies (spec edge case).

## R6 — Denials carry no consent link

- **Decision**: Agent-subject denials are `access_denied` errors built without `WithErrorURI`. The resolver adds a Virtual Service Scope only to errors that have an `error_uri`, so no `scope` appears either. `AuthorizationRef` gains `SubjectCategory`; `AccessEvaluationService.classify` turns an agent-subject denial into `DecisionDeny` with an empty `ConsentURL`, and the handler omits `reason_user` when the URL is empty. The details that classify as agent-subject denials are a second closed set, separate from `consentDenialDetails`. The agent-subject branch returns no error that it did not build itself: an `access_denied` error from a shared helper is rebuilt with an agent-subject detail and without `error_uri`.
- **Rationale**: FR-011, FR-014. A separate set keeps the human rule "a denial always has a consent URL" checkable, and a human `grant_missing` still gets its link.

## R7 — Where the service-account token is obtained

- **Decision**: A new `oauth2session.ServiceAccountSessionService` owns the exchange-only steps of FR-015 and FR-016. `TokenExchangeService` calls it through a consumer interface and fails closed with a configuration error when it is not wired. The human `OAuth2SessionService` is not changed.
- **Rationale**: Service-account sessions are "the agent-kind form of the existing session record", and `oauth2session` is the session and token-vault context. A separate type keeps every human method human-only, as Step 2 decision 2 requires, and gives the dependency allow-list test one type to check (R16).
- **Alternatives considered**: Methods on `OAuth2SessionService` (rejected: that type holds provider, callback and refresh-token dependencies an agent path must not reach). A new `domain/serviceaccountsession` package (rejected: not an independent bounded context, Principle VI).

## R8 — Token Source

- **Decision**: `oauth2session.TokenSource` is the interface of FR-017:

  ```go
  type TokenSource interface {
      // Token obtains an access token for the account and the effective scopes.
      Token(ctx context.Context, account *model.ServiceAccount, scopes []string) (*ServiceAccountToken, error)
      // Renewable reports whether the source can obtain another token without an administrator.
      Renewable() bool
  }
  ```

  `ServiceAccountToken` holds the access token as a `model.Secret`, the token type, the expiry when known and the scopes the token carries. The builder registers sources by `model.ServiceAccountKind`. This feature registers `StoredJWTSource` for `jwt_bearer`.
- **Stored-JWT source**: decrypts `account.Credential` with `ports.EncryptionPort` under `NewServiceBranchKeySubject(account.ServiceID).EncryptionContext()`, decodes the credential document, requires format `signed_jwt` and use `access_token`, and returns the JWT unchanged with type `Bearer`, expiry `account.CredentialExpiresAt` and scopes `account.Scopes`. It parses no claim, calls nothing and is not renewable (FR-018, SR-003, SR-009). `CredentialExpiresAt` is the `exp` the JWT stated when it was stored, so no second parse is needed.
- **Rationale**: The interface lives in the domain because existing token acquisition (`oauth2session` refresh) is domain code that reaches providers through its own HTTP clients; #474–#476 follow that pattern. `Renewable` is the one fact proactive refresh needs (R11).
- **Alternatives considered**: An interface in `internal/ports` with adapter implementations (rejected for this step: the only implementation needs no infrastructure beyond the encryption port).

## R9 — Service-account session record and reuse

- **Decision**: A service-account session is a `user_sessions` row with `principal_kind = 'agent'` and the agent UUID as principal (Step 2 ownership shape). Migration `062` adds three nullable columns, set exactly on agent rows: `service_account_id`, `service_account_version` and `requested_scopes`. The existing `scope` column holds the scopes the token carries. A session is reusable when its account ID equals the linked account, its account version equals the account's current version, its requested scopes equal the effective scopes of the request as a set, and its token has not expired.
- **Credential revision = account version**: `service_accounts.version` increases on every committed change, so a rotation always changes it. A ceiling change or rename also changes it and causes one more read from the source; for a stored JWT that is the same token.
- **Rationale**: FR-016, FR-026, DB-002. The version exists for every kind, including later keyless accounts, and is already the account's concurrency token.
- **Alternatives considered**: The credential fingerprint (rejected: it is a digest of a bearer credential, exists only for `signed_jwt`, and FR-029 keeps it out of everything except service-account administration records). A separate `service_account_sessions` table (rejected: DB-001 and Step 2 fix the shared record).

## R10 — Coalescing and locking

- **Decision**: `ServiceAccountSessionService` coalesces in-process with `singleflight` under the key `agent|<agent UUID>|<service UUID>|<account UUID>|<account version>|<sorted effective scopes>`, built from the account snapshot and the effective scopes that this request checked, and replaces the session inside `ServiceAccountSessionRepository.WithLockedServiceAccountSession`. The adapter takes a transaction-scoped PostgreSQL advisory lock on a hash of kind, agent and service, re-reads the row and passes it to the callback; the callback returns the row to store or nothing when the re-read row is reusable.
- **Rationale**: FR-027. The human keys already start with `human|` (Step 2), so the two kinds cannot share a flight. The session row may not exist yet, so the row lock of `WithLockedSession` cannot serialize the first mint; `pg_advisory_xact_lock` is the mechanism the capability-model lock and the signing-key bootstrap already use. A request joins a flight only when it checked the same account, the same account version and the same scopes as the flight's leader. A request that saw another link or a rotated credential starts its own flight, so it never receives a token that its own checks did not cover (SR-005). The advisory lock stays on kind, agent and service, because there is one session row per agent and service.
- **Alternatives considered**: `INSERT … ON CONFLICT DO UPDATE` without a lock (rejected: two replicas would both call a minting source).

## R11 — Proactive refresh and sweep

- **Decision**: `ListExpiringSessions` keeps its human filter, so background refresh and the refresh pass of the sweep never see a service-account session. `SessionSweepService.Sweep` gains a service-account pass after the human pass. It pages through agent-kind sessions and, per session: removes it when the agent has no agent grant, the grant has expired, or the agent's link for the service is absent or names another account; otherwise leaves it alone unless its source is renewable and the token is due, in which case it asks `ServiceAccountSessionService` for a new token through the full agent-subject decision. Removal is a conditional delete on the session ID and `updated_at`, so a session that an exchange replaced meanwhile survives. A stale grant removes nothing.
- **Result**: `SweepResult` gains `ServiceAccountSessionsRemoved`. A dry run counts without deleting. Renewed service-account sessions count in the existing `Refreshed`, `Failed` and `TotalEvaluated`; no kind in this release is renewable, so those stay human-only in practice.
- **Rationale**: FR-028 and the clarification on "gone". Scenario 4.4 must be observable through a production API (`tests/AGENTS.md`), and no API lists service-account sessions, so the sweep summary carries the count (API-007).
- **Alternatives considered**: Deleting sessions when the grant is deleted (rejected: Step 2 decision 3). A periodic background removal (rejected: ADR `038-proactive-token-refresh` gives the sweep to the operator).

## R12 — Exchange-time re-check on the full account

- **Decision**: `ServiceAccountSessionService` reads the full account once with `ServiceAccountRepository.Get(serviceID, accountID)`. On that snapshot it repeats `CeilingContains`, derives `StatusAt(now)`, compares the version with the session and hands the account to the source. An account that is gone is `account_link_missing`; a status other than `ready` is `account_not_ready`.
- **Rationale**: The resolver's ceiling read and the hand-out would otherwise use two snapshots, and a ceiling lowered between them would be missed (SR-002, SR-005). The repeat is a slice comparison on data already loaded. The delegation check keeps stopping at the credential-free read (FR-012).

## R13 — Response members

- **Decision**: An agent-subject exchange answers with `access_token`, `token_type`, `issued_token_type`, `expires_in` when the expiry is known, `granted_permission_sets` built as for a user, `principal` and `agent_id` both set to the agent UUID, and `subject_category: agent`. It omits `scope`. A human exchange adds `subject_category: human` and nothing else.
- **Rationale**: FR-019 and Journey 1. For a human, `scope` states what the provider granted. For a stored JWT the broker knows only the ceiling an administrator declared and never verifies the token, so stating a scope would claim something the broker has not checked (SR-003).

## R14 — Subject category type

- **Decision**: `id.SubjectCategory` (`human`, `agent`) is added to `internal/domain/id` as a string value type, and `impersonation.SubjectCategory` becomes an alias of it.
- **Rationale**: `tokenexchange` and `impersonation` both need the type and must not import each other for it. ExtProc keeps plain strings, because it must not import `internal/domain/id` (LOGGING.md § 5 rule 10).

## R15 — Audit identity

- **Decision**: For an agent subject, exchange and delegation-check records carry `agent_id`, `subject_category` and, once resolved, `service_account_id`; they carry no `principal` key. The resolver finalizes the request security context with the anonymous actor and the calling peer, so the `actor` key that the context handler adds never holds the agent UUID. LOGGING.md § 8 is amended: an audit record of an agent-subject request identifies its subject by `agent_id` and `subject_category` instead of `principal`.
- **Rationale**: FR-029, SR-007, Step 2 decision 9. `principal`, `operator_principal` and `actor` are the reserved principal keys; any of them holding the agent UUID attributes the record to a human with the same text in principal-keyed sinks. Today the rejected agent-subject request does put the UUID under `actor`; the new ADR records this change to ADR `033-request-security-context-propagation` § 3 for agent subjects.
- **Alternatives considered**: Keep `actor` as the verified `sub` (rejected: it contradicts FR-029's "no principal-keyed attribute"). A new reserved key for agent actors (rejected: `agent_id` already exists).

## R16 — Isolation evidence

- **Decision**: Three executable checks extend Step 2's. (1) `principal_kind_test.go` reflects over the new agent-kind session ports and requires an executed case per method with a same-text human row. (2) A dependency allow-list test covers `ServiceAccountSessionService` and the resolver's agent-subject dependencies and forbids human revokers, refresh-token, authorization-code, approval and ledger dependencies. (3) Behaviour tests assert that a same-text human's grant, session, approvals and refresh-token sessions are unchanged by agent-subject requests and by the sweep.
- **Rationale**: FR-002, FR-005, SR-007 and the obligation in Step 2 decision 2 that #473 extends the inventory before it enables a facility for agents.

## R17 — Gateway: category, denials and binding

- **Category in policy input**: `authorization.ContextInput` gains `SubjectCategory` with `json:"subject_category,omitempty"`. Enabled mode copies it from the permit; disabled mode copies it from the exchange response, including from a cached exchange result. An absent value stays absent; a present value other than `human` or `agent` makes the permit or response invalid. The disabled header-only path sets nothing, because policy runs before the exchange there (FR-021).
- **Permit parsing**: `subject_category` is optional so that a new gateway still works with a broker before this feature. `grant.version` is required when the category is `agent`.
- **Denial from the check**: `parseDenial` accepts a denial without `reason_user` only when `subject_category` is `agent`. The gateway answers `403 access_denied` with `delegation denied: <code>`, no `error_uri` and no challenge. The allow-listed codes gain `grant_stale`, `account_link_missing`, `account_ceiling_exceeded` and `account_kind_unsupported`.
- **Denial from the exchange**: the broker's error body carries `subject_category: agent` on an agent-subject denial. The gateway maps a broker `access_denied` with that member and without `error_uri` to `403 access_denied` with the broker's description. Every other `access_denied` without `error_uri` keeps today's `500 token_exchange_failed`.
- **Rationale**: FR-022 and the maintainer answer of 2026-12-18. Without a discriminator the gateway could not tell an agent-subject denial from a caller-policy denial, and mapping both to `403` would change an existing answer for humans.
- **Alternatives considered**: Map every `access_denied` without `error_uri` to `403` (rejected: changes human-path behaviour). Recognise agent-subject denials by description text (rejected: descriptions are not a contract).
- **Binding**: `ExchangeResultBinding` gains `SubjectCategory`, `GrantID` and `GrantVersion`. For an agent permit the binding holds category, principal, agent, scopes, grant ID and version, and a zero `GrantUpdatedAt`. For a human permit the new members are zero and the comparison is today's. `matchesIdentity` also requires the exchange response's category to equal the permit's (FR-023).
- **Cooldown**: an agent-subject denial is a broker 4xx and takes the existing failure path of the exchanger; no new cache is added.

## R18 — Gateway approval gate

- **Decision**: When the policy outcome is `approval_required` and the request's subject category is `agent`, the gateway refuses with `403 access_denied` before it calls the approval gate.
- **Rationale**: FR-025. The gate's local approval cache is keyed by principal and agent and stays human-only (Step 2 decision 2). An agent whose UUID equals a human principal's text could otherwise match that human's permanent approval. The broker's approval endpoints still reject agent-subject tokens, which covers a request whose category is unknown.

## R19 — Diagnostics

- **Decision**: New failure details: `grant_stale`, `account_link_missing`, `account_ceiling_exceeded`, `account_kind_unsupported` (stage `grant_authorization`), `account_not_ready`, `account_repository_unavailable` and `account_decryption_failed` (stage `session_lookup`). New recovery targets: `agent_delegation` (grant, link, ceiling) and `service_account` (not ready), both with action `fix_configuration`. `subject_category_unsupported` stays for approval authentication only. The exchange kind stays `third_party`.
- **Rationale**: FR-014, FR-015. `docs/reference/token-exchange.md` lists every detail with its classification, and the gateway's diagnostics mirror the outcome.

## R20 — Versions and upgrade

- **End-User API**: `2.4.0` → `2.5.0`. Every change adds a member or an enumeration value, or changes the answer for agent-subject tokens, which received `400` or `403` before and no token. `reason_user` becoming optional affects only responses with `subject_category: agent` (API-006; approval item).
- **Admin API**: `4.2.0` → `4.3.0` for `service_account_sessions_removed`.
- **Upgrade**: Migration `062` adds nullable columns, so a kind-aware broker of the previous release keeps running on the new schema. A rolling upgrade is safe: an old broker still rejects agent subjects, and an old gateway treats a denial without a consent URL as an invalid response and fails closed (spec edge case). No drain is required.

## R21 — Configuration

- **Decision**: No key is added (CFG-001). The descriptions of `token_exchange.claim_extraction.agent_subject_expression` and of the gateway's `grant_context.enabled` change in `docs/configuration.md`, `examples/config/` and the gateway guide (CFG-002, CFG-003). The Helm chart is unchanged, because no parameter of a chart-managed workload changes.

## R22 — Names

- **Decision**: The branch for a detected agent subject is the **agent-subject** branch (path, denial, Agent-Subject Decision). The session that holds a token obtained from a service account is a **Service Account Session**; its ports are `ServiceAccountSessionRepository` and `ServiceAccountSessionSweepRepository`. Issues #473 and #478 say "machine" for both.
- **Rationale**: The glossary already has Agent-Subject Token and the detector is `agent_subject_expression`. The session is defined by where its token comes from.
- **Alternatives considered**: "Agent session" (rejected: `agent_session_id` in the gateway's policy input and the approval API already means the agent's conversation session). "Workload" (rejected: the spec uses it for the job that impersonates an agent). "Self session" (rejected: it does not say where the token comes from).

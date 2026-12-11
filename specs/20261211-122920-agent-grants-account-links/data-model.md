# Data Model: Agent Grants and Service-Account Links

**Feature**: `specs/20261211-122920-agent-grants-account-links` | **Date**: 2026-12-11 | **Spec**: [spec.md](spec.md) | **Research**: [research.md](research.md)

## Value objects

### `id.PrincipalKind` (new, `internal/domain/id/principal_kind.go`)

| Value | Meaning |
|---|---|
| `human` | A principal authenticated by the configured pre-authentication source. Every row that existed before migration `059` has this kind. |
| `agent` | An agent acting as itself. The principal is the agent UUID's canonical lowercase text. |

- `Validate()` rejects any other value, including the empty string. There is no zero-value default and no parsing from a principal string.
- A string-backed value type, not an entity ID. It is documented in `internal/domain/id/AGENTS.md` beside `Principal`.
- **Principal** is the `id.Principal` owner identifier, interpreted only with its Principal Kind for stored ownership; the HTTP request principal still identifies the authenticated human/operator. **Principal Kind** is a persisted owner namespace, not the impersonation **Subject Category** classifier (which does not infer a storage owner) or a **Service Account Kind** (which selects credential behavior).

### Kind-qualified principal

The pair `(PrincipalKind, Principal)` identifies the owner of a grant or session. It is not a separate Go type in this feature. Every repository method fixes the kind by contract (research R2), so the pair is never assembled from untrusted input.

### Account link

A pair `(service_id, service_account_id)` owned by an agent. It is a reference to the account, not a copy: the account's canonical name, ceiling and credential are read from the account.

### Strong grant version

An `int64` ≥ 1 stored in `user_grants.version`. The strong ETag is `"<grant UUID>:<version>"`. Internal value object `storage.GrantRevision` has `GrantID id.GrantID` (required, nonzero) and `Version int64` (≥ 1). The pair distinguishes incarnations after delete/recreate. A new row always receives a fresh GrantID.

**Proposed (D4/ADR1; review F4)**: `(GrantID, Version)` is the authoritative persisted grant revision for both kinds; `UpdatedAt` remains timestamp metadata, not an alternative revision. #473 must bind agent permits and exchange-result reuse to this pair, including the incarnation, rather than to `updated_at`; ADR1 explicitly supersedes `048-authzen-delegation-pip` §10 for agent-kind binding only. This feature changes no existing human AuthZEN/ExtProc wire or runtime binding; replacing those timestamp-based projections requires that later feature's approved contract/ADR. The main alternative is treating `updated_at` as the authoritative revision and accepting same-tick collisions; rejected because it cannot distinguish all committed changes.

Self-grant GET/PUT always encode saved UUID references and stored array order deterministically. Canonical preferences are ignored for this resource. A permission-set rename cannot change the bytes or ETag; neither current declaration order nor resolver output may affect rendering (A1; analysis I1). Effective selection equality compares permission-set UUID membership and each set's capability UUID membership independent of array order, plus expiry as an instant (nil equals nil only). After full current-input validation and precondition checking, equal membership/expiry retains the original saved arrays, response bytes, revision and timestamps, even after declaration or capability-entry reordering (U2).

## Entities

### UserGrant (changed, `internal/domain/storage/user_grant.go`)

| Field | Type | Rule |
|---|---|---|
| `ID` | `id.GrantID` | unchanged |
| `PrincipalKind` | `id.PrincipalKind` | **new**, required |
| `Principal` | `id.Principal` | for `agent` kind it must equal `AgentID.String()` |
| `AgentID` | `id.AgentID` | unchanged |
| `ValidUntil` | `*time.Time` | in the future on write; nil means indefinite |
| `GrantedPermissionSets` | `[]GrantedPermissionSetEntry` | unchanged: each entry needs at least one capability ID, without duplicates |
| `Version` | `int64` | **new**, ≥ 1, set by the repository |
| `CreatedAt`, `UpdatedAt` | `time.Time` | unchanged |

Uniqueness: one row per `(PrincipalKind, Principal, AgentID)`. A human and an agent-kind row with the same principal text and agent may coexist (Scenario 4.1).

### Agent Grant (consent context; persisted as an agent-kind UserGrant)

**Agent Grant** is the canonical domain term; **self-grant** is its administrative resource alias, not a second entity. **UserGrant** is the shared persisted delegation record, human or agent kind; human consent uses only its human-kind form. Not a separate table. An Agent Grant is a `UserGrant` with `PrincipalKind = agent` and `Principal = AgentID.String()`, reached only through `ports.AgentGrantRepository` and `consent.AgentGrantService`. It owns its explicit granted-set selections, holds no account link and references no credential.

Read model `consent.AgentGrantView`:

- `Grant *storage.UserGrant`
- `ETag string`

The handler renders only stored UUID `granted_permission_sets` and saved `valid_until`, using the same deterministic encoding on GET and PUT.

### UserSession (changed, `internal/domain/storage/user_session.go`)

- **New field**: `PrincipalKind id.PrincipalKind` (required, `human` or `agent`).
- **Existing identity fields**: `Principal id.Principal` (required, at most 200 characters) and `ServiceID id.ServiceID` (required, nonzero, references its service). For agent kind, `Principal` must be the canonical UUID text of an existing Agent; human principal text is never reclassified.
- **Uniqueness**: one row per `(PrincipalKind, Principal, ServiceID)`.
- **Owner integrity (Proposed, D1)**: database-only generated `user_sessions.principal_agent_id UUID` is `CASE WHEN principal_kind = 'agent' THEN principal::uuid END`. It references `agents(id) ON DELETE CASCADE`, has an index for cascade, and an agent-kind check requires `principal = principal_agent_id::text`. It is null for humans and never an input or a Go entity field. This is the ownership shape #473 inherits; changing it requires a superseding ADR and migration. This feature adds no machine-session writer; test SQL seeds valid owners. `UserSession.Validate` checks canonical agent UUID form; the foreign key enforces existence.
- **Encryption**: the AAD stays `service_id` only (ADR `008-encryption-context-optimization`). The kind is not part of the AAD, because the row identity, not the ciphertext, separates owners.

### Agent (changed, `internal/domain/storage/agent.go`)

- **New field**: `ServiceAccountLinks map[id.ServiceID]id.ServiceAccountID` (`json:"-" db:"-"`), at most one account per service.
- **Agent rules**: `Validate` rejects a zero key or value. `Copy` deep-copies the map. `nil` and the empty map are equal for comparison.
- **Domain rules** (agents service): every linked account exists and belongs to its key's service.

### ServiceAccount (behavior added, `internal/domain/model/service_account.go`)

- **New method**: `CeilingContains(required []string) (missing []string, err error)` returns the required scopes that the ceiling does not contain, under the grammar of `Kind`:
  - `jwt_bearer` uses literal set containment, with a `nil` error.
  - Any other kind, including the empty string, returns `nil` missing scopes and an error wrapping the new sentinel `model.ErrServiceAccountKindUnsupported`, whatever `required` holds. An empty `required` (a scope-less service) never turns an unsupported kind into success, so a caller can never mistake the result for containment.
- **Independent kind check**: the self-grant write validates the kind of every linked account in the ceiling snapshot with `model.ValidateServiceAccountKind` before selection and containment (research R7 step 2.1, R8). It applies to every linked account, whether or not its service appears in the selected-set view, is scope-less or is mandatory. A failure refuses the write with `400` naming the service and changes nothing. Link writes do not check the kind: a link grants nothing before #473, and FR-015 keeps link changes possible.
- **Deletion**: refused while `agent_service_account_links` references the account (`ServiceAccountLinkChecker.IsLinked` check, then the `RESTRICT` key). Internal checker/null-checker types, fields and sentinel use link terminology, with no binding-name compatibility aliases.

## Relationships

```mermaid
erDiagram
    agents ||--o{ agent_service_account_links : "owns (CASCADE)"
    service_accounts ||--o{ agent_service_account_links : "referenced by (RESTRICT)"
    thirdparty_oauth2_services ||--o{ service_accounts : "owns (RESTRICT)"
    agents ||--o{ user_grants : "target of (CASCADE)"
    user_grants {
        uuid id PK
        varchar principal_kind "human | agent"
        varchar principal
        uuid agent_id FK
        timestamp valid_until
        jsonb granted_permission_sets
        bigint version
    }
    user_sessions {
        uuid id PK
        varchar principal_kind "human | agent"
        varchar principal
        uuid service_id FK
        uuid principal_agent_id FK "generated; agent owner CASCADE"
    }
    agent_service_account_links {
        uuid agent_id PK
        uuid service_id PK
        uuid service_account_id
    }
```

## Database changes

Full SQL and guard behavior are in [contracts/migrations-059-061.md](contracts/migrations-059-061.md).

| Migration | Change |
|---|---|
| `059_principal_kind` | Adds `principal_kind` to `user_grants` and `user_sessions`, sets existing rows to `human` and drops the default. Adds kind checks and the agent self-grant check, and rebuilds the unique constraints and principal indexes with the kind. Adds the generated session-owner reference/check/index. Down locks both owner tables against writes before checking for agent-kind rows and refuses rollback if any exist; it holds those locks through restoring constraints and dropping kind/owner columns. |
| `060_user_grant_version` | Adds `user_grants.version BIGINT NOT NULL DEFAULT 1 CHECK (version >= 1)`. |
| `061_agent_service_account_links` | Adds `UNIQUE (id, service_id)` on `service_accounts` and creates `agent_service_account_links` with the primary key `(agent_id, service_id)`. The agent foreign key cascades, and the composite account foreign key is `RESTRICT`. Adds an index on `service_account_id`. |

The view `user_grant_included_services` is unchanged. Its readers join `user_grants`, and that join applies the kind filter where one is needed (research R2).

## Ports (`internal/ports/storage.go`)

| Port | Change |
|---|---|
| `AgentGrantRepository` (new) | `Get(ctx, agentID)`, `Save(ctx, grant, expected *storage.GrantRevision) (created bool, err error)` and `Delete(ctx, agentID, expected *storage.GrantRevision) (*storage.UserGrant, error)`. Agent kind only. Save nil is insert-only; nonnil Save/Delete atomically match both ID and version. Delete nil is unconditional and returns the actual erased row. `ErrAgentGrantVersionMismatch` classifies races/precondition conflicts (R6/R7). |
| `ServiceAccountCeilingReader` (new) | `GetCeilings(ctx, links map[id.ServiceID]id.ServiceAccountID) ([]model.ServiceAccount, error)`: one SELECT/snapshot for all pairs, selecting only ID, ServiceID, Kind and Scopes; no credential columns. Caller verifies complete exact pair coverage before validation. PostgreSQL adapter in `service_account_repository.go`, factory accessor and Builder injection. |
| `ServiceSessionReferenceCounter`, `PermissionSetGrantReferenceCounter`, `CapabilityGrantReferenceCounter` (extracted) | One method each respectively: `CountByService(ctx, serviceID)`, `CountGrantsReferencingPermissionSet(ctx, setID)`, `CountActiveGrantsReferencingCapability(ctx, capabilityID)`, returning `(int, error)` and counting all kinds with existing expiry semantics. Inject only the matching one-method port into service deletion/issuer/audience, permission-set deletion, or capability deletion protection. No aggregate counter interface. |
| `AgentGrantAgentReader` (new) | Only `Get(ctx, agentID)` and `GetByCanonicalID(ctx, canonicalID)`, both returning `(*storage.Agent, error)` with declarations and links, preserving the existing AgentId UUID/canonical path contract. AgentGrantService resolves the target and owns unknown-agent errors; handlers do not probe existence. The PostgreSQL agent adapter implements this read-only port; never inject the wider mutable `AgentRepository`. |
| `ServiceAccountLinkRepository` (new) | `IsLinked(ctx, accountID) (bool, error)`: true while any agent links the account. It implements `thirdparty.ServiceAccountLinkChecker`. |
| `AgentRepository` | All reads return `ServiceAccountLinks`. `Create` and `Update` replace the links in the agent's transaction. A foreign-key violation on a link is `ErrorKindValidation` wrapping `ErrServiceAccountLinkInvalid`. |
| `UserGrantRepository` (narrowed, 6 methods) | `Create`, `Get`, `Update`, `Delete`, `DeleteByAgent`, `DeleteByPrincipalAndAgentID`. Human-only. By-ID operations treat an agent-kind row as absent under existing error/idempotency rules; wrong-kind input fails validation. `Create` writes `human` and increments `version` on conflict. |
| `UserGrantQueryRepository` (extracted, 5 methods) | `ListByPrincipalAndAgent`, `FindByPrincipalAndAgent`, `ListByPrincipal`, `CountAgentsByPrincipalAndServiceID`, `ListByPrincipalAndServiceID`. All human-only, preserving signatures and absence/expiry semantics. |
| `UserSessionRepository` (narrowed, 6 methods) | `Create`, `CreateIfAbsent`, `Get`, `FindByPrincipalAndService`, `Delete`, `DeleteByPrincipalAndService`. Human-only, including ID-addressed access; agent rows behave as absent and wrong-kind input fails validation. |
| `UserSessionQueryRepository` (extracted, 4 methods) | `ListByPrincipal`, `ListSummariesByPrincipal`, `ListActiveServiceIDsByPrincipal`, `ListActiveByPrincipal`. Human-only with unchanged signatures and active/expiry rules. |
| `UserSessionRefreshRepository`, `UserSessionExpiryRepository`, `UserSessionHealthRepository` (1 method each) | Existing locked-refresh callback, expiry pagination and health count contracts remain separate and human-only. No interface embeds/recombines the split ports. |
| `ServiceAccountRepository` | `Delete` maps a link foreign-key violation to `ErrorKindConflict` wrapping `ports.ErrServiceAccountLinked`. The domain maps it to `ErrServiceAccountLinked`. |

Each new or narrowed port above has at most seven methods; this claim does not cover unrelated existing wide repositories. Preserve all 13 grant and 11 session operations across the split, including the three all-kind counts, plus the separate refresh/expiry/health operations. First make the interface split behavior-preserving (unchanged SQL/kind behavior) in its own refactoring commit, before adding kind semantics. Retain `UserGrants()`/`UserSessions()` for the narrowed core ports and add `UserGrantQueries()`/`UserSessionQueries()`, `ServiceSessionReferences()`, `PermissionSetGrantReferences()`, `CapabilityGrantReferences()` and `AgentGrantAgents()` for the two-method read-only agent reader in the storage factory and Builder storage contract. One concrete adapter may implement several ports; no aggregate interface may reassemble them. Update affected consent, OAuth2, OAuth2-session, token-exchange, permission-set, capability and third-party consumers, constructors/options, Builder wiring and fakes to receive only each port they use. End every new/extracted driven-port doc comment with `//repolint:drivenport`, preserving existing markers. Builder gives the self-grant handler `consent.AgentGrantService` for lifecycle calls, and only existing `PermissionSetService` and `CapabilityService` for selection-reference resolution. Pass the target UUID/canonical path reference to AgentGrantService, which owns its resolution and unknown-agent errors. Never inject a repository, storage factory or driven-port resolver into that handler (review F3).

A reflection-backed inventory test enumerates every method of the human grant/session ports above (including both extracted query ports) and requires an executed same-text agent-row isolation matrix case for each interface/method pair. Adding or removing a method without reconciling its behavioral case fails the test; all-kind counts are tested separately through the three one-method reference counters (review F2).

## Domain services

| Service | Responsibility in this feature |
|---|---|
| `consent.AgentGrantService` (new) | Self-grant `Get`/`Replace`/`Delete`; owns unknown-agent detection, future expiry and duplicate-after-resolution checks (handler only parses/resolves). Selection (R5), link and ceiling checks (R7, R8), no-op detection, version precondition and audit. Uses the capability-model write lock for `Replace`. Its fields, constructor/options and helper dependencies are restricted by R3's executable allow-list; human side-effect and ledger dependencies are forbidden until #473 extends that boundary with kind isolation. |
| `capability` rules (extended) | Pure `AgentGrantSelection` uses existing `EffectiveForAgent` and `ServiceView`, not new scope-union rules. `SelectionError` is the typed error. |
| `agents.Service` (extended) | Validates links, includes them in create, update, reconcile and the unchanged comparison, and adds them to audit records. |
| `thirdparty.ServiceAccountService` (wiring and message) | Receives the link repository as its `ServiceAccountLinkChecker`. The text of `ErrServiceAccountLinked` becomes "service account is linked by an agent". |
| `consent.Service`, `oauth2session.Service`, token exchange, AuthZEN, impersonation | Human contracts remain unchanged: they write and read human-kind rows through the human-only ports. The refresh coalescing key includes the kind. Human consent and every other capability-model writer read storage-backed definitions for locked checks; runtime/read-only resolution keeps the cache (research R4). |

## Rule ownership

| Rule | Owner | Callers |
|---|---|---|
| Effective capabilities and mandatory requirement | `capability.EffectiveForAgent` (using `Effective` plus service eligibility) | `AgentGrantSelection`, human consent |
| Declared-set membership and mandatory-set presence | Shared pure checks in `capability/rules.go` | `AgentGrantSelection` (after mandatory filling), `consent.Service.validateGrantStructureWithResolved` (no filling, existing human errors) |
| Self-grant selection, mandatory filling, empty-entry rejection | `capability.AgentGrantSelection` | `consent.AgentGrantService` |
| Services that need a link | Mandatory service rows of existing `capability.ServiceView`, evaluated only on selected-set granted effective entries. A mandatory `Agent.ServiceRequirement` alone never requires a link; it governs eligibility/runtime coverage, not granted-capability mandatory status (R5; F3 alternative) | `consent.AgentGrantService` |
| Uncapped per-service write-time scope union | `capability.ServiceView` over those entries; merge/deduplicate its rows (R5) | `consent.AgentGrantService` only; not runtime authorization |
| Runtime effective scope coverage | `servicescope.Cover`, including agent required-scope caps (unchanged) | Existing human consumers and future #473; never substitute the uncapped write-time view |
| Ceiling containment by kind; unsupported kinds fail closed | `model.ServiceAccount.CeilingContains`, `model.ValidateServiceAccountKind` | `consent.AgentGrantService` |
| Link ownership (account belongs to service) | `agents.Service` and the composite foreign key | Agent create, update and reconcile |

## State transitions

Self-grant (per agent):

```text
absent --PUT valid--> stored(id=A,v1) --PUT changed--> stored(A,v+1)
stored(A,v) --PUT identical--> stored(A,v)        (no write, 200, same ETag)
stored(A,v) --DELETE--> absent --PUT valid--> stored(id=B,v1), B != A
stored(A,v) --valid_until passes--> stored(A,v), expired (readable and deletable; PUT must state a future or no expiry)
any --PUT/DELETE If-Match != (id,v)--> unchanged (412, including old incarnation)
any --agent deleted--> absent (cascade)
```

Account link (per agent and service):

```text
absent --agent write with link--> linked
linked --agent write without link / {} / omitted--> absent
linked --account delete--> refused (409)
linked --account rename--> linked (same UUID)
```

## Validation summary

| Input | Failure | Status |
|---|---|---|
| Body is not an object, has an unknown member or a wrong type | `validation failed` | 400 |
| `permission_set_id` or capability reference is unknown or malformed | names the reference | 400 |
| A set appears twice, or a capability appears twice within a set | names the set | 400 |
| The set is not declared by the agent | names the set | 400 |
| The capability is outside the set's effective agent entry | names the set and capability | 400 |
| A granted set is empty after mandatory filling | `select at least one capability for permission set <uuid>` | 400 |
| A mandatory capability's service is unlinked | `mandatory capability requires an account link for service <uuid>` | 400 |
| A linked account's kind is not supported by this release | `linked service account for service <uuid> has an unsupported kind` | 400 |
| The scope union exceeds the linked ceiling | `granted scopes exceed account ceiling for service <uuid>` | 400 |
| `valid_until` is not after now | `valid_until must be in the future` | 400 |
| `If-Match` is weak or malformed | `invalid If-Match` | 400 |
| `If-Match` is stale, or given for an absent self-grant | `precondition failed` | 412 |
| The agent is unknown, or it has no self-grant (`GET`, `DELETE`) | not found | 404 |
| A link names a missing account or an account of another service | `service account <uuid> is not an account of service <uuid>` | 400 |
| Deleting a linked account | `service account is linked by an agent` | 409 |

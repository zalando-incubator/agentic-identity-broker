# Data Model: Agent Grants and Service-Account Links

**Feature**: `specs/20261211-122920-agent-grants-account-links` | **Date**: 2026-12-11 | **Spec**: [spec.md](spec.md) | **Research**: [research.md](research.md)

## Value objects

### `id.PrincipalKind` (new, `internal/domain/id/principal_kind.go`)

| Value | Meaning |
|---|---|
| `human` | A principal authenticated by the configured pre-authentication source. Every row that existed before migration `058` has this kind. |
| `agent` | An agent acting as itself. The principal is the agent UUID's canonical lowercase text. |

- `Validate()` rejects any other value, including the empty string. There is no zero-value default and no parsing from a principal string.
- A string-backed value type, not an entity ID. It is documented in `internal/domain/id/AGENTS.md` beside `Principal`.

### Kind-qualified principal

The pair `(PrincipalKind, Principal)` identifies the owner of a grant or session. It is not a separate Go type in this feature. Every repository method fixes the kind by contract (research R2), so the pair is never assembled from untrusted input.

### Account link

A pair `(service_id, service_account_id)` owned by an agent. It is a reference to the account, not a copy: the account's canonical name, ceiling and credential are read from the account.

### Strong grant version

An `int64` ≥ 1 stored in `user_grants.version`. The ETag is `"<version>"`.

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

Not a separate table. It is a `UserGrant` with `PrincipalKind = agent` and `Principal = AgentID.String()`, reached only through `ports.AgentGrantRepository` and `consent.AgentGrantService`. It owns its explicit granted-set selections, holds no account link and references no credential.

Read model `consent.AgentGrantView`:

- `Grant *storage.UserGrant`
- `ETag string`

The handler renders `granted_permission_sets` and `valid_until`.

### UserSession (changed, `internal/domain/storage/user_session.go`)

- **New field**: `PrincipalKind id.PrincipalKind` (required).
- **Uniqueness**: one row per `(PrincipalKind, Principal, ServiceID)`.
- **Encryption**: the AAD stays `service_id` only (ADR `008-encryption-context-optimization`). The kind is not part of the AAD, because the row identity, not the ciphertext, separates owners.

### Agent (changed, `internal/domain/storage/agent.go`)

- **New field**: `ServiceAccountLinks map[id.ServiceID]id.ServiceAccountID` (`json:"-" db:"-"`), at most one account per service.
- **Agent rules**: `Validate` rejects a zero key or value. `Copy` deep-copies the map. `nil` and the empty map are equal for comparison.
- **Domain rules** (agents service): every linked account exists and belongs to its key's service.

### ServiceAccount (behavior added, `internal/domain/model/service_account.go`)

- **New method**: `CeilingContains(required []string) []string` returns the required scopes that the ceiling does not contain, under the grammar of `Kind`:
  - `jwt_bearer` uses literal set containment.
  - Any other kind returns all required scopes, so it fails closed.
- **Deletion**: refused while `agent_service_account_links` references the account (binding check, then the `RESTRICT` key).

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
    }
    agent_service_account_links {
        uuid agent_id PK
        uuid service_id PK
        uuid service_account_id
    }
```

## Database changes

Full SQL and guard behavior are in [contracts/migrations-058-060.md](contracts/migrations-058-060.md).

| Migration | Change |
|---|---|
| `058_principal_kind` | Adds `principal_kind` to `user_grants` and `user_sessions`, sets existing rows to `human` and drops the default. Adds kind checks and the agent self-grant check, and rebuilds the unique constraints and principal indexes with the kind. Down migration refused while agent-kind rows exist. |
| `059_user_grant_version` | Adds `user_grants.version BIGINT NOT NULL DEFAULT 1 CHECK (version >= 1)`. |
| `060_agent_service_account_links` | Adds `UNIQUE (id, service_id)` on `service_accounts` and creates `agent_service_account_links` with the primary key `(agent_id, service_id)`. The agent foreign key cascades, and the composite account foreign key is `RESTRICT`. Adds an index on `service_account_id`. |

The view `user_grant_included_services` is unchanged. Its readers join `user_grants`, and that join applies the kind filter where one is needed (research R2).

## Ports (`internal/ports/storage.go`)

| Port | Change |
|---|---|
| `AgentGrantRepository` (new) | `Get(ctx, agentID)`, `Save(ctx, grant, expectedVersion *int64) (created bool, err error)` and `Delete(ctx, agentID, expectedVersion *int64) (*storage.UserGrant, error)`. Agent kind only. The sentinel `ErrAgentGrantVersionMismatch` classifies conflicts. |
| `ServiceAccountLinkRepository` (new) | `IsBound(ctx, accountID) (bool, error)`: true while any agent links the account. It implements `thirdparty.ServiceAccountBindingChecker`. |
| `AgentRepository` | All reads return `ServiceAccountLinks`. `Create` and `Update` replace the links in the agent's transaction. A foreign-key violation on a link is `ErrorKindValidation` wrapping `ErrServiceAccountLinkInvalid`. |
| `UserGrantRepository` | Contract documented as human kind for every method except the deletion-protection counts. `Create` writes `human` and increments `version` on conflict. |
| `UserSessionRepository`, `UserSessionRefreshRepository`, `UserSessionExpiryRepository`, `UserSessionHealthRepository` | Human kind only, except `CountByService`, which counts every kind. |
| `ServiceAccountRepository` | `Delete` maps a link foreign-key violation to `ErrorKindConflict` wrapping `ports.ErrServiceAccountLinked`. The domain maps it to `ErrServiceAccountBound`. |

Each port stays within the constitution's limit of 5–7 methods.

## Domain services

| Service | Responsibility in this feature |
|---|---|
| `consent.AgentGrantService` (new) | Self-grant `Get`/`Replace`/`Delete`. Selection (R5), link and ceiling checks (R7, R8), no-op detection, version precondition and audit. Uses the capability-model write lock for `Replace`. |
| `capability` rules (extended) | `AgentGrantSelection`, `MandatoryServices` and `ScopesByService` as pure functions. `SelectionError` is the typed error. |
| `agents.Service` (extended) | Validates links, includes them in create, update, reconcile and the unchanged comparison, and adds them to audit records. |
| `thirdparty.ServiceAccountService` (wiring and message) | Receives the link repository as its binding checker. The text of `ErrServiceAccountBound` becomes "service account is linked by an agent". |
| `consent.Service`, `oauth2session.Service`, token exchange, AuthZEN, impersonation | No behavior change. They write and read human-kind rows through the human-only ports. The refresh coalescing key includes the kind. |

## Rule ownership

| Rule | Owner | Callers |
|---|---|---|
| Effective capabilities and mandatory requirement | `capability.Effective` (unchanged) | `AgentGrantSelection`, consent, token exchange |
| Self-grant selection, mandatory filling, empty-entry rejection | `capability.AgentGrantSelection` | `consent.AgentGrantService` |
| Services that need a link | `capability.MandatoryServices` | `consent.AgentGrantService` |
| Per-service scope union | `capability.ScopesByService` | `consent.AgentGrantService` (#473 will reuse it) |
| Ceiling containment by kind | `model.ServiceAccount.CeilingContains` | `consent.AgentGrantService` |
| Link ownership (account belongs to service) | `agents.Service` and the composite foreign key | Agent create, update and reconcile |

## State transitions

Self-grant (per agent):

```text
absent --PUT valid--> stored(v1) --PUT changed--> stored(v+1)
stored(v) --PUT identical--> stored(v)            (no write, 200, same ETag)
stored(v) --DELETE--> absent
stored(v) --valid_until passes--> stored(v), expired (readable and deletable; PUT must state a future or no expiry)
any --PUT/DELETE If-Match != v--> unchanged (412)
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
| The scope union exceeds the linked ceiling | `granted scopes exceed account ceiling for service <uuid>` | 400 |
| `valid_until` is not after now | `valid_until must be in the future` | 400 |
| `If-Match` is weak or malformed | `invalid If-Match` | 400 |
| `If-Match` is stale, or given for an absent self-grant | `precondition failed` | 412 |
| The agent is unknown, or it has no self-grant (`GET`, `DELETE`) | not found | 404 |
| A link names a missing account or an account of another service | `service account <uuid> is not an account of service <uuid>` | 400 |
| Deleting a linked account | `service account is linked by an agent` | 409 |

# Data Model: Invalidate Sessions After a Service Client-ID Change

**Feature**: [spec.md](spec.md) | **Plan**: [plan.md](plan.md) | **Research**: [research.md](research.md)

The feature adds no entity and no typed ID. It adds one field and one state to the existing
`UserSession` aggregate, one pure function to the service model, and one column.

## 1. UserSession (existing aggregate, `internal/domain/storage/user_session.go`)

| Field | Type | Column | Change |
|---|---|---|---|
| `UpstreamClientID` | `*id.ClientID` | `upstream_client_id TEXT NULL` | Now set for every new session of every service kind (FR-001). Glossary: **Established Client ID**. Never changed by refresh. Replaced only by a new callback generation. |
| `ClientIDInvalidatedAt` | `*time.Time` | `client_id_invalidated_at TIMESTAMPTZ NULL` | **New**. Set once when the Established Client ID is superseded. Never cleared except by a new callback generation (FR-010, FR-013). Not exposed in any API response. |

### Methods

| Method | Rule |
|---|---|
| `ClientIDInvalidated() bool` | **New**. `ClientIDInvalidatedAt != nil`. |
| `RequiresReauthentication() bool` | `true` when client-ID invalidated, refresh rejected, or the access token expired without a refresh token. |
| `storage.RequiresReauthentication(accessExpiry, refreshRejected, clientIDInvalidated, hasRefreshToken)` | Gains the `clientIDInvalidated` parameter. Metadata projections call it without token blobs. |
| `CanRefresh() bool` | `false` when client-ID invalidated. Background, on-demand, and sweep refresh never send a provider request for such a session (FR-008, SC-005). |
| `HasValidAccessToken() bool` | Unchanged. It is never consulted before the invalidation check (SR-004). |

`UserSessionSummary` and `UserSessionDetails` do not change shape. `NewUserSessionSummary` sets
`requires_reauthentication` and `is_expired` from the extended rule (FR-011).

### Usability states

```mermaid
stateDiagram-v2
    [*] --> Usable: callback stores session with Established Client ID
    Usable --> Usable: refresh (Established Client ID unchanged)
    Usable --> RefreshRejected: provider invalid_grant
    Usable --> AccessExpired: access expired, no refresh token
    Usable --> ClientIDInvalidated: Admin commit with other effective client ID, or file differs at use
    RefreshRejected --> ClientIDInvalidated: Admin commit with other effective client ID
    AccessExpired --> ClientIDInvalidated: Admin commit with other effective client ID
    ClientIDInvalidated --> Usable: new callback generation with current client ID
    RefreshRejected --> Usable: new callback generation
    AccessExpired --> Usable: new callback generation
    Usable --> [*]: terminate
    RefreshRejected --> [*]: terminate
    AccessExpired --> [*]: terminate
    ClientIDInvalidated --> [*]: terminate
```

`RefreshRejected`, `AccessExpired`, and `ClientIDInvalidated` all report
`requires_reauthentication: true`. The states are not exclusive: a rejected session can also be
invalidated. `ClientIDInvalidated` has priority in token-exchange diagnostics.

### Invariants

1. A new session always has a non-empty `UpstreamClientID` (FR-001). `Validate` keeps the existing
   check that a present value is non-empty. Legacy rows can stay `NULL` (DB-002).
2. `WithLockedSession` persists `ClientIDInvalidatedAt`. When the callback generation does not
   change, a stored non-null value is kept even if the callback cleared it.
3. A new callback generation writes `ClientIDInvalidatedAt = nil`, `RefreshRejectedAt = nil`, and the
   new `UpstreamClientID` together.
4. The release path checks `ClientIDInvalidated()` before `DecryptAccessToken` (SR-004).

## 2. ThirdpartyOAuth2ProviderEntity (existing, `internal/domain/model/thirdparty_oauth2_provider.go`)

No field change. One new pure function:

```go
// EffectiveClientIDChange reports whether an update from previous to proposed must invalidate
// sessions at commit, and returns the stored client ID that sessions must match.
func EffectiveClientIDChange(previous, proposed *ThirdpartyOAuth2ProviderEntity) (id.ClientID, bool)
```

| previous source | proposed source | returns |
|---|---|---|
| stored | stored | `(proposed.ClientID, previous.ClientID != proposed.ClientID)` |
| filesystem | stored | `(proposed.ClientID, true)` |
| any | filesystem | `("", false)` |

Callers pass entities after source defaulting and after CIMD derivation, so `proposed.ClientID` is
the effective stored client ID. Secret, icon, scope, metadata, protected-resource, and discovery
status changes never affect the result (FR-004).

## 3. Value objects and glossary

| Term | Definition (for `ARCHITECTURE.md` and the root `AGENTS.md` Domain Glossary) |
|---|---|
| **Established Client ID** | The non-secret client ID that obtained a UserSession's tokens (`UpstreamClientID`). Recorded for every service kind at authorization. Immutable for the session's life; only a new authorization callback replaces it. |
| **Client-ID Invalidation** | Durable UserSession state set when the service's effective client ID no longer equals the Established Client ID: at the commit of an Admin update that changes the stored effective client ID, or when the broker reads a different file client ID at use. It blocks release, refresh, and consent use until the user reconnects or terminates the session, and survives a revert of the client ID. |

## 4. Persistence

### Migration `054_user_session_client_id_invalidation` (atomic, Principle IX)

Re-check the next unused number before you create the files.

**UP**

```sql
ALTER TABLE user_sessions ADD COLUMN client_id_invalidated_at TIMESTAMPTZ NULL;
COMMENT ON COLUMN user_sessions.client_id_invalidated_at IS
  'When the established client ID was superseded; cleared only by a new authorization callback.';
```

No backfill. No client ID is inferred (DB-002). No index.

**DOWN**

```sql
UPDATE user_sessions
SET refresh_token_expires_at = client_id_invalidated_at
WHERE client_id_invalidated_at IS NOT NULL AND refresh_token_expires_at IS NULL;
ALTER TABLE user_sessions DROP COLUMN client_id_invalidated_at;
```

DOWN keeps rollback fail-closed: the previous release treats a folded row as a refresh rejection
(research §6).

### Adapter changes

| Location | Change |
|---|---|
| `userSessionColumns`, `userSessionRecord`, `recordToSession`, insert and upsert | Add `client_id_invalidated_at`. `CreateIfAbsent` and the `Create` upsert write the session's value (`NULL` for a new connection). |
| `WithLockedSession` `UPDATE` | Write `client_id_invalidated_at`. Keep the locked row's non-null value when `callback_id` is unchanged. |
| `usableSessionPredicate` | Add `AND client_id_invalidated_at IS NULL`. |
| `listExpiringSessions*Query` | Add `AND client_id_invalidated_at IS NULL`. |
| `countSessionsByExpiryQuery` | `refresh_usable` adds `AND client_id_invalidated_at IS NULL`. |
| Summary projection | Pass `client_id_invalidated_at IS NOT NULL` to `storage.RequiresReauthentication`. |
| `thirdparty_provider.go` | New `UpdateAndInvalidateSessions`: the existing `Update` transaction plus the session `UPDATE` from research §4, after the service `UPDATE` and before commit. Shares one private implementation with `Update`. |
| Memory adapter | Same fields, predicates, and merge rule. `UpdateAndInvalidateSessions` under the provider lock and `issuerSessionGate`. |

## 5. Validation rules from requirements

| Rule | Source |
|---|---|
| An Admin update invalidates exactly the sessions of that service whose Established Client ID is not the new stored client ID, including `NULL` | FR-002, FR-003, US1.4, US1.7 |
| A rejected update (validation, `409`, `412`) invalidates nothing: invalidation runs in the same transaction, after every check | FR-004, US1.6 |
| A stored-to-filesystem transition invalidates nothing at commit | FR-003 |
| A filesystem release or refresh with a different or absent Established Client ID invalidates | FR-005, US2.5 |
| A failed client-ID file read invalidates nothing and releases nothing | FR-006, SR-002 |
| Sessions of other services, grants, permission sets, and agents are never written | FR-014 |

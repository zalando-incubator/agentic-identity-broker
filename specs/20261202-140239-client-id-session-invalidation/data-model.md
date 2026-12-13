# Data Model: Invalidate Sessions After a Service Client-ID Change

**Feature**: [spec.md](spec.md) | **Plan**: [plan.md](plan.md) | **Research**: [research.md](research.md)

The feature adds no aggregate and no typed ID. It adds a counter and an append-only change history to
the service, one recorded value and one persisted state to `UserSession`, and a derived usability
rule. An Admin client-ID change writes one service row and one history row and never writes a
session.

## 1. ThirdpartyOAuth2ProviderEntity (existing, `internal/domain/model/thirdparty_oauth2_provider.go`)

| Field | Type | Column | Change |
|---|---|---|---|
| `ClientIdentityEpoch` | `int64` | `client_identity_epoch BIGINT NOT NULL DEFAULT 0` | **New**. Read by every adapter read. Written only by `UpdateWithClientIdentityChange`, which increments it. Ignored on input. Never in an API response. |

New value object:

```go
// ClientIdentityChange is one recorded change of a service's effective stored client ID.
type ClientIdentityChange struct {
    Epoch     int64       // > 0, unique per service, increases by 1 per change
    ClientID  id.ClientID // the stored client ID from this epoch on
    ChangedAt time.Time
}
```

New pure function:

```go
// EffectiveClientIDChange reports whether an update from previous to proposed changes the
// effective stored client ID at commit, and returns the new stored client ID.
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

## 2. UserSession (existing aggregate, `internal/domain/storage/user_session.go`)

| Field | Type | Column | Change |
|---|---|---|---|
| `UpstreamClientID` | `*id.ClientID` | `upstream_client_id TEXT NULL` | Now set for every new session of every kind (FR-001). Glossary: **Established Client ID**. |
| `ClientIdentityEpoch` | `int64` | `client_identity_epoch BIGINT NULL` | **New**. The service epoch of the entity that the callback used for the code exchange. Written with every new callback generation. `NULL` on legacy rows reads as 0. |
| `ClientIDInvalidatedAt` | `*time.Time` | `client_id_invalidated_at TIMESTAMPTZ NULL` | **New**. Persisted by detection at use (file client ID differs or is absent). Cleared only by a new callback generation. |
| `ClientIdentitySuperseded` | `bool` | — (computed on read) | **New, read-only**. Result of the derived rule (§3) when the repository read the row. Never persisted. |
| `ServiceBinding` | `*ServiceBindingSnapshot` (`Version int64`, `CredentialSource`, `CanonicalID`) | — (computed on the post-lock read) | **New, read-only**. The service's `version`, `credential_source`, and `canonical_id` as the post-lock statement of `WithLockedSession` read them; `nil` on every other read. Never persisted. |

All four new fields carry `json:"-"`, as `UpstreamClientID` does, so no JSON encoding of a
`UserSession` exposes them (SR-003).

### Methods

| Method | Rule |
|---|---|
| `ClientIDInvalidated() bool` | **New**. `ClientIdentitySuperseded \|\| ClientIDInvalidatedAt != nil`. |
| `RequiresReauthentication() bool` | `true` when `ClientIDInvalidated()`, refresh rejected, or the access token expired without a refresh token. |
| `storage.RequiresReauthentication(accessExpiry, refreshRejected, clientIDInvalidated, hasRefreshToken)` | Gains the `clientIDInvalidated` parameter for metadata projections. |
| `CanRefresh() bool` | `false` when `ClientIDInvalidated()` (FR-008, SC-005). |
| `HasValidAccessToken() bool` | Unchanged. Never consulted before the invalidation check (SR-004). |

`UserSessionSummary` and `UserSessionDetails` do not change shape. `NewUserSessionSummary` sets
`requires_reauthentication` and `is_expired` from the extended rule (FR-011).

## 3. Derived rule: `ClientIdentitySuperseded`

```go
// ClientIdentitySuperseded reports whether a session's Established Client ID is no longer
// current for its service. changes holds the service's history rows with Epoch > sessionEpoch.
func ClientIdentitySuperseded(established *id.ClientID, sessionEpoch int64,
    service ServiceClientIdentity, changes []model.ClientIdentityChange) bool
```

`ServiceClientIdentity` carries the service's `CredentialSource` and stored `ClientID`. The service
epoch is not an input: `changes` already holds every history row after the session's epoch. The
function returns `true` when either rule holds:

| Rule | Condition |
|---|---|
| (a) | source is `stored`, `established != nil`, and `*established != service.ClientID` |
| (b) | some change has `Epoch > sessionEpoch` and a `ClientID` that differs from `established` (`nil` differs from every value) |

Neither rule supersedes a legacy session without an Established Client ID on a previously
transitioned stored service until an Admin client-ID change writes a history row. Migration `060` UP
marks these sessions at deployment (§5), because their tokens may come from the previous file client
ID. This release records an Established Client ID for every new session.

PostgreSQL projection, used in the session column list and the usability predicates (`s` is
`user_sessions`):

```sql
EXISTS (
  SELECT 1 FROM thirdparty_oauth2_services svc
  WHERE svc.id = s.service_id
    AND (
      (svc.credential_source = 'stored' AND s.upstream_client_id IS NOT NULL
        AND svc.client_id IS DISTINCT FROM s.upstream_client_id)
      OR EXISTS (
        SELECT 1 FROM service_client_identity_changes h
        WHERE h.service_id = s.service_id
          AND h.epoch > COALESCE(s.client_identity_epoch, 0)
          AND h.client_id IS DISTINCT FROM s.upstream_client_id)))
```

The Go function and the SQL expression must agree on one shared table of cases (parity test).

### Worked cases (service transitions to stored B at epoch 1, then changes B→A at epoch 2)

Consider a service that starts at epoch 0 (with A sessions established before epoch 1, and S2
established with B under a `filesystem` source before an Admin `filesystem → stored` transition to B
at epoch 1, or S1 on stored A before A→B at epoch 1), followed by B→A at epoch 2:

| Session | Established | Session epoch | Superseded after epoch 1 (→ B) | Superseded after epoch 2 (B → A) |
|---|---|---|---|---|
| S1 | A | 0 | yes (a) | yes (b: B at 1) |
| S2 | B (from filesystem before `filesystem → stored` to B) | 0 | no | yes (a) |
| S3 | B | 1 (reconnected) | no | yes (a) |
| S4 | none, stored | 0 | yes (b) | yes (b) |
| S5 | A | 2 (reconnected after revert) | — | no |

S2 is US1.7. S1 after epoch 2 is US1.8. A pre-feature stored-service session whose Established Client
ID already differed from `svc.client_id` at deployment receives `client_id_invalidated_at = now()` in
migration `060` UP (§5), so it stays invalidated even if the client ID later changes to its value.

### Usability states

```mermaid
stateDiagram-v2
    [*] --> Usable: callback stores session with Established Client ID and epoch
    Usable --> Usable: refresh (identity unchanged)
    Usable --> RefreshRejected: provider invalid_grant
    Usable --> AccessExpired: access expired, no refresh token
    Usable --> ClientIDInvalidated: history departs from Established Client ID, or file differs at use
    RefreshRejected --> ClientIDInvalidated: history departs from Established Client ID
    AccessExpired --> ClientIDInvalidated: history departs from Established Client ID
    ClientIDInvalidated --> Usable: new callback generation with current client ID
    RefreshRejected --> Usable: new callback generation
    AccessExpired --> Usable: new callback generation
    Usable --> [*]: terminate
    RefreshRejected --> [*]: terminate
    AccessExpired --> [*]: terminate
    ClientIDInvalidated --> [*]: terminate
```

`RefreshRejected`, `AccessExpired`, and `ClientIDInvalidated` all report
`requires_reauthentication: true`. The states are not exclusive. `ClientIDInvalidated` has priority
in token-exchange diagnostics; the release path evaluates `ClientIDInvalidated()` before the
existing `RefreshRejected` check. Only a new callback generation leaves `ClientIDInvalidated`,
because the history is append-only and the new generation gets the current epoch.

### Invariants

1. A new session established from a state token minted by this release (carrying the full `UpstreamClientID` for the kinds sealed before this feature and a sealed SHA-256 client-ID digest for the others) records as `UpstreamClientID` the client ID that the successful code exchange used (for a filesystem service, the file value read for that exchange, because a filesystem entity has no `ClientID`) and the callback entity's epoch (FR-001). During a rolling upgrade, a callback whose state token was minted by a previous release without a sealed client-ID digest or legacy `UpstreamClientID` creates a legacy session with nil `UpstreamClientID`, which the next client-ID change invalidates.
2. `WithLockedSession` persists `ClientIDInvalidatedAt` and `ClientIdentityEpoch`. When the callback
   generation does not change, a stored non-null `ClientIDInvalidatedAt` is kept, and the epoch is
   not changed. A callback persists a file-detected `ClientIDInvalidatedAt` only when the post-lock
   `ServiceBinding` and callback generation match the ones that its comparison used.
3. A new callback generation writes the new `UpstreamClientID`, the new epoch,
   `ClientIDInvalidatedAt = nil`, and `RefreshRejectedAt = nil` together.
4. Every repository read fills `ClientIdentitySuperseded`.
5. No locked session read or refresh locks a service or history row. PostgreSQL uses
   `FOR UPDATE OF user_sessions` for the locked read; session inserts keep their existing
   `FOR SHARE OF service` lock to serialize issuer and audience checks with provider updates.
   The locked read computes `ClientIdentitySuperseded` in a second statement that starts after the
   row lock is held, in `READ COMMITTED`, so a read that waited for the lock sees every Admin change
   committed during the wait (research §4). The same statement fills `ServiceBinding` (research §5).
6. The release path checks `ClientIDInvalidated()` before `DecryptAccessToken` (SR-004).

## 4. Glossary

| Term | Definition (for `ARCHITECTURE.md` and the root `AGENTS.md` Domain Glossary) |
|---|---|
| **Established Client ID** | The non-secret client ID that obtained a UserSession's tokens (`UpstreamClientID`). Recorded for every service kind at authorization. Only a new authorization callback replaces it. |
| **Client Identity Epoch** | Per-service counter that increases by one, with one append-only change-history row (the new stored client ID and its time), each time an Admin update changes the service's effective stored client ID. A session records the epoch under which it was established. |
| **Client-ID Invalidation** | UserSession state in which its Established Client ID is no longer current: derived from the Client Identity Epoch and change history after an Admin change, or recorded when the broker reads a different file client ID at use. It blocks release, refresh, and consent use until the user reconnects or terminates the session, and survives a revert of the client ID. |

## 5. Persistence

### Migrations `059_client_identity_epoch` and `060_mark_mismatched_stored_sessions` (atomic, Principle IX)

Re-check the next unused numbers before you create the files. Never use `054`: `adrs/20261127-190555-capability-model.md` retires it because some development databases applied a withdrawn migration with that number. On 2026-12-11 the latest migration on `main` was `058_capability_metadata`. Following the `040`/`041` migration
pattern (`migrations/040_add_oauth2_credential_source_and_client_identity.up.sql`), schema DDL runs
in `059` after `LOCK TABLE ... IN ACCESS EXCLUSIVE MODE NOWAIT`, retried a bounded number of times
(unlike `040`, which tries once), and the marking table scan runs in `060` after `059` releases its exclusive locks. Rule (a) already
treats pre-existing mismatched stored-service sessions as superseded until a later client-ID change,
so splitting `059` and `060` leaves no exposure window for them. Transitioned legacy sessions release
tokens until `060` commits, as they did before the upgrade.

#### Migration `059_client_identity_epoch` (schema)

**UP**

```sql
-- Keep table scans in 060, after this transaction releases its exclusive locks.
-- Bounds the lock retries below (about 10 s) and the metadata-only DDL.
SET LOCAL statement_timeout = '15s';

DO $migration$
DECLARE
    attempt INTEGER := 0;
BEGIN
    LOOP
        BEGIN
            LOCK TABLE thirdparty_oauth2_services, user_sessions
                IN ACCESS EXCLUSIVE MODE NOWAIT;
            EXIT;
        EXCEPTION WHEN lock_not_available THEN
            attempt := attempt + 1;
            IF attempt >= 40 THEN
                RAISE;
            END IF;
            PERFORM pg_sleep(0.25);
        END;
    END LOOP;

    ALTER TABLE thirdparty_oauth2_services
      ADD COLUMN client_identity_epoch BIGINT NOT NULL DEFAULT 0;

    CREATE TABLE service_client_identity_changes (
      service_id UUID NOT NULL REFERENCES thirdparty_oauth2_services(id) ON DELETE CASCADE,
      epoch      BIGINT NOT NULL CHECK (epoch > 0),
      client_id  TEXT NOT NULL CHECK (client_id <> ''),
      changed_at TIMESTAMPTZ NOT NULL,
      PRIMARY KEY (service_id, epoch)
    );

    ALTER TABLE user_sessions
      ADD COLUMN client_identity_epoch BIGINT NULL,
      ADD COLUMN client_id_invalidated_at TIMESTAMPTZ NULL;
END
$migration$;
```

`ADD COLUMN ... DEFAULT 0` is metadata-only in PostgreSQL 11 and later. `NOWAIT` never queues an
`ACCESS EXCLUSIVE` lock behind in-flight traffic, so live requests never wait behind the migration.
It fails on any open transaction that touches either table, not only a conflicting refresh. The
session sweep and proactive refresh hold a session row lock across each provider call, so a single
attempt fails often while they run (in a local measurement, 9 of 20 single attempts failed during a
sweep).
The loop therefore retries `NOWAIT` up to 40 times, 250 ms apart. Each failed attempt rolls back
only its own subtransaction, and an acquired lock stays with the migration transaction. After the
last attempt the migration fails with `lock_not_available` and changes nothing, but golang-migrate
marks version `059` dirty. Recovery is `migrate force 58` and a retry outside a sweep window
(`charts/agentic-identity-broker/README.md`).

**DOWN**

```sql
UPDATE user_sessions s
SET refresh_token_expires_at = COALESCE(s.client_id_invalidated_at, now())
WHERE s.refresh_token_expires_at IS NULL
  AND (s.client_id_invalidated_at IS NOT NULL OR <superseded expression from §3>);
DROP TABLE service_client_identity_changes;
ALTER TABLE user_sessions DROP COLUMN client_identity_epoch, DROP COLUMN client_id_invalidated_at;
ALTER TABLE thirdparty_oauth2_services DROP COLUMN client_identity_epoch;
```

`059` DOWN keeps rollback fail-closed (research §6). Writing `refresh_token_expires_at` on sessions
without an observed provider rejection is a rollback-only deviation from
`adrs/046-observed-refresh-token-rejection.md`, superseded in the new ADR; after DOWN, the previous
binary reports `refresh_rejected` for these sessions. It is a bulk write. Run it in a maintenance
window.

#### Migration `060_mark_mismatched_stored_sessions` (durable deployment-time marking)

**UP**

```sql
UPDATE user_sessions s
SET client_id_invalidated_at = now()
FROM thirdparty_oauth2_services svc
WHERE svc.id = s.service_id
  AND svc.credential_source = 'stored'
  AND (
    (s.upstream_client_id IS NOT NULL AND svc.client_id IS DISTINCT FROM s.upstream_client_id)
    OR (s.upstream_client_id IS NULL AND svc.credential_source_transitioned))
  AND s.client_id_invalidated_at IS NULL;
```

Runs after `059` releases its exclusive locks so only refreshes and reconnects of the rows it marks
can wait for the scan. It marks pre-existing mismatched sessions on stored services so
deployment-time invalidation is durable even if the client ID later changes to that value (FR-010).
It also marks pre-existing sessions without a recorded client ID on stored services that were
transitioned from file-based credentials, because their tokens may come from the previous file
client ID. Sessions without a recorded client ID on never-transitioned stored services stay usable.
No client ID is inferred (DB-002). Re-running UP is idempotent.


**DOWN**

```sql
-- Intentional no-op: keep client_id_invalidated_at intact so rollback stays fail-closed
-- until migration 059 DOWN folds invalidations into refresh_token_expires_at.
-- Re-applying 060 UP is idempotent.
SELECT 1;
```

### Adapter changes

| Location | Change |
|---|---|
| `providerColumns`, provider record and scan | Read `client_identity_epoch`. `Update` never writes it. |
| Provider `UpdateWithClientIdentityChange` | The existing `Update` transaction plus `client_identity_epoch = client_identity_epoch + 1` in the same `UPDATE` and one history `INSERT` with the returned epoch, before commit. Shares one private implementation with `Update`. Sets `entity.ClientIdentityEpoch`. |
| `userSessionColumns`, record, `recordToSession` | Add `client_identity_epoch`, `client_id_invalidated_at`, and the computed `ClientIdentitySuperseded`. |
| Insert, upsert, `CreateIfAbsent` | Write the session's epoch and `client_id_invalidated_at` (`NULL` for a new connection). |
| `WithLockedSession` | First statement: lock the row with `FOR UPDATE OF user_sessions`. Second statement, after the lock is held: read the session columns, the superseded projection, and the service's `version`, `credential_source`, and `canonical_id` into `ServiceBinding` (invariant 5). Default `READ COMMITTED` isolation. Writes the two persisted columns under invariant 2. |
| `usableSessionPredicate`, `listExpiringSessions*Query`, `countSessionsByExpiryQuery` (`refresh_usable`), summary projection | Add `client_id_invalidated_at IS NULL AND NOT (<superseded expression>)`. |

## 6. Validation rules from requirements

| Rule | Source |
|---|---|
| An Admin update that changes the effective stored client ID writes one epoch increment and one history row, in its transaction | FR-002, FR-003 |
| A rejected update (validation, `409`, `412`) writes neither | FR-004, US1.6 |
| A stored-to-filesystem transition writes neither | FR-003 |
| Rules (a)–(b) decide which sessions are superseded; sessions already on the new client stay usable | FR-002, US1.4, US1.7, US1.8 |
| A filesystem release or refresh with a different or absent Established Client ID persists the invalidation on that session only | FR-005, US2.5 |
| A failed client-ID file read invalidates nothing and releases nothing | FR-006, SR-002 |
| Sessions of other services, grants, permission sets, and agents are never written or affected | FR-014 |

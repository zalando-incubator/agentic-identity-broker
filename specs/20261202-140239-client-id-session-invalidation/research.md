# Research: Invalidate Sessions After a Service Client-ID Change

**Feature**: [spec.md](spec.md) | **Plan**: [plan.md](plan.md) | **Date**: 2026-12-08 (revised 2026-12-08)

Each section records a decision, its rationale, the alternatives, and the source evidence. All
source paths were read on 2026-12-08 on branch `jb/confident-pasteur-d7zqb3`, after the merge of
`main` at `a614e3d`.

**Revision**: The first version invalidated sessions with one transactional bulk `UPDATE` on
`user_sessions` at the Admin commit. Review rejected it because of lock coupling with in-flight
refreshes (§13). This version derives the invalidation from a **Client Identity Epoch** on the
service and an append-only history of client-ID changes. An Admin change writes one service row and
one history row, whatever the number of sessions.

## 1. Where the established client ID is recorded today

**Finding**: `storage.UserSession.UpstreamClientID *id.ClientID` (`internal/domain/storage/user_session.go`)
and column `user_sessions.upstream_client_id` (migration `040`) already hold the client ID that
established a session. `initiateOAuth2Flow` seals it in the state JWE only when
`credentialSourceEligible(service)` is true, that is, for shared-secret, non-CIMD, non-Google
services (`internal/domain/oauth2session/credentials.go`). `createSession` copies the sealed value
into the session. Refresh never changes it. Both adapters keep it unchanged unless the callback
generation changes (`WithLockedSession` in `internal/adapters/storage/{postgres,memory}/user_session.go`).

**Decision**: Reuse `UpstreamClientID` as the **Established Client ID**. Seal it for every service
kind (FR-001). Extend the existing initiation-to-exchange and session-to-refresh identity comparison
in `selectCredentials` to every kind. Keep the ADR 041 legacy rule: a session with no recorded
client ID stays usable on a stored service whose `credential_source_transitioned` marker is false
and whose client ID has not changed since.

**Rationale**: The column, the JWE claim, the persistence rule, and the comparison already exist.
A second identity field would compete with them (Code Style, "Extend, do not duplicate").

**Alternatives considered**: A new `established_client_id` column. Rejected: it duplicates
`upstream_client_id` and needs a backfill that DB-002 forbids.

## 2. The effective client ID of each service kind

**Finding**: For stored services, `thirdparty_oauth2_services.client_id` already holds the effective
client ID of every kind. CIMD services store the derived `model.CIMDClientID(publicURL, serviceID)`
there (`internal/domain/thirdparty/service.go`, `Create` and `Update`).
`VerifyCIMDServiceIdentities` stops startup when the stored value differs from the derived value.
Google-flavor and static public services store the operator's `client_id`. Filesystem services
store no client ID (`validateCredentialSource`). Their client ID is the current content of the
bound `client_id_file`.

**Decision**: Define the effective client ID as follows:

| Credential source | Effective client ID |
|---|---|
| `stored` (shared-secret, public, Google, CIMD, discovered static or DCR) | `client_id` column after the update |
| `filesystem` | Current `ReadClientID(binding.ClientIDFile)` value, known only at use |

**Rationale**: A `static`↔`cimd` switch already changes the stored `client_id`, so one comparison of
the stored value covers FR-003 without kind-specific branches.

## 3. Recording an Admin API client-ID change

**Finding**: `ThirdpartyOAuth2ProviderService.Update` reads the persisted entity in `prepareUpdate`.
It always passes a version to `repo.Update`: the `If-Match` version, or `persisted.Version`. The
PostgreSQL adapter locks the service row (`SELECT ... FOR UPDATE`) and checks the version in one
transaction (`internal/adapters/storage/postgres/thirdparty_provider.go`).

**Decision**: The domain decides, and the adapter records the change on the service only.

- A new pure function `model.EffectiveClientIDChange(previous, proposed)` returns the new stored
  client ID and `true` when the effective client ID changes at commit:

  | Previous source | Proposed source | Result |
  |---|---|---|
  | stored | stored | `true` when `previous.ClientID != proposed.ClientID` |
  | filesystem | stored | `true` |
  | stored or filesystem | filesystem | `false` (no file read at commit, FR-003) |

- When the result is `true`, the service calls the new port method
  `UpdateWithClientIdentityChange(ctx, entity, expectedVersion, current, changedAt)`. In the existing
  update transaction, the adapter increments `thirdparty_oauth2_services.client_identity_epoch` and
  inserts one row `(service_id, new epoch, current, changedAt)` into
  `service_client_identity_changes`. It writes no session row.
- Otherwise the service calls the unchanged `Update`, which never touches the epoch.
- The service requires `expectedVersion == basis.Version`, where `basis` is the persisted entity
  that the decision used. A mismatch returns the existing storage Conflict before the repository
  call.

**Rationale**: The decision is domain logic (Principle VI). The version check makes the persisted
read the exact state that the transaction replaces. The commit takes only the service row lock that
the update already takes, so it never waits for a session (§13).

**Alternatives considered**:

- Bulk `UPDATE user_sessions` in the same transaction. Rejected (§13).
- Compare previous and proposed values in the adapter under the row lock. Rejected: domain logic
  leakage.
- A transient flag on `ThirdpartyOAuth2ProviderEntity`, like `ClearCanonicalID`. Rejected: a
  security-relevant instruction on a shared entity can leak into other `Update` callers, for example
  `service_account_service.go`.

## 4. Deriving the invalidation

**Decision**: A session is **client-identity superseded** when any of these is true:

| Rule | Condition | Covers |
|---|---|---|
| (a) Current mismatch | Service source is `stored`, the session has an Established Client ID, and it differs from the stored `client_id` | US1.1–US1.3, US1.7 (A sessions), sessions that a pre-feature change already left behind |
| (b) Legacy after transition | Service source is `stored`, the session has no Established Client ID, and the service's `credential_source_transitioned` is true | ADR 041 `identity_missing` on a stored service. A filesystem service is excluded, so a stored-to-filesystem commit invalidates nothing (FR-003); FR-005 handles its sessions at first use. |
| (c) Departure since establishment | A history row of the service has `epoch > session epoch` (a missing session epoch counts as 0) and a `client_id` that differs from the Established Client ID (a missing one differs from every value) | US1.4, US1.8, filesystem-to-stored transitions |

A session is unusable when it is superseded **or** has a persisted `client_id_invalidated_at` from
detection at use (§5).

Rule (c) keeps US1.7 and US1.8 apart. A session on B before an A→B change has only a history row for
B after its epoch, so it stays usable. A session on A survives no A→B→A sequence, because the B row
lies after its epoch.

**Session epoch**: A new session records the `client_identity_epoch` of the service entity that the
callback used for the code exchange. That entity also supplied the client ID that the callback
compared with the sealed one (ADR 041). If a change commits between that read and the session write,
the session gets the older epoch and rule (a) or (c) supersedes it at once. That outcome is
conservative and correct: its tokens came from the old client.

**Where the rule runs**:

- The repositories compute it on every session read, so every existing caller of
  `RequiresReauthentication()` sees it without code changes: consent check, consent listing, consent
  submission, session list and detail, sweep, health metrics. PostgreSQL adds a correlated subquery
  to the session column list and to the usability predicates. The memory adapter evaluates the Go
  rule against the bound provider repository, which it already reads for the issuer guard.
- `storage.ClientIdentitySuperseded(...)` holds the Go rule. The SQL expression is its projection,
  as `usableSessionPredicate` is the projection of `RequiresReauthentication` today. A parity test
  runs one table through both.
- PostgreSQL's locked read uses `FOR UPDATE OF user_sessions`. The service and history rows are read
  in subqueries and are never locked by a session operation.

**Rationale**: The Admin write stays constant-size, and the state survives restarts, replicas, and
reverts (FR-010) because it derives from durable, append-only data.

**Alternatives considered**:

- Epoch only (a session is superseded when its epoch is below the service epoch). Rejected by the
  user on 2026-12-08: it would also invalidate sessions that already use the new client ID, which
  contradicts US1.7.
- Compare only the current client ID. Rejected: a revert would re-enable sessions (US1.8).
- Asynchronous batch invalidation after the commit. Rejected: reads would still need a check until
  the batch finishes, so it adds a job without removing the read-time rule.

## 5. Detecting a file client-ID change at use (FR-005–FR-007)

**Finding**: Token release (`GetValidAccessToken`) does not read the provider entity or the
credential files. Refresh reads both files with `ReadPair` and fails with `identity_mismatch` or
`identity_missing` but does not persist the result. `tokenexchange.Service` already holds the
resolved `*model.ThirdpartyOAuth2ProviderEntity` when it calls `GetValidAccessToken(ctx, principal, service.ID)`.

**Decision**:

- Add `GetValidAccessTokenForService(ctx, principal, service)`. Token exchange passes its resolved
  entity, so no second service read occurs. `GetValidAccessToken(ctx, principal, serviceID)` reads
  the entity and delegates.
- Release steps, after the session read and before decryption:
  1. A superseded session or a persisted invalidation returns `client_id_invalidated`.
  2. For a `filesystem` service: one `ReadClientID` call (no secret read). A read failure returns
     the existing `credential_source_unavailable` failure and changes nothing (FR-006). A
     difference, or no Established Client ID, persists `client_id_invalidated_at` on that session and
     returns `client_id_invalidated`.
  3. Otherwise release continues.
- Refresh: an `identity_mismatch` or `identity_missing` result from `selectCredentials` persists
  `client_id_invalidated_at` in the same locked callback, in the way that `refreshLockedSession`
  already records a refresh rejection.
- The persisted write happens in `WithLockedSession` only when the locked row has the same callback
  generation as the compared row. A reconnect in between keeps the new session.

**Rationale**: A file change has no Admin write to record, so detection stays per session and per
use, as the spec assumes. The write touches one row. The edge case "file changes back before first
use" keeps its specified result, because nothing records a file change that no session observed.

**Alternatives considered**: Record a file change as a history row when one session observes it.
Rejected: it would invalidate other sessions that never observed the change, which contradicts the
spec's edge case. A file watcher. Rejected by the spec.

## 6. Durable state and migration (FR-010, DB-001)

**Decision**: Atomic migration `054_client_identity_epoch`:

| Object | Change |
|---|---|
| `thirdparty_oauth2_services.client_identity_epoch` | `BIGINT NOT NULL DEFAULT 0`. Incremented only by `UpdateWithClientIdentityChange`. |
| `service_client_identity_changes` | New table: `service_id UUID` (FK, `ON DELETE CASCADE`), `epoch BIGINT CHECK (epoch > 0)`, `client_id TEXT NOT NULL`, `changed_at TIMESTAMPTZ NOT NULL`, primary key `(service_id, epoch)`. Append-only. |
| `user_sessions.client_identity_epoch` | `BIGINT NULL`. Set on every new connection and reconnect. `NULL` on existing rows means 0. |
| `user_sessions.client_id_invalidated_at` | `TIMESTAMPTZ NULL`. Persisted invalidation from detection at use. Cleared only by a new callback generation. |

No backfill and no client-ID inference (DB-002). Existing services start at epoch 0 with no history.
The history primary key serves rule (c). It needs no other index. The table grows by one row per
effective client-ID change. The feature does not prune it.

**Deployment consequence**: Rule (a) applies at once to existing sessions whose Established Client
ID already differs from the stored client ID. Today those sessions fail at refresh but still release
a valid access token. After deployment they release nothing. This follows the feature's intent. The
ADR and the release notes state it.

**DOWN**: In one transaction, copy the unusable state into `refresh_token_expires_at` where that
column is null: `client_id_invalidated_at` when set, otherwise the time of the migration for a
superseded session. Then drop the table and the three columns. The previous release treats such a
session as a refresh rejection: it releases no token and sends no refresh. DOWN is a bulk write.
Run it in a maintenance window. It does not delete sessions.

**Alternatives considered**: Reuse `refresh_token_expires_at` for the persisted part, as ADR 046 did.
Rejected: it would report `refresh_rejected` instead of `credential_identity_changed` (FR-009), and
it would break the glossary meaning of **Refresh Rejection**.

## 7. Usability projections and reads

**Finding**: Usability is computed in `storage.RequiresReauthentication(accessExpiry, refreshRejected, hasRefreshToken)`
and its SQL projection `usableSessionPredicate`. `CanRefresh()` gates the background refresh.
`listExpiringSessions*Query` and `countSessionsByExpiryQuery` filter on
`refresh_token_expires_at IS NULL`. No session query joins the services table today.

**Decision**:

- `UserSession` gets two read-only fields that repositories fill on every read:
  `ClientIdentitySuperseded bool` and `ServiceClientIdentityEpoch int64` (the service epoch that the
  read saw). Neither is persisted on the session row.
- `RequiresReauthentication()` and `CanRefresh()` treat a superseded or persisted-invalidated session
  as unusable. The package function gains one `clientIDInvalidated` parameter for metadata
  projections.
- SQL: `userSessionColumns` adds the two computed values. `usableSessionPredicate`, both expiring
  queries, and the `refresh_usable` expression add
  `client_id_invalidated_at IS NULL AND NOT (<superseded expression>)`.

**Cost**: Each session read adds a primary-key lookup on the service and a primary-key range probe on
the history table, inside the same statement. The health query evaluates both per session row, which
is acceptable for its scheduled cadence.

## 8. Token release ordering (FR-002, SR-004, Edge Cases)

**Decision**:

- `GetValidAccessTokenForService` evaluates §5 on the session that it reads. That read starts after
  the request starts, so it sees every change committed before the Admin response.
- A request can join a refresh flight that another request started before a change. After the
  flight returns, the request compares its own entity's `ClientIdentityEpoch` with the flight
  session's `ServiceClientIdentityEpoch`. When the request's epoch is greater, it re-reads the session
  and re-evaluates before it decrypts anything.
- A refresh that is in progress when a change commits can store tokens. The derived rule makes the
  session unusable for every later read, so those tokens are never released after the Admin response.
  The refresh's locked callback also checks the superseded value that its locked read computed, so a
  refresh that starts after the commit sends no provider request.

**Rationale**: No ordering depends on session locks, so the Admin commit and refreshes do not block
each other.

## 9. Diagnostics and telemetry (FR-009, FR-015, SR-003)

**Finding**: `tokenexchange.sessionDiagnostic` maps `credential_source_unavailable` with reason
`identity_mismatch` or `identity_missing` to `credential_identity_changed`, outcome
`reauth_required`, which yields `invalid_grant` with the ADR 044 `error_uri`. Background refresh
and the sweep add `failure_detail` to their failure counters.

**Decision**:

- New `oauth2session.DetailClientIDInvalidated = "client_id_invalidated"`, kind `session`, with
  sentinel `ErrClientIDInvalidated` joined with `ErrReauthenticationRequired`.
- `sessionDiagnostic` maps it to the existing `credential_identity_changed`. The HTTP response,
  outcome, and recovery do not change (API-003).
- The background refresh and the sweep skip an unusable session at lock time and count nothing, as
  they do for a recorded rejection. When a background refresh detects a file change, the counter
  records `failure_detail="client_id_invalidated"`, a new value of an existing attribute.
- Audit: the Admin path keeps the existing `service.thirdparty.provider_updated`,
  `cimd_*_service_updated`, and discovery records. Detection at use keeps the existing
  `session.oauth2.credential_source_failed` record with reason `identity_mismatch` or
  `identity_missing` and adds the operation value `token_release`. No new event, span, metric, or
  count (FR-015).

**Rationale**: Reporting an Admin-driven invalidation as `credential_source_unavailable` would
classify a routine rotation as an infrastructure failure on dashboards and alerts.

## 10. ExtProc window (FR-016)

**Finding**: `docs/reference/extproc-token-cache.md` states that a non-transient broker error with
`error_uri` replaces the entry with a five-second re-authentication error, and that stale fallback
rejects such errors. A cached token stays in use until its `expiresAt`, which `cache.max_ttl` caps.

**Decision**: No ExtProc code change. Add one paragraph to that page that names a service
client-ID change as a case in which a cached provider token stays in use until its fresh-cache
expiry, at most `cache.max_ttl`.

## 11. ADR

**Decision**: New ADR `adrs/<UTC creation stamp>-client-id-session-invalidation.md`, accepted in the
same PR (Principle II). It records:

- client-ID recording for every kind;
- the Client Identity Epoch, the change history, and the derived rules (a)–(c);
- the check before release and the persisted invalidation from detection at use;
- the new session detail;
- the deployment consequence and the DOWN fold-in (§6);
- the rejected bulk-update design and its reasons (§13).

It amends `adrs/041-oauth2-client-secret-file-overrides.md` and extends
`adrs/046-observed-refresh-token-rejection.md` with a second reauthentication cause. It does not
change `adrs/044-service-specific-session-recovery-url.md`. ADR 041 gains inline
`> **Amended by ...:**` blockquotes at its "Three operation boundaries and established identity" and
legacy-identity paragraphs, which follows the practice in `adrs/012-encryption-layer-separation.md`.

## 12. API descriptions

**Decision**: Description-only changes (API-001, API-002). The End-User
`UserSessionSummary.requires_reauthentication` description names client-ID invalidation. The Admin
`PUT /api/services/{service-id}` description gains the change matrix from
[contracts/session-invalidation.md](contracts/session-invalidation.md) §1. Both documents take a
patch version increase: End-User 2.0.0 → 2.0.1, Admin 3.1.0 → 3.1.1. Maintainer confirmation of
the wording and the versions is a blocking Phase 2 precondition (Principles IV, X).

## 13. Why not a bulk session update at the Admin commit

The first design ran `UPDATE user_sessions ... WHERE service_id = $1 AND upstream_client_id IS DISTINCT FROM $2`
in the service-update transaction. Row count is not the problem: a few thousand rows take tens of
milliseconds. The problem is lock coupling:

| Issue | Evidence |
|---|---|
| A refresh holds its session row `FOR UPDATE` across the provider HTTP call and its retries, so the bulk update waits for every locked row it reaches. With proactive refresh, some rows are almost always locked. | `WithLockedSession` in `internal/adapters/storage/postgres/user_session.go`; ADR 038 |
| The provider update runs under `storage.timeouts.write`, at most 10 s (validator cap, `configs/config.prod.yaml`). One slow provider refresh can make the rotation fail and roll back. A rotation that fails while the provider is slow is a liveness failure at incident time. | `internal/config/validator.go`; `PostgresThirdpartyOAuth2ProviderRepository.Update` |
| The service row stays `FOR UPDATE` during the wait. Every new connection for the service waits, because the session insert takes `FOR SHARE OF service`. | `postgres/user_session.go` insert query |
| Refreshes of rows that the update already locked wait for its commit. | PostgreSQL row-lock semantics |
| `SKIP LOCKED` leaves sessions valid. `lock_timeout` with retries can starve. A shorter refresh lock changes ADR 038. | — |

The derived design removes every session lock from the Admin path. It moves the cost to session
reads (§7), and it makes the DOWN migration a planned bulk write (§6).

## 14. Spec points that need no clarification

- "Sessions without a recorded client ID" in US1.4 includes every service kind, because FR-001 is
  new. The migration does not backfill (DB-002).
- FR-002 says that the update and the invalidation commit together. The epoch and history row commit
  with the update, and the invalidation derives from them, so every request that starts after the
  update response observes it.
- US2.3 says the session "is not invalidated". The release check writes nothing when the read fails.
- The "consent screen" in US3.4 is the broker's agent consent screen. It reads
  `ListActiveServiceIDsByPrincipal`, which §7 covers.

# Research: Invalidate Sessions After a Service Client-ID Change

**Feature**: [spec.md](spec.md) | **Plan**: [plan.md](plan.md) | **Date**: 2026-12-08

Each section records a decision, its rationale, the alternatives, and the source evidence. All
source paths were read on 2026-12-08 on branch `jb/confident-pasteur-d7zqb3`.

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
client ID stays usable on a stored service whose `credential_source_transitioned` marker is false.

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

## 3. Detecting an Admin API client-ID change

**Finding**: `ThirdpartyOAuth2ProviderService.Update` reads the persisted entity in `prepareUpdate`.
It always passes a version to `repo.Update`: the `If-Match` version, or `persisted.Version`. The
PostgreSQL adapter locks the service row (`SELECT ... FOR UPDATE`) and checks the version. It
already queries `user_sessions` in the same transaction for the issuer and resource guards
(`internal/adapters/storage/postgres/thirdparty_provider.go`). The memory adapter reaches the
session repository through `WithUserSessionRepository`.

**Decision**: The domain decides. A new pure function
`model.EffectiveClientIDChange(previous, proposed)` returns the new stored client ID and `true` when
sessions must be compared at commit:

| Previous source | Proposed source | Result |
|---|---|---|
| stored | stored | `true` when `previous.ClientID != proposed.ClientID` |
| filesystem | stored | `true` (sessions with any other or no recorded client ID are invalidated) |
| stored or filesystem | filesystem | `false` (no file read at commit, FR-003) |

When the result is `true`, the service calls the new port method
`UpdateAndInvalidateSessions(ctx, entity, expectedVersion, current, at)`. Otherwise it calls the
unchanged `Update`. The service requires `expectedVersion == basis.Version`, where `basis` is the
persisted entity that the decision used. A mismatch returns the existing `412` conflict before the
repository call.

**Rationale**: The decision is domain logic (Principle VI). The version check makes the persisted
read the exact state that the transaction replaces, so the adapter needs no kind knowledge.
Today the version check already fails such a request in almost every case. The new check closes
the narrow window in which an `If-Match` value newer than the domain read could succeed.

**Alternatives considered**:

- Compare previous and proposed values in the adapter under the row lock. Rejected: the adapter
  would need the effective-client-ID rules, which is domain logic leakage.
- A transient flag on `ThirdpartyOAuth2ProviderEntity`, like `ClearCanonicalID`. Rejected: a
  security-relevant instruction on a shared entity can leak into other `Update` callers, for example
  `service_account_service.go`, which copies a persisted entity.
- Add a parameter to `Update`. Rejected: it changes every caller and mock for a case that most
  calls do not have. A separate method also makes every invalidating write easy to find.

## 4. Atomicity with token release and in-flight refresh (FR-002, Edge Cases)

**Finding**: Refresh and reconnect run inside `WithLockedSession`. PostgreSQL holds
`SELECT ... FOR UPDATE` on the session row from the read through the provider call to the commit.
The refresh reads the provider entity before it takes the lock (`getRefreshProvider`).

**Decision**:

- PostgreSQL: `UpdateAndInvalidateSessions` runs
  `UPDATE user_sessions SET client_id_invalidated_at = $at, updated_at = $at WHERE service_id = $1 AND client_id_invalidated_at IS NULL AND upstream_client_id IS DISTINCT FROM $current`
  in the service-update transaction, after the version-checked service `UPDATE`. A row that a
  refresh holds blocks the statement until the refresh commits. PostgreSQL then re-evaluates the
  predicate on the new row version. A refresh keeps `upstream_client_id`, so the row is invalidated.
- Every `WithLockedSession` callback that can release or refresh checks `ClientIDInvalidated()`
  first, under the lock. A refresh that takes the lock after the update commits stops before the
  provider call.
- `GetValidAccessToken` checks the invalidation on the session that the flight returns, before it
  decrypts the token (SR-004).
- Memory: `UpdateAndInvalidateSessions` validates every condition first, then invalidates the
  sessions, then writes the service, under the provider lock and the shared `issuerSessionGate`.
  `WithLockedSession` keeps a stored invalidation when the callback generation is unchanged, as it
  already does for `UpstreamClientID`, and returns the merged session.

**Rationale**: The lock order is service row, then session rows, in both paths. Refresh never takes
the service row lock, so the two cannot deadlock. A token request that starts after the update
response reads the committed invalidation.

**Consequence**: An Admin update can wait for one provider refresh call per affected session that
is in flight. The existing refresh timeout bounds that wait.

## 5. Detecting a file client-ID change at use (FR-005–FR-007)

**Finding**: Token release (`GetValidAccessToken`) does not read the provider entity or the
credential files. Refresh reads both files with `ReadPair` and fails with `identity_mismatch` or
`identity_missing` but does not persist the result. `tokenexchange.Service` already holds the
resolved `*model.ThirdpartyOAuth2ProviderEntity` when it calls `GetValidAccessToken(ctx, principal, service.ID)`.

**Decision**:

- Add `GetValidAccessTokenForService(ctx, principal, service)`. Token exchange passes its resolved
  entity, so no second service read occurs. `GetValidAccessToken(ctx, principal, serviceID)` reads
  the entity and delegates.
- Release check, after the session read and before decryption:
  1. A recorded invalidation returns `client_id_invalidated`.
  2. For a `filesystem` service: one `ReadClientID` call (no secret read). A read failure returns
     the existing `credential_source_unavailable` failure and changes nothing (FR-006). A
     difference, or no recorded client ID, persists the invalidation and returns
     `client_id_invalidated`.
  3. For a `stored` service with `credential_source_transitioned` true and no recorded client ID:
     persist the invalidation, as ADR 041 already treats that session as `identity_missing`.
  4. Otherwise release continues. A stored service needs no comparison at release, because the
     Admin path already persisted any change (section 3).
- Refresh: an `identity_mismatch` or `identity_missing` result from `selectCredentials` persists
  the invalidation in the same locked callback, in the way that `refreshLockedSession` already
  records a refresh rejection.
- The invalidation is written in `WithLockedSession` only when the locked row has the same callback
  generation as the row that was compared. A reconnect between the read and the write therefore
  keeps the new session.

**Rationale**: The file is read anew for each release, as the spec assumes. The stored path does
not compare with a possibly stale entity. That comparison could invalidate a session that the user
reconnected with the new client after the entity read.

**Alternatives considered**: A file watcher. Rejected by the spec: the broker detects at use and
does not watch files. Compare stored services at release too. Rejected for the stale-entity reason
above.

## 6. Durable invalidation state (FR-010, DB-001)

**Decision**: New nullable column `user_sessions.client_id_invalidated_at TIMESTAMPTZ` and domain
field `UserSession.ClientIDInvalidatedAt *time.Time`, added by atomic migration
`054_user_session_client_id_invalidation`. Only a new callback generation clears it. The column
needs no index: the Admin statement filters on `idx_user_sessions_service_id`.

**Alternatives considered**:

- Reuse `refresh_token_expires_at`, as ADR 046 did for the refresh rejection. Rejected: it would
  report `refresh_rejected` instead of `credential_identity_changed` (FR-009) and would break the
  glossary meaning of **Refresh Rejection** as an observed provider answer.
- Delete invalidated sessions. Rejected: US2.2, US3.3, and FR-011 require that the session stays
  listed with `requires_reauthentication: true`.
- An enum reason column. Rejected: one cause exists. A timestamp matches `RefreshRejectedAt`.

**DOWN**: Copy `client_id_invalidated_at` into `refresh_token_expires_at` where that column is
null, then drop the column, in one transaction. The previous release treats such a session as a
refresh rejection: it releases no token and sends no refresh, so rollback stays fail-closed. DOWN
does not delete sessions.

## 7. Usability projections and reads

**Finding**: Usability is computed in `storage.RequiresReauthentication(accessExpiry, refreshRejected, hasRefreshToken)`
and its SQL projection `usableSessionPredicate`. `CanRefresh()` gates the background refresh.
`listExpiringSessions*Query` and `countSessionsByExpiryQuery` filter on
`refresh_token_expires_at IS NULL`. The consent check (`internal/domain/consent/check.go`), consent
listing (`ListActiveServiceIDsByPrincipal`), consent submission (`ListActiveByPrincipal`), and the
session list use these functions.

**Decision**: Add the invalidation to `RequiresReauthentication` (Go function and method),
`CanRefresh`, `usableSessionPredicate`, both expiring-session queries, the `refresh_usable`
expression, the summary projection, and the memory equivalents. The consent and impersonation
checks then report `consent_*_session_unusable` without code changes (US3.4, FR-012).

## 8. Diagnostics and telemetry (FR-009, FR-015, SR-003)

**Finding**: `tokenexchange.sessionDiagnostic` maps `credential_source_unavailable` with reason
`identity_mismatch` or `identity_missing` to `credential_identity_changed`, outcome
`reauth_required`, which yields `invalid_grant` with the ADR 044 `error_uri`. Background refresh
and the sweep add `failure_detail` to their failure counters.

**Decision**:

- New `oauth2session.DetailClientIDInvalidated = "client_id_invalidated"`, kind `session`, with
  sentinel `ErrClientIDInvalidated` joined with `ErrReauthenticationRequired`.
- `sessionDiagnostic` maps it to the existing `credential_identity_changed`. The HTTP response,
  outcome, and recovery do not change (API-003).
- The background refresh and the sweep skip an invalidated session at lock time and count nothing,
  as they do for a recorded rejection. When a background refresh detects a file change, the counter
  records `failure_detail="client_id_invalidated"`, a new value of an existing attribute.
- Audit: the Admin path keeps the existing `service.thirdparty.provider_updated`,
  `cimd_*_service_updated`, and discovery records. Detection at use keeps the existing
  `session.oauth2.credential_source_failed` record with reason `identity_mismatch` or
  `identity_missing` and adds the operation value `token_release`. No new event, span, metric, or
  count (FR-015).

**Rationale**: Reporting an Admin-driven invalidation as `credential_source_unavailable` would
classify a routine rotation as an infrastructure failure on dashboards and alerts.

## 9. ExtProc window (FR-016)

**Finding**: `docs/reference/extproc-token-cache.md` states that a non-transient broker error with
`error_uri` replaces the entry with a five-second re-authentication error, and that stale fallback
rejects such errors. A cached token stays in use until its `expiresAt`, which `cache.max_ttl` caps.

**Decision**: No ExtProc code change. Add one paragraph to that page that names a service
client-ID change as a case in which a cached provider token stays in use until its fresh-cache
expiry, at most `cache.max_ttl`.

## 10. ADR

**Decision**: New ADR `adrs/<UTC creation stamp>-client-id-session-invalidation.md`, accepted in the
same PR (Principle II). It amends `adrs/041-oauth2-client-secret-file-overrides.md` in four points:
client-ID recording for every kind, the check before release, persisted invalidation (including for
sessions without a recorded client ID on change), and the new session detail. It records the
DOWN fold-in of section 6. It extends `adrs/046-observed-refresh-token-rejection.md` with a second
durable reauthentication cause. It does not change `adrs/044-service-specific-session-recovery-url.md`.
The ADR does not supersede ADR 041 as a whole. ADR 041 gains inline `> **Amended by ...:**`
blockquotes at its "Three operation boundaries and established identity" and legacy-identity
paragraphs, which follows the practice in `adrs/012-encryption-layer-separation.md`.

## 11. API descriptions

**Decision**: Description-only changes (API-001, API-002). The End-User
`UserSessionSummary.requires_reauthentication` description names client-ID invalidation. The Admin
`PUT /api/services/{service-id}` description gains the change matrix from
[contracts/session-invalidation.md](contracts/session-invalidation.md) §1. Both documents take a
patch version increase: End-User 2.0.0 → 2.0.1, Admin 3.1.0 → 3.1.1. Maintainer confirmation of
the wording and the versions is a blocking Phase 2 precondition (Principles IV, X).

## 12. Spec points that need no clarification

- "Sessions without a recorded client ID" in US1.4 includes every service kind, because FR-001 is
  new. The migration does not backfill (DB-002).
- US2.3 says the session "is not invalidated". The release check writes nothing when the read fails.
- The "consent screen" in US3.4 is the broker's agent consent screen. It reads
  `ListActiveServiceIDsByPrincipal`, which section 7 covers.

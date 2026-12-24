# Research: Invalidate Sessions After a Service Client-ID Change

**Feature**: [spec.md](spec.md) | **Plan**: [plan.md](plan.md) | **Date**: 2026-12-08

Each section records a decision, its rationale, the alternatives, and the source evidence.

## 1. Where the established client ID is recorded today

**Finding**: `storage.UserSession.UpstreamClientID *id.ClientID` (`internal/domain/storage/user_session.go`)
and column `user_sessions.upstream_client_id` (migration `040`) already hold the client ID that
established a session. `initiateOAuth2Flow` seals it in the state JWE only when
`credentialSourceEligible(service)` is true, that is, for shared-secret, non-CIMD, non-Google
services (`internal/domain/oauth2session/credentials.go`). `createSession` copies the sealed value
into the session. Refresh never changes it. The PostgreSQL adapter keeps it unchanged unless the callback
generation changes (`WithLockedSession` in `internal/adapters/storage/postgres/user_session.go`).

**Decision**: Reuse `UpstreamClientID` as the **Established Client ID** on `UserSession`. In the authorization state JWE, keep sealing the full `UpstreamClientID`, and nothing more, for the
kinds that `credentialSourceEligible` seals today: their state tokens do not grow, and a callback
that a previous-release pod serves during a rollout or an image-only rollback still finds the
identity (§6). For the other kinds, seal a fixed-size SHA-256 digest (`UpstreamClientIDHash`) of the
initiating client ID (FR-001), so long static/DCR public client IDs (which
`migrations/048_widen_thirdparty_client_id` widened to `TEXT` and which today are not sealed) never
push the compact JWE past `maxProviderStateBytes` (6,000 bytes). At callback, compare the sealed
full ID, or the sealed digest with the digest of the client ID used for code exchange. Record on
`UserSession.UpstreamClientID` the client ID that the successful exchange used: `selectCredentials`
returns it, and for a filesystem service it is the file value read for that exchange, because a
filesystem entity carries no `ClientID` (`thirdparty_provider_record.go`). Extend the
session-to-refresh identity comparison in `selectCredentials` to every kind. Keep the `041-oauth2-client-secret-file-overrides`
legacy rule: a session with no recorded client ID stays usable on a stored service whose
`credential_source_transitioned` marker is false and whose client ID has not changed since.

**Rationale**: The session column, the persistence rule, and the comparison already exist, while a
fixed-size digest in the JWE avoids regressing login for services with multi-kilobyte public client
IDs. Sealing one claim per kind keeps existing state tokens at their current size, so a long redirect or consent continuation that fits today still fits. The previous release decodes state claims with `json.Unmarshal` into a struct, so it reads the full `upstream_client_id` that eligible kinds keep sealing and ignores the digest claim of the other kinds.

**Alternative considered**: Seal only the digest for every kind. Rejected: a previous-release pod
reads only `upstream_client_id`, so a callback it serves for a state minted by this release would
see no identity. It would fail with `identity_missing` on filesystem and transitioned services and
create a session without a client ID on other stored services. Seal the digest next to the full ID
for the kinds sealed today. Rejected: it grows existing state tokens, so a flow near the 6,000-byte
limit today could fail.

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

**Rationale**: A `static`↔`cimd` switch changes the stored `client_id` whenever the static client ID
differs from the derived CIMD URL, so one comparison of the stored value covers FR-003 without
kind-specific branches; if a static client already used the derived CIMD URL, the stored value is
unchanged and no session is invalidated.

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
  security-relevant instruction on a shared entity can leak into other `Update` callers.

## 4. Deriving the invalidation

**Decision**: A session is **client-identity superseded** when any of these is true:

| Rule | Condition | Covers |
|---|---|---|
| (a) Current mismatch | Service source is `stored`, the session has an Established Client ID, and it differs from the stored `client_id` | US1.1–US1.3, US1.7 (A sessions) |
| (b) Departure since establishment | A history row of the service has `epoch > session epoch` (a missing session epoch counts as 0) and a `client_id` that differs from the Established Client ID (a missing one differs from every value) | US1.4, US1.8, filesystem-to-stored transitions |

Neither rule supersedes a legacy session without an Established Client ID on a previously
transitioned stored service until an Admin client-ID change writes a history row. Migration `063` UP
marks these sessions at deployment (§6), because their tokens may come from the previous file client
ID.

A session is unusable when it is superseded **or** has a persisted `client_id_invalidated_at` from
detection at use (§5) or migration `063` UP (§6).

Rule (b) keeps US1.7 and US1.8 apart. A session on B (for example, established under a `filesystem`
source before a `filesystem → stored` transition to B) has only a history row for B after its epoch,
so it stays usable. A session on A survives no A→B→A sequence, because the B row lies after its epoch.
**Session epoch**: A new session records the `client_identity_epoch` of the service entity that the
callback used for the code exchange. That entity also supplied the client ID that the callback
compared with the sealed one (`041-oauth2-client-secret-file-overrides`). If a change commits between that read and the session write,
the session gets the older epoch and rule (a) or (b) supersedes it at once. That outcome is
conservative and correct: its tokens came from the old client.

**Where the rule runs**:

- The repositories compute it on every session read, so every existing caller of
  `RequiresReauthentication()` sees it without code changes: consent check, consent listing, consent
  submission, session list and detail, sweep, health metrics. PostgreSQL adds a correlated subquery
  to the session column list and to the usability predicates. Domain unit tests use focused port fakes.
- `storage.ClientIdentitySuperseded(...)` holds the Go rule. The SQL expression is its projection,
  as `usableSessionPredicate` is the projection of `RequiresReauthentication` today. A parity test
  runs one table through both.
- PostgreSQL's locked read uses `FOR UPDATE OF user_sessions`. The service and history rows are read
  in subqueries and are never locked by locked session reads or refreshes (session inserts keep `FOR SHARE OF service`).
- The locked read takes the row lock and computes `ClientIdentitySuperseded` in two statements. A
  `SELECT ... FOR UPDATE` evaluates its subqueries with the snapshot taken when the statement
  started, before it waited for the row lock. A refresh queued behind another refresh while an Admin
  change commits would therefore see the session as not superseded and send one provider refresh
  with the old client (a local reproduction showed `superseded=false` for the queued read and
  `true` for a fresh read). The first statement locks the row. The second statement, which starts
  after the lock is held, reads the session with the superseded projection. Under the default `READ
  COMMITTED` isolation, the second statement sees every change committed before it started. The
  transaction must not use `REPEATABLE READ` or `SERIALIZABLE`, which would reuse the first
  snapshot.

**Rationale**: The Admin write stays constant-size, and the state survives restarts, replicas, and
reverts (FR-010) because it derives from durable, append-only data.

**Alternatives considered**:

- Epoch only (a session is superseded when its epoch is below the service epoch). Rejected: it would
  also invalidate sessions that already use the new client ID, which contradicts US1.7.
- Compare only the current client ID. Rejected: a revert would re-enable sessions (US1.8).
- Asynchronous batch invalidation after the commit. Rejected: reads would still need a check until
  the batch finishes, so it adds a job without removing the read-time rule.
- Bounded state instead of the history scan: the service keeps the latest change epoch `E`, the
  latest recorded ID `L` (kept across filesystem intervals), and the latest epoch `D` whose ID
  differed from `L`; rule (b) becomes `s < D OR (s < E AND established IS DISTINCT FROM L)` for a
  session epoch `s` (null as 0). A review comparison matched the history scan on 334,612 cases
  (0–8 changes over three IDs, every session epoch, a missing or known ID). Not adopted: the
  history grows by one row per client-ID change, rule (b) reads it with a primary-key range probe,
  and the scan states the rule directly, which keeps the ADR and the parity test simple. The
  bounded form remains a compatible replacement, with the history scan as its test oracle.

## 5. Detecting a file client-ID change at use (FR-005–FR-007)

**Finding**: Token release (`GetValidAccessToken`) does not read the provider entity or the
credential files. Refresh reads both files with `ReadPair` and fails with `identity_mismatch` or
`identity_missing` but does not persist the result. `tokenexchange.Service` already holds the
resolved `*model.ThirdpartyOAuth2ProviderEntity` when it calls `GetValidAccessToken(ctx, principal, service.ID)`.

**Decision**:

- Add `GetValidAccessTokenForService(ctx, principal, service)`. Token exchange passes its resolved
  entity, so no second service read occurs; a request uses the service credential source resolved at
  its start. `GetValidAccessToken(ctx, principal, serviceID)` reads the session first (preserving
  `session_missing` when the principal has no session even if the service entity cannot be read),
  then reads the entity via `GetWithoutSecret` and runs the release steps. `ServiceSessionSnapshot`
  inherits steps 3 and 4 for filesystem services, mapping a `ReadClientID` failure to
  `unverifiable_transient`.
- Release steps, after the session read and before decryption:
  1. A superseded session or a persisted invalidation returns `client_id_invalidated` (evaluated
     before the existing `RefreshRejected` check so `ClientIDInvalidated` takes diagnostic priority).
  2. For a `filesystem` service: one `ReadClientID` call (no secret read). A read failure returns
     the existing `credential_source_unavailable` failure and changes nothing (FR-006), taking
     precedence over a missing Established Client ID. A difference, or no Established Client ID,
     persists `client_id_invalidated_at` on that session and returns `client_id_invalidated`.
  3. Otherwise release continues.
- Refresh: for a `filesystem` service, `refreshLockedSession` runs steps 3 and 4 (`ReadClientID`
  and comparison) before `CanRefresh` and before `ReadPair` so a changed client-ID file is detected
  and persisted even when no refresh token is stored or the secret file is missing. On
  `identity_mismatch` or `identity_missing` from a `filesystem` refresh, the locked callback sets
  `client_id_invalidated_at` and returns `(true, nil)` (so `WithLockedSession` commits the write)
  only when the comparison used a provider read taken after the session lock or when the locked
  row's callback generation matches the refresh start, and `refreshLockedSession` returns
  `DetailClientIDInvalidated` after commit. Legacy missing-identity refusals on previously
  transitioned `stored` services remain non-persistent at refresh; migration `063` marks the
  legacy sessions that exist at deployment.
- The persisted write happens in `WithLockedSession` only when the post-lock read shows the same
  callback generation as the compared row and the same service version, credential source, and
  canonical ID as the locked service state that the comparison used (the locked read projects these
  service columns into `LockedService`). A newer callback generation means the user reconnected:
  the new session stays untouched and a release re-evaluates the new session once; a second
  reconnect during that evaluation returns the transient `session_changed` detail. A changed locked service state means the comparison used a stale service, for example an
  Admin switch from filesystem A to stored B followed by a reconnect on B before the first session
  read: the request writes nothing and re-evaluates once from a fresh session and service read; a
  second stale service state returns the transient `credential_source_unavailable` failure without
  writing.
- Detection is per replica. Each replica acts on its own mount. While mounts disagree after a
  publication, a lagging replica can release a token of an unmarked session established with the
  previous client ID, and it can invalidate a session newly established with the new one; that
  user reconnects once more after the mounts agree. A fleet-wide cutover would need a shared
  record of the published client ID, which the spec rules out (no Admin write, no file watcher).
  Operators shorten the window by publishing the pair with a rolling restart and by keeping the
  session sweep off until every replica shows the new pair (`charts/agentic-identity-broker/README.md`).
- The session sweep reaches `refreshLockedSession` only for candidates that `CanRefresh()`. A
  candidate without a refresh token goes through `checkUnrefreshableSweepCandidate`. In its locked,
  still-due branch and before it returns unavailable, it runs steps 3 and 4 for a `filesystem`
  service with the credential source and service state from `LockedService`, without a provider lookup
  or a secret read. A first detection persists the invalidation and counts `failed`; the next
  sweep excludes the session. A dry run reads no file and writes nothing.
**Rationale**: A file change has no Admin write to record, so detection stays per session and per
use, as the spec assumes. The write touches one row. The edge case "file changes back before first
use" keeps its specified result, because nothing records a file change that no session observed.

**Alternatives considered**: Record a file change as a history row when one session observes it.
Rejected: it would invalidate other sessions that never observed the change, which contradicts the
spec's edge case. A file watcher. Rejected by the spec.

## 6. Durable state and migration (FR-010, DB-001)

**Decision**: Two atomic migrations following the `040`/`041` lock-isolation pattern:
`062_client_identity_epoch` (schema DDL only, after
`LOCK TABLE thirdparty_oauth2_services, user_sessions IN ACCESS EXCLUSIVE MODE NOWAIT`, retried up to
40 times 250 ms apart under a 15-second `statement_timeout`, because a sweep or proactive refresh
holds session row locks across provider calls and makes a single `NOWAIT` attempt fail often) and
`063_mark_mismatched_stored_sessions` (the marking `UPDATE`, run after `062` releases its exclusive
locks):

| Object | Change |
|---|---|
| `thirdparty_oauth2_services.client_identity_epoch` | `BIGINT NOT NULL DEFAULT 0`. Incremented only by `UpdateWithClientIdentityChange`. |
| `service_client_identity_changes` | New table: `service_id UUID` (FK, `ON DELETE CASCADE`), `epoch BIGINT CHECK (epoch > 0)`, `client_id TEXT NOT NULL`, `changed_at TIMESTAMPTZ NOT NULL`, primary key `(service_id, epoch)`. Append-only. |
| `user_sessions.client_identity_epoch` | `BIGINT NULL`. Set on every new connection and reconnect. `NULL` on existing rows means 0. |
| `user_sessions.client_id_invalidated_at` | `TIMESTAMPTZ NULL`. Persisted invalidation from detection at use. Cleared only by a new callback generation. |

No client-ID inference (DB-002). Existing services start at epoch 0 with no history. To keep
deployment-time invalidation durable across a later revert (FR-010), migration `063` UP sets
`client_id_invalidated_at = now()` on pre-existing stored-service sessions whose `upstream_client_id`
is non-null and already differs from `svc.client_id`, and on pre-existing sessions without an
`upstream_client_id` on stored services whose `credential_source_transitioned` marker is set. Splitting `062` and `063` avoids holding an
`ACCESS EXCLUSIVE` lock across the `user_sessions` scan while live refreshes hold `FOR UPDATE` row
locks; rule (a) already treats the mismatched sessions as superseded until a later client-ID change,
so the split leaves no exposure window for them. Transitioned legacy sessions release tokens until
`063` commits, as they did before the upgrade. The history primary key serves rule (b). It needs no other index.
The table grows by one row per effective client-ID change. The feature does not prune it.

**Deployment consequence**: Existing stored-service sessions whose Established Client ID already
differs from the stored client ID have `client_id_invalidated_at` set by migration `063` and stop
releasing tokens once every pod runs the new release (old pods ignore `client_id_invalidated_at`
until replaced; today those sessions fail at refresh but still release a valid access token).
Migration `063` also marks sessions without a recorded client ID on previously transitioned stored
services, with the same effect. This follows the feature's intent. The ADR and the release notes state it.

**Rolling upgrade**: Migrations `062` and `063` run before pods roll. While old and new pods share
the database, an Admin client-ID change served by an old pod increments no epoch and writes no
history row, and old pods continue releasing old-client tokens. Operators must not change service
client IDs until every pod runs the new release. The ADR, PR notes, and
`charts/agentic-identity-broker/README.md` state this rollout rule.

A reconnect that an old pod serves during the rollout replaces the session through the old upsert,
which names only the columns that the old release knows. It does not clear
`client_id_invalidated_at` or write `client_identity_epoch`. A session that migration `063` marked,
or that a new pod invalidated at use, therefore stays invalidated after such a reconnect, and the
user reconnects once more when a new pod serves the callback. For kinds that the old release does
not seal, the reconnected session also has no Established Client ID, so the next client-ID change
invalidates it (FR-001). Both outcomes fail closed. The ADR and the chart note state them and advise
finishing the rollout promptly. No mitigation in the old release is possible.

The other direction occurs during a rollout and during an image-only rollback: a new pod mints the
state token and an old pod serves the callback. The state token carries exactly one of the two
claims (§1, FR-001), so its size does not grow. For the kinds that the previous release seals, the
token carries only the full `upstream_client_id`, which the old pod already reads, so the old pod
enforces the identity exactly as it does today. For the other kinds, the token carries only the
digest, which the old pod ignores; the old pod creates a session without an Established Client ID,
which the next client-ID change invalidates (rule (b)). Neither case fails a login that succeeds
today.

**DOWN**: `063` DOWN is an intentional no-op so rollback stays fail-closed while `062` is still
applied (re-applying `063` UP is idempotent). `062` DOWN, in one transaction, deletes every session
with a persisted (`client_id_invalidated_at`) or derived (superseded) invalidation. Then it drops
the table and the three columns. The previous release cannot see an invalidation, so it must not
see these sessions: it shows their services as not connected, and the users connect again.
Copying the state into `refresh_token_expires_at` was rejected: the copy would stay after a later
upgrade and report a provider rejection that never happened, against the observed-only meaning in
`adrs/046-observed-refresh-token-rejection.md`. `062` DOWN is a bulk write. Run it in a
maintenance window.

**Rollback order**: The chart's migration job runs only as a `pre-install` and `pre-upgrade` hook
(`charts/agentic-identity-broker/templates/job-migrate.yaml`), so a Helm rollback or an image-only
rollback keeps the new schema and runs no DOWN. The previous release's `GetValidAccessToken`
checks only `RefreshRejected()` before it releases a valid access token, so it would release tokens
of sessions that only the history or the marker invalidates. The supported rollback is therefore
quiesced: scale every broker replica to zero, run `063` DOWN and `062` DOWN, then start the previous
image. No replica serves traffic between the deletion and the start of the previous image, so no
invalidation is missed. The migration test checks that, after DOWN, every persisted and derived
invalidation is deleted, a current session stays without a refresh rejection, and an observed
rejection stays unchanged. An image-only rollback is not supported; the ADR and the chart note say so.

**Alternatives considered**: Reuse `refresh_token_expires_at` for the persisted part, as `046-observed-refresh-token-rejection` did.
Rejected: it would report `refresh_rejected` instead of `credential_identity_changed` (FR-009), and
it would break the glossary meaning of **Refresh Rejection**.

## 7. Usability projections and reads

**Finding**: Usability is computed in `storage.RequiresReauthentication(accessExpiry, refreshRejected, hasRefreshToken)`
and its SQL projection `usableSessionPredicate`. `CanRefresh()` gates the background refresh.
`listExpiringSessions*Query` and `countSessionsByExpiryQuery` filter on
`refresh_token_expires_at IS NULL`. No session query joins the services table today.

**Decision**:

- `UserSession` gets one read-only field that repositories fill on every read:
  `ClientIdentitySuperseded bool`. It is never persisted on the session row.
- `RequiresReauthentication()` and `CanRefresh()` treat a superseded or persisted-invalidated session
  as unusable. The package function gains one `clientIDInvalidated` parameter for metadata
  projections.
- SQL: `userSessionColumns` adds the computed `ClientIdentitySuperseded` value. `usableSessionPredicate`
  (which also backs `ListActiveServiceIDsByPrincipal` for the broker's agent consent screen in
  US3.4), both expiring queries, and the `refresh_usable` expression add
  `client_id_invalidated_at IS NULL AND NOT (<superseded expression>)`.

**Cost**: Each session read adds a primary-key lookup on the service and a primary-key range probe on
the history table, inside the same statement. The health query evaluates both per session row, which
is acceptable for its scheduled cadence.

## 8. Token release ordering (FR-002, SR-004, Edge Cases)

**Decision**:

- `GetValidAccessTokenForService` evaluates §5 on the session that it reads. That read starts after
  the request starts, so it sees every change committed before the Admin response.
- A request that starts after an Admin client-ID change commits reads the committed epoch and
  history on its first session read and rejects at step 2 without joining any refresh flight. A
  request that already read the session before a same-epoch file invalidation can still join a
  refresh flight started by another request; after the flight returns, the recipient checks
  `ClientIDInvalidated()` on the returned session before it decrypts anything (covering a
  background flight that returned an invalidated locked row with a nil error). The flight key is
  principal and service only, so a recipient also compares the returned session's ID and callback
  generation with the session that it read. On a mismatch (for example, an A refresh that committed
  and paused before publishing its result while the user reconnected on B and a request on the
  already-due B session joined the flight), it discards the result and its error without
  decrypting and re-evaluates its own session once. A request whose session was replaced in the
  meantime fails with the transient `session_changed` detail, which is not a storage outage and not
  a reason to reconnect, and never acts on the replacement session. `GetValidAccessTokenForService`
  and `GetValidAccessToken` both apply this check. A background refresh that joins another
  generation's flight discards that result and runs one due check for its own generation.
- A refresh that is in progress when a change commits can store tokens. The derived rule makes the
  session unusable for every later read, so those tokens are never released after the Admin response.
  The refresh's locked callback also checks the superseded value that its locked read computed, so a
  refresh that starts after the commit sends no provider request. That value comes from a second
  statement that starts after the row lock is held (§4), so it also holds for a refresh that queued
  behind another refresh while the change committed. Only a refresh whose post-lock read precedes
  the commit can still reach the provider; this is the in-flight case of the spec's edge cases, and
  later reads never release its tokens.

**Rationale**: No ordering depends on session locks, so the Admin commit and refreshes do not block
each other.

## 9. Diagnostics and telemetry (FR-009, FR-015, SR-003)

**Finding**: `tokenexchange.sessionDiagnostic` maps `credential_source_unavailable` with reason
`identity_mismatch` or `identity_missing` to `credential_identity_changed`, outcome
`reauth_required`, which yields `invalid_grant` with the `044-service-specific-session-recovery-url` / `20261106-141214-service-session-recovery-return` service-page `error_uri` and `scope`. Background refresh
and the sweep add `failure_detail` to their failure counters.

**Decision**:

- New `oauth2session.DetailClientIDInvalidated = "client_id_invalidated"`, kind `session`, with
  sentinel `ErrClientIDInvalidated` joined with `ErrReauthenticationRequired` and
  `ErrRefreshNotAvailable` (matching the existing `409 refresh_unavailable` forced-refresh handler mapping).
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
client-ID change as a case in which a cached provider token stays in use until its fresh expiry
(`expiresAt`, capped by `cache.max_ttl`), ended by the first non-transient `400 invalid_grant`
recovery error with `error_uri` (which replaces the entry immediately; `staleUntil` applies only
when the broker returns a transient error such as an unreadable client-ID file).

## 11. ADR

**Decision**: New ADR `adrs/<UTC creation stamp>-client-id-session-invalidation.md`, accepted in the
same PR (Principle II). It records:

- client-ID recording for every kind (the full client ID alone sealed in authorization state for the kinds sealed before this feature, a fixed-size SHA-256 digest for the others, and the client ID of the successful exchange recorded on the session);
- the Client Identity Epoch, the change history, and the derived rules (a)–(b);
- the check before release and the persisted invalidation from detection at use;
- the new session detail and its `usabilityFromError` mapping;
- the deployment consequence (including `062` `NOWAIT` schema migration and `063` UP durable marking, taking full effect once every pod runs the new release), the rolling-upgrade operator constraint and reconnect-through-an-old-pod consequence, the quiesced rollback order with image-only rollback unsupported, and the `062` DOWN deletion of invalidated sessions (§6); the per-replica file cutover and the service-binding guard on persisted writes (§5); the flight-result binding (§8);
- the End-User API 3.0.0 breaking-change rationale and Admin API 4.2.1 patch rationale (§12);
- the rejected bulk-update design and its reasons (§13).

It supersedes the affected parts of `adrs/041-oauth2-client-secret-file-overrides.md` (without
amending `041-oauth2-client-secret-file-overrides` in place, Principle II) and supersedes the affected parts of
`adrs/046-observed-refresh-token-rejection.md` (without amending `046-observed-refresh-token-rejection` in place): the
`RequiresReauthentication` definition (adding client-ID invalidation as a third cause) and the
`CanRefresh` definition. The observed-only meaning of `refresh_token_expires_at` stays in force:
`062` DOWN deletes invalidated sessions instead of writing it. It does not change
`adrs/044-service-specific-session-recovery-url.md` or
`adrs/20261106-141214-service-session-recovery-return.md`.

## 12. API versions and descriptions

**Decision**: Response shapes do not change (API-001, API-002).

- **End-User API (`2.5.0 → 3.0.0`, major bump)**: Following the End-User 2.0.0 precedent
  (`ARCHITECTURE.md` §5, "End-User API 2.0.0") and Constitution Principle X, two released behaviors
  change on existing routes: third-party token exchange returns `400 invalid_grant` with the
  service-specific recovery `error_uri` and `scope` for an unexpired, unrejected session after an
  Admin client-ID change instead of releasing the stored access token, and
  `POST /api/third-party/{serviceId}/session/refresh` returns `409 refresh_unavailable` (instead of
  `500 internal_error`) on first detection of a changed filesystem client-ID file. `info.description`
  records the 3.0.0 breaking change, `UserSessionSummary.requires_reauthentication` names recorded
  client-ID invalidation (noting credential-file detection at next use), and
  `POST /api/third-party/{serviceId}/session/refresh` `409 refresh_unavailable` covers
  client-ID-invalidated sessions even when a refresh token is stored.
- **Admin API (`4.2.0 → 4.2.1`, patch bump)**: Existing request, response, status, and conflict
  contracts are unchanged. `PUT /api/services/{service-id}` gains the change matrix from
  [contracts/session-invalidation.md](contracts/session-invalidation.md) §1, and
  `POST /api/sessions/sweep` documents the Selection, Processing, Dry run, `skipped`, and `failed` changes of [contracts/openapi-descriptions.md](contracts/openapi-descriptions.md) §2. They change observable counts without changing the response shape; the maintainer weighs them in the version decision (T013).

Maintainer confirmation of the wording and versions is recorded in `plan.md` before publishing both
OpenAPI documents (Principles IV, X).

## 13. Rejected alternative: bulk session update at the Admin commit

A bulk update running `UPDATE user_sessions ... WHERE service_id = $1 AND upstream_client_id IS DISTINCT FROM $2`
in the service-update transaction was rejected because of lock coupling (row count itself is not
the problem; a few thousand rows take tens of milliseconds):

| Issue | Evidence |
|---|---|
| A refresh holds its session row `FOR UPDATE` across the provider HTTP call and its retries, so the bulk update waits for every locked row it reaches. With proactive refresh, some rows are almost always locked. | `WithLockedSession` in `internal/adapters/storage/postgres/user_session.go`; `038-proactive-token-refresh` |
| The provider update runs under the configured `storage.timeouts.write` (10 s in `configs/config.prod.yaml`). One slow provider refresh can make the rotation fail and roll back. A rotation that fails while the provider is slow is a liveness failure at incident time. | `internal/config/validator.go`; `PostgresThirdpartyOAuth2ProviderRepository.Update` |
| The service row stays `FOR UPDATE` during the wait. Every new connection for the service waits, because the session insert takes `FOR SHARE OF service`. | `postgres/user_session.go` insert query |
| Refreshes of rows that the update already locked wait for its commit. | PostgreSQL row-lock semantics |
| `SKIP LOCKED` leaves sessions valid. `lock_timeout` with retries can starve. A shorter refresh lock changes `038-proactive-token-refresh`. | — |

The derived design removes every session lock from the Admin path. It moves the cost to session
reads (§7), and it makes the DOWN migration a planned bulk write (§6).

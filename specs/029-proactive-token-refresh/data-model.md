# Data Model: Proactive Token Refresh

**Feature**: `029-proactive-token-refresh` | **Date**: 2026-10-08 | **Research**: [research.md](research.md)

The feature adds no table, no column, and no new persisted entity. It adds:
- one index,
- one predicate on the existing `UserSession` aggregate,
- request and result value objects for the sweep,
- one trigger enumeration,
- one in-memory, process-scoped component, `backgroundRefresher`.

Interface signatures are in [contracts/ports.md](contracts/ports.md).

## Existing entity: `UserSession` (aggregate root)

**Location**: `internal/domain/storage/user_session.go:15-46` | **Table**: `user_sessions` (`migrations/004_create_user_sessions.up.sql`)

The fields this feature reads and writes are unchanged (spec "Key Entities"):

| Field | Type | Read by | Written by |
|---|---|---|---|
| `ID` | `id.SessionID` (UUID v4) | expiry/UUID sweep cursor, visited-ID set, logs | — |
| `Principal` | `id.Principal` | lock key, singleflight key, per-session refresh logs | — |
| `ServiceID` | `id.ServiceID` | provider lookup, encryption context, logs | — |
| `EncryptedAccessToken` | `[]byte` | `DecryptAccessToken` | `setSessionTokens` (all triggers) |
| `EncryptedRefreshToken` | `[]byte` | `DecryptRefreshToken`, `CanRefresh` | `setSessionTokens` when the provider rotates it |
| `AccessTokenExpiresAt` | `*time.Time` | `AccessTokenExpiresBy`, sweep query and cursor | `setSessionTokens` |
| `RefreshRejectedAt` | `*time.Time` | `CanRefresh`, sweep candidate query | set on provider `invalid_grant`; cleared by a rotated refresh token (ADR 046) |
| `UpdatedAt` | `time.Time` | — | `setSessionTokens` |

### New predicate

```go
// AccessTokenExpiresBy reports whether the access token's recorded expiry is at or before t.
// A session without an access-token expiry never expires and is never due (FR-013).
func (s *UserSession) AccessTokenExpiresBy(t time.Time) bool
```

| `AccessTokenExpiresAt` | `t` | Result |
|---|---|---|
| `nil` | any | `false` |
| `2026-10-08T12:00Z` | `11:59:59Z` | `false` |
| `2026-10-08T12:00Z` | `12:00:00Z` | `true` (boundary inclusive, matches `HasValidAccessToken` = `now.Before(exp)`) |
| `2026-10-08T12:00Z` | `12:00:01Z` | `true` |

Invariant: `AccessTokenExpiresBy(now) == !HasValidAccessToken()` for every session evaluated at the
same `now`. The unit test asserts this equivalence so the on-demand path's behavior does not change
when the lock callback switches predicates.

### New index

`idx_user_sessions_access_token_expires_at` is a plain B-tree index on
`user_sessions (access_token_expires_at, id)`. Migration `037` builds it concurrently for expiry-then-UUID keyset reads (DB-001, DB-003, SC-006).
ADR 039 retains the migration `037` non-atomic exception after its same-PR amendment removed the guard. Both SQL files retain an informational no-transaction comment. Before renumbering, direct Go runners passed PostgreSQL 15 lifecycle and interrupted-build recovery tests. The separate direct CLI image applied, rolled back, and reapplied the two-key index (as migration `036`, before the `main` merge renumbered it to `037`). See research R4.

### New value object: `SessionExpiryCursor`

**Location**: `internal/domain/storage/user_session.go` | **Port**: `UserSessionExpiryRepository.ListExpiringSessions`

```go
type SessionExpiryCursor struct {
    AccessTokenExpiresAt time.Time
    ID                   id.SessionID
}
```

A zero ID and zero expiry start the scan. An expiry without an ID is a validation error. A cursor with an ID continues strictly after its `(access_token_expires_at, id)` tuple, including a zero expiry. The order compares expiry first and UUID bytes second. Rows without an expiry never enter the scan. A stored zero expiry is due.

### New value object: `SessionSweepSelection` (amendment 2026-12-07)

**Location**: `internal/domain/storage/user_session.go` | **Port**: `UserSessionExpiryRepository.ListExpiringSessions`

```go
type SessionSweepSelection struct {
    Now       time.Time
    Threshold time.Time     // Now + lookahead
    Lookahead time.Duration
    KeepAlive time.Duration // token_refresh.sweep.keep_alive_interval
}

func (s SessionSweepSelection) Includes(session *UserSession) bool
func (s SessionSweepSelection) KeepAliveFor(sessionID id.SessionID) time.Duration
```

`Includes` is true when the access token expires at or before `Threshold` and either `AccessTokenExpiresAt - UpdatedAt >= Lookahead` or `UpdatedAt <= Now - KeepAliveFor(ID)`. `KeepAliveFor` returns `K - K*b/512` in whole microseconds, where `K` is `KeepAlive` and `b` is the last byte of the session ID, so the interval lies between half and all of `KeepAlive`. The sweep fixes one selection at its start (FR-015).

## New enumeration: `RefreshTrigger`

**Location**: `internal/domain/oauth2session/refresh_trigger.go`

```go
type RefreshTrigger string

const (
    RefreshTriggerOnDemand   RefreshTrigger = "on-demand"   // read path, expired token; also ForceRefreshSession
    RefreshTriggerBackground RefreshTrigger = "background"  // read path, token inside lookahead window
    RefreshTriggerSweep      RefreshTrigger = "sweep"       // admin sweep
)
```

These are the exact `triggered_by` values for logs and metric attributes (NFR-001, NFR-004). The
string values follow the spec text literally.

## New value object: `SweepRequest`

**Location**: `internal/domain/oauth2session/sweep.go`

| Field | Type | Zero value means | Validation (domain) |
|---|---|---|---|
| `Lookahead` | `time.Duration` | use `token_refresh.lookahead_duration` | after defaulting: `> 0` |
| `DryRun` | `bool` | real sweep | — |
| `PageSize` | `int` | use `token_refresh.sweep.default_page_size` | after defaulting: `1 ≤ n ≤ 1000` |

The handler sends `Lookahead = 0` only when the field is absent. An explicit `PT0S` is rejected at
the HTTP boundary, because the parser requires a value `> 0`, so the two cases stay distinct.
A violation returns an error that wraps `ErrInvalidSweepRequest`, and the handler maps it to `400`.

## New value object: `SweepResult`

**Location**: `internal/domain/oauth2session/sweep.go` | **Wire form**: `SessionSweepResult` in [contracts/admin-session-sweep.openapi.yaml](contracts/admin-session-sweep.openapi.yaml)

| Field | Type | Meaning |
|---|---|---|
| `Refreshed` | `int` | Candidates refreshed. In dry-run mode: candidates that would be refreshed (lock-free evaluation shows them due and `CanRefresh`). |
| `Skipped` | `int` | Candidates that no longer required action when evaluated: not due under the lock (refreshed concurrently by another trigger or replica), or deleted mid-sweep. |
| `Failed` | `int` | Candidates that required action but could not be refreshed: no usable refresh token, upstream error, provider misconfiguration, or encryption failure. |
| `TotalEvaluated` | `int` | Unique session IDs returned by `ListExpiringSessions` and evaluated during this invocation. |
| `DryRun` | `bool` | Echo of the effective `DryRun`. |
| `EffectiveLookahead` | `time.Duration` | Resolved lookahead after configuration defaults; used only in the operator audit. |
| `EffectivePageSize` | `int` | Resolved page size after configuration defaults; used only in the operator audit. |

Only the first five fields appear in the HTTP `SessionSweepResult` response. The two effective controls remain internal metadata.

**Invariant** (SC-004): `Refreshed + Skipped + Failed == TotalEvaluated`. A per-invocation visited-ID set classifies each candidate once in both real and dry runs. A moved row with a visited ID does not cause another lock, upstream call, metric, log, or count. The visited set uses O(unique candidates) broker memory. Pages hold at most `page_size` full session snapshots. Healthy sessions, `NULL` expiries, and rows behind the cursor do not contribute to counts unless evaluated earlier.

## Sweep candidate classification (state transitions)

Each candidate goes through one evaluation. The real sweep evaluates under the row lock
(`WithLockedSession`). The dry run evaluates the listed snapshot without a lock and without upstream
calls.

```mermaid
stateDiagram-v2
    [*] --> Listed: ListExpiringSessions(threshold, cursor, limit)
    Listed --> AlreadySeen: ID in visited set (no count)
    AlreadySeen --> [*]
    Listed --> Skipped: locked row missing (deleted mid-sweep)
    Listed --> Skipped: !AccessTokenExpiresBy(threshold) (already refreshed)
    Listed --> Failed: !CanRefresh() (refresh token absent/expired)
    Listed --> DryRunRefreshed: dry_run ∧ CanRefresh()
    Listed --> Refreshing: ¬dry_run ∧ CanRefresh()
    Refreshing --> Refreshed: upstream OK ∧ encrypt OK ∧ UPDATE committed
    Refreshing --> Failed: provider / session / config / encryption failure
    Refreshing --> Aborted: session or provider repository unavailable
    Aborted --> [*]: sweep returns 500
    Skipped --> [*]
    Failed --> [*]
    Refreshed --> [*]
    DryRunRefreshed --> [*]: counted as refreshed
```

The full outcome table, with log levels, is in research R11. A `Failed` candidate leaves the stored
row byte-for-byte unchanged, because the locked callback returns `false` and there is no partial
write (US2-S3, US3-S2).

**Sweep threshold**: `threshold = sweepStart + effectiveLookahead`, computed once. It is used for
both the query and the locked re-check, so a candidate's classification never depends on how long
the sweep has run.

**Cursor progression**: The first cursor is `storage.SessionExpiryCursor{}` (zero time and zero ID). Each full page uses the last raw row for the next cursor. The sweep takes the value `*last.AccessTokenExpiresAt` and `last.ID`, including when every row was already seen. The tuple must increase strictly. A nil expiry or non-increasing tuple aborts through the repository-failure path. The sweep stops after a short page, cancellation, or an aborting error (research R3). A refreshed or deleted earlier row does not hide later rows ahead of the cursor. A new row behind the cursor is not visited. If a refreshed row moves forward but stays due, the visited set prevents a second evaluation.

## New process-scoped component: `backgroundRefresher`

**Location**: `internal/domain/oauth2session/background_refresh.go` (unexported, owned by `OAuth2SessionService`)

| State | Type | Purpose |
|---|---|---|
| `slots` | `chan struct{}` (cap = `background_workers`) | Concurrency bound. Non-blocking acquire. |
| `inflight` | `sync.Map[string]struct{}` | Per-process dedup by `principal|serviceID`, checked before slot acquisition. |
| `baseCtx`, `cancel` | `context.Context`, `context.CancelFunc` | Parent of every flight. Cancelled only after the drain deadline. |
| `wg` | `sync.WaitGroup` | Join point for `Close`. |
| `closed` | `atomic.Bool` | Rejects submissions after `Close` begins. |
| `closeOnce` | `sync.Once` | Makes `Close` idempotent. |

**Submission outcomes** (one per `submit` call):

```mermaid
stateDiagram-v2
    [*] --> Stopped: closed
    [*] --> Deduplicated: inflight.LoadOrStore(key) loaded
    [*] --> Dropped: no free slot (inflight key removed)
    [*] --> Triggered: slot acquired → goroutine started
    Triggered --> Refreshed: refreshDueSession → refreshed
    Triggered --> NotDue: refreshDueSession → not due / session deleted
    Triggered --> FailedBg: refreshDueSession → error
    Refreshed --> [*]: release slot, delete inflight key
    NotDue --> [*]: release slot, delete inflight key
    FailedBg --> [*]: release slot, delete inflight key
    Stopped --> [*]
    Deduplicated --> [*]
    Dropped --> [*]
```

| Outcome | Counter | Log |
|---|---|---|
| `Triggered` | `oauth2session.proactive_refresh.triggered{triggered_by=background}` +1 | DEBUG |
| `Dropped` | `oauth2session.proactive_refresh.dropped{triggered_by=background}` +1 | WARN (NFR-002): `service_id`, `session_id` |
| `Deduplicated` | — | DEBUG |
| `Stopped` | — | DEBUG |
| `Refreshed` | — | INFO `session.oauth2.token_refreshed` with `triggered_by=background` (NFR-001) |
| `NotDue` | — | DEBUG |
| `FailedBg` | `oauth2session.proactive_refresh.failed{triggered_by=background}` +1 | Per research R11 (WARN or ERROR) |

**Lifecycle**: Constructed in `NewOAuth2SessionService`. It has no long-lived goroutines. Goroutines
exist only while a flight runs. `Close(ctx)`: set `closed` → `wg.Wait()` racing `ctx.Done()` →
`cancel()` → return `nil` or `ctx.Err()` (research R7).

**Plaintext scope** (SR-003): flights return `*storage.UserSession` (ciphertext only). The plaintext
refresh token lives only in `refreshSessionTokens` locals. A background flight never decrypts the
access token.

## Domain event: `SessionTokensRefreshed`

The broker records this domain event as the structured `session.oauth2.token_refreshed` log.
There is no event bus. After a locked update commits, the log contains:

| Attribute | Value |
|---|---|
| `event` | `session.oauth2.token_refreshed` (unchanged) |
| `session_id` | `UserSession.ID` (new) |
| `principal` | `UserSession.Principal` (session owner) |
| `service_id` | unchanged |
| `triggered_by` | `RefreshTrigger` (new) |
| `public_client` | unchanged |

The existing `service_refresh_concurrency_test.go` assertions check the owner and prove that success is logged after commit for all three triggers.

## Configuration entity: `TokenRefreshConfig`

**Location**: `internal/ports/config.go` (new top-level section `token_refresh`).
The complete file, environment, CLI, and Helm contract is in [contracts/configuration.md](contracts/configuration.md).

```go
type TokenRefreshConfig struct {
    LookaheadDuration time.Duration           `mapstructure:"lookahead_duration"`
    ExchangeWait      time.Duration           `mapstructure:"exchange_wait"` // amendment 2026-12-09, flows to RefreshExchangeWait
    BackgroundWorkers int                     `mapstructure:"background_workers"`
    Sweep             TokenRefreshSweepConfig `mapstructure:"sweep"`
}

type TokenRefreshSweepConfig struct {
    DefaultPageSize   int           `mapstructure:"default_page_size"`
    KeepAliveInterval time.Duration `mapstructure:"keep_alive_interval"` // amendment 2026-12-07, flows to SweepKeepAliveInterval
}
```

It flows to `oauth2session.Config` as `RefreshLookahead`, `BackgroundRefreshWorkers`, and
`SweepDefaultPageSize` through `NewConfigFromPorts`. That function gains a `ports.TokenRefreshConfig`
parameter, and every caller must be updated, confirmed with `lsp references` during implementation.

## Glossary additions (ARCHITECTURE.md, Principle V)

| Term | Definition | Relationships |
|---|---|---|
| **Refresh Lookahead Window** | The interval before access-token expiry, `token_refresh.lookahead_duration`, in which a token is still served but is refreshed proactively. | Evaluated on `UserSession.AccessTokenExpiresAt`; drives Proactive Refresh and the default Session Sweep window. |
| **Proactive Refresh** | A refresh of a `UserSession` that token exchange starts when the access token is inside the Refresh Lookahead Window. The exchange waits for it for at most the Exchange Wait (amendment 2026-12-09). It is bounded per replica and dropped on saturation. | Shares per-replica deduplication with on-demand refresh; persists through the locked session update. |
| **Exchange Wait** | The longest a token exchange waits for a Proactive Refresh before it returns the current token (`token_refresh.exchange_wait`). | A refresh that outlasts it continues and stores its result. |
| **Session Sweep** | An admin-triggered, externally scheduled pass that refreshes every `UserSession` whose access token expires within a lookahead window, in keyset pages. | Produces a `SweepResult`; scheduled by an operator CronJob. |
| **SessionExpiryCursor** | The internal `(AccessTokenExpiresAt, ID)` keyset value for Session Sweep, ordered by expiry then UUID bytes. | A zero ID and zero expiry start `ListExpiringSessions`; an expiry without an ID is invalid. A nonzero ID can pair with a zero expiry. |
| **SweepRequest** | The input value object for a Session Sweep: lookahead, dry-run flag, and page size. | Applies the configured defaults and validation before the sweep evaluates a `UserSession`. |
| **SweepResult** | The value object summarizing a Session Sweep: `refreshed`, `skipped`, `failed`, `total_evaluated`, `dry_run`. | `refreshed + skipped + failed = total_evaluated`. |
| **RefreshTrigger** | The origin of a token refresh: `on-demand`, `background`, or `sweep`. Recorded as `triggered_by`. | Attribute of `SessionTokensRefreshed` and the refresh counters. |
| **SessionTokensRefreshed** | The structured event recorded after a token refresh commits. | Records the `UserSession` owner, ID, service ID, and `RefreshTrigger` without token material. |

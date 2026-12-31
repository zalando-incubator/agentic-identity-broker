# Feature Specification: Proactive Token Refresh

**Feature Branch**: `029-proactive-token-refresh`  
**Created**: 2026-05-07  
**Status**: Draft  
**Input**: User description: "Refresh and access token from the third-party services per user never refreshed. The refresh of these tokens happens only on the read path when its are loaded / inspected. As a problem it causes extra latency for latency sensitive token exchange operation. It is required to solve the problem for (a) active ongoing sessions in stateless, no-coordination mode; (b) inactive sessions within the admin process (refresh process has to be scoped)"

## Clarifications

### Session 2026-05-07

- Q: What is the deduplication scope for background refresh — per-replica or cross-replica? → A: Per-replica (`singleflight` within each process). Across replicas, a row lock serializes refreshes. Each replica re-checks the latest session before calling the provider. Refreshes update an existing row only.
- Q: Should background refresh goroutines be bounded or unbounded? → A: Bounded worker pool with configurable concurrency limit (default: 10); excess proactive refresh requests are dropped silently — the caller already received a valid token, so a dropped refresh is safe.
- Q: What observability signals are required? → A: Structured log events (INFO on success, WARN on dropped/failed, ERROR on infrastructure failures) plus OpenTelemetry `Int64` counters emitted through the existing telemetry pipeline — no Prometheus registry, no `/metrics` endpoint, and no `/health` counter surface: `oauth2session.proactive_refresh.triggered`, `oauth2session.proactive_refresh.dropped`, `oauth2session.proactive_refresh.failed`, `oauth2session.sweep.refreshed`, `oauth2session.sweep.failed`.
- Q: Is `lookahead_duration` required or optional in the sweep request body? → A: Optional — omitting it uses the server-configured `token_refresh.lookahead_duration` default; callers may override it for wider ad-hoc sweeps.
- Q: What HTTP status code should the sweep return when all per-session refreshes fail? → A: `200 OK` always when the sweep itself completed (even if every session failed); `5xx` is reserved for infrastructure failures such as database unavailability or handler panics.

### Session 2026-12-07

- Q: Should the sweep refresh a session whose access tokens live shorter than the lookahead on every run? → A: No ([#626](https://github.com/zalando-incubator/agentic-identity-broker/issues/626)). Such a token is due again on every run, and unless it outlives the schedule interval, the refresh does not keep it valid until the next run. The sweep refreshes such a session only when its last token write is older than its keep-alive interval. The interval lies between half and the full `token_refresh.sweep.keep_alive_interval` (default `24h`), fixed by the last byte of the session ID, so sessions refreshed in one run come due in different runs. This keeps the refresh token in use; exchanges refresh the access token on demand (FR-004). The lifetime is measured from the session's `updated_at`, so no migration is needed. See [20261207-224043-session-sweep-keep-alive](../../adrs/20261207-224043-session-sweep-keep-alive.md).
- Q: Should the cutoff be a separate lifetime setting? → A: No. The lookahead already marks the tokens that every run would refresh again. With an hourly schedule and a two-hour lookahead, providers with one-hour tokens also move to the keep-alive interval; the first exchange after an idle period waits for one refresh.
- Q: Should the keep-alive interval be set per service or in the request? → A: Neither. One broker setting covers the known refresh-token idle limits and needs no Admin API change.

### Session 2026-12-09

- Q: Should an exchange that finds the access token within the lookahead return it and refresh in the background? → A: No ([#681](https://github.com/zalando-incubator/agentic-identity-broker/issues/681)). Some providers invalidate the previous access token when they issue a new one. A caller such as ExtProc caches the token it received, so the background refresh broke the token the exchange had just returned. The exchange now waits for the refresh, for at most `token_refresh.exchange_wait` (default `4s`), and returns the new token. It returns the current token when the wait runs out, when no refresh slot is free, or after a transient failure. See [20261209-155215-exchange-waits-for-near-expiry-refresh](../../adrs/20261209-155215-exchange-waits-for-near-expiry-refresh.md).
- Q: Should the broker learn which providers invalidate the previous access token? → A: No. The broker cannot detect it, and a per-service setting needs an Admin API change. It waits for every provider, and `exchange_wait` bounds the cost.
- Q: How does a caller with several caches, such as ExtProc with several replicas, avoid holding a token when an exchange refreshes it? → A: For a session with a usable refresh token, `expires_in` is the remaining lifetime minus the lookahead, and `0` for a token already within it (FR-016). A cache that honours `expires_in` then stops using a token before any exchange can refresh it.
- Q: Does this cover the forced refresh and the sweep? → A: No. A forced refresh, and a sweep refresh of a token that lived longer than the sweep lookahead, can still invalidate a token that a cache holds. Covering them needs a way to tell each cache, which this feature does not add.

## User Scenarios & Testing *(mandatory)*

### User Story 1 - Fresh Token Exchange for Active Users (Priority: P1)

An AI agent performs a token exchange during an active user session. While the user's third-party access token is well within its validity window, the exchange completes without any upstream OAuth2 refresh round-trip.

When the token is within the lookahead window, the exchange refreshes it and returns the new token. Some providers invalidate the previous access token when they issue a new one, so a token returned just before its refresh can stop working while a caller still holds it. The exchange waits for the refresh for at most `token_refresh.exchange_wait`. If the refresh does not finish in time, no refresh slot is free, or the provider fails transiently, the exchange returns the current valid token and tells the caller not to keep it.

**Why this priority**: This is the primary latency-sensitive hot path. Most exchanges complete without an upstream call. One exchange per session and token lifetime waits for a refresh, for a bounded time, so that the token a caller receives stays valid for as long as the caller keeps it.

**Independent Test**: Exchange a valid token inside the lookahead window. The exchange returns the renewed token after one provider call. With the provider response gated beyond the wait, the exchange returns the current token with `expires_in` `0`, and the refresh commits after the gate opens.

**Acceptance Scenarios**:

1. **Given** one near-expiry session occupies the only refresh slot, another session is near expiry, and a third is healthy, **When** agents exchange tokens for the latter two sessions, **Then** both receive their current valid tokens without waiting. The due session's refresh is dropped with a WARN event, and its response reports `expires_in` `0`. The healthy session causes no upstream refresh.
2. **Given** a refreshable session whose access token is near expiry but still valid, **When** an agent requests a token exchange, **Then** the exchange waits for one refresh and returns the new access token. Its `expires_in` is the new token's remaining lifetime minus the lookahead.
3. **Given** a refresh started by an exchange is in progress for a session, **When** a second token exchange request arrives for the same session, **Then** the second request waits for the same refresh without triggering a duplicate upstream refresh call, and both receive the new access token.
4. **Given** a near-expiry session whose provider answers the refresh only after `token_refresh.exchange_wait`, **When** an agent exchanges a token, **Then** the exchange returns the current valid token when the wait runs out, with `expires_in` `0`. The refresh commits when the provider answers, and the next exchange returns the new token.
5. **Given** a near-expiry session whose provider fails the refresh with a transient error, **When** an agent exchanges a token, **Then** the exchange returns the current valid token with `expires_in` `0`, the stored tokens are unchanged, and one `session.oauth2.refresh_failed` event contains `session_id` and `triggered_by=background`.
6. **Given** a near-expiry session whose provider rejects its refresh token, **When** an agent exchanges a token, **Then** the system returns a re-authentication error without changing stored tokens and records the rejection ([046-observed-refresh-token-rejection](../../adrs/046-observed-refresh-token-rejection.md)).
7. **Given** a provider that invalidates the previous access token when it issues a new one, and two ExtProc cache entries for the same session created at different token ages, **When** requests continue through both entries until an exchange refreshes the session, **Then** neither entry forwards an invalidated token.

---

### User Story 2 - Expired Session Refresh Without User Interruption (Priority: P1)

An AI agent attempts a token exchange for a user whose access token has already expired but whose refresh token is still valid. Rather than failing the request or prompting user re-authentication, the system transparently refreshes the session using the stored refresh token and returns the newly issued access token.

**Why this priority**: Tied in priority with Story 1 — this is the other half of the on-demand path. Without it, agents silently fail when tokens expire between requests. The feature description explicitly requires this to work on the read path as the baseline.

**Independent Test**: Can be fully tested by directly expiring a stored session's access token (leaving the refresh token valid) and verifying that a token exchange request succeeds and returns a fresh access token.

**Acceptance Scenarios**:

1. **Given** a session with an expired access token and a valid refresh token, **When** an agent exchanges a token, **Then** one synchronous refresh returns a fresh access token. After the update commits, an INFO `session.oauth2.token_refreshed` event contains `session_id` and `triggered_by=on-demand`.
2. **Given** a session with an expired access token whose refresh token the provider has rejected, **When** an agent exchanges a token, **Then** the system requires re-authentication without an upstream call, a partial token, or a refresh attempt. No `session.oauth2.refresh_failed` event is emitted; the token exchange diagnostic reports `refresh_rejected` (ADR 046).
3. **Given** the provider rejects a refresh, **When** an agent exchanges a token, **Then** the system returns a re-authentication error without changing stored tokens. One ERROR `session.oauth2.refresh_failed` event contains `session_id` and `triggered_by=on-demand`.

---

### User Story 3 - Admin-Triggered Sweep of Expiring Sessions (Priority: P2)

An operator (or a Kubernetes CronJob acting on behalf of operations) calls an administrative endpoint to proactively refresh all sessions whose access tokens are expiring within a configurable time window. The sweep operates across all principals and services in the system. The process is scoped: it processes only sessions below the expiry threshold and skips healthy sessions.

The broker does not schedule sweeps or use a distributed lock. An operator schedules the endpoint. A row lock and a re-check of the latest session serialize concurrent refreshes across replicas. Refresh paths update existing rows only.

A session whose access token lived shorter than the lookahead expires inside every run's window, so every run would refresh it again. The sweep refreshes such a session once per keep-alive interval, which keeps its refresh token in use.

**Why this priority**: This covers the inactive session population that Story 1 and 2 cannot reach (no agent is actively requesting tokens for those users). It requires an admin API addition, which has higher coordination cost (API-first requirement) and more operational setup.

**Independent Test**: Can be fully tested by seeding the database with sessions at various expiry states, calling the sweep endpoint, and verifying that only sessions within the threshold were refreshed and others were left unchanged.

**Acceptance Scenarios**:

1. **Given** the admin sweep endpoint is called with a lookahead window, **When** there are sessions expiring within the window and sessions not expiring within the window, **Then** only the expiring sessions are candidates for the sweep and sessions outside the window do not contribute to `refreshed`, `skipped`, or `failed` counts.
2. **Given** a due session without a refresh token and another refreshable session, **When** two sweeps run, **Then** each reports the still-due session in `failed` without requesting its provider's credentials or tokens. The first sweep refreshes the other session. The failed ciphertext and expiry remain unchanged until that user reauthorizes or ends the session.
5. **Given** a due session whose refresh token the provider has rejected and another refreshable session, **When** a sweep runs, **Then** the rejected session is not a candidate: it contributes to no count, no provider request, and no failure event, while the other session is refreshed (ADR 046).
3. **Given** multiple broker replicas receive a sweep request for the same session, **When** both process it concurrently, **Then** the final stored session is valid. The row lock and re-check prevent duplicate upstream refreshes and partial updates.
4. **Given** the sweep endpoint is called with `dry_run: true` in the request body, **When** there are sessions that would be refreshed, **Then** the response returns the count of sessions that would be refreshed but no actual refresh calls are made to upstream providers.
6. **Given** a due session whose access token lived shorter than the lookahead and was refreshed within its keep-alive interval, and a due session whose access token lived longer than the lookahead, **When** a dry run and then a sweep run with that lookahead, **Then** the first session is not a candidate: it contributes to no count, no provider request, and no change, while the second is counted and refreshed.
7. **Given** three sessions whose access tokens lived shorter than the lookahead, two last refreshed 18 hours ago with session IDs that give keep-alive intervals of about 12 and 24 hours, and one last refreshed 25 hours ago, **When** a sweep runs with the default 24-hour interval, **Then** it refreshes the first and the third and leaves the second unchanged, and an immediate second sweep evaluates no session.

---

### Edge Cases

- What happens when the upstream OAuth2 provider is unavailable during a refresh started by an exchange? The refresh MUST log the error and leave the existing token in place. The exchange returns the current valid token with `expires_in` `0` (FR-002, FR-016).
- What happens when a provider rejects every refresh token for a given third-party service (e.g., the service revoked all tokens)? Each rejection is a recoverable per-session failure that is recorded and does not abort the sweep. Recorded rejections leave the sessions intact and exclude them from later sweeps until the user reauthenticates (ADR 046).
- What happens when a session is deleted (user revoked consent) while a background refresh is in progress? The locked, update-only refresh MUST discard the result without re-creating the session.
- What happens if the sweep lookahead window is set to a very large value covering all sessions? The sweep MUST paginate its database queries to avoid loading the entire `user_sessions` table into memory at once.
- What happens if an access token has no expiry set (`access_token_expires_at IS NULL`)? The system treats it as perpetually valid — neither background refresh nor sweep will act on it.
- What happens when a provider issues access tokens shorter than the sweep lookahead? The sweep refreshes each of its sessions once per keep-alive interval instead of on every run (FR-015). An exchange that finds the access token expiring within the refresh lookahead waits for its refresh (FR-002). One that finds it expired refreshes it on demand (FR-004).
- What happens when another refresh renews a short-lived session after the sweep listed it? The locked re-check applies the same selection, finds the fresh write, and counts the candidate as skipped without a provider call.
- What happens when a provider invalidates the previous access token when it issues a new one? A caller that keeps a token no longer than `expires_in` stops using it before any exchange can refresh it (FR-016), so a refresh started by an exchange invalidates no token that the caller still uses. A caller that counts `expires_in` from when it receives the response needs a margin for the time the response took; ExtProc keeps at least 10 seconds, or half of an `expires_in` under 20 seconds (spec 015 FR-011). A forced refresh through `POST /api/third-party/{serviceId}/session/refresh`, and a sweep refresh of a token that lived longer than the sweep lookahead, can still invalidate a token that a caller holds until its `expires_in` ends.
- What happens when the access token expires while an exchange waits for its refresh? The exchange MUST NOT return it. It waits for the refresh or returns the refresh error, as an exchange that finds an expired token does (FR-002).
- What happens when `token_refresh.exchange_wait` is longer than a caller's timeout? The caller gives up before the broker answers, and the refresh still commits. Keep the wait below the timeout of every exchange client, such as ExtProc's `oauth2.exchange_timeout` (default `5s`).

## Concrete Example Journeys

### Journey 1 — An hourly sweep keeps short-lived sessions alive without refreshing them every run (User Story 3, Scenarios 6 and 7)

**Cast**: An hourly CronJob calls the sweep with a two-hour lookahead through the authenticating admin proxy at `https://broker-admin.example.test`. Service `svc-metrics` issues 15-minute access tokens. Service `svc-calendar` issues 4-hour access tokens. The broker runs with the default keep-alive interval:

```yaml
token_refresh:
  sweep:
    keep_alive_interval: 24h   # keep-alive interval for sessions whose access token lived shorter than the lookahead
```

**Initial state on 2026-12-07 at 09:00Z**:

| Session | Service | Last token write (`updated_at`) | Access token expiry | Last byte of session ID | Keep-alive interval |
|---|---|---|---|---|---|
| `u-7f3a` | `svc-metrics` | 2026-12-07T08:05Z (an exchange refreshed it) | 08:20Z | `00` | 24h |
| `u-0b19` | `svc-metrics` | 2026-12-06T19:10Z | 2026-12-06T19:25Z | `ff` | 12h02m48.75s |
| `u-3c21` | `svc-calendar` | 2026-12-07T06:30Z | 10:30Z | `42` | not used: the token lived 4h |

**Step 1 — The 09:00Z run**

```http
POST /api/sessions/sweep HTTP/1.1
Host: broker-admin.example.test
Content-Type: application/json

{"lookahead_duration":"PT2H","dry_run":false}
```

The sweep fixes `Now` = 09:00Z and the threshold 11:00Z.

- `u-7f3a` lived 15 minutes, shorter than `PT2H`. Its last write at 08:05Z is within its 24-hour interval, so it is not a candidate.
- `u-0b19` lived 15 minutes. Its last write at 2026-12-06T19:10Z is before 2026-12-06T20:57:11.25Z, which is `Now` minus its 12h02m48.75s interval, so the sweep refreshes it.
- `u-3c21` lived 4 hours and expires at 10:30Z, before the threshold, so the sweep refreshes it as before.

```http
HTTP/1.1 200 OK
Content-Type: application/json

{"refreshed":2,"skipped":0,"failed":0,"total_evaluated":2,"dry_run":false}
```

**Step 2 — The 10:00Z run**: `u-0b19` and `u-3c21` were written at 09:00Z. `u-0b19` is inside its interval again, and `u-3c21` now expires at 13:00Z, after the 12:00Z threshold. `u-7f3a` is still inside its interval. The response counts nothing:

```json
{"refreshed":0,"skipped":0,"failed":0,"total_evaluated":0,"dry_run":false}
```

**Step 3 — An agent uses `u-7f3a` at 10:12Z**: Its access token expired at 08:20Z, so the exchange refreshes it on demand (FR-004) and stores the new write time. If no agent used it, the 2026-12-08T09:00Z run would be the first whose `Now` minus 24 hours is at or after its 08:05Z write, and that run would refresh it.

### Journey 2 — An exchange near expiry waits for the refresh (User Story 1, Scenarios 2, 4 and 7)

**Cast**: ExtProc exchanges tokens for agent requests at `https://broker.example.test/oauth2/token`. Its replicas `extproc-a` and `extproc-b` each keep their own cache. Service `svc-tickets` issues one-hour access tokens and invalidates the previous access token whenever it issues a new one. The broker runs with the default settings:

```yaml
token_refresh:
  lookahead_duration: 5m   # refresh tokens that expire within 5 minutes
  exchange_wait: 4s        # wait at most 4 seconds for that refresh
```

**Initial state on 2026-12-09 at 10:00Z**: Session `u-51c2` for `svc-tickets` holds access token `tk_1`, which expires at 11:00:00Z, and a refresh token. Neither replica has cached it.

**Step 1 — 10:10:00Z: `extproc-a` exchanges a token**

```http
POST /oauth2/token HTTP/1.1
Host: broker.example.test
Content-Type: application/x-www-form-urlencoded

grant_type=urn%3Aietf%3Aparams%3Aoauth%3Agrant-type%3Atoken-exchange
&subject_token=eyJ...&subject_token_type=urn%3Aietf%3Aparams%3Aoauth%3Atoken-type%3Aaccess_token
&client_assertion_type=urn%3Aietf%3Aparams%3Aoauth%3Aclient-assertion-type%3Ajwt-bearer
&client_assertion=eyJ...&resource=https%3A%2F%2Ftickets.example.test%2Fmcp
```

Line breaks in the body are for display only. The subject token and client assertion are validated as before and not shown.

```http
HTTP/1.1 200 OK
Content-Type: application/json
Cache-Control: no-store

{"access_token":"tk_1","token_type":"Bearer","issued_token_type":"urn:ietf:params:oauth:token-type:access_token","expires_in":2700}
```

`tk_1` has 50 minutes left. The broker reports 45 minutes, the remaining lifetime minus the lookahead (FR-016). `extproc-a` keeps the token until 10:50:30Z, 90% of that.

**Step 2 — 10:40:00Z: `extproc-b` exchanges for the same session**

The same request returns `tk_1` with `"expires_in":900`, 20 minutes minus the lookahead. `extproc-b` keeps it until 10:53:30Z.

**Step 3 — 10:56:00Z: `extproc-a` exchanges again, and the broker waits for the refresh**

Both cache entries have ended. `tk_1` expires within the lookahead, so the broker refreshes it before it answers. The client authentication is configured per service and omitted here:

```http
POST /oauth/token HTTP/1.1
Host: tickets.example.test
Content-Type: application/x-www-form-urlencoded

grant_type=refresh_token&refresh_token=tkr_1

HTTP/1.1 200 OK
Content-Type: application/json

{"access_token":"tk_2","token_type":"Bearer","expires_in":3600,"refresh_token":"tkr_2"}
```

`svc-tickets` invalidates `tk_1`. The broker stores `tk_2` and answers 0.4 seconds after the request:

```http
HTTP/1.1 200 OK
Content-Type: application/json
Cache-Control: no-store

{"access_token":"tk_2","token_type":"Bearer","issued_token_type":"urn:ietf:params:oauth:token-type:access_token","expires_in":3299}
```

`expires_in` is one hour minus the lookahead, rounded down. No cache held `tk_1` when `svc-tickets` invalidated it, so no later request carries it.

**Step 4 — the same exchange when `svc-tickets` takes 5 seconds**

The broker stops waiting at 10:56:04Z and returns `tk_1` with `"expires_in":0`. `extproc-a` forwards `tk_1` with that one request and doesn't cache it. The `oauth2session.proactive_refresh.wait_expired` counter grows by one. The refresh commits at 10:56:05Z. The next exchange, at 10:56:10Z, returns `tk_2` with `"expires_in":3295`.

## Requirements *(mandatory)*

### Functional Requirements

- **FR-001**: When a token exchange is requested, the system MUST return the current valid access token without blocking if the token is not within the proactive refresh lookahead window.
- **FR-002**: When a token exchange is requested and a valid access token is within the configurable lookahead window, the system MUST refresh it if the session has a usable refresh token, and return the new access token. The exchange MUST wait for the refresh for at most `token_refresh.exchange_wait`. It MUST return the current valid access token when the wait runs out, when the bounded pool has no free slot, or when the refresh fails transiently: the provider was unreachable, timed out, or answered 429 or 5xx, or the session could not be read or locked. Any other refresh failure, including a session deleted during the wait or a failure after the provider issued new tokens, MUST return its error, as for an exchange that finds an expired token. A refresh result that is ready when the wait runs out MUST take precedence. A refresh that outlasts the wait MUST continue and store its result. When the provider rejects the refresh token, the exchange MUST return the re-authentication error (FR-005). When `token_refresh.exchange_wait` is `0`, the exchange MUST return the current valid access token without waiting and refresh in the background. A session check that returns no token, such as the service-scope check during authorization, consent, or impersonation, MUST submit the refresh without waiting.
- **FR-003**: A refresh started by an exchange MUST use per-replica deduplication (`singleflight` within each broker process). If a refresh is already in progress for a session within the same process, subsequent requests for that session MUST NOT trigger another upstream refresh call; they wait for that refresh as FR-002 describes. Across replicas, the locked refresh MUST re-check the latest session before an upstream call and update only an existing row.
- **FR-004**: When a token exchange is requested and the access token has already expired, the system MUST attempt an on-demand synchronous refresh using the stored refresh token before returning a result.
- **FR-005**: When a refresh token is absent, or the provider has already rejected it, the system MUST return an error indicating re-authentication is required rather than attempting a refresh. A recorded rejection returns `refresh_rejected` on demand and excludes the session from the sweep (ADR 046).
- **FR-006**: The admin server MUST expose an endpoint to trigger a sweep of sessions with access tokens expiring within a caller-specified lookahead duration.
- **FR-007**: The sweep endpoint MUST accept a `dry_run` request body parameter. When `dry_run: true`, it MUST report how many sessions would be refreshed without performing any upstream calls.
- **FR-008**: The sweep MUST read sessions in keyset pages, not load the entire session table into memory. It MUST retain visited session IDs for one invocation so a refreshed row that moves forward cannot be evaluated twice. The visited set uses O(unique candidates) broker memory, while each page holds at most `page_size` session snapshots.
- **FR-009**: The sweep MUST be safe to invoke concurrently from multiple broker replicas. A row lock and a re-check of the stored session MUST prevent duplicate upstream refreshes and partial updates. Refresh MUST NOT re-create a deleted session.
- **FR-010**: The sweep MUST report a per-sweep summary in its response: sessions refreshed, candidate sessions skipped because they no longer require action at evaluation time, sessions failed (no refresh token or upstream error), and total sessions evaluated. Sessions whose refresh token the provider rejected are not candidates.
- **FR-011**: A failed refresh for one session during a sweep MUST NOT abort the sweep — the sweep MUST continue processing remaining sessions.
- **FR-012**: The proactive refresh lookahead window MUST be configurable via the standard configuration port. The default value is `5m`.
- **FR-013**: Sessions with no expiry set (`access_token_expires_at IS NULL`) MUST be excluded from both background proactive refresh and admin sweep processing.
- **FR-014**: The database MUST have the named B-tree index `idx_user_sessions_access_token_expires_at` on `(access_token_expires_at, id)` to support the expiry-then-UUID sweep query.
- **FR-015**: The sweep MUST fix one selection at its start: `Now`, the threshold `Now + lookahead`, the lookahead, and `token_refresh.sweep.keep_alive_interval`. A due session whose current access token lived shorter than the lookahead, from its last token write (`updated_at`) to its expiry, MUST be a candidate only when that write is at or before `Now` minus the session's keep-alive interval. The interval is `K - K*b/512` in whole microseconds, where `K` is the configured interval and `b` is the last byte of the session ID. The repository query, the dry run, and the locked re-check MUST apply the same rule.
- **FR-016**: A token exchange response MUST report `expires_in` as the access token's remaining lifetime in whole seconds, minus `token_refresh.lookahead_duration` when the session has a usable refresh token. For such a session, when it returns an access token that is already within the lookahead window, it MUST report `0`. A caller that keeps a token no longer than `expires_in` then stops using it before any exchange can refresh it.

### Domain Model

**Activity / Flow Diagram — On-Demand Path with Lookahead Refresh**:

```mermaid
sequenceDiagram
    participant Agent
    participant TokenExchangeService
    participant OAuth2SessionService
    participant ThirdPartyOAuth2Provider
    participant SessionRepository

    Agent->>TokenExchangeService: Exchange(subjectToken, resourceURI)
    TokenExchangeService->>OAuth2SessionService: GetValidAccessToken(principal, serviceID)
    OAuth2SessionService->>SessionRepository: FindByPrincipalAndService(principal, serviceID)
    SessionRepository-->>OAuth2SessionService: UserSession (encrypted tokens)

    alt Token valid, outside lookahead window
        OAuth2SessionService-->>TokenExchangeService: plaintext access token
    else Token valid, within lookahead window
        OAuth2SessionService->>SessionRepository: WithLockedSession (lock and re-check)
        SessionRepository-->>OAuth2SessionService: latest session under lock
        OAuth2SessionService->>ThirdPartyOAuth2Provider: POST refresh_token grant (waits up to exchange_wait)
        ThirdPartyOAuth2Provider-->>OAuth2SessionService: new access + refresh tokens
        OAuth2SessionService->>SessionRepository: UPDATE existing locked row only
        OAuth2SessionService-->>TokenExchangeService: new access token, or the current one with expires_in 0 when the wait runs out
    else Token expired, refresh token valid
        OAuth2SessionService->>SessionRepository: WithLockedSession (lock and re-check)
        SessionRepository-->>OAuth2SessionService: latest session under lock
        OAuth2SessionService->>ThirdPartyOAuth2Provider: POST refresh_token grant (blocking)
        ThirdPartyOAuth2Provider-->>OAuth2SessionService: new access + refresh tokens
        OAuth2SessionService->>SessionRepository: UPDATE existing locked row only
        OAuth2SessionService-->>TokenExchangeService: plaintext access token
    else Token expired, refresh token absent or rejected
        OAuth2SessionService-->>TokenExchangeService: error (re-authentication required)
    end

    TokenExchangeService-->>Agent: access token or error
```

**Activity / Flow Diagram — Admin Sweep Path**:

```mermaid
sequenceDiagram
    participant CronJob
    participant AdminAPI
    participant SessionSweepService
    participant SessionRepository
    participant ThirdPartyOAuth2Provider

    CronJob->>AdminAPI: POST /api/sessions/sweep
    AdminAPI->>SessionSweepService: Sweep(lookaheadDuration, dryRun, pageSize)

    loop Pages of expiring sessions
        SessionSweepService->>SessionRepository: ListExpiringSessions(selection, cursor, pageSize)
        SessionRepository-->>SessionSweepService: page of UserSessions

        loop Each session in page
            alt dryRun=true
                SessionSweepService->>SessionSweepService: count session, skip refresh
            else refresh token valid
                SessionSweepService->>SessionRepository: WithLockedSession (lock and re-check)
                SessionRepository-->>SessionSweepService: latest session under lock
                SessionSweepService->>ThirdPartyOAuth2Provider: POST refresh_token grant
                ThirdPartyOAuth2Provider-->>SessionSweepService: new tokens
                SessionSweepService->>SessionRepository: UPDATE existing locked row only
            else refresh token absent
                SessionSweepService->>SessionSweepService: record as failed, continue
            end
        end
    end

    SessionSweepService-->>AdminAPI: SweepResult (refreshed, skipped, failed, total)
    AdminAPI-->>CronJob: 200 OK with sweep summary
```

**Domain Event**:
- **SessionTokensRefreshed**: A successful, committed session refresh. The broker records this event as the structured `session.oauth2.token_refreshed` log. It contains `principal` (the session owner), `session_id`, `service_id`, and `triggered_by` (background, on-demand, sweep). It contains no token material.

### Configuration Requirements

**Configuration Parameters**:
- **`token_refresh.lookahead_duration`**: Duration, the time before access token expiry at which an exchange refreshes the token. Exchange responses report `expires_in` minus this value (FR-016). Default: `5m`.
- **`token_refresh.exchange_wait`**: Duration, the longest an exchange waits for the refresh of an access token within the lookahead window before it returns the current token (FR-002). `0` returns the current token at once and refreshes in the background. Must not be negative, and should stay below the timeout of every exchange client. The default is longer than the back-off between the three attempts of one refresh (3 seconds). Default: `4s`.
- **`token_refresh.background_workers`**: Integer, maximum number of concurrent refreshes per broker replica that exchanges start within the lookahead window. When every slot is busy, the exchange returns the current token without a refresh. Default: `10`.
- **`token_refresh.sweep.default_page_size`**: Integer, number of sessions processed per page during an admin sweep. Default: `100`.
- **`token_refresh.sweep.keep_alive_interval`**: Duration, the keep-alive interval for sessions whose access token lived shorter than the lookahead (FR-015). Such a session comes due half to the full interval after its last token write, and the next run refreshes it. Must be positive. Default: `24h`.

**Example YAML Configuration**:
```yaml
token_refresh:
  lookahead_duration: 5m
  exchange_wait: 4s
  background_workers: 10
  sweep:
    default_page_size: 100
    keep_alive_interval: 24h
```

**Configuration Location**: Will be added to `internal/ports/config.go` and `examples/config/third-party-oauth2.yaml`.

### API Requirements

- **API-001**: The admin sweep endpoint MUST be documented in `/api/admin/openapi.yaml`.
- **API-002**: `POST /api/sessions/sweep` triggers the sweep. All request body parameters are optional: `lookahead_duration` (positive ISO 8601 `P[nD][T[nH][nM][n[.f]S]]`; year, month, and week units are not accepted; default: `token_refresh.lookahead_duration`), `dry_run` (boolean, default `false`), and `page_size` (integer, `1–1000`; default: `token_refresh.sweep.default_page_size`).
- **API-003**: The sweep response body MUST include: `refreshed` (integer), `skipped` (integer), `failed` (integer), `total_evaluated` (integer), and `dry_run` (boolean). When `dry_run=true`, sessions that would be refreshed MUST still be counted in `refreshed`; the broker simply skips upstream calls and persistence. `skipped` counts only evaluated candidates that no longer require action, not healthy sessions excluded by the repository query.
- **API-004**: The endpoint MUST return `200 OK` whenever the sweep process itself completes, regardless of per-session refresh outcomes — including the case where every session fails to refresh. The response body counts (`refreshed`, `failed`, `total_evaluated`) convey outcome to the caller. `500` is reserved for infrastructure failures (database unreachable, handler panic).
- **API-005**: The endpoint MUST be on the admin server (port 14000) and require administrative access enforced at the proxy level.

### Database Requirements

- **DB-001**: Migration `037` MUST add `idx_user_sessions_access_token_expires_at` on `user_sessions (access_token_expires_at, id)` with `CREATE INDEX CONCURRENTLY`. UP and DOWN MUST retain the first-line `-- migrate:no-transaction` comment required by `AGENTS.md`. The `golang-migrate` runners do not enforce that comment. Principle IX normally requires full application or full rollback on failure; this concurrent build cannot provide it.
  **Accepted named exception**: On 2026-10-12, the stakeholder amended ADR 039 in this unmerged feature PR to remove its guard requirement. The non-atomic exception still applies only to feature 029, migration `037`, and this named index. The separate migration image and Go runners execute directly without a shared preflight. A missing DOWN can remain unnoticed until after UP. Recovery MUST inspect `pg_index.indisvalid`, remove only an inspected invalid index, and repair a dirty version before retry. This is not atomic rollback.
  Before renumbering, PostgreSQL 15 lifecycle and interrupted-build recovery tests passed through direct Go runners. The direct v4.17.0 image applied, rolled back, and reapplied migration `036` against a disposable database (as migration `036`, before the `main` merge renumbered it to `037`). Normal-planner first, middle, and late page checks passed for SC-006.
- **DB-002**: The existing `user_sessions` table structure MUST NOT change. Initial session creation keeps the existing upsert. Proactive, on-demand, and sweep refreshes MUST use the existing `UserSessionRefreshRepository.WithLockedSession` operation. The locked callback re-checks the current session and updates tokens only when the row still exists. A deleted session MUST NOT be re-created.
- **DB-003**: A focused `UserSessionExpiryRepository` port MUST define `ListExpiringSessions(ctx context.Context, selection storage.SessionSweepSelection, cursor storage.SessionExpiryCursor, limit int) ([]*storage.UserSession, error)`. The PostgreSQL adapter MUST return the non-NULL expiries at or before the selection's fixed threshold that FR-015 selects, in `(access_token_expires_at, id)` order. `SessionExpiryCursor{AccessTokenExpiresAt time.Time, ID id.SessionID}` starts on the first page only when the ID and expiry are both zero. A cursor with an ID continues strictly after its `(expiry, ID)` tuple, including a zero expiry. An expiry without an ID is invalid. A stored zero expiry is due like any expired token. `UserSessionRepository` remains unchanged.

### Non-Functional Requirements

- **NFR-001**: The system MUST emit a structured log line at `INFO` level after each committed session refresh. It MUST include the session owner's `principal`, `session_id`, `service_id`, and `triggered_by` (background, on-demand, sweep). It MUST NOT include token material.
- **NFR-002**: The system MUST emit a structured log line at `WARN` level when a refresh started by an exchange is dropped because the worker pool is at capacity, including `service_id` and session ID.
- **NFR-003**: The system MUST emit a structured log line at `WARN` level for each per-session failure during a sweep (no refresh token, upstream error), and at `ERROR` level for infrastructure failures (database unreachable).
- **NFR-004**: The system MUST emit OpenTelemetry `Int64` counters through the existing telemetry pipeline (no Prometheus registry, no `/metrics` endpoint, and no `/health` counter surface): `oauth2session.proactive_refresh.triggered`, `oauth2session.proactive_refresh.dropped`, `oauth2session.proactive_refresh.failed`, `oauth2session.proactive_refresh.wait_expired`, `oauth2session.sweep.refreshed`, `oauth2session.sweep.failed`. `oauth2session.proactive_refresh.wait_expired` counts exchanges that returned the current token because `token_refresh.exchange_wait` ran out. Counters MUST be labeled with `triggered_by` where applicable.

### Security Requirements

- **SR-001**: Background refresh operations MUST encrypt newly issued tokens using the same encryption context (`{"service_id": "..."}`) before persisting. Plaintext tokens MUST never be written to storage.
- **SR-002**: The sweep endpoint MUST NOT expose token plaintext in its response. The response MUST contain only counts and status summaries.
- **SR-003**: Background goroutines performing token refresh MUST respect context cancellation (server shutdown) and MUST NOT hold references to decrypted tokens beyond the scope of a single refresh operation.
- **SR-004**: For static confidential clients, which store an encrypted client secret, upstream refresh calls MUST decrypt that secret only at call time and MUST NOT cache it in memory. Public clients (`token_endpoint_auth_method: none`) send no client credential. CIMD confidential clients (`private_key_jwt`) have no shared secret and sign a fresh client assertion for each refresh request.

### Key Entities

- **UserSession**: Existing entity. The refresh feature reads and updates `EncryptedAccessToken`, `EncryptedRefreshToken`, `AccessTokenExpiresAt`, `RefreshRejectedAt`. No new fields required.
- **SessionExpiryCursor**: Internal keyset value `{AccessTokenExpiresAt time.Time, ID id.SessionID}` for expiry-then-UUID sweep pages. It is not part of the admin API.
- **SessionSweepSelection**: Internal value `{Now, Threshold time.Time; Lookahead, KeepAlive time.Duration}` fixed at sweep start. `Includes(session)` states FR-015, and `KeepAliveFor(sessionID)` returns one session's interval. It is not part of the admin API.
- **SweepResult**: Value object representing the outcome of a sweep operation: `{Refreshed int, Skipped int, Failed int, TotalEvaluated int, DryRun bool}`.

## Success Criteria *(mandatory)*

### Measurable Outcomes

- **SC-001**: Token exchange requests for sessions with valid, non-expiring access tokens complete with no upstream OAuth2 calls — measurable by observing zero upstream refresh calls in traces for healthy sessions.
- **SC-002**: Token exchange requests for sessions whose access token is near expiry (within the lookahead window) return the renewed token after one upstream refresh, and never wait longer than `token_refresh.exchange_wait` for it — measurable by gating the mocked provider beyond the wait and asserting that the exchange returns the current token with `expires_in` `0` within the wait plus a small margin.
- **SC-003**: Concurrent token exchanges MUST trigger at most one upstream refresh per session while that refresh is in flight. Across replicas, a locked re-check MUST prevent a second upstream refresh of a session that another replica already renewed. A failed attempt can be retried on a later exchange.
- **SC-004**: The admin sweep processes each unique session ID at most once, even if a refreshed expiry moves forward within the window. Its summary satisfies `refreshed + skipped + failed = total_evaluated`; healthy sessions excluded by the repository query do not contribute.
- **SC-005**: The admin sweep can be invoked concurrently from multiple broker replicas without producing corrupted session state — the final stored tokens are always consistent.
- **SC-006**: With sparse due rows and normal PostgreSQL planner settings, first, middle, and late `ListExpiringSessions(...)` pages use the valid named two-key B-tree index `idx_user_sessions_access_token_expires_at` for `(access_token_expires_at, id)` keyset order. `EXPLAIN (ANALYZE, BUFFERS, FORMAT JSON)` must show that later pages do not rescan the full due set.
- **SC-007**: A sweep refreshes a session whose access token lived shorter than the lookahead at most once per keep-alive interval of that session, measured from its last token write.
- **SC-008**: With a provider that invalidates the previous access token when it issues a new one, requests through ExtProc that cross the start of the lookahead window never forward an invalidated token from any of several cache entries for the same session, as long as each exchange response reaches ExtProc within its cache margin.

## Assumptions

- The upstream OAuth2 provider supports the `refresh_token` grant type (RFC 6749 §6). Sessions for providers that do not issue refresh tokens will not benefit from this feature and will continue to require re-authentication on expiry.
- The Kubernetes CronJob is responsible for scheduling and coordinating the admin sweep. The broker provides the endpoint but does not manage scheduling internally.
- The default lookahead window of 5 minutes is sufficient for typical access token lifetimes (usually 1 hour). Operators can adjust via configuration if upstream providers issue short-lived tokens.
- Every exchange client waits longer than `token_refresh.exchange_wait` for the broker. ExtProc waits 5 seconds by default (`oauth2.exchange_timeout`).
- The `page_size` default of 100 sessions per sweep page is conservative. Operators can increase it via the request body if their session volume warrants it.

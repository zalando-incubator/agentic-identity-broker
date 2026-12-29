# ADR: Token Exchange Waits for the Near-Expiry Refresh

**Status**: Accepted
**Date**: 2026-12-09
**Supersedes**: Only the first decision of [038-proactive-token-refresh](038-proactive-token-refresh.md), that a token exchange returns a valid access token immediately and refreshes it in the background.
**Relates to**: [012-extproc-in-memory-token-cache](012-extproc-in-memory-token-cache.md) and [20261207-224043-session-sweep-keep-alive](20261207-224043-session-sweep-keep-alive.md).

## Context

When a token exchange finds the access token inside the Refresh Lookahead Window, it returns that token and refreshes the session in the background ([038-proactive-token-refresh](038-proactive-token-refresh.md)). The response reports the token's remaining lifetime as `expires_in`.

Some providers invalidate the previous access token when they issue a new one, which RFC 6749 allows. For these providers, the background refresh invalidates the token that the exchange has just returned, usually within a second.

ExtProc caches each exchanged token per subject token and resource for most of its reported lifetime ([012-extproc-in-memory-token-cache](012-extproc-in-memory-token-cache.md)). It cannot see that the token was invalidated, for two reasons. It doesn't call the broker on a cache hit. And an MCP server may return the upstream rejection as a successful tool result. So ExtProc keeps forwarding the invalid token until its cache entry ends, for up to the lookahead.

Each ExtProc replica has its own cache. A session can have entries in several of them, made at different times. An exchange through one replica can refresh the session while another replica still holds the old token.

Since [20261207-224043-session-sweep-keep-alive](20261207-224043-session-sweep-keep-alive.md), the sweep no longer renews active sessions with short-lived tokens. Exchanges renew them, about once per token lifetime each, so this now happens to every active session of such a provider ([#681](https://github.com/zalando-incubator/agentic-identity-broker/issues/681)).

The broker cannot tell which providers invalidate the previous token.

## Decision

- **Wait for the refresh.** A token exchange that finds a refreshable access token inside the Refresh Lookahead Window refreshes it and returns the new token. It waits for the refresh for at most `token_refresh.exchange_wait` (default `4s`). A refresh makes up to three attempts, 1 and 2 seconds apart, so the default leaves time for the last one and stays below ExtProc's 5-second timeout.
- **Only token exchange waits.** A service-scope check during authorization, consent, or impersonation only needs to know whether the session is usable. It submits the refresh without waiting.
- **Concurrency is unchanged.** The refresh is admitted through the existing per-replica slot pool. It shares the session's per-process `singleflight` flight with on-demand refreshes, so a second exchange for the same session waits for the same flight. The locked re-check across replicas is unchanged.
- **Fallbacks.**
  - The exchange returns the current valid token when the wait runs out, when no slot is free, or when the refresh fails transiently: the provider was unreachable, timed out, or answered 429 or 5xx, or the broker could not read or lock the session.
  - Any other failure returns its error, as for an exchange that finds an expired token. The session may be gone, or the provider may already have issued new tokens and invalidated the current one, for example when storing them fails.
  - A refresh result that is ready when the wait runs out takes precedence.
  - A refresh that outlasts the wait continues and stores its result.
  - A token that expires during the wait is never returned. The exchange then waits for the refresh or returns its error, as an exchange that finds an expired token does.
  - After a committed provider rejection, the exchange returns the re-authentication error ([046-observed-refresh-token-rejection](046-observed-refresh-token-rejection.md)).
- **Report a shorter `expires_in`.** For a session with a usable refresh token, the exchange reports `expires_in` as the remaining lifetime minus `token_refresh.lookahead_duration`. It reports `0` when it returns a token that is already inside the window. A cache that honours `expires_in` then stops using a token before any exchange can refresh it, on every replica.
- **The End-User API takes a patch bump, to `3.3.2`.** Only the description of `expires_in` changes. It keeps its documented purpose: it tells the caller how long to use the token. The route, response shape, and status codes don't change.
- **Every service.** The broker applies this to every service. There is no per-service setting.
- **Turning the wait off.** `token_refresh.exchange_wait: 0` restores the background refresh. `expires_in` follows the rule above either way.

## Consequences

- ExtProc no longer keeps a token in its cache that a refresh started by an exchange has invalidated. There are two exceptions:
  - ExtProc counts `expires_in` from when it stores the response, so a response that takes longer to reach it than its cache margin can still overrun. The margin is at least 10 seconds, or half of an `expires_in` under 20 seconds.
  - Its outage fallback (below).
- When the wait runs out, ExtProc can still receive a token that the ongoing refresh invalidates, as before, but it doesn't cache it.
- **Earlier errors:** a refresh that fails for another reason, such as rejected client credentials, now fails exchanges up to `token_refresh.lookahead_duration` before the token expires, instead of at expiry.
- **Latency:**
  - One exchange per session and token lifetime waits for a provider call.
  - The wait is bounded, so it stays below a caller's timeout as long as `exchange_wait` is set below that timeout. ExtProc waits 5 seconds by default (`oauth2.exchange_timeout`). The exception is a token that expires during the wait: that exchange waits for the refresh, as one that finds an expired token does.
  - When a provider is slower than the wait, that exchange behaves as before, except that the caller doesn't cache the token.
  - While a provider fails transiently inside the window, every exchange for the session returns the current token with `expires_in` `0`, so callers don't cache it. Each exchange starts or joins a refresh. It takes about 3 seconds when the provider answers each attempt with an error, and the whole `exchange_wait` when the provider doesn't answer. The provider also gets one refresh after another instead of a few per window.
- **Shorter outage fallback:** ExtProc serves a cached token while it can't reach the broker for up to `expires_in` plus 5 seconds. That now ends a lookahead earlier, and a token returned inside the window has no fallback. In those last 5 seconds, an exchange through another replica can refresh the session and invalidate the token, so the fallback reduces stale-token use but doesn't rule it out.
- **Shorter caching:**
  - Callers cache tokens for the remaining lifetime minus the lookahead, about 10% less for one-hour tokens.
  - Callers also exchange a few more times just before the window starts: ExtProc's cache time halves with each of those exchanges.
- **Signals:** the refresh counters keep `triggered_by=background`. A new counter, `oauth2session.proactive_refresh.wait_expired`, counts exchanges that returned the current token because the wait ran out. It carries `service_id`, so an operator can see which providers are slower than the wait.
- **Not covered:** a forced refresh (`POST /api/third-party/{serviceId}/session/refresh`), and a sweep refresh of a token that lived longer than the sweep lookahead, can still invalidate a token that a cache holds. Covering them needs a way to tell every cache, which this decision doesn't add.
- **ExtProc is unchanged:** the cache in [012-extproc-in-memory-token-cache](012-extproc-in-memory-token-cache.md) stays as it is. Its entries now end before the broker's lookahead, because the broker reports a shorter `expires_in`.

## Alternatives Considered

- **Shorten `expires_in` but keep the background refresh**: Rejected. The token that triggers the refresh is still invalidated while the request carrying it is in flight. Waiting for the refresh closes that gap.
- **Tell each cache when a session is refreshed**: Deferred. It would cover every refresh, including the forced one. But it needs a new broker endpoint, a service identifier in each cache entry, and a subscription in every ExtProc replica. The approval sync's long poll ([014-long-poll-listen-notify](014-long-poll-listen-notify.md)) can serve as a model.
- **A per-service "invalidates on refresh" setting**: Rejected. It needs an Admin API change, and operators can't easily tell how each provider behaves. The bounded wait keeps the cost low for every provider.
- **A fixed wait instead of a setting**: Rejected. The setting keeps a way to turn the wait off without a release.
- **Evict ExtProc's cache entry on an upstream 401**: Rejected. An MCP server may return the upstream rejection as a successful tool result, so ExtProc can't see it.

## References

- Feature specification: `specs/029-proactive-token-refresh/spec.md` (User Story 1, FR-002, FR-003, FR-016, SC-002, SC-008, Journey 2)
- ExtProc cache: `specs/015-extproc-token-exchange/spec.md` (User Story 2 Scenario 3, FR-011, Journey 1)
- Token exchange response: `specs/013-token-exchange/spec.md` (FR-012, Journey 1)

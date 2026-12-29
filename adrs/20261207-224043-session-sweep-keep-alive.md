# ADR: Session Sweep Keep-Alive for Short-Lived Access Tokens

**Status**: Accepted
**Date**: 2026-12-07
**Relates to**: [038-proactive-token-refresh](038-proactive-token-refresh.md). This ADR does not supersede it. The sweep still refreshes one session at a time, in bounded keyset pages, through the locked refresh operation.

## Context

The scheduled sweep refreshes every session whose access token expires within its lookahead. When a provider issues access tokens that live shorter than the lookahead, every run refreshes all of that provider's sessions. Spec 053 accepted this as safe.

When the tokens also live shorter than the schedule interval, these refreshes don't keep the sessions valid until the next run. The tokens expire long before it, and exchanges refresh them on use. Their only lasting effect is that each refresh token stays in use. With many such sessions and a slow token endpoint, they take up most of each run. Once a run exceeds the caller's timeout, the Job fails. A retry or the next run starts again at the front of the expiry order, where the same sessions are due again, so sessions of other providers fall behind ([#626](https://github.com/zalando-incubator/agentic-identity-broker/issues/626)).

The time of each session's last token write is already stored. `user_sessions.updated_at` changes only when the broker writes the session row: on creation, reconnect, refresh, and an observed refresh rejection. The current access token's lifetime is its expiry minus that time.

## Decision

- The sweep fixes one `SessionSweepSelection` at its start. It holds `Now`, `Threshold` (`Now` plus the lookahead), the request's lookahead, and `token_refresh.sweep.keep_alive_interval` (default `24h`).
- A due session whose current access token lived shorter than the lookahead (`access_token_expires_at - updated_at < lookahead`) is selected only when `updated_at <= Now - keepAlive(session)`. Every other due session is selected as before.
- `keepAlive(session)` is `K - K * b / 512` in whole microseconds, where `K` is the configured interval and `b` is the last byte of the session UUID. Each session's interval lies between half and the full interval. Sessions refreshed in one run therefore come due in different runs. A session comes due at most the configured interval after its last token write, and the next run refreshes it, so its longest gap is the interval plus one schedule period, or more when runs are missed.
- The PostgreSQL query applies the rule. `SessionSweepSelection.Includes` states the same rule for the dry run and the locked re-check. A session that another refresh renewed after it was listed is counted as skipped.
- `UserSessionExpiryRepository.ListExpiringSessions` takes the selection instead of a bare threshold. There is no migration. The sweep's description in the Admin API gains this rule, but the request and response don't change, so the Admin API takes only a patch bump, to `4.4.1`.

## Consequences

- Run time no longer grows with the number of short-lived-token sessions times the provider's latency. Each such session costs at most one sweep refresh per half to full interval.
- Exchanges renew these sessions' access tokens. An exchange that finds the token expiring within `token_refresh.lookahead_duration` returns it and refreshes in the background. One that finds it expired refreshes before it answers, so the first exchange after an idle period waits for one refresh. With an hourly schedule and a two-hour lookahead, this includes providers with one-hour tokens, which earlier runs kept valid. For a provider that invalidates the previous access token on refresh, the background refresh breaks the token that ExtProc has just cached, about once per token lifetime for each active session ([#681](https://github.com/zalando-incubator/agentic-identity-broker/issues/681)).
- Each refresh token of an inactive user is still used at least once per interval plus one schedule period, unless runs are missed. A provider that expires unused refresh tokens sooner needs a shorter interval.
- The request's lookahead also sets the cut. A manual sweep with a wider lookahead than the schedule's, such as one day, treats more tokens as short-lived and refreshes them only once their keep-alive interval has passed, so it can refresh fewer sessions than a scheduled run.
- The sweep detects a refresh-token rejection ([046-observed-refresh-token-rejection](046-observed-refresh-token-rejection.md)) for such sessions at the next keep-alive refresh or exchange.
- The lifetime is derived from `updated_at`. PostgreSQL sets `updated_at` to the transaction start on every update, so the derived lifetime includes the refresh's provider latency. Any other write to a session row, such as a data migration, also restarts its interval.
- A row refreshed during a sweep can no longer reappear in the same sweep. The visited set stays as a safeguard.

## Alternatives Considered

- **Sweep only inactive sessions, with a per-run time limit that the next run resumes**: Rejected. It changes the purpose of the sweep in spec 053 User Story 1 and adds partial-run semantics to the response.
- **Parallel refresh with a cap per provider**: Rejected. It supersedes the one-at-a-time rule of [038-proactive-token-refresh](038-proactive-token-refresh.md), and each in-flight refresh holds one of the 20 locked-session slots that exchanges also use. It also still spends provider calls that keep no token valid.
- **A separate lifetime threshold instead of the lookahead**: Rejected. It would keep one-hour tokens on the hourly cycle but adds a second setting. The lookahead already marks the tokens that every run would refresh again.
- **Longer request timeouts and Job deadlines**: Rejected. They only postpone the failure, because the deadline must stay below the schedule period.
- **A keep-alive interval per service**: Rejected. It needs an Admin API change, and one setting covers the known refresh-token idle limits.

## References

- Feature specification: `specs/029-proactive-token-refresh/spec.md` (User Story 3 Scenarios 6 and 7, FR-015, DB-003)
- Scheduled sweep: `specs/053-session-auto-refresh/spec.md` (Clarifications, Session 2026-12-07)

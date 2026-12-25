# Authorization Loops When an Included Service Has No Session

**Components**: `/oauth2/authorize`, consent check, user grants, user sessions, token exchange
**Original fix**: [PR #301](https://github.com/zalando-incubator/agentic-identity-broker/pull/301)
**Requirement**: [FR-022](https://github.com/zalando-incubator/agentic-identity-broker/blob/d5a7b031014af3e09dafea29357c72ad5224411c/specs/019-permission-sets/spec.md#L324), with [acceptance scenarios US4.S5–S8](https://github.com/zalando-incubator/agentic-identity-broker/blob/d5a7b031014af3e09dafea29357c72ad5224411c/specs/019-permission-sets/spec.md#L83-L86)

## Rule

Whether a missing session blocks authorization depends on the user's grant, not on the `optional` label of the service.

| Service | Session is missing | Reason |
|---|---|---|
| Optional, **included** in the grant | Return the user to consent | The user delegated this service to the agent, and token exchange fails without the session. |
| Optional, **outside** the grant | Proceed | The user did not select the service, so nothing depends on its session. |

A mandatory service requirement always needs a usable session. A separate check covers it.

## Scenario

An agent declares GitHub as mandatory and Google Calendar as optional. On the consent screen, Alice includes both services and connects both.
Later she deletes her Google Calendar session. Her grant does not change, so it still includes Google Calendar.

## Mistaken Assumption

The code treated a missing session as "not connected yet", which is harmless for an optional service:

- The check of the services in the grant looked only for *expired* sessions. It skipped a service that had no session.
- The check of the service requirements looked only at *mandatory* services. It skipped Google Calendar because it is optional.

Each check looked reasonable alone. Together they left a gap that no check covered.

"Not connected yet" is not possible for an included service. Consent cannot be saved until every included service has a session (FR-020).
A missing session for an included service thus means that the session was removed after consent, and that the user must act.

## What Went Wrong

1. The agent called `/oauth2/authorize`. The broker found an active grant and proceeded.
2. The agent exchanged its token for a Google Calendar token. The exchange failed with `invalid_grant` because there was no session.
3. The agent treated `invalid_grant` as a reason to authorize again, and step 1 repeated.

Authorization never sent Alice to the consent screen, where she can reconnect Google Calendar or deselect it.

## Fix

Authorization now handles a missing session for an included service like an unusable one. It redirects to the consent screen with a `session_token`.
Alice reconnects the service, or deselects it because it is optional. After she saves, the original authorization request proceeds.

PR #301 made this change in `internal/domain/oauth2/service.go`. The logic is now in `CheckConsent` in `internal/domain/consent/check.go`.
`CheckConsent` gets the included services from the capabilities that the grant stores. For a missing session it returns `ConsentIncludedSessionMissing`.

## What Future Changes Must Preserve

- Get the services to check from the **grant**. Do not get them from the agent's service requirements or from all its declared permission sets.
- Do not skip a service in the grant because it is optional. This brings back the loop.
- Do not check optional services outside the grant. This sends users to consent for services that they declined, and deselecting a service no longer helps.
- Keep a missing session and an unusable session equivalent for included services. Both need user action.

In review, look for a condition on `IsOptional` or `IsMandatory`, or a skipped `nil` session, in the loop over the grant's services.

## Regression Tests

End-to-end, in [`tests/e2e/permission_sets_test.go`](https://github.com/zalando-incubator/agentic-identity-broker/blob/d5a7b031014af3e09dafea29357c72ad5224411c/tests/e2e/permission_sets_test.go#L1351-L1407), context "when the agent re-authorizes after consent (FR-022)":

- US4.S5: "redirects to consent when an included optional service session was deleted"
- US4.S6: "proceeds after the user deselects the disconnected optional service on consent"
- US4.S7: "does not require consent for a missing session of a service the grant does not include"

Unit, in `internal/domain/consent/check_test.go`, `TestCheckConsent`:

- "selected service needs a connection"
- "unselected optional service does not block"

Run both levels. The agent in the end-to-end tests declares no service requirements.
Only the unit tests fail if a change checks every optional service requirement without looking at the grant.

```bash
just postgres-prefetch
go test ./internal/domain/consent/ ./internal/domain/oauth2/
go test ./tests/e2e/ --ginkgo.focus='re-authorizes after consent'
```

As `root`, set `TEST_POSTGRES_RUN_AS` to a non-root account name for the end-to-end tests.

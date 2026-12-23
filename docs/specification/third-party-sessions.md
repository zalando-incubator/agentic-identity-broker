---
title: "Third-party sessions"
description: Living specification of how a user connects an account at a provider through the broker, how the broker keeps that connection usable, and how the user reconnects when the provider rejects it or when the operator changes the client ID of the service. Every example on this page is checked against tests.
---

# Third-party sessions

An agent can act for Alice at a provider such as GitHub only while the broker holds working GitHub
tokens for her. This page describes how Alice connects her account, what she sees afterwards, how
the broker keeps the tokens fresh, and what happens when GitHub stops accepting them or when the
operator gives the service another client ID.

:::note How to read this page
This is a living specification. A badge after a sentence links to the test that proves it and
names its type: "e2e test" for an acceptance scenario on a running broker, "integration test", or
"unit test". Each HTTP exchange shown here is compared with what its scenario really sent and
received. `just living-docs` runs the comparison and fails when the page and the broker disagree.
UUIDs and timestamps are synthetic. The check compares timestamps by shape and UUIDs by which of
them are equal.
:::

## The cast

Alice uses the agent *Research Assistant*. In the acceptance suite her **Principal** is
[`user@example.com`](assert:third-party-sessions.connect.reconnect "request.headers['x-remote-user'] where request.path.endsWith('/oauth2/authorize')").
The provider *GitHub* is registered as a **ThirdpartyOAuth2Service** with the client ID
[`github-client-id`](assert:third-party-sessions.connect.reconnect "response.headers.location.contains('client_id=github-client-id') where request.path.endsWith('/oauth2/authorize')")
and the scopes
[`repo`](assert:third-party-sessions.connect.reconnect "response.headers.location.contains('scope=repo+') where request.path.endsWith('/oauth2/authorize')"),
[`user`](assert:third-party-sessions.connect.reconnect "response.headers.location.contains('+user+') where request.path.endsWith('/oauth2/authorize')"), and
[`read:org`](assert:third-party-sessions.connect.reconnect "response.headers.location.contains('+read%3Aorg') where request.path.endsWith('/oauth2/authorize')").
In these examples its UUID is `660e8400-e29b-41d4-a716-446655440010`.

A **UserSession** is the broker's record of Alice's connection to one service. It holds her
access token and, when the provider issues one, her refresh token. Both are stored encrypted.

The platform operator
[`admin@example.com`](assert:third-party-sessions.sweep.due-sessions "request.headers['x-remote-user']")
keeps sessions healthy through the admin API. The broker runs at
[`http://localhost:8000`](assert:third-party-sessions.connect.reconnect "response.headers.location.startsWith('http://localhost:8000/sessions?') where request.path.endsWith('/oauth2/callback')")
in these examples.

## Alice connects her GitHub account

Alice starts a login for one service and says where she wants to return to. The broker does not
show a page of its own. It redirects her browser to GitHub's authorization page: `example:third-party-sessions.connect.reconnect`

```http example="third-party-sessions.connect.reconnect"
GET /api/third-party/660e8400-e29b-41d4-a716-446655440010/oauth2/authorize?redirect_uri=http%3A%2F%2Flocalhost%3A8000%2Fsessions HTTP/1.1
X-Remote-User: user@example.com

HTTP/1.1 302 Found
Location: http://127.0.0.1:…/oauth/authorize?client_id=github-client-id&code_challenge=…&code_challenge_method=S256&redirect_uri=http%3A%2F%2Flocalhost%3A8000%2Fapi%2Fthird-party%2F660e8400-e29b-41d4-a716-446655440010%2Foauth2%2Fcallback&response_type=code&scope=repo+user+read%3Aorg&state=…

<a href="http://127.0.0.1:…">Found</a>.
```

The redirect is an authorization code request with PKCE:

- `client_id` and `scope` come from the registered service, not from the browser.
- `redirect_uri` is the broker's own callback for this service.
- `code_challenge` with the method
  [`S256`](assert:third-party-sessions.connect.reconnect "response.headers.location.contains('code_challenge_method=S256') where request.path.endsWith('/oauth2/authorize')")
  starts PKCE. The broker keeps the verifier.
- `state` is an encrypted token. It carries who started the login, for which service, the PKCE
  verifier, and where Alice wants to return to.

A second test checks these parameters for a service that is registered with GitHub's public
addresses. `example:third-party-sessions.connect.authorization-request`

An administrator can register extra authorization parameters for a service. The broker then adds
them to this redirect and to its token requests. `example:third-party-sessions.connect.provider-parameters`

### GitHub sends Alice back

Alice approves at GitHub. GitHub redirects her browser to the broker's callback with a code and
the `state`. The broker exchanges the code for tokens, stores them, and sends Alice to the page
she named:

```http example="third-party-sessions.connect.reconnect"
GET /api/third-party/660e8400-e29b-41d4-a716-446655440010/oauth2/callback?code=mock-auth-code-123&state=… HTTP/1.1
X-Remote-User: user@example.com

HTTP/1.1 302 Found
Location: http://localhost:8000/sessions?service_id=660e8400-e29b-41d4-a716-446655440010&success=true

<a href="http://localhost:8000/sessions?service_id=660e8400-e29b-41d4-a716-446655440010&amp;success=true">Found</a>.
```

The broker stores the access token and the refresh token as ciphertext. `example:third-party-sessions.connect.tokens-encrypted`
For a service registered as a public client, the code exchange carries the client ID and the PKCE
verifier and no client secret. `example:third-party-sessions.connect.public-client`

Alice can also start the login from an agent's page while she chooses what to delegate. Her
selections are still there when she comes back from the provider. `example:third-party-sessions.connect.from-agent-page`

### When the login does not complete

If Alice refuses at GitHub, GitHub calls the callback with an error such as
[`access_denied`](assert:third-party-sessions.connect.provider-denies "facts.access_denied_location.contains('error=access_denied')").
The broker redirects her to
[`/sessions`](assert:third-party-sessions.connect.provider-denies "facts.access_denied_location.startsWith('/sessions?')")
with that error code and with its own fixed description,
"[Authorization failed - please try again](assert:third-party-sessions.connect.provider-denies "facts.error_description")".
Text that the provider sent does not reach the redirect. `example:third-party-sessions.connect.provider-denies`

A callback whose `state` the broker cannot decrypt is answered the same way, with
[`error=invalid_state`](assert:third-party-sessions.connect.invalid-state "facts.location.contains('error=invalid_state')"). `example:third-party-sessions.connect.invalid-state`

A `state` is valid only for the user who started the login and for one service. When another user
completes the callback with Alice's `state`, the broker answers
[`403`](assert:third-party-sessions.connect.state-other-user "facts.status_another_principal") Forbidden.
When the callback of another service receives it, the answer is
[`400`](assert:third-party-sessions.connect.state-other-user "facts.status_another_service") Bad Request.
In both cases the broker stores no session. `example:third-party-sessions.connect.state-other-user`
The broker also refuses a callback whose `state` has expired, and it creates no session. `example:third-party-sessions.connect.state-expired`

### One session per user and service

Alice has at most one session with GitHub. When she logs in again, the broker replaces the tokens
in the same session; the session keeps its ID. `example:third-party-sessions.connect.reconnect`

A browser can have two logins for the same service in flight, for example in two tabs. The tokens
of the callback that completes first stay. The later callback also ends with
[`success=true`](assert:third-party-sessions.connect.concurrent-logins "facts.later_callback_success == 'true'"), but it does not replace them. A login that Alice starts after that replaces them as usual. `example:third-party-sessions.connect.concurrent-logins`

## What Alice sees

The broker's sessions API answers for the calling user only. Alice's list has one entry for each
service she connected: `example:third-party-sessions.sessions.list`

```http example="third-party-sessions.sessions.list"
GET /api/third-party/sessions HTTP/1.1
X-Remote-User: user@example.com

HTTP/1.1 200 OK

{
  "data": {
    "sessions": [
      {
        "id": "880e8400-e29b-41d4-a716-446655440020",
        "service_id": "660e8400-e29b-41d4-a716-446655440010",
        "token_type": "Bearer",
        "scope": ["read", "write"],
        "initiated_at": "2026-10-30T09:00:00Z",
        "requires_reauthentication": false,
        "is_expired": false,
        "access_token_expired": false,
        "has_refresh_token": true,
        "dependent_agent_count": 1,
        "is_encrypted": true,
        "…": "…"
      }
    ]
  }
}
```

The entry never contains a token. It says three things about the session's health:

- `requires_reauthentication`: Alice must log in again before the session is usable. The sections
  below give the causes. `is_expired` is an older name for the same value.
- `access_token_expired`: the stored access token is past its expiry.
- `has_refresh_token`: the provider issued a refresh token and the broker stores it.

`dependent_agent_count` is the number of agents that Alice allowed to use this service. Another
user has a session and an agent for the same service in this scenario, and neither is counted.

The detail of one session names those agents. It also shows when the access token expires:

```http example="third-party-sessions.sessions.detail"
GET /api/third-party/660e8400-e29b-41d4-a716-446655440010/session HTTP/1.1
X-Remote-User: user@example.com

HTTP/1.1 200 OK

{
  "data": {
    "dependent_agent_count": 1,
    "dependent_agents": [
      {
        "id": "550e8400-e29b-41d4-a716-446655440000",
        "display_name": "Test Agent Valid"
      }
    ],
    "session": {
      "id": "880e8400-e29b-41d4-a716-446655440020",
      "service_id": "660e8400-e29b-41d4-a716-446655440010",
      "principal": "user@example.com",
      "access_token_expires_at": "2026-10-30T10:00:00Z",
      "encryption_context": {
        "service_id": "660e8400-e29b-41d4-a716-446655440010"
      },
      "…": "…"
    }
  }
}
```

A user who asks for a session of a service that only someone else connected gets
[`404`](assert:third-party-sessions.sessions.other-user "facts.status") Not Found,
the same answer as for no session at all. `example:third-party-sessions.sessions.other-user`
The session store lists sessions by Principal, so one user's list never contains another user's
session. `example:third-party-sessions.sessions.per-user`
A user's list also never contains a session that an agent owns;
[Consent and delegation](consent-and-delegation.md#an-agents-own-grant-is-not-a-users-grant)
shows that.

### The sessions page

The page "Third-Party Sessions" shows one card for each session. A card shows the service name,
a status, that the tokens are encrypted, the number of agents, when the session was established,
and the scopes. This card belongs to a usable session without a refresh token. It offers
Terminate and nothing else: `example:third-party-sessions.page.access-only`

![Sessions page with one active session that offers only Terminate](../../tests/e2e/screenshots/sessions_access_only_terminate.png)

A session with a refresh token also offers Refresh. Refresh asks the provider for new tokens at
once, and the page confirms with "Session token refreshed successfully." `example:third-party-sessions.page.refresh`

### The page of one service

Each service also has a page of its own, at `/sessions/` and the canonical ID of the service or
its UUID. Here GitHub has the display name *GitHub Production* and the canonical ID
[`github`](assert:third-party-sessions.service-page.connect "response.body.data.service.canonical_id"). The
API behind the page answers for a known service also when Alice has no session:

```http example="third-party-sessions.service-page.connect"
GET /api/third-party/sessions/github HTTP/1.1
X-Remote-User: user@example.com

HTTP/1.1 200 OK

{
  "data": {
    "service": {
      "id": "660e8400-e29b-41d4-a716-446655440010", "canonical_id": "github",
      "display_name": "GitHub Production", "scope_url": "http://localhost:8000/sessions/github"
    },
    "session": null,
    "dependent_agents": [
      { "agent_id": "550e8400-e29b-41d4-a716-446655440000", "display_name": "Test Agent Valid" }
    ]
  }
}
```

`scope_url` is the public address of this page and the **Virtual Service Scope** of the service;
see the page "Token exchange". `dependent_agents` names the agents that Alice allowed to use the
service, and no agent of another user. The UUID in place of `github` gets the same answer. Alice
starts the login with this page as the return address, and the callback sends her back to
[`/sessions/github`](assert:third-party-sessions.service-page.connect "response.headers.location.startsWith('http://localhost:8000/sessions/github?service_id=') where request.path.endsWith('/oauth2/callback') && response.headers.location.contains('/sessions/github')")
with
[`success=true`](assert:third-party-sessions.service-page.connect "response.headers.location.endsWith('success=true') where request.path.endsWith('/oauth2/callback')").
The answer then contains her session, until she
terminates it. The session in that answer [also carries the icon](assert:third-party-sessions.service-page.connect "'service_icon_svg' in response.body.data.session where request.method == 'GET' && response.body.data.session != null") of the service, in `service_icon_svg`. `example:third-party-sessions.service-page.connect`
A request without a Principal gets [`401`](assert:third-party-sessions.service-page.unknown "response.status where response.body.error == 'missing or empty principal'") Unauthorized.
For a service that does not exist, Alice gets [`404`](assert:third-party-sessions.service-page.unknown "response.status where response.body.error == 'not_found'") Not Found
with the error [`not_found`](assert:third-party-sessions.service-page.unknown "response.body.error where response.status == 404"). `example:third-party-sessions.service-page.unknown`

In the browser, the page shows the service name, its own address, the status, the scopes, the
expiry of the access token, and the agents that use the service. It offers Refresh and Terminate
as the card does. Without a session it shows "No active session" and offers Login. For a session
with a Refresh Rejection it shows "Login required" and offers no Refresh. `example:third-party-sessions.service-page.screen`

![Page of the service GitHub Production with an active session](../../tests/e2e/screenshots/service_session_active.png)

## The broker keeps the tokens fresh

Access tokens expire. Alice does not have to act while the provider still accepts her refresh
token. How a gateway obtains Alice's token is described on the page "Token exchange". This section
describes only what happens to the session.

- **The access token expires soon.** Alice's token is valid for two more minutes, which is inside
  the configured refresh lookahead of five minutes. A token exchange returns the current token at
  once. The broker refreshes the session in the background, and a later exchange returns the new
  token. The provider is asked once. `example:third-party-sessions.refresh.near-expiry`
  The setting `token_refresh.background_workers` limits how many background refreshes run at the
  same time. Here it is one. While that refresh waits for the provider, an exchange for a second
  due session also returns its current token at once. The broker does not refresh that session
  and logs the event
  [`session.oauth2.proactive_refresh_dropped`](assert:third-party-sessions.refresh.background-limit "facts.dropped_event.event"). `example:third-party-sessions.refresh.background-limit`
- **The access token has expired.** The broker refreshes the session during the exchange, stores
  the new tokens, and returns the new access token. `example:third-party-sessions.refresh.expired`
- **Alice asks for it.** The Refresh button calls
  `POST /api/third-party/660e8400-e29b-41d4-a716-446655440010/session/refresh`. The broker sends
  the stored refresh token to the provider and answers with the updated session summary. `example:third-party-sessions.refresh.manual`
  For a session without a refresh token the answer is
  [`409`](assert:third-party-sessions.refresh.manual-unavailable "facts.status") Conflict with the error
  [`refresh_unavailable`](assert:third-party-sessions.refresh.manual-unavailable "facts.body.contains('refresh_unavailable')"). `example:third-party-sessions.refresh.manual-unavailable`

The broker logs each successful refresh as the event
[`session.oauth2.token_refreshed`](assert:third-party-sessions.refresh.expired "facts.refresh_event.event"), with the
session, its user, and the trigger: `on-demand`, `background`, or `sweep`. The scenario for the
expired token shows the event with
[`on-demand`](assert:third-party-sessions.refresh.expired "facts.refresh_event.triggered_by"). `example:third-party-sessions.refresh.expired`

At shutdown the broker accepts no new background refresh. It waits for a refresh that is storing
new tokens, so that a rotated refresh token is not lost. `example:third-party-sessions.refresh.shutdown`
When the time allowed for shutdown is over first, the broker cancels the request to the provider,
and the stored tokens stay as they were. `example:third-party-sessions.refresh.shutdown-deadline`

## When the provider rejects the refresh token

GitHub can answer a refresh with `invalid_grant`, for example after Alice revoked the broker's
access at GitHub. The broker cannot repair that. It records a **Refresh Rejection** on the
session and leaves the stored tokens and the access-token expiry unchanged. The token exchange
that caused the refresh is answered with
[`400`](assert:third-party-sessions.rejection.observed "response.status") [`invalid_grant`](assert:third-party-sessions.rejection.observed "response.body.error") and
[an `error_uri`](assert:third-party-sessions.rejection.observed "'error_uri' in response.body"). `example:third-party-sessions.rejection.observed`

The `error_uri` is the login address from the start of this page, for this service. The place to
return to is the page of that service:
[`/sessions/`](assert:third-party-sessions.rejection.observed "response.body.error_uri.contains('redirect_uri=http%3A%2F%2Flocalhost%3A8000%2Fsessions%2F')")
and the canonical ID of the service, or its
UUID when it has none, as here. A gateway can show this link to the user of the agent.

From then on the session requires reauthentication:

- The next token exchange gets the same answer, and the broker does not ask GitHub again. `example:third-party-sessions.rejection.remembered`
- A manual refresh is answered with
  [`409`](assert:third-party-sessions.rejection.api-state "facts.status") Conflict and the error
  [`refresh_rejected`](assert:third-party-sessions.rejection.api-state "facts.error"). In Alice's list the session has
  [`requires_reauthentication: true`](assert:third-party-sessions.rejection.api-state "facts.requires_reauthentication"), while `access_token_expired` and
  `has_refresh_token` still describe the stored tokens. `example:third-party-sessions.rejection.api-state`

The broker reports only a rejection that it observed. It does not know how long a refresh token
lives, so the list has no refresh-token expiry, and the page shows no such date and no
"Expiring Soon" status. `example:third-party-sessions.page.rejected-with-valid-token`

On the sessions page, the rejection appears as soon as Alice clicks Refresh. The page explains
what happened, and the card changes to "Login required" with the hint "Log in to reconnect": `example:third-party-sessions.page.rejection-banner`

![Sessions page with an error banner and a session that requires login](../../tests/e2e/screenshots/sessions_rejected_refresh_banner.png)

The card no longer offers Refresh. It offers Login next to Terminate, and Login starts the login
for this service with the sessions page as the return address. `example:third-party-sessions.page.login-required`
The card looks the same when Alice opens the page later and the stored access token has not
expired yet: `example:third-party-sessions.page.rejected-with-valid-token`

![Sessions page with a session that requires login and offers Login and Terminate](../../tests/e2e/screenshots/sessions_rejected_refresh_token_login.png)

### Logging in again repairs the session

A completed login clears the Refresh Rejection. The session is usable again, also when the
provider issues no refresh token this time. Such a session works until its access token expires.
After that it requires reauthentication, because the broker has nothing to refresh it with. `example:third-party-sessions.connect.reconnect`

A token exchange is refused with the same kind of link when Alice has no session at all. She
follows the link, logs in at the provider, and lands on the page of the service. The next token
exchange returns her new token, and her **UserGrant** is unchanged. `example:third-party-sessions.service-page.recovery-link`

## When the operator changes the client ID

The provider issued Alice's tokens to one OAuth2 client, the client ID that the service had when
she connected. An administrator can give the service another client ID; the page "Third-party
service registration" shows that update. From then on the broker does not use a token that the
previous client obtained. Alice's session stays in her list, and it requires reauthentication.

In these examples the service has the canonical ID `acme-crm`, and the broker runs at
`http://127.0.0.1:8000`. Alice connected while the client ID was `synthetic-client-A`. Her access
token is valid for one more hour. The administrator changes the client ID to
`synthetic-client-B`. The next token exchange for Alice gets no token: `example:third-party-sessions.client-id.changed`

```http example="third-party-sessions.client-id.changed"
POST /oauth2/token HTTP/1.1
Content-Type: application/x-www-form-urlencoded

grant_type=urn%3Aietf%3Aparams%3Aoauth%3Agrant-type%3Atoken-exchange
&subject_token=…
&subject_token_type=urn%3Aietf%3Aparams%3Aoauth%3Atoken-type%3Aaccess_token
&client_assertion_type=urn%3Aietf%3Aparams%3Aoauth%3Aclient-assertion-type%3Ajwt-bearer
&client_assertion=…
&resource=http%3A%2F%2F127.0.0.1%3A…%2Fresource%2Facme-crm

HTTP/1.1 400 Bad Request
Cache-Control: no-store

{
  "error": "invalid_grant",
  "error_description": "User session is unavailable. Please re-authenticate.",
  "error_uri": "http://127.0.0.1:8000/api/third-party/660e8400-e29b-41d4-a716-446655440030/oauth2/authorize?redirect_uri=http%3A%2F%2F127.0.0.1%3A8000%2Fsessions%2Facme-crm",
  "scope": "http://127.0.0.1:8000/sessions/acme-crm"
}
```

The answer has the form of the answer after a Refresh Rejection. The `error_uri` is the login
address of the service, with the page of that service as the place to return to. `scope` is the
**Virtual Service Scope** of the service. The broker does not ask the provider, and the answer
names neither client ID.

The same rule covers every later use of the session:

- **No refresh.** When the access token has expired, the token exchange gets the same answer, and
  the broker does not send the stored refresh token to the provider. A manual refresh is answered
  with [`409`](assert:third-party-sessions.client-id.no-refresh "response.status where request.path.endsWith('/session/refresh')") Conflict and the error
  [`refresh_unavailable`](assert:third-party-sessions.client-id.no-refresh "response.body.error where request.path.endsWith('/session/refresh')"). `example:third-party-sessions.client-id.no-refresh`
- **No way back.** The administrator sets the client ID to `synthetic-client-A` again. The token
  exchange is still refused, and Alice's list still shows the session with
  [`requires_reauthentication: true`](assert:third-party-sessions.client-id.revert "response.body.data.sessions[0].requires_reauthentication where request.path == '/api/third-party/sessions'"). Its `access_token_expired` is
  [`false`](assert:third-party-sessions.client-id.revert "response.body.data.sessions[0].access_token_expired where request.path == '/api/third-party/sessions'"), because the stored token itself has not expired. `example:third-party-sessions.client-id.revert`
- **Nothing else changes.** Alice's session with another service still gives its token, and her
  **UserGrant** is the same as before. `example:third-party-sessions.client-id.other-services`
- **Impersonation.** An agent needs the service, and a gateway asks for an impersonation token
  for Alice. The broker answers
  [`400`](assert:third-party-sessions.client-id.impersonation "response.status where request.path == '/oauth2/token'") [`invalid_grant`](assert:third-party-sessions.client-id.impersonation "response.body.error where request.path == '/oauth2/token'") with the consent page of the agent as `error_uri`.
  The consent data of the agent lists the service as
  [`not_connected`](assert:third-party-sessions.client-id.impersonation "response.body.data.services[0].connectionStatus where last"). `example:third-party-sessions.client-id.impersonation`

The sessions page shows such a session as it shows a session with a Refresh Rejection: "Login
required" with the hint "Log in to reconnect", Login and Terminate, and no Refresh. `example:third-party-sessions.page.client-id-login-required`

![Sessions page with a session that requires login after a client ID change](../../tests/e2e/screenshots/sessions_client_id_invalidated_login_required.png)

Alice repairs the session in one step. She opens the `error_uri` or clicks Login. The broker
sends her to the provider with the client ID
[`synthetic-client-B`](assert:third-party-sessions.client-id.reconnect "response.headers.location.split('client_id=')[1].split('&')[0] where request.path.endsWith('/oauth2/authorize') && request.target.contains('%2Fsessions%2Facme-crm')"),
and the callback sends her to the page of the service with
[`success=true`](assert:third-party-sessions.client-id.reconnect "response.headers.location.endsWith('success=true') where request.path.endsWith('/oauth2/callback') && response.headers.location.contains('/sessions/acme-crm')").
The broker replaces the tokens of the session. The next token exchange returns the new access
token, and the session no longer requires reauthentication. `example:third-party-sessions.client-id.reconnect`
Alice can also terminate the session, as she can terminate any other session. `example:third-party-sessions.client-id.terminate`

A service can read its client ID from a mounted file. The broker then finds a changed client ID
when it next uses the session, and the result for Alice is the same. The page "Broker credentials
at a third-party service" describes that case.

## The operator's session sweep

The broker refreshes a session on its own only when someone uses it. A session that no agent uses
for a while expires quietly. The **Session Sweep** is the operator's tool against that: one call
to the admin API refreshes every session whose access token expires within a lookahead window.

Four sessions exist. One expires in two minutes, one has expired, one is valid for longer than
the window, and one has no recorded expiry. The operator asks for a ten-minute window: `example:third-party-sessions.sweep.due-sessions`

```http example="third-party-sessions.sweep.due-sessions"
POST /api/sessions/sweep HTTP/1.1
X-Remote-User: admin@example.com
Content-Type: application/json

{"lookahead_duration":"PT10M","page_size":1}

HTTP/1.1 200 OK

{
  "refreshed": 2,
  "skipped": 0,
  "failed": 0,
  "total_evaluated": 2,
  "service_account_sessions_removed": 0,
  "dry_run": false
}
```

The sweep refreshed the two due sessions and did not touch the other two. `page_size` is only the
size of the pages in which the broker reads candidates; here each page holds one session, and the
sweep still finds both. `service_account_sessions_removed` is not about users' sessions; see
[Sessions that belong to an agent](#sessions-that-belong-to-an-agent). The answer comes when the sweep is finished. The broker logs each sweep
once, with the operator as the actor. Each `session.oauth2.token_refreshed` event of the sweep
names the user of the session and the operator as the actor. `example:third-party-sessions.sweep.due-sessions`

### Preview with a dry run

With `dry_run` the sweep only counts. It reports the sessions that it would refresh under
`refreshed`, calls no provider, and changes no session. Here two sessions are due, and the request
names no window, so the configured lookahead applies: `example:third-party-sessions.sweep.dry-run`

```http example="third-party-sessions.sweep.dry-run"
POST /api/sessions/sweep HTTP/1.1
X-Remote-User: admin@example.com
Content-Type: application/json

{"dry_run":true}

HTTP/1.1 200 OK

{
  "refreshed": 2,
  "skipped": 0,
  "failed": 0,
  "total_evaluated": 2,
  "service_account_sessions_removed": 0,
  "dry_run": true
}
```

### Requests that the broker refuses

The broker answers
[`400`](assert:third-party-sessions.sweep.invalid-request "facts.status") Bad Request with the error
[`invalid request body`](assert:third-party-sessions.sweep.invalid-request "facts.error") and starts no sweep
when the request has an unknown property, a `page_size` of zero, or a `lookahead_duration` that is
not a positive ISO 8601 duration of fixed length. `PT10M` and `P1D` are valid; `5m`, `P1M`, and
`PT0S` are not. `example:third-party-sessions.sweep.invalid-request`
A `page_size` above 1000 is refused before the broker reads any session. Without a `page_size`,
the sweep reads pages of the configured size, which is
[100](assert:third-party-sessions.sweep.request-bounds "facts.default_page_size") by default. `example:third-party-sessions.sweep.request-bounds`

A sweep needs an operator identity. A request that reaches the sweep without a Principal gets
[`500`](assert:third-party-sessions.sweep.no-operator "facts.status") Internal Server Error with the error
[`server_misconfiguration`](assert:third-party-sessions.sweep.no-operator "facts.body.contains('server_misconfiguration')"), and no sweep starts. `example:third-party-sessions.sweep.no-operator`

### What the sweep cannot refresh

- **No refresh token.** An expired session without a refresh token counts under
  [`failed`](assert:third-party-sessions.sweep.no-refresh-token "response.body.failed == 1 where request.path == '/api/sessions/sweep'"), and the
  sweep continues with the next session. The session stays as it is, so every later sweep counts
  it again until its user logs in or terminates it. Each time, the broker logs the event
  [`session.oauth2.refresh_failed`](assert:third-party-sessions.sweep.no-refresh-token "facts.refresh_failed_events[0].event") with the user of the session and the operator as the actor. `example:third-party-sessions.sweep.no-refresh-token`
- **Refresh Rejection.** A session whose refresh token the provider rejected is not a candidate.
  It appears in [no count](assert:third-party-sessions.sweep.rejected-skipped "response.body.total_evaluated == 1 && response.body.failed == 0 && response.body.skipped == 0"),
  and the provider is not asked. `example:third-party-sessions.sweep.rejected-skipped`
- **Changed client ID.** A session that a client ID change invalidated is not a candidate. The
  example after this list shows the counts. `example:third-party-sessions.sweep.client-id-invalidated`
- **Changed during the sweep.** A session can change after the sweep listed it. When it was
  refreshed elsewhere or terminated in the meantime, the sweep counts it under
  [`skipped`](assert:third-party-sessions.sweep.skipped "facts.sweep_answer.skipped == 2") and does
  not ask the provider for it. `example:third-party-sessions.sweep.skipped`

In the example for a changed client ID, three sessions are due. The administrator changed the
client ID of the service of the first one, so that session is not a candidate. The second belongs
to a service with mounted credential files, and its file now holds another client ID. The third
was established with the current client ID. A dry run counts the second and the third session,
with a `total_evaluated` of
[2](assert:third-party-sessions.sweep.client-id-invalidated "response.body.total_evaluated where request.path == '/api/sessions/sweep' && 'dry_run' in request.body"), asks no provider, and changes no session. The sweep then refreshes the third
session and finds the changed file for the second one:

```http example="third-party-sessions.sweep.client-id-invalidated"
POST /api/sessions/sweep HTTP/1.1
X-Remote-User: admin@example.com
Content-Type: application/json

{"lookahead_duration":"PT10M"}

HTTP/1.1 200 OK

{
  "refreshed": 1,
  "skipped": 0,
  "failed": 1,
  "total_evaluated": 2,
  "service_account_sessions_removed": 0,
  "dry_run": false
}
```

The second session counts under `failed` this one time. The broker records the changed client ID
on the session, and the next sweep evaluates
[0](assert:third-party-sessions.sweep.client-id-invalidated "response.body.total_evaluated where last") sessions. The provider
is asked once, for the third session. `example:third-party-sessions.sweep.client-id-invalidated`

Two broker replicas can receive a sweep at the same moment. A session that both find is refreshed
[once](assert:third-party-sessions.sweep.two-replicas "facts.refreshed_by_both_replicas == 1"), and the provider sees one request. `example:third-party-sessions.sweep.two-replicas`

### Sessions that belong to an agent

An agent can act for itself, without a user. The broker then gets a token for the agent from a
**Service Account** that the agent links, and keeps it as a **Service Account Session**: a
session that the agent owns, not a user. It has no refresh token.
[Service accounts](service-accounts.md#an-agent-obtains-the-stored-jwt) describes it.

The sweep handles these sessions in a pass of its own. It does not refresh them. It removes
each Service Account Session whose agent has no **Agent Grant** any more or no longer links
the account, and counts them in `service_account_sessions_removed`.

Three agents each have a Service Account Session. An administrator deleted the Agent Grant of
the first and removed the link of the second. One user session is due for a refresh. The sweep
answers with
[1](assert:third-party-sessions.sweep.service-account-sessions "response.body.refreshed where request.path == '/api/sessions/sweep'") under `refreshed`, a `total_evaluated` of
[1](assert:third-party-sessions.sweep.service-account-sessions "response.body.total_evaluated where request.path == '/api/sessions/sweep'"), and
[2](assert:third-party-sessions.sweep.service-account-sessions "response.body.service_account_sessions_removed where request.path == '/api/sessions/sweep'") under `service_account_sessions_removed`.
The counts for users' sessions do not include the agents' sessions. The user session is
refreshed with its refresh token as before, and the provider gets that one request. For each
removed session the broker logs one `session.service_account.removed` event that names the
agent and the reason, and no Principal. The third agent keeps its session and still gets its
token. `example:third-party-sessions.sweep.service-account-sessions`

### The scheduled run

The broker has no scheduler of its own. The Helm chart can run the sweep for the operator: when
the option is enabled, it creates a CronJob that calls `POST /api/sessions/sweep` on the admin
service every hour with a lookahead of `PT2H`, and never runs two jobs at once. The job calls the
admin service inside the cluster and sends the host name of the admin public URL in the `Host`
header. `example:third-party-sessions.sweep.scheduled`

- A failed job is not retried, unless the operator sets a number of retries. `example:third-party-sessions.sweep.scheduled-retries`
- A header with a secret, such as `Authorization`, can come from a mounted file. The job reads
  the file when it runs, and the rendered manifest does not contain the value. `example:third-party-sessions.sweep.scheduled-file-headers`
- The chart refuses to render the job when the sweep has no identity for the admin API, when the
  request timeout is not shorter than the deadline of the job, when a TLS client certificate has
  no key, or when the lookahead is not a positive ISO 8601 duration. `example:third-party-sessions.sweep.scheduled-invalid`

### Metrics

The operator can watch the result in metrics. A gauge reports, for each service, how many sessions
are valid, expiring, or expired, and whether they can be refreshed. `example:third-party-sessions.metrics.health-per-service`

- Each sweep adds one run to the histogram `oauth2session.sweep.duration`, with its outcome and
  whether it was a dry run. `example:third-party-sessions.metrics.sweep-runs`
  The outcome is
  [`completed`](assert:third-party-sessions.metrics.sweep-runs "'completed/false' in facts.sweep_runs && 'completed/true' in facts.sweep_runs"), `rejected`, `canceled`, or `aborted`. `example:third-party-sessions.metrics.sweep-outcomes`
- `oauth2session.sweep.refreshed` and `oauth2session.sweep.failed` count the sessions of a sweep
  for each service. A failure carries its reason as `failure_detail`. `example:third-party-sessions.metrics.refresh-outcomes`
  `oauth2session.sweep.skipped` counts
  [the skipped sessions](assert:third-party-sessions.sweep.skipped "facts.skipped_counter == facts.sweep_answer.skipped"). `example:third-party-sessions.sweep.skipped`
- `oauth2session.proactive_refresh.triggered` and `oauth2session.proactive_refresh.failed` count the background
  refreshes in the same way. `example:third-party-sessions.metrics.background-refresh`

The page "Observability and audit" describes the metrics.

## Alice terminates a session

Alice can end a session at any time. The broker deletes the session with its tokens: `example:third-party-sessions.terminate.pending-login`

```http example="third-party-sessions.terminate.pending-login"
DELETE /api/third-party/660e8400-e29b-41d4-a716-446655440010/session HTTP/1.1
X-Remote-User: user@example.com

HTTP/1.1 200 OK

{
  "message": "session terminated successfully"
}
```

In this scenario Alice had started a login in another tab before she terminated the session. When
that login completes afterwards, the broker does not bring the session back. It sends her to the
sessions page with an error:

```http example="third-party-sessions.terminate.pending-login"
GET /api/third-party/660e8400-e29b-41d4-a716-446655440010/oauth2/callback?code=mock-auth-code-123&state=… HTTP/1.1
X-Remote-User: user@example.com

HTTP/1.1 302 Found
Location: /sessions?error=callback_failed&error_description=Authorization+failed+-+please+try+again

<a href="/sessions?error=callback_failed&amp;error_description=Authorization+failed+-+please+try+again">Found</a>.
```

Agents that depended on the session can no longer get Alice's GitHub token. The next token
exchange is answered with
[`400`](assert:third-party-sessions.terminate.pending-login "response.status where last") [`invalid_grant`](assert:third-party-sessions.terminate.pending-login "facts.final_exchange_error"). `example:third-party-sessions.terminate.pending-login`

## Not yet on this page

- The text of the warning dialog that lists the dependent agents before Alice confirms Terminate.
  The browser scenario of the service page confirms and cancels the dialog but does not read it.
- Login from the page of one service in a browser, and that page for a service that does not
  exist. The scenarios prove both through the API only.
- What the browser receives for a callback with an expired `state`. A test proves only that the
  broker refuses the callback.
- A short provider outage during a refresh. The page "Token exchange" has that example.
- A client ID change while a refresh or a login for the same session is in progress. Only unit
  tests cover these cases.
- The session-health gauge for a session that a client ID change invalidated. Only unit and
  storage tests cover it.
- The sessions that the upgrade to this behavior invalidates. A migration test covers them.
- A provider token that an ExtProc gateway cached before the client ID changed. No scenario
  covers it.
- The consent screen in a browser for a service whose session a client ID change invalidated.
  The scenario reads the consent data through the API only.
- A scheduled run with a target URL of its own or with TLS client files. No test renders such a
  job.
- A dry run of the sweep while Service Account Sessions exist, and a Service Account Session
  whose Agent Grant expired. No scenario covers them.

## Sources

The behavior on this page was decided in `specs/008-thirdparty-oauth2-sessions/spec.md`,
`specs/029-proactive-token-refresh/spec.md`, `specs/053-session-auto-refresh/spec.md`,
`specs/023-extproc-mcp-elicitation/spec.md`, `specs/034-provider-auth-params/spec.md`,
`specs/042-thirdparty-public-pkce/spec.md`, `specs/055-incremental-service-authorization/spec.md`,
`specs/20261202-140239-client-id-session-invalidation/spec.md`,
`specs/20261218-123735-agent-token-exchange/spec.md`,
`adrs/038-proactive-token-refresh.md`, `adrs/046-observed-refresh-token-rejection.md`,
`adrs/20261106-141214-service-session-recovery-return.md`,
`adrs/20261106-141214-virtual-service-scopes.md`,
`adrs/20261212-221836-client-id-session-invalidation.md`, and
`adrs/20261218-132438-agent-subject-token-exchange.md`. The contracts are `api/enduser/openapi.yaml` and
`api/admin/openapi.yaml`. The scenarios are in `tests/e2e/session_reliability_test.go`,
`tests/e2e/proactive_token_refresh_test.go`, `tests/e2e/third_party_session_tenant_isolation_test.go`,
`tests/e2e/session_metrics_test.go`, `tests/e2e/provider_authorization_params_test.go`,
`tests/e2e/thirdparty_public_client_test.go`, `tests/e2e/service_session_page_test.go`,
`tests/e2e/client_id_session_invalidation_test.go`,
`tests/e2e/service_account_session_lifecycle_test.go`,
`tests/e2e/frontend/client_id_invalidation_test.go`,
`tests/e2e/frontend/session_refresh_button_test.go`, `tests/e2e/frontend/incremental_authorization_test.go`,
`tests/e2e/frontend/selection_preservation_test.go`, `tests/integration/oauth2_sessions_api_test.go`,
`tests/integration/user_sessions_test.go`, and `tests/integration/helm_chart_test.go`. Unit tests
under `internal/domain/oauth2session/` and `internal/adapters/http/` prove the claims with a
"unit test" badge.

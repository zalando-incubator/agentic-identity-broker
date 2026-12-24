---
title: "Token issuance and refresh"
description: Living specification of how an agent gets an access token from the broker's own authorization server, and a refresh token that stops working when the user's consent ends. Every example on this page is checked against tests.
---

# Token issuance and refresh

An agent needs an access token before a gateway lets it call anything. In `local` mode the broker
issues that token itself. In `hybrid` mode it does the same for every agent that has no upstream
client ID. This page describes what the agent sends, what it gets back, and when a refresh token
stops working, in the order an agent developer meets the behavior.

:::note How to read this page
This is a living specification. A badge after a sentence links to the test that proves it and
names its type: "e2e test" for an acceptance scenario on a running broker, "integration test", or
"unit test". Each HTTP exchange shown here is compared with what its scenario really sent and
received. `just living-docs` runs the comparison and fails when the page and the broker disagree.
UUIDs and timestamps are synthetic. The check compares timestamps by shape and UUIDs by which of
them are equal.
:::

## The cast

The **Agent** *Research Assistant* is registered with the redirect URI
`https://client.example.com/cb` and no upstream client ID. Its OAuth2 `client_id` is its UUID,
`550e8400-e29b-41d4-a716-446655440000`. An administrator, `admin@example.com`, gave it a client
secret.

Alice uses the Research Assistant. In the acceptance suite her **Principal** is
`user@example.com`. A reverse proxy in front of the broker authenticates her and passes her
identity in `X-Remote-User`.

A gateway receives the agent's calls. It verifies each access token with the public keys that the
broker publishes. On this page it is the **token verifier**.

Which mode the broker runs in, and what it publishes about itself, is on the page
[Authorization server modes](authorization-server-modes.md).

## A token for the agent itself

Some work has no user. The Research Assistant then asks for a token in its own name with the
client-credentials grant: `example:token-issuance-and-refresh.client-credentials.issue`

```http example="token-issuance-and-refresh.client-credentials.issue"
POST /oauth2/token HTTP/1.1
Content-Type: application/x-www-form-urlencoded

grant_type=client_credentials
&client_id=550e8400-e29b-41d4-a716-446655440000
&client_secret=…

HTTP/1.1 200 OK
Cache-Control: no-store
Content-Type: application/json

{
  "access_token": "…",
  "expires_in": 3600,
  "token_type": "Bearer"
}
```

The access token is a signed JWT. Its lifetime is the configured `token_ttl`, here
[one hour](assert:token-issuance-and-refresh.client-credentials.issue "response.body.expires_in == 3600"). This response has [no refresh token](assert:token-issuance-and-refresh.client-credentials.issue "!('refresh_token' in response.body)").
The agent can ask again with its secret at any time.

A gateway can exchange this token for a token of a third-party service when an administrator
gave the agent a grant and a service account of its own; see [Token exchange](token-exchange.md#an-agent-that-acts-for-itself).

The operator did nothing to prepare a signing key for this exchange. A broker that starts in
`local` mode without a signing key creates one,
[marks it as current](assert:token-issuance-and-refresh.signing-keys.first-key "response.body.items.size() == 1 && response.body.items[0].is_current where request.path == '/api/oauth2-server/signing-keys'"), and
[publishes its public half](assert:token-issuance-and-refresh.signing-keys.first-key "response.body.keys.size() == 1 where request.path == '/oauth2/jwks.json'"). `example:token-issuance-and-refresh.signing-keys.first-key`

A wrong client secret gets [`401`](assert:token-issuance-and-refresh.client-credentials.wrong-secret "response.status where request.path == '/oauth2/token'") Unauthorized, the error
[`invalid_client`](assert:token-issuance-and-refresh.client-credentials.wrong-secret "response.body.error where request.path == '/oauth2/token'"), and
[no token](assert:token-issuance-and-refresh.client-credentials.wrong-secret "!('access_token' in response.body) where request.path == '/oauth2/token'"). `example:token-issuance-and-refresh.client-credentials.wrong-secret`

### Allowed scopes limit what the agent can ask for

An agent can carry a list of allowed scopes. Suppose the administrator limits the Research
Assistant to the scope `read`. A token request for the scope `admin` is then rejected with
[`400`](assert:token-issuance-and-refresh.client-credentials.scope-limit "response.status where request.path == '/oauth2/token'") Bad Request and the error
[`invalid_scope`](assert:token-issuance-and-refresh.client-credentials.scope-limit "response.body.error where request.path == '/oauth2/token'"). `example:token-issuance-and-refresh.client-credentials.scope-limit`
An agent without such a list can request any scope, as in the examples that follow.

The same list limits an authorization request. Inside the broker, a scope outside the list is
the error `invalid_scope`, and the request yields no code. `example:token-issuance-and-refresh.authorization-code.scope-limit`

## A token on Alice's behalf

When the Research Assistant works for Alice, it uses the authorization-code flow. Alice has
already given the agent a **UserGrant**.

The agent creates a random code verifier and sends its SHA-256 hash, the code challenge, with the
authorization request. Alice's browser carries that request to the broker: `example:token-issuance-and-refresh.consent.grant-deleted`

```http example="token-issuance-and-refresh.consent.grant-deleted"
GET /oauth2/authorize?client_id=550e8400-e29b-41d4-a716-446655440000&code_challenge=…&code_challenge_method=S256&redirect_uri=https%3A%2F%2Fclient.example.com%2Fcb&response_type=code&scope=read+offline_access&state=refresh-consent HTTP/1.1
X-Remote-User: user@example.com

HTTP/1.1 302 Found
Location: https://client.example.com/cb?code=…&state=refresh-consent

<a href="…">Found</a>.
```

The broker does not ask Alice to sign in again or to confirm anything. It trusts the identity in
`X-Remote-User`, finds her grant, and sends the browser back to the agent with a one-time code and
[the agent's `state`](assert:token-issuance-and-refresh.consent.grant-deleted "response.headers.location.contains('state=refresh-consent') where request.path == '/oauth2/authorize'").

The agent then exchanges the code. It proves that it started the flow by sending the verifier:

```http example="token-issuance-and-refresh.consent.grant-deleted"
POST /oauth2/token HTTP/1.1
Content-Type: application/x-www-form-urlencoded

grant_type=authorization_code
&client_id=550e8400-e29b-41d4-a716-446655440000
&client_secret=…
&code=…
&code_verifier=…
&redirect_uri=https%3A%2F%2Fclient.example.com%2Fcb

HTTP/1.1 200 OK
Cache-Control: no-store
Content-Type: application/json

{
  "access_token": "…",
  "expires_in": 3600,
  "refresh_token": "…",
  "scope": "read offline_access",
  "token_type": "Bearer"
}
```

The same flow with only the scope `read` also ends with an access token of type
[`Bearer`](assert:token-issuance-and-refresh.authorization-code.pkce-flow "response.body.token_type where request.path == '/oauth2/token'"). `example:token-issuance-and-refresh.authorization-code.pkce-flow`

### The code challenge is not optional

An authorization request without a code challenge yields no code. The broker answers with an
error, either directly or as an `error` parameter on the redirect. `example:token-issuance-and-refresh.authorization-code.pkce-required`
The reason is that a code can leak on its
way through the browser, and the verifier is the only proof that the party that redeems the code
also started the flow.

Two rules at the token endpoint follow from the same reason:

- A code presented with a verifier that does not fit the challenge is rejected with
  [`400`](assert:token-issuance-and-refresh.authorization-code.wrong-verifier "response.status where request.path == '/oauth2/token'") Bad Request and the error
  [`invalid_grant`](assert:token-issuance-and-refresh.authorization-code.wrong-verifier "response.body.error where request.path == '/oauth2/token'"). `example:token-issuance-and-refresh.authorization-code.wrong-verifier`
- A code works once. A second exchange of the same code is rejected with
  [`400`](assert:token-issuance-and-refresh.authorization-code.code-replay "response.status where last") Bad Request and the error
  [`invalid_grant`](assert:token-issuance-and-refresh.authorization-code.code-replay "response.body.error where last"), even with the right verifier. `example:token-issuance-and-refresh.authorization-code.code-replay`

Inside the broker, a missing code challenge is the error `invalid_request`. `example:token-issuance-and-refresh.authorization-code.pkce-required-error`
A wrong verifier and a replayed code are both the error `invalid_grant`. `example:token-issuance-and-refresh.authorization-code.wrong-verifier-error` `example:token-issuance-and-refresh.authorization-code.code-replay-error`
A code also has an expiry time. After that time the broker refuses the code with
[`invalid_grant`](assert:token-issuance-and-refresh.authorization-code.expired-code "facts.expired_code_error"),
even with the right verifier. `example:token-issuance-and-refresh.authorization-code.expired-code`

### An agent without a secret

An agent that cannot keep a secret, such as a desktop application, runs the same flow and
[leaves `client_secret` out](assert:token-issuance-and-refresh.authorization-code.public-client "!('client_secret' in request.body) where request.path == '/oauth2/token'") of the token request. The code verifier takes its place as the proof. `example:token-issuance-and-refresh.authorization-code.public-client`
How an agent gets a secret, or identifies itself in another way, belongs to client registration
and authentication.

### No grant, no code

A user who never delegated anything to the Research Assistant does not get a code. The broker
[redirects the browser](assert:token-issuance-and-refresh.authorization-code.consent-gate "facts.authorize_status == 302") to the agent's consent view under `/agents/` instead. `example:token-issuance-and-refresh.authorization-code.consent-gate`
The flow continues after the user has decided there. The page
[Authorization server modes](authorization-server-modes.md) shows this redirect as an exchange.

## Custom claims in the token

An operator can add claims to every token that the broker issues. The setting
`token_claims_expression` holds a CEL expression that returns a map. With

```yaml
oauth2_authorization_server:
  mode: local
  local:
    token_claims_expression: '{"pemail": principal.email, "pname": principal.display_name}'
```

the access token from Alice's authorization-code flow carries the claims `pname` and `pemail`.
Because `X-Remote-User` gives the broker only an identifier,
[`pname` equals her Principal](assert:token-issuance-and-refresh.claims.custom "jwt(response.body.access_token).pname == jwt(response.body.access_token).sub where request.path == '/oauth2/token'") and `pemail` is
[an empty string](assert:token-issuance-and-refresh.claims.custom "jwt(response.body.access_token).pemail == '' where request.path == '/oauth2/token'"). A token that the agent later obtains with a
refresh token carries the same two claims. `example:token-issuance-and-refresh.claims.custom`

The broker compiles the expression before it issues any token, and rejects an expression that is
not valid CEL. `example:token-issuance-and-refresh.claims.invalid-expression`

### Claims from the agent's labels

The expression can read the labels of the Agent that the token is for, as `agent.labels`. The
broker adds no label by itself. The operator selects each label in the expression:

```yaml
token_claims_expression: '{"team": "team" in agent.labels ? agent.labels["team"] : "unassigned"}'
```

The administrator gives the Research Assistant the label `team` with the value `platform`. The
next token from the client-credentials grant carries the claim `team` with the value
[`platform`](assert:token-issuance-and-refresh.claims.agent-labels "jwt(response.body.access_token).team").
The administrator changes the label to `research`, and the next token says
[`research`](assert:token-issuance-and-refresh.claims.agent-labels "jwt(response.body.access_token).team").
The administrator removes all labels, and the next token says
[`unassigned`](assert:token-issuance-and-refresh.claims.agent-labels "jwt(response.body.access_token).team").
The broker reads the labels at each token request. The first token does not change: it still says
[`platform`](assert:token-issuance-and-refresh.claims.agent-labels "facts.first_token_team") until it expires. `example:token-issuance-and-refresh.claims.agent-labels`

`agent.labels` is always a map of strings. It is
[empty](assert:token-issuance-and-refresh.claims.label-projection "facts.label_count_without_labels == 0") for an agent without labels. Keys and
values arrive unchanged, an empty value included. The expression can return the whole map as one
claim. It cannot see the agent's annotations. `example:token-issuance-and-refresh.claims.label-projection`

An expression that reads a label without the `in` test fails for an agent that has no such label.
Suppose the expression is `{"team": agent.labels["team"]}` and the Research Assistant has no
labels. The broker then
[issues no token](assert:token-issuance-and-refresh.claims.missing-label "!('access_token' in response.body)"): `example:token-issuance-and-refresh.claims.missing-label`

```http example="token-issuance-and-refresh.claims.missing-label"
POST /oauth2/token HTTP/1.1
Content-Type: application/x-www-form-urlencoded

grant_type=client_credentials
&client_id=550e8400-e29b-41d4-a716-446655440000
&client_secret=…

HTTP/1.1 500 Internal Server Error
Content-Type: application/json

{
  "error": "server_error",
  "error_description": "internal server error"
}
```

When the broker issues a token through [impersonation](impersonation.md), `agent.labels` holds
the labels of the target Agent. A `labels` claim in the subject token has no effect: with the
label `team` set to `platform` on the target and `caller-controlled` in the subject token, the
issued token says [`platform`](assert:token-issuance-and-refresh.claims.target-labels "jwt(response.body.access_token).team where request.path == '/oauth2/token'"). `example:token-issuance-and-refresh.claims.target-labels` The same is true when the subject
is the target Agent itself, `example:token-issuance-and-refresh.claims.target-labels-agent-subject` and when the rule
accepts an unverified subject. `example:token-issuance-and-refresh.claims.target-labels-unverified`

### Base claims stay as the broker set them

Every access token carries `iss`, `sub`, `iat`, `exp`, `jti`, `scope`, and `agent_id`. The claim
`agent_id` is the agent's UUID. In a token from the authorization-code flow, `sub` is
[the user's Principal](assert:token-issuance-and-refresh.claims.standard-authorization-code "facts.token_sub == 'user@example.com'"). `example:token-issuance-and-refresh.claims.standard-authorization-code` In a token from the client-credentials
grant, `sub` is the agent's UUID. An expression cannot replace these claims: with `"sub"` and
`"agent_id"` in the expression, the token still carries
[the agent's UUID in both](assert:token-issuance-and-refresh.claims.agent-labels "jwt(response.body.access_token).sub == request.body.client_id && jwt(response.body.access_token).agent_id == request.body.client_id where request.path == '/oauth2/token'"). `example:token-issuance-and-refresh.claims.agent-labels`

## Staying authorized after the access token expires

An access token lasts
[an hour](assert:token-issuance-and-refresh.refresh.offline-access "response.body.expires_in == 3600 where request.path == '/oauth2/token'"). An agent that works longer needs a refresh token, and it has to ask for one: the broker
[returns a refresh token](assert:token-issuance-and-refresh.refresh.offline-access "'refresh_token' in response.body where request.path == '/oauth2/token'") only when the authorization request includes the
scope `offline_access`. `example:token-issuance-and-refresh.refresh.offline-access` Without that
scope the token response has
[no `refresh_token` member](assert:token-issuance-and-refresh.refresh.no-offline-access "!('refresh_token' in response.body) where request.path == '/oauth2/token'"). `example:token-issuance-and-refresh.refresh.no-offline-access`
An agent that identifies itself with a client metadata document must also declare the grant type
`refresh_token` in that document. Without it, the agent gets no refresh token, even with
`offline_access`. `example:token-issuance-and-refresh.refresh.grant-type-not-declared` The setting `refresh_token_ttl` has
a default of [30 days](assert:token-issuance-and-refresh.refresh.default-lifetime "facts.refresh_token_ttl == 30 * 24 * 3600 * 1000000000"). `example:token-issuance-and-refresh.refresh.default-lifetime`

When the access token is about to expire, the agent trades the refresh token for a new pair.
Alice is not involved: `example:token-issuance-and-refresh.refresh.rotation`

```http example="token-issuance-and-refresh.consent.grant-deleted"
POST /oauth2/token HTTP/1.1
Content-Type: application/x-www-form-urlencoded

grant_type=refresh_token
&client_id=550e8400-e29b-41d4-a716-446655440000
&client_secret=…
&refresh_token=…

HTTP/1.1 200 OK
Cache-Control: no-store
Content-Type: application/json

{
  "access_token": "…",
  "expires_in": 3600,
  "refresh_token": "…",
  "scope": "read offline_access",
  "token_type": "Bearer"
}
```

The response carries
[a new refresh token, different from the one the agent sent](assert:token-issuance-and-refresh.refresh.rotation "response.body.refresh_token != request.body.refresh_token where request.path == '/oauth2/token' && request.body.grant_type == 'refresh_token'"). The agent must
store it, because the new token is the only one that works from now on.

### A refresh token works once

Each refresh token is good for one exchange. If the agent, or someone who copied the token, sends
a refresh token that was already used,
[the broker refuses](assert:token-issuance-and-refresh.refresh.reuse "response.status == 400 && response.body.error == 'invalid_grant' where last"): `example:token-issuance-and-refresh.refresh.reuse`

```http example="token-issuance-and-refresh.consent.grant-deleted"
POST /oauth2/token HTTP/1.1
Content-Type: application/x-www-form-urlencoded

grant_type=refresh_token
&client_id=550e8400-e29b-41d4-a716-446655440000
&client_secret=…
&refresh_token=…

HTTP/1.1 400 Bad Request
Content-Type: application/json

{
  "error": "invalid_grant",
  "error_description": "The provided authorization grant (e.g., authorization code, resource owner credentials) or refresh token is invalid, expired, revoked, does not match the redirection URI used in the authorization request, or was issued to another client."
}
```

The request is identical to the successful one before it. Only the history of the token differs.

## Refresh ends when consent ends

A refresh token lets the agent act for Alice without her. That is acceptable only while her
grant stands. The broker therefore ties every refresh token to the grant under which it was
issued, and checks that grant again at each refresh.

Alice revokes her grant for the Research Assistant:

```http example="token-issuance-and-refresh.consent.grant-deleted"
DELETE /api/consent/agents/550e8400-e29b-41d4-a716-446655440000/grants HTTP/1.1
X-Remote-User: user@example.com

HTTP/1.1 204 No Content
```

The agent still holds a refresh token that it has never used. Its next refresh fails with the same
[`invalid_grant`](assert:token-issuance-and-refresh.consent.grant-deleted "facts.refused_refresh_answer.error") answer as a reused token, and the response contains
[no tokens](assert:token-issuance-and-refresh.consent.grant-deleted "!('access_token' in facts.refused_refresh_answer) && !('refresh_token' in facts.refused_refresh_answer)"). `example:token-issuance-and-refresh.consent.grant-deleted`
The answer does not say why. An agent that receives `invalid_grant` has one way forward: start a
new authorization-code flow, which leads Alice to the consent view.

The other ways in which consent can end have the same effect:

| What happens | Next refresh with the old token |
|---|---|
| Alice's grant passes its expiry time | [`invalid_grant`](assert:token-issuance-and-refresh.consent.grant-expired "response.body.error where last") `example:token-issuance-and-refresh.consent.grant-expired` |
| The administrator deletes the agent's client credentials, and the agent tries to continue without a secret | [`invalid_grant`](assert:token-issuance-and-refresh.consent.credentials-deleted "response.body.error where last") `example:token-issuance-and-refresh.consent.credentials-deleted` |
| The administrator deletes the agent | [An error](assert:token-issuance-and-refresh.consent.agent-deleted "'error' in response.body where last") and [no tokens](assert:token-issuance-and-refresh.consent.agent-deleted "!('access_token' in response.body) && !('refresh_token' in response.body) where last") `example:token-issuance-and-refresh.consent.agent-deleted` |

An agent without a secret is treated the same way: when Alice deletes her grant, its refresh token
[stops working](assert:token-issuance-and-refresh.consent.public-client "facts.refused_refresh_answer.error == 'invalid_grant'"). `example:token-issuance-and-refresh.consent.public-client`

Every scenario in this section passes in `local` mode and, for an agent without an upstream
client ID, in `hybrid` mode.

### A new grant does not revive an old refresh token

Suppose Alice revokes her grant and gives the Research Assistant a new one a minute later. The
refresh token from before the revocation
[stays dead](assert:token-issuance-and-refresh.consent.regrant "facts.refused_refresh_answer.error == 'invalid_grant'"). The agent gets
[a working refresh token](assert:token-issuance-and-refresh.consent.regrant "response.status == 200 && 'refresh_token' in response.body where last") only
through a new authorization-code flow under the new grant. `example:token-issuance-and-refresh.consent.regrant`
A revocation that could be undone by granting again would not be a revocation: Alice may have
granted less the second time.

A grant that expired has the same protection. When Alice renews her expired grant, the broker
revokes the refresh tokens that the agent holds for her, and writes an audit record with the
trigger
[`expired_grant_renewed`](assert:token-issuance-and-refresh.consent.expired-grant-renewal "facts.audit_trigger") and
[the number of revoked tokens](assert:token-issuance-and-refresh.consent.expired-grant-renewal "facts.revoked_token_count == 1"). The tokens of other users stay
valid. A new consent decision on a grant that is still active revokes nothing. `example:token-issuance-and-refresh.consent.expired-grant-renewal`

### What the broker records

Each refresh that the broker refuses because of the grant writes a log record with the reason:
[`grant_missing`](assert:token-issuance-and-refresh.consent.grant-recheck "facts.reason_grant_missing"),
[`grant_expired`](assert:token-issuance-and-refresh.consent.grant-recheck "facts.reason_grant_expired"), or
[`grant_mismatch`](assert:token-issuance-and-refresh.consent.grant-recheck "facts.reason_grant_mismatch"). The agent still sees only
[`invalid_grant`](assert:token-issuance-and-refresh.consent.grant-recheck "facts.refused_error_code").
A refresh token that was stored without a grant is an exception to the grant check. The broker
accepts it once if it was issued after Alice's current grant was created, and ties its successor
to that grant. It refuses such a token if the token is older than the grant. `example:token-issuance-and-refresh.consent.grant-recheck`

The log records for an issued token and for a failed refresh carry the trace ID, the actor, and
the calling peer of the request. `example:token-issuance-and-refresh.audit.refresh-log-context`

## Signing keys, as a token verifier sees them

The token verifier reads the broker's public keys from `/oauth2/jwks.json`. It picks the key by
the `kid` in the header of each token. Key rotation is designed so that a verifier that caches
this key set never meets a token that it cannot check.

The administrator starts a rotation by adding a key: `example:token-issuance-and-refresh.signing-keys.rotation`

```http example="token-issuance-and-refresh.signing-keys.rotation"
POST /api/oauth2-server/signing-keys HTTP/1.1
X-Remote-User: admin@example.com
Content-Type: application/json

{
  "algorithm": "ES256"
}

HTTP/1.1 201 Created
Content-Type: application/json

{
  "kid": "770e8400-e29b-41d4-a716-446655440001",
  "algorithm": "ES256",
  "is_current": true,
  "activates_at": "2026-10-30T09:10:00Z",
  "created_at": "2026-10-30T09:00:00Z"
}
```

The new key is
[published at once, next to the old one](assert:token-issuance-and-refresh.signing-keys.rotation "response.body.keys.size() == 2 where request.path == '/oauth2/jwks.json'"). It does not sign yet:
[`activates_at` lies after `created_at`](assert:token-issuance-and-refresh.signing-keys.rotation "response.body.activates_at != response.body.created_at where request.method == 'POST' && request.path == '/api/oauth2-server/signing-keys'"), and a token issued in between still carries
[the `kid` of the old key](assert:token-issuance-and-refresh.signing-keys.rotation "facts.overlap_token_kid != response.body.kid where request.method == 'POST' && request.path == '/api/oauth2-server/signing-keys'"). The
delay gives verifiers time to fetch the new public key before the first token arrives that needs
it.

An administrator who does not want to wait can promote the key:

```http example="token-issuance-and-refresh.signing-keys.rotation"
PUT /api/oauth2-server/signing-keys/770e8400-e29b-41d4-a716-446655440001/current HTTP/1.1
X-Remote-User: admin@example.com

HTTP/1.1 200 OK
Content-Type: application/json

{
  "kid": "770e8400-e29b-41d4-a716-446655440001",
  "algorithm": "ES256",
  "is_current": true,
  "activates_at": "2026-10-30T09:00:00Z",
  "created_at": "2026-10-30T09:00:00Z"
}
```

From this moment new tokens carry
[the new `kid`](assert:token-issuance-and-refresh.signing-keys.rotation "facts.promoted_token_kid == response.body.kid where request.method == 'PUT'"). The old key
[stays in the published key set](assert:token-issuance-and-refresh.signing-keys.rotation "response.body.keys.size() == 2 where last"), so
tokens that it signed remain verifiable until they expire.

### Removing a key ends the tokens that it signed

Once the old tokens have expired, the administrator deletes the old key. It
[disappears from the published key set](assert:token-issuance-and-refresh.signing-keys.removal "response.body.keys.size() == 1 where request.path == '/oauth2/jwks.json'"), and a token that it signed no longer passes verification. `example:token-issuance-and-refresh.signing-keys.removal`

The broker refuses a removal that would leave it unable to sign. The key that still signs tokens
while its successor waits for `activates_at` cannot be deleted: `example:token-issuance-and-refresh.signing-keys.removal-refused`

```http example="token-issuance-and-refresh.signing-keys.removal-refused"
DELETE /api/oauth2-server/signing-keys/660e8400-e29b-41d4-a716-446655440002 HTTP/1.1
X-Remote-User: admin@example.com

HTTP/1.1 409 Conflict
Content-Type: application/json

{
  "error": "current_key",
  "message": "wait for the promoted signing key to activate or promote a different key before removing the key still signing tokens"
}
```

The only key that exists cannot be deleted either. The answer is also [`409`](assert:token-issuance-and-refresh.signing-keys.last-key "response.status where request.method == 'DELETE'") Conflict. `example:token-issuance-and-refresh.signing-keys.last-key`

## Not yet on this page

- The error code in the HTTP answer for a missing code challenge. The scenario accepts a direct
  error or a redirect with an `error` parameter; a unit test proves the code inside the broker.
  The 60-second lifetime of a code is not tested.
- The moment at which a refresh token expires (`refresh_token_ttl`), and the rule that only the
  client that received a refresh token can redeem it.
- Access tokens that are already issued stay valid until they expire when a grant ends.
- The content of the audit record for token issuance, and custom claims from labels in tokens
  from the authorization-code flow, from a refresh, and in `hybrid` mode. The scenarios for labels
  use the client-credentials grant and impersonation in `local` mode.

## Sources

The behavior on this page was decided in `specs/025-oauth2-server/spec.md`,
`specs/033-offline-access-refresh/spec.md`, `specs/049-fix-refresh-consent/spec.md`,
`specs/030-hybrid-oauth-modes/spec.md`, and
`specs/20261204-153127-agent-label-token-claims/spec.md`, with `adrs/014-oauth2-server-mode.md`
and `adrs/20261204-153127-agent-label-token-claims.md`. The contracts are
`api/enduser/openapi.yaml` and `api/admin/openapi.yaml`. The scenarios are in
`tests/e2e/oauth2_authorize_e2e_test.go`, `tests/e2e/oauth2_token_e2e_test.go`,
`tests/e2e/oauth2_server_mode_e2e_test.go`, `tests/e2e/oauth2_signing_keys_e2e_test.go`,
`tests/e2e/refresh_consent_e2e_test.go`, `tests/e2e/agent_label_claims_test.go`, and
`tests/e2e/agent_subject_impersonation_test.go`. The unit tests are in
`internal/domain/oauth2server/`, `internal/domain/consent/service_lifecycle_test.go`,
`internal/adapters/http/enduser/oauth2_token_test.go`, and `internal/ports/config_test.go`.

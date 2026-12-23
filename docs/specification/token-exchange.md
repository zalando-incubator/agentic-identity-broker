---
title: "Token exchange"
description: Living specification of how a gateway swaps a user's token for that user's token at a third-party service. Every example on this page is checked against tests.
---

# Token exchange

An agent calls a third-party API on behalf of a user. The agent never holds the user's third-party
token. A gateway in front of the API asks the broker for that token at the moment of the call. This
page describes that request and each answer the gateway can get, in the order of the broker's
checks. Most of the page is about a user's token. An agent can also act for itself, without a
user; [An agent that acts for itself](#an-agent-that-acts-for-itself) describes that exchange.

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
[`user@example.com`](assert:token-exchange.exchange.success "response.body.principal"). She gave the agent a **UserGrant** that covers the provider *GitHub*, and she
connected her GitHub account, so the broker holds a **UserSession** with her GitHub tokens.

GitHub is registered as a **ThirdpartyOAuth2Service** with the protected resource
[`https://api.github.com`](assert:token-exchange.exchange.success "request.body.resource").

A **Privileged Client**, here an API gateway, sits between the agent and GitHub. The agent sends
its request with a token that names Alice in `sub` and the agent's UUID in `azp`. This token is
the *subject token*. The gateway also holds a signed JWT of its own, the **ClientAssertion**. The
broker runs at [`http://localhost:8000`](assert:token-exchange.grant.missing "response.body.error_uri.substring(0, 21)") in these examples.

## One request, one third-party token

The gateway sends the subject token, its ClientAssertion, and the resource that the agent wants to
reach. The broker answers with Alice's GitHub access token: `example:token-exchange.exchange.success`

```http example="token-exchange.exchange.success"
POST /oauth2/token HTTP/1.1
Content-Type: application/x-www-form-urlencoded

grant_type=urn%3Aietf%3Aparams%3Aoauth%3Agrant-type%3Atoken-exchange
&subject_token=…
&subject_token_type=urn%3Aietf%3Aparams%3Aoauth%3Atoken-type%3Aaccess_token
&client_assertion_type=urn%3Aietf%3Aparams%3Aoauth%3Aclient-assertion-type%3Ajwt-bearer
&client_assertion=…
&resource=https%3A%2F%2Fapi.github.com

HTTP/1.1 200 OK
Content-Type: application/json
Cache-Control: no-store

{
  "access_token": "github-token-xyz",
  "token_type": "Bearer",
  "issued_token_type": "urn:ietf:params:oauth:token-type:access_token",
  "scope": "repo user",
  "granted_permission_sets": {
    "770e8400-e29b-41d4-a716-446655440001": [
      "660e8400-e29b-41d4-a716-446655440011",
      "660e8400-e29b-41d4-a716-446655440010"
    ]
  },
  "principal": "user@example.com",
  "agent_id": "550e8400-e29b-41d4-a716-446655440000",
  "subject_category": "human",
  "…": "…"
}
```

Five details are worth noticing:

- `access_token` is the token that GitHub issued to Alice. The broker does not mint it.
- The response [also has `expires_in`](assert:token-exchange.exchange.success "'expires_in' in response.body"), the remaining lifetime of that token in seconds.
- `granted_permission_sets` repeats what Alice granted: each permission set, with the services
  that its granted capabilities need. Here it is
  [one permission set](assert:token-exchange.exchange.success "response.body.granted_permission_sets.size() == 1") with
  [two services](assert:token-exchange.exchange.success "response.body.granted_permission_sets.all(k, response.body.granted_permission_sets[k].size() == 2)"), and GitHub is the second.
- `principal` and `agent_id` tell the gateway whom the broker verified. A gateway needs them to
  apply its own rules to the call.
- `subject_category` is `human`, because the subject token represents a user. The other value
  is `agent`; see [An agent that acts for itself](#an-agent-that-acts-for-itself).

These [nine members](assert:token-exchange.exchange.permission-sets "response.body.size() == 9") are the complete success response. `example:token-exchange.exchange.permission-sets`

The broker returns `agent_id` as the agent's UUID in its
[canonical lower-case form](assert:token-exchange.exchange.identity "response.body.agent_id == jwt(request.body.subject_token).azp.lowerAscii()"), also when the
subject token carries
[the same UUID in upper case](assert:token-exchange.exchange.identity "jwt(request.body.subject_token).azp == response.body.agent_id.upperAscii() && jwt(request.body.subject_token).azp != response.body.agent_id"). `example:token-exchange.exchange.identity`

### The response does not name capabilities

A grant holds capabilities, but the success response has no member for them.
`granted_permission_sets` is the only member that describes the grant, and it keeps its form: a
permission set, and the services that its granted capabilities need.

A second cast shows this. Alice (`alice@example.com`) uses the agent *Workspace Assistant* with
the service *Google*, which has the canonical ID `google` and the protected resource
`https://mcp.example.com/google`. The agent declares the permission sets `google-calendar` and
`google-drive-reader`, and Alice granted only `google-calendar`. The response to an exchange for
the Google resource names
[1](assert:token-exchange.exchange.permission-sets-policy "response.body.granted_permission_sets.size() where request.path == '/oauth2/token'")
permission set with
[1](assert:token-exchange.exchange.permission-sets-policy "response.body.granted_permission_sets.all(k, response.body.granted_permission_sets[k].size() == 1) ? 1 : 0 where request.path == '/oauth2/token'")
service.

A gateway policy that reads only `granted_permission_sets` therefore keeps its decisions. Such a
policy allows a tool that needs Google in `google-calendar`. It denies a tool that needs Google
in `google-drive-reader` with
[`403`](assert:token-exchange.exchange.permission-sets-policy "facts.policy_denied_status") and
[`access_denied`](assert:token-exchange.exchange.permission-sets-policy "facts.policy_denied_error"). `example:token-exchange.exchange.permission-sets-policy`

In a scenario where Alice granted `google-calendar` to the same agent, the success response has
[no `granted_capabilities` member](assert:token-exchange.exchange.no-capability-member "!('granted_capabilities' in response.body) where request.path == '/oauth2/token'")
and no other member that names capabilities. `example:token-exchange.exchange.no-capability-member`
A gateway that needs the capabilities asks for them with a
[delegation lookup](delegation-lookup.md).

## The resource selects the service

The gateway does not name a service. It names the resource, and the broker finds the service that
registered it. A resource that no service registered gives no token: `example:token-exchange.resource.unknown`

```http example="token-exchange.resource.unknown"
POST /oauth2/token HTTP/1.1
Content-Type: application/x-www-form-urlencoded

grant_type=urn%3Aietf%3Aparams%3Aoauth%3Agrant-type%3Atoken-exchange
&subject_token=…
&subject_token_type=urn%3Aietf%3Aparams%3Aoauth%3Atoken-type%3Aaccess_token
&client_assertion_type=urn%3Aietf%3Aparams%3Aoauth%3Aclient-assertion-type%3Ajwt-bearer
&client_assertion=…
&resource=https%3A%2F%2Fapi.nonexistent.com

HTTP/1.1 400 Bad Request

{
  "error": "invalid_target",
  "error_description": "token exchange target is invalid or unavailable"
}
```

One exchange returns one token. A request that names two different resources gets the same
[`invalid_target`](assert:token-exchange.resource.distinct "response.body.error") answer, even when one of them is registered. `example:token-exchange.resource.distinct`

## The gateway and the subject token must both be valid

The broker first checks who asks. A ClientAssertion whose signature does not verify ends the
exchange: `example:token-exchange.gateway.invalid-assertion`

```http example="token-exchange.gateway.invalid-assertion"
POST /oauth2/token HTTP/1.1
Content-Type: application/x-www-form-urlencoded

grant_type=urn%3Aietf%3Aparams%3Aoauth%3Agrant-type%3Atoken-exchange
&subject_token=…
&subject_token_type=urn%3Aietf%3Aparams%3Aoauth%3Atoken-type%3Aaccess_token
&client_assertion_type=urn%3Aietf%3Aparams%3Aoauth%3Aclient-assertion-type%3Ajwt-bearer
&client_assertion=…
&resource=https%3A%2F%2Fapi.github.com

HTTP/1.1 401 Unauthorized

{
  "error": "invalid_client",
  "error_description": "client authentication failed"
}
```

A valid gateway with a subject token that is not a valid JWT gets a different answer. The request
itself is well formed, but the credential that it presents for Alice is not acceptable: `example:token-exchange.subject.invalid`

```http example="token-exchange.subject.invalid"
POST /oauth2/token HTTP/1.1
Content-Type: application/x-www-form-urlencoded

grant_type=urn%3Aietf%3Aparams%3Aoauth%3Agrant-type%3Atoken-exchange
&subject_token=not.a.valid.jwt.structure
&subject_token_type=urn%3Aietf%3Aparams%3Aoauth%3Atoken-type%3Aaccess_token
&client_assertion_type=urn%3Aietf%3Aparams%3Aoauth%3Aclient-assertion-type%3Ajwt-bearer
&client_assertion=…
&resource=https%3A%2F%2Fapi.github.com

HTTP/1.1 400 Bad Request

{
  "error": "invalid_grant",
  "error_description": "token exchange grant is invalid or unavailable"
}
```

Both descriptions are general on purpose. They do not say which check failed.

A subject token that is a JWT can still be unacceptable. The error is `invalid_grant` when the
token has expired, is not yet valid, comes from an issuer or names an audience that the broker
does not expect, or has a signature that does not verify. The same faults in a ClientAssertion
give `invalid_client`. `example:token-exchange.subject.rejected-credentials`

An administrator can give ClientAssertions their own key set with
`token_exchange.client_assertion.jwks_uri`. The broker then verifies a ClientAssertion with those
keys, also when its issuer is the upstream authorization server that signs the subject tokens. `example:token-exchange.gateway.dedicated-keys`

An administrator can add a **CEL Expression** that decides which gateways may exchange tokens. The
broker checks the expression when it starts. It does not start with an expression that does not
compile. `example:token-exchange.policy.invalid-expression`
The expression can read the claims of the ClientAssertion as `client_assertion`, the claims of the
subject token as `subject_token`, and values of the request such as `request.resource`. `example:token-exchange.policy.inputs`
When the expression gives `false` for a gateway, the exchange ends with the error
[`access_denied`](assert:token-exchange.policy.denied "facts.error"). `example:token-exchange.policy.denied`

### Which claims name Alice and the agent

Two more CEL Expressions tell the broker which claims of the subject token name the Principal and
the agent. In these examples they are `subject_token.sub` and `subject_token.azp`. An
administrator can select other claims, for example `subject_token.preferred_username` for the
Principal or `subject_token.client_id` for the agent. `example:token-exchange.identity.custom-expressions`

An upstream authorization server can put its own client ID for the agent into `azp`, not the
agent's UUID. With the agent expression `resolveAgentIdByClientId(subject_token.azp)`, the broker
finds the agent that is registered with that client ID. `example:token-exchange.identity.agent-by-client-id`
This function does not exist when several agents share one upstream client. The broker does not
start with an expression that uses it then. `example:token-exchange.identity.client-id-lookup-unavailable`

### When the broker issues the subject token

A broker can issue the agent's tokens itself instead of relying on an upstream authorization
server. A token that the broker issued to the Research Assistant for Alice is then a valid subject
token. `example:token-exchange.subject.locally-issued` The gateway still has to prove its own
identity with a ClientAssertion from an external issuer. A token that the broker issued is not
accepted as a ClientAssertion, and the answer is [`401`](assert:token-exchange.gateway.local-assertion-rejected "response.status where last") with [`invalid_client`](assert:token-exchange.gateway.local-assertion-rejected "response.body.error where last"). `example:token-exchange.gateway.local-assertion-rejected`

In hybrid mode the broker issues tokens and also accepts the tokens of an upstream authorization
server. It then accepts both as subject tokens: a token from the upstream `example:token-exchange.subject.hybrid-upstream`
and a token that it issued itself. `example:token-exchange.subject.hybrid-local`
A token that the broker issued is still not a ClientAssertion. `example:token-exchange.gateway.hybrid-local-assertion-rejected`

## No grant, no token

The broker returns a token only when Alice's UserGrant for this agent covers the requested
service. Suppose Alice never gave the Research Assistant a grant: `example:token-exchange.grant.missing`

```http example="token-exchange.grant.missing"
POST /oauth2/token HTTP/1.1
Content-Type: application/x-www-form-urlencoded

grant_type=urn%3Aietf%3Aparams%3Aoauth%3Agrant-type%3Atoken-exchange
&subject_token=…
&subject_token_type=urn%3Aietf%3Aparams%3Aoauth%3Atoken-type%3Aaccess_token
&client_assertion_type=urn%3Aietf%3Aparams%3Aoauth%3Aclient-assertion-type%3Ajwt-bearer
&client_assertion=…
&resource=https%3A%2F%2Fapi.github.com

HTTP/1.1 403 Forbidden

{
  "error": "access_denied",
  "error_description": "User authorization is insufficient. Please re-consent.",
  "error_uri": "http://localhost:8000/agents/550e8400-e29b-41d4-a716-446655440000",
  "scope": "http://localhost:8000/sessions/660e8400-e29b-41d4-a716-446655440010"
}
```

`error_uri` is a link for Alice, not for the gateway. It opens the broker page where she can grant
this agent access. The UUID in the link is the agent's UUID.

`scope` is the **Virtual Service Scope** of GitHub: the broker's public URL,
[`/sessions/`](assert:token-exchange.grant.missing "response.body.scope.substring(21, 31)"), and the
service's canonical ID. GitHub has no canonical ID in these examples, so the value ends with the
service's UUID. The value names the service that the exchange needs. A gateway can copy it into
its own challenge to the agent, and the agent's client can then ask the broker for exactly this
service in a new authorization request. The broker adds `scope` only to an error that has
`error_uri`, and only when the agent may request the service.

The answer is the same in two more situations:

- Alice's grant has expired. `example:token-exchange.grant.expired`
- Alice has a grant for this agent, but it does not include GitHub. The broker decides this before
  it reads the stored tokens: it sends no request to GitHub, even when the stored access token has
  expired. `example:token-exchange.grant.excludes-service`

### A grant with a capability that is no longer offered

A grant stores the capabilities that the user consented to. An administrator can change a
permission set or an agent after that. The grant can then hold a capability that its permission
set, or the agent's entry for that set, does not have. The broker does not continue with the
capabilities that are still correct. It gives no token until the user consents again.

Alice granted the Workspace Assistant the permission set `google-calendar` with its two
capabilities, `google-calendar-view` and `google-calendar-edit`, and an exchange for the Google
resource
[succeeded](assert:token-exchange.grant.capability-left-set "response.status == 200 where request.path == '/oauth2/token' && !last").
An administrator then removes `google-calendar-edit` from the permission set. The next exchange
gets the answer for a missing grant: `example:token-exchange.grant.capability-left-set`

```http example="token-exchange.grant.capability-left-set"
POST /oauth2/token HTTP/1.1
Content-Type: application/x-www-form-urlencoded

grant_type=urn%3Aietf%3Aparams%3Aoauth%3Agrant-type%3Atoken-exchange
&subject_token=…
&subject_token_type=urn%3Aietf%3Aparams%3Aoauth%3Atoken-type%3Aaccess_token
&client_assertion_type=urn%3Aietf%3Aparams%3Aoauth%3Aclient-assertion-type%3Ajwt-bearer
&client_assertion=…
&resource=https%3A%2F%2Fmcp.example.com%2Fgoogle

HTTP/1.1 403 Forbidden

{
  "error": "access_denied",
  "error_description": "User authorization is insufficient. Please re-consent.",
  "error_uri": "http://127.0.0.1:…/agents/550e8400-e29b-41d4-a716-446655440000",
  "scope": "http://127.0.0.1:…/sessions/google"
}
```

The broker of this scenario listens on a port that changes with each run. Google has the
canonical ID `google`, so the Virtual Service Scope ends with it.

The answer is the same when the agent changes and the permission set does not. The agent's entry
for `google-calendar` lists the two capabilities, and Alice granted them. An administrator then
changes the entry so that it lists only `google-calendar-view`. The exchange
[succeeded](assert:token-exchange.grant.capability-undeclared "response.status == 200 where request.path == '/oauth2/token' && !last")
before the change. After the change it gets
[`403`](assert:token-exchange.grant.capability-undeclared "response.status where last") with
[`access_denied`](assert:token-exchange.grant.capability-undeclared "response.body.error where last")
and the agent's consent page as
[`error_uri`](assert:token-exchange.grant.capability-undeclared "response.body.error_uri.endsWith('/agents/' + jwt(request.body.subject_token).azp) where last"). `example:token-exchange.grant.capability-undeclared`

### The scopes that the exchange needs

The grant also decides which scopes the exchange needs at the service. The broker collects the
scopes of the service from every capability that the grant holds. If
the agent's **ServiceRequirement** for the service names scopes, the broker keeps only those. `example:token-exchange.scope.union-within-requirement`
It keeps all collected scopes when the requirement asks for all scopes or when the agent has no
ServiceRequirements. `example:token-exchange.scope.no-limit`

The gateway gets the same [`403`](assert:token-exchange.scope.requirement-excludes-service "response.status") [`access_denied`](assert:token-exchange.scope.no-common-scope "response.body.error") answer in two more situations:

- The agent has ServiceRequirements, but none for the requested service. `example:token-exchange.scope.requirement-excludes-service`
  The agent may not request this service, so this answer [has `error_uri`](assert:token-exchange.scope.requirement-excludes-service "'error_uri' in response.body") but [no `scope` member](assert:token-exchange.scope.requirement-excludes-service "!('scope' in response.body)").
- No granted scope is among the scopes that the requirement names. `example:token-exchange.scope.no-common-scope`

Alice's UserSession must hold every scope that the exchange needs. When it does not, the error is
[`invalid_grant`](assert:token-exchange.scope.session-insufficient "facts.error") with status [`400`](assert:token-exchange.scope.session-insufficient "facts.status") and the sign-in link of the next section. `example:token-exchange.scope.session-insufficient`

## A grant without a usable session

A grant says what the agent may do. A UserSession holds the tokens. Suppose a user has a grant
that covers GitHub but never connected a GitHub account. The broker cannot return a token, and the
error is [not `access_denied`](assert:token-exchange.session.missing "response.body.error != 'access_denied'"), because nothing is forbidden: `example:token-exchange.session.missing`

```http example="token-exchange.session.missing"
POST /oauth2/token HTTP/1.1
Content-Type: application/x-www-form-urlencoded

grant_type=urn%3Aietf%3Aparams%3Aoauth%3Agrant-type%3Atoken-exchange
&subject_token=…
&subject_token_type=urn%3Aietf%3Aparams%3Aoauth%3Atoken-type%3Aaccess_token
&client_assertion_type=urn%3Aietf%3Aparams%3Aoauth%3Aclient-assertion-type%3Ajwt-bearer
&client_assertion=…
&resource=https%3A%2F%2Fapi.github.com

HTTP/1.1 400 Bad Request

{
  "error": "invalid_grant",
  "error_description": "User session is unavailable. Please re-authenticate.",
  "error_uri": "http://localhost:8000/api/third-party/660e8400-e29b-41d4-a716-446655440010/oauth2/authorize?redirect_uri=http%3A%2F%2Flocalhost%3A8000%2Fsessions%2F660e8400-e29b-41d4-a716-446655440010",
  "scope": "http://localhost:8000/sessions/660e8400-e29b-41d4-a716-446655440010"
}
```

This `error_uri` is different from the one for a missing grant. It starts the sign-in at the one
service that the exchange needs, and it names the broker's session page of that service as the
place to return to. The UUID in the link is the service's UUID. The broker builds the link from
its own public URL and from the service that it found for the resource.

`scope` is again the Virtual Service Scope of GitHub. It is the same URL as the return page in
`error_uri`: the session page of a service and its Virtual Service Scope are one address.

### The link repairs the session

The administrator [`admin@example.com`](assert:token-exchange.session.recovery "request.headers['x-remote-user']") also uses the Research Assistant and is in this situation.
The gateway shows the link, and the administrator opens it in a browser. The broker redirects to
GitHub's authorization page: `example:token-exchange.session.recovery`

```http example="token-exchange.session.recovery"
GET /api/third-party/660e8400-e29b-41d4-a716-446655440010/oauth2/authorize?redirect_uri=http%3A%2F%2Flocalhost%3A8000%2Fsessions%2F660e8400-e29b-41d4-a716-446655440010 HTTP/1.1
X-Remote-User: admin@example.com

HTTP/1.1 302 Found
Location: http://127.0.0.1:…/oauth/authorize?client_id=github-client-id&…

<a href="http://127.0.0.1:…/oauth/authorize?client_id=github-client-id&amp;…">Found</a>.
```

GitHub sends the browser back to the broker's callback with a code. The broker stores the new
tokens and sends the browser to the session page of GitHub, so the administrator sees the service
that was repaired:

```http example="token-exchange.session.recovery"
GET /api/third-party/660e8400-e29b-41d4-a716-446655440010/oauth2/callback?code=mock-auth-code-123&state=… HTTP/1.1
X-Remote-User: admin@example.com

HTTP/1.1 302 Found
Location: http://localhost:8000/sessions/660e8400-e29b-41d4-a716-446655440010?service_id=660e8400-e29b-41d4-a716-446655440010&success=true

<a href="http://localhost:8000/sessions/660e8400-e29b-41d4-a716-446655440010?service_id=660e8400-e29b-41d4-a716-446655440010&amp;success=true">Found</a>.
```

The gateway repeats the same exchange, and now it succeeds:

```http example="token-exchange.session.recovery"
POST /oauth2/token HTTP/1.1
Content-Type: application/x-www-form-urlencoded

grant_type=urn%3Aietf%3Aparams%3Aoauth%3Agrant-type%3Atoken-exchange
&subject_token=…
&subject_token_type=urn%3Aietf%3Aparams%3Aoauth%3Atoken-type%3Aaccess_token
&client_assertion_type=urn%3Aietf%3Aparams%3Aoauth%3Aclient-assertion-type%3Ajwt-bearer
&client_assertion=…
&resource=https%3A%2F%2Fapi.github.com

HTTP/1.1 200 OK

{
  "access_token": "reconnected-github-access",
  "token_type": "Bearer",
  "principal": "admin@example.com",
  "…": "…"
}
```

## The broker keeps the token fresh

Access tokens expire. The gateway does not handle that; the broker does.

- **Expired access token.** Alice's stored access token has expired, and the session has a refresh
  token. The broker refreshes the token at GitHub during the exchange and returns the new one. `example:token-exchange.refresh.expired-access-token`
- **Token that expires soon.** Alice's stored token is valid for two more minutes. The exchange
  returns it at once and the broker renews it in the background. A later exchange returns the
  renewed token. `example:token-exchange.refresh.near-expiry`
- **Short provider outage.** GitHub answers the refresh with `503` once. The exchange still
  succeeds, and the gateway sees [no `error_uri`](assert:token-exchange.refresh.transient-outage "!('error_uri' in response.body)"). `example:token-exchange.refresh.transient-outage`

### When the provider rejects the refresh token

GitHub can answer the refresh with `invalid_grant`, for example after Alice revoked the broker's
access at GitHub. This is a **Refresh Rejection**. The gateway gets the same
[`400`](assert:token-exchange.refresh.rejected "response.status where request.path == '/oauth2/token'") [`invalid_grant`](assert:token-exchange.refresh.rejected "response.body.error where request.path == '/oauth2/token'")
answer and the same sign-in link as for a missing session. The answer contains nothing of GitHub's
error text. The broker keeps the stored tokens as they are and records the rejection. For the next
exchange it does not ask GitHub again; it returns the same answer directly. `example:token-exchange.refresh.rejected`
When the user follows the sign-in link, the broker clears the recorded rejection on the same
session, and exchanges succeed again. `example:token-exchange.session.recovery-after-rejection`

### When the provider rejects the broker

GitHub can also reject the broker's own client credentials during a refresh. Alice cannot repair
that, so the answer has [no `error_uri`](assert:token-exchange.refresh.provider-client-rejected "!('error_uri' in response.body)"): `example:token-exchange.refresh.provider-client-rejected`

```http example="token-exchange.refresh.provider-client-rejected"
POST /oauth2/token HTTP/1.1
Content-Type: application/x-www-form-urlencoded

grant_type=urn%3Aietf%3Aparams%3Aoauth%3Agrant-type%3Atoken-exchange
&subject_token=…
&subject_token_type=urn%3Aietf%3Aparams%3Aoauth%3Atoken-type%3Aaccess_token
&client_assertion_type=urn%3Aietf%3Aparams%3Aoauth%3Aclient-assertion-type%3Ajwt-bearer
&client_assertion=…
&resource=https%3A%2F%2Fapi.github.com

HTTP/1.1 500 Internal Server Error

{
  "error": "server_error",
  "error_description": "internal server error during token exchange"
}
```

## An agent that acts for itself

Some work has no user. The agent then holds a broker token in which it is its own subject: `sub`
and `agent_id` are both the agent's UUID. It gets this token with the client-credentials grant
([Token issuance and refresh](token-issuance-and-refresh.md#a-token-for-the-agent-itself)), or
a workload gets it through [impersonation](impersonation.md#a-token-for-the-agent-itself), where
it is called an **Agent-Subject Token**.

The gateway exchanges this token with the same request as a user's token. The broker then does
not look for a UserGrant and a UserSession. It uses what an administrator gave the agent
itself: an **Agent Grant**, which the admin API calls the self-grant, and an **Account Link**
to a **Service Account** of the service.
[Agent registration](agent-registration.md#an-agent-that-acts-for-itself) shows how the
administrator writes both, and [Service accounts](service-accounts.md) describes the account.

The examples of this section have their own cast. The service *Platform* has the canonical ID
`platform`, the scopes `read` and `write`, and the protected resource
`https://mcp.platform.example.com/issues`. The capability `platform-read` has the scope `read`,
and `platform-write` has the scope `write`. The company's identity provider signed one JWT for
each of two agents, and the administrator registered each JWT as a service account of the
Platform:

| Agent | Linked account | Ceiling of the account | Agent Grant |
|---|---|---|---|
| *Triage bot* | `platform-triage-bot` | `read` | `platform-read` in the permission set `platform-reader` |
| *Planner bot* | `platform-planner-bot` | `read`, `write` | `platform-read` in `platform-reader`, and `platform-read` and `platform-write` in `platform-operator` |

### The broker returns the JWT of the linked account

The Triage bot asked for its token with the client-credentials grant. The gateway exchanges
that token for the Platform resource: `example:token-exchange.agent-subject.success`

```http example="token-exchange.agent-subject.success"
POST /oauth2/token HTTP/1.1
Content-Type: application/x-www-form-urlencoded

grant_type=urn%3Aietf%3Aparams%3Aoauth%3Agrant-type%3Atoken-exchange
&subject_token=…
&subject_token_type=urn%3Aietf%3Aparams%3Aoauth%3Atoken-type%3Aaccess_token
&client_assertion_type=urn%3Aietf%3Aparams%3Aoauth%3Aclient-assertion-type%3Ajwt-bearer
&client_assertion=…
&resource=https%3A%2F%2Fmcp.platform.example.com%2Fissues

HTTP/1.1 200 OK
Content-Type: application/json
Cache-Control: no-store

{
  "access_token": "…",
  "token_type": "Bearer",
  "issued_token_type": "urn:ietf:params:oauth:token-type:access_token",
  "granted_permission_sets": {
    "770e8400-e29b-41d4-a716-446655440001": [
      "880e8400-e29b-41d4-a716-446655440010"
    ]
  },
  "agent_id": "550e8400-e29b-41d4-a716-446655440000",
  "subject_category": "agent",
  "…": "…"
}
```

- `access_token` is the JWT that the administrator stored for `platform-triage-bot`, without a
  change. The broker did not mint it: its issuer is
  [`https://idp.example.com`](assert:token-exchange.agent-subject.success "jwt(response.body.access_token).iss") and its subject is
  [`triage-bot`](assert:token-exchange.agent-subject.success "jwt(response.body.access_token).sub").
- The response [also has `expires_in`](assert:token-exchange.agent-subject.success "'expires_in' in response.body"), the time in seconds until the `exp` that the JWT
  states. With it, the response has [seven members](assert:token-exchange.agent-subject.success "response.body.size() == 7").
- `subject_category` is `agent`, and `agent_id` names the agent. There is
  [no `principal`](assert:token-exchange.agent-subject.success "!('principal' in response.body)") and [no `scope`](assert:token-exchange.agent-subject.success "!('scope' in response.body)"), because no user is part of the request.
- `granted_permission_sets` repeats the Agent Grant in the form that it has for a user: each
  granted permission set, with the services that its granted capabilities need.

Each agent gets the JWT of the account that it links. With the same request, the Triage bot
receives the JWT with the subject
[`triage-bot`](assert:token-exchange.agent-subject.own-account "jwt(response.body.access_token).sub where 'subject_category' in response.body && response.body.granted_permission_sets.size() == 1"),
and the Planner bot receives the JWT with the subject
[`planner-bot`](assert:token-exchange.agent-subject.own-account "jwt(response.body.access_token).sub where 'subject_category' in response.body && response.body.granted_permission_sets.size() == 2").
Neither response holds the JWT of the other account. `example:token-exchange.agent-subject.own-account`

The way in which the agent got its token makes no difference. A workload obtains an
Agent-Subject Token for the Triage bot through impersonation, and the exchange returns the same
JWT, with the subject
[`triage-bot`](assert:token-exchange.agent-subject.impersonation-token "jwt(response.body.access_token).sub where 'subject_category' in response.body")
and the `subject_category`
[`agent`](assert:token-exchange.agent-subject.impersonation-token "response.body.subject_category where 'subject_category' in response.body").
The audit record of the exchange names the agent and the service account. Its
`token_exchange.subject_category` is
[`agent`](assert:token-exchange.agent-subject.impersonation-token "facts.audit_subject_category"), it names no Principal, and the log holds no part of the stored JWT
or of the subject token. `example:token-exchange.agent-subject.impersonation-token`

A stored JWT can have no `exp` claim. The broker then returns it with
[no `expires_in`](assert:token-exchange.agent-subject.no-lifetime "!('expires_in' in response.body) where last"), because it does not know a lifetime. `example:token-exchange.agent-subject.no-lifetime`

### The token can carry more than the grant

The broker cannot make a stored JWT smaller. The administrator replaces the Agent Grant of the
Planner bot with one that holds only `platform-read`. The linked account still has the Ceiling
`read` and `write`. The exchange
[succeeds](assert:token-exchange.agent-subject.excess-access "response.status == 200 where last") and returns the whole stored JWT, and
`granted_permission_sets` names the
[1](assert:token-exchange.agent-subject.excess-access "response.body.granted_permission_sets.size() where last")
permission set of the new grant. The audit record of the exchange lists the scopes that the
token carries beyond the grant as `excess_scopes`, here
[`write`](assert:token-exchange.agent-subject.excess-access "facts.excess_scopes.size() == 1 ? facts.excess_scopes[0] : ''"). `example:token-exchange.agent-subject.excess-access`
A gateway policy that reads the grant is therefore the place for the finer limit; see
[Gateway policy authorization](gateway-policy-authorization.md).

### A user's exchange does not change

Alex (`alex@example.com`) also uses the Planner bot. Alex granted it both permission sets and
has a UserSession at the Platform. The gateway exchanges Alex's token for the Planner bot, and
the answer is the one of the first section: the access token of Alex's own UserSession, the
`principal`
[`alex@example.com`](assert:token-exchange.agent-subject.human-unchanged "response.body.principal where last"), and the `subject_category`
[`human`](assert:token-exchange.agent-subject.human-unchanged "response.body.subject_category where last").
The broker reads no service account for this request, although the Planner bot has an Agent
Grant and an Account Link. `example:token-exchange.agent-subject.human-unchanged`

The broker keeps the two paths apart also when the texts are equal. A user's Principal can be
the same text as the UUID of the Triage bot. The Triage bot's own token then still gets the
stored JWT of its account, and that user's token for the Planner bot gets the token of the
user's UserSession, with the `subject_category`
[`human`](assert:token-exchange.agent-subject.same-text-human "response.body.subject_category where 'principal' in response.body"). Each audit record names its own grant. `example:token-exchange.agent-subject.same-text-human`

### No Agent Grant, no token

The broker makes its checks again for each exchange, before it returns a token. Suppose the
administrator deleted the Agent Grant of the Triage bot. The Account Link is still there: `example:token-exchange.agent-subject.grant-missing`

```http example="token-exchange.agent-subject.grant-missing"
POST /oauth2/token HTTP/1.1
Content-Type: application/x-www-form-urlencoded

grant_type=urn%3Aietf%3Aparams%3Aoauth%3Agrant-type%3Atoken-exchange
&subject_token=…
&subject_token_type=urn%3Aietf%3Aparams%3Aoauth%3Atoken-type%3Aaccess_token
&client_assertion_type=urn%3Aietf%3Aparams%3Aoauth%3Aclient-assertion-type%3Ajwt-bearer
&client_assertion=…
&resource=https%3A%2F%2Fmcp.platform.example.com%2Fissues

HTTP/1.1 403 Forbidden
Cache-Control: no-store

{
  "error": "access_denied",
  "error_description": "the agent holds no grant for its own use",
  "subject_category": "agent"
}
```

This is the complete answer. It has no `error_uri` and no `scope`: nobody can consent for an
agent, so there is no link to show to a user. An administrator repairs the setup. For
operators, `token_exchange.failure_detail` of the audit record is
[`grant_missing`](assert:token-exchange.agent-subject.grant-missing "facts.failure_detail"), and the record names no Principal.

Each refusal for an agent has this form: [`403`](assert:token-exchange.agent-subject.ceiling-lowered "response.status where 'error' in response.body") with
[`access_denied`](assert:token-exchange.agent-subject.ceiling-lowered "response.body.error where 'error' in response.body"), the `subject_category` `agent`, and a description that names the
reason. The [delegation lookup](delegation-lookup.md#when-the-subject-is-an-agent-that-acts-as-itself)
for the same token and resource denies with a code for the same reason, and without a consent
URL.

| Situation | `error_description` | Code of the delegation lookup |
|---|---|---|
| The agent has no Agent Grant `example:token-exchange.agent-subject.grant-missing` | [`the agent holds no grant for its own use`](assert:token-exchange.agent-subject.grant-missing "response.body.error_description where response.status == 403") | [`grant_missing`](assert:token-exchange.agent-subject.grant-missing "response.body.context.reason_admin.code where request.path == '/access/v1/evaluation'") |
| The `valid_until` of the Agent Grant has passed `example:token-exchange.agent-subject.grant-expired` | [`the agent's grant has expired`](assert:token-exchange.agent-subject.grant-expired "response.body.error_description where response.status == 403") | [`grant_expired`](assert:token-exchange.agent-subject.grant-expired "response.body.context.reason_admin.code where request.path == '/access/v1/evaluation'") |
| The Agent Grant does not fit what the agent declares now `example:token-exchange.agent-subject.grant-stale` | [`the agent's grant no longer matches the agent's declaration`](assert:token-exchange.agent-subject.grant-stale "response.body.error_description where response.status == 403") | [`grant_stale`](assert:token-exchange.agent-subject.grant-stale "response.body.context.reason_admin.code where request.path == '/access/v1/evaluation'") |
| The agent has no Account Link for the requested service `example:token-exchange.agent-subject.link-missing` | [`the agent links no service account for the requested service`](assert:token-exchange.agent-subject.link-missing "response.body.error_description where response.status == 403") | [`account_link_missing`](assert:token-exchange.agent-subject.link-missing "response.body.context.reason_admin.code where request.path == '/access/v1/evaluation'") |
| The scopes that the grant gives at the service are not all in the Ceiling of the linked account `example:token-exchange.agent-subject.ceiling-lowered` | [`the granted access exceeds the ceiling of the linked service account`](assert:token-exchange.agent-subject.ceiling-lowered "response.body.error_description where response.status == 403") | [`account_ceiling_exceeded`](assert:token-exchange.agent-subject.ceiling-lowered "response.body.context.reason_admin.code where request.path == '/access/v1/evaluation'") |
| The stored JWT of the linked account has expired `example:token-exchange.agent-subject.account-not-ready` | [`the linked service account is not ready`](assert:token-exchange.agent-subject.account-not-ready "response.body.error_description where response.status == 403") | Not on this page; see [Gateway token exchange](gateway-token-exchange.md) |

Four of these situations need more words.

**A grant that does not fit the declaration.** The Agent Grant of the Planner bot holds
`platform-write`. The administrator changes the agent's entry for `platform-operator` so that
it lists only `platform-read`. The broker does not continue with the capabilities that still
fit. It refuses every exchange of the agent, also for a resource of another service. `example:token-exchange.agent-subject.grant-stale`
The answer is the same when the agent's declaration gains a mandatory capability that the grant
does not hold. `example:token-exchange.agent-subject.grant-stale-mandatory`
The broker repairs nothing by itself. After the administrator writes the Agent Grant again
with a selection that fits, the exchange
[succeeds](assert:token-exchange.agent-subject.grant-rewritten "response.status == 200 where 'subject_category' in response.body && 'access_token' in response.body") again. `example:token-exchange.agent-subject.grant-rewritten`

**No link for the service.** The Agent Grant of the Triage bot also holds a capability of a
second service, *Wiki*, and the agent links no account there. An exchange for the Wiki resource
is refused. The Wiki has exactly one service account, and the broker does not use it. An
exchange for the Platform resource still gets
[`200`](assert:token-exchange.agent-subject.link-missing "response.status where request.body.resource == 'https://mcp.platform.example.com/issues'"). `example:token-exchange.agent-subject.link-missing`

**The Ceiling.** The broker compares the scopes that the grant gives at the requested service
with the Ceiling at the time of the exchange. The Planner bot's exchange
[succeeds](assert:token-exchange.agent-subject.ceiling-lowered "response.status == 200 where 'subject_category' in response.body && 'access_token' in response.body"). The administrator then reduces the Ceiling of
`platform-planner-bot` to `read`, and the broker
[accepts the change](assert:token-exchange.agent-subject.ceiling-lowered "response.status == 200 where request.method == 'PUT' && request.path.contains('/service-accounts/')"). The next exchange is refused, and its answer does not hold the
stored JWT. `example:token-exchange.agent-subject.ceiling-lowered`
The answer is the same when the Ceiling stays and a granted capability gets one more scope
after the grant was written: the description is
[`the granted access exceeds the ceiling of the linked service account`](assert:token-exchange.agent-subject.capability-widened "response.body.error_description where response.status == 403"). `example:token-exchange.agent-subject.capability-widened`

**An expired JWT.** The broker never returns a stored JWT after the `exp` that it states. The
administrator replaces the JWT, and the next exchange returns the new one. `example:token-exchange.agent-subject.account-not-ready`
[Service accounts](service-accounts.md#an-agent-obtains-the-stored-jwt) shows this from the
administrator's side.

### How the broker recognizes the agent

A CEL expression, the detector, decides whether a subject token takes this path. By default it
matches a token whose `sub` equals its `agent_id`; see
[Impersonation](impersonation.md#the-detector-can-be-replaced). Two cases show what the
detector decides for an agent that has a valid Agent Grant and Account Link:

- The detector fails to evaluate. The exchange answers
  [`500`](assert:token-exchange.agent-subject.detector-failure "response.status where request.path == '/oauth2/token' && 'error' in response.body") with
  [`server_error`](assert:token-exchange.agent-subject.detector-failure "response.body.error where request.path == '/oauth2/token' && 'error' in response.body"), and the delegation lookup answers
  [`500`](assert:token-exchange.agent-subject.detector-failure "response.status where request.path == '/access/v1/evaluation'") without a decision. The broker does not treat the token as a user's
  token, and its log names no grant and no service account. `example:token-exchange.agent-subject.detector-failure`
- An operator's detector does not match the tokens that the broker issues to agents. The
  exchange then takes the path for a user, with the agent's UUID as the Principal. The answer is
  the one for a user without a UserGrant:
  [`403`](assert:token-exchange.agent-subject.detector-non-matching "response.status where request.path == '/oauth2/token' && 'error' in response.body") with
  [the consent link](assert:token-exchange.agent-subject.detector-non-matching "response.body.error_uri.contains('/agents/') where request.path == '/oauth2/token' && 'error' in response.body") and
  [no `subject_category`](assert:token-exchange.agent-subject.detector-non-matching "!('subject_category' in response.body) where request.path == '/oauth2/token' && 'error' in response.body"). The broker uses neither the Agent Grant
  nor the service account. `example:token-exchange.agent-subject.detector-non-matching`

## What the broker records

The answers to the gateway are general. The detail is for operators. For each exchange the broker
writes one log record and one trace span. Both name the outcome, the service, the agent, and the
grant, and the log record has the trace ID of the request. `example:token-exchange.diagnostics.one-record`
For a failed exchange they also name the reason. When the grant does not include the service,
`token_exchange.failure_detail` is [`grant_service_omitted`](assert:token-exchange.diagnostics.denial "facts.failure_detail"),
`token_exchange.failure_stage` is [`grant_authorization`](assert:token-exchange.diagnostics.denial "facts.failure_stage"), and
`token_exchange.recovery_action` is [`reconsent`](assert:token-exchange.diagnostics.denial "facts.recovery_action"). `example:token-exchange.diagnostics.denial`
`docs/reference/token-exchange.md` lists every value.

## What the gateway does with each answer

| Answer | Meaning | Who acts |
|---|---|---|
| [`200`](assert:token-exchange.exchange.success "response.status") | Token returned | The gateway forwards the call with the token |
| [`400`](assert:token-exchange.resource.unknown "response.status") [`invalid_target`](assert:token-exchange.resource.unknown "response.body.error") | No service registered the resource | An administrator |
| [`401`](assert:token-exchange.gateway.invalid-assertion "response.status") [`invalid_client`](assert:token-exchange.gateway.invalid-assertion "response.body.error") | The gateway did not prove its identity | The gateway operator |
| [`400`](assert:token-exchange.subject.invalid "response.status") [`invalid_grant`](assert:token-exchange.subject.invalid "response.body.error") [without `error_uri`](assert:token-exchange.subject.invalid "!('error_uri' in response.body)") | The subject token is not acceptable | The agent gets a new token |
| [`403`](assert:token-exchange.grant.missing "response.status") [`access_denied`](assert:token-exchange.grant.missing "response.body.error") [with `error_uri`](assert:token-exchange.grant.missing "'error_uri' in response.body") | The grant is missing, expired, does not cover the service, or holds a capability that is no longer offered | The user opens the link and consents |
| [`400`](assert:token-exchange.session.missing "response.status") [`invalid_grant`](assert:token-exchange.session.missing "response.body.error") [with `error_uri`](assert:token-exchange.session.missing "'error_uri' in response.body") | The session is missing or cannot be refreshed | The user opens the link and signs in at the provider |
| [`403`](assert:token-exchange.agent-subject.grant-missing "response.status where 'error' in response.body") [`access_denied`](assert:token-exchange.agent-subject.grant-missing "response.body.error where 'error' in response.body") [without `error_uri`](assert:token-exchange.agent-subject.grant-missing "!('error_uri' in response.body) where 'error' in response.body") and with `subject_category` `agent` | The agent acts for itself, and its Agent Grant, its Account Link, or the linked account does not cover the request | An administrator |
| [`500`](assert:token-exchange.refresh.provider-client-rejected "response.status") [`server_error`](assert:token-exchange.refresh.provider-client-rejected "response.body.error") | The broker or its registration at the provider is at fault | An administrator |

An answer with `error_uri` can also have `scope`, the Virtual Service Scope of the service that
the exchange needs. The other answers never have it.

## Not yet on this page

- How the `scope` member of a success response relates to the scopes that the exchange needs.
- The HTTP answer for a gateway that the CEL Expression denies. No acceptance scenario shows a
  denied gateway; a unit test proves only the error code.
- A subject token that lacks a claim that one of the expressions reads. The scenarios show only
  that the exchange fails, not which answer the gateway gets.
- For an agent that acts for itself: a linked account of a Kind from which the broker cannot
  get a token, an Agent Grant that does not include the requested service, and two exchanges
  for one agent and one service at the same moment. No acceptance scenario shows these cases.
- For an agent that acts for itself: whether the broker keeps the token of an earlier exchange
  between two exchanges. A stored JWT is the same each time, so no answer shows it.

Inline and file key sets for ClientAssertions are on the page about trust anchors.
Minting a broker token for a user or an agent with `audience=` is impersonation and has its own
page. The gateway filter that calls this endpoint for each request also has its own page.

## Sources

The behavior on this page was decided in `specs/013-token-exchange/spec.md`,
`specs/019-permission-sets/spec.md`, `specs/023-extproc-mcp-elicitation/spec.md`,
`specs/021-multi-agent-clientid/spec.md`, `specs/026-extproc-approval-sync/spec.md`,
`specs/029-proactive-token-refresh/spec.md`, `specs/032-aggregated-jwks/spec.md`,
`specs/055-incremental-service-authorization/spec.md`,
`specs/20261127-140720-capability-model/spec.md`,
`specs/20261218-123735-agent-token-exchange/spec.md`,
`adrs/044-service-specific-session-recovery-url.md`,
`adrs/20261106-141214-service-session-recovery-return.md`,
`adrs/20261106-141214-virtual-service-scopes.md`,
`adrs/20261127-190555-capability-model.md`, and
`adrs/20261218-132438-agent-subject-token-exchange.md`. The contract is `api/enduser/openapi.yaml`.
The scenarios are in `tests/e2e/token_exchange_test.go`, `tests/e2e/grant_diagnostics_test.go`,
`tests/e2e/session_reliability_test.go`, `tests/e2e/proactive_token_refresh_test.go`,
`tests/e2e/local_token_exchange_e2e_test.go`, `tests/e2e/hybrid_token_exchange_e2e_test.go`, and
`tests/e2e/capability_policy_journey_test.go`, with the policy
`tests/e2e/fixtures/policies/granted_permission_sets_only.rego`. The scenarios for an agent that
acts for itself are in `tests/e2e/agent_subject_exchange_test.go`,
`tests/e2e/agent_subject_exchange_denial_test.go`,
`tests/e2e/agent_subject_exchange_isolation_test.go`, and
`tests/e2e/service_account_session_lifecycle_test.go`.
The unit tests are in `internal/domain/tokenexchange/`.

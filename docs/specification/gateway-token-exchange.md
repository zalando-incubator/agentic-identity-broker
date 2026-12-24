---
title: "Gateway token exchange"
description: Living specification of how the ExtProc service beside a gateway replaces the caller's token with the right third-party token on each request. Every example on this page is checked against tests.
---

# Gateway token exchange

An agent must never hold a provider credential. The **ExtProc service** runs beside an
Envoy-compatible gateway and, on each request, replaces the caller's token with the third-party
token for the resource behind the gateway. This page describes that behavior in the order a
platform operator meets it: input, exchange, cache, outage, recovery, a request that an agent
makes for itself, and the settings at start.

:::note How to read this page
This is a living specification. A badge after a sentence links to the test that proves it and
names its type: "e2e test" for an acceptance scenario on a running broker, "integration test", or
"unit test". Each HTTP exchange shown here is compared with what its scenario really sent and
received. `just living-docs` runs the comparison and fails when the page and the broker disagree.
UUIDs and timestamps are synthetic. The check compares timestamps by shape and UUIDs by which of
them are equal.
:::

The ExtProc suite records outcomes, not HTTP exchanges. This page therefore has badges and no
compared exchanges. The code blocks are illustrations, copied from test fixtures and assertions.
The check does not compare them. An underlined value in the text is compared with a value that
its test asserted.

## The cast

A platform operator runs agentgateway in front of an MCP server at `https://mcp.example.com/mcp`.
That server calls the provider *GitHub* for the user. The agent *Research Assistant* calls the
gateway for Alice (`alice@example.com`) and sends a bearer token that identifies Alice to the
broker. Alice has granted the agent the permission set `github-read`.

The operator runs the ExtProc service next to the gateway. The gateway validates the caller's
token, then asks the ExtProc service what to do with the request. The ExtProc service asks the
broker for Alice's GitHub token for this resource and puts it on the request. The broker decides
whether the exchange is allowed; the page "Token exchange" describes those rules.

Through a real agentgateway, the MCP server receives the exchanged token and the broker receives
the caller's token together with the configured resource. `example:gateway-token-exchange.gateway.end-to-end`
That scenario needs Docker.

## The gateway supplies both inputs

The ExtProc service needs two values: the **subject token** (the caller's credential) and the
**ResourceURI** (the protected resource that the request is for). It reads both from gateway
dynamic metadata in the namespace `aib.tokenexchange`, in the string fields `subject_token` and
`resource_uri`. The operator configures the gateway to fill them:

```yaml
# Illustration: agentgateway route policy. Not compared by the check.
extProc:
  host: "extproc-token-exchange:50051"
  failureMode: failClosed
  metadataContext:
    aib.tokenexchange:
      subject_token: "jwt.rawToken.unredacted()"
      resource_uri: "'https://mcp.example.com/mcp'"
```

The ExtProc service never reads the `Authorization` header or the request path as input. Suppose
a request carries one token and path in its HTTP headers and another token and resource in the
metadata. The broker receives the metadata values only. `example:gateway-token-exchange.input.metadata-only`

The reason is trust. The gateway has validated the token that it writes into metadata. A raw
header is whatever the caller sent.

A request that has a bearer token and a path but no metadata is [rejected](assert:gateway-token-exchange.input.raw-request-rejected "facts.status == 503"). It is not passed
through, and [the broker is not called](assert:gateway-token-exchange.input.raw-request-rejected "facts.broker_calls == 0"). `example:gateway-token-exchange.input.raw-request-rejected`

### Missing or invalid metadata has two fixed answers

The ExtProc service checks the metadata before it calls the broker. Both rejections are HTTP [503](assert:gateway-token-exchange.input.invalid-subject-token "facts.status")
with a [JSON body](assert:gateway-token-exchange.input.invalid-subject-token "facts.content_type == 'application/json'"), and neither [sets an `Authorization` header](assert:gateway-token-exchange.input.invalid-resource "facts.authorization_header == ''") on the request.

The subject token must be a non-empty string without the `Bearer ` scheme prefix. A missing,
empty, prefixed, or non-string value is [rejected](assert:gateway-token-exchange.input.invalid-subject-token "facts.body.substring(10, 31) == 'invalid_subject_token'"). `example:gateway-token-exchange.input.invalid-subject-token`

```text
HTTP/1.1 503 Service Unavailable
content-type: application/json

{"error":"invalid_subject_token","error_description":"subject token metadata is missing or invalid"}
```

The resource must be a non-empty string. A missing, empty, non-string, or relative value is
[rejected](assert:gateway-token-exchange.input.invalid-resource "facts.body.substring(10, 26) == 'invalid_resource'"). `example:gateway-token-exchange.input.invalid-resource`

```text
HTTP/1.1 503 Service Unavailable
content-type: application/json

{"error":"invalid_resource","error_description":"resource metadata is missing or invalid"}
```

The resource must also be an absolute HTTP or HTTPS URL with a host. A relative path, another
scheme, and `https:///missing-host` all get the [`invalid_resource`](assert:gateway-token-exchange.input.resource-absolute-url "facts.body.substring(10, 26)") answer. `example:gateway-token-exchange.input.resource-absolute-url`

The subject token is checked first. When both values are invalid, the answer is
[`invalid_subject_token`](assert:gateway-token-exchange.input.subject-checked-first "facts.body.substring(10, 31)"). `example:gateway-token-exchange.input.subject-checked-first`

The status is [503](assert:gateway-token-exchange.input.invalid-resource "facts.status") and not 401 because these cases are gateway configuration faults. The caller
cannot fix them.

## The exchange

### The ExtProc service authenticates as itself

The ExtProc service is an OAuth2 client of its own. It obtains a token with the
`client_credentials` grant from the configured issuer. With no scopes configured, it asks for the
scope `openid`. `example:gateway-token-exchange.broker-auth.default-scope`

It sends the ID token from that response to the broker as its client assertion. `example:gateway-token-exchange.broker-auth.id-token-assertion`
It renews the assertion in the background before the assertion expires. It does not wait for a
request. `example:gateway-token-exchange.broker-auth.background-renewal`

```yaml
# Illustration: ExtProc service configuration. Not compared by the check.
oauth2:
  token_endpoint: "https://broker.example.com/oauth2/token"
  issuer: "https://issuer.example.com"
  client_id: "extproc-gateway"
  client_secret: "${EXTPROC_OAUTH2_CLIENT_SECRET}"
  client_assertion_type: "id_token"
  exchange_timeout: "5s"
```

### One RFC 8693 request for each subject token and resource

The request to the broker's token endpoint is a form with these parameters: `example:gateway-token-exchange.exchange.rfc8693-request`

```text
grant_type=urn:ietf:params:oauth:grant-type:token-exchange
&subject_token=…
&subject_token_type=urn:ietf:params:oauth:token-type:access_token
&resource=https://mcp.example.com/mcp
&client_assertion_type=urn:ietf:params:oauth:client-assertion-type:jwt-bearer
&client_assertion=…
```

### On success, the request continues with the third-party token

The ExtProc service tells the gateway to set the `Authorization` header to `Bearer` followed by
the exchanged token. The request then continues to the MCP server. `example:gateway-token-exchange.exchange.authorization-replaced`

### On failure, no credential is forwarded

Suppose the broker refuses the exchange with `403 access_denied`, for example because Alice has
no grant for the agent. The ExtProc service stops the request with HTTP [500](assert:gateway-token-exchange.exchange.failure-rejected "facts.status") and a [fixed body](assert:gateway-token-exchange.exchange.failure-rejected "facts.body.contains('token_exchange_failed')"). It
[sets no `Authorization` header](assert:gateway-token-exchange.exchange.failure-rejected "facts.authorization_header == ''"), so the caller's token never reaches the MCP server. `example:gateway-token-exchange.exchange.failure-rejected`

```text
HTTP/1.1 500 Internal Server Error
content-type: application/json

{"error":"token_exchange_failed","error_description":"token exchange request failed"}
```

The body is the same for every ordinary failure. It does not repeat the broker's error, so a
caller learns nothing about grants or sessions from it. Three refusals get another answer. One
sends the user to the provider again; see
[When the user must sign in to the provider again](#when-the-user-must-sign-in-to-the-provider-again).
The second is the refusal for an agent that calls as itself; see
[When an agent calls as itself](#when-an-agent-calls-as-itself).
The third is a denial by the broker's Caller Policy that the delegation lookup reports; see
[When the broker's Caller Policy denies the gateway](#when-the-brokers-caller-policy-denies-the-gateway).

The ExtProc service waits for the broker no longer than `oauth2.exchange_timeout`. A broker that
does not answer in that time is a failed exchange. `example:gateway-token-exchange.exchange.timeout`

## The token cache

The ExtProc service keeps exchanged tokens in memory. The cache key is the pair of subject token
and resource.

A second request with the same subject token and resource gets the cached token. The broker is
[not called again](assert:gateway-token-exchange.cache.repeat-request "facts.broker_calls == 1"). `example:gateway-token-exchange.cache.repeat-request`

Ten requests that arrive together for a pair that is not in the cache cause [one exchange](assert:gateway-token-exchange.cache.concurrent-requests "facts.broker_calls_after - facts.broker_calls_before == 1"). All ten
continue with the same token. `example:gateway-token-exchange.cache.concurrent-requests`

### Tokens leave the cache before they expire

A cached token must still be valid when it reaches the provider. The ExtProc service therefore
stops serving a token some time before the expiry that the broker reported, and exchanges again. `example:gateway-token-exchange.cache.expiry-margin`

| Reported lifetime (`expires_in`) | Served from cache for |
|---|---|
| 60 seconds | 50 seconds |
| 200 seconds | 180 seconds |
| 1 second | half a second |

The margin is 10 seconds or 10 percent of the lifetime, whichever is larger, but never more than
half the lifetime.

Two settings bound the cache:

```yaml
# Illustration: ExtProc service configuration with its defaults. Not compared by the check.
cache:
  default_ttl: "5m"
  max_ttl: "1h"
```

- `cache.max_ttl` is the maximum lifetime of any entry. A token that the broker reports as valid
  for a week is exchanged again after `max_ttl`. `example:gateway-token-exchange.cache.max-lifetime`
- `cache.default_ttl` applies when the broker's response has no `expires_in`. Such a token is
  [still cached](assert:gateway-token-exchange.cache.unknown-expiry "facts.broker_calls == 1"). `example:gateway-token-exchange.cache.unknown-expiry`

### A short broker outage does not stop traffic

Suppose a token with a 60-second lifetime is in the cache and the broker starts to answer 503.
After the 50 seconds of normal cache use, each request asks the broker again. While the broker
keeps failing, the request continues with the old token. Five seconds after the reported expiry,
the fallback ends and [the failure reaches the caller](assert:gateway-token-exchange.cache.outage-fallback "facts.failure_status == 503"). `example:gateway-token-exchange.cache.outage-fallback`

The fallback is for outages only. When the broker answers the renewal with a clear refusal such
as [`403`](assert:gateway-token-exchange.cache.rejection-not-masked "facts.propagated_status") `access_denied`, the old token is not used and the request fails. `example:gateway-token-exchange.cache.rejection-not-masked`

Such a refusal also ends the fallback for later requests. Suppose the broker refuses the
renewal with `403 access_denied` and no `error_uri`, and then starts to answer 503. The next
request does not continue with the old token. It fails with the
[503](assert:gateway-token-exchange.cache.denial-ends-fallback "facts.status_after_denial") of the outage. `example:gateway-token-exchange.cache.denial-ends-fallback`
The broker refuses an agent that calls as itself in this way. An outage therefore cannot give
back an access that the broker took away.

A refusal of the ExtProc service's own client assertion is different. `401 invalid_client`
says nothing about the caller. When an outage follows it, the request continues with the old
token. `example:gateway-token-exchange.cache.rejected-assertion-keeps-fallback`

## The circuit breaker

A broker that is down should not receive a retry for every gateway request. The ExtProc service
counts consecutive server-side failures of the exchange call.

```yaml
# Illustration: ExtProc service configuration with its defaults. Not compared by the check.
circuit_breaker:
  enabled: true
  max_failures: 5
  reset_timeout: "30s"
```

After `max_failures` consecutive failures, the circuit opens. Further requests fail at once, and
[the broker receives no call](assert:gateway-token-exchange.circuit-breaker.opens "facts.broker_calls_after_open == facts.broker_calls_when_opened"). `example:gateway-token-exchange.circuit-breaker.opens`

While the circuit is open, the caller gets HTTP [503](assert:gateway-token-exchange.circuit-breaker.response "facts.status") with [this body](assert:gateway-token-exchange.circuit-breaker.response "facts.body.contains('circuit breaker is open')") and [no `Authorization` header](assert:gateway-token-exchange.circuit-breaker.response "facts.authorization_header == ''"): `example:gateway-token-exchange.circuit-breaker.response`

```text
HTTP/1.1 503 Service Unavailable
content-type: application/json

{"error":"service_unavailable","error_description":"circuit breaker is open"}
```

Three more rules complete the picture:

- A request whose token is still in the cache succeeds while the circuit is open. `example:gateway-token-exchange.circuit-breaker.cached-token-served`
- After `reset_timeout`, the ExtProc service tries the broker again. One success closes the
  circuit. `example:gateway-token-exchange.circuit-breaker.recovers`
  One failure opens it again. `example:gateway-token-exchange.circuit-breaker.probe-fails`
- Refusals do not count. Any number of `400 invalid_grant` answers leaves the circuit closed,
  because the broker is healthy when it refuses. `example:gateway-token-exchange.circuit-breaker.client-errors-ignored`
- With `circuit_breaker.enabled: false`, the circuit never opens. Twenty failures in a row still
  give the ordinary failure, not the open-circuit answer. `example:gateway-token-exchange.circuit-breaker.disabled`

One more [503](assert:gateway-token-exchange.errors.assertion-expired "facts.status") exists. If the ExtProc service's own client assertion has expired and cannot be
renewed, the body says [`client assertion expired`](assert:gateway-token-exchange.errors.assertion-expired "facts.body.contains('client assertion expired')"). `example:gateway-token-exchange.errors.assertion-expired`

## When the user must sign in to the provider again

Alice's GitHub session can end: the provider revokes it, or its refresh token stops working. The
broker then refuses the exchange and adds an [`error_uri`](assert:gateway-token-exchange.reauth.service-scope "'error_uri' in response.body where response.status == 400") and a [`scope`](assert:gateway-token-exchange.reauth.service-scope "'scope' in response.body where response.status == 400") to its error. The
`error_uri` is the recovery link: it starts a new sign-in at GitHub for Alice and returns her to
the broker's page for that service. The `scope` is the **Virtual Service Scope** of the service,
which is the address of that page.

The ExtProc service turns this refusal into a challenge that an agent can act on. The response
is HTTP [403](assert:gateway-token-exchange.reauth.challenge "facts.status"). Its `WWW-Authenticate` header carries [`insufficient_scope`](assert:gateway-token-exchange.reauth.challenge "facts.www_authenticate.contains('insufficient_scope')"), [the broker's description](assert:gateway-token-exchange.reauth.challenge "facts.www_authenticate.contains('mock exchange error')"),
and [the recovery link](assert:gateway-token-exchange.reauth.challenge "facts.www_authenticate.contains('error_uri=')"). Its body is a JSON-RPC URL-elicitation error with the code `-32042`, the
same link, a null `id`, and a fresh elicitation ID. [No `Authorization` header](assert:gateway-token-exchange.reauth.challenge "facts.authorization_header == ''") is set. `example:gateway-token-exchange.reauth.challenge`

After the link, the header carries the broker's `scope`. With a real broker behind the ExtProc
service, it is [the Virtual Service Scope of GitHub](assert:gateway-token-exchange.reauth.service-scope "response.body.scope.endsWith('/sessions/github') where response.status == 400"), and the description is the broker's text. `example:gateway-token-exchange.reauth.service-scope`

```text
HTTP/1.1 403 Forbidden
content-type: application/json
www-authenticate: Bearer error="insufficient_scope", error_description="User session is unavailable. Please re-authenticate.", error_uri="https://broker.example.com/api/third-party/880e8400-e29b-41d4-a716-446655440010/oauth2/authorize?redirect_uri=https%3A%2F%2Fbroker.example.com%2Fsessions%2Fgithub", scope="https://broker.example.com/sessions/github", resource_metadata="https://agentgateway.example.com/.well-known/oauth-protected-resource/mcp"
```

```json
{
  "jsonrpc": "2.0",
  "id": null,
  "error": {
    "code": -32042,
    "message": "User session is unavailable. Please re-authenticate.",
    "data": {
      "elicitations": [
        {
          "mode": "url",
          "elicitationId": "770e8400-e29b-41d4-a716-446655440001",
          "url": "https://broker.example.com/api/third-party/880e8400-e29b-41d4-a716-446655440010/oauth2/authorize?redirect_uri=https%3A%2F%2Fbroker.example.com%2Fsessions%2Fgithub",
          "message": "User session is unavailable. Please re-authenticate."
        }
      ]
    }
  }
}
```

The last attribute, `resource_metadata`, is optional. The operator can set a third string field,
`resource_metadata_url`, in the `aib.tokenexchange` metadata of a route, beside `resource_uri`.
The ExtProc service copies it into the challenge. A route without the field gets the challenge
without `resource_metadata`. So does a route whose value is not a string, is not an HTTPS URL,
has user information, a fragment, or a quote, or is longer than 2048 bytes. Such a value changes
nothing else: the status, the other attributes, and the body stay the same. `example:gateway-token-exchange.reauth.resource-metadata`

The order of the attributes is fixed. The header has a `scope` only when the broker's value is
exactly one absolute HTTP or HTTPS URL without a quote. Two scopes, a relative path, or a URN
give [the challenge without `scope`](assert:gateway-token-exchange.reauth.challenge-attributes "!facts.challenge_two_scopes.contains(', scope=')"). `example:gateway-token-exchange.reauth.challenge-attributes`

The first scenario sends an A2A call and the scenarios with a real broker send an MCP tool call.
The challenge does not depend on the protocol of the request.

The header carries only text that is safe in a quoted header value. A description that is empty
or that has a quote, a backslash, a line break, or a non-ASCII character is
[left out of the header](assert:gateway-token-exchange.reauth.header-safe-attributes "!facts.challenge_quote_in_description.contains('error_description')"). A link with a space or a quote is [left out too](assert:gateway-token-exchange.reauth.header-safe-attributes "!facts.challenge_space_in_uri.contains('error_uri')"). The other attribute stays. `example:gateway-token-exchange.reauth.header-safe-attributes`

The ExtProc service does not repeat a refused exchange at once. For a short time, more requests
with the same subject token and resource get the same refusal and the same recovery link, and
[the broker is not called](assert:gateway-token-exchange.reauth.cooldown "facts.broker_calls_after_cooldown == facts.broker_calls_after_first"). `example:gateway-token-exchange.reauth.cooldown`

Alice follows the link, signs in at GitHub, and lands on [`/sessions/github`](assert:gateway-token-exchange.reauth.service-scope "facts.return_path"). When the agent then
repeats the tool call, the request continues with her new GitHub token. `example:gateway-token-exchange.reauth.service-scope`

A server error is not a reason to send Alice to GitHub. When the broker answers 500, the caller
gets the ordinary HTTP [500](assert:gateway-token-exchange.reauth.server-error-no-challenge "facts.status") failure [without a challenge](assert:gateway-token-exchange.reauth.server-error-no-challenge "facts.www_authenticate == ''"), even if the error has an `error_uri`. `example:gateway-token-exchange.reauth.server-error-no-challenge`

Two scenarios prove the challenge through a real agentgateway. Both need Docker. The gateway
passes the 403, the header, and the body to the client unchanged. `example:gateway-token-exchange.reauth.through-gateway`
An MCP client that supports step-up authorization follows the challenge, obtains a new token, and
its retried call succeeds. `example:gateway-token-exchange.reauth.step-up-retry`

## When an agent calls as itself

The caller is not always the agent of a user. An agent can call the gateway for itself. Its
bearer token then names the agent as its own subject; this is an **Agent-Subject Token**. The
broker does not use the grant or the session of a user for such a token. It uses the **Agent
Grant**, which an administrator wrote for the agent, and the **Service Account** that the agent
links at the service. The exchange returns the token of that account. The page "Token exchange"
describes the broker's rules.

A second cast shows this. The operator runs the gateway in front of an MCP server at
`https://mcp.platform.example.com/issues`. That server belongs to the service *Platform*. The
agent `triage-bot` holds an Agent Grant with the capability `platform-read`. It links the
service account `platform-triage-bot`, which holds a JWT that the company's identity provider
signed. The agent `planner-bot` holds an Agent Grant too and links an account of its own.

### The request continues with the token of the linked account

`triage-bot` obtains its token from the broker with the `client_credentials` grant. It then
calls the tool `issues.list` through the gateway. With a real broker behind the ExtProc service,
the broker records
[1](assert:gateway-token-exchange.agent-subject.stored-jwt "facts.broker_exchanges") exchange. The
ExtProc service sets the `Authorization` header to `Bearer` followed by the stored JWT of
`platform-triage-bot`, and the call continues to the MCP server. `example:gateway-token-exchange.agent-subject.stored-jwt`

The scenario runs the ExtProc service with the grant-context resolver, which
[Delegation lookup](delegation-lookup.md) describes.

### A refusal has no recovery link

Nobody can consent for an agent, and nobody can sign in for it. The ExtProc service therefore
sends an agent no consent link and no challenge of the kind that the section before this one
shows. An administrator must repair the grant, the link, or the account.

Suppose an agent holds no Agent Grant and calls `issues.list`. The answer is HTTP
[403](assert:gateway-token-exchange.agent-subject.no-grant "facts.refusal_status") with the error
[`access_denied`](assert:gateway-token-exchange.agent-subject.no-grant "facts.refusal_error") and
[no `WWW-Authenticate` header](assert:gateway-token-exchange.agent-subject.no-grant "facts.refusal_challenge == ''").
The body has the members `error` and `error_description` and nothing else. Nothing reaches the
MCP server. The answer is the same with the grant-context resolver and without it. Only the
description differs. `example:gateway-token-exchange.agent-subject.no-grant`

With the resolver, the delegation lookup denies first, and the description names the reason
code of the broker:
[`delegation denied: grant_missing`](assert:gateway-token-exchange.agent-subject.delegation-denial-body "facts.body.substring(46, 78)"). `example:gateway-token-exchange.agent-subject.delegation-denial-body`

```text
HTTP/1.1 403 Forbidden
content-type: application/json

{"error":"access_denied","error_description":"delegation denied: grant_missing"}
```

Without the resolver, the broker refuses the exchange, and the description is the text of the
broker, for example "the linked service account is not ready". The broker marks such a refusal
with `subject_category: agent`. A refused exchange without that mark and without a recovery
link gets the fixed `500` answer of
[On failure, no credential is forwarded](#on-failure-no-credential-is-forwarded). `example:gateway-token-exchange.agent-subject.exchange-denial-body`

### The lookup can permit while the exchange refuses

With the resolver, the ExtProc service asks the broker two questions: what the grant covers,
and which token to forward. The first answer does not promise the second. Suppose the lookup
permits, and the broker refuses the exchange because the linked service account is not ready.
The ExtProc service asked the lookup
[1](assert:gateway-token-exchange.agent-subject.account-not-ready "facts.evaluations") time and got
a permit. It still answers
[403](assert:gateway-token-exchange.agent-subject.account-not-ready "facts.refusal_status") with
[`access_denied`](assert:gateway-token-exchange.agent-subject.account-not-ready "facts.refusal_error"),
[without a challenge](assert:gateway-token-exchange.agent-subject.account-not-ready "facts.refusal_challenge == ''"),
and forwards nothing. `example:gateway-token-exchange.agent-subject.account-not-ready`

### A rewritten grant ends the reuse of an exchanged token

The token of a service account can stay in the cache for as long as `cache.max_ttl` allows.
With the resolver, a rewritten grant ends its reuse sooner. The ExtProc service ties each
exchange result to the **Grant Revision** of the permit: the ID of the Agent Grant and its
version.

`planner-bot` calls `issues.list`. The ExtProc service exchanges
[1](assert:gateway-token-exchange.agent-subject.grant-revision "facts.exchanges_before_rewrite")
time and forwards the token. An administrator then rewrites the Agent Grant, and the next
permit shows version 2 of the same grant. When the time of the first permit is over, the agent
calls again. The ExtProc service asks the lookup again, which makes
[2](assert:gateway-token-exchange.agent-subject.grant-revision "facts.evaluations") evaluations.
It does not reuse the result of version 1. It exchanges once more, which makes
[2](assert:gateway-token-exchange.agent-subject.grant-revision "facts.exchanges_after_rewrite")
exchanges, and forwards the token of that exchange. `example:gateway-token-exchange.agent-subject.grant-revision`

A real broker gives the same result. The broker records
[1](assert:gateway-token-exchange.agent-subject.grant-rewritten "facts.broker_exchanges_before_rewrite")
exchange for the first call of `triage-bot`. The administrator saves the Agent Grant again
through the Admin API, and the stored version of the same grant goes up. After the time of the
first permit, a call of `triage-bot` leads to a second exchange at the broker, and the stored
JWT is forwarded again. `example:gateway-token-exchange.agent-subject.grant-rewritten`

## When the broker's Caller Policy denies the gateway

The broker has a **Caller Policy** that decides which gateways may exchange tokens and ask about
delegations. It can be an Open Policy Agent (OPA) policy of the broker; the pages
[Token exchange](token-exchange.md#a-policy-decides-which-gateways-may-exchange) and
[Delegation lookup](delegation-lookup.md#the-caller-policy-guards-the-lookup) describe it. This
policy is not the policy that the ExtProc service runs itself.

In this scenario the ExtProc service runs with the grant-context resolver, with its own policy,
and with tool approvals. The broker's OPA policy denies the lookup of this gateway. The lookup
answers with a denial that has the code `client_policy_denied` and no consent URL. The ExtProc
service then ends the request with HTTP
[403](assert:gateway-token-exchange.policy-denial.terminal "facts.status"): `example:gateway-token-exchange.policy-denial.terminal`

```text
HTTP/1.1 403 Forbidden
content-type: application/json
cache-control: no-store

{"error":"access_denied","error_description":"privileged client authorization failed"}
```

- The error is
  [`access_denied`](assert:gateway-token-exchange.policy-denial.terminal "facts.body.error") with the description
  [`privileged client authorization failed`](assert:gateway-token-exchange.policy-denial.terminal "facts.body.error_description"), and the body has
  [no other member](assert:gateway-token-exchange.policy-denial.terminal "facts.body.size() == 2"). `Cache-Control` is
  [`no-store`](assert:gateway-token-exchange.policy-denial.terminal "facts.cache_control").
- The answer has
  [no `WWW-Authenticate` header](assert:gateway-token-exchange.policy-denial.terminal "facts.challenge == ''") and no link. A user cannot repair this refusal by
  consent or by a new sign-in.
- The ExtProc service
  [sets no `Authorization` header](assert:gateway-token-exchange.policy-denial.terminal "facts.authorization_header == ''"), and nothing reaches the MCP server. It
  [does not run its own policy](assert:gateway-token-exchange.policy-denial.terminal "facts.local_policy_calls == 0") and
  [creates no ToolApproval](assert:gateway-token-exchange.policy-denial.terminal "facts.approvals_created == 0").
- The ExtProc service does not keep the denial. A second request leads to a second lookup at
  the broker, and it gets the same answer.

The answer is the same for a request without a body and for a tool call with a body, and with
and without a grant of the user. On a request with a body, the ExtProc service asks the lookup
and exchanges the token at the same time. The broker's policy can allow the exchange and deny
the lookup. The exchange then returns a token, or a refusal with a consent link when the user
has no grant. The ExtProc service still gives the answer above. It forwards no token and does
not show the consent link of the exchange. On a request without a body, the denial comes first,
and the ExtProc service does not start an exchange.

## Starting the ExtProc service

Each setting can come from an environment variable with the prefix `EXTPROC_` or from a
command-line flag. The flag `--grpc.port` wins over `EXTPROC_GRPC_PORT`. `example:gateway-token-exchange.startup.flag-over-environment`
With only the token endpoint, the issuer, the client ID, and the client secret set, the service
uses the defaults that the illustrations on this page show, and it listens on [`0.0.0.0`](assert:gateway-token-exchange.startup.defaults "facts.grpc_bind"):[`50051`](assert:gateway-token-exchange.startup.defaults "facts.grpc_port"). `example:gateway-token-exchange.startup.defaults`

The service checks its configuration first. An invalid value, such as port 0, stops the start
with an error that names the setting, and [the issuer receives no request](assert:gateway-token-exchange.startup.invalid-configuration "facts.issuer_requests == 0"). `example:gateway-token-exchange.startup.invalid-configuration`
Each rule names its setting in the error. One rule protects the credentials in transit: the token
endpoint and the issuer [must be HTTPS URLs](assert:gateway-token-exchange.startup.validation-rules "facts.http_token_endpoint_error.contains('oauth2.token_endpoint')") unless `oauth2.tls.allow_http` is true. `example:gateway-token-exchange.startup.validation-rules`

The service then obtains its client assertion. When the issuer answers with an error, the service
does not start and does not open its gRPC port. `example:gateway-token-exchange.startup.token-grant-failure`

The service verifies the certificates of the issuer and the broker. A certificate that it cannot
verify stops the start. `example:gateway-token-exchange.tls.untrusted-certificate`
`oauth2.tls.ca_bundle_path` names a PEM file with a certificate to trust. With it, the grant and
the exchange succeed against servers that present that certificate. `example:gateway-token-exchange.tls.ca-bundle`
A path that does not exist stops the start. `example:gateway-token-exchange.tls.missing-ca-bundle`
`oauth2.tls.insecure_skip_verify: true` turns the verification off; it is for test setups only. `example:gateway-token-exchange.tls.insecure-skip-verify`

## Related capabilities

The same ExtProc service can ask an OPA policy whether a request is allowed; see "Gateway policy
authorization". That page shows what a policy sees for an agent that calls as itself. The
service can hold a tool call until a person approves it; see "Tool approvals". Its traces,
metrics, and logs are described in "Observability and audit".

## Not yet on this page

- Startup: loading a configuration file, and the `access_token` assertion type. Tests use that
  type, but none checks which token the broker then receives.
- The length of the pause after a re-authentication refusal, and the first broker call after it.
- Removal of expired cache entries, and the absence of a size limit for the cache. The test of
  the removal shows only that an expired entry leads to a new exchange.
- Network errors of the exchange call, and the answer that the caller gets after a timeout or a
  network error.
- How the broker builds the recovery link. That belongs to "Third-party sessions".
- The warning that the ExtProc service logs for an invalid `resource_metadata_url`, and the
  challenge header that a denied delegation gets when the grant-context lookup is enabled.
- An agent that calls as itself through a real agentgateway. The scenarios run the ExtProc
  service without a gateway in front of it.
- For an agent: how long a token stays in the cache, and when a replaced credential or a new
  link reaches the MCP server. The cache rules above apply, but no test shows them for the
  token of a service account. The page "Service accounts" has the broker's side.
- For an agent without the grant-context resolver: no test shows that an Agent Grant which
  was removed or rewritten stops a token that is still in the cache.
- The log record that the ExtProc service writes for a refused agent, and the answer when the
  broker's Caller Policy refuses the gateway on a request of an agent. Unit tests in
  `internal/extproc/server/agent_subject_test.go` cover the log record.
- A denial by the broker's Caller Policy without the grant-context resolver, where only the
  exchange reports it, and a Caller Policy that rejects the lookup with an error and no
  decision. No scenario shows the answer of the ExtProc service for them.

## Sources

The behavior on this page was decided in `specs/015-extproc-token-exchange/spec.md` (cache and
circuit breaker), `specs/043-extproc-metadata-input/spec.md` (input and rejections), and
`specs/023-extproc-mcp-elicitation/spec.md` and
`specs/055-incremental-service-authorization/spec.md` (challenge). An agent that calls as itself
comes from User Story 3 of `specs/20261218-123735-agent-token-exchange/spec.md` and
`adrs/20261218-132438-agent-subject-token-exchange.md`. The answer to a denial by the broker's
Caller Policy comes from User Story 2 of `specs/20261211-123753-opa-token-exchange/spec.md` and
`adrs/20261211-131810-opa-token-exchange-authorization.md`. The other decisions are
`adrs/011-extproc-standalone-binary.md`, `adrs/012-extproc-in-memory-token-cache.md`,
`adrs/036-extproc-metadata-token-exchange-input.md`,
`adrs/044-service-specific-session-recovery-url.md`,
`adrs/20261106-141214-service-session-recovery-return.md`, and
`adrs/20261106-141214-virtual-service-scopes.md` with
`adrs/20261122-103452-virtual-service-scopes-revision-2.md`. The scenarios are in
`tests/e2e/extproc/token_exchange_test.go`, `tests/e2e/extproc/metadata_input_test.go`,
`tests/e2e/extproc/reauth_challenge_test.go`, `tests/e2e/extproc/agentgateway_e2e_test.go`,
`tests/e2e/extproc/agentgateway_metadata_e2e_test.go`,
`tests/e2e/incremental_authorization_gateway_test.go`,
`tests/e2e/extproc/agent_subject_gateway_test.go`,
`tests/e2e/extproc/opa_token_exchange_denial_test.go`, and
`tests/e2e/agent_subject_gateway_journey_test.go`. Cache timing, the circuit breaker, and the
request to the broker are proven by the tests in `internal/extproc/server/`. The start is proven
by the tests in `internal/extproc/config/loader_test.go`,
`cmd/extproc-token-exchange/root_lifecycle_test.go`, and `internal/extproc/server/tls_test.go`.

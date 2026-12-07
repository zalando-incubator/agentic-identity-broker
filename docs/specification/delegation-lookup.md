---
title: "Delegation lookup"
description: Living specification of how a gateway asks the broker what a user delegated to an agent, without receiving the user's provider token, so that its policy decides on current grants. Every example on this page is checked against tests.
---

# Delegation lookup

A gateway policy often needs one fact before it decides: what did this user delegate to this
agent? The broker answers that question with an **Access Evaluation**. The answer carries no
token of a third-party service. This page describes the question, the answers, and how the
**ExtProc** service can ask it before every policy decision.

:::note How to read this page
This is a living specification. A badge after a sentence links to the test that proves it and
names its type: "e2e test" for an acceptance scenario on a running broker, "integration test", or
"unit test". Each HTTP exchange shown here is compared with what its scenario really sent and
received. `just living-docs` runs the comparison and fails when the page and the broker disagree.
UUIDs and timestamps are synthetic. The check compares timestamps by shape and UUIDs by which of
them are equal.
The scenarios record the evaluation call itself as an outcome, not as an exchange. The JSON
documents, the configuration, and the policy on this page are therefore illustrations built from
the test fixtures. The check compares only the blocks that show a request line.
:::

## The cast

Alice (`alice@example.com`) uses the agent *Data Assistant*. An administrator gave the agent the
canonical ID `data-assistant`. The agent reaches the service *Repository API* (`repo-api`) at the
protected resource `https://authzen.example.com/repos`.

Alice granted the agent two permission sets. `repo-reader` gives `read:repo` on Repository API.
A second set, which has no canonical ID, gives `read:repo` and `write:repo` on Repository API and
also includes a wiki service. The agent's ServiceRequirement for Repository API allows only
`read:repo`.

A gateway stands between the agent and the Repository API. It holds a ClientAssertion with the
subject `authzen-gateway`, and it receives Alice's subject token with each request. The policy
author writes the gateway's policy. The broker's public URL is `https://broker.example.com`.

How Alice grants permission sets is on [Consent and delegation](consent-and-delegation.md).

## Finding the evaluation endpoint

The gateway reads one public document. It names the broker as a Policy Decision Point (PDP) and
gives the address of the evaluation endpoint. Both values come from the broker's public URL,
`server.enduser.public_url`. `example:delegation-lookup.discovery.document`

```http
GET /.well-known/authzen-configuration HTTP/1.1

HTTP/1.1 200 OK
Content-Type: application/json

{
  "policy_decision_point": "https://broker.example.com",
  "access_evaluation_endpoint": "https://broker.example.com/access/v1/evaluation"
}
```

The broker has no switch for this capability. A broker without token exchange answers
`404 Not Found` on both paths. A broker with token exchange serves both. `example:delegation-lookup.discovery.requires-token-exchange`

The PDP identifier follows the public URL, not the OAuth2 issuer. A deployment can set
`oauth2_authorization_server.local.issuer_uri` to another address, as the local Docker Compose
setup does. The OAuth2 metadata then names that issuer, and this document still names the public
URL. `example:delegation-lookup.discovery.separate-issuer`

## Asking what Alice delegated

The gateway authenticates with its ClientAssertion as a bearer credential. The request body names
three things: the subject, which is Alice's signed subject token; the action, which is always the
token-exchange grant type; and the protected resource.

```http
POST /access/v1/evaluation HTTP/1.1
Authorization: Bearer …
Content-Type: application/json
X-Request-ID: delegation-001

{
  "subject": {"type": "urn:ietf:params:oauth:token-type:jwt", "id": "…"},
  "action": {"name": "urn:ietf:params:oauth:grant-type:token-exchange"},
  "resource": {"type": "protected_resource", "id": "https://authzen.example.com/repos"}
}
```

The broker verifies both credentials and takes Alice and the agent from the subject token. The
caller policy that guards token exchange also guards this call, with the same grant type value.
A gateway that may exchange a token for a resource may also ask about it. `example:delegation-lookup.permit.context`

Alice's grant covers the resource, so the answer is a permit with a **Grant Context**:

```http
HTTP/1.1 200 OK
Content-Type: application/json
Cache-Control: private, max-age=60
X-Request-ID: delegation-001

{
  "decision": true,
  "context": {
    "subject": {"id": "alice@example.com"},
    "agent": {"id": "550e8400-e29b-41d4-a716-446655440000", "canonical_id": "data-assistant"},
    "resource": {
      "service_id": "660e8400-e29b-41d4-a716-446655440010",
      "canonical_id": "repo-api",
      "resource_uri": "https://authzen.example.com/repos",
      "scopes": ["read:repo"]
    },
    "grant": {"id": "990e8400-e29b-41d4-a716-446655440020", "updated_at": "2026-10-30T09:00:00Z"},
    "permission_sets": [
      {
        "id": "770e8400-e29b-41d4-a716-446655440001",
        "canonical_id": "repo-reader",
        "services": [
          {"id": "660e8400-e29b-41d4-a716-446655440010", "canonical_id": "repo-api", "scopes": ["read:repo"]}
        ]
      },
      {
        "id": "770e8400-e29b-41d4-a716-446655440002",
        "services": [
          {"id": "660e8400-e29b-41d4-a716-446655440010", "canonical_id": "repo-api", "scopes": ["read:repo", "write:repo"]},
          {"id": "660e8400-e29b-41d4-a716-446655440011", "scopes": []}
        ]
      }
    ]
  }
}
```

Five details are worth noticing:

- `subject.id` and `agent` are the verified principal and the agent of the subject token. The
  request can also carry `context.agent` with the agent's UUID. The answer is the same with a
  matching `context.agent`, without it, and without any `context`. `example:delegation-lookup.permit.context`
- `resource.scopes` is what the delegation is worth at this resource. The permission sets give
  `read:repo` and `write:repo`, but the agent's ServiceRequirement allows only `read:repo`. A
  token exchange for the same resource applies the same limit. `example:delegation-lookup.permit.effective-scopes`
- `canonical_id` appears where an administrator set one. Where none is set, the member is absent.
  It is never `null`, and the UUID never stands in for it. A grant without an expiry has no
  `valid_until`. `example:delegation-lookup.permit.canonical-ids`
- The broker echoes the gateway's `X-Request-ID` on every answer on this page, and no answer
  contains the subject token or the ClientAssertion. `example:delegation-lookup.permit.context`
- The request can carry members that the broker does not know, such as the `properties` objects
  of the AuthZEN standard or other `context` members. The broker ignores them. `example:delegation-lookup.request.unknown-members`

The broker finds the service for a resource as token exchange does. The same resource with a
trailing slash gives the same Grant Context, with `resource_uri` in its registered form. `example:delegation-lookup.permit.equivalent-resource`

### A permit is not a token

The lookup reads the grant and nothing else. Suppose Alice never connected her account at the
Repository API. The evaluation still permits, and the broker sends no request to the provider.
A token exchange for the same resource fails, because there is no UserSession: `example:delegation-lookup.permit.no-provider-session`

```http example="delegation-lookup.permit.no-provider-session"
POST /oauth2/token HTTP/1.1
Content-Type: application/x-www-form-urlencoded

grant_type=urn%3Aietf%3Aparams%3Aoauth%3Agrant-type%3Atoken-exchange
&subject_token=…
&subject_token_type=urn%3Aietf%3Aparams%3Aoauth%3Atoken-type%3Aaccess_token
&client_assertion_type=urn%3Aietf%3Aparams%3Aoauth%3Aclient-assertion-type%3Ajwt-bearer
&client_assertion=…
&resource=https%3A%2F%2Fauthzen.example.com%2Frepos

HTTP/1.1 400 Bad Request

{
  "error": "invalid_grant",
  "error_description": "User session is unavailable. Please re-authenticate.",
  "…": "…"
}
```

[Token exchange](token-exchange.md) describes how the gateway obtains Alice's provider token.

### How long a permit may be reused

`Cache-Control` on a permit tells the gateway how long it may reuse the answer. The value is
`private` with one `max-age` of at most 60 seconds. A grant without an expiry gets the full 60. `example:delegation-lookup.permit.context`
A grant that expires in 15 seconds gets a `max-age` of at most 15, and the permit shows the
moment in `grant.valid_until`. After that moment the answer is a denial. `example:delegation-lookup.permit.freshness`

## When the delegation does not cover the request

Alice revokes her grant on the consent screen:

```http example="delegation-lookup.denial.revoked"
DELETE /api/consent/agents/550e8400-e29b-41d4-a716-446655440000/grants HTTP/1.1
X-Remote-User: alice@example.com

HTTP/1.1 204 No Content
```

The gateway asks again. The answer is still `200 OK`, because the broker did answer the question.
The decision is now `false`: `example:delegation-lookup.denial.revoked`

```http
HTTP/1.1 200 OK
Cache-Control: no-store
X-Request-ID: delegation-001

{
  "decision": false,
  "context": {
    "reason_admin": {"code": "grant_missing"},
    "reason_user": {"consent_url": "https://broker.example.com/agents/550e8400-e29b-41d4-a716-446655440000"}
  }
}
```

`reason_admin.code` says why, for an operator. `reason_user.consent_url` is the agent's consent
page at the broker's public URL, where Alice can repair the delegation. A denial has no Grant
Context, and `no-store` forbids its reuse.

A user who never granted anything gets the same code, `grant_missing`. `example:delegation-lookup.denial.no-grant`
The code names the first thing that is wrong with the grant. A grant that includes the wiki
service but not the Repository API gives `grant_service_omitted`. `example:delegation-lookup.denial.service-omitted`
An expired grant gives `grant_expired`. `example:delegation-lookup.permit.freshness`

## A denial is not a failure

A denial is an answer about Alice's grant. When the broker cannot answer, it does not send a
decision at all. The status is not `200`, the body has an `error` member and no `decision`, and
`Cache-Control` is `no-store`.

| The request | Status | `error` |
|---|---|---|
| The subject token has a bad signature `example:delegation-lookup.failure.subject-token` | 400 | `invalid_request` |
| The subject is a plain identity, not a signed token `example:delegation-lookup.failure.asserted-identity` | 400 | `invalid_request` |
| `context.agent` names another agent than the token `example:delegation-lookup.failure.agent-mismatch` | 400 | `invalid_request` |
| The resource is not registered `example:delegation-lookup.failure.unregistered-resource` | 400 | `invalid_request` |
| No ClientAssertion `example:delegation-lookup.failure.missing-assertion` | 401 | `unauthorized` |
| The ClientAssertion is expired or signed with an untrusted key `example:delegation-lookup.failure.untrusted-assertion` | 401 | `unauthorized` |
| The caller policy rejects this gateway `example:delegation-lookup.failure.caller-policy` | 403 | `forbidden` |
| The broker cannot read grants `example:delegation-lookup.failure.repository-outage` | 500 | `server_error` |

Two rules follow from this table. A gateway cannot name a user without proof: only a verified
subject token identifies Alice. And `context.agent` is a check, not a selector: when another
agent also holds a grant from Alice, the gateway cannot read that grant by naming the other
agent. `example:delegation-lookup.failure.agent-mismatch`

A `401` carries a `WWW-Authenticate: Bearer` challenge, and neither `401` reveals anything about
the grant. `example:delegation-lookup.failure.missing-assertion`

The `403` comes from the caller policy that the two operations share. The same gateway gets the
matching refusal from token exchange:

```http example="delegation-lookup.failure.caller-policy"
POST /oauth2/token HTTP/1.1
Content-Type: application/x-www-form-urlencoded

grant_type=urn%3Aietf%3Aparams%3Aoauth%3Agrant-type%3Atoken-exchange
&subject_token=…
&subject_token_type=urn%3Aietf%3Aparams%3Aoauth%3Atoken-type%3Aaccess_token
&client_assertion_type=urn%3Aietf%3Aparams%3Aoauth%3Aclient-assertion-type%3Ajwt-bearer
&client_assertion=…
&resource=https%3A%2F%2Fauthzen.example.com%2Frepos

HTTP/1.1 403 Forbidden

{
  "error": "access_denied",
  "error_description": "token exchange is not authorized"
}
```

## ExtProc asks before every policy decision

ExtProc can supply the Grant Context to its policy by itself. This is the **grant-context
resolver**, and an operator turns it on. Without it, the policy sees the permission sets that
came with the last token exchange, and ExtProc reuses an exchanged token for as long as an hour.

With the resolver on, ExtProc sends exactly the evaluation request shown above, with its
ClientAssertion as the bearer credential. `example:delegation-lookup.resolver.request`
What happens next depends on the request:

- A request with a body, such as an MCP tool call: ExtProc resolves the delegation and exchanges
  the token at the same time. Both must succeed before the policy runs. `example:delegation-lookup.resolver.body-path`
- A request without a body: ExtProc resolves the delegation, then runs the policy, and exchanges
  the token only when the policy allows. `example:delegation-lookup.resolver.header-only`

### What the policy sees

The members of the Grant Context sit directly in `input.context`, next to the members that
[Gateway policy authorization](gateway-policy-authorization.md) describes:

```json
{
  "context": {
    "principal": "alice@example.com",
    "agent": {"id": "550e8400-e29b-41d4-a716-446655440000", "canonical_id": "data-assistant"},
    "resource": {
      "service_id": "660e8400-e29b-41d4-a716-446655440010",
      "canonical_id": "repo-api",
      "resource_uri": "https://authzen.example.com/repos",
      "scopes": ["read:repo"]
    },
    "grant": {"id": "990e8400-e29b-41d4-a716-446655440020", "updated_at": "2026-10-30T09:00:00Z"},
    "permission_sets": [{"…": "…"}],
    "granted_permission_sets_available": true,
    "granted_permission_sets": {"…": "…"}
  }
}
```

The permit's `subject.id` arrives as `principal`. There is no wrapper object and no second
availability flag. `granted_permission_sets` stays for existing policies, and its content now
comes from the permit, not from the token exchange. `example:delegation-lookup.resolver.body-path`

The canonical IDs let one policy serve several deployments. This rule is from the policy that
the scenarios use. It names no UUID:

```rego
result := {"action": "allow"} if {
	c := input.context
	c.agent.canonical_id == "data-assistant"
	c.resource.canonical_id == "repo-api"
	some ps in c.permission_sets
	ps.canonical_id == "repo-reader"
	some svc in ps.services
	svc.id == c.resource.service_id
}
```

Two deployments with different UUIDs for the agent, the service, and the permission set get the
same decision from it, on both kinds of request. In a deployment where `repo-reader` has no
canonical ID, the rule does not match and the policy denies. `example:delegation-lookup.resolver.canonical-policy`

### The delegation, the policy, and the token each have a say

A permit only informs the policy. Each of three checks can stop a request:

- **The delegation.** When the broker denies, ExtProc answers `403` with `access_denied` and the
  consent URL as `error_uri`. The policy does not run, and nothing reaches the tool server. `example:delegation-lookup.resolver.denial`
- **The policy.** The delegation covers the resource, but the policy denies the request. ExtProc
  answers `403` and does not exchange a token. `example:delegation-lookup.resolver.policy-denies`
- **The token.** The delegation covers the resource, but Alice has no usable UserSession. The
  exchange fails, ExtProc forwards nothing, and it answers as it does for any failed exchange. `example:delegation-lookup.resolver.exchange-fails`

ExtProc also compares the two answers on a request with a body. The exchange names a principal
and an agent. When they differ from those of the permit, ExtProc answers `503` and forwards
nothing. `example:delegation-lookup.resolver.body-path`

### How fresh the policy input is

ExtProc keeps a permit for the time that the broker allows, and never longer than its own
setting `grant_context.max_staleness`. With a limit of two seconds, a 60-second permit is asked
for again after two seconds. A permit belongs to one subject token and one resource: another
token or another resource always causes a new evaluation. `example:delegation-lookup.resolver.cache-isolation`

This limit is independent of the exchanged token. Alice revokes her grant while ExtProc still
holds a valid token for her. When the permit's time is over, ExtProc asks the broker again, gets
the denial, and answers `403` with the consent URL. `example:delegation-lookup.resolver.revocation`

Three more rules keep the input honest:

- ExtProc never keeps a denial. When Alice consents again, the next request without a body
  passes at once. A request with a body can stay blocked for a few seconds more, because the
  token exchange has its own short wait after a refusal. `example:delegation-lookup.resolver.denial-not-cached`
- ExtProc never falls back to an old permit. When the permit's time is over and the broker does
  not answer, ExtProc returns `503` with `service_unavailable` and the description
  `grant context unavailable`. The policy does not run. `example:delegation-lookup.resolver.broker-unavailable`
- A changed grant ends the reuse of an exchanged token. Alice narrows her grant and connects the
  Repository API again with `read:repo` only. On the first request after the permit's time is
  over, ExtProc exchanges once more and forwards the new token. When that exchange fails, it
  forwards no token at all. `example:delegation-lookup.resolver.narrowed-grant`

## Rolling out the resolver

The resolver is off unless the operator turns it on. An ExtProc without a `grant_context` block
makes no discovery request and no evaluation request. Its policy input has none of the five
Grant Context members and keeps the permission sets from the token exchange. `example:delegation-lookup.rollout.off-by-default`

```yaml
authorization:
  enabled: true
grant_context:
  enabled: true
  policy_decision_point: ""   # empty: the origin of oauth2.token_endpoint
  request_timeout: 5s
  max_staleness: 60s
```

The values shown are the defaults, except `enabled`, which defaults to `false`. `example:delegation-lookup.rollout.defaults`
The settings are checked only when the resolver is on. Both durations must be positive. The PDP
identifier must be an absolute `https` URL without user information, query, or fragment; plain
`http` needs `oauth2.tls.allow_http`. An identifier with a path, such as
`https://example.com/broker`, is kept as written. `example:delegation-lookup.rollout.validation`

At startup ExtProc must find the broker it expects, before it accepts a single request:

- The resolver needs the policy check. With `authorization.enabled: false`, ExtProc refuses to
  start, with the error `grant_context.enabled requires authorization.enabled`. It does not
  listen and sends nothing to the broker. `example:delegation-lookup.rollout.requires-authorization`
- ExtProc reads the discovery document of the PDP identifier. Without a setting, that is the
  origin of its token endpoint. It then sends evaluations to the endpoint that the document
  names, never to a guessed path. `example:delegation-lookup.rollout.default-target`
- When the document is unavailable or invalid, ExtProc tries again and does not listen until
  discovery succeeds. The attempts carry no credential. `example:delegation-lookup.rollout.discovery-retry`
- When the document names another PDP than the expected one, ExtProc refuses to start. The error
  shows both values, and no credential reaches that service. `example:delegation-lookup.rollout.identifier-mismatch`

The expected identifier must equal the broker's public URL exactly. In the local Docker Compose
setup the public URL is `http://aib.localhost:3000` while the OAuth2 issuer is
`http://localhost:3000`, so ExtProc there must expect the public URL.

### Policies written for the exchange response keep working

The token exchange still returns `principal`, `agent_id`, and `granted_permission_sets`: `example:delegation-lookup.rollout.exchange-fields`

```http example="delegation-lookup.rollout.exchange-fields"
POST /oauth2/token HTTP/1.1
Content-Type: application/x-www-form-urlencoded

grant_type=urn%3Aietf%3Aparams%3Aoauth%3Agrant-type%3Atoken-exchange
&subject_token=…
&subject_token_type=urn%3Aietf%3Aparams%3Aoauth%3Atoken-type%3Aaccess_token
&client_assertion_type=urn%3Aietf%3Aparams%3Aoauth%3Aclient-assertion-type%3Ajwt-bearer
&client_assertion=…
&resource=https%3A%2F%2Fauthzen.example.com%2Frepos

HTTP/1.1 200 OK

{
  "access_token": "…",
  "scope": "read:repo",
  "granted_permission_sets": {
    "770e8400-e29b-41d4-a716-446655440001": ["660e8400-e29b-41d4-a716-446655440010"],
    "770e8400-e29b-41d4-a716-446655440002": [
      "660e8400-e29b-41d4-a716-446655440010",
      "660e8400-e29b-41d4-a716-446655440011"
    ]
  },
  "principal": "alice@example.com",
  "agent_id": "550e8400-e29b-41d4-a716-446655440000",
  "…": "…"
}
```

The contract marks `granted_permission_sets` in this response as deprecated, and `principal` and
`agent_id` not. A policy author who turns the resolver on can move a policy from
`granted_permission_sets` to `permission_sets` at any time, because both are present.

## Not yet on this page

- The denial codes for an empty grant, an undeclared or deleted permission set, a missing service
  definition, an excluded service, and an empty scope intersection have scenarios, but the page
  shows only three codes.
- The page omits further request failures that have tests: an expired subject token, malformed
  JSON, and wrong member types.
- A narrowed grant does not narrow a provider token that Alice has not renewed, and two
  simultaneous requests with different permits can end with one `503`. Scenarios cover both
  cases; the page leaves them out.
- The `WWW-Authenticate` challenge that ExtProc adds to a denial on a request with a body belongs
  to [Gateway token exchange](gateway-token-exchange.md).
- Audit records and telemetry of evaluations and of the resolver belong to
  [Observability and audit](observability-and-audit.md).
- No test on a running ExtProc shows a PDP identifier with a path prefix or the Docker Compose
  setup, so the page states only what the unit tests prove about them.
- No scenario records the evaluation exchange itself. The request and the answers above are
  illustrations that follow the assertions of the scenarios.

## Sources

The behavior on this page was decided in `specs/054-authzen-delegation-pip/spec.md`,
`adrs/048-authzen-delegation-pip.md`, and `adrs/20261125-155107-compose-local-oauth-issuer.md`.
The contract is `api/enduser/openapi.yaml`. The settings are in `docs/configuration.md` and
`examples/config/extproc-grant-context.yaml`. The scenarios are in
`tests/e2e/authzen_delegation_test.go`, `tests/e2e/authzen_delegation_denial_test.go`,
`tests/e2e/authzen_delegation_errors_test.go`, `tests/e2e/authzen_delegation_compat_test.go`,
`tests/e2e/grant_context_journey_test.go`, and `tests/e2e/extproc/grant_context_startup_test.go`.
The policy is `tests/e2e/fixtures/policies/grant_context_canonical.rego`. The unit tests are in
`internal/adapters/http/enduser/`, `internal/extproc/config/`, and `internal/extproc/grantcontext/`.

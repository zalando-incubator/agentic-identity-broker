---
title: "Impersonation"
description: Living specification of how a privileged client obtains a broker-signed token that represents a user or an agent. Every example on this page is checked against tests.
---

# Impersonation

Some callers cannot send a user through a browser sign-in. A chat bridge or an API gateway already
knows who the user is and which agent works for that user. Impersonation lets such a
**Privileged Client** ask the broker for a broker-signed token that represents the user, or the
agent itself. This page describes that request, the rules that a platform operator writes for it,
and each answer the client can get.

:::note How to read this page
This is a living specification. A badge after a sentence links to the test that proves it and
names its type: "e2e test" for an acceptance scenario on a running broker, "integration test", or
"unit test". Each HTTP exchange shown here is compared with what its scenario really sent and
received. `just living-docs` runs the comparison and fails when the page and the broker disagree.
UUIDs and timestamps are synthetic. The check compares timestamps by shape and UUIDs by which of
them are equal.
:::

## The cast

Alice uses the agent *Research Assistant*. The broker knows the agent under a UUID and under the
canonical ID `impersonation-target`. The agent's allowed scopes are `read` and `write`. In the
first part of this page Alice's **Principal** is `user-1` and her email is `user@example.com`.
Alice gave the agent a **UserGrant**.

A gateway is the Privileged Client. Its identity is `gateway-prod`. An identity provider that the
operator trusts signs three JWTs for each request:

| Credential | Request parameter | Who it identifies |
|---|---|---|
| **ClientAssertion** | `client_assertion` | The gateway: `gateway-prod` |
| Actor token | `actor_token` | The party that acts: `actor-1` |
| Subject token | `subject_token` | The party that the new token represents: `user-1` |

The broker runs in `local` mode and signs its own tokens. A broker in `hybrid` mode refuses to
start with an impersonation configuration. `example:impersonation.mode.local-only`

## What the operator configures

The operator sets an audience prefix and an ordered list of **Impersonation Rules**. The
acceptance suite uses the equivalent of this configuration. The block is an illustration; the
check does not compare it.

```yaml
oauth2_authorization_server:
  mode: local
  impersonation:
    audience_prefix: https://broker.example.com/impersonation
    rules:
      - name: internal-gateway
        roles:
          client_assertion:
            expected_audience: https://broker.example.com/impersonation
            principal_expression: client_assertion.sub
          actor:
            expected_audience: https://broker.example.com/impersonation
            principal_expression: actor_token.sub
          subject:
            expected_audience: https://broker.example.com/impersonation
            principal_expression: subject_token.sub
            email_expression: "has(subject_token.email) ? subject_token.email : ''"
        trusted_issuers:
          - issuer_uri: https://idp.example.com
            jwks_uri: https://idp.example.com/jwks.json
            allowed_algorithms: [RS256, ES256]
            signs_roles: [client_assertion, actor, subject]
        authorization:
          type: cel
          cel:
            expression: client_assertion.sub == "gateway-prod"
```

A rule names the issuers that can sign each credential, says how to read an identity from each
credential, and ends with one CEL predicate. The page "Trust anchors" describes where an issuer's
keys come from.

The broker checks the rules before it accepts traffic. It does not start when a trusted issuer
has no `allowed_algorithms`, `example:impersonation.config.allowed-algorithms-required` when
that list has a symmetric algorithm such as `HS256`, `example:impersonation.config.symmetric-algorithm`
or when a rule has no predicate. `example:impersonation.config.predicate-required` The same
check refuses the configuration in `proxy` mode, an empty audience prefix, an empty rule list,
two rules with one name, a missing or unknown role, a role without `principal_expression`, and a
signed role that no trusted issuer signs. `example:impersonation.config.rule-validation`

Some identity providers sign credentials without an `aud` claim. For such a credential, a signed
role sets `audience_requirement: absent` in place of `expected_audience`. The broker then accepts
the credential only when it has no `aud` claim, and the predicate of the rule must reference that
credential. `example:impersonation.audience-absent.accepted` A credential that has an `aud` claim
does not pass this check. `example:impersonation.audience-absent.rejects-aud` The broker does
not start when a role sets both keys, when the value is not `absent`, or when an unsigned
subject role sets the key. `example:impersonation.audience-absent.config`

## One request, one broker token

The gateway sends a token exchange request. The `audience` parameter selects impersonation: it is
the configured prefix, a slash, and the UUID of the **Target Agent**. The broker answers with a
token that it signed itself: `example:impersonation.issue.signed-subject`

```http example="impersonation.issue.signed-subject"
POST /oauth2/token HTTP/1.1
Content-Type: application/x-www-form-urlencoded

grant_type=urn%3Aietf%3Aparams%3Aoauth%3Agrant-type%3Atoken-exchange
&audience=https%3A%2F%2Fbroker.example.com%2Fimpersonation%2F550e8400-e29b-41d4-a716-446655440000
&client_assertion_type=urn%3Aietf%3Aparams%3Aoauth%3Aclient-assertion-type%3Ajwt-bearer
&client_assertion=…
&actor_token_type=urn%3Aietf%3Aparams%3Aoauth%3Atoken-type%3Ajwt
&actor_token=…
&subject_token_type=urn%3Aietf%3Aparams%3Aoauth%3Atoken-type%3Ajwt
&subject_token=…

HTTP/1.1 200 OK
Content-Type: application/json
Cache-Control: no-store

{
  "access_token": "…",
  "token_type": "Bearer",
  "issued_token_type": "urn:ietf:params:oauth:token-type:access_token"
}
```

The same scenario decodes the access token and checks these claims:

- `sub` is `user-1`, the identity from the subject token. The token represents Alice.
- `agent_id` is the UUID of the Research Assistant, taken from `audience`.
- `act` holds `sub`: `actor-1` and `iss`: the issuer that signed the actor token. A receiver can
  see who acted for Alice.
- `scope` is empty, and the response has no `scope` member, because the request asked for none.

The token also has the usual `iss`, `iat`, `exp`, and `jti` claims of a broker token, and the
`email` claim `user@example.com` from the subject token. It contains none of the submitted
credentials. `example:impersonation.issue.claims`

The broker records an `impersonation.decision.recorded` audit event for the request. The event contains
none of the three submitted tokens and not the issued token. `example:impersonation.audit.no-credentials`
For an issued token, the event names the rule that matched, the gateway, and the Target Agent. `example:impersonation.audit.success`
For a refused request, it has the OAuth error code, for example [`access_denied`](assert:impersonation.audit.failure "response.body.error"). `example:impersonation.audit.failure`
The event has only these members, apart from the time, level, and message of the log record: `event`, `outcome`,
`target_agent_id`, `rule`, `issuer_roles`, `privileged_client_identity`, `actor_identity`,
`subject_identity`, `subject_category`, `oauth_error_code`, and `request_id`. `example:impersonation.audit.fields`
`request_id` is the ID of the HTTP request. `example:impersonation.audit.request-id`

### The audience names the agent

The gateway can name the agent by its canonical ID instead of its UUID. The issued token is
equivalent, and `agent_id` is still the UUID. `example:impersonation.audience.canonical-id`

An audience under the prefix that names no registered agent gets `invalid_target`. The prefix
alone, or a suffix that is neither a UUID nor a valid canonical ID, gets `invalid_request`: `example:impersonation.audience.unknown-target`

```http example="impersonation.audience.unknown-target"
POST /oauth2/token HTTP/1.1
Content-Type: application/x-www-form-urlencoded

grant_type=urn%3Aietf%3Aparams%3Aoauth%3Agrant-type%3Atoken-exchange
&audience=https%3A%2F%2Fbroker.example.com%2Fimpersonation%2Funknown-canonical-target
&client_assertion_type=urn%3Aietf%3Aparams%3Aoauth%3Aclient-assertion-type%3Ajwt-bearer
&client_assertion=…
&actor_token_type=urn%3Aietf%3Aparams%3Aoauth%3Atoken-type%3Ajwt
&actor_token=…
&subject_token_type=urn%3Aietf%3Aparams%3Aoauth%3Atoken-type%3Ajwt
&subject_token=…

HTTP/1.1 400 Bad Request

{
  "error": "invalid_target",
  "error_description": "token exchange target is invalid or unavailable"
}
```

An audience outside the prefix does not select impersonation, and the broker issues no
impersonated token. `example:impersonation.audience.other` The broker then treats the request as
an ordinary token exchange, which the page "Token exchange" describes.

### Scopes stay inside the agent's allowed scopes

The gateway can ask for a scope. The Research Assistant allows `read`, so the request with
`scope=read` succeeds. The response and the token both carry the scope: `example:impersonation.scope.allowed`

```http example="impersonation.scope.allowed"
POST /oauth2/token HTTP/1.1
Content-Type: application/x-www-form-urlencoded

grant_type=urn%3Aietf%3Aparams%3Aoauth%3Agrant-type%3Atoken-exchange
&audience=https%3A%2F%2Fbroker.example.com%2Fimpersonation%2F550e8400-e29b-41d4-a716-446655440000
&scope=read
&client_assertion_type=urn%3Aietf%3Aparams%3Aoauth%3Aclient-assertion-type%3Ajwt-bearer
&client_assertion=…
&actor_token_type=urn%3Aietf%3Aparams%3Aoauth%3Atoken-type%3Ajwt
&actor_token=…
&subject_token_type=urn%3Aietf%3Aparams%3Aoauth%3Atoken-type%3Ajwt
&subject_token=…

HTTP/1.1 200 OK

{
  "access_token": "…",
  "token_type": "Bearer",
  "issued_token_type": "urn:ietf:params:oauth:token-type:access_token",
  "scope": "read"
}
```

The same request with `scope=admin` gets [`400`](assert:impersonation.scope.outside-allow-list "response.status") Bad Request with the error [`invalid_scope`](assert:impersonation.scope.outside-allow-list "response.body.error"), and
no token. `example:impersonation.scope.outside-allow-list`

### Request problems and their answers

The broker issues no token for a request with one of these problems:

| Request problem | Answer |
|---|---|
| `subject_token_type` is not the JWT type that the example shows | [`400`](assert:impersonation.request.subject-token-type "response.status") Bad Request, [`invalid_request`](assert:impersonation.request.subject-token-type "response.body.error") `example:impersonation.request.subject-token-type` |
| `actor_token_type` is absent | [`400`](assert:impersonation.request.actor-token-type "response.status") Bad Request, [`invalid_request`](assert:impersonation.request.actor-token-type "response.body.error") `example:impersonation.request.actor-token-type` |
| `resource` is also present | [`400`](assert:impersonation.request.resource "response.status") Bad Request, [`invalid_request`](assert:impersonation.request.resource "response.body.error") `example:impersonation.request.resource` |
| `requested_token_type` is not the access-token type | [`400`](assert:impersonation.request.requested-token-type "response.status") Bad Request, [`invalid_request`](assert:impersonation.request.requested-token-type "response.body.error") `example:impersonation.request.requested-token-type` |
| The actor token is expired | [`invalid_request`](assert:impersonation.credential.expired "response.body.error") `example:impersonation.credential.expired` |
| The client assertion has another audience than the rule expects | [`401`](assert:impersonation.credential.wrong-audience "response.status") Unauthorized, [`invalid_client`](assert:impersonation.credential.wrong-audience "response.body.error") `example:impersonation.credential.wrong-audience` |
| The subject token has no `sub` claim, so the rule finds no identity | An error `example:impersonation.credential.no-subject-identity` |

## Rules decide who can impersonate

The broker walks the rules in the configured order. A rule matches when all three credentials
validate against its trusted issuers and its predicate returns true. The first rule that matches
decides the request, and later rules are not applied. `example:impersonation.rules.first-match`
When the predicate of the first rule does not permit the gateway, the broker goes on to the
second rule. Two rules can trust the same issuer. `example:impersonation.rules.fall-through`

A client assertion from an issuer that no rule trusts is a failed client authentication. The
answer is [`401`](assert:impersonation.rules.untrusted-issuer "response.status") Unauthorized with the error
[`invalid_client`](assert:impersonation.rules.untrusted-issuer "response.body.error"). `example:impersonation.rules.untrusted-issuer`

A valid assertion for another client, `gateway-untrusted`, passes authentication but no predicate
permits it. The answer is [`403`](assert:impersonation.rules.predicate-denies "response.status") Forbidden with the error
[`access_denied`](assert:impersonation.rules.predicate-denies "response.body.error") and the description
[`token exchange is not authorized`](assert:impersonation.rules.predicate-denies "response.body.error_description"). `example:impersonation.rules.predicate-denies`

A predicate that cannot be evaluated, for example because it reads a claim that the subject
token does not have, is not a denial. The answer is [`500`](assert:impersonation.rules.predicate-error "response.status") Internal Server Error with the error
[`server_error`](assert:impersonation.rules.predicate-error "response.body.error") and [no `error_uri`](assert:impersonation.rules.predicate-error "!('error_uri' in response.body)"). `example:impersonation.rules.predicate-error`

The broker cannot validate a credential when it cannot fetch the key set of the issuer. Such a
rule does not match. If a later rule trusts the same issuer through a key set that the broker
can fetch, that rule decides the request. `example:impersonation.rules.key-set-fall-through`
If no rule is left, the broker answers with an error and issues no token. `example:impersonation.rules.key-set-unreachable`

## The user must have delegated to the agent

A rule says what the gateway may ask for. It does not replace the user's own decision. Suppose
the gateway asks for a token for a user who never gave the Research Assistant a UserGrant. Every
credential is valid and the rule permits the request. The broker still refuses, and it says
where the user can give consent: `example:impersonation.delegation.missing`

```http example="impersonation.delegation.missing"
POST /oauth2/token HTTP/1.1
Content-Type: application/x-www-form-urlencoded

grant_type=urn%3Aietf%3Aparams%3Aoauth%3Agrant-type%3Atoken-exchange
&audience=https%3A%2F%2Fbroker.example.com%2Fimpersonation%2F550e8400-e29b-41d4-a716-446655440000
&client_assertion_type=urn%3Aietf%3Aparams%3Aoauth%3Aclient-assertion-type%3Ajwt-bearer
&client_assertion=…
&actor_token_type=urn%3Aietf%3Aparams%3Aoauth%3Atoken-type%3Ajwt
&actor_token=…
&subject_token_type=urn%3Aietf%3Aparams%3Aoauth%3Atoken-type%3Ajwt
&subject_token=…

HTTP/1.1 400 Bad Request
Content-Type: application/json
Cache-Control: no-store

{
  "error": "invalid_grant",
  "error_description": "User authorization is insufficient. Please re-consent.",
  "error_uri": "http://localhost:8000/agents/550e8400-e29b-41d4-a716-446655440000"
}
```

The error is [`invalid_grant`](assert:impersonation.delegation.missing "response.body.error") with status
[`400`](assert:impersonation.delegation.missing "response.status"), not `access_denied`. Nothing is forbidden for the
gateway: the user's grant to the agent is missing, and the user can repair that. This is how the
token endpoint reports an unusable grant under RFC 6749, and a gateway recognizes the case by
`error_uri`. The answer has [no `WWW-Authenticate` header](assert:impersonation.delegation.missing "!('www-authenticate' in response.headers)"). `error_uri` is the broker's consent page
for the agent. The gateway can show the link to the user and repeat the request after the user
consented. A user whose UserGrant has expired gets the identical answer, so the response does not
reveal that a grant once existed. `example:impersonation.delegation.expired`

A request that no rule permits is different. It keeps `403 Forbidden` with `access_denied` and has
no `error_uri`, as the section about rules shows.

When the broker cannot read the stored UserGrants, it does not guess. The answer is
`500 Internal Server Error` with the error `server_error` and no `error_uri`. `example:impersonation.delegation.storage-unavailable`

## The bounded unsigned-subject exception

A chat bridge often has no identity provider that can sign a token for the chat user. For this
case a rule can set `verification: none` on its subject role. The gateway then sends the subject
as an unsigned JWT (`alg: none`). The client assertion and the actor token are still signed and
verified. The broker issues a token with the asserted `sub`, the email, and the same `act` claim. `example:impersonation.unsigned-subject.issue`

The exception has firm bounds:

- It exists only where a rule declares it. A rule with a signed subject role rejects an unsigned
  subject token with [`invalid_request`](assert:impersonation.unsigned-subject.signed-rule-rejects "response.body.error"). `example:impersonation.unsigned-subject.signed-rule-rejects`
- The predicate of such a rule must reference `subject_token`. Otherwise the broker does not
  start. `example:impersonation.unsigned-subject.predicate-must-bind` The predicate is the only
  control over which subjects the gateway can assert, so it cannot be left open.
- The user delegation is still required. An asserted user without a UserGrant gets the same
  `400 invalid_grant` answer with the consent link. `example:impersonation.unsigned-subject.delegation-missing`

## A token for the agent itself

Some work has no user. A scheduled research run acts for the Research Assistant alone. A rule
can allow this with its **Allowed Subject Categories**:

```yaml
      - name: subject-eligibility
        allowed_subject_categories: [agent]
```

The broker gives each request a **Subject Category**. The category is `agent` only when the
subject token's `sub` is exactly the UUID of the Target Agent. The
gateway sends the same request as in the first example, with a signed subject token whose `sub`
is the agent's UUID, and gets the same kind of `200 OK` answer.

The result is an **Agent-Subject Token**. Its `sub` and its `agent_id` are both the agent's UUID.
It has no `email` claim and no claim that names the category. No UserGrant is needed, and the
broker creates no UserGrant and no UserSession for the agent. `example:impersonation.agent-subject.issue`

### Each rule says which subjects it accepts

A rule accepts `human`, `agent`, or both. A rule that omits the list accepts `human` only. The
acceptance suite uses Alice as `alice@example.com` here, with a UserGrant and a UserSession, and
tries both subjects against each kind of rule: `example:impersonation.agent-subject.categories`

| Rule accepts | Subject `alice@example.com` | Subject is the Target Agent's UUID |
|---|---|---|
| `[human]` | Token for Alice | `access_denied` |
| `[agent]` | `access_denied` | Agent-Subject Token |
| `[human, agent]` | Token for Alice | Agent-Subject Token |

A denied request in this table gets `403 Forbidden` with the description
`impersonation not permitted` and no `error_uri`. Consent cannot repair it.

The list must have one or two entries from `human` and `agent`, each at most once and in lower
case. With an empty list, another value, or another YAML shape, the broker does not start. `example:impersonation.config.subject-categories`

Two cases close the gaps between the categories:

- On a human-only rule, a signed `sub` equal to the Target Agent's UUID is denied. The broker
  does not treat it as a user, even when a UserGrant exists for a Principal with that same text. `example:impersonation.agent-subject.human-only-rule`
- A signed `sub` equal to the UUID of a different registered agent is denied, on a human-only
  rule and on a rule that accepts both categories. One agent cannot be represented in a token for another, and the broker does not fall
  back to treating that UUID as a user. `example:impersonation.agent-subject.other-agent`

An unsigned subject can also be an agent subject, when the rule sets `verification: none`,
accepts `agent`, and its predicate binds `subject_token.sub`. `example:impersonation.agent-subject.unsigned`

### What an Agent-Subject Token cannot do

An Agent-Subject Token represents no user, so it must not reach anything that belongs to a
user. The broker refuses to exchange it for a third-party service token. The answer is
[`403`](assert:impersonation.agent-subject.no-third-party-exchange "response.body.error_description.startsWith('agent-subject') ? response.status : 0") Forbidden with `access_denied` and the description
[`agent-subject tokens cannot be exchanged for third-party service tokens`](assert:impersonation.agent-subject.no-third-party-exchange "response.body.error_description.startsWith('agent-subject') ? response.body.error_description : ''"). `example:impersonation.agent-subject.no-third-party-exchange`

It also cannot ask a user for a tool approval. The gateway sends the Agent-Subject Token as the
bearer token in `Authorization`, and the broker creates no **ToolApproval**: `example:impersonation.agent-subject.no-approvals`

```http example="impersonation.agent-subject.no-approvals"
POST /api/approvals HTTP/1.1
Content-Type: application/json
X-Client-Assertion: …

{
  "metadata": {
    "description": "Run tests"
  },
  "tool_name": "run_tests",
  "arguments": {
    "suite": "unit"
  }
}

HTTP/1.1 403 Forbidden

{
  "error": "forbidden",
  "message": "agent-subject tokens cannot authenticate approval requests"
}
```

The same request with a token that represents a user creates the approval.

### The detector can be replaced

The broker recognizes an Agent-Subject Token with a CEL expression, the detector. By default it
matches a token whose `sub` equals its `agent_id`. An operator can set another expression in
`token_exchange.claim_extraction.agent_subject_expression`:

- A replacement that also matches the token gives the same `access_denied` answer. `example:impersonation.agent-subject.detector-replacement`
- A replacement that does not match the token lets the request go on to the checks for a user.
  Here the answer is the `403 access_denied` of an ordinary token exchange with the consent
  link, because no UserGrant exists. `example:impersonation.agent-subject.detector-non-matching`
- A replacement that does not return a boolean fails closed. The answer is
  `500 Internal Server Error` with `server_error`, and the broker reads no UserGrant and no
  UserSession. `example:impersonation.agent-subject.detector-failure`
- A replacement must reference `subject_token.sub`. Otherwise the broker does not start. `example:impersonation.agent-subject.detector-must-bind`

## Not yet on this page

These parts of the capability have no test that this page can cite:

- A running broker in `proxy` or `hybrid` mode that receives a request with an impersonation
  audience. The page shows only that such a broker does not start with an impersonation
  configuration.
- An expired client assertion or subject token, and an actor token or subject token with a wrong
  audience, as complete requests. The acceptance suite sends only an expired actor token and a
  client assertion with a wrong audience.
- The status code for an expired actor token, and the status code and error code for a subject
  token without identity and for an unreachable issuer key set. The scenarios check only that
  the broker issues no token.
- A complete request with a credential that has no `aud` claim. The policy for such credentials
  is proven by unit tests only.
- A user whose UserGrant is active but whose consent is not complete, for example because a
  mandatory service has no usable UserSession. `adrs/20261120-145501-human-impersonation-consent-status.md`
  decides that the broker then applies the checks of the browser sign-in and gives the same
  `400 invalid_grant` answer with the consent link. No example on this page shows it.

## Sources

The behavior on this page was decided in `specs/037-oauth2-user-impersonation/spec.md`,
`specs/054-agent-subject-impersonation/spec.md`,
`adrs/031-unverified-subject-unsigned-jwt.md`,
`adrs/032-impersonation-requires-user-delegation.md`,
`adrs/034-audience-absent-impersonation-credentials.md`,
`adrs/045-agent-subject-impersonation.md`, and
`adrs/20261120-145501-human-impersonation-consent-status.md`. The contract is `api/enduser/openapi.yaml`. An example
configuration is `examples/config/impersonation-agent-subject.yaml`. The scenarios are in
`tests/e2e/impersonation_test.go` and `tests/e2e/agent_subject_impersonation_test.go`. Unit tests
in `internal/config/`, `internal/domain/impersonation/`, and `internal/adapters/http/enduser/`
prove the remaining configuration and audit claims.

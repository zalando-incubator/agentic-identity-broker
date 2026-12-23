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
credential, and ends with one authorization. Its `type` is `cel` for a CEL predicate, as here,
`opa` for an OPA decision, or `cel+opa` for both. The section "A rule can ask an OPA policy"
describes the second type, and the section "A rule can ask CEL first and OPA second" describes
the third. The page "Trust anchors" describes where an issuer's keys come from.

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

- `sub` is [`user-1`](assert:impersonation.issue.signed-subject "jwt(response.body.access_token).sub"), the identity from the subject token. The token represents Alice.
- `agent_id` is [the UUID of the Research Assistant](assert:impersonation.issue.signed-subject "request.body.audience.endsWith('/' + jwt(response.body.access_token).agent_id)"), taken from `audience`.
- `act` holds `sub`: [`actor-1`](assert:impersonation.issue.signed-subject "jwt(response.body.access_token).act.sub") and `iss`: the issuer that signed the actor token. A receiver can
  see who acted for Alice.
- `scope` is [empty](assert:impersonation.issue.signed-subject "jwt(response.body.access_token).scope == ''"), and the response has [no `scope` member](assert:impersonation.issue.signed-subject "!('scope' in response.body)"), because the request asked for none.

The token also has the usual `iss`, `iat`, `exp`, and `jti` claims of a broker token, and the
`email` claim [`user@example.com`](assert:impersonation.issue.claims "facts.email") from the subject token. It contains none of the submitted
credentials. `example:impersonation.issue.claims`

The broker records an `impersonation.decision.recorded` audit event for the request. The event contains
none of the three submitted tokens and not the issued token. `example:impersonation.audit.no-credentials`
For an issued token, the event names the rule that matched, the gateway, and the Target Agent. `example:impersonation.audit.success`
For a refused request, it has the OAuth error code, for example `access_denied`. `example:impersonation.audit.failure`
The event has only these members, apart from the time, level, and message of the log record, and
apart from the members about the authorization that the section about OPA policies names: `event`, `outcome`,
`target_agent_id`, `rule`, `issuer_roles`, `privileged_client_identity`, `actor_identity`,
`subject_identity`, `subject_category`, `oauth_error_code`, and `request_id`. `example:impersonation.audit.fields`
`request_id` is the ID of the HTTP request. `example:impersonation.audit.request-id`

### The audience names the agent

The gateway can name the agent by its canonical ID instead of its UUID. The issued token is
equivalent, and `agent_id` is [still the UUID](assert:impersonation.audience.canonical-id "request.body.audience.endsWith('/impersonation-target') && jwt(response.body.access_token).agent_id.size() == 36"). `example:impersonation.audience.canonical-id`

An audience under the prefix that names no registered agent gets [`invalid_target`](assert:impersonation.audience.unknown-target "response.body.error"). The prefix
alone, or a suffix that is neither a UUID nor a valid canonical ID, gets [`invalid_request`](assert:impersonation.audience.unknown-target "response.body.error where request.body.audience in ['https://broker.example.com/impersonation', 'https://broker.example.com/impersonation/not a canonical id']"): `example:impersonation.audience.unknown-target`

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

An audience outside the prefix does not select impersonation, and the broker issues
[no impersonated token](assert:impersonation.audience.other "!('access_token' in response.body)"). `example:impersonation.audience.other` The broker then treats the request as
an ordinary token exchange, which the page "Token exchange" describes.

### Scopes stay inside the agent's allowed scopes

The gateway can ask for a scope. The Research Assistant allows `read`, so the request with
`scope=read` succeeds. [The response](assert:impersonation.scope.allowed "response.body.scope == 'read'") and [the token](assert:impersonation.scope.allowed "jwt(response.body.access_token).scope == 'read'") both carry the scope: `example:impersonation.scope.allowed`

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
[no token](assert:impersonation.scope.outside-allow-list "!('access_token' in response.body)"). `example:impersonation.scope.outside-allow-list`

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
| The subject token has no `sub` claim, so the rule finds no identity | [An error](assert:impersonation.credential.no-subject-identity "'error' in response.body") and [no token](assert:impersonation.credential.no-subject-identity "!('access_token' in response.body)") `example:impersonation.credential.no-subject-identity` |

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
If no rule is left, the broker answers with [an error](assert:impersonation.rules.key-set-unreachable "'error' in response.body") and issues [no token](assert:impersonation.rules.key-set-unreachable "!('access_token' in response.body)"). `example:impersonation.rules.key-set-unreachable`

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
`error_uri`. The answer has [no `WWW-Authenticate` header](assert:impersonation.delegation.missing "!('www-authenticate' in response.headers)"). `error_uri` is [the broker's consent page for the agent](assert:impersonation.delegation.missing "response.body.error_uri.endsWith('/agents/' + request.body.audience.substring(request.body.audience.lastIndexOf('/') + 1))"). The gateway can show the link to the user and repeat the request after the user
consented. A user whose UserGrant has expired gets the identical answer, status [`400`](assert:impersonation.delegation.expired "response.status") with [`invalid_grant`](assert:impersonation.delegation.expired "response.body.error") and [the same `error_uri`](assert:impersonation.delegation.expired "response.body.error_uri.endsWith('/agents/' + request.body.audience.substring(request.body.audience.lastIndexOf('/') + 1))"), so the response does not
reveal that a grant once existed. `example:impersonation.delegation.expired`

A request that no rule permits is different. It keeps [`403`](assert:impersonation.rules.predicate-denies "response.status") Forbidden with [`access_denied`](assert:impersonation.rules.predicate-denies "response.body.error") and has
[no `error_uri`](assert:impersonation.rules.predicate-denies "!('error_uri' in response.body)"), as the section about rules shows.

When the broker cannot read the stored UserGrants, it does not guess. The answer is
`500 Internal Server Error` with the error `server_error` and no `error_uri`. `example:impersonation.delegation.storage-unavailable`

## The bounded unsigned-subject exception

A chat bridge often has no identity provider that can sign a token for the chat user. For this
case a rule can set `verification: none` on its subject role. The gateway then sends the subject
as an unsigned JWT (`alg: none`). The client assertion and the actor token are still signed and
verified. The broker issues a token with the asserted `sub`, here [`chat-user-1`](assert:impersonation.unsigned-subject.issue "jwt(response.body.access_token).sub"), the email, here [`chat-user-1@example.com`](assert:impersonation.unsigned-subject.issue "jwt(response.body.access_token).email"), and [the same `act` claim](assert:impersonation.unsigned-subject.issue "jwt(response.body.access_token).act.sub == 'actor-1'"). `example:impersonation.unsigned-subject.issue`

The exception has firm bounds:

- It exists only where a rule declares it. A rule with a signed subject role rejects an unsigned
  subject token with [`invalid_request`](assert:impersonation.unsigned-subject.signed-rule-rejects "response.body.error"). `example:impersonation.unsigned-subject.signed-rule-rejects`
- The CEL predicate of such a rule must reference `subject_token`. Otherwise the broker does not
  start. `example:impersonation.unsigned-subject.predicate-must-bind` The predicate is the only
  control over which subjects the gateway can assert, so it cannot be left open. A rule of type
  `opa` has no such check, as the section about OPA policies says.
- The user delegation is still required. An asserted user without a UserGrant gets the same
  [`400`](assert:impersonation.unsigned-subject.delegation-missing "response.status") [`invalid_grant`](assert:impersonation.unsigned-subject.delegation-missing "response.body.error") answer with [the consent link](assert:impersonation.unsigned-subject.delegation-missing "response.body.error_uri.endsWith('/agents/' + request.body.audience.substring(request.body.audience.lastIndexOf('/') + 1))"). `example:impersonation.unsigned-subject.delegation-missing`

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
is the agent's UUID, and gets the same kind of [`200`](assert:impersonation.agent-subject.issue "response.status where request.path == '/oauth2/token'") OK answer.

The result is an **Agent-Subject Token**. Its `sub` and its `agent_id` are [both the agent's UUID](assert:impersonation.agent-subject.issue "request.body.audience.endsWith('/' + jwt(response.body.access_token).sub) && jwt(response.body.access_token).sub == jwt(response.body.access_token).agent_id where request.path == '/oauth2/token'").
It has [no `email` claim](assert:impersonation.agent-subject.issue "!('email' in jwt(response.body.access_token)) where request.path == '/oauth2/token'") and [no claim that names the category](assert:impersonation.agent-subject.issue "!('subject_category' in jwt(response.body.access_token)) where request.path == '/oauth2/token'"). No UserGrant is needed, and the
broker creates no UserGrant and no UserSession for the agent. `example:impersonation.agent-subject.issue`

### Each rule says which subjects it accepts

A rule accepts `human`, `agent`, or both. A rule that omits the list accepts `human` only. The
acceptance suite uses Alice as `alice@example.com` here, with a UserGrant and a UserSession, and
tries both subjects against each kind of rule: `example:impersonation.agent-subject.categories`

| Rule accepts | Subject `alice@example.com` | Subject is the Target Agent's UUID |
|---|---|---|
| `[human]` | Token for Alice | [`access_denied`](assert:impersonation.agent-subject.categories "response.body.error where request.path == '/oauth2/token' && response.status != 200") |
| `[agent]` | [`access_denied`](assert:impersonation.agent-subject.categories "response.body.error where request.path == '/oauth2/token' && response.status != 200") | Agent-Subject Token |
| `[human, agent]` | Token for Alice | Agent-Subject Token |

A denied request in this table gets [`403`](assert:impersonation.agent-subject.categories "response.status where request.path == '/oauth2/token' && 'error' in response.body") Forbidden with the description
[`impersonation not permitted`](assert:impersonation.agent-subject.categories "response.body.error_description where request.path == '/oauth2/token' && 'error' in response.body") and [no `error_uri`](assert:impersonation.agent-subject.categories "!('error_uri' in response.body) where request.path == '/oauth2/token'"). Consent cannot repair it.

The list must have one or two entries from `human` and `agent`, each at most once and in lower
case. With an empty list, another value, or another YAML shape, the broker does not start. `example:impersonation.config.subject-categories`

Two cases close the gaps between the categories:

- On a human-only rule, a signed `sub` equal to the Target Agent's UUID is [denied](assert:impersonation.agent-subject.human-only-rule "response.status == 403 && response.body.error == 'access_denied' where last"). The broker
  does not treat it as a user, even when a UserGrant exists for a Principal with that same text. `example:impersonation.agent-subject.human-only-rule`
- A signed `sub` equal to the UUID of a different registered agent is [denied](assert:impersonation.agent-subject.other-agent "response.status == 403 && response.body.error == 'access_denied' where request.path == '/oauth2/token'"), on a human-only
  rule and on a rule that accepts both categories. One agent cannot be represented in a token for another, and the broker does not fall
  back to treating that UUID as a user. `example:impersonation.agent-subject.other-agent`

An unsigned subject can also be an agent subject, when the rule sets `verification: none`,
accepts `agent`, and its predicate binds `subject_token.sub`. `example:impersonation.agent-subject.unsigned`

### What an Agent-Subject Token can reach

An Agent-Subject Token represents no user, so it never reaches anything that belongs to a
user. A gateway can exchange it for a token of a third-party service, but only through what an
administrator gave the agent itself: an **Agent Grant**, which the admin API calls the
self-grant, and an **Account Link** to a **Service Account**.
[Token exchange](token-exchange.md#an-agent-that-acts-for-itself) describes that path.

The Research Assistant has no Agent Grant, and the gateway asks for a GitHub token with the
Agent-Subject Token. The answer is
[`403`](assert:impersonation.agent-subject.exchange-agent-path "response.status where last") Forbidden with [`access_denied`](assert:impersonation.agent-subject.exchange-agent-path "response.body.error where last") and the description
[`the agent holds no grant for its own use`](assert:impersonation.agent-subject.exchange-agent-path "response.body.error_description where last"). The member `subject_category` of the answer is
[`agent`](assert:impersonation.agent-subject.exchange-agent-path "response.body.subject_category where last"), and the answer has
[no `error_uri`](assert:impersonation.agent-subject.exchange-agent-path "!('error_uri' in response.body) where last"): nobody can consent for an agent. The broker reads no
UserGrant and no UserSession for this answer. `example:impersonation.agent-subject.exchange-agent-path`

An Agent-Subject Token cannot ask a user for a tool approval. The gateway sends the Agent-Subject Token as the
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

The same request with a token that represents a user [creates the approval](assert:impersonation.agent-subject.no-approvals "response.status == 201 && response.body.data.status == 'pending' where last").

An Agent Grant and an Account Link do not change this. For an agent that has both, the request
for an approval and the request to consume one each get
[`403`](assert:impersonation.agent-subject.no-approvals-with-grant "response.status where request.path.startsWith('/api/approvals')") Forbidden with the same message, and the broker creates
no ToolApproval. `example:impersonation.agent-subject.no-approvals-with-grant`

### The detector can be replaced

The broker recognizes an Agent-Subject Token with a CEL expression, the detector. By default it
matches a token whose `sub` equals its `agent_id`. An operator can set another expression in
`token_exchange.claim_extraction.agent_subject_expression`:

- A replacement that also matches the token changes nothing. The exchange takes the path for
  an agent, and without an Agent Grant the answer is the same [`access_denied`](assert:impersonation.agent-subject.detector-replacement "response.body.error where last") with [the same description](assert:impersonation.agent-subject.detector-replacement "response.body.error_description == 'the agent holds no grant for its own use' && response.body.subject_category == 'agent' where last"). `example:impersonation.agent-subject.detector-replacement`
- A replacement that does not match the token lets the request go on to the checks for a user.
  The broker then treats the agent's UUID as the Principal of a user. Here the answer is the
  [`403`](assert:impersonation.agent-subject.detector-non-matching "response.status where last") [`access_denied`](assert:impersonation.agent-subject.detector-non-matching "response.body.error where last") of an ordinary token exchange with [the consent link](assert:impersonation.agent-subject.detector-non-matching "response.body.error_uri.contains('/agents/') where last")
  and [no `subject_category`](assert:impersonation.agent-subject.detector-non-matching "!('subject_category' in response.body) where last"), because no UserGrant exists. `example:impersonation.agent-subject.detector-non-matching`
- A replacement that does not return a boolean fails closed. The answer is
  [`500`](assert:impersonation.agent-subject.detector-failure "response.status where last") Internal Server Error with [`server_error`](assert:impersonation.agent-subject.detector-failure "response.body.error where last"), and the broker reads no UserGrant and no
  UserSession. `example:impersonation.agent-subject.detector-failure`
- A replacement must reference `subject_token.sub`. Otherwise the broker does not start. `example:impersonation.agent-subject.detector-must-bind`

## A rule can ask an OPA policy

A CEL predicate sees only the three credentials and the request. Some organizations keep a
register of approved agents in a governance system and write their policies in Rego, the language
of Open Policy Agent (OPA). For this case a rule sets `authorization.type` to `opa` in place of
`cel`. An OPA policy then decides what the CEL predicate decides in the other rules. Everything
else on this page stays as it is: the credential checks, the Subject Categories, the scopes, and
the UserGrant.

The examples in this section use another cast. The agent is the *Inventory Assistant*, with the
canonical ID `inventory-assistant`, the **External ID** `inventory-agent`, and the allowed scope
`read`. The gateway is `gateway-1`, the actor is `automation-worker`, and Alice's Principal is
`alice@example.com`. Alice gave the agent a UserGrant. Each request asks for `scope=read`.

### One engine for all OPA rules

The broker runs one **Impersonation OPA Engine**. Every rule with an OPA decision uses it. The
operator configures the engine once, next to the rules. A rule names only its decision. The
block is an illustration; the check does not compare it.

```yaml
oauth2_authorization_server:
  mode: local
  impersonation:
    audience_prefix: https://broker.example.com/impersonation
    opa:
      policy:
        config_file: /etc/broker/opa/bootstrap.yaml   # or path: /etc/broker/opa/bundle
      startup_timeout: 30s
    rules:
      - name: governed-inventory
        # roles and trusted_issuers as in the first example
        authorization:
          type: opa
          opa:
            package: company.impersonation
            decision: result
```

The engine gets its policies and data from one of two places:

- `policy.config_file` names a **Policy Bootstrap** file. It tells OPA where to download bundles
  of policies and data. The engine polls for new bundles while the broker runs.
- `policy.path` names a local bundle directory. The broker reads it when it starts.

The same policy gives the same answer from both places. `example:impersonation.opa.allow`

The blocks of a rule must fit its type. The broker does not start with an unknown
`authorization.type`, with a `cel` block on a rule of type `opa`, with an `opa` block on a rule
of type `cel`, with an unsupported key in the `opa` block of a rule, or with an OPA rule and no
`impersonation.opa` block. The Impersonation OPA Engine belongs to the Impersonation Rules only.
The policy for an ordinary token exchange has its own setting,
`token_exchange.authorization`, and its own policy source: the broker also does not start when
that setting has the type `opa` and names no policy source. `example:impersonation.opa.config`
The page "Configuration" describes the two engines.

An operator can configure the engine before any rule uses it. The broker then loads the
policies, reports [`200`](assert:impersonation.opa.engine-without-rule "facts.ready_status") OK on `/ready`, and the CEL rules decide as before. `example:impersonation.opa.engine-without-rule`

### What the policy receives and decides

The broker evaluates the decision that the rule names, here `data.company.impersonation.result`.
A policy of this kind permits a request only when the governance data lists the agent as
approved. The block is an illustration; the check does not compare it.

```rego
package company.impersonation

import rego.v1

default result := {"action": "deny"}

result := {"action": "allow"} if {
	input.context.client_assertion.sub == "gateway-1"
	input.context.actor_token.sub == "automation-worker"
	registration := data.governance.agents[input.context.agent.external_id]
	registration.status == "approved"
}
```

The policy input has two parts: `example:impersonation.opa.policy-input`

- The HTTP request in the layout of the OPA Envoy plugin: `input.attributes.request.http` with
  the method, path, host, scheme, and headers, and `input.parsed_path`, `input.parsed_query`, and
  `input.parsed_body`. The input has no `authorization` or `cookie` header, and `parsed_body` has
  none of the three submitted tokens.
- `input.context`, which the broker builds from the validated credentials. `client_assertion`,
  `actor_token`, and `subject_token` hold the claims of each credential with their JSON types.
  `subject_unverified` and `subject_category` say how the broker classified the subject.
  `request` holds `grant_type`, `scope`, `resource`, and `agent_id`. `agent` holds the UUID, the
  canonical ID, and the External ID of the Target Agent.

`agent` also holds the labels that the Target Agent has at the time of the request, as
`input.context.agent.labels`. It does not hold the annotations. Suppose the policy allows the
request only when the label `application` is `inventory-api`. The request passes while an
administrator has set that label on the agent. With another value or without the label the answer
is [`403`](assert:impersonation.opa.target-labels "response.status where response.status != 200 && request.path == '/oauth2/token'") Forbidden with
[`access_denied`](assert:impersonation.opa.target-labels "response.body.error where response.status != 200 && request.path == '/oauth2/token'"),
also when the three credentials, a form field, and a header all claim the label. The labels do
not appear in the issued token. `example:impersonation.opa.target-labels`

A CEL predicate reads the same claim values. A claim with another JSON type than the policy
expects, for example the string `"3"` instead of the number `3`, does not match, and the answer is
[`access_denied`](assert:impersonation.opa.policy-input "response.body.error where response.status == 403").

A header cannot stand in for a credential. Suppose the policy requires the client `gateway-2`,
and `gateway-1` sends the headers `X-Client-Assertion-Sub: gateway-2` and
`X-Forwarded-User: gateway-2`. The policy still sees `gateway-1` in `input.context`, and the answer
is [`403`](assert:impersonation.opa.headers-not-identity "response.status where request.path == '/oauth2/token'") Forbidden with [`access_denied`](assert:impersonation.opa.headers-not-identity "response.body.error where request.path == '/oauth2/token'"). `example:impersonation.opa.headers-not-identity`

The policy answers with an object. `{"action": "allow"}` permits the request. The broker then
issues the same token as for a CEL rule: the answer is [`200`](assert:impersonation.opa.allow "response.status where request.path == '/oauth2/token'") OK, `sub` is
[`alice@example.com`](assert:impersonation.opa.allow "jwt(response.body.access_token).sub where request.path == '/oauth2/token'"), and `scope` is [`read`](assert:impersonation.opa.allow "jwt(response.body.access_token).scope where request.path == '/oauth2/token'"). `example:impersonation.opa.allow`

The audit event for the request names the rule and has `authorization_engine`: `opa`. It also
names the revision that decided: `policy_label` holds the name and the revision label of the
bundle, here `impersonation=r1`, and `policy_admission_id` holds an identifier that the broker
gave the revision. `example:impersonation.opa.allow` When a CEL rule decides, the event has
`authorization_engine`: `cel` and no `policy_label`. `example:impersonation.opa.deny-falls-through`

`{"action": "deny"}` means that the rule does not match. If no later rule matches, the gateway
gets the same answer as for a CEL predicate that returns false: `example:impersonation.opa.deny`

```http example="impersonation.opa.deny"
POST /oauth2/token HTTP/1.1
Content-Type: application/x-www-form-urlencoded

grant_type=urn%3Aietf%3Aparams%3Aoauth%3Agrant-type%3Atoken-exchange
&audience=https%3A%2F%2Fbroker.example.com%2Fimpersonation%2F7c9e6679-7425-40de-944b-e07fc1f90ae7
&scope=read
&client_assertion_type=urn%3Aietf%3Aparams%3Aoauth%3Aclient-assertion-type%3Ajwt-bearer
&client_assertion=…
&actor_token_type=urn%3Aietf%3Aparams%3Aoauth%3Atoken-type%3Ajwt
&actor_token=…
&subject_token_type=urn%3Aietf%3Aparams%3Aoauth%3Atoken-type%3Ajwt
&subject_token=…

HTTP/1.1 403 Forbidden
Content-Type: application/json
Cache-Control: no-store

{
  "error": "access_denied",
  "error_description": "token exchange is not authorized"
}
```

Here the governance data lists the Inventory Assistant as `unregistered`. The answer has
[no `error_uri`](assert:impersonation.opa.deny "!('error_uri' in response.body)"), because consent cannot repair it. After a deny the broker goes on to
the next rule, as for CEL. A later CEL rule that permits the gateway then issues the token with
[`200`](assert:impersonation.opa.deny-falls-through "response.status where request.path == '/oauth2/token'") OK. `example:impersonation.opa.deny-falls-through`

An allow from the policy replaces none of the other checks:

- Alice's colleague `bob@example.com` has no UserGrant for the agent. The policy allows the
  request, and the answer is still [`400`](assert:impersonation.opa.delegation-missing "response.status where request.path == '/oauth2/token'") Bad Request with [`invalid_grant`](assert:impersonation.opa.delegation-missing "response.body.error where request.path == '/oauth2/token'") and the
  [consent link in `error_uri`](assert:impersonation.opa.delegation-missing "response.body.error_uri.endsWith('/agents/' + request.body.audience.substring(request.body.audience.lastIndexOf('/') + 1)) where request.path == '/oauth2/token'"). `example:impersonation.opa.delegation-missing`
- A credential with a bad signature, a wrong issuer, an expired lifetime, or an `aud` claim on a
  role with `audience_requirement: absent` gets no token. `example:impersonation.opa.credentials-still-checked`
- A rule that accepts `agent` issues [an Agent-Subject Token](assert:impersonation.opa.agent-subject "jwt(response.body.access_token).sub == jwt(response.body.access_token).agent_id where request.path == '/oauth2/token'") for a signed subject whose `sub` is
  the Target Agent's UUID. The token has [no `email` claim](assert:impersonation.opa.agent-subject "!('email' in jwt(response.body.access_token)) where request.path == '/oauth2/token'"), and the broker creates no UserGrant
  and no UserSession. `example:impersonation.opa.agent-subject`

### A decision that fails is not a deny

A deny is an answer. A failure is not: the policy raises an error, runs longer than the
`evaluation_timeout` of the rule, gives no decision for the request, or returns something other
than an object with `action`. The broker then stops. It does not try the next rule, even when
that rule would permit every request: `example:impersonation.opa.evaluation-failure`

```http example="impersonation.opa.evaluation-failure"
POST /oauth2/token HTTP/1.1
Content-Type: application/x-www-form-urlencoded

grant_type=urn%3Aietf%3Aparams%3Aoauth%3Agrant-type%3Atoken-exchange
&audience=https%3A%2F%2Fbroker.example.com%2Fimpersonation%2F7c9e6679-7425-40de-944b-e07fc1f90ae7
&scope=read
&client_assertion_type=urn%3Aietf%3Aparams%3Aoauth%3Aclient-assertion-type%3Ajwt-bearer
&client_assertion=…
&actor_token_type=urn%3Aietf%3Aparams%3Aoauth%3Atoken-type%3Ajwt
&actor_token=…
&subject_token_type=urn%3Aietf%3Aparams%3Aoauth%3Atoken-type%3Ajwt
&subject_token=…

HTTP/1.1 500 Internal Server Error
Content-Type: application/json
Cache-Control: no-store

{
  "error": "server_error",
  "error_description": "internal server error during token exchange"
}
```

The answer is [`500`](assert:impersonation.opa.evaluation-failure "response.status") Internal Server Error with [`server_error`](assert:impersonation.opa.evaluation-failure "response.body.error") in each of the four cases.
For this reason a policy needs a `default` decision, as in the example above. Without it, every
request that the policy does not allow gets this answer instead of a deny. When the gateway
closes the connection while the policy runs, the broker also issues no token and tries no later
rule.

### Policies change while the broker runs

With a Policy Bootstrap, the operator publishes a new bundle and the broker starts to use it
without a restart. The broker admits a bundle as a **Policy/Data Revision** only when it is
complete and usable. A request uses the revision that is active when it arrives.

The operator publishes governance data that lists the Inventory Assistant as `unregistered`.
After the broker admits that revision, the same request that got a token before gets [`403`](assert:impersonation.opa.revision-update "response.status where last") Forbidden.
The bundle server can require a bearer token that the broker reads from a file. The broker reads
the file again for each download, so the operator can replace the token without a restart. When
the file is empty, the broker keeps the active revision. `example:impersonation.opa.revision-update`

A new bundle that the broker cannot use changes nothing. When a download fails, when a bundle
does not compile, or when it does not define the decision of an OPA rule, the last admitted
revision stays active. Requests that it allows still get a token, and an agent that it does not
list still gets [`access_denied`](assert:impersonation.opa.failed-update "response.body.error where response.status == 403"). `example:impersonation.opa.failed-update`

A policy cannot call other systems while it decides. The broker does not admit a revision that
uses `http.send`, at startup or later, and the policy [makes no request](assert:impersonation.opa.no-policy-network "facts.policy_network_requests == 0"). External data reaches a
policy only through bundles. `example:impersonation.opa.no-policy-network`

### No policy, no token

The broker fails closed when it has no admitted revision. It does not start when the bootstrap
file or the local bundle directory is missing, when the bootstrap file has a key that the broker
does not support, such as `decision_logs`, or a credential that OPA would read from a file, or
when the local bundle directory has a file that is not part of a bundle.

With a Policy Bootstrap, the broker waits for the first revision for at most `startup_timeout`.
During that time `/health` answers [`200`](assert:impersonation.opa.no-admitted-revision "facts.health_status") OK and `/ready` answers [`503`](assert:impersonation.opa.no-admitted-revision "facts.ready_status") Service Unavailable. Then
the broker stops with an error that names the setting. This happens when the bundle server is
unreachable, when the bundle does not define the decision of a rule, and when a policy uses
`http.send`. The error contains no credential from the bootstrap file. `example:impersonation.opa.no-admitted-revision`

### Unsigned subjects: the policy is the only control

A rule of type `opa` can also set `verification: none` on its subject role. For a CEL
rule, the broker checks at startup that the predicate reads `subject_token`, and it puts an
unverified email in the token only when the predicate reads `subject_token.email`. The broker
makes no such check on an OPA rule. `example:impersonation.opa.no-static-binding-checks` It does not inspect the policy. The operator's policy alone
decides which subjects, emails, and agents the gateway can assert, so it must constrain
`input.context.subject_token`. A rule of type `cel+opa` has a CEL predicate and keeps these
checks, as the next section shows.

The policy in the acceptance suite allows Alice only with an email that ends in `@example.com`.
The gateway asserts her with `alice@example.com`, and the token carries the `email` claim
[`alice@example.com`](assert:impersonation.opa.unsigned-subject "jwt(response.body.access_token).email where response.status == 200 && request.path == '/oauth2/token'"). The same request with `alice@attacker.example` gets
[`403`](assert:impersonation.opa.unsigned-subject "response.status where last") Forbidden with [`access_denied`](assert:impersonation.opa.unsigned-subject "response.body.error where last"). `example:impersonation.opa.unsigned-subject`

An unsigned subject whose `sub` is the Target Agent's UUID is an agent subject on an OPA rule
that accepts `agent`. The policy allows it and the broker issues [an Agent-Subject Token](assert:impersonation.opa.unsigned-agent-subject "jwt(response.body.access_token).sub == jwt(response.body.access_token).agent_id where response.status == 200 && request.path == '/oauth2/token'"). The
broker itself still refuses the UUID of another registered agent, even though the policy would
allow it. The answer is [`403`](assert:impersonation.opa.unsigned-agent-subject "response.status where last") Forbidden with [`access_denied`](assert:impersonation.opa.unsigned-agent-subject "response.body.error where last"), the description
[`impersonation not permitted`](assert:impersonation.opa.unsigned-agent-subject "response.body.error_description where last") and [no `error_uri`](assert:impersonation.opa.unsigned-agent-subject "!('error_uri' in response.body) where last"). `example:impersonation.opa.unsigned-agent-subject`

## A rule can ask CEL first and OPA second

An operator with CEL rules in production can add an OPA policy and keep each predicate as it is.
For this case a rule sets `authorization.type` to `cel+opa` and has both blocks. The broker
evaluates the CEL predicate first. It asks the OPA policy only when the predicate returns true.
The rule matches only when both permit the request. The policy can therefore restrict a rule
further, but it cannot permit a request that the predicate refuses. Such an authorization is a
**Combined Policy**. It has two **Policy Stages**: the CEL stage and then the OPA stage.

The examples use the cast of the section about OPA policies: the Inventory Assistant,
`gateway-1`, `automation-worker`, and Alice as `alice@example.com` with a UserGrant. The
acceptance suite uses the equivalent of this configuration. The block is an illustration; the
check does not compare it.

```yaml
oauth2_authorization_server:
  mode: local
  impersonation:
    audience_prefix: https://broker.example.com/impersonation
    opa:
      policy:
        config_file: /etc/broker/opa/bootstrap.yaml
    rules:
      - name: governed-inventory
        # roles and trusted_issuers as in the first example
        authorization:
          type: cel+opa
          cel:
            expression: client_assertion.sub == "gateway-1" && actor_token.sub == "automation-worker"
          opa:
            package: company.impersonation
            decision: result
      - name: permissive
        # roles and trusted_issuers as in the first example
        authorization:
          type: cel
          cel:
            expression: "true"
```

A `cel+opa` rule uses the Impersonation OPA Engine, as an OPA rule does. The second rule,
`permissive`, is present only in the examples that show how the broker goes on to the next rule.

### Both stages permit

The predicate is true for the gateway and the actor, and the governance data lists the Inventory
Assistant as `approved`. The broker issues the same token as for a rule of another type: `example:impersonation.cel-opa.both-allow`

```http example="impersonation.cel-opa.both-allow"
POST /oauth2/token HTTP/1.1
Content-Type: application/x-www-form-urlencoded

grant_type=urn%3Aietf%3Aparams%3Aoauth%3Agrant-type%3Atoken-exchange
&audience=https%3A%2F%2Fbroker.example.com%2Fimpersonation%2F7c9e6679-7425-40de-944b-e07fc1f90ae7
&scope=read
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
  "issued_token_type": "urn:ietf:params:oauth:token-type:access_token",
  "scope": "read"
}
```

In the token, `sub` is [`alice@example.com`](assert:impersonation.cel-opa.both-allow "jwt(response.body.access_token).sub") and `scope` is [`read`](assert:impersonation.cel-opa.both-allow "jwt(response.body.access_token).scope"). The broker asked the policy
[`1`](assert:impersonation.cel-opa.both-allow "facts.rule_opa_decisions") time for this rule, and the audit event names the rule
[`governed-inventory`](assert:impersonation.cel-opa.both-allow "facts.audit_rule").

### A stage that refuses sends the request to the next rule

A predicate that returns false and a policy that answers `{"action": "deny"}` have the same
result: the rule does not match, and the broker goes on to the next rule.

- The predicate of `governed-inventory` requires the actor `other-worker`, and the gateway sends
  `automation-worker`. The broker asks the policy [`0`](assert:impersonation.cel-opa.cel-false "facts.opa_decisions") times. The rule `permissive` then
  issues the token, and the audit event names the rule [`permissive`](assert:impersonation.cel-opa.cel-false "facts.audit_rule"). `example:impersonation.cel-opa.cel-false`
- The predicate is true, and the governance data lists the Inventory Assistant as `unregistered`.
  The broker asks the policy [`1`](assert:impersonation.cel-opa.opa-deny "facts.rule_opa_decisions") time, and the policy denies. The rule [`permissive`](assert:impersonation.cel-opa.opa-deny "facts.audit_rule") then
  issues the token. `example:impersonation.cel-opa.opa-deny`

Without the rule `permissive`, no rule is left after the deny. The gateway gets the answer of a
request that no rule permits, with [no `error_uri`](assert:impersonation.cel-opa.opa-deny "!('error_uri' in response.body) where last"): `example:impersonation.cel-opa.opa-deny`

```http example="impersonation.cel-opa.opa-deny"
POST /oauth2/token HTTP/1.1
Content-Type: application/x-www-form-urlencoded

grant_type=urn%3Aietf%3Aparams%3Aoauth%3Agrant-type%3Atoken-exchange
&audience=https%3A%2F%2Fbroker.example.com%2Fimpersonation%2F7c9e6679-7425-40de-944b-e07fc1f90ae7
&scope=read
&client_assertion_type=urn%3Aietf%3Aparams%3Aoauth%3Aclient-assertion-type%3Ajwt-bearer
&client_assertion=…
&actor_token_type=urn%3Aietf%3Aparams%3Aoauth%3Atoken-type%3Ajwt
&actor_token=…
&subject_token_type=urn%3Aietf%3Aparams%3Aoauth%3Atoken-type%3Ajwt
&subject_token=…

HTTP/1.1 403 Forbidden
Content-Type: application/json
Cache-Control: no-store

{
  "error": "access_denied",
  "error_description": "token exchange is not authorized"
}
```

### A stage that fails stops the request

A stage that cannot decide is not a refusal. The broker stops and does not try the rule
`permissive`, which would permit every request.

- The CEL predicate fails: it reads a claim that the client assertion does not have, or it runs
  longer than its `evaluation_timeout`. The answer is
  [`500`](assert:impersonation.cel-opa.cel-fault "response.status where request.path == '/oauth2/token' && 'audience' in request.body") Internal Server Error with
  [`server_error`](assert:impersonation.cel-opa.cel-fault "response.body.error where request.path == '/oauth2/token' && 'audience' in request.body"). The broker does not ask the policy. The audit event names the
  rule `governed-inventory` and has `authorization_engine`: `cel` and no `policy_label`. `example:impersonation.cel-opa.cel-fault`
- The predicate is true and the OPA decision fails: the policy gives no decision for the request,
  returns an `action` that the broker does not know, raises an error, or runs longer than its
  `evaluation_timeout`. The answer is
  [`500`](assert:impersonation.cel-opa.opa-fault "response.status where request.path == '/oauth2/token' && 'audience' in request.body") Internal Server Error with
  [`server_error`](assert:impersonation.cel-opa.opa-fault "response.body.error where request.path == '/oauth2/token' && 'audience' in request.body") in each of the four cases. The true result of the predicate does not
  replace the missing decision. `example:impersonation.cel-opa.opa-fault`

### The audit event names the stage that decided

`authorization_engine` in the audit event is the last engine that the broker evaluated for the
rule that the event names: `opa` when the request reached the OPA policy, and `cel` when the
predicate ended the evaluation. Only an event with `opa` names a revision. In this example the
predicate of `governed-inventory` requires only the client `gateway-1`, and the policy requires
also the actor `automation-worker`: `example:impersonation.cel-opa.audit-engine`

| Request | `outcome` | `authorization_engine` | `policy_label` |
|---|---|---|---|
| Both stages permit | [`success`](assert:impersonation.cel-opa.audit-engine "facts.impersonation_passed_both.outcome") | [`opa`](assert:impersonation.cel-opa.audit-engine "facts.impersonation_passed_both.authorization_engine") | [`impersonation=r1`](assert:impersonation.cel-opa.audit-engine "facts.impersonation_passed_both.policy_label") |
| The actor is `other-worker`: the policy denies | [`access_denied`](assert:impersonation.cel-opa.audit-engine "facts.impersonation_stopped_by_opa.outcome") | [`opa`](assert:impersonation.cel-opa.audit-engine "facts.impersonation_stopped_by_opa.authorization_engine") | [`impersonation=r1`](assert:impersonation.cel-opa.audit-engine "facts.impersonation_stopped_by_opa.policy_label") |
| The client is `gateway-2`: the predicate is false | [`access_denied`](assert:impersonation.cel-opa.audit-engine "facts.impersonation_stopped_by_cel.outcome") | [`cel`](assert:impersonation.cel-opa.audit-engine "facts.impersonation_stopped_by_cel.authorization_engine") | [absent](assert:impersonation.cel-opa.audit-engine "!('policy_label' in facts.impersonation_stopped_by_cel) && !('policy_admission_id' in facts.impersonation_stopped_by_cel)") |

A request can try several rules and match none. The broker writes one audit event for it, and
the event describes one rule. Suppose `governed-inventory` is followed by a second `cel+opa`
rule, `second`, whose predicate requires `gateway-2`. The gateway `gateway-2` sends a request
that the policy denies. The predicate of the first rule is false, and the policy denies on the
second rule after [`1`](assert:impersonation.cel-opa.audit-engine "facts.impersonation_second_rule_opa_decisions") decision. The audit event names the first rule,
[`governed-inventory`](assert:impersonation.cel-opa.audit-engine "facts.impersonation_no_rule_matched.rule"), with the engine of that rule,
[`cel`](assert:impersonation.cel-opa.audit-engine "facts.impersonation_no_rule_matched.authorization_engine"), and [no `policy_label`](assert:impersonation.cel-opa.audit-engine "!('policy_label' in facts.impersonation_no_rule_matched)"). `example:impersonation.cel-opa.audit-engine`

### The predicate keeps the checks of a CEL rule

A `cel+opa` rule has a CEL predicate, so the broker applies each check that it applies to a CEL
rule. The OPA policy cannot satisfy them.

- A rule with `verification: none` on its subject role, or with `audience_requirement: absent`
  on a role, needs a predicate that references the credential of that role. Otherwise the broker
  does not start, and the error names the rule. A policy that reads every credential does not
  change this. `example:impersonation.cel-opa.binding-checks`
- The broker puts an unverified email in the token only when the predicate reads
  `subject_token.email`. With a predicate that reads only `subject_token.sub`, the token for an
  unsigned subject has [no `email` claim](assert:impersonation.cel-opa.unbound-email "!('email' in jwt(response.body.access_token))"), although the policy reads the email and allows the request. With a
  predicate that reads `subject_token.email`, the token carries
  [`alice@example.com`](assert:impersonation.cel-opa.unbound-email "jwt(response.body.access_token).email"). `example:impersonation.cel-opa.unbound-email`

An operator who changes a rule from `opa` to `cel+opa` therefore gets these startup checks for
the new predicate.

### Rules of the three types in one list

One rule list can hold `cel`, `cel+opa`, and `opa` rules. The acceptance suite configures one
rule of each type, in this order, and sends one request for each rule. Each request gets a token
from its own rule. The request on the `cel` rule causes no OPA decision and its audit event
names no revision. The audit events of the `cel+opa` rule and of the `opa` rule name the same
`policy_admission_id`: both rules use the one Impersonation OPA Engine, which admitted one
revision. `example:impersonation.cel-opa.mixed-rules`

### An incomplete `cel+opa` rule stops the broker at startup

The broker does not start with a `cel+opa` rule whose `authorization.cel.expression` is absent,
empty, or only white space. It supplies no default predicate. It also does not start with a
`cel+opa` rule and no `impersonation.opa` block. `example:impersonation.cel-opa.config-incomplete`
The type is exact. The values `opa+cel`, `CEL+OPA`, `cel + opa`, and `cel,opa` stop the broker
with an error that names `authorization.type` of the rule and lists `cel`, `opa`, and `cel+opa`. `example:impersonation.cel-opa.config-type`
The page "Configuration" shows the same checks for the policy of an ordinary token exchange.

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
- For OPA rules: a broker that starts with an unsigned subject role and a policy that does not
  read `subject_token`. A unit test proves that the broker makes no such check, but no scenario
  starts a broker this way.
- For OPA rules: a local bundle directory that changes after the broker started, the default
  values and the limits of `startup_timeout` and `evaluation_timeout`, and several broker
  instances that admit a new revision at different times.
- For OPA rules: the answer to a gateway that closes the connection while the policy runs. The
  scenario checks a trace span and the audit events, not an HTTP answer.
- For `cel+opa` rules: an agent subject, signed or unsigned, and the check that the predicate
  binds `subject_token.sub` for an unsigned agent subject. The scenarios use a user as subject.
- For `cel+opa` rules: a request that arrives while the engine has no admitted revision, a
  policy revision that changes between two requests, and the default values and limits of the
  two `evaluation_timeout` settings of one rule.

## Sources

The behavior on this page was decided in `specs/037-oauth2-user-impersonation/spec.md`,
`specs/054-agent-subject-impersonation/spec.md`,
`adrs/031-unverified-subject-unsigned-jwt.md`,
`adrs/032-impersonation-requires-user-delegation.md`,
`adrs/034-audience-absent-impersonation-credentials.md`,
`adrs/045-agent-subject-impersonation.md`,
`adrs/20261120-145501-human-impersonation-consent-status.md`,
`specs/20261120-153502-opa-impersonation-authorization/spec.md`,
`adrs/20261121-061324-opa-impersonation-authorization.md`,
`specs/20261218-123735-agent-token-exchange/spec.md`,
`adrs/20261218-132438-agent-subject-token-exchange.md`,
`specs/20261223-080512-cel-opa-policy-type/spec.md`, and
`adrs/20261223-081718-cel-opa-policy-type.md`. The contract is `api/enduser/openapi.yaml`. An example
configuration is `examples/config/impersonation-agent-subject.yaml`.
`examples/config/impersonation-opa.yaml` shows a rule with an OPA decision, and
`examples/config/impersonation-cel-opa.yaml` shows a `cel+opa` rule. The scenarios are in
`tests/e2e/impersonation_test.go`, `tests/e2e/agent_subject_impersonation_test.go`,
`tests/e2e/agent_subject_exchange_isolation_test.go`,
`tests/e2e/opa_impersonation_authorization_test.go`, and `tests/e2e/cel_opa_policy_test.go`. Unit tests
in `internal/config/`, `internal/domain/impersonation/`, and `internal/adapters/http/enduser/`
prove the remaining configuration and audit claims.

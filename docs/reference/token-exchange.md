---
title: "Token exchange"
description: Field-level reference for RFC 8693 `POST /oauth2/token` grants. This page covers third-party token exchange and local user impersonation requests, responses, errors, and audit events.
---

# Token exchange

This page describes the broker RFC 8693 token-exchange flows. The token endpoint supports
third-party token exchange and local user impersonation. They share a grant type but use
different requests, token issuance, and authorization.

:::note
For the concept and the request flow, read [Token exchange](/docs/concepts/token-exchange).
To deploy transparent exchange at an Envoy-based gateway, see the
[token-exchange gateway guide](/docs/guides/token-exchange-gateway). The complete generated
contract for this endpoint lives in the [end-user API reference](/api/enduser).
:::

The broker supports two RFC 8693 flows:

- **Third-party token exchange** returns a stored provider credential. The broker resolves a
  `resource` and validates the user delegation.
- **User impersonation** is available only in local mode. A privileged client provides
  assertion, actor, and subject credentials for the `audience` target agent. The broker
  issues a local access token. `sub` contains the subject. `act.iss` and `act.sub` contain
  the validated actor issuer and identity.

The following sections describe the request and response contracts.

## Overview

- **Endpoint:** `POST /oauth2/token` (end-user server, port 8000).
- **Grant type:** `urn:ietf:params:oauth:grant-type:token-exchange`.
- **Content type:** `application/x-www-form-urlencoded`.

The token endpoint uses `grant_type` to identify an RFC 8693 request. It processes the
request under RFC 8693. The same endpoint also supports `authorization_code` and
`client_credentials`. See [API overview](/docs/reference/api) and
[OAuth2 server modes](/docs/concepts/oauth2-server-modes).

Requests require exactly one `Content-Type` field. Per RFC 6749 Section 3.2, a parameter sent
without a value is treated as omitted. A singleton form parameter with more than one non-empty
value returns `400 invalid_request`. The singleton parameters are `grant_type`, `client_id`,
`client_secret`, `code`, `redirect_uri`, `refresh_token`, `code_verifier`, `scope`,
`subject_token`, `subject_token_type`, `client_assertion`, `client_assertion_type`,
`actor_token`, `actor_token_type`, and `requested_token_type`.

The `resource` and `audience` parameters are repeatable under RFC 8693 Section 2.1. Repeated
`resource` values that normalize to the same URI are accepted. Because the broker returns one
service token, distinct `resource` values return `400 invalid_target` per RFC 8693 Section
2.2.2.

## Incremental authorization and proxy refresh

End-User API 2.1.0 adds [virtual service scopes](../guides/incremental-authorization.md).
Local refresh narrows only the new access token; the refresh token keeps its original scope.
Before rotation it checks the virtual scopes the request names. Proxy refresh instead validates broker-prefixed scope syntax, current service existence
and agent eligibility before forwarding. Malformed, unknown or ineligible scopes return
`400 invalid_scope` with `requested service scope is not permitted`; agent/service/permission-set
lookup failure returns `500 server_error`. Both make no upstream call, leaving its refresh token
unconsumed. Valid virtual scopes are stripped and an empty scope omitted. Ordinary-only requests
add no lookup. No provider-usability or grant-coverage check runs, and upstream success/error bodies
and refresh rotation remain unchanged. A later service exchange still enforces usability.

## Key concepts

### Tokens

**Subject token** (`subject_token`) — A JWT that carries the user principal and agent
identifier. CEL expressions select these values. The default user claim is `sub`. The
default agent claim is `azp`. The privileged client presents the token for exchange.

**Client assertion** (`client_assertion`) — A JWT that identifies the privileged client,
such as a gateway or reverse proxy. The broker validates it with the upstream OAuth2 server
JWKS. Its `sub` identifies the gateway in audit data.

**Third-party token** — The OAuth2 access token held in the broker token vault for a target
service, such as GitHub or Google. A successful exchange returns this token.

### Resource parameter

`resource` identifies the service token to return. The broker compares it to
service `protected_resources`. The broker removes a trailing slash before comparison. A
resource URI can belong to only one service.

```mermaid
flowchart LR
    A["resource=https://api.github.com"] --> B["Broker matches protected_resources"]
    B --> C["Service found: GitHub"]
    C --> D["Return that service's stored token"]
```

Configure `protected_resources` for a service through the [admin API](/api/admin). See
[Manage agents and services](/docs/guides/manage-agents-and-services). The resource must be
a valid HTTP or HTTPS URI. The broker stores it without a trailing slash. A duplicate URI
in another service returns `409 conflict`.

### User grant

Before it returns a token, the broker validates the user grant. The subject token identifies
the user and agent. The grant must permit the agent to use the target service. Without an
active, unexpired grant, the broker denies token exchange. This enforces consent at request
time.

## OPA third-party caller policy

Select `token_exchange.authorization.type: opa` to authorize third-party token exchange,
AuthZEN evaluation and approval create/sync with a dedicated OPA engine. CEL remains the
default, and `cel+opa` combines both ([below](#cel-and-opa-together)). This engine is independent
of impersonation and standalone ExtProc; it never falls back to CEL authorization. Signature, issuer, audience and lifetime validation, the human-subject
boundary, CEL identity/extraction expressions, user delegation, coverage and provider-session
checks remain mandatory. An OPA allow cannot bypass any of them.

See [configuration sources, defaults and bounds](../configuration.md#token-exchange-caller-authorization)
and the [configuration/bundle example](../../examples/config/token-exchange-opa.yaml).

### Closed policy input

For exchange and evaluation, these are the complete top-level members:

| Member | Meaning |
| --- | --- |
| `type` | `token_exchange`. |
| `operation` | Broker-set `exchange` for `POST /oauth2/token`, `evaluation` for `POST /access/v1/evaluation`; never taken from caller data. |
| `version` | `{"ext_authz":"v3","encoding":"protojson"}`. |
| `attributes.request.http` | Actual `method`, `path`, `protocol`, sanitized `headers`; `host` and `scheme` come from `server.enduser.public_url`. |
| `parsed_path` | Percent-decoded path segments. |
| `parsed_query` | Query values as string arrays; malformed queries fail with `invalid_request` before policy. |
| `parsed_body` | Form values as sorted string arrays, with credential fields excluded; `null` for non-form bodies, including AuthZEN JSON. No raw body is included. |
| `truncated_body` | Always `false`. |
| `context` | Exactly the members below, with the stated conditional presence. |

Headers are lower-cased and repeated values joined with `", "`. `authorization`,
`proxy-authorization`, `cookie` and pseudo-headers are removed. Form fields `client_assertion`,
`subject_token`, `actor_token`, `client_secret`, `refresh_token`, `code` and `code_verifier`
are removed. Validated claim maps remain available, but raw credentials do not. Do not send
secrets through other request fields or put them in labels.

| Context member | Presence and shape |
| --- | --- |
| `client_assertion` | Always: validated assertion claim map, with existing CEL-equivalent types and missing-claim semantics. |
| `subject_token` | Always: validated subject claim map, with the same type semantics. |
| `subject_category` | Always: `human`, or `agent` when the agent-subject detector matches; see [agent-subject token exchange](../api/enduser-api.md#agent-subject-token-exchange). |
| `request` | Always: `{resource, grant_type, scope, principal, agent_id}`; resource is the raw caller value, identity is extracted, and evaluation scope is `""`. |
| `service` | Always: `{id, canonical_id?, resource_uri, labels}` from the resource-resolved Service; URI is normalized, empty labels are `{}`. |
| `agent` | Only if loaded: `{id, canonical_id?, external_id?, labels}` from the resolved Agent; external ID is literal and empty labels are `{}`. |
| `principal` | Delegation resolved, human subject only: string equal to the permit's `subject.id`. An agent subject has no principal. |
| `resource` | Delegation resolved: `{service_id, canonical_id?, resource_uri, scopes[]}`. |
| `grant` | Delegation resolved: `{id, version?, updated_at, valid_until?}`; times are RFC 3339 UTC. `version` is the agent grant version, present for an agent subject only. |
| `permission_sets` | Delegation resolved: `[{id, canonical_id?, services:[{id, canonical_id?, scopes[]}]}]`. |
| `granted_capabilities` | Delegation resolved: `[{id, canonical_id}]`, de-duplicated and sorted by canonical ID. |

The delegation members (`principal` for a human subject, `resource`, `grant`, `permission_sets`,
`granted_capabilities`) appear **together or not at all**, only after Agent lookup, the optional
AuthZEN Agent anchor match, unexpired grant, coverage and canonical service IDs resolve. For an
agent subject, the agent's own grant, its account link and the account ceiling must also pass.
A partially loaded grant never produces a partial delegation context. Optional unset members
are omitted, not `null` or empty strings; scope and capability lists remain arrays, even empty.
No annotations, Capability Group/Capability Object Metadata, `service_account`, `actor_token`,
`subject_unverified`, availability flags or compatibility permission-set maps are added.
The wire permit does not gain labels, claims, external ID or the policy's request/service members.

**Target authority:** Match `context.service.id` and its normalized `resource_uri`, including
when delegation is absent. When present, `context.resource.service_id` and `resource_uri` match
the Service; `context.resource.scopes` is the authoritative effective scope ceiling.
`context.request.resource` and query/form resource spellings are informational, not authoritative
target identifiers. Caller headers and bundled governance data cannot replace broker-resolved
identity or labels.

This synthetic exchange input has abbreviated validated claims; real input retains all validated
claims. The example assumes claim extraction has resolved the Agent UUID:

```json
{
  "type": "token_exchange",
  "operation": "exchange",
  "version": {"ext_authz": "v3", "encoding": "protojson"},
  "attributes": {"request": {"http": {
    "method": "POST", "path": "/oauth2/token", "protocol": "HTTP/1.1",
    "host": "broker.example.com", "scheme": "https",
    "headers": {"content-type": "application/x-www-form-urlencoded"}
  }}},
  "parsed_path": ["oauth2", "token"],
  "parsed_query": {},
  "parsed_body": {
    "grant_type": ["urn:ietf:params:oauth:grant-type:token-exchange"],
    "resource": ["https://mcp.platform.example.com"],
    "subject_token_type": ["urn:ietf:params:oauth:token-type:access_token"],
    "client_assertion_type": ["urn:ietf:params:oauth:client-assertion-type:jwt-bearer"]
  },
  "truncated_body": false,
  "context": {
    "client_assertion": {"sub": "system:serviceaccount:gateway:agentgateway"},
    "subject_token": {"sub": "alice@example.com", "azp": "550e8400-e29b-41d4-a716-446655440000"},
    "subject_category": "human",
    "request": {
      "resource": "https://mcp.platform.example.com",
      "grant_type": "urn:ietf:params:oauth:grant-type:token-exchange",
      "scope": "", "principal": "alice@example.com",
      "agent_id": "550e8400-e29b-41d4-a716-446655440000"
    },
    "service": {
      "id": "880e8400-e29b-41d4-a716-446655440010", "canonical_id": "company-platform",
      "resource_uri": "https://mcp.platform.example.com", "labels": {"environment": "production"}
    },
    "agent": {
      "id": "550e8400-e29b-41d4-a716-446655440000", "canonical_id": "inventory-assistant",
      "external_id": "inventory-agent", "labels": {"application": "inventory-assistant"}
    },
    "principal": "alice@example.com",
    "resource": {
      "service_id": "880e8400-e29b-41d4-a716-446655440010", "canonical_id": "company-platform",
      "resource_uri": "https://mcp.platform.example.com", "scopes": ["platform.read"]
    },
    "grant": {
      "id": "990e8400-e29b-41d4-a716-446655440020",
      "updated_at": "2026-12-01T09:00:00Z", "valid_until": "2027-03-01T00:00:00Z"
    },
    "permission_sets": [{
      "id": "770e8400-e29b-41d4-a716-446655440001", "canonical_id": "platform-reader",
      "services": [{"id": "880e8400-e29b-41d4-a716-446655440010", "canonical_id": "company-platform", "scopes": ["platform.read"]}]
    }],
    "granted_capabilities": [{"id": "9a7e0000-0000-4000-8000-000000000001", "canonical_id": "platform-read"}]
  }
}
```

### Default-deny governance policy

This policy matches the [runnable local example](../../examples/config/opa/token-exchange/local/governance.rego).
Governance data is bundled, for example
`{"cmdb":{"applications":{"inventory-assistant":{"status":"approved"}}}}`;
`data.cmdb` is not a live CMDB connection. The production branch requires the Agent's application
label to select an approved record. A missing environment label denies (Rego's missing value
is undefined, not a non-production value). The non-production branch accepts any present value
other than `production`; use an explicit environment allowlist if that is too broad for your policy.

```rego
package aib.broker.token_exchange

import rego.v1

default result := {"action": "deny"}

trusted_gateway if input.context.client_assertion.sub == "system:serviceaccount:gateway:agentgateway"

result := {"action": "allow"} if {
    input.type == "tool_approval"
    trusted_gateway
}

result := {"action": "allow"} if {
    input.type == "token_exchange"
    trusted_gateway
    input.context.service.labels.environment != "production"
}

result := {"action": "allow"} if {
    input.type == "token_exchange"
    trusted_gateway
    input.context.service.labels.environment == "production"
    app := data.cmdb.applications[input.context.agent.labels.application]
    app.status == "approved"
}
```

**Approval branch:** Create and sync use `type: tool_approval`, with top-level `operation` `create` or `sync`.
Their `context` contains exactly `client_assertion`, `subject_token` and `request`.
Create has validated human subject claims; sync has `subject_token: {}`. The request map has
`grant_type: approval_create` or `approval_sync`, empty `resource`/`scope`, and extracted
`principal`/`agent_id` where known. For sync, `request.principal` is the caller's query filter,
not an authenticated user. There is no Service, Agent or delegation lookup.
The real approval envelope is retained, except `x-client-assertion` is also removed
case-insensitively; neither credential header nor the JSON body reaches policy.
Deny returns the existing `401 unauthorized` / `client assertion not authorized`; invalid or
failed policy evaluation returns `503 service_unavailable`. A token-exchange-only default-deny
policy therefore denies approval create/sync. Approval consume is subject-token-only human
authentication, with no assertion or caller-policy evaluation; ownership and existing 401/403/503
outcomes are unchanged. See [approval examples](../api/approval-endpoints.md#authentication).

### Decisions and held errors

Only exactly one object with string `action: allow` or `action: deny` is valid. Other object
members are ignored, never returned or exported. Undefined, multiple results, non-object,
missing/non-string action or another action (including `approval_required`) is an invalid
decision, not a denial or approval request. Strict built-in errors, evaluation errors, deadline
expiry and cancellation are evaluation failures. A disconnected caller has no response guarantee.

Credentials and identity are checked first, then the resource resolves to a Service. An
unregistered resource returns `400 invalid_target` before policy; a resource-repository failure
returns 500. Registration is intentionally visible to credential-validated callers, unlike held
grant state. The broker then attempts Agent/anchor/grant/coverage/canonical-ID resolution,
holds the first failure unchanged, skips subsequent resolution steps, and evaluates policy once.

| Policy result | Token exchange | AuthZEN evaluation |
| --- | --- | --- |
| Deny, with or without held failure | `403 access_denied`, `privileged client authorization failed`, no `error_uri`; an agent subject's body adds `"subject_category":"agent"`, as for every agent-subject denial. Diagnostic `client_authorization/client_policy_denied`. | `200 {"decision":false,"context":{"subject_category":"human","reason_admin":{"code":"client_policy_denied"}}}` (or `agent`), `Cache-Control: no-store`; no consent URL or grant details. |
| Invalid decision, with or without held failure | `500 server_error`; diagnostic `client_authorization/opa_decision_invalid`. | `503` error response, `Cache-Control: no-store`, not a decision. |
| Evaluation failure, timeout or cancellation | `500 server_error`; diagnostic `client_authorization/opa_evaluation_failed`. | Same 503 error response, not a decision. |
| Allow with held failure | Original error unchanged, including any existing recovery URI (for example missing grant). | Original consent denial or 400/500 failure classification. |
| Allow with resolved delegation | Continue session lookup, refresh and scope checks; no automatic issuance. | Existing credential-free permit with the same Grant Context. |

Deny/fault hides post-Service failures regardless of whether a grant exists; this is response-content
non-disclosure, not a constant-time guarantee. No provider credentials are accessed before allow.
With type `cel`, CEL runs before resource resolution. See [end-user response examples](../api/enduser-api.md#third-party-caller-policy-end-user-api-330).

### CEL and OPA together

With `token_exchange.authorization.type: cel+opa`, the CEL expression runs first, before resource
resolution. The OPA decision runs only if CEL allows, after resolution. Both must allow. Each stage
keeps the responses of its engine:

| Result | Token exchange | AuthZEN evaluation | Approval create and sync |
| --- | --- | --- | --- |
| CEL rejects | `403 access_denied`, `token exchange is not authorized`; for an agent subject, `privileged client authorization denied by CEL policy` with `"subject_category":"agent"` | `403 forbidden` | `401 unauthorized` |
| CEL error or timeout | `500 server_error` | `500 server_error` | `503 service_unavailable` |
| CEL allows, query string cannot be decoded | `400 invalid_request` | `400 invalid_request` | `400 invalid_request` |
| CEL allows, resource not registered | `400 invalid_target` | `400 invalid_request` | — |
| OPA denies | `403 access_denied`, `privileged client authorization failed`, no `error_uri` | `200` with `"decision": false` and `client_policy_denied` | `401 unauthorized` |
| OPA has no valid decision, fails or times out | `500 server_error` | `503 server_error` | `503 service_unavailable` |
| Both allow | Continues; a held failure is returned unchanged | Permit, or the held failure | Continues |

A caller that CEL rejects does not learn whether a resource is registered. The OPA input is the
same as with type `opa`: it contains neither the CEL result nor the policy type. The OPA policy can
only remove access that CEL allows.

To build the OPA input, the broker reads the canonical IDs of the granted services, as with type
`opa`. If this read fails, the exchange fails, also with an OPA policy that always allows.

### Policy audit attributes

The audit records of token exchange and AuthZEN evaluation state which policy engine decided. For
approval create and sync, only the records of a caller-policy denial or failure do:

| Attribute | Value |
| --- | --- |
| `authorization_engine` | The engine evaluated last: `cel` or `opa`. With `cel+opa`, `opa` means that CEL allowed and the OPA stage was reached. |
| `policy_label`, `policy_admission_id` | The policy revision that the OPA stage used. With `authorization_engine: cel` they are absent. If OPA was reached without an admitted revision, they are empty or absent. |

The records contain no expression, claims or policy content.

### Exchange/evaluation authority and parity

Use `context` for equivalent decisions across exchange and evaluation: equivalent extracted
identities, resource, empty requested scope, unchanged broker state and the same policy/data
revision yield the same context. This is not a cross-request atomic snapshot guarantee.
The envelope always describes the **actual** endpoint: evaluation has JSON content type,
`parsed_path: ["access","v1","evaluation"]` and `parsed_body: null`; exchange has a form body
and `parsed_path: ["oauth2","token"]`. Headers and query/form values can also differ.
For deliberate operation-specific policy use the broker-set `operation`, not inferred paths.

Each decision authorizes only its operation: evaluation permits delegation; exchange permits
issuance. Neither allow overrides the other's denial or fault:

- **Exchange allows; evaluation denies:** the token response is not a delegation permit;
  enabled ExtProc must not forward without a valid permit.
- **Evaluation allows; exchange denies:** the permit does not authorize token issuance or
  override the exchange denial/fault; ExtProc must not forward.

One bounded exception applies to faults, not denials. An exchange fault is `500 server_error`,
which ExtProc cannot tell apart from a broker outage. With an unexpired permit, ExtProc may then
serve its cached token for the same request identity, issued by an earlier allowed exchange, until
the stale window of that cached result ends (the token lifetime plus a short cooldown, capped by
the exchange cache's maximum TTL). This is the existing stale fallback, unchanged by OPA. An
explicit deny is `403 access_denied`, which is authoritative: ExtProc removes the cached token, so
a later fault cannot fall back to it. Only a request that was already waiting on an earlier failed
exchange can still forward the token that exchange captured, until its fallback deadline.

ExtProc still requires an unexpired permit, successful identity-compatible exchange and all
remaining local policy/approval controls. An allow at either broker endpoint is not a promise
that the other endpoint or the gateway will allow.

### Label trust, revisions and freshness

Agent/Service labels come only from the current request's broker object lookups. Admin writers
of those objects are authorization-policy authorities when policies use labels. Labels must not
contain secrets; annotations are excluded, and labels do not automatically become token claims.
A write completed before its object lookup is visible; a later racing write may affect only a
later request. One admitted immutable policy/data revision is pinned per decision, with no mixed
policy/data inside it. There is no atomic snapshot across separate object lookups and policy
admission, nor a wall-clock freshness bound on in-flight requests.

Managed governance updates follow bundle polling and admission; no request-time CMDB fetch or
policy-time networking is allowed. The [restricted bootstrap and built-ins](#opa-impersonation-policies)
apply here too: decision logs are disabled, `http.send` and other prohibited nondeterministic
built-ins are rejected; the existing `time.now_ns` and `io.jwt.decode_verify` exceptions remain.
Candidates must contain all configured bundles and the exact configured decision rule.
Rejected replacements or failed downloads retain the last admitted revision **without a new
maximum-age cutoff**, so it can become stale. Local bundles are admitted once at startup;
policy/data changes require restart. The two broker engines update independently.

Existing ExtProc permits may be reused until their **original expiry**, at most 60 seconds
(and bounded by grant expiry and ExtProc's configured staleness), even after a newly denying
revision or label write. Updates neither extend that expiry nor add a revision/label cache key
or change identity-compatible result binding. Policy/data and label changes do **not**
automatically revoke issued tokens, including provider credentials already delivered.

### Coordinated ExtProc compatibility

Use an ExtProc version that recognizes the End-User API 3.3.0 caller-policy-denial variant when
enabling this broker OPA policy with grant context. Older consumers may treat its no-consent
denial as an invalid response/503 rather than the intended terminal 403; it is not consent recovery.
On both header-only and body-bearing paths, updated ExtProc recognizes exactly
`client_policy_denied` with a `subject_category` and without `reason_user` and returns `403 access_denied`, description
`privileged client authorization failed`, `Cache-Control: no-store`, no `error_uri` and no
`WWW-Authenticate`. It takes precedence over concurrent resolution/exchange errors, adds no
consent link, caches no denial, and performs no local OPA, approval lookup/consume, upstream
forwarding or stale fallback after denial. Agent denials keep their own handling; any other denial
without consent recovery remains `invalid_response`/503. Disabled mode and ordinary consent-denial
behavior are unchanged.
See [AuthZEN consumer examples](../api/authzen-evaluation.md#terminal-caller-policy-denial).

## Third-party token exchange request

`POST /oauth2/token` with `Content-Type: application/x-www-form-urlencoded`. This section
applies only when the request does not activate user impersonation.

### Required parameters

| Parameter | Value | Description |
|---|---|---|
| `grant_type` | `urn:ietf:params:oauth:grant-type:token-exchange` | Selects RFC 8693 token exchange. |
| `subject_token` | JWT string | The user's token (contains user principal + agent identifier). |
| `subject_token_type` | `urn:ietf:params:oauth:token-type:access_token` | The only accepted subject-token type. |
| `client_assertion` | JWT string | The gateway's authentication token, validated against upstream JWKS. |
| `client_assertion_type` | `urn:ietf:params:oauth:client-assertion-type:jwt-bearer` | The client authentication method. |
| `resource` | URI string | Target service resource URI (for example `https://api.github.com`). |

Both type identifiers must match exactly. Missing identifiers, empty values, case changes,
and surrounding whitespace return `400 invalid_request`. The broker does not supply defaults.

### Optional parameters

| Parameter | Value | Description |
|---|---|---|
| `scope` | Space-delimited scopes | Requested scopes. |
| `audience` | String | Intended audience for the issued token. |

### Request example

```bash
curl -X POST http://localhost:8000/oauth2/token \
  -H "Content-Type: application/x-www-form-urlencoded" \
  -d "grant_type=urn:ietf:params:oauth:grant-type:token-exchange" \
  -d "subject_token=eyJhbGciOiJSUzI1NiIsInR5cCI6IkpXVCJ9..." \
  -d "subject_token_type=urn:ietf:params:oauth:token-type:access_token" \
  -d "client_assertion=eyJhbGciOiJSUzI1NiIsInR5cCI6IkpXVCJ9..." \
  -d "client_assertion_type=urn:ietf:params:oauth:client-assertion-type:jwt-bearer" \
  -d "resource=https://api.github.com"
```

## Third-party token exchange response

A successful third-party exchange returns `200 OK` with `Content-Type: application/json`.

```json
{
  "access_token": "ghu_xxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxx",
  "token_type": "Bearer",
  "issued_token_type": "urn:ietf:params:oauth:token-type:access_token",
  "expires_in": 3600,
  "scope": "read:user repo"
}
```

### Response fields

| Field | Presence | Description |
|---|---|---|
| `access_token` | Always | The third-party OAuth2 access token from the token vault. |
| `token_type` | Always | Token type, passed through from the stored token (typically `Bearer`). |
| `issued_token_type` | Always | `urn:ietf:params:oauth:token-type:access_token`. |
| `expires_in` | Optional | Remaining lifetime in whole seconds. Omitted means unknown; zero means less than one second remains and must not use default caching. |
| `scope` | Optional | Scopes associated with the token, when they differ from the request. |
| `refresh_token` | Optional | A refresh token — typically absent, since the broker manages refresh. |
| `granted_permission_sets` | Optional, deprecated | Map of permission-set UUID → array of service UUIDs for a scoped third-party exchange. End-User API `2.0.0` still populates this field. Use the AuthZEN Grant Context ([AuthZEN Delegation Evaluation](../api/authzen-evaluation.md)) for new consumers. Removal needs a separately approved future major API version after the ExtProc grant-context resolver ships; `principal` and `agent_id` are not deprecated. |

New enabled ExtProc policies should use canonical `input.context.permission_sets` and the
effective ceiling in `input.context.resource.scopes`. The OPA compatibility fields
`granted_permission_sets` and `granted_permission_sets_available` remain unchanged in this
increment, including disabled-mode serialization. Their possible removal is separate from
response-field deprecation and requires a separately approved, versioned policy-input contract
and migration, tracked in [issue #441](https://github.com/zalando-incubator/agentic-identity-broker/issues/441).

Token exchange returns a still-valid stored access token immediately. If it expires within `token_refresh.lookahead_duration` (default `5m`) and has a usable refresh token, the broker submits background refresh work. The exchange does not wait for that work. A failed or dropped background refresh does not change the response. The lookahead window does not guarantee a minimum remaining lifetime for the returned token.

After the stored access token expires, the broker waits for an on-demand refresh using the stored refresh token. Concurrent refreshes for the same principal and service share work in one process. Across replicas, the broker locks and re-reads the session before refreshing and committing rotated tokens.

Refresh retries complete HTTP 5xx and 429 error responses and pre-send dial failures, with at most three attempts and backoff delays of 1s and 2s. It honors `Retry-After` up to 10 seconds; larger values, including numeric overflow, stop retries. It does not retry incomplete response bodies, timeouts, other HTTP 4xx responses, or ambiguous transport failures after sending request headers. A lost response can lose a provider rotation. The broker leaves stored credentials unchanged; a later provider rejection can require login.

Refresh commits explicit provider token type and scope with the new credentials. Omitted scope retains the stored scope; an explicit empty scope clears it. Scope narrowing therefore applies to subsequent exchange authorization and responses. Session lists and consent checks consider a connection usable until it requires reauthentication: the provider rejected its refresh token, or its access token expired without a stored refresh token. A recorded rejection stops token exchange immediately, even while the stored access token is still valid. The broker never predicts refresh-token expiry.

During refresh, absent or null `expires_in` metadata leaves expiry unspecified. Malformed or unrepresentable values, including positive lifetimes below one second, fail with `provider_response_invalid` instead of producing a non-expiring token. Other positive fractions are truncated to whole seconds.

### Success example

```bash
curl -X POST http://localhost:8000/oauth2/token \
  -H "Content-Type: application/x-www-form-urlencoded" \
  -d "grant_type=urn:ietf:params:oauth:grant-type:token-exchange" \
  -d "subject_token=$UPSTREAM_TOKEN" \
  -d "subject_token_type=urn:ietf:params:oauth:token-type:access_token" \
  -d "client_assertion=$GATEWAY_JWT" \
  -d "client_assertion_type=urn:ietf:params:oauth:client-assertion-type:jwt-bearer" \
  -d "resource=https://api.github.com"
```

```json
{
  "access_token": "ghu_1234567890abcdefghijklmnopqrstuvwxyz",
  "token_type": "Bearer",
  "issued_token_type": "urn:ietf:params:oauth:token-type:access_token",
  "expires_in": 28800
}
```

## ExtProc delegation-bound result reuse

Enabled grant context binds each delivered exchange-result handle to the permit’s effective scope set and grant-update instant. First claim is atomic; shared cache/flight results cannot be rebound. Initial mismatches compare-and-delete only the observed identity, preserve compatible replacements (including identical token bytes under a new identity), and otherwise exchange at most once more without stale fallback. An incompatible retry returns 503 `service_unavailable` / `exchange result binding unavailable`, with no forwarding, further retry or competing-entry deletion. Body validation precedes buffering/mutation; header-only validation follows policy allow. The original permit deadline is checked again before forwarding.

The binding records local first-use ownership, not the grant actually read by broker exchange or the scopes of the provider token. A new handle may carry identical broader credentials after a grant change; provider-session re-authorization is necessary for upstream narrowing. Concurrent unbound first use retains this provenance limitation. Disabled behavior, TTL bounds, assertions, per-key singleflight and the five-second re-consent cooldown are unchanged. A mismatch adds only the Debug log field `grant_context_binding=mismatch`; no credentials, raw scopes, principal, grant contents or binding span/metric are emitted. See [AuthZEN consumer guidance](../api/authzen-evaluation.md#permit-bound-token-reuse) and [ADR 048 §10](https://github.com/zalando-incubator/agentic-identity-broker/blob/main/adrs/048-authzen-delegation-pip.md#10-the-permit-governs-enabled-mode-token-reuse).

## Third-party token exchange errors

Third-party token-exchange errors use the OAuth2 `error`, `error_description`, and optional `error_uri` fields.
Descriptions are credential-free summaries, not stable diagnostic identifiers. Clients use the code and recovery URI, not description text.

| HTTP status | `error` | When it occurs |
|---|---|---|
| 400 | `invalid_request` | The request is malformed or missing a required parameter. |
| 400 | `invalid_target` | The `resource` matches no configured service, or repeated resource values identify distinct targets. |
| 400 | `invalid_grant` | Rejected subject credentials, a missing or unusable provider session, or human impersonation consent that is not ready. |
| 401 | `invalid_client` | The `client_assertion` (or broker credentials) cannot be verified. |
| 403 | `access_denied` | Missing, expired, or insufficient consent for third-party exchange, or selected CEL/OPA caller-policy denial (no consent recovery for policy denial). |
| 500 | `server_error` | Configuration or infrastructure failure, including ambiguous registered resources. |

### 400 invalid_request

```json
{
  "error": "invalid_request",
  "error_description": "subject_token is required"
}
```

Common causes include a missing `subject_token`, `client_assertion`, or `resource`, or an invalid resource URI.
A supplied subject credential that fails format, signature, or claim validation returns `invalid_grant`, not `invalid_request`.

### 400 invalid_target

```json
{
  "error": "invalid_target",
  "error_description": "No service configured for the requested resource"
}
```

No service has the requested URI in its `protected_resources`.

### 400 invalid_grant

```json
{
  "error": "invalid_grant",
  "error_description": "User session is unavailable. Please re-authenticate.",
  "error_uri": "https://broker.example.com/api/third-party/550e8400-e29b-41d4-a716-446655440000/oauth2/authorize?redirect_uri=https%3A%2F%2Fbroker.example.com%2Fsessions%2Fgithub",
  "scope": "https://broker.example.com/sessions/github"
}
```

Rejected subject credentials do not require provider-session recovery and have no recovery URI.
A missing, expired, scope-deficient, or provider-rejected session has a service-specific `error_uri`.
The broker builds it as `<public URL>/api/third-party/{serviceId}/oauth2/authorize?redirect_uri=<url.QueryEscape(<public URL>/sessions/<identifier>)>` (ADR 20261106-141214-service-session-recovery-return).
The configured public URL supplies the origin. The resolved service UUID supplies `{serviceId}`; `<identifier>` is the service's current canonical ID, or its UUID when it has none.
Opening the link starts third-party OAuth with PKCE. The provider callback returns to that service page.
Every recoverable error after service resolution, including grant denials that link to consent, also carries `scope` when the agent may request the service: the service's Virtual Service Scope, which is the same `<public URL>/sessions/<identifier>` URL. The agent may request a service listed in its service requirements or, without requirements, covered by one of its declared permission sets. Non-recoverable errors and errors before service resolution carry neither `error_uri` nor `scope`.
The link is not broker `/oauth2/authorize`, a provider URL, or a direct session-management page.
Provider 5xx/429 responses remain infrastructure errors, regardless of their OAuth error code.

### 401 invalid_client

```json
{
  "error": "invalid_client",
  "error_description": "Invalid client_assertion signature"
}
```

The `client_assertion` signature did not validate against the upstream JWKS. The assertion
can also be expired or have no broker audience.

### 403 access_denied

```json
{
  "error": "access_denied",
  "error_description": "User has not granted this agent access to the requested service"
}
```

Missing, revoked, expired, empty, stale, or insufficient grants return `access_denied` with the agent consent-management `error_uri`. For an agent subject they return `access_denied` without `error_uri` (see Agent-subject denials).
The broker denies these requests before token-vault access. A false CEL policy also returns `access_denied`, without a consent recovery URI.
CEL compilation or configuration failure instead returns `server_error`.
Missing, revoked, expired, empty, stale, or insufficient grants return `access_denied` with the agent consent-management `error_uri`.
The broker denies these requests before token-vault access. A false CEL policy or OPA deny also
returns `access_denied`, without a consent recovery URI. Under OPA, only policy allow releases
held grant errors; deny hides them. With `cel+opa`, this applies to the OPA stage. Invalid/failing OPA decisions and CEL compilation or
configuration failure instead return `server_error`.

### 500 server_error

```json
{
  "error": "server_error",
  "error_description": "An unexpected error occurred"
}
```

### Diagnostic attributes

Logs, spans, and metrics use the following bounded attributes:

| Attribute | Values |
|---|---|
| `token_exchange.outcome` | `success`, `authorization_denied`, `authentication_failed`, `reauth_required`, `invalid_request`, `configuration_error`, `infrastructure_error`, `canceled` |
| `token_exchange.failure_stage` | `request_validation`, `exchange_routing`, `subject_validation`, `client_validation`, `identity_resolution`, `client_authorization`, `resource_resolution`, `grant_authorization`, `session_lookup`, `refresh`, `scope_validation`, `response_write` |
| `token_exchange.failure_detail` | Typed origin detail; unknown failures use `internal_unclassified` at the known stage |
| `token_exchange.recovery_action` | `reconsent`, `reauthenticate`, `fix_configuration`, `retry`, `none` |
| `token_exchange.recovery_target` | `consent`, `agent_delegation`, `service_account`, `subject_identity`, `calling_client`, `provider_session`, `broker_configuration`, `none` |
| `token_exchange.exchange_kind` | `third_party`, `impersonation`. ExtProc uses `unknown` when the broker profile is not observable. |

Stage `refresh` means that the broker requested a token from the provider and failed. For a user session this is a refresh; for an agent's service account it is a [token request](#failed-service-account-token-requests).

Successful logs and spans omit failure-only stage/detail fields. Successful metric observations use `none` for those fields.
Recovery values are diagnostic recommendations, not instructions for automatic retries.

Missing resources are malformed requests. Rejected subject/client credentials are authentication failures.
Conflicting resource values use `request_validation` / `request_malformed` diagnostics while returning `invalid_target`; no registration lookup has occurred. `resource_unregistered` means a lookup found no configured service.
CEL false and an OPA `deny` are authorization denial. CEL compilation or configuration failure is a configuration error.
An invalid OPA decision (`opa_decision_invalid`) is a configuration error; an OPA evaluation failure (`opa_evaluation_failed`) is an infrastructure failure.
Missing agents and ambiguous registered resources are configuration errors. Unavailable repositories and JWKS retrieval are infrastructure failures.

Missing or unusable consent grants remain authorization denial with `reconsent` targeting `consent`.
They return `access_denied` and the agent consent-management `error_uri` before token-vault access.
Grant coverage denials use the first applicable detail below. Scope unions, agent ceilings, HTTP status, and recovery behavior are unchanged.

| Detail | Meaning |
|---|---|
| `grant_empty` | The grant has no permission-set entries. |
| `grant_permission_set_undeclared` | A referenced permission set, or a granted capability of it, is no longer declared by the agent. |
| `grant_permission_set_missing` | A referenced permission set or capability is missing, or a granted capability is no longer in its permission set, including unrelated stale references. |
| `grant_service_omitted` | The grant's effective inclusion entries omit the requested service. |
| `grant_service_definition_missing` | No longer returned: an included service is always defined by a granted capability. |
| `grant_service_requirement_excluded` | Nonempty agent service requirements exclude the included, defined service. |
| `grant_scope_intersection_empty` | The explicit agent ceiling removes every scope from a nonempty permission-set union. |

`grant_missing` and `grant_expired` retain their existing meanings. An originally empty scope union remains covered. `RequireAllScopes` bypasses the ceiling; an agent with no service requirements uses the permission-set union directly.

#### Agent-subject denials

For an agent subject, nobody can consent: an administrator repairs the agent's grant, its account link or the service account. Every agent-subject denial is `authorization_denied` with `fix_configuration`, never `reconsent`, and returns `access_denied` without `error_uri` and `scope`. `grant_missing`, `grant_expired` and the coverage details above keep their names and stage, with the recovery target `agent_delegation` instead of `consent`. These details are added:

| Detail | Stage | Outcome | Recovery action | Recovery target | Meaning |
|---|---|---|---|---|---|
| `grant_stale` | `grant_authorization` | `authorization_denied` | `fix_configuration` | `agent_delegation` | The agent grant names a permission set or capability the agent no longer declares, or misses a currently mandatory one. |
| `account_link_missing` | `grant_authorization` | `authorization_denied` | `fix_configuration` | `agent_delegation` | The agent links no service account for the requested service. |
| `account_ceiling_exceeded` | `grant_authorization` | `authorization_denied` | `fix_configuration` | `agent_delegation` | The effective scopes are not within the linked account's ceiling. |
| `account_kind_unsupported` | `grant_authorization` | `authorization_denied` | `fix_configuration` | `agent_delegation` | The linked account's kind cannot be used in this release. |
| `account_not_ready` | `session_lookup` | `authorization_denied` | `fix_configuration` | `service_account` | The linked account's status is not `ready`, for example because its stored JWT has expired. Only the exchange checks it. |
| `account_repository_unavailable` | `grant_authorization` or `session_lookup` | `infrastructure_error` | `retry` | `none` | The service account could not be read. |
| `account_decryption_failed` | `session_lookup` | `infrastructure_error` | `fix_configuration` | `broker_configuration` | The stored credential could not be decrypted. |

Service-account session read, encryption and persistence failures reuse the `session_*` details. `subject_category_unsupported` is produced only by the approval endpoints. The exchange kind stays `third_party`.

#### Failed service-account token requests

For a service account whose credential is not a stored JWT, the exchange requests a token from the provider. A failure is always `500 server_error` without `error_uri` and `subject_category`, never a denial. The audit record names the account in `token_exchange.service_account.id` and carries `token_exchange.session.operation` = `service_account_token`. `token_exchange.session.status_code` and `token_exchange.session.oauth_code` hold the provider's HTTP status and error code when it answered with one; a code that is not a registered OAuth error code is recorded as `unknown`.

The account's status resource shows the same failure as `last_token_request.failure_class`:

| `failure_class` | `token_exchange.failure_detail` | `token_exchange.session.dependency` | Recovery action | Recovery target |
|---|---|---|---|---|
| `provider_unavailable` | `provider_unavailable` | `provider` | `retry` | `none` |
| `provider_client_rejected` | `provider_client_rejected` | `provider` | `fix_configuration` | `service_account` |
| `provider_rejected` | `provider_rejected` | `provider` | `fix_configuration` | `service_account` |
| `provider_response_invalid` | `provider_response_invalid` | `provider` | `retry` | `none` |
| `signing_failed` | `provider_unavailable` | `signing` | `retry` | `none` |
| `credential_unreadable` | `account_decryption_failed` | `encryption` | `fix_configuration` | `broker_configuration` |
| `configuration` | `session_configuration` | `none` | `fix_configuration` | `service_account` |

For a user session, `provider_client_rejected` and `session_configuration` keep the recovery target `broker_configuration`, and `provider_rejected` keeps `retry` with the target `none`.

`refreshed_token_expired` also means that a token the provider issued for a service account expired before the broker released it. A retry obtains a new one. An expired stored JWT stays `account_not_ready`. `provider_rejected` includes `invalid_grant` for a service account, for example when the provider no longer knows the key.

Human impersonation uses different session diagnostics from third-party token-vault exchange. These consent conditions, and the shared grant details above, return `400 invalid_grant` with the consent `error_uri` and `reconsent` targeting `consent`. A repository error instead returns `500 server_error` with `grant_repository_unavailable` or `session_repository_unavailable` and no recovery URI.

| Impersonation detail | Consent condition |
|---|---|
| `consent_included_session_missing` | A service included in the grant has no session. |
| `consent_included_session_unusable` | An included session requires reauthentication, including observed refresh rejection. |
| `consent_mandatory_session_missing` | A mandatory service has no session. |
| `consent_mandatory_session_unusable` | A mandatory session requires reauthentication. |
| `consent_mandatory_scope_insufficient` | A mandatory session lacks a required scope. |

Missing, locally expired, scope-deficient, or provider-rejected sessions require `reauthenticate` targeting `provider_session`.
Their OAuth response is `invalid_grant` with the service-specific OAuth2 initiation URL as `error_uri`; the encoded return URI targets the service page `/sessions/<identifier>`.
Provider refresh rejection and recorded local expiry are distinct causes.
Provider 5xx/429 responses remain infrastructure failures even when their bodies contain an OAuth rejection code.
Provider client-authentication rejection instead indicates broker configuration failure.
Credential-file availability failures use `credential_source_unavailable` with outcome `infrastructure_error` at the affected session stage.
They return `server_error` without a recovery URI. Missing or mismatched established client identity instead uses `credential_identity_changed`, `reauth_required`, and `reauthenticate` targeting `provider_session`.
Identity failures return `invalid_grant` with the same service-specific `error_uri` before provider authentication.
A Client-ID Invalidation also uses `credential_identity_changed`: the session's established client ID is no longer current after an Admin API change of the service's client ID, or because the service's client-ID file holds a different value. The response is `400 invalid_grant` with the same recovery `error_uri`, even when the access token has not expired. The broker releases no token and sends no provider request until the user reconnects. A revert of the client ID does not restore the session.

Session `OperationError` carries immutable operation/detail/kind/dependency/status/allowlisted-code metadata.
Origin metadata maps to exchange diagnostics without inspecting error text.
ExtProc `OperationError` captures its diagnostic once at construction. Callers cannot override that snapshot.
Individual caller cancellation is `canceled` at its current stage. Shared-operation and dependency deadlines remain infrastructure failures.
Cancellation during provider refresh backoff retains the last provider error as a cause, including its dependency, HTTP status, and allowlisted OAuth error code.

Telemetry identifies registered services with `token_exchange.service.id`, not requested URIs or service display names.
Broker exchange logs and spans also carry scalar resolved authorization context; these fields are not metric labels or response fields:

| Attribute | Presence |
|---|---|
| `token_exchange.agent.id` | Only after the broker resolves a registered agent. |
| `token_exchange.grant.id` | Only when the user-agent grant was found, including an expired grant. |
| `token_exchange.grant.updated_at` | Found grant's nonzero stored timestamp, UTC RFC3339Nano. |
| `token_exchange.grant.valid_until` | Found grant's explicit expiry, UTC RFC3339Nano; omitted for indefinite grants. |

The same available context survives authorization and session denials, cancellation, and response-write failures. Missing grants have no invented grant metadata; parsed but unregistered agent candidates are not exported. Impersonation does not acquire third-party grant context. The existing authenticated actor, calling peer, and trace ID remain the request identity.

Successful grant writes return persisted identity and timestamps to the domain through the supplied grant value. Atomic upserts preserve the winning grant ID and creation time; PostgreSQL metadata is published only after commit and reflects stored timestamp precision. Expiry pointers are defensive copies.

Grant revocation uses the atomically deleted row as its observation snapshot, not a preceding lookup. Agent and permission-set deletion records are emitted only when the primary entity was actually deleted; repeated absent deletes retain their existing HTTP responses without another successful deletion record. These outcomes do not change adapter cascade behavior.

Session failures also carry bounded `token_exchange.session.*` metadata.
Telemetry excludes descriptions, causes, unvalidated JWT claims, JOSE headers, provider bodies/headers, endpoint URLs, resource paths, and recovery URIs.
Established authenticated actor and calling-peer audit fields remain unchanged.
Span status descriptions are static. Raw errors never become exception events.

ExtProc records only observed stages and uses `unknown` for unreported broker exchange profiles.
`extproc.token_exchange` spans have span kind `Server`.
They set the error status only when the client receives a 5xx response, unless the caller canceled the request.
A 4xx response, such as a re-authentication challenge or a header-only policy denial, leaves the status unset. Use `token_exchange.outcome` to find those requests.
For a request with a body, the span ends after the headers phase. A later policy denial is recorded on `extproc.opa.evaluate`, and `token_exchange.outcome` stays `success` because the exchange succeeded.
When the exchange call fails, ExtProc `extproc.token_exchange` spans also carry the attributes below.
All `extproc.client_assertion.refresh` spans carry them.
Other `extproc.token_exchange` failures carry only the diagnostic attributes above. Rejected token-exchange metadata gets a 503 response, so it also carries the error status and `error.type=rejected`.

| Attribute | Values |
|---|---|
| `token_exchange.operation` | `exchange`, `assertion_refresh`, `configuration` |
| `token_exchange.dependency` | `local`, `broker`, `oauth_provider` |
| `error.type` | Failures only: `configuration`, `unavailable`, `rejected`, `invalid_response`, `caller_canceled`, `assertion_expired`, `circuit_open`, `internal` |
| `token_exchange.oauth_error_code` | Allowlisted OAuth error code from the broker or OAuth provider; `unknown` otherwise. On `extproc.token_exchange`, only for broker errors. |
| `token_exchange.broker_status_code` | Broker HTTP status on `extproc.token_exchange` broker errors. |

OPA audit data retains action, result code, protocol, allowlisted MCP method, duration, policy reasons, tool name, and target server name.

Outbound instrumentation propagates trace context and preserves the actual request URL, body, and headers for the dependency.
It records only bounded method/status/error kind. Token-endpoint inbound instrumentation uses a credential-free request view, then restores the original request before handling it.
HTTP method telemetry uses the standard-method allowlist. Extension methods become `_OTHER` without changing request routing.
Token-endpoint panic logs use bounded summaries, not panic values or stacks.
OTel resources exclude process command arguments and command lines, including configured overrides.

## Grant and definition lifecycle audits

The domain mutation service emits one operational audit record after a committed mutation. Request handlers do not emit a second record or infer a mutation from the HTTP status. The logs do not guarantee transactional delivery.

| `event` | Purpose-limited fields |
|---|---|
| `consent.grant.created`, `consent.grant.updated` | Owner `principal`, `agent_id`, committed `grant_id`, `valid_until`, `created_at`, `updated_at`, and typed `{permission_set_id, granted_capability_ids}` entries. |
| `consent.grant.revoked` | Deleted grant's owner, IDs, validity, update time, and granted entries. Includes `revoked_at` and available related names in `references`. Failed refresh cleanup adds `refresh_cleanup=failed`. |
| `agents.agent.created`, `agents.agent.updated` | Registered `agent_id`, typed `permission_sets`, and `service_requirements` with service ID, requirement type, required scopes and all-scopes flag. |
| `agents.agent.deleted` | The primary agent ID actually deleted; no inferred grant cascade count or per-grant revocation claim. |
| `permissionset.permission_set.created`, `permissionset.permission_set.updated` | `permission_set_id` and typed `capabilities` entries `{capability_id, requirement_type}`. |
| `permissionset.permission_set.deleted` | The permission-set ID actually deleted. |
| `capability.capability_group.created`, `capability.capability_group.updated` | `capability_group_id`, the group `canonical_id` when set, and `capabilities` with each capability's `id`, `canonical_id`, `read_only` and service scopes. |
| `capability.capability_group.deleted` | The capability-group ID actually deleted and its `canonical_id` when set. |

Audit timestamps use UTC RFC3339Nano. Indefinite grant validity is JSON `null`. Stored definition scopes are authorization metadata, not issued-token scope values. Grant revocation records include available operator-defined display names in `references`. Audit records exclude end-user profile data, credentials, token/JWT material, arbitrary errors, and sensitive URIs. None of these identity or snapshot fields are metric labels.

Updates include applicable `previous_observed_*` validity, definition/inclusion and update-time fields only when that state was read before writing. They describe that observed state, not a transactionally guaranteed immediate predecessor. A raced initial consent upsert that updates another request's winning grant is `consent.grant.updated`, with no fabricated previous snapshot. A sequential unchanged consent submission returns the existing grant without a mutation record; an actual successful definition Update remains audited.

Validation or persistence failure, absent idempotent deletion, and rejected empty consent POSTs emit no successful mutation event. An empty POST cannot revoke an existing grant. Explicit consent DELETE retains 204 then 404 behavior; repeated absent agent or permission-set DELETEs remain 204 without false audits.

The existing request-security logger decorator supplies authenticated `actor` and `trace_id`; the grant owner is not used to invent an actor. Authorized mutation handlers finalize the existing capture holder immediately before the domain call. An admin request without an authenticated principal remains anonymous, and plain domain calls do not manufacture request identity.

## User impersonation

User impersonation is a separate RFC 8693 profile on this endpoint. It is available only
when `oauth2_authorization_server.mode` is `local`. Proxy and hybrid modes reject it
without upstream forwarding. Impersonation does not accept `resource` or return a
third-party token. Human subjects require a browser-equivalent consent check.
Eligible signed or predicate-bound unsigned self-agent subjects do not.

The token contains subject claim `sub` and actor claim `act`. In RFC 8693 terms, this is
delegation. This feature uses the name "impersonation" for operators. `act` preserves actor
accountability.

### Activation and request

The request activates impersonation when it contains one `audience`. The value must be
`<impersonation.audience_prefix>/<canonical lower-case AgentID UUID or canonical_id>`. The
suffix must resolve to a registered target agent. It can be the canonical target UUID or
`canonical_id`. Both forms produce the target UUID as `agent_id`. The target agent supplies
the local token policy `agent.*` context and optional-scope allow list. The routing audience
does not set issued `aud`. Only `token_claims_expression` controls this claim.

Send these form fields:

| Parameter | Value | Requirement |
|---|---|---|
| `grant_type` | `urn:ietf:params:oauth:grant-type:token-exchange` | Required. |
| `audience` | `<audience_prefix>/<canonical lower-case AgentID UUID or canonical_id>` | Required. Exactly one value. |
| `client_assertion_type` | `urn:ietf:params:oauth:client-assertion-type:jwt-bearer` | Required. |
| `client_assertion` | Signed JWT | Required. Authenticates the privileged client. |
| `actor_token_type` | `urn:ietf:params:oauth:token-type:jwt` | Required. |
| `actor_token` | Signed JWT | Required. Its validated issuer and identity populate `act.iss` and `act.sub`. |
| `subject_token_type` | `urn:ietf:params:oauth:token-type:jwt` | Required. |
| `subject_token` | Signed JWT or unsigned `alg:none` JWT for a matching `verification: none` rule | Required. Its extracted identity populates human `sub`; eligible agent `sub` is target-derived. |
| `scope` | Literal-space-separated scopes | Optional. Each non-reserved scope must be in the target `allowed_scopes`. An empty allow list permits all. `offline` and `offline_access` are reserved and permitted. [Virtual service scopes](#virtual-service-scopes) are exempt from the allow list and checked separately. |
| `requested_token_type` | `urn:ietf:params:oauth:token-type:access_token` | Optional. Another value returns `invalid_request`. |

`resource` must be absent. A bare suffix or invalid suffix returns `invalid_request`. A
well-formed UUID or canonical-ID suffix for an unregistered target returns `invalid_target`.

```bash
curl -X POST http://localhost:8000/oauth2/token \
  -H "Content-Type: application/x-www-form-urlencoded" \
  -d "grant_type=urn:ietf:params:oauth:grant-type:token-exchange" \
  -d "audience=https://broker.example.com/impersonation/550e8400-e29b-41d4-a716-446655440000" \
  -d "client_assertion_type=urn:ietf:params:oauth:client-assertion-type:jwt-bearer" \
  -d "client_assertion=$CLIENT_ASSERTION" \
  -d "actor_token_type=urn:ietf:params:oauth:token-type:jwt" \
  -d "actor_token=$ACTOR_TOKEN" \
  -d "subject_token_type=urn:ietf:params:oauth:token-type:jwt" \
  -d "subject_token=$SUBJECT_TOKEN" \
  -d "scope=read"
```

### Subject profiles

Both profiles use `subject_token_type=urn:ietf:params:oauth:token-type:jwt`. The signed
profile validates the client assertion, actor, and subject. It validates the selected issuer,
audience, expiry, not-before time, signature, and asymmetric algorithm allow list.

The unverified-subject profile is a broker extension. A matching rule declares
`verification: none`. It accepts an unsigned `alg:none` JWT as `subject_token`. It rejects
signed JWSs on this path. It does not allow unsigned client assertions, actors, or signed
subjects. A signed client assertion and the rule's authorization authorize caller-provided
claims. On a `cel` or `cel+opa` rule the CEL predicate must reference `subject_token`, and must bind
`subject_token.email` before the broker issues an email claim. On an OPA rule there is no such
static check: the policy is the only control on the caller-asserted subject and email
([OPA impersonation policies](#opa-impersonation-policies)).

### Category eligibility

`allowed_subject_categories` is rule-local: omission means `[human]`; `[agent]` permits only agents and `[human, agent]` permits both (either order). A request is agent-category only when its signed subject credential verifies and its raw string `sub` exactly equals the audience-selected target UUID. An unsigned subject with that exact `sub` is agent-category on an OPA rule, and on a `cel` or `cel+opa` rule only when the predicate binds `subject_token.sub`. A `sub` or extracted subject principal that is another registered agent's canonical UUID is rejected on every rule, without human fallback. Other subjects are human. No aliases, UUID normalization, principal-expression mapping or request category input selects agent issuance. Signed equality is ineligible on human-only/omitted rules even with active same-text delegation. Ineligibility falls through, and no eligible rule returns generic `403 access_denied` (`impersonation not permitted`) without `error_uri`.

Every principal extraction and the rule's authorization remain mandatory. Eligible agents skip the human consent check and credential email extraction, create no grant/session, and mint reserved `sub == agent_id == target UUID` with existing `act` and no category claim. Output email and audience remain policy-owned. Humans retain the extracted principal as minted subject and consent principal. Their consent status uses the same checks as local browser `/oauth2/authorize`: active grant, current declared permission sets, usable sessions for every included service, and mandatory service presence, usable sessions, and required scopes. Missing, expired, or stale grants and unmet service conditions are terminal consent denials. A denied human never retries as an agent. An unsigned rule may list `agent`, but only an unsigned subject with a target-matching `sub` on an OPA rule, or on a `cel` or `cel+opa` rule whose predicate binds `subject_token.sub`, qualifies.

### Response and errors

Success returns a locally signed broker JWT. It does not return a provider credential:

```json
{
  "access_token": "eyJhbGciOiJFUzI1NiIsInR5cCI6IkpXVCJ9...",
  "token_type": "Bearer",
  "issued_token_type": "urn:ietf:params:oauth:token-type:access_token",
  "expires_in": 3600,
  "scope": "read"
}
```

The JWT contains `sub`, target-derived `agent_id`, `act`, local-policy claims, and the
granted `scope`. The response includes `scope` only when it has a value. Each requested
non-reserved scope must be in the target allow list. An empty allow list permits all scopes.
`offline` and `offline_access` are reserved and permitted. A disallowed scope returns
`invalid_scope`. Malformed credentials and target syntax return `invalid_request`. An
untrusted client assertion returns `invalid_client`. A valid request with no permitted rule
returns `access_denied`. Errors do not expose credentials, signing keys, trust sources, or
rejected scopes.

For human consent denials, the broker returns the RFC 6749 token error
`invalid_grant` with the recovery URI in the body. The response has no
`WWW-Authenticate` header:

```http
HTTP/1.1 400 Bad Request
Content-Type: application/json
Cache-Control: no-store

{"error":"invalid_grant","error_description":"User authorization is insufficient. Please re-consent.","error_uri":"https://broker.example.com/agents/550e8400-e29b-41d4-a716-446655440000"}
```

The consent page uses the target's canonical UUID, even when the request used a
`canonical_id` audience suffix. Repository failures return `500 server_error`
without `error_uri`. Browser `/oauth2/authorize` instead redirects to consent with
sealed JWE state. Self-agent issuance does not check human consent.

Third-party token-vault exchange reports the same grant problems as
`403 access_denied` with the consent `error_uri`, and provider-session problems as
`400 invalid_grant` with the service's authorization URL. Detect consent or session
recovery by the presence of `error_uri`, not by status code.

#### Virtual service scopes

A scope of the form `<server.enduser.public_url>/sessions/<canonical-id-or-UUID>` follows the
same rules as authorization and local refresh. The broker checks it after the rule authorizes
the request and after the human consent check:

- A human subject's scope must name an existing service that is eligible for the target agent.
  The subject's grant must cover the service, and the subject must hold a usable session for it.
  Because the human consent check already requires a usable session for every service in the
  grant, a covered service without one returns that check's `400 invalid_grant` with the consent
  `error_uri`.
- A malformed, unknown, ineligible or unsatisfied service scope returns `400 invalid_scope`.
  Because impersonation is not interactive, an unsatisfied service is not redirected to consent.
- A service, permission-set or session lookup that cannot be completed returns
  `500 server_error`.
- An agent subject has no user, so any service scope returns `400 invalid_scope`
  (`service scopes require a user authorization`), as for `client_credentials`.

A granted service scope appears in the response and JWT `scope` in its requested form.
Impersonation issues no refresh token, so the broker stores no service-scope binding.

### Audit events

Each impersonation decision records a credential-free structured log record with `event` `impersonation.decision.recorded`.
The event contains the target, selected rule, validated credential roles, safe identities, OAuth error code, outcome, and `request_id`. After classification it also contains `subject_category` (`human` or `agent`); `subject_identity` is the represented/minted subject. It contains no wholesale claims.
When one token-exchange grant and its audience identify an impersonation request, repeated nonempty parameters also produce this event before credential authentication.
The event records `invalid_request` and the resolved target, without unvalidated identities or credential values.
Separate token-exchange diagnostic fields distinguish missing and expired grants.
The event excludes routing audiences, issuer URLs, free-form failure categories, credentials, issued access tokens, and signing keys.

After a rule's authorization starts, the event also contains `authorization_engine`, the engine that
the rule evaluated last (`cel` or `opa`). If the rule used an OPA policy revision, `policy_label` and
`policy_admission_id` identify it, even when bundle manifest revisions are empty or reused. A
`cel+opa` rule that its CEL predicate rejects records `cel` and no revision.

One request produces one event. If no rule matches, the event describes the first rule whose failure
has the returned error code. Its engine and revision are those of that rule, even if a later rule
reached OPA.

See [Configuration](/docs/configuration) and
`examples/config/impersonation.yaml` for operator setup and examples.

### OPA impersonation policies

Each rule selects `authorization.type: cel`, `opa` or `cel+opa`. Every rule with type `opa` or
`cel+opa` decides through one engine configured under `oauth2_authorization_server.impersonation.opa` ([configuration](../configuration.md#opa-impersonation-policies),
`examples/config/impersonation-opa.yaml`). OPA replaces only the rule's authorization
predicate. Credential validation, audience absence, category eligibility, cross-agent
rejection, human consent, scope checks, and minting still apply, in the same order.

**Decision.** The rule's decision `data.<package>.<decision>` (default
`data.aib.broker.impersonation.result`) must be exactly one object with a string `action`:

| Decision | Effect | Diagnostic |
| --- | --- | --- |
| `{"action": "allow"}` | The rule matches; delegation and minting continue | — |
| `{"action": "deny"}` | The rule does not match; later rules are tried. When no rule matches and this denial is the selected failure, the broker returns `403 access_denied` (`token exchange is not authorized`). An earlier rule's subject-category rejection has the same precedence and is selected instead (`impersonation not permitted`, `subject_category_ineligible`) | `client_authorization/client_policy_denied` |
| Undefined, non-object, missing or other `action` (including `approval_required`) | `500 server_error`; later rules are not tried | `client_authorization/opa_decision_invalid` |
| Evaluation error, strict built-in error, timeout | `500 server_error`; later rules are not tried | `client_authorization/opa_evaluation_failed` |
| Caller cancellation during evaluation | Authorization stops; later rules are not tried, and a disconnected caller receives no response | `client_authorization/caller_canceled` |

Other members such as `reasons` are ignored and never returned or logged. **Every policy needs
a `default` decision.** A decision that is undefined for a request is a terminal `500`, not a
deny, and it also stops later rules. ExtProc treats the same documents differently (undefined
is a deny there, and `approval_required` starts an approval), so a bundle shared with ExtProc
puts impersonation decisions in a package of their own.

**CEL and OPA in one rule.** A `cel+opa` rule evaluates its CEL predicate first and its OPA decision
only if the predicate is true. The rule matches only if both allow:

| Result | Effect |
| --- | --- |
| CEL false | The rule does not match, without an OPA decision; later rules are tried |
| CEL error or timeout | `500 server_error`; later rules are not tried |
| CEL true, then OPA | The table above |

The broker checks the bindings of the CEL predicate as on a `cel` rule: it must reference an unsigned
subject and the token of each role without an audience, and it must bind `subject_token.email` or
`subject_token.sub` before the broker issues an unverified email or accepts an unsigned agent
subject. A reference in the Rego policy does not count.

**Input.** The input is Envoy-compatible: `attributes.request.http` (`method`, `path`,
`protocol`, `headers` with lower-case names and repeated values joined with `, `, and `host`
and `scheme` from `server.enduser.public_url`), `version`, `parsed_path`, `parsed_query`, and
`parsed_body`, plus `truncated_body: false`, `type: "impersonation"`, and `context`:

| `input.context` member | Value |
| --- | --- |
| `client_assertion`, `actor_token`, `subject_token` | The validated claims, the same maps as the CEL variables. An unsigned subject's claims are caller-asserted |
| `subject_unverified` | `true` only for `verification: none` |
| `subject_category` | `"human"` or `"agent"`: `"agent"` for a subject equal to the target Agent, otherwise `"human"`. Rule eligibility (`allowed_subject_categories`) is enforced before evaluation. CEL has no such variable |
| `request` | `resource` (always `""`), `grant_type`, `scope`, `agent_id`, as the CEL `request` |
| `agent` | The resolved target Agent: `id`, `canonical_id` and `external_id` when set (omitted otherwise), and `labels` (always an object, `{}` when unlabelled) |

`parsed_body` is the parsed form without `client_assertion`, `actor_token`, `subject_token`,
`client_secret`, `refresh_token`, `code`, and `code_verifier`, and `null` for any other
content type. A query string that does not parse returns `400 invalid_request` when the OPA
decision of a rule is reached, and later rules do not run. The `authorization`, `proxy-authorization`, and
`cookie` headers are removed.

**Target labels.** Policies may check `input.context.agent.labels.application == "inventory-api"` instead of maintaining a separate External ID-to-application map. Labels keep their literal keys and string values, including empty values. A missing key makes that condition undefined, so keep an explicit default-deny decision. Labels always come from the target Agent as registered in the broker; caller claims, headers, form fields and bundles cannot supply or override them. A label change made through the Admin API applies to later token requests and does not revoke issued tokens.

Annotations, other entities' labels, and impersonation authorization/extraction CEL remain excluded. No label becomes a token claim automatically. Admin Agent writers can influence label-based authorization, so protect those writes as policy authority. Label keys and values stay out of logs, traces, metrics, errors and decision logs, and mutation audits do not record label values. Never store secrets in labels. Policies comparing the entire Agent object must account for the additive `labels` member.

**Differences from the ExtProc input.** The broker builds this envelope itself; it is not the
Envoy plugin's request mapping. A policy written for ExtProc may need changes:

| Input field | ExtProc | Broker impersonation |
| --- | --- | --- |
| `attributes.request.http.path` | Path and query string (`/mcp?a=1`) | Path only (`/oauth2/token`); read the query from `parsed_query` |
| `attributes.request.http.headers` | Every request header except pseudo-headers | Also without `authorization`, `proxy-authorization`, and `cookie` |
| `attributes.request.http.host`, `scheme` | From the request | From `server.enduser.public_url` |
| `attributes.request.http.body` | The raw request body | Absent |
| `parsed_body` | The decoded JSON body | The form without credential parameters; `null` for other content types |
| `type` | `mcp_tool_call`, `mcp_method`, `mcp_headers_only`, or `unknown` | `impersonation` |
| `mcp` | MCP request fields | Absent |
| `context` | Grant context | The validated impersonation members above |

**Other headers, `parsed_query`, and `parsed_body` are unvalidated caller data**: base identity
and target decisions on `context`. The broker populates `context` from validated credentials and
the resolved target, except `context.subject_token` when `subject_unverified` is `true`: those
claims are caller-asserted, and the policy must constrain them (see the exceptional credential
modes below). ExtProc's grant-context
members (`principal`, `resource`, `grant`, `permission_sets`, `granted_permission_sets*`,
`agent_session_id`) are never present, because the policy runs before delegation.

**Built-ins.** Policies compile without the nondeterministic built-ins `http.send`,
`net.lookup_ip_addr`, `opa.runtime`, `rand.intn`, `uuid.rfc4122`, `io.jwt.encode_sign`,
`io.jwt.encode_sign_raw`, `json.verify_schema`, and `json.match_schema`. `time.now_ns` and
`io.jwt.decode_verify` remain available. A call anywhere in a bundle, even in a rule no
decision reaches, rejects the revision before it activates, so the call never runs. `print` is
disabled. External governance data reaches the policy only through bundles; target labels come from the broker's Agent registry.

**Exceptional credential modes.** On a rule with type `opa` the broker does not check which token maps the
policy reads. The operator's policy is the only control on:

- an unsigned subject (`verification: none`): constrain `context.subject_token`, including
  `email` when `email_expression` mints it, and `sub` when the rule allows agents. An unsigned
  `sub` equal to the target UUID is agent category; comparing it with `context.agent.id`
  restricts nothing, so compare it with the agents the client may represent;
- each role with `audience_requirement: absent`: constrain that role's token map.

The signature, issuer, lifetime, and absence of `aud` of signed roles are still verified, and
another registered agent's UUID is still a rejected cross-agent request.
`examples/config/opa/impersonation/local/exceptional-modes.rego` shows each case.

**Rule order.** Rules stay first-match: after an explicit OPA deny a later rule can still
authorize the request, so apply a universal governance restriction to every rule that could
permit the request. A request that falls through several rules can wait up to the sum of their
`evaluation_timeout` values; a `cel+opa` rule adds both of its values. All OPA decisions of one
request use the same revision. These sums cover policy evaluation only: principal extraction,
credential validation and other work add time.

**Managed revisions.** After each bundle activation the broker builds a candidate revision from
the activated policy and data, checks the built-ins, requires every configured bundle in the
same snapshot, and admits it only if the decision rule of every rule with type `opa` or `cel+opa`
exists. Admission is all-or-nothing for all of these rules. A rejected candidate, a failed download, or an unreadable
token keeps the last admitted revision, with no maximum age, so policy can grow stale while
updates fail. A rejected bundle blocks updates of other bundles until it is republished,
because every later candidate contains it. Each broker instance activates updates on its own
polling schedule. Admitted revisions apply to the next request; issued tokens are not revoked.
The broker's revision telemetry, not OPA's bundle status, is authoritative for the active
revision ([telemetry reference](telemetry.md)).

**Memory.** The broker holds governance data about twice (OPA's store and the active revision),
plus a third copy briefly while it builds a candidate. Every instance loads the same bundles,
so an oversized bundle can exhaust memory on every instance at once and crash-loop the fleet.
Bound bundles with `bundles.<name>.size_limit_bytes`.

**Bundle transport.** Bundles decide token issuance. Use `https` services and signed bundles
with verification keys. The broker does not require either.

**Cancellation.** A caller that disconnects during evaluation stops authorization without
issuance or fallthrough. The broker records the `canceled` outcome on the
`tokenexchange.impersonation.opa_evaluate` span of that request; the disconnected caller
receives no response.


## Agent-subject boundary

Third-party exchange and the delegation check evaluate `token_exchange.claim_extraction.agent_subject_expression` after validated principal extraction, before authorization, resources, grants or sessions. The default is:

```cel
has(subject_token.sub) && has(subject_token.agent_id) && subject_token.sub == subject_token.agent_id
```

A matching result takes the agent-subject path: the agent's own grant, account link and the linked account's ceiling decide, with no human grant/session/provider access, even with same-text human state (see Agent-subject denials). Default detection also matches equal-claim legacy, mapped-principal/unsigned human and trusted external issuer tokens; such a token needs an agent grant and an account link to receive anything. An evaluation error/timeout returns `500 server_error` (`identity_resolution/cel_evaluation_failed`); dynamic non-boolean output returns `500 server_error` (`identity_resolution/cel_configuration`). Neither is treated as false or consults human state. Compilation errors, static output types other than boolean/dynamic, and expressions that do not reference `subject_token.sub` fail startup.

A non-empty override **replaces the default entirely**. A configured expression must reference `subject_token.sub` (field selection, `has()`, or `subject_token["sub"]`); otherwise startup fails with a CEL configuration error, so `false`, `true`, or an `azp`-only comparison cannot be configured. Operators must retain broker agent-token matching, for example by preserving the default as a disjunct. **A non-matching override that references `sub`, such as `has(subject_token.sub) && subject_token.sub == 'nobody'`, sends those tokens down the human path and removes the agent-subject path and same-text human-credential isolation for them.** Existing checks can then read human grants/sessions and return consent errors; such a token never receives a service-account token.

| Diagnostic detail | Failure stage | Exchange kind | External result |
| --- | --- | --- | --- |
| `subject_category_ineligible` | `client_authorization` | `impersonation` | Rule fall-through; no match is generic `403 access_denied`, no `error_uri` |
| `subject_category_unsupported` | `identity_resolution` | approval endpoints only | `403 forbidden` |
| `opa_decision_invalid` | `client_authorization` | `impersonation` | `500 server_error`; later rules are not tried |
| `opa_evaluation_failed` | `client_authorization` | `impersonation` | `500 server_error`; later rules are not tried |

See the [token-endpoint request/claims/denial examples](../api/enduser-api.md#agent-subject-token-exchange), [concepts](../concepts/token-exchange.md#agent-subject-boundary), [configuration](../configuration.md#agent-subject-detection-for-third-party-exchange), and [detector example](../../examples/config/token-exchange.yaml).

## Configuration

Configure token exchange under `token_exchange`. The
[Configuration reference](/docs/configuration) describes all settings. These two settings
matter most:

- **Claim extraction** — CEL expressions get the principal and agent identifier from the
  subject token.
- **Authorization** — A CEL expression evaluates `client_assertion` claims. It determines
  whether a privileged client can exchange a token. An [OPA policy](#opa-third-party-caller-policy)
  can replace the CEL expression or [follow it](#cel-and-opa-together).

```yaml
token_exchange:
  claim_extraction:
    principal_expression: subject_token.sub
    agent_id_expression: subject_token.azp
  authorization:
    cel:
      expression: "client_assertion.iss == 'api-gateway.example.com'"
```

The authorization expression can allow all clients (`"true"`). It can also select one
issuer or several issuers:

```yaml
token_exchange:
  authorization:
    cel:
      expression: |
        client_assertion.iss in [
          'api-gateway.example.com',
          'reverse-proxy.example.com'
        ]
```

## Worked example

This walks a GitHub delegation end to end. Administrative calls go to the admin server
(port 14000); consent and token exchange go to the end-user server (port 8000).

```bash
# 1. Admin registers the GitHub service with a protected resource (admin API, :14000)
curl -X POST http://localhost:14000/api/services \
  -H "X-Remote-User: admin@example.com" \
  -H "Content-Type: application/json" \
  -d '{
    "display_name": "GitHub",
    "client_id": "github-oauth-client",
    "issuer_uri": "https://github.com",
    "protected_resources": ["https://api.github.com"]
  }'
# → {"id": "aa0e8400-e29b-41d4-a716-446655440000", ...}

# 2. Admin defines a capability for the GitHub scopes and a permission set that
#    includes it (admin API, :14000)
curl -X POST http://localhost:14000/api/capability-groups \
  -H "X-Remote-User: admin@example.com" \
  -H "Content-Type: application/json" \
  -d '{
    "name": "GitHub repositories",
    "description": "Repository access on GitHub",
    "capabilities": [
      {
        "canonical_id": "github-repo-access",
        "name": "Access repositories",
        "description": "Read and write repository contents",
        "read_only": false,
        "service_scopes": [
          { "service_id": "aa0e8400-e29b-41d4-a716-446655440000", "scopes": ["repo"] }
        ]
      }
    ]
  }'
curl -X POST http://localhost:14000/api/permission-sets \
  -H "X-Remote-User: admin@example.com" \
  -H "Content-Type: application/json" \
  -d '{
    "name": "GitHub repositories",
    "description": "Access to GitHub repositories",
    "capabilities": [
      { "capability_id": "github-repo-access", "requirement_type": "mandatory" }
    ]
  }'
# → {"id": "770e8400-e29b-41d4-a716-446655440001", ...}

# 3. Admin registers the agent (admin API, :14000)
curl -X POST http://localhost:14000/api/agents \
  -H "X-Remote-User: admin@example.com" \
  -H "Content-Type: application/json" \
  -d '{"display_name": "GitHub Assistant"}'
# → {"id": "550e8400-e29b-41d4-a716-446655440000", ...}

# 4. User grants the permission set for that service (end-user API, :8000)
curl -X POST http://localhost:8000/api/consent/agents/550e8400-e29b-41d4-a716-446655440000/grants \
  -H "X-Remote-User: user@example.com" \
  -H "Content-Type: application/json" \
  -d '{
    "granted_permission_sets": {
      "770e8400-e29b-41d4-a716-446655440001": [
        "aa0e8400-e29b-41d4-a716-446655440000"
      ]
    }
  }'
# → 201 {"data": {"agent_id": "550e8400-...", "granted_permission_sets": {...}}}

# 5. User completes the GitHub authorization flow in the browser,
#    which stores an encrypted third-party session.

# 6. The gateway exchanges the agent's token for the GitHub token (end-user API, :8000)
curl -X POST http://localhost:8000/oauth2/token \
  -H "Content-Type: application/x-www-form-urlencoded" \
  -d "grant_type=urn:ietf:params:oauth:grant-type:token-exchange" \
  -d "subject_token=$UPSTREAM_JWT_WITH_USER_SUB_AND_AGENT_AZP" \
  -d "subject_token_type=urn:ietf:params:oauth:token-type:access_token" \
  -d "client_assertion=$GATEWAY_JWT" \
  -d "client_assertion_type=urn:ietf:params:oauth:client-assertion-type:jwt-bearer" \
  -d "resource=https://api.github.com"
# → 200 {"access_token": "ghu_...", "token_type": "Bearer", ...}

# 7. The gateway calls GitHub with the exchanged token
curl -H "Authorization: Bearer ghu_..." https://api.github.com/user
```

## Security considerations

- **Both JWTs are verified.** The `client_assertion` and `subject_token` signatures are
  validated against the upstream OAuth2 server's JWKS; expired or wrongly-audienced tokens are
  rejected.
- **A user grant is always required.** The broker returns a token only when the principal has
  an active, non-expired grant for the agent and service.
- **Token values are never logged.** The returned `access_token` does not appear in logs;
  audit records reference the principal, agent, service, and resource, not the token.
- **Transport is HTTPS.** Terminate TLS in front of the broker; tokens must not cross the
  network in the clear.

## Related

- [Token exchange (concept)](/docs/concepts/token-exchange) — the model and request flow.
- [Token-exchange gateway guide](/docs/guides/token-exchange-gateway) — transparent exchange
  at an Envoy-based gateway.
- [End-user API reference](/api/enduser) — the generated `/oauth2/token` contract.
- [RFC 8693 — OAuth 2.0 Token Exchange](https://www.rfc-editor.org/rfc/rfc8693).

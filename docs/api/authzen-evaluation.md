# AuthZEN Delegation Evaluation

The broker acts as an AuthZEN 1.0 Policy Decision Point (PDP) for user delegations and for agents acting as themselves
([ADR 048](https://github.com/zalando-incubator/agentic-identity-broker/blob/main/adrs/048-authzen-delegation-pip.md)).
A gateway asks whether a verified user's delegation to an agent covers one protected resource and
receives a credential-free answer. Both endpoints exist on the end-user server whenever token
exchange is configured; there is no separate broker setting. Without token exchange, both return
404.

## Discovery

```http
GET /.well-known/authzen-configuration HTTP/1.1
Host: broker.example.com
```

```http
HTTP/1.1 200 OK
Content-Type: application/json
Cache-Control: max-age=3600
Vary: X-Request-ID

{"policy_decision_point":"https://broker.example.com",
 "access_evaluation_endpoint":"https://broker.example.com/access/v1/evaluation"}
```

`policy_decision_point` is `server.enduser.public_url` without a trailing slash, the same base as
consent links. The broker refuses to start when that URL has a query or fragment. AuthZEN 1.0
expects an HTTPS identifier, so production deployments must use an HTTPS public URL; HTTP is for
local development only. A consumer must compare it exactly with its expected identifier before sending any
credential. Batch and search endpoints are not offered and are therefore omitted.

AuthZEN inserts the well-known string between the host and the path of the identifier. For a broker
published under a path prefix, such as `https://example.com/broker`, consumers request
`https://example.com/.well-known/authzen-configuration/broker`. The broker serves only
`/.well-known/authzen-configuration`, so the reverse proxy must route that URL to it.

## Access Evaluation

The gateway authenticates with `Authorization: Bearer <client assertion>`, validated by the
token-exchange client-assertion trust anchor. The assertion must carry a non-blank `sub`, which
audit records as the calling peer. The caller is authorized by the unchanged
`token_exchange.authorization.cel.expression`, with
`request.grant_type = urn:ietf:params:oauth:grant-type:token-exchange`,
`request.resource = resource.id` and an empty `request.scope`. A policy cannot tell evaluation from
an exchange without `scope`, so evaluation is never more permissive than an exchange without
`scope`. A policy that conditions on `request.scope` must treat the empty scope deliberately.

```http
POST /access/v1/evaluation HTTP/1.1
Host: broker.example.com
Authorization: Bearer <client assertion>
Content-Type: application/json
X-Request-ID: delegation-001

{"subject":{"type":"urn:ietf:params:oauth:token-type:jwt","id":"<subject JWT>"},
 "action":{"name":"urn:ietf:params:oauth:grant-type:token-exchange"},
 "resource":{"type":"protected_resource","id":"https://api.example.com/repos"},
 "context":{"agent":"550e8400-e29b-41d4-a716-446655440000"}}
```

- `subject.type`, `action.name` and `resource.type` must have exactly these values.
- `resource.id` is an absolute URI, normalized as in token exchange.
- `context` is optional. `context.agent` is an optional Agent UUID anchor; it must equal the agent
  resolved from the verified subject token, and a mismatch returns 400 before any grant is read.
- Unknown members, AuthZEN `properties` and other `context` members are ignored, as the AuthZEN
  HTTPS binding requires. They never influence the decision.
- The body is limited to 64 KiB. A supplied `X-Request-ID` is echoed on every response.

### Permit

```http
HTTP/1.1 200 OK
Cache-Control: private, max-age=15
X-Request-ID: delegation-001

{"decision":true,"context":{
  "subject_category":"human",
  "subject":{"id":"alice@example.com"},
  "agent":{"id":"550e8400-e29b-41d4-a716-446655440000","canonical_id":"data-assistant"},
  "resource":{"service_id":"880e8400-e29b-41d4-a716-446655440010","canonical_id":"repo-api",
              "resource_uri":"https://api.example.com/repos","scopes":["read:repo"]},
  "grant":{"id":"990e8400-e29b-41d4-a716-446655440020",
           "updated_at":"2026-10-26T09:59:00Z","valid_until":"2026-10-26T10:00:15Z"},
  "permission_sets":[{"id":"770e8400-e29b-41d4-a716-446655440001","canonical_id":"repo-reader",
    "services":[{"id":"880e8400-e29b-41d4-a716-446655440010","canonical_id":"repo-api",
                 "scopes":["read:repo"]}]}],
  "granted_capabilities":[
    {"id":"9a7e0000-0000-4000-8000-000000000002","canonical_id":"repo-pull-requests-review"},
    {"id":"9a7e0000-0000-4000-8000-000000000001","canonical_id":"repo-read"}]}}
```

- `resource.service_id` is the resolved owning service UUID; `resource.resource_uri` is the
  normalized protected-resource identity. This differs deliberately from the AuthZEN request's
  `resource.id`, which is a URI. The same `service_id` name is used in enabled OPA input.
- `resource.scopes` is the effective scope set after the agent's scope ceiling.
  `permission_sets[].services[]` lists the services of the capabilities the grant holds from that
  permission set. Their `scopes` are the union of those capabilities' scopes for the service,
  before the ceiling, and `[]` when they define none.
- `granted_capabilities` is always present. It has one `{id, canonical_id}` reference for each
  capability the grant holds, across all granted permission sets. A capability that two granted
  sets include appears once. The list is sorted by `canonical_id` in byte order and does not say
  which permission set granted a capability. Unlike other references, `canonical_id` is always
  present, because every capability has one. Policies match tools to these canonical IDs (see
  [capability-based policy](../guides/token-exchange-gateway.md#capability-based-policy)).
- Optional `canonical_id` members and `grant.valid_until` are omitted when unset, never null. `grant.updated_at` preserves the stored RFC 3339 instant, including fractional seconds, so updates within one second remain distinct.
- Freshness: `max-age` is `floor(seconds until grant expiry)` capped at 60, or 60 without an
  expiry. The broker re-checks expiry before permitting. A consumer must measure `max-age` from
  the moment it sent the evaluation request, not from receipt of the response, so that network
  delay cannot extend a permit past its grant. ExtProc does this.
- Evaluation reads no provider session and never refreshes or returns a credential. A permit
  means the delegation covers the resource, not that a provider session exists.
- `subject_category` is `human` for a user and `agent` for an agent acting as itself. It is
  present on every permit and every delegation denial.

### Agent permit

For an agent-subject token, the evaluation checks the agent's own agent grant, the agent's
account link for the resource's service and the linked service account's ceiling. The permit has
no `subject`; the agent is `agent.id`, and `grant.version` names the grant revision:

```json
{"decision":true,"context":{
  "subject_category":"agent",
  "agent":{"id":"550e8400-e29b-41d4-a716-446655440000","canonical_id":"triage-bot"},
  "resource":{"service_id":"880e8400-e29b-41d4-a716-446655440010","canonical_id":"platform",
              "resource_uri":"https://mcp.platform.example.com/issues","scopes":["read"]},
  "grant":{"id":"aa0e8400-e29b-41d4-a716-446655440030","version":1,
           "updated_at":"2026-12-18T09:00:00Z"},
  "permission_sets":[{"id":"770e8400-e29b-41d4-a716-446655440001","canonical_id":"platform-reader",
    "services":[{"id":"880e8400-e29b-41d4-a716-446655440010","canonical_id":"platform",
                 "scopes":["read"]}]}],
  "granted_capabilities":[
    {"id":"660e8400-e29b-41d4-a716-446655440001","canonical_id":"platform-read"}]}}
```

The evaluation never reads the account's credential or status. An account whose stored JWT has
expired is permitted here and refused by the token exchange.

### Delegation denial

A grant that does not cover the resource is a decision, not an error:

```json
{"decision":false,"context":{
  "subject_category":"human",
  "reason_admin":{"code":"grant_missing"},
  "reason_user":{"consent_url":"https://broker.example.com/agents/550e8400-e29b-41d4-a716-446655440000"}}}
```

`code` is one of `grant_missing`, `grant_expired`, `grant_empty`,
`grant_permission_set_undeclared`, `grant_permission_set_missing`, `grant_service_omitted`,
`grant_service_requirement_excluded` or `grant_scope_intersection_empty`. Denials are
`Cache-Control: no-store`. The broker no longer returns `grant_service_definition_missing`: a
service that a grant includes is always defined by one of its capabilities. Clients may still
accept the value.

A grant that holds a capability its permission set no longer includes is denied with
`grant_permission_set_missing`. A grant that holds a capability the agent no longer declares is
denied with `grant_permission_set_undeclared`. Both carry the consent URL, so the user can consent
again.

### Agent denial

An agent-subject denial has no `reason_user`: nobody can consent for the agent, and only an
administrator can repair it.

```json
{"decision":false,"context":{"subject_category":"agent","reason_admin":{"code":"grant_missing"}}}
```

`code` is one of `grant_missing`, `grant_expired`, `grant_stale` (the saved selection no longer
matches the agent's declaration), the coverage codes `grant_empty`, `grant_service_omitted`,
`grant_service_requirement_excluded` and `grant_scope_intersection_empty`, `account_link_missing`,
`account_ceiling_exceeded` or `account_kind_unsupported`.

### Errors

Errors are never decisions. Every error is `Cache-Control: no-store` and uses the end-user
`ErrorResponse` body with a fixed message.

| Status | `error` | When |
|---|---|---|
| 400 | `invalid_request` | Malformed or oversized body, wrong `Content-Type`, missing or unsupported member, invalid or expired subject token, `context.agent` mismatch, unregistered resource |
| 401 | `unauthorized` | Missing, invalid or expired client assertion, or one without a `sub`; `WWW-Authenticate: Bearer`, with `error="invalid_token"` for an invalid credential |
| 403 | `forbidden` | The token-exchange caller policy rejects the gateway or resource |
| 500 | `server_error` | Configuration or dependency failure, such as a grant-repository outage |

## ExtProc consumer

The standalone ExtProc service can consume this endpoint before every policy decision. Enable it
with `grant_context.enabled` (see
[ExtProc grant context configuration](../configuration.md#extproc-grant-context-configuration)).
ExtProc caches only permits, for at most `min(max-age, max_staleness)` from the moment it sent the
request, and fails closed: a denial returns 403 with the consent URL, and a broker failure or an
expired permit returns 503. The denial carries no service, so only on the body path, where exchange
runs concurrently, does ExtProc add the service-scope `insufficient_scope` challenge from a matching
exchange `access_denied` ([incremental authorization guide](../guides/incremental-authorization.md#initial-challenge)). ExtProc requires a positive `max-age`: a permit with `max-age=0`, which the broker sends when less than one second of the grant remains, is an unusable response and also returns 503. ExtProc rechecks the original deadline before final forwarding, including after header-only exchange and body or batch policy evaluation, and before the approval gate. A body the approval gate grants is forwarded even if the permit expires during the gate's broker call, so a consumed one-time approval is never lost. Expiry returns `{"error":"service_unavailable","error_description":"grant context unavailable"}` without forwarding or re-resolution. OPA policies receive `input.context.principal`, `agent`, `resource`,
`grant`, `permission_sets` and `granted_capabilities` and can key on canonical IDs, for example
`input.context.permission_sets[_].canonical_id == "repo-reader"` or
`input.context.granted_capabilities[_].canonical_id == "repo-read"`. ExtProc treats a permit
without a non-empty, sorted and duplicate-free `granted_capabilities` list as unusable and returns
503. Without `grant_context.enabled`, OPA input has no `granted_capabilities`.

**Compatibility**: An older ExtProc ignores `granted_capabilities`, but an ExtProc that expects
it rejects every permit from a broker that does not send it. The
[capability-model upgrade runbook](../operations/capability-model-upgrade.md#upgrade-extproc-after-the-broker)
gives the upgrade order.

For new enabled-mode policies, `input.context.permission_sets` is canonical. Its service scopes
are raw contributions; use `input.context.resource.scopes` for the effective resource ceiling.
Both `granted_permission_sets` and `granted_permission_sets_available` remain available with
permit-derived values on both enabled paths. Neither OPA field is removed or deprecated here;
disabled-mode serialization is unchanged. [Issue #441](https://github.com/zalando-incubator/agentic-identity-broker/issues/441)
tracks a future separately approved, versioned policy-input contract, availability replacement
and migration. It does not authorize removal, and is separate from the exchange-response
field deprecation below.

### Permit-bound token reuse

With delegation enabled, the permit governs reuse of an exchange result. Its binding includes the permit principal and agent UUID, effective resource scope set (order and duplicates ignored) and grant-update instant (equivalent RFC 3339 offsets compare equal). Exchange response `principal` and `agent_id` must match the permit before any result claim. Mismatch or absence returns the terminal `503 service_unavailable` / `exchange result binding unavailable`, without approval creation, forwarding or an identity-repair retry. Approval identity remains exchange-derived under ADR 036 in both modes. An unbound successful result is atomically claimed once. Cache hits, singleflight followers and non-cacheable successes share that binding; no caller may rebind it.

A mismatched result is never forwarded. ExtProc deletes only its observed cache identity, preserves concurrent replacements even when token bytes repeat, and uses a compatible replacement if present. Otherwise it exchanges once more through the existing singleflight/breaker. Retry failure forwards nothing and never uses the removed/mismatched stale result. If another live permit already claimed the retry result, ExtProc returns `503` with `{"error":"service_unavailable","error_description":"exchange result binding unavailable"}` without another retry or competing-result deletion. Original permit deadlines still apply before policy and final forwarding.

Body requests validate binding after both concurrent calls and existing failure precedence, before buffering or Authorization mutation. Header-only validates after policy allows, against the evaluated permit. Disabled mode, cache TTL/defaults and the five-second exchange re-consent cooldown are unchanged.

This guarantees compatible result reuse, not upstream downscoping or exchange grant-version provenance. Concurrent evaluation and exchange can read different grant versions before first claim. Re-exchange can legitimately return the same broader token under a fresh identity when the provider session is unchanged. Only provider-session re-authorization demonstrates narrowed upstream capability.

### Resolution observability

ExtProc emits `extproc.grant_context.resolve` for each resolution and
`extproc.grant_context.evaluate` for each broker evaluation. Both use the `extproc` scope and
`token_exchange.operation=grant_resolution`. The resolver span records
`grant_context.cache=hit|miss`; a hit makes no evaluation call. Bounded outcome/detail pairs are
`success`/`none`, `authorization_denied`/`grant_context_denied`,
`infrastructure_error`/`grant_context_unavailable`, and `canceled`/`caller_canceled`.
Infrastructure failures set error status and `error.type` to `timeout`, `unavailable`,
`rejected`, or `invalid_response`. Grant denials are ordinary decisions, not span errors.

Server diagnostics use the same outcomes and cache values. Permit diagnostics are Debug;
denials are Info and unavailable context is Warn. Neither logs nor spans include subject tokens,
client assertions, grant context, requested resource URIs, or dependency error text.
Broker evaluation audit and perimeter access logs share the finalized actor, optional distinct
calling peer, and the trace ID returned in `traceresponse`.

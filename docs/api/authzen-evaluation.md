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
audit records as the calling peer. The selected token-exchange caller policy then authorizes it.
The default CEL expression (`token_exchange.authorization.cel.expression`) is unchanged, with
`request.grant_type = urn:ietf:params:oauth:grant-type:token-exchange`,
`request.resource = resource.id` and empty `request.scope`. CEL cannot distinguish evaluation from
an exchange without scope; policies must treat the empty scope deliberately.

With `token_exchange.authorization.type: opa`, a dedicated engine evaluates once after resolving
Service and attempting Agent/delegation resolution. The first post-Service failure is held unchanged,
with later resolution steps skipped; deny/fault hides it and only allow releases it. Invalid or
unregistered resources still return before policy. The input has `type: token_exchange`, verified
claims, authoritative Service, current loaded Agent labels, and all-or-nothing delegation members.
With `cel+opa`, the CEL expression is evaluated first, before the resource is resolved, and the OPA
policy only if CEL allows. A CEL rejection returns `403 forbidden`; an OPA denial returns the
[denial decision](#opa-caller-policy-denial-end-user-api-330).
See the [configuration example](../../examples/config/token-exchange-opa.yaml) and
[complete closed input and default-deny policy](../reference/token-exchange.md#opa-third-party-caller-policy).
`context.service.id` and its normalized `resource_uri` identify the resolved target even when
no delegation resolves. When present, `context.resource` matches that target and its `scopes`
are the effective ceiling. Raw request/envelope resource spellings are not target authorities.

Under unchanged state/revision, equal credentials/resource/empty scope give the same `input.context`
as exchange. Actual endpoint envelopes differ, and the broker sets `operation: evaluation` here and
`operation: exchange` for exchange. Use context-only policies for equal decisions; endpoint-aware
policies can intentionally diverge in either direction. Each allow authorizes only its operation,
never overrides the other's denial/fault. Consumers need both an unexpired permit and successful
compatible exchange; permits keep their original freshness (at most 60 seconds) after policy/label
updates, including a newly denying revision. No atomic label/revision snapshot or immediate
revocation is promised. Writes completed before each object lookup are visible; later racing writes
may affect only later requests. Managed policy/data follows bundle polling/admission; local bundles
require restart. Failed downloads or rejected revisions retain the previous admitted revision with
no new age cutoff. Admin Agent/Service label writers influence authorization; labels are not secrets
or automatic token claims. Policy/label changes do not automatically revoke issued tokens.

| Divergence | Required consumer behavior |
| --- | --- |
| Exchange allows, evaluation denies/fails | A token is not a delegation permit; do not forward without a valid permit. |
| Evaluation allows, exchange denies/fails | A permit does not override issuance denial/failure; do not forward. After an exchange failure (5xx), a still-valid cached token from an earlier allowed exchange may be served within its stale window; never after a denial. |

Both operations retain their own authority. Enabled ExtProc also enforces identity-compatible
exchange-result binding and its remaining local policy and approval controls.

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
  resolved from the verified subject token; no grant is read on mismatch. Type `cel` returns 400;
  with `opa` and `cel+opa`, the broker holds that failure and returns it only if OPA allows (deny/fault
  takes precedence).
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
### OPA caller-policy denial (End-User API 3.3.0)

OPA denial, with type `opa` or `cel+opa`, is a third decision variant, separate from consent denial.
It carries no grant details,
consent URL, permit context or `reason_user`, even when delegation resolution failed. Like every
denial it states `subject_category`, whose request was refused, but not which check refused it:

```http
HTTP/1.1 200 OK
Content-Type: application/json
Cache-Control: no-store
X-Request-ID: delegation-001

{"decision":false,"context":{"subject_category":"human","reason_admin":{"code":"client_policy_denied"}}}
```

A denial without consent recovery is valid only in two shapes: this variant, for either subject
category, and an [agent denial](#agent-denial). Other responses without consent recovery remain
invalid responses, not denials that consumers may silently accept.

An undefined/malformed decision (`opa_decision_invalid`), failed evaluation, timeout or cancellation
(`opa_evaluation_failed`) returns 503, not a decision or consent recovery:

```http
HTTP/1.1 503 Service Unavailable
Content-Type: application/json
Cache-Control: no-store
X-Request-ID: delegation-001

{"error":"server_error","message":"access evaluation failed"}
```

The diagnostic names distinguish fault categories internally; they are not public response fields.
The supplied approval by mjungsbluth at 2026-12-11T20:13:50Z covers these API outcomes, token
endpoint documentation, approval authorization and the ExtProc response:
[PR #726 approval comment](https://github.com/zalando-incubator/agentic-identity-broker/pull/726#issuecomment-7629785155).
Existing permit/consent-denial schemas, CEL statuses and request shapes are unchanged.

### Errors

Errors are never decisions. Every error is `Cache-Control: no-store` and uses the end-user
`ErrorResponse` body with a fixed message.

| Status | `error` | When |
|---|---|---|
| 400 | `invalid_request` | Malformed or oversized body, wrong `Content-Type`, missing or unsupported member, invalid or expired subject token, `context.agent` mismatch, unregistered resource |
| 401 | `unauthorized` | Missing, invalid or expired client assertion, or one without a `sub`; `WWW-Authenticate: Bearer`, with `error="invalid_token"` for an invalid credential |
| 403 | `forbidden` | The CEL caller policy rejects the gateway or resource (types `cel` and `cel+opa`) |
| 500 | `server_error` | Configuration or dependency failure, such as a grant-repository outage or a CEL evaluation error (OPA releases held resolution faults only on allow) |
| 503 | `server_error` | OPA caller policy has no valid decision or evaluation fails, times out or is canceled; message `access evaluation failed`, never a decision |

## ExtProc consumer

### Terminal caller-policy denial

**Coordinated compatibility:** use an ExtProc version that understands the End-User API 3.3.0
no-consent `client_policy_denied` variant when enabling broker OPA authorization with grant context.
Older consumers may reject it as `invalid_response`/503 rather than return the intended terminal
403. This is not a consent problem; opening a consent screen cannot override caller policy.

With `grant_context.enabled`, the exact broker `client_policy_denied` decision becomes a distinct,
uncached caller-policy denial, not consent denial or `invalid_response`. On both header-only and
body-bearing paths ExtProc returns this **downstream immediate response**, not a broker HTTP route:

```http
HTTP/1.1 403 Forbidden
Content-Type: application/json
Cache-Control: no-store

{"error":"access_denied","error_description":"privileged client authorization failed"}
```

It has no `error_uri`, `WWW-Authenticate`, consent URL or permit context. Denial takes precedence
over resolution/exchange errors and concurrent exchange success. It never borrows a concurrent
exchange consent link. There is no caching, local OPA evaluation, approval lookup/consume,
Authorization-header mutation, upstream forwarding or stale fallback after denial. The response is
the same for both subject categories; ExtProc logs the category. Other responses without consent
recovery, apart from an agent denial, still fail closed with 503. Consent-denial URL validation, permit freshness,
result binding and grant-context-disabled behavior remain unchanged.

### Permit and consent-denial handling

The standalone ExtProc service can consume this endpoint before every policy decision. Enable it
with `grant_context.enabled` (see
[ExtProc grant context configuration](../configuration.md#extproc-grant-context-configuration)).
ExtProc caches only permits, for at most `min(max-age, max_staleness)` from the moment it sent the
request, and fails closed: a consent denial returns 403 with the consent URL, and a broker failure or an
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

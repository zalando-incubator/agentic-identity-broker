# End-User API

The end-user API serves OAuth2 authorization, token, and metadata requests. The broker serves it on the end-user listener.

When token exchange is configured, it also serves the AuthZEN delegation PDP. See [AuthZEN Delegation Evaluation](authzen-evaluation.md).

## Activity

API version 2.4.0 adds `GET /api/me/activity`. A signed-in user reads the record of what happened to their own access. [`api/enduser/openapi.yaml`](../../api/enduser/openapi.yaml) is the authoritative contract.

This version returns one kind of entry: `consent.grant.revoked`. It shows that the user's grant for an agent was revoked. The entry stays after the grant is gone.

```http
GET /api/me/activity?limit=2 HTTP/1.1
Host: broker.example.com
```

```json
{
  "data": [
    {
      "id": "01a23640-191b-7c1e-9d2a-3f4b5c6d7e8f",
      "event": "consent.grant.revoked",
      "occurred_at": "2026-12-02T10:15:00.123456Z",
      "attributes": {
        "agent_id": "550e8400-e29b-41d4-a716-446655440000",
        "grant_id": "990e8400-e29b-41d4-a716-446655440020",
        "granted_permission_sets": [
          {"permission_set_id": "770e8400-e29b-41d4-a716-446655440001"}
        ],
        "references": [
          {"type": "agent", "id": "550e8400-e29b-41d4-a716-446655440000", "display_name": "Data Analysis Assistant"},
          {"type": "permission_set", "id": "770e8400-e29b-41d4-a716-446655440001", "display_name": "GitHub Read Access"},
          {"type": "service", "id": "880e8400-e29b-41d4-a716-446655440002", "display_name": "GitHub Production"}
        ]
      }
    }
  ]
}
```

### What an entry contains

| Member | Meaning |
| --- | --- |
| `id` | Stable identifier of the entry. |
| `event` | The kind of entry. Later versions add kinds. Show a generic entry for a kind that you do not know, or skip it. |
| `occurred_at` | The instant of the event in UTC. |
| `attributes` | Details that depend on `event`. A member is absent when the broker did not record it or could not validate it. |

For `consent.grant.revoked`, `attributes` can contain these members:

| Member | Meaning |
| --- | --- |
| `agent_id` | The agent that lost access. |
| `grant_id` | The revoked grant. The grant no longer exists. |
| `granted_permission_sets` | The permission sets that the grant held when it was revoked. Each element has a `permission_set_id`. |
| `references` | The names of the agent, the permission sets, and the services at the time of the event. |

A reference has a `type` (`agent`, `permission_set`, or `service`), an `id`, and a `display_name`. Select a reference by `type` and `id`. The position in the list has no meaning. An ID in the entry can have no reference. A `display_name` is plain text. Do not render it as markup.

An entry describes the past. A later rename or deletion of an agent, a permission set, or a service does not change it. To show the current state of an object, read that object from its own operation.

### Whose activity

The broker takes the user from the authenticated request only. The operation has no parameter that selects a user. A user gets only their own entries.

### Pages

The entries are ordered from the newest to the oldest.

- `limit` sets the maximum number of entries of a page. It is an integer from 1 to 100. The default is 50. Write it in decimal digits without a sign or leading zeros.
- `next_cursor` is present when older entries exist. Send its value as `cursor` to read the next page. When `next_cursor` is absent, you have the last page.
- A page that you read with a cursor can be empty. Then no older entries remain. Keep the entries that you show.
- A cursor is opaque. Do not read it or build it. You can change `limit` between pages.
- An entry that is stored while you read does not move the entries of later pages. The pages of one pass do not repeat or skip an older entry. An entry that is newer than your first page is not in that pass. Read again without `cursor` to get it.

```http
GET /api/me/activity?limit=2&cursor=AQAGYaP8SMlAAaI2RK5IeyyNPk9aa3yNng HTTP/1.1
Host: broker.example.com
```

### Errors

| Status | `message` | Cause |
| --- | --- | --- |
| `400` | `limit must be between 1 and 100` | `limit` is not an integer from 1 to 100 in the form above, is empty, or is repeated. |
| `400` | `cursor is not valid` | `cursor` is not a cursor of this operation, is empty, or is repeated. |
| `400` | `query parameter is not supported` | The request has a query parameter other than `limit` and `cursor`, or the query string cannot be decoded. |
| `401` | | The request has no authenticated user. |
| `404` | `activity is not available` | This deployment does not offer activity. |

An empty `data` list has two meanings:

- On the first page (a request without `cursor`), the user has no visible activity.
- On a page that you read with a cursor, no older entries remain. Keep the entries that you show.

A `404` means that the deployment does not offer activity. The operator offers it with [`domain_events.enabled`](../configuration.md).

The responses of this operation have `Cache-Control: no-store`. Do not store them in a shared cache.

## Authorization Redirect URIs

For an opaque Agent, an HTTPS callback registration may use `*` within one or more subdomain labels. A wildcard matches characters in one label only; it does not match a dot. Keep the public suffix and effective registrable domain literal. The scheme, port, path, and query must match the registration.

For example, an Agent may register `https://preview*.app-*.example.com/api/oidc/callback`. The request may use the concrete URI `https://preview-pr-123.app-test.example.com/api/oidc/callback`. The broker redirects only to that concrete request URI and preserves its `state`.

This wildcard rule applies only to opaque Agent callbacks. CIMD document web callbacks remain exact-match-only. Private-use callbacks remain byte-for-byte exact and retain their Agent allowlist requirements. Loopback HTTP port matching is unchanged.

## CIMD Client Authentication

In local or hybrid mode with CIMD enabled, a pre-registered CIMD client can authenticate at the token endpoint with `private_key_jwt`. The client signs a short-lived assertion with a key from its metadata document. The broker requires a fresh assertion for each authorization-code exchange and refresh request.

The assertion uses `RS256` or `ES256`, and its algorithm must match the client's metadata document. It must include `kid`, `jti`, `iss`, `sub`, `aud`, and `exp`. Both `iss` and `sub` must equal the CIMD URL. The `jti` is single-use per client.

For an authorization-code exchange, send the assertion fields with the existing grant fields:

```http
POST /oauth2/token HTTP/1.1
Content-Type: application/x-www-form-urlencoded

grant_type=authorization_code
&client_id=https%3A%2F%2Fchatgpt.com%2Foauth%2FEBkIgu5McFbd%2Fclient.json
&code=AUTHORIZATION_CODE
&redirect_uri=https%3A%2F%2Fchatgpt.com%2Fconnector%2Foauth%2FEBkIgu5McFbd
&code_verifier=PKCE_VERIFIER
&client_assertion_type=urn%3Aietf%3Aparams%3Aoauth%3Aclient-assertion-type%3Ajwt-bearer
&client_assertion=SIGNED_CLIENT_ASSERTION
```

For refresh, use `grant_type=refresh_token`, `refresh_token`, `client_id`, `client_assertion_type`, and a new `client_assertion`. Do not send `client_secret` or an `Authorization` header with an assertion.

Malformed parameter combinations return `400 invalid_request`. Authentication failures return `401 invalid_client` with a stable description. A document or key-set dependency failure returns `server_error`. A failed request does not consume an authorization code or rotate a refresh token.

See the [token endpoint contract](https://github.com/zalando-incubator/agentic-identity-broker/blob/main/specs/051-private-key-jwt-auth/contracts/token-endpoint.md) for the complete assertion profile and response rules.

## Human Impersonation Consent Recovery

In local mode, a privileged client can mint an agent token for an authorized human
subject through `POST /oauth2/token`. The broker checks whether consent is required after
the impersonation rule authorizes the request. The check matches local browser
`/oauth2/authorize`: the subject needs an active grant with current permission
sets, usable sessions for all included services, and satisfied mandatory service
requirements, including sessions and required scopes.

If consent is not ready, the request ends with the standard OAuth 2.0 token error
`400 invalid_grant`. The body `error_uri` points to the existing target-agent page:

```http
HTTP/1.1 400 Bad Request
Content-Type: application/json
Cache-Control: no-store

{"error":"invalid_grant","error_description":"User authorization is insufficient. Please re-consent.","error_uri":"https://broker.example.com/agents/550e8400-e29b-41d4-a716-446655440000"}
```

The consent page uses the target UUID, even if the request audience used its
`canonical_id`. The response has no `WWW-Authenticate` header. Repository failures
return `500 server_error` without a recovery URI. Browser authorization instead redirects
to consent with sealed JWE state. Neither response exposes grant details.
See the [token exchange reference](../reference/token-exchange.md#user-impersonation).

### Migrate from End-User API 1.x

The published `1.2.0` contract could mint a human impersonation token with an active agent-level grant while browser consent still required user action. End-User API `2.0.0` denies that request on the same `/oauth2/token` route. A missing or expired delegation also changes from `403 access_denied` to `400 invalid_grant`. Clients must treat `invalid_grant` with the consent `error_uri` as a request for browser action, not a transient token-endpoint error. Open the body URI for the authenticated subject. After the user completes consent or reconnects a service, retry the request. Existing third-party exchange and agent-subject clients need no request changes.

## Agent-Subject Token Exchange

In local mode, a privileged client can request a token for a registered agent acting for itself. The [canonical OpenAPI](../../api/enduser/openapi.yaml) defines the contract. Use the complete [agent-subject configuration](../../examples/config/impersonation-agent-subject.yaml) and [configuration reference](../configuration.md#subject-categories-and-self-agent-issuance).

Classification is rule-local. A raw string `sub` equal to the audience-selected target UUID is agent-category when the subject is signed and verified or, for an unsigned (`verification: none`) subject, when the rule is OPA-authorized or its CEL predicate binds `subject_token.sub`. Without that CEL binding an unsigned exact-target subject remains human and needs human eligibility and consent. On an OPA rule the policy is the only control on which agents a client may represent, so it must constrain `input.context.subject_token.sub`. A subject whose `sub` or extracted principal names another registered agent is also agent-category but always ineligible, when the subject is signed or, for an unsigned subject, when the rule is OPA-authorized or its CEL predicate binds `subject_token.sub`. Other subjects are human. There is no request category field. Aliases and alternate UUID spellings never select agent issuance. The target must exist, and existing scope limits still apply. Every credential validation, principal extraction and the rule's authorization must succeed. The actor and client assertion always require signatures.

| `allowed_subject_categories` | Human | Exact-target agent subject |
| --- | --- | --- |
| Omitted or `[human]` | Consent required | Ineligible, even with same-text human delegation |
| `[agent]` | Ineligible | No human consent required |
| `[human, agent]` (either order) | Consent required | No human consent required |

Category-ineligible rules fall through. A human consent failure is terminal, with the `invalid_grant` recovery `error_uri` described above; no automatic agent retry is allowed. An unsigned-subject rule may list `agent`; it permits consent-free self-agent issuance only if the subject's raw `sub` equals the target UUID and the rule is OPA-authorized or its CEL predicate binds `subject_token.sub`.

### Policy decisions

API version 2.2.0 documents policy decisions on `POST /oauth2/token`, whose requests and responses are unchanged, and adds [`GET /ready`](#health-and-readiness).

Each impersonation rule selects a CEL predicate or an operator-managed Open Policy Agent (OPA) policy (`authorization.type`). Selecting OPA never replaces credential validation, subject-category eligibility, cross-agent rejection, human consent, scope checks, or local minting. A rule's policy either allows the request or explicitly denies it. An explicit denial makes the rule not match, and later rules are evaluated in order; if none matches and this denial is the selected failure, the response is `403 access_denied` (`token exchange is not authorized`) without `error_uri`. An earlier rule's subject-category rejection has the same precedence and is selected instead (`impersonation not permitted`). A policy that cannot produce a valid allow or deny decision, an evaluation error, or a timeout stops rule evaluation; later rules are not tried and no token is issued:

```http
HTTP/1.1 500 Internal Server Error
Content-Type: application/json

{"error":"server_error","error_description":"internal server error during token exchange"}
```

Policy-produced text is never returned. Request headers, including identity-looking headers, never replace the validated client, actor, or subject credentials that a policy evaluates. Caller cancellation stops authorization without issuance or later-rule fallback; a disconnected client receives no response. Policy updates apply to subsequent requests only; issued tokens are not revoked. See the [OPA policy reference](../reference/token-exchange.md#opa-impersonation-policies).

### Request and signed response

This example uses registered target `research-agent` with UUID `550e8400-e29b-41d4-a716-446655440000`. Its rule explicitly allows `agent` and authorizes `gateway-prod`, `research-runner` and the target UUID in CEL. The three markers below represent externally signed ES256 credentials with issuer `https://idp.example.com`, audience `https://broker.example.com/impersonation` and valid lifetimes. Their subjects are respectively the gateway, runner and target UUID. Line breaks in the form body are for display only.

```http
POST /oauth2/token HTTP/1.1
Host: broker.example.com
Content-Type: application/x-www-form-urlencoded
Accept: application/json

grant_type=urn:ietf:params:oauth:grant-type:token-exchange
&audience=https%3A%2F%2Fbroker.example.com%2Fimpersonation%2Fresearch-agent
&client_assertion_type=urn:ietf:params:oauth:client-assertion-type:jwt-bearer
&client_assertion=SYNTHETIC_CLIENT_JWS
&actor_token_type=urn:ietf:params:oauth:token-type:jwt
&actor_token=SYNTHETIC_ACTOR_JWS
&subject_token_type=urn:ietf:params:oauth:token-type:jwt
&subject_token=SYNTHETIC_AGENT_JWS

HTTP/1.1 200 OK
Content-Type: application/json
Cache-Control: no-store
Pragma: no-cache

{"access_token":"SYNTHETIC_BROKER_AGENT_JWS","token_type":"Bearer","issued_token_type":"urn:ietf:params:oauth:token-type:access_token","expires_in":3600}
```

Decoded access-token claims (authorization-relevant excerpt; normal `jti` may also be present):

```json
{
  "iss": "https://broker.example.com",
  "sub": "550e8400-e29b-41d4-a716-446655440000",
  "agent_id": "550e8400-e29b-41d4-a716-446655440000",
  "aud": "https://policy.example.com",
  "scope": "",
  "iat": 1793005200,
  "exp": 1793008800,
  "act": {"iss": "https://idp.example.com", "sub": "research-runner"}
}
```

The broker creates no human grant/session and initiates no consent interaction. It retains `act`, even if actor and subject identities happen to be equal. Reserved `sub` and `agent_id` cannot be overridden by local policy. No category claim is added. Subject email extraction is skipped and no credential-derived email is supplied; output email remains policy-owned. Issuer, signing, lifetime, scope and audience policy keep their normal semantics.

### Denials

If no rule accepts the category (including signed exact-target equality on a human-only rule with or without a grant), the response is the generic existing envelope, without consent recovery:

```http
HTTP/1.1 403 Forbidden
Content-Type: application/json

{"error":"access_denied","error_description":"impersonation not permitted"}
```

For an otherwise valid third-party exchange using the issued token as `subject_token`, resource `https://api.thirdparty.example.com`, and a fresh valid third-party client assertion, default detection rejects before agent extraction, authorization or human grant/session/provider access. A matching compliant override has the same result:

```http
HTTP/1.1 403 Forbidden
Content-Type: application/json

{"error":"access_denied","error_description":"agent-subject tokens cannot be exchanged for third-party service tokens"}
```

There is no `error_uri`: human consent cannot recover this denial. Default detection is the guarded equality of `sub` and `agent_id`; it applies regardless of issuer or issuance date. Runtime detection errors, timeouts and dynamic non-boolean output instead return `500 server_error`, also without `error_uri` or human-state access. A configured detector fully replaces the default. Operators must retain broker agent-token matching; a non-matching override that references `sub` (a detector without `subject_token.sub`, such as `false`, fails startup) removes categorical rejection and same-text human-credential isolation. Existing checks may then consult human grants/sessions or return consent errors; this is not support for third-party agent identity or guaranteed exchange success.

See the [exchange concepts](../concepts/token-exchange.md#agent-subject-boundary), [diagnostic reference](../reference/token-exchange.md#agent-subject-boundary), and [detector example](../../examples/config/token-exchange.yaml).

### Approval endpoints

The same detector guards the approval endpoints that authenticate a subject token (ADR 045 decision 6a). An agent-subject token presented to `POST /api/approvals` or `POST /api/approvals/{id}/consume` is rejected before any approval is read or written:

```http
HTTP/1.1 403 Forbidden
Content-Type: application/json

{"error":"forbidden","message":"agent-subject tokens cannot authenticate approval requests"}
```

A detection failure returns `503 service_unavailable`. `GET /api/approvals` authenticates only the client assertion and is unaffected.

The [configuration reference](../configuration.md#subject-categories-and-self-agent-issuance), [concepts](../concepts/token-exchange.md#agent-subject-boundary), [field reference](../reference/token-exchange.md#agent-subject-boundary) and [example configurations](https://github.com/zalando-incubator/agentic-identity-broker/blob/main/examples/config/README.md#impersonation-agent-subjectyaml--signed-self-agent-issuance) describe the same contract.
## Health and Readiness

`GET /health` reports liveness, and `GET /ready` reports whether the server should receive traffic. Neither requires authentication, and both return the same body. `/ready` returns `503` with `"status": "starting"` until startup work that finishes after the server begins serving is done. With an `impersonation.opa` engine that loads managed bundles, that work is admitting the first policy revision. If no revision is admitted within `impersonation.opa.startup_timeout`, the broker exits. A local bundle (`policy.path`) is admitted before the server starts. Point readiness probes at `/ready` and liveness probes at `/health`.

## Incremental Service Authorization

API version 2.1.0 adds Virtual Service Scopes, `<public URL>/sessions/<canonical-id-or-UUID>`. The [incremental authorization guide](../guides/incremental-authorization.md) describes the flows, and [`api/enduser/openapi.yaml`](../../api/enduser/openapi.yaml) is the authoritative contract.

- `GET /oauth2/authorize` accepts virtual scopes. They are exempt from the agent's `allowed_scopes` and make each named service required for that request. Malformed, unknown or ineligible service scopes redirect with `invalid_scope`. An unsatisfied service redirects to consent; unverifiable usability of a selected service redirects with `temporarily_unavailable`. A service the grant does not select redirects to consent even when its usability is unverifiable. After Save, the server-built continuation carries the same `session_token`, which the endpoint revalidates before issuing a code or redirecting upstream. Empty or repeated `session_token` values, or forged, malformed, expired or request/principal/agent-mismatched context, return `302 access_denied` with `authorization session is invalid or expired`; a valid JWE with reassigned binding returns `302 invalid_scope` with `requested service scope is not permitted`. Redirect validation runs first; errors use only the registered callback and request state (omitted if absent), never forwarding JWE or PKCE material.
- Consent agent-detail (`GET /api/consent/agents/{agent-id}`) and grant submission (`POST /api/consent/agents/{agent-id}/grants`) reject empty or repeated `session_token` query values with `400 invalid_token`, before grant mutation. Only an absent parameter denotes standalone consent management; malformed, expired and mismatched tokens retain their existing errors.
- `GET /api/consent/agents/{agent-id}` always returns `requested_service_ids` and `requested_service_coverage`. Coverage lists the service's display name and optional icon, its required scopes, baseline usability and every covering permission set with its supplied required scopes and usability (`usable`, `missing`, `unusable` or `unavailable`). A covering permission set is one the service's coverage accepts as the only selection; a set whose scopes leave nothing under the agent's requirement is not listed.
- `POST /api/consent/agents/{agent-id}/grants` returns `400 requested service not satisfied` without writing the grant when a requested service is not selected, lacks required-scope coverage or has no usable session.
- `POST /oauth2/token`: recoverable token-exchange errors include `scope` when the agent may request the service. Local responses and JWT `scope` claims include granted virtual scopes. Refresh never widens: adding a scope returns `invalid_scope`. Narrowing applies to the access token only; the refresh token keeps its original scope. A virtual scope the refresh names is checked again: one that is no longer satisfied returns `invalid_scope`, and unverifiable usability of a selected service returns `server_error`. A named service the grant no longer selects returns `invalid_scope` even when its usability is unverifiable. None of these rotate the refresh token. Proxy refresh validates broker-prefixed syntax, current service existence and agent eligibility before forwarding: `400 invalid_scope` (`requested service scope is not permitted`) or lookup-failure `500 server_error` makes no upstream call. Valid virtual scopes are removed; ordinary-only requests add no lookup, and upstream response/rotation remain unchanged. No session-usability or grant-coverage check runs.
- `POST /oauth2/token` impersonation (local mode): virtual scopes are exempt from the target's `allowed_scopes`. After the human consent check, a human subject's virtual scope must name an existing, eligible service covered by the subject's grant; otherwise `400 invalid_scope`, or `500 server_error` when lookup or usability cannot be verified. A covered service without a usable session fails the consent check first, with `400 invalid_grant` and the consent `error_uri`. An agent subject with a virtual scope returns `400 invalid_scope` (`service scopes require a user authorization`).
- `GET /api/third-party/sessions/{service}` returns the service, the caller's session (or `null`) and the caller's dependent agents for a canonical ID or UUID, and `404` for an unknown service.

## Capability Selection

API version 2.5.0 lets users choose individual capabilities of a permission set. Every change is additive, so a 2.4.0 client keeps working. [`api/enduser/openapi.yaml`](../../api/enduser/openapi.yaml) is the authoritative contract.

### Agent detail

`GET /api/consent/agents/{agent-id}` adds:

- `consent_granularity`: `services` or `capabilities`. It selects the consent screen. `services` shows the per-service screen. `capabilities` shows Read-only mode, the Read-only and Full presets and capability checkboxes. It does not change what a grant means.
- `permission_sets[].capabilities[]`: the capabilities the agent may request in that set, in the set's order. Each entry has `id`, `name`, `description`, `read_only`, `requirement_type` (effective for this agent: mandatory if the set or the agent's entry says so), `group` (`id`, `name`) and `service_ids`. A capability that needs a service outside the agent's service requirements is not listed. Full means all listed capabilities.
- `permission_sets[].read_only_preset[]`: the capability IDs of the set's Read-only preset, in the set's order: the listed capabilities that are read-only or mandatory. Read-only mode applies it.
- `permission_sets[].required_service_ids[]`: the services that a capability selection for the set must keep a capability for: those the agent's mandatory service requirements name and a listed capability needs. A selection without one returns `400 invalid capability selection`.
- `requested_service_coverage[].covering_permission_sets[].covering_capabilities[]`: the offered capabilities of that set that need the requested service, each with `capability_id` and the `supplied_required_scopes` it contributes.
- `services` for an agent without service requirements: the services its permission sets' capabilities need, so the consent screen can offer their logins. Such a service is `mandatory` when a mandatory set needs it, and `optional` otherwise, matching `service_requirements`; `requiredScopes` are the scopes those capabilities need. Before 2.5.0 the list was empty for these agents.

`permission_set.service_scopes` is unchanged. It is a projection of the same capabilities, kept for the per-service screen.

### Grant request

Each value of `granted_permission_sets` in `POST /api/consent/agents/{agent-id}/grants` takes one of these forms:

| Form | Value | Stored as |
|---|---|---|
| Included services | `["<service-id>", ...]` | The capabilities whose services are all included, as a fixed list. Never an intent. |
| Full | `{"intent": "full"}` | Full intent: every capability the agent's entry lists, within its service requirements, now and after later changes. |
| Read-only | `{"intent": "read_only"}` | Read-only intent: the read-only capabilities among those, now and after later changes. When a write capability is mandatory for the agent, the request returns `409 read-only intent conflict` and leaves the grant unchanged; send the Read-only preset (read-only and mandatory capabilities) as `granted_capability_ids` instead. |
| Selected capabilities | `{"granted_capability_ids": ["<capability-id>", ...]}` | A fixed list, or Full intent when it equals every offered capability. |

```http
POST /api/consent/agents/550e8400-e29b-41d4-a716-446655440000/grants HTTP/1.1
Content-Type: application/json

{
  "granted_permission_sets": {
    "770e8400-e29b-41d4-a716-446655440001": {
      "granted_capability_ids": [
        "9a7e0000-0000-4000-8000-000000000001",
        "9a7e0000-0000-4000-8000-000000000004",
        "9a7e0000-0000-4000-8000-000000000007"
      ]
    }
  }
}
```

- All values of one request use one form, array or object. Both are accepted for agents of either Consent Granularity.
- A Full intent grant picks up capabilities that an operator later adds to the agent's entry, or to the set when the agent's entry lists none, without new consent. A Read-only intent grant picks up only read-only ones. A fixed list picks up none.
- Read-only intent never grants a write capability, even when every offered capability is read-only at approval. If a write capability becomes mandatory for the agent later, the agent cannot use the delegation until the user approves again.
- The included-service form never stores an intent, even when it includes every service. A user who wants later capabilities approves again on the capability screen.
- An optional set without a key is not granted. The empty-object and empty-array revoke behavior is unchanged.

### Grant response

`GET` and `POST /api/consent/agents/{agent-id}/grants` return `capability_selections`, the authoritative view of a grant. Each key is a granted permission set ID:

```json
"capability_selections": {
  "770e8400-e29b-41d4-a716-446655440001": {
    "intent": "read_only",
    "resolved_capability_ids": [
      "9a7e0000-0000-4000-8000-000000000001", "9a7e0000-0000-4000-8000-000000000002",
      "9a7e0000-0000-4000-8000-000000000004", "9a7e0000-0000-4000-8000-000000000007"
    ]
  }
}
```

`intent` is `full` or `read_only` when the set holds that intent, and absent for a fixed list. `resolved_capability_ids` lists the capabilities the grant holds now, with the intent resolved. To keep an intent, send the `intent` back; sending these IDs back stores a fixed list, or Full intent only while they still equal every offered capability. `granted_permission_sets` keeps its meaning: the services of the granted capabilities per set.

`reconsent_required` is `true` when the grant authorizes nothing until the user approves again: it names a permission set or capability the agent no longer declares, a capability that no longer exists or that its set no longer includes, or it lacks a capability that is now mandatory for the agent.

### Errors

| Condition | Status | `error` |
|---|---|---|
| The request mixes arrays and objects; an object has both, neither or an unknown member; `intent` is neither `full` nor `read_only` | `400` | `invalid request` |
| A selection is empty, repeats a capability, or contains a capability that is not offered | `400` | `invalid capability selection` |
| A selection leaves out every capability of the set that needs a service the agent's service requirements make mandatory | `400` | `invalid capability selection` |
| A selection omits a capability mandatory for the agent, for example because the consent screen was opened before the operator made it mandatory | `409` | `capability selection conflict` |
| `{"intent": "read_only"}` for a set in which a write capability is mandatory for the agent | `409` | `read-only intent conflict` |

The message names the permission set and the capability, or the mandatory service. The grant is unchanged. After a `409`, reload the agent detail and ask the user again.

```http
HTTP/1.1 400 Bad Request
Content-Type: application/json

{
  "error": "invalid capability selection",
  "message": "permission set 770e8400-e29b-41d4-a716-446655440001: capability 9a7e0000-0000-4000-8000-000000000001 is not offered"
}
```

A selection that omits a mandatory capability was usually built on a page opened before the operator made the capability mandatory:

```http
HTTP/1.1 409 Conflict
Content-Type: application/json

{
  "error": "capability selection conflict",
  "message": "permission set 770e8400-e29b-41d4-a716-446655440001: mandatory capability 9a7e0000-0000-4000-8000-000000000001 is not selected"
}
```

The token-exchange response, the AuthZEN permit and policy input are unchanged. The permit's `granted_capabilities` lists the resolved capabilities of a Full intent set.

## Service Icons

The approved icon contract extends existing service, consent, and session JSON responses.
The [Admin OpenAPI](../../api/admin/openapi.yaml) and [end-user OpenAPI](../../api/enduser/openapi.yaml) are canonical.
No new runtime configuration, image deployment, or image endpoint is required.

### Fields and access boundaries

| API representation | Optional field | Source |
| --- | --- | --- |
| Admin service create/update input | `icon_svg` | Operator-supplied SVG document |
| Admin service create/update/detail/list response | `icon_svg` | Exact accepted source |
| Consent `data.services[]` (`ServiceRequirementForUser`) | `iconSvg` | Current service source |
| Session summary (`UserSessionSummary`) | `service_icon_svg` | Current service source, not a session snapshot |
| Session details (`SessionStatus`) | Inherited `service_icon_svg` | Same current service projection |

Admin requests retain the existing trusted-proxy boundary.
The proxy must authenticate the caller and enforce administrator privilege before it forwards a request.
The broker does not identify administrators. The icon feature adds no broker-side Admin authentication requirement.
The examples use the configured proxy principal header, `X-Remote-User`.

Consent and session routes retain principal authentication, ownership checks, and existing error envelopes.
Unauthenticated requests return the route's existing `401` response without SVG bytes.
Existing JSON caching rules remain unchanged. The feature adds no public or shared cache.

Consent icons follow the existing filtering of `data.services`.
Permission-set service rows reuse that metadata, rather than additional SVG copies on scope records.
The feature adds no service catalog. Service icons do not use a remote URL fallback.

### Create, replace, preserve, and clear

| `icon_svg` input | Create | Otherwise valid full-service PUT |
| --- | --- | --- |
| Omitted | No icon | Preserve the current icon |
| `null` | No icon | Clear the current icon |
| Permitted string | Store exact source | Replace with exact source |

An empty or whitespace-only string is invalid, not a clear operation.
A number, object, array, URL, path, or data URI is also invalid.
The server omits absent source from responses. It returns configured source exactly after JSON decoding, without normalization or sanitization.

This example creates Atlas Files with original SVG artwork:

```http
POST /api/services HTTP/1.1
Host: admin.broker.example.com
X-Remote-User: olivia@example.com
Content-Type: application/json

{
  "display_name": "Atlas Files",
  "client_id": "atlas-broker-public",
  "token_endpoint_auth_method": "none",
  "issuer_uri": "https://atlas.example.com",
  "discovery": {"enable_discovery": false},
  "endpoints": {
    "authorize_endpoint": "https://atlas.example.com/authorize",
    "token_endpoint": "https://atlas.example.com/token"
  },
  "scopes": [{"scope_value": "files.read", "description": "Read files"}],
  "icon_svg": "<svg xmlns=\"http://www.w3.org/2000/svg\" viewBox=\"0 0 24 24\"><path fill=\"currentColor\" d=\"M4 4h16v16H4z\"/></svg>"
}
```

Creation returns `201 Created` and the direct service object, without a `data` envelope.
`GET /api/services/{service-id}` returns the same `icon_svg` value.
`GET /api/services` returns a direct array whose configured service entries include that value.
The following response excerpt omits unrelated service properties:

```json
{
  "id": "880e8400-e29b-41d4-a716-446655440010",
  "display_name": "Atlas Files",
  "icon_svg": "<svg xmlns=\"http://www.w3.org/2000/svg\" viewBox=\"0 0 24 24\"><path fill=\"currentColor\" d=\"M4 4h16v16H4z\"/></svg>"
}
```

An icon update still uses a complete, valid full-service replacement, not a partial PATCH.
Send `PUT /api/services/880e8400-e29b-41d4-a716-446655440010` with the headers and body fields from the POST example.
Replace `icon_svg` with the following value:

```xml
<svg xmlns="http://www.w3.org/2000/svg" viewBox="0 0 24 24"><circle fill="currentColor" cx="12" cy="12" r="8"/></svg>
```

A successful update returns `200 OK`, the current strong service `ETag`, and the exact replacement source.
For preservation, send the same full body without `icon_svg`.
For clearing, send the same full body with `"icon_svg": null`.
The clear response omits `icon_svg`.

Existing service row-version checks still apply. A concurrent modification returns `409 Conflict` without partial changes.
Changing only the icon does not require `If-Match` when `protected_resources` is omitted or null.
An explicit `protected_resources` array still replaces that set and requires the current strong service ETag in `If-Match`.
That operation retains `428` for a missing precondition and `412` for a stale precondition.
Existing not-found and authorization behavior remains unchanged.

### Validation and image-only rendering

Non-null source must be valid UTF-8 and contain 1–65,536 bytes after JSON decoding.
The limit measures bytes, not Unicode characters or JSON escape length.
OpenAPI character-length keywords cannot enforce this byte limit or the XML rules.

The upload checks require these properties:

- One root `svg` in `http://www.w3.org/2000/svg`, properly nested elements, and no trailing non-whitespace content
- Strict, well-formed XML without duplicate attributes or unknown entity references
- At most one pre-root SVG DOCTYPE, optionally with an external PUBLIC or SYSTEM identifier, without an internal subset
- No entity declarations, other XML directives, or processing instructions except one initial UTF-8 XML declaration
- No `script`, `a`, or `foreignObject` element local names, ASCII case-insensitively in every namespace
- No attribute local names that start with `on`, ASCII case-insensitively, including namespaced forms
- No decoded attribute value with a leading `javascript:` or `vbscript:` scheme after ASCII control/space removal and ASCII-insensitive comparison

Ordinary comments, harmless metadata, namespace aliases, and visual features remain permitted.
Styles, text, effects, local reuse, embedded media, and declarative visual animation do not require manual simplification.
Missing references, duplicate IDs, unusual geometry, and browser-ignored values are rendering concerns, not automatic upload errors.
These named checks do not certify all CSS, references, animated values, or arbitrary document safety.
The byte limit is not a browser CPU, memory, filter-cost, or animation-lifetime budget.

Invalid input returns the existing Admin `400` validation envelope without echoing the document, for example:

```http
HTTP/1.1 400 Bad Request
Content-Type: application/json

{"error":"validation failed","message":"icon_svg contains prohibited content"}
```

Malformed and oversized documents use the same validation envelope.
Validation fails before discovery, credential changes, or persistence. No service properties change, even if the request also changes credentials or metadata.
The broker never resolves a DTD, installs an external resolver or custom entity table, or fetches icon references.

**Render source only as an image.** URI-encode the exact source into `data:image/svg+xml;charset=utf-8,...` and use an `<img>` with empty alt text.
Do not insert SVG markup into the page DOM or use object, embed, iframe, or document delivery.
External references can remain in accepted source. Browser SVG image mode prevents their loads.
Authenticated JSON controls receipt of bytes, not arbitrary reuse by an authorized client who copies them.

### Consent and session integration

`GET /api/consent/agents/{agent-id}` returns the configured source beside the existing service ID and name.
This response excerpt omits unrelated agent properties:

```json
{
  "data": {
    "services": [{
      "serviceId": "880e8400-e29b-41d4-a716-446655440010",
      "serviceName": "Atlas Files",
      "iconSvg": "<svg xmlns=\"http://www.w3.org/2000/svg\" viewBox=\"0 0 24 24\"><circle fill=\"currentColor\" cx=\"12\" cy=\"12\" r=\"8\"/></svg>",
      "requirementType": "mandatory",
      "requiredScopes": [{"name": "files.read", "description": "Read files"}],
      "connectionStatus": "connected"
    }]
  }
}
```

Session list, detail, and refresh responses use the same current service metadata:

| Operation | Field location |
| --- | --- |
| `GET /api/third-party/sessions` | `data.sessions[].service_icon_svg` |
| `GET /api/third-party/{serviceId}/session` | `data.session.service_icon_svg`, inherited through `SessionStatus` |
| `POST /api/third-party/{serviceId}/session/refresh` | `data.service_icon_svg` in the returned summary |

This session list excerpt shows the source after the replacement:

```json
{
  "data": {
    "sessions": [{
      "id": "990e8400-e29b-41d4-a716-446655440020",
      "service_id": "880e8400-e29b-41d4-a716-446655440010",
      "service_display_name": "Atlas Files",
      "service_icon_svg": "<svg xmlns=\"http://www.w3.org/2000/svg\" viewBox=\"0 0 24 24\"><circle fill=\"currentColor\" cx=\"12\" cy=\"12\" r=\"8\"/></svg>"
    }]
  }
}
```

After clearing, fresh responses omit `iconSvg` and `service_icon_svg` from those same objects.
Clients accept omission or null and replace their previous icon metadata, rather than merge stale source back into the view.
Existing refresh and cache lifetimes remain unchanged. Fresh source replaces the prior image, and changed source retries a failed image without a full page reload.
Absent or broken images retain each view's original fallback, visible service name, and working consent, connection, refresh, and termination controls.
The icon adds no keyboard stop or duplicate service announcement.

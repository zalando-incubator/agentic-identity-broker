# End-User API

The end-user API serves OAuth2 authorization, token, and metadata requests. The broker serves it on the end-user listener.

When token exchange is configured, it also serves the AuthZEN delegation PDP. See [AuthZEN Delegation Evaluation](authzen-evaluation.md).

## Third-party caller policy (End-User API 3.3.0)

Third-party `POST /oauth2/token`, AuthZEN evaluation and approval create/sync select one caller
policy with `token_exchange.authorization.type`: CEL by default, a dedicated OPA engine, or both with
`cel+opa`.
This does not change impersonation policy ownership, credential verification, claim extraction,
request shapes, Admin API or the third-party token response.

For OPA exchange, an unregistered resource returns `invalid_target` before policy. After Service
resolution, the broker attempts Agent/delegation resolution, holds the first failure unchanged and
skips later resolution steps, then evaluates once. Deny returns the following response regardless
of grant state; it has no `error_uri` or scope hint:

```http
HTTP/1.1 403 Forbidden
Content-Type: application/json
Cache-Control: no-store

{"error":"access_denied","error_description":"privileged client authorization failed"}
```

Only allow releases the original Agent/grant/coverage error (including its recovery URI); allow
never bypasses delegation, session usability or later exchange checks. Undefined/malformed decisions,
evaluation failures, timeouts and cancellation return `500 server_error`, with no policy-produced
text or consent recovery. CEL ordering and non-OPA statuses remain unchanged.

With `cel+opa`, CEL is evaluated first, before the resource is resolved. A CEL rejection returns
`403 access_denied` with `token exchange is not authorized` (for an agent subject,
`privileged client authorization denied by CEL policy`), also for an unregistered resource, and
OPA is not evaluated. If CEL allows, the OPA behavior above applies. See
[the responses by stage](../reference/token-exchange.md#cel-and-opa-together).

[AuthZEN guidance](authzen-evaluation.md#opa-caller-policy-denial-end-user-api-330) describes the
HTTP 200 denial variant of an OPA denial and HTTP 503 faults. Evaluation and exchange can intentionally
differ when policies use their actual endpoint envelopes. Each decision authorizes only its own
operation; ExtProc requires both a valid permit and successful compatible exchange. Its terminal
403 caller-policy denial is a downstream immediate response, not a broker route. See also
[approval authentication](approval-endpoints.md#authentication) and the
[configuration overlay](../../examples/config/token-exchange-opa.yaml).

For example, the default-deny [bundled-governance policy](../reference/token-exchange.md#default-deny-governance-policy)
allows a trusted gateway accessing a production Service only when the loaded Agent's application
label selects an approved record in `data.cmdb.applications`. Changing that record to blocked in
a newly admitted bundle gives the 403 above, even if the user's grant is missing. Restoring
policy approval without restoring the grant instead releases the existing consent error:

```http
HTTP/1.1 403 Forbidden
Content-Type: application/json
Cache-Control: no-store
Pragma: no-cache

{"error":"access_denied","error_description":"user has not granted permission for this agent to access the requested service","error_uri":"https://broker.example.com/agents/550e8400-e29b-41d4-a716-446655440000"}
```

Both responses deny issuance, but only the second offers consent recovery. An allow still needs
a usable provider session. Policy faults instead return a non-recoverable server error:

```http
HTTP/1.1 500 Internal Server Error
Content-Type: application/json
Cache-Control: no-store
Pragma: no-cache

{"error":"server_error","error_description":"internal server error during token exchange"}
```

See the [complete closed policy input](../reference/token-exchange.md#closed-policy-input),
[operation authority and parity](../reference/token-exchange.md#exchangeevaluation-authority-and-parity)
and [coordinated ExtProc compatibility](../reference/token-exchange.md#coordinated-extproc-compatibility).
A permit may remain reusable until its original expiry (at most 60 seconds) after a denying
policy/label change; neither update automatically revokes issued tokens. Existing
permit/consent-denial schemas and request shapes are preserved in
[the canonical OpenAPI 3.3.0](../../api/enduser/openapi.yaml).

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

Classification is rule-local. A raw string `sub` equal to the audience-selected target UUID is agent-category when the subject is signed and verified or, for an unsigned (`verification: none`) subject, when the rule has type `opa` or its CEL predicate binds `subject_token.sub`. Without that CEL binding an unsigned exact-target subject remains human and needs human eligibility and consent. On a rule with type `opa` the policy is the only control on which agents a client may represent, so it must constrain `input.context.subject_token.sub`. A subject whose `sub` or extracted principal names another registered agent is also agent-category but always ineligible, when the subject is signed or, for an unsigned subject, when the rule has type `opa` or its CEL predicate binds `subject_token.sub`. Other subjects are human. There is no request category field. Aliases and alternate UUID spellings never select agent issuance. The target must exist, and existing scope limits still apply. Every credential validation, principal extraction and the rule's authorization must succeed. The actor and client assertion always require signatures.

| `allowed_subject_categories` | Human | Exact-target agent subject |
| --- | --- | --- |
| Omitted or `[human]` | Consent required | Ineligible, even with same-text human delegation |
| `[agent]` | Ineligible | No human consent required |
| `[human, agent]` (either order) | Consent required | No human consent required |

Category-ineligible rules fall through. A human consent failure is terminal, with the `invalid_grant` recovery `error_uri` described above; no automatic agent retry is allowed. An unsigned-subject rule may list `agent`; it permits consent-free self-agent issuance only if the subject's raw `sub` equals the target UUID and the rule has type `opa` or its CEL predicate binds `subject_token.sub`.

### Policy decisions

API version 2.2.0 documents policy decisions on `POST /oauth2/token`, whose requests and responses are unchanged, and adds [`GET /ready`](#health-and-readiness).

Each impersonation rule selects a CEL predicate, an operator-managed Open Policy Agent (OPA) policy, or both (`authorization.type`: `cel`, `opa` or `cel+opa`). With `cel+opa` the CEL predicate is evaluated first, the OPA policy only if the predicate is true, and both must allow. Selecting OPA never replaces credential validation, subject-category eligibility, cross-agent rejection, human consent, scope checks, or local minting. A rule's policy either allows the request or explicitly denies it. An explicit denial makes the rule not match, and later rules are evaluated in order; if none matches and this denial is the selected failure, the response is `403 access_denied` (`token exchange is not authorized`) without `error_uri`. An earlier rule's subject-category rejection has the same precedence and is selected instead (`impersonation not permitted`). A policy that cannot produce a valid allow or deny decision, an evaluation error, or a timeout stops rule evaluation; later rules are not tried and no token is issued:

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

### Agent-subject token exchange

API version 3.1.0 lets an agent exchange the issued token, or a `client_credentials` self token, for the token of the service account an administrator linked to it. Default detection recognizes the token, and the broker checks, in this order: the agent's own agent grant exists and has not expired; it still matches the agent's declaration; it covers the requested service; the agent links an account for that service; the effective scopes are within the account's ceiling; and the account is `ready`. It never reads a human grant, session or provider for the token. A stored-JWT account's token is returned unchanged. For an account with a key or client credentials, `access_token` is the token that the broker requested from the provider for exactly the effective scopes. A provider can add scopes; the broker then accepts the token and records the addition in its audit log:

```http
HTTP/1.1 200 OK
Content-Type: application/json
Cache-Control: no-store

{"access_token":"eyJ…triage-v1","token_type":"Bearer",
 "issued_token_type":"urn:ietf:params:oauth:token-type:access_token","expires_in":2642395,
 "granted_permission_sets":{"770e8400-e29b-41d4-a716-446655440001":["880e8400-e29b-41d4-a716-446655440010"]},
 "agent_id":"550e8400-e29b-41d4-a716-446655440000","subject_category":"agent"}
```

The response has no `principal` and no `scope`. `expires_in` is omitted when the token states no lifetime. A human exchange response gains `"subject_category":"human"` and is otherwise unchanged.

Every refusal is `403 access_denied` with a constant description, no `error_uri`, no `scope` and `subject_category: agent`:

```http
HTTP/1.1 403 Forbidden
Content-Type: application/json

{"error":"access_denied","error_description":"the granted access exceeds the ceiling of the linked service account","subject_category":"agent"}
```

The descriptions are `the agent holds no grant for its own use`, `the agent's grant has expired`, `the agent's grant no longer matches the agent's declaration`, `the agent's grant does not cover the requested service`, `the agent links no service account for the requested service`, `the granted access exceeds the ceiling of the linked service account`, `the kind of the linked service account is not supported` and `the linked service account is not ready`. Human consent cannot recover these refusals; an administrator repairs them.

A failed token request to the provider is not a refusal. It returns `500 server_error` without `error_uri`, `scope` and `subject_category`:

```http
HTTP/1.1 500 Internal Server Error
Content-Type: application/json

{"error":"server_error","error_description":"internal server error during token exchange"}
```

An administrator finds the cause on the status of the service account; see [Fix a failed token request](../guides/manage-agents-and-services.md#fix-a-failed-token-request).

Default detection is the guarded equality of `sub` and `agent_id`; it applies regardless of issuer or issuance date. Runtime detection errors, timeouts and dynamic non-boolean output return `500 server_error`, without `error_uri` or human-state access. A configured detector fully replaces the default. Operators must retain broker agent-token matching; a non-matching override that references `sub` (a detector without `subject_token.sub`, such as `false`, fails startup) sends those tokens down the human path, which removes the agent-subject path and same-text human-credential isolation for them.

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

`GET /health` reports liveness, and `GET /ready` reports whether the server should receive traffic. Neither requires authentication, and both return the same body. `/ready` returns `503` with `"status": "starting"` until every configured managed OPA engine (token exchange and/or impersonation) admits its first complete policy revision. Each engine has its own startup deadline; exceeding either stops the broker. The token-exchange engine defaults to a bounded 30 seconds, including when its timeout is explicitly zero. A local bundle (`policy.path`) is admitted before the server starts, and invalid contents fail startup. Point readiness probes at `/ready` and liveness probes at `/health`.

## Incremental Service Authorization

API version 2.1.0 adds Virtual Service Scopes, `<public URL>/sessions/<canonical-id-or-UUID>`. The [incremental authorization guide](../guides/incremental-authorization.md) describes the flows, and [`api/enduser/openapi.yaml`](../../api/enduser/openapi.yaml) is the authoritative contract.

- `GET /oauth2/authorize` accepts virtual scopes. They are exempt from the agent's `allowed_scopes` and make each named service required for that request. Malformed, unknown or ineligible service scopes redirect with `invalid_scope`. An unsatisfied service redirects to consent; unverifiable usability of a selected service redirects with `temporarily_unavailable`. A service the grant does not select redirects to consent even when its usability is unverifiable. After Save, the server-built continuation carries the same `session_token`, which the endpoint revalidates before issuing a code or redirecting upstream. Empty or repeated `session_token` values, or forged, malformed, expired or request/principal/agent-mismatched context, return `302 access_denied` with `authorization session is invalid or expired`; a valid JWE with reassigned binding returns `302 invalid_scope` with `requested service scope is not permitted`. Redirect validation runs first; errors use only the registered callback and request state (omitted if absent), never forwarding JWE or PKCE material.
- Consent agent-detail (`GET /api/consent/agents/{agent-id}`) and grant submission (`POST /api/consent/agents/{agent-id}/grants`) reject empty or repeated `session_token` query values with `400 invalid_token`, before grant mutation. Only an absent parameter denotes standalone consent management; malformed, expired and mismatched tokens retain their existing errors.
- `GET /api/consent/agents/{agent-id}` always returns `requested_service_ids` and `requested_service_coverage`. Coverage lists the service's display name and optional icon, its required scopes, baseline usability and every covering permission set with its supplied required scopes and usability (`usable`, `missing`, `unusable` or `unavailable`). A covering permission set is one the service's coverage accepts as the only selection; a set whose scopes leave nothing under the agent's requirement is not listed.
- `POST /api/consent/agents/{agent-id}/grants` returns `400 requested service not satisfied` without writing the grant when a requested service is not selected, lacks required-scope coverage or has no usable session.
- `POST /oauth2/token`: recoverable token-exchange errors include `scope` when the agent may request the service. Local responses and JWT `scope` claims include granted virtual scopes. Refresh never widens: adding a scope returns `invalid_scope`. Narrowing applies to the access token only; the refresh token keeps its original scope. A virtual scope the refresh names is checked again: one that is no longer satisfied returns `invalid_scope`, and unverifiable usability of a selected service returns `server_error`. A named service the grant no longer selects returns `invalid_scope` even when its usability is unverifiable. None of these rotate the refresh token. Proxy refresh validates broker-prefixed syntax, current service existence and agent eligibility before forwarding: `400 invalid_scope` (`requested service scope is not permitted`) or lookup-failure `500 server_error` makes no upstream call. Valid virtual scopes are removed; ordinary-only requests add no lookup, and upstream response/rotation remain unchanged. No session-usability or grant-coverage check runs.
- `POST /oauth2/token` impersonation (local mode): virtual scopes are exempt from the target's `allowed_scopes`. After the human consent check, a human subject's virtual scope must name an existing, eligible service covered by the subject's grant; otherwise `400 invalid_scope`, or `500 server_error` when lookup or usability cannot be verified. A covered service without a usable session fails the consent check first, with `400 invalid_grant` and the consent `error_uri`. An agent subject with a virtual scope returns `400 invalid_scope` (`service scopes require a user authorization`).
- `GET /api/third-party/sessions/{service}` returns the service, the caller's session (or `null`) and the caller's dependent agents for a canonical ID or UUID, and `404` for an unknown service.

## Client-ID Invalidation (End-User API 3.0.0)

End-User API `3.0.0` is a breaking change. A user session stops working when the client ID that obtained its tokens is no longer current for its service. This happens after an Admin API change of the service's client ID, or when a filesystem service's client-ID file holds a different value. A revert does not restore the session.

- `POST /oauth2/token`: an exchange for such a session returns `400 invalid_grant` with the service-specific reconnection `error_uri` and, when the agent may request the service, `scope`, even when the access token has not expired. These fields are the client contract. Earlier versions released the unexpired access token. The diagnostic `credential_identity_changed` is in broker logs and traces only, not in the response body.
- `POST /api/third-party/{serviceId}/session/refresh`: returns `409 refresh_unavailable` and sends no provider request, even when a refresh token is stored. For a changed client-ID file, earlier versions returned `500 internal_error`.
- Session listings report `requires_reauthentication: true` for such a session. The user reconnects the service to restore access.

Response shapes do not change. Clients that already treat `invalid_grant` with an `error_uri` as a request for browser action need no change.

## Agent Icons

Agent artwork is optional display data added in the End-User API `3.2.0` contract.
The existing `2.3.0` granted-capabilities contract remains unchanged.
Operators manage exact SVG source through the existing Admin Agent definition writes;
clients do not fetch an image URL or a separate asset endpoint.

| Response | Optional member | Meaning |
| --- | --- | --- |
| `GET /api/consent/agents` → `data[]` | `iconSvg` | Current icon of each delegated Agent |
| `GET /api/consent/agents/{agent-id}` → `data.agent` | `icon_svg` | Current icon of this Agent |
| `GET /api/approvals/{id}` → `data` | `agent_icon_svg` | Current icon of the requesting Agent; single detail only |

### Canonical concept and wire aliases

| Canonical domain concept | End-User 3.2.0 wire alias | Read model |
| --- | --- | --- |
| Agent Icon (`Agent.IconSVG`) | `iconSvg` | `AgentDelegation` |
| Agent Icon (`Agent.IconSVG`) | `icon_svg` | `AgentDetail` |
| Agent Icon (`Agent.IconSVG`) | `agent_icon_svg` | `ToolApprovalSingleDetail` |

These are projections of one current Agent Icon, not three artwork sources. The
compatibility target is to align all three projections on `agent_icon_svg` as part
of the End-User API `4.0.0` `logoUrl` removal. No member is renamed or removed in
`3.2.0`; clients continue to use the wire aliases above.

All three members reference the owner-neutral `IconSvg` schema. Both OpenAPI documents
publish the same SVG policy; the retained `ServiceIconSvg` schemas and Admin `AgentIconSvg`
are compatible wrappers with unchanged effective constraints.

`AgentDetail` is a mixed-casing compatibility object: `icon_svg` follows current
snake_case Agent metadata such as `display_name` and `governance_url`, while the legacy
`logoUrl` member remains camelCase. Unrelated existing schema/wire casing drift is unchanged.

These members contain the exact accepted SVG document, not a URL and not a grant or
approval snapshot. The server omits absent source. Clients must accept either omission
or `null` and replace earlier icon state on fresh data, rather than merge stale source
back into the view. A replacement source gets a new image-load attempt after an earlier
failure; removal restores the initial. Existing cache and refresh lifetimes do not change.

Existing principal authentication applies: unauthenticated requests return `401` without
icon bytes. The delegation overview includes only the principal's delegated Agents;
Agent detail display data is available to authenticated principals. Approval detail
requires the approval owner (`403` for another principal). If its Agent lookup fails,
both `agent_display_name` and `agent_icon_svg` are absent, preserving the existing name
fallback. There is no public image resource, SVG document route, or fetch proxy.

### Delegation overview example

`GET /api/consent/agents`:

```json
{
  "data": [{
    "agentId": "550e8400-e29b-41d4-a716-446655440000",
    "displayName": "Research Assistant",
    "iconSvg": "<svg xmlns=\"http://www.w3.org/2000/svg\" viewBox=\"0 0 24 24\"><circle cx=\"12\" cy=\"12\" r=\"8\"/></svg>",
    "activeGrantCount": 1,
    "lastModifiedAt": "2026-12-08T10:00:00Z"
  }]
}
```

### Agent detail example (excerpt)

`GET /api/consent/agents/550e8400-e29b-41d4-a716-446655440000`:

```json
{
  "data": {
    "agent": {
      "agentId": "550e8400-e29b-41d4-a716-446655440000",
      "display_name": "Research Assistant",
      "description": "Helps with academic research",
      "icon_svg": "<svg xmlns=\"http://www.w3.org/2000/svg\" viewBox=\"0 0 24 24\"><circle cx=\"12\" cy=\"12\" r=\"8\"/></svg>"
    }
  }
}
```

### Approval detail example (excerpt)

`GET /api/approvals/0f6c1e2a-3b4d-4e5f-8a9b-0c1d2e3f4a5b`:

```json
{
  "data": {
    "id": "0f6c1e2a-3b4d-4e5f-8a9b-0c1d2e3f4a5b",
    "agent_id": "550e8400-e29b-41d4-a716-446655440000",
    "agent_display_name": "Research Assistant",
    "agent_icon_svg": "<svg xmlns=\"http://www.w3.org/2000/svg\" viewBox=\"0 0 24 24\"><circle cx=\"12\" cy=\"12\" r=\"8\"/></svg>",
    "tool_name": "read_document",
    "status": "pending"
  }
}
```

Only this single-detail response uses `ToolApprovalSingleDetail`, an `allOf` extension
of `ToolApprovalDetail`. `GET /api/approvals/pending` and `GET /api/approvals/permanent`
retain the base schema and never include `agent_icon_svg`; approval list cards keep
their initial.

### Image-only display and compatibility

Use URI-encoded exact source in `<img alt="" src="data:image/svg+xml;charset=utf-8,...">`.
Treat the image as decorative, hide it from assistive technology, and add no focus
target. Never insert source into the page DOM as inline SVG or use `object`, `embed`,
`iframe`, or active-document delivery. Accepted source is not certified safe outside
browser image mode. The shared [service-icon acceptance policy](#service-icons) applies;
the 65,536-decoded-UTF-8-byte limit is not a browser rendering-resource budget.

Keep the visible Agent name as the accessible identity and retain working controls.
On the delegation card, Agent header, and approval detail, use only operator SVG or
the existing initial while absent, loading, or failed. Preserve the existing sizes
(`lg` rounded Avatar, 80 px tile, and `sm` rounded Avatar, respectively).
Both `AgentDelegation.logoUrl` and `AgentDetail.logoUrl` remain for compatibility but
are deprecated in favor of `iconSvg` and `icon_svg`. The broker keeps them unpopulated
throughout 3.x; removal targets End-User API `4.0.0`, not `3.2.0`. They are neither
SVG-source aliases nor browser fallbacks.

`CIMDMetadata.logo_uri` (`cimd_metadata.logo_uri`) remains optional, client-asserted
informational URI metadata, without deprecation or removal. Its type and value
delivery are unchanged. It is never Agent identity artwork: it cannot override
operator SVG or supply an absent, loading, or failed icon fallback. The separate
CIMD information section displays no artwork from `logoUrl`, `logo_uri`, or Agent
SVG; its non-artwork information is unchanged.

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

# Tool Approval API

The Tool Approval API supports human-in-the-loop authorization for agent tool calls. When an
AI agent calls a tool that requires approval, the ExtProc gateway creates a pending record. The
user approves or denies the request in the consent interface.

## Authentication

| Endpoint | Auth Method |
|---|---|
| `POST /api/approvals` | Subject token + client assertion (dual-auth) |
| `GET /api/approvals` (sync) | Signature-verified client assertion, then the selected caller policy (CEL, OPA or both) |
| `GET /api/approvals/permanent` | `X-Remote-User` header |
| `GET /api/approvals/{id}` | `X-Remote-User` header |
| `POST /api/approvals/{id}/approve` | `X-Remote-User` header |
| `POST /api/approvals/{id}/deny` | `X-Remote-User` header |
| `POST /api/approvals/{id}/consume` | Subject token (Bearer) |
| `POST /api/approvals/{id}/revoke` | `X-Remote-User` header |

Client assertions are signature-verified with the token-exchange client-assertion trust anchor,
then authorized by the selected token-exchange caller policy: CEL by default, the dedicated OPA
decision with `token_exchange.authorization.type: opa`, or CEL and then OPA with `cel+opa`, where
both must allow. CEL does not verify signatures. Create
requires the human subject bearer plus `X-Client-Assertion`; sync uses only the client assertion
bearer. Authentication/authorization precede state access and the long-poll wait.

OPA receives `input.type: tool_approval` with `operation` `create` or `sync`, and
`request.grant_type: approval_create` or `approval_sync`.
Sync has empty `subject_token` claims; neither operation loads Service, Agent or delegation for
policy input. A default-deny policy needs an explicit approval branch (see the
[example policy](../../examples/config/opa/token-exchange/local/governance.rego)). A rejection by
CEL or OPA returns 401 `unauthorized` / `client assertion not authorized`; an evaluation failure
returns 503.
In the OPA stage (`opa` or `cel+opa`), create and sync reject a query string that cannot be decoded
with 400 `invalid_request` / `malformed query string` before the policy runs, because the policy
could not be shown the whole request. CEL does not read the query, so with `cel+opa` a CEL rejection
still returns 401.
Consume remains human subject-token-only with no client assertion or caller-policy evaluation;
ownership checks and existing 401/403/503 outcomes are unchanged.

This caller-policy selection is available in End-User API 3.3.0, with no approval
request/response wire change. See the [complete policy input and governance example](../reference/token-exchange.md#opa-third-party-caller-policy).

For example, after validating a sync assertion, a representative sanitized policy input contains:

```json
{
  "type": "tool_approval",
  "operation": "sync",
  "version": {"ext_authz": "v3", "encoding": "protojson"},
  "attributes": {"request": {"http": {
    "method": "GET", "path": "/api/approvals",
    "protocol": "HTTP/1.1", "host": "broker.example.com", "scheme": "https",
    "headers": {"x-long-poll-timeout": "1"}
  }}},
  "parsed_path": ["api", "approvals"],
  "parsed_query": {"principal": ["alice@example.com"]},
  "parsed_body": null,
  "truncated_body": false,
  "context": {
    "client_assertion": {"sub": "system:serviceaccount:gateway:agentgateway"},
    "subject_token": {},
    "request": {"resource": "", "grant_type": "approval_sync", "scope": "", "principal": "alice@example.com", "agent_id": ""}
  }
}
```

Claims are abbreviated for readability. Create sends `operation: create`. There is no token-exchange
Service/Agent/delegation projection. Sync's `request.principal` is the query filter, not an authenticated user.
Create instead
uses `request.grant_type: approval_create` and verified subject claims/extracted identity.
Both `Authorization` and `X-Client-Assertion` are excluded case-insensitively, and JSON request
bodies are not projected. Each create/sync request is authorized once before state access or a
long-poll wait, using its current admitted revision. If its approval branch denies, both return:

```http
HTTP/1.1 401 Unauthorized
Content-Type: application/json

{"error":"unauthorized","message":"client assertion not authorized"}
```

Denied create makes no prompt; denied sync returns no state or ETag and does not wait.
An invalid decision, evaluation error or timeout instead returns the existing
`503 service_unavailable`. With `cel+opa`, the CEL result does not replace a failed OPA decision. Removing the approval allow branch from a
default-deny policy denies these callers even if third-party exchange is allowed.

## Approval Flow

```
ExtProc ──POST /api/approvals──▶ Broker ──(pending)──▶ User sees in UI
                                                          │
                                              ┌───────────┴───────────┐
                                              ▼                       ▼
                                   POST .../approve            POST .../deny
                                     (once|session|permanent)    (optional: permanent)
                                              │                       │
                                              ▼                       ▼
ExtProc ◀──GET /api/approvals (long-poll)── Broker updates sync state
                                              │
                                              ▼ (if once + approved)
                                   POST .../consume
```

## Endpoints

### Create Pending Approval

```
POST /api/approvals
```

Creates a pending approval record. Duplicate requests for one tool call return the existing
record with `200`. A new record returns `201`.

**Rate limit:** The API limits each principal and agent pair to `max_requests_per_minute`.
It returns `429` when the limit is exceeded.

### Sync Approval State (Long-Poll)

```
GET /api/approvals
```

Returns active approvals for each principal and agent pair. The endpoint supports long-poll
with these headers:

- `If-None-Match`: The version ETag from the previous response.
- `X-Long-Poll-Timeout`: The seconds to wait for a change. The range is 1–120. The default
  is 30.

The endpoint returns `304 Not Modified` when no change occurs before timeout. The `ETag`
header contains the current version.

**Query Parameters**:
- `principal` (optional): Filter results for one principal.

ExtProc retains the highest snapshot version from global and principal-filtered reads. Older responses cannot replace decisions or refresh global cache freshness.
Principal-filtered reads do not advance the global polling ETag. A global response at the retained version can update the full snapshot.

Each approval summary includes server-derived `tool_pattern` and `params_pattern`. The exact tool pattern matches only the approval's tool name. The params pattern maps constrained argument names to globs. A reviewed argument that is absent from the pattern can have any value.

`reviewed_argument_names` lists the names of all arguments that the user reviewed. An approval covers a call only if each argument of the call is in this list. Thus, if a server adds an argument to a tool after the approval, a call with that argument needs a new approval. This rule applies to `once`, `session`, and `permanent` approvals. A permanent denial applies to each call of the tool.

Each approved summary includes `approved_at` as an RFC 3339 timestamp. Pending and denied summaries omit this field.

The token-exchange response can include `principal` and `agent_id`. They contain the broker-verified approval identity. ExtProc denies approval-required requests when either field is absent.


### Get Approval Detail

```
GET /api/approvals/{id}
```

Returns the full detail for one approval record. The acting principal must match the approval
principal.

### Approve

```
POST /api/approvals/{id}/approve
```

Changes a pending approval to approved. The request requires a `persistence` field:

- `once`: One use. The caller must consume the approval after tool use.
- `session`: Valid for the agent session duration.
- `permanent`: Persists until a user revokes it. The consent interface manages it.

The request accepts `params_pattern` only for `session` or `permanent`. Omit it for exact coverage. With those scopes, `{}` permits any value for each reviewed argument. For `once`, every supplied `params_pattern` returns `422 invalid_pattern`. A supplied `tool_pattern` returns `400 invalid_request` with `tool_pattern is not allowed`. Malformed or non-covering parameter patterns return `422 invalid_pattern`.

### Scope Preview

```
POST /api/approvals/{id}/scope-preview
```

The request accepts only `params_pattern` and does not change approval state. The response includes the server-derived exact `tool_pattern`, resolved `params_pattern`, and preview. A supplied `tool_pattern` returns `400 invalid_request` with `tool_pattern is not allowed`.

### Deny

```
POST /api/approvals/{id}/deny
```

Changes a pending approval to denied. The request body is optional.
With `persistence: "permanent"`, the denial blocks the exact tool for that principal and agent until revocation, regardless of arguments or session.
The broker clears parameter constraints for permanent denials. ExtProc also treats existing permanent denials with parameter constraints as tool-wide blocks.
A permanent denial overrides matching approvals. ExtProc returns a hard denial without creating a pending approval or an approval URL.

### Consume

```
POST /api/approvals/{id}/consume
```

Marks a `once` approval as consumed. A repeat consume returns `200`. The API returns `422`
when the approval is not `once` or is not approved.

### List Permanent Approvals

```
GET /api/approvals/permanent
```

Returns permanent approvals and denials for the authenticated user.

### Revoke Permanent Approval

```
POST /api/approvals/{id}/revoke
```

Revokes a permanent approval or denial and changes it to denied. The API returns `422` when
the approval is not permanent.

## Persistence Scopes

| Scope | Behavior |
|---|---|
| `once` | Single use. Must be consumed via `POST .../consume` after the tool executes. |
| `session` | Valid for the agent session (scoped by `agent_session_id`). |
| `permanent` | Persists indefinitely. Visible in the consent management UI. Revocable. |

## Error Codes

All error responses use the `ApprovalError` schema:

```json
{
  "error": "error_code",
  "message": "Human-readable description"
}
```

| Code | HTTP Status | Description |
|---|---|---|
| `unauthorized` | 401 | Missing or invalid authentication |
| `bad_request` | 400 | Invalid request body or parameters |
| `invalid_request` | 400 | Supplied `tool_pattern` or another invalid request field, or a query string that cannot be decoded in the OPA stage of the caller policy |
| `forbidden` | 403 | Principal does not match approval owner |
| `not_found` | 404 | Approval not found |
| `gone` | 410 | Approval has expired |
| `rate_limit_exceeded` | 429 | Rate limit exceeded |
| `not_consumable` | 422 | Approval cannot be consumed |
| `not_revocable` | 422 | Approval cannot be revoked |
| `invalid_pattern` | 422 | Pattern is malformed, does not cover the reviewed call, or is supplied with `once` persistence |
| `internal_error` | 500 | Unexpected server error |

## OpenAPI Specification

See [`/api/enduser/openapi.yaml`](../../api/enduser/openapi.yaml) for the full OpenAPI 3.0
specification.

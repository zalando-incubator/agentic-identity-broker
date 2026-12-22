# Contract: End-User API 3.1.0

**Target**: `api/enduser/openapi.yaml` (`3.0.0` → `3.1.0`). This file is the design that Phase 2c writes into the OpenAPI document before any handler changes. It needs approval items A1 and A2 of [plan.md](../plan.md).

Every change adds a member or an enumeration value, or changes the answer for an agent-subject token. Two required members become optional, `reason_user` and the permit's `subject`, and each is omitted only when `subject_category` is `agent`. Before this version such a token received `400` from the delegation check and `403` without a token from the exchange.

## 1. `POST /access/v1/evaluation`

### 1.1 Behaviour

- An agent subject is answered with a permit or a denial (API-001). The `400` response description drops "a verified agent-subject token".
- A failed detection stays `500`. Request, credential and caller-policy failures stay `400`, `401`, `403` (FR-014).
- A permit keeps `Cache-Control: private, max-age=<n>` with `n = min(60, whole seconds until the grant's valid_until)`. A denial keeps `Cache-Control: no-store`.

### 1.2 `GrantContext` (permit `context`)

| Member | Change | Rule |
|---|---|---|
| `subject_category` | new, required | `human` or `agent` |
| `subject` | required → optional | Present with `id` exactly when `subject_category` is `human`; omitted for `agent`, where the agent is `agent.id` |
| `grant.version` | new, optional | Integer ≥ 1. Present exactly when `subject_category` is `agent` |
| `grant.updated_at`, `grant.valid_until` | unchanged | For an agent: timestamps of the agent grant; `updated_at` is not a revision |
| every other member | unchanged | Built from the agent grant exactly as from a user grant |

The agent permit of spec Journey 1 step 2 is the normative example (`agent-permit`).

### 1.3 `AccessEvaluationDenial` (`context`)

| Member | Change | Rule |
|---|---|---|
| `subject_category` | new, required | `human` or `agent` |
| `reason_admin.code` | new values | `grant_stale`, `account_link_missing`, `account_ceiling_exceeded`, `account_kind_unsupported` |
| `reason_user` | required → optional | Present with `consent_url` exactly when `subject_category` is `human`; absent for `agent` |

Codes an agent denial can carry:

| Code | Meaning |
|---|---|
| `grant_missing` | The agent has no agent grant |
| `grant_expired` | The agent grant's `valid_until` has passed |
| `grant_stale` | The saved selection no longer matches the agent's declaration (FR-007) |
| `grant_empty`, `grant_service_omitted`, `grant_service_requirement_excluded`, `grant_scope_intersection_empty` | Existing coverage reasons |
| `account_link_missing` | The agent links no account for the requested service |
| `account_ceiling_exceeded` | The effective scopes are not within the linked account's ceiling |
| `account_kind_unsupported` | The linked account's kind cannot be used in this release |

`grant_permission_set_undeclared` and `grant_permission_set_missing` are not returned for an agent; `grant_stale` covers them. No code reports the account's status or credential (FR-012).

Example `agent-denial-grant-missing`:

```json
{
  "decision": false,
  "context": {
    "subject_category": "agent",
    "reason_admin": { "code": "grant_missing" }
  }
}
```

A human denial gains only `"subject_category": "human"`.

## 2. `POST /oauth2/token` (token exchange)

### 2.1 `TokenExchangeResponse`

| Member | Change | Rule |
|---|---|---|
| `subject_category` | new | `human` or `agent`, present on every third-party exchange response |
| `access_token` | unchanged shape | Agent: the linked account's stored JWT, byte for byte |
| `token_type` | unchanged | Agent: `Bearer` |
| `expires_in` | unchanged | Agent: whole seconds until the stored JWT's `exp`; omitted when it states none |
| `principal` | unchanged shape | Agent: omitted |
| `agent_id` | unchanged shape | Agent: the agent UUID |
| `granted_permission_sets` | unchanged, deprecated | Agent: built from the agent grant as for a user |
| `scope` | unchanged | Agent: omitted (research R13) |

Impersonation responses are not third-party exchange responses and do not gain the member.

The exchange of spec Journey 1 step 2 is the normative example (`agent-subject-exchange`).

### 2.2 Agent-subject denials (`403`)

All have `error: access_denied`, no `error_uri`, no `scope`, `Cache-Control: no-store`, and the new member `subject_category: agent` (approval item A2; the gateway uses it, [gateway.md](gateway.md) § 3).

| Condition | `error_description` |
|---|---|
| no agent grant | `the agent holds no grant for its own use` |
| grant expired | `the agent's grant has expired` |
| grant stale | `the agent's grant no longer matches the agent's declaration` |
| service not covered (four coverage reasons) | `the agent's grant does not cover the requested service` |
| no account link | `the agent links no service account for the requested service` |
| ceiling exceeded | `the granted access exceeds the ceiling of the linked service account` |
| account kind unsupported | `the kind of the linked service account is not supported` |
| account not ready | `the linked service account is not ready` |

The descriptions are constants. The example "agent-subject tokens cannot be exchanged for third-party service tokens" is removed from the `403` examples and replaced by one example per row (API-004).

Example `agent-subject-denial-ceiling`:

```json
{
  "error": "access_denied",
  "error_description": "the granted access exceeds the ceiling of the linked service account",
  "subject_category": "agent"
}
```

### 2.3 Unchanged

- Detection failure: `500 server_error`.
- Human denials: `error_uri` and, where eligible, `scope`, as today, and no `subject_category` member on the error body.
- `client_credentials` and impersonation responses.

## 3. Approval endpoints

No contract change. An agent-subject token still receives `403` before any approval is read or written, and `503` when detection fails (ADR `045-agent-subject-impersonation` decision 6a).

## 4. Documentation rendering

`docs/reference/api.md` and `docs/api/` are regenerated from the OpenAPI document. `docs/reference/token-exchange.md` gains the new failure details and recovery targets ([observability.md](observability.md) § 3).

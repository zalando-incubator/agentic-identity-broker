# Contract: Gateway (ExtProc)

**Scope**: `internal/extproc/`. The gateway has no OpenAPI document; this file is its contract for policy authors and for the caller of the gateway. No configuration key changes (CFG-001).

"Enabled" and "disabled" refer to `grant_context.enabled`.

## 1. Policy input

`input.context` gains one member.

| Member | Type | Source |
|---|---|---|
| `subject_category` | `"human"` or `"agent"`, or absent | Enabled: the permit's `subject_category`. Disabled, request with a body: the exchange response's `subject_category`, also on a cached exchange result. Disabled, header-only request: absent, because policy runs before the exchange |

- The gateway passes the received value. It never defaults or derives one. A policy must treat an absent value as unknown.
- A value other than `human` or `agent` makes the permit or the exchange response invalid; the gateway answers `503` and forwards nothing.
- With a broker older than this feature, the member is absent in both modes.
- For an agent, `principal` is absent in both modes; the agent is `agent.id`. `granted_capabilities`, `permission_sets`, `resource` and `grant` have their existing shapes. In disabled mode `granted_permission_sets` comes from the exchange response as today (FR-024).
- Every existing member keeps its name, type and presence rule.

Example policy fragment for one bundle that serves both categories. The capability rule is the existing one; only the first condition is new:

```rego
agent_holds(capability) if {
    input.context.subject_category == "agent"
    some granted in input.context.granted_capabilities
    granted.canonical_id == capability
}
```

## 2. Permit handling (enabled)

| Rule | Detail |
|---|---|
| `subject_category` | Optional. When present it must be `human` or `agent` |
| `subject` | Required for a human permit. A permit without `subject` is accepted only when `subject_category` is `agent` |
| `grant.version` | Required and ≥ 1 when `subject_category` is `agent`; ignored otherwise |
| Denial without `reason_user` | Accepted only when the denial's `subject_category` is `agent`. Any other denial without a consent URL stays an invalid response (`503`) |
| Allow-listed denial codes | Existing nine plus `grant_stale`, `account_link_missing`, `account_ceiling_exceeded`, `account_kind_unsupported`. Another code is reported as `grant_context_denied` |

## 3. Responses to the caller

| Situation | Mode | Response |
|---|---|---|
| Delegation check denies an agent | enabled | `403`, `{"error":"access_denied","error_description":"delegation denied: <code>"}`; no `error_uri`, no `WWW-Authenticate` |
| Broker exchange answers `access_denied` with `subject_category: agent` and no `error_uri` | both | `403`, `{"error":"access_denied","error_description":"<broker description>"}`; no `error_uri`, no `WWW-Authenticate` |
| Broker refuses the caller's privileged-client policy for an agent subject (`client_policy_denied`) | disabled | Same row as above: `403` with the broker's description (for the CEL policy `"privileged client authorization denied by CEL policy"`). For a human subject the same denial is `500 token_exchange_failed`. The marker states whose request was refused, not which check refused it (ADR decision 10) |
| Broker refuses the caller's privileged-client policy (`client_policy_denied`) | enabled | The delegation check applies the policy first; the gateway answers `503 service_unavailable` (`grant context unavailable`) for both categories |
| Check permits, exchange denies (account not ready) | enabled | The row above |
| Broker exchange answers `access_denied` without `error_uri` and without `subject_category: agent` | both | `500 token_exchange_failed`, as today |
| Human denials and re-authentication | both | As today, with consent URL or challenge |
| Policy outcome `approval_required` for an agent subject | both | `403 access_denied` with the approval gate's reason: the request has no principal, so the approval identity is invalid and the gate denies (ADR `036-extproc-approval-cache-and-gate`). No approval is created |

In every row above nothing is forwarded upstream. On the body path in enabled mode the existing precedence holds: denial from the check, then a resolution error, then the exchange error.

An agent-subject denial is not stored in the success cache. It follows the exchanger's existing handling of broker 4xx answers; no new cooldown or cache is added (FR-022).

## 4. Exchange result binding (enabled)

| Binding member | Human permit | Agent permit |
|---|---|---|
| `SubjectCategory` | `human`, or empty with an older broker | `agent` |
| `Principal` | permit `subject.id` | empty; not compared |
| `AgentID` | permit `agent.id` | agent UUID |
| `Scopes` | permit `resource.scopes`, sorted and unique | same |
| `GrantUpdatedAt` | permit `grant.updated_at` | zero; not compared |
| `GrantID`, `GrantVersion` | empty, 0; not compared | permit `grant.id`, `grant.version` |

- Before a result is claimed, the exchange response's `agent_id` and `subject_category` must equal the permit's, and for a human also its `principal`. A mismatch fails closed with `503` (ADR `048-authzen-delegation-pip` §§ 9.1 and 10).
- A result claimed under one binding is never reused under another. On a mismatch the gateway drops the cached result and exchanges once more, as today. A rewritten agent grant has a higher version, and a deleted and recreated one has a new ID, so neither can reuse the earlier result (FR-023, scenario 3.6).
- The binding states which permit first claimed a result, not which Grant Revision the broker exchanged under (exchange provenance), as for a human under ADR `048-authzen-delegation-pip` § 10. If the grant changes while a body-path request runs, the first permit of the new revision can claim a result made under the previous one; it is the same stored JWT, since a rewrite changes no link or account, and the policy decides on the current permit (ADR decision 11).
- The token cache key (subject token and resource) and its lifetimes do not change (ADR `012-extproc-in-memory-token-cache`).

## 5. Compatibility

| Pairing | Result |
|---|---|
| New gateway, older broker | No `subject_category` anywhere; human traffic unchanged; agent subjects rejected by the broker as before |
| Older gateway, new broker, enabled | An agent permit has no `subject` and an agent denial has no consent URL; both are invalid responses. The gateway answers `503` and forwards nothing |
| Older gateway, new broker, disabled | An agent-subject exchange succeeds without `principal`; the gateway forwards as its policy allows, with neither `principal` nor `subject_category` in the policy input, and its approval gate denies. An agent-subject exchange denial maps to `500` |

## 6. Diagnostics

The gateway's log records and spans carry no agent-specific principal handling: it logs a principal only under a reserved key as today, and for an agent subject it logs `agent_id` and `subject_category` and no `principal`. Details are in [observability.md](observability.md) § 4.

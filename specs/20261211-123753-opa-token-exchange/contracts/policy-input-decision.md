# Contract: token-exchange policy input and decision

**Feature**: `specs/20261211-123753-opa-token-exchange` | **Sign-off**: plan.md API-INPUT, D-APPROVAL
| **Research**: R3, R4, R5, R7, R10, R11 | **Spec**: FR-003–FR-010, SR-001–SR-005

The input is closed: no member other than those listed here appears. It is the sensitive type
`ports.PolicyInput`; `LogValue`, `String` and `GoString` return `[REDACTED]` for every value,
including nil and empty inputs.

## 1. Envelope (shared with impersonation)

Built by `internal/domain/policyenvelope` from the actual HTTP request. Identical semantics to
`20261121-061324-opa-impersonation-authorization` decision 7.

| Member | Value |
| --- | --- |
| `type` | `token_exchange` for `POST /oauth2/token` and `POST /access/v1/evaluation`; `tool_approval` for the approval endpoints (§ 5) |
| `operation` | Broker-set `exchange` for `POST /oauth2/token`, `evaluation` for `POST /access/v1/evaluation`; `create` or `sync` for `type: tool_approval` (§ 5); never copied from caller data; absent for impersonation |
| `version` | `{"ext_authz": "v3", "encoding": "protojson"}` |
| `attributes.request.http` | `method`, `path`, `protocol`, `headers` (lower-cased, repeated values joined with `", "`, without `authorization`, `proxy-authorization`, `cookie` and pseudo-headers); `host` and `scheme` from `server.enduser.public_url` |
| `parsed_path` | Path segments, percent-decoded |
| `parsed_query` | Query as string arrays; a malformed query fails the request before policy with `invalid_request` |
| `parsed_body` | Form fields as sorted string arrays without `client_assertion`, `subject_token`, `actor_token`, `client_secret`, `refresh_token`, `code`, `code_verifier`; `null` for any non-form body (AuthZEN JSON, approval JSON) |
| `truncated_body` | `false` |

The envelope is informational. It describes the real endpoint, so it differs between exchange
and evaluation. For parity policies decide on `context` (R11); operation-specific policies use the
broker-set `operation`, not inferred paths. The token-exchange domain adds this member, not the
shared impersonation envelope builder.

**Decision authority (Proposed D-AUTHORITY)**: Evaluation authorizes only the delegation permit;
exchange authorizes only token issuance. Neither allow overrides the other's denial or fault.
ExtProc requires an unexpired permit plus a successful identity-compatible exchange and all its
remaining controls before forwarding. Both divergence directions must fail closed; an evaluation
permit is not proof that exchange will allow, and a successful exchange is not a delegation permit.

## 2. `context` for `type: token_exchange`

| Member | Presence | Shape and source |
| --- | --- | --- |
| `client_assertion` | always | Validated client-assertion claim map, CEL-equivalent types (`jwtclaims.FromToken`) |
| `subject_token` | always | Validated subject-token claim map, CEL-equivalent types |
| `subject_category` | always | `"human"`, or `"agent"` when `agent_subject_expression` detects an agent subject (`20261218-132438-agent-subject-token-exchange`) |
| `request` | always | CEL request map: `resource` (raw), `grant_type`, `scope` (`""` for evaluation), `principal` and `agent_id` as extracted |
| `service` | always | `{id, canonical_id?, resource_uri, labels}` of the Service resolved from the resource; `resource_uri` is the normalized, successfully resolved protected-resource URI; `labels` is `{}` when empty; no annotations |
| `agent` | when the Agent loaded | `{id, canonical_id?, external_id?, labels}`; same projection as impersonation `context.agent` |
| `principal` | delegation resolved, human subject | Grant Context `subject.id` (string); absent for an agent subject, which has no principal |
| `resource` | delegation resolved | `{service_id, canonical_id?, resource_uri, scopes[]}`; `resource_uri` is the normalized resource; `scopes` the effective scopes, always an array |
| `grant` | delegation resolved | `{id, version?, updated_at, valid_until?}`, RFC 3339 UTC; `version` is the Grant Revision version, present for an agent subject only |
| `permission_sets` | delegation resolved | `[{id, canonical_id?, services: [{id, canonical_id?, scopes[]}]}]` |
| `granted_capabilities` | delegation resolved | `[{id, canonical_id}]`, de-duplicated, sorted by canonical ID, always an array |

"Delegation resolved" means the Agent loaded, the agent anchor matched (AuthZEN), the grant was
found and unexpired, coverage was satisfied and the canonical service IDs were read; for an agent
subject, also the Account Link and Ceiling checks passed. Otherwise all delegation members are
absent together, even if part of the grant was loaded. The broker refuses to build input whose
delegation does not match `subject_category` and treats that as a fault. Optional members are
omitted when unset, never `null` or `""`. Every evaluation receives freshly built maps.

**Freshness (Proposed D-FRESHNESS)**: Use each request's existing Service/Agent lookup snapshot:
writes completed before the lookup are visible, later racing writes may affect only later requests.
Pin `source.Current()` once per decision; policy/data cannot mix inside it, but no atomic snapshot
with the separate object lookups or across requests is promised, nor an in-flight wall-clock bound.
Managed updates follow polling/admission; local updates require restart. ExtProc may reuse an
already-issued permit until its original expiry (at most 60 seconds), even after a denying revision
or label update; retain cache keys and ExchangeResultBinding, with no admission ID or new label cache.
Issued tokens are not revoked by these changes.

**Resource authority**: `context.service.id` and its always-present normalized `resource_uri` are
authoritative for the resolved target, even when delegation fails. When present,
`context.resource.service_id` and `resource_uri` must equal those Service members;
`context.resource.scopes` is the authoritative effective scope ceiling. `context.request.resource`
is the raw caller value retained for CEL compatibility, not a policy target authority. Envelope
query/form/body resource values are likewise informational; policies match resolved members.

The five delegation members are the Grant Context of
`specs/054-authzen-delegation-pip/contracts/extproc-grant-context.md` § 4 with the capability-model
addition, built by the same projection that produces the AuthZEN permit (R4). No other member
(annotations, `service_account`, `actor_token`, `subject_unverified`, availability flags,
compatibility permission-set maps, Capability Group/Capability Object Metadata, which `20261211-142229-capability-object-metadata` § 7 keeps out of policy input) is added.

## 3. Decision

`data.<package>.<decision>` must evaluate to exactly one object with a string `action`:

| Result | Classification |
| --- | --- |
| `{"action":"allow", ...}` | allow; other members ignored, never logged, returned or exported |
| `{"action":"deny", ...}` | deny |
| undefined, several results, non-object, missing or non-string `action`, any other action (including `approval_required`) | invalid (`opa_decision_invalid`) |
| evaluation error, strict built-in error, timeout, cancellation | failure (`opa_evaluation_failed`) |

The parser is the existing `parseDecision` of `internal/adapters/policy/opa/revision.go`.

## 4. Outcomes

Order: validation → identity → resource → (agent, anchor, grant, coverage, canonical IDs; first
failure held) → one decision → held failure or success.

| Situation | `POST /oauth2/token` | `POST /access/v1/evaluation` |
| --- | --- | --- |
| Credential, identity or agent-subject detection failure | Existing error, no policy | Existing error, no policy |
| Unregistered resource | `400 invalid_target`, no policy | `400`, no policy |
| Resource repository failure | `500 server_error`, no policy | `500`, no policy |
| Deny (any held state) | `403 access_denied`, "privileged client authorization failed", no `error_uri`; diagnostic `client_authorization/client_policy_denied` | `200 {"decision":false,"context":{"reason_admin":{"code":"client_policy_denied"}}}`, `no-store` |
| Invalid decision (any held state) | `500 server_error`; `client_authorization/opa_decision_invalid` | `503` `ErrorResponse`, `no-store` |
| Evaluation failure, timeout, cancellation | `500 server_error`; `client_authorization/opa_evaluation_failed` | `503` `ErrorResponse`, `no-store` |
| Allow with held failure | The held error unchanged (for example `403 access_denied` with `error_uri` for `grant_missing`) | The existing classification (grant denial decision with consent URL, or 400/500) |
| Allow, delegation resolved | Exchange continues to session lookup, refresh and scope checks | Existing permit; `context` is the same Grant Context object |

A disconnected caller has no response guarantee. No outcome invokes CEL authorization or reads
provider credentials before an allow. Unregistered-resource responses intentionally disclose
registration to credential-validated callers before policy (Proposed D-ORDER); only post-Service
agent/delegation failures are hidden, not resource existence.

## 5. `type: tool_approval` (approval endpoints, Proposed D-APPROVAL)

Envelope as in § 1 for the approval request, additionally excluding `x-client-assertion`
case-insensitively before projection: approval create carries its gateway JWT there. Perform this
in the token-exchange domain projection, preserving the shared impersonation builder's behavior.
Neither credential header nor the JSON body reaches policy. The broker sets `operation` to `create` or `sync`,
independent of caller input. `context` holds exactly:

| Member | Value |
| --- | --- |
| `client_assertion` | Validated client-assertion claims |
| `subject_token` | Validated subject-token claims for approval create; `{}` for approval sync |
| `request` | Existing CEL request map: `grant_type` `approval_create` or `approval_sync`, `principal` and `agent_id` where known, empty `resource` and `scope` |

Allow continues the request; deny is the existing `401 unauthorized` ("client assertion not
authorized"); invalid and failure are the existing `503 service_unavailable`. No Service, Agent or
delegation member is resolved for this type. A domain approval authorizer owns validation,
security identity finalization, human/agent-ID extraction and the selected-policy call; HTTP
middleware only parses headers/transport facts, installs the returned identity and maps errors.
Approval consume is not `type: tool_approval` policy input: the same domain authorizer handles
`approval_consume` using subject-token-only human authentication, with no client assertion,
CallerPolicy call or new resolution. Existing principal ownership enforcement and 401/403/503
outcomes are unchanged (`018-approval-endpoint-auth-boundaries` decision 3).

## 6. Example policy (documentation and E2E fixture)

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

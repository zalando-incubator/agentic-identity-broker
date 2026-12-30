# Admin API Contract: Per-agent service requirements

**Version**: Admin API `4.4.0` → `4.5.0`, additive. The End-User API does not change.

**Status**: Approved on 2026-12-24 (spec API-006, Constitution Principle X; approval item A1 in [plan.md](../plan.md)). Revised on 2026-12-29, as the maintainer requested in the review of [zalando-incubator/agentic-identity-broker#787](https://github.com/zalando-incubator/agentic-identity-broker/pull/787): response and add-request schemas, `null` scope lists, and retry guidance. The maintainer confirmed the revision on 2026-12-29. Another change needs a new approval.

[openapi-fragment.yaml](openapi-fragment.yaml) holds the exact paths, schemas, headers, and responses that go into `api/admin/openapi.yaml`. This page holds the behavior that a schema cannot express. The journeys in [spec.md](../spec.md) show complete exchanges.

## Operations

| Method and path | `operationId` | Success |
|---|---|---|
| `GET /api/agents/{agent-id}/service-requirements` | `listAgentServiceRequirements` | `200` with `ServiceRequirementSet` |
| `POST /api/agents/{agent-id}/service-requirements` | `addAgentServiceRequirement` | `201` with `ServiceRequirementMutationResult` and `Location` |
| `GET /api/agents/{agent-id}/service-requirements/{service-id}` | `getAgentServiceRequirement` | `200` with `AgentServiceRequirement` |
| `PUT /api/agents/{agent-id}/service-requirements/{service-id}` | `setAgentServiceRequirement` | `201` with `Location` when added, otherwise `200`; `ServiceRequirementMutationResult` |
| `DELETE /api/agents/{agent-id}/service-requirements/{service-id}` | `removeAgentServiceRequirement` | `200` with `ServiceRequirementMutationResult`; the requirement is the removed one |

The paths use the existing administrator boundary, matching the existing `/api/agents` operations: the trusted admin reverse proxy enforces administrator authentication, the server's `OptionalPrincipalMiddleware` extracts the operator principal when present, and the `/api` middleware enforces the Host check, cross-origin protection, and the `application/json` requirement for `POST` and `PUT`.

## Requests

- `{agent-id}` and `{service-id}` are a UUID or a canonical ID.
- Bodies are limited to 64 KiB. A larger body, invalid JSON, a body that is not an object, or a wrong member type returns `400 invalid request body`.
- Unknown members are ignored, so an object from a `GET` response can be sent back, including `service_name`.
- An omitted or `null` `required_scopes` is an empty list. An omitted `require_all_scopes` is `false`.
- On `PUT`, an omitted or `null` `service_id` is accepted. Any other value must resolve to the service in the path.
- Any other explicit `null` is a wrong member type. This applies to `requirement_type`, `require_all_scopes`, each element of `required_scopes`, and `service_id` on `POST`.

## Responses

- `service_requirements` is always an array, in stored order.
- A requirement has the same members and values as in the full agent representation. An empty scope list is always returned as `required_scopes: null`, as `GET /api/agents/{agent-id}` returns it. A client can send such an object back.
- The responses use the new schema `AgentServiceRequirement`. The existing `ServiceRequirement` schema permits only UUIDs and no `null` scope list, and it does not change.
- With `Prefer: reference-id=canonical`, each `service_id` is the canonical ID, or the UUID if the service has none. The response then has `Preference-Applied: reference-id=canonical`. Successful responses always have `Vary: Prefer`.
- `Location` always uses UUIDs.
- There is no `ETag` and no `If-Match` support.

## Errors

Checks run in this order. The first failure decides the response. A failed check changes nothing. Check 2 also applies to a well-formed UUID: if both the agent and the service are unknown, the response is `agent not found`.

| # | Check | Applies to | Status | `error` | `message` |
|---|---|---|---|---|---|
| 1 | Body can be decoded | `POST`, `PUT` | `400` | `invalid request body` | `request body must be one JSON object of at most 64 KiB with valid member types` |
| 2 | Agent exists | all | `404` | `agent not found` | `agent not found` |
| 3 | Service in the path exists | item paths | `404` | `service not found` | `service not found` |
| 4 | Service in the body exists | `POST` | `400` | `validation failed` | `service <reference> not found`, or `service_id is required` |
| 5 | Service in the body is the one in the path | `PUT` | `400` | `validation failed` | `service_id must name the service in the path` |
| 6 | Requirement is absent | `POST` | `409` | `conflict` | `the agent already has a requirement for this service` |
| 7 | Requirement is present | `GET` item, `DELETE` | `404` | `service requirement not found` | `the agent has no requirement for this service` |
| 8 | Type, scope names, and scope combination are valid | `POST`, `PUT` | `400` | `validation failed` | Names the invalid member |
| 9 | The service defines each scope | `POST`, `PUT` | `400` | `validation failed` | `scope <scope> not found in service <display name>` |
| 10 | The resulting set is covered, and each mandatory permission set stays grantable | `POST`, `PUT`, `DELETE` | `400` | `validation failed` | The two existing messages of the full replacement |

- The two `GET` operations declare `400` only for an empty reference in the address, as the existing agent operations do. A nonempty reference that is not a UUID is looked up as a canonical ID, so a malformed one returns `404`.
- A `PUT` that equals the stored requirement stops after check 9 with `200`.
- An agent or service that is deleted during the request gives the same response as in checks 2 to 4.
- Storage timeouts return `504 operation timed out`. Other server failures return `500 internal server error` without details.
- A storage timeout before `COMMIT` stores nothing. A timeout during `COMMIT` can still commit in PostgreSQL without writing the audit record, and a failure of the service-name lookup after a committed change also returns `500` or `504`. After any `500` or `504` on `POST`, `PUT`, or `DELETE`, a client cannot assume nothing was stored and must read the current requirement and compare it with its intent before it repeats the request. If no other client wrote in the meantime, a repeated `PUT` stores nothing, a repeated `POST` returns `409`, and a repeated `DELETE` returns `404`. If another client did, a repeated `PUT` overwrites its change, a repeated `DELETE` removes a requirement that it added again, and a `409` does not show who added the requirement. There is no `If-Match` to prevent this.

## Version entry for `info.description`

```markdown
### Per-Agent Service Requirements (Admin API 4.5.0)

`/api/agents/{agent-id}/service-requirements` lists, adds, reads, sets, and removes the service
requirements of one agent, one service at a time, without sending the rest of the agent
definition. Concurrent changes to different services are all kept. The change is additive: a full
replacement with `PUT /api/agents/{agent-id}` works as before and is still the way to change
several requirements that depend on each other at once.
```

## Compatibility

- No existing operation, schema, or status code changes.
- A full replacement with an old copy of the agent still overwrites targeted changes.
- Version `4.5.0` is the next free minor version at the time of planning. If another change takes it first, use the next one.

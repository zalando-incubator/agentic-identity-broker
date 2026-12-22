# Contract: End-User API 2.6.0 — Capability Selection

**Target files**: `api/enduser/openapi.yaml` (`2.3.0` → `2.6.0`), `docs/api/enduser-api.md`, `docs/reference/api.md` | **Spec**: FR-001, FR-004, FR-006–FR-010, FR-015, FR-016, API-001–API-003, US1–US6 | **Research**: R5, R6, R9, R16

Every change is additive: a new member, or a new alternative for an existing value. A 2.3.0 client keeps working unchanged. Field names are snake_case, as in the existing consent schemas. Stakeholder approval is decision D1 in [plan.md](../plan.md).

## 1. Agent detail — `GET /api/consent/agents/{agent-id}`

`GetAgentDetailResponse.data` gains one required member, which the SPA uses to choose the consent screen (FR-016):

```yaml
    consent_granularity:
      type: string
      enum: [services, capabilities]
      description: >
        The agent's Consent Granularity. services shows the per-service consent screen; capabilities shows
        Read-only mode, presets and capability checkboxes. It does not change what a grant means.
```

`PermissionSetWithRequirement` gains one member. Existing members, including the derived `permission_set.service_scopes`, are unchanged.

```yaml
PermissionSetWithRequirement:
  properties:
    # permission_set, requirement_type: unchanged
    capabilities:
      type: array
      minItems: 1
      items: { $ref: '#/components/schemas/CapabilityOffer' }
      description: >
        The capabilities this agent may request in this set, in the set's order: the agent's effective
        capabilities, minus those that need a service outside the agent's service requirements.
        The consent screen shows only these (FR-001). Full is all of them.
    read_only_preset:      # required
      type: array
      items: { type: string, format: uuid }
      description: >
        The set's Read-only preset in set order: the offered capabilities that are read-only or mandatory.
    required_service_ids:  # required
      type: array
      items: { type: string, format: uuid }
      description: >
        Services that the agent's mandatory service requirements name and an offered capability needs
        (capability.RequiredServices). A capability selection must keep a capability for each.

The broker computes both lists, so the consent screen applies its preset and selection rules instead of
copies of them (architecture review F2).

CapabilityOffer:
  type: object
  required: [id, name, description, read_only, requirement_type, group, service_ids]
  properties:
    id: { type: string, format: uuid }
    name: { type: string }
    description: { type: string }
    read_only: { type: boolean }
    requirement_type:
      type: string
      enum: [mandatory, optional]
      description: Effective for this agent; mandatory if the set or the agent's entry says so.
    group:
      type: object
      required: [id, name]
      properties:
        id: { type: string, format: uuid }
        name: { type: string }
    service_ids:
      type: array
      minItems: 1
      items: { type: string, format: uuid }
      description: Services this capability needs. The SPA derives Connect Your Accounts from them (FR-006).
```

Example (Workspace Assistant, abbreviated):

```json
{
  "permission_set": { "id": "770e8400-e29b-41d4-a716-446655440001", "name": "Google Workspace", "...": "..." },
  "requirement_type": "mandatory",
  "capabilities": [
    { "id": "9a7e0000-0000-4000-8000-000000000001", "name": "View events", "description": "See your calendars and events",
      "read_only": true, "requirement_type": "mandatory",
      "group": { "id": "3f1c0000-0000-4000-8000-000000000001", "name": "Calendar" },
      "service_ids": ["880e8400-e29b-41d4-a716-446655440010"] },
    { "id": "9a7e0000-0000-4000-8000-000000000002", "name": "Create and edit events", "description": "Add events and change existing ones",
      "read_only": false, "requirement_type": "optional",
      "group": { "id": "3f1c0000-0000-4000-8000-000000000001", "name": "Calendar" },
      "service_ids": ["880e8400-e29b-41d4-a716-446655440010"] }
  ]
}
```

`CoveringPermissionSet` (in `requested_service_coverage[].covering_permission_sets[]`) gains:

```yaml
    covering_capabilities:
      type: array
      items:
        type: object
        required: [capability_id, supplied_required_scopes]
        properties:
          capability_id: { type: string, format: uuid }
          supplied_required_scopes: { type: array, items: { type: string } }
      description: >
        Offered capabilities of this set that need the requested service, with the agent-required
        scopes each one supplies. The Save gate unions them over the checked capabilities (research R9).
```

## 2. Grant request — `POST /api/consent/agents/{agent-id}/grants`

Each value of `granted_permission_sets` is one of two forms:

```yaml
CreateOrUpdateGrantRequest:
  properties:
    granted_permission_sets:
      type: object
      additionalProperties:
        oneOf:
          - type: array            # included-service form, sent by the services Consent Granularity
            items: { type: string, format: uuid }
            description: >
              Included service IDs. Keeps the meaning of capability-model FR-010: a service counts as
              required when a capability mandatory for the agent needs it, and including a service grants
              every listed capability whose services are all included. Never stored as an intent,
              even when the derived capabilities equal every offered capability (FR-015).
          - $ref: '#/components/schemas/CapabilitySelection'
      description: >
        Keys are permission set UUIDs. All values of one request use the same form; a request that mixes
        arrays and objects returns 400 invalid request. An optional set without a key is not granted.
    valid_until: # unchanged

CapabilitySelection:
  type: object
  minProperties: 1
  maxProperties: 1
  properties:
    intent:
      type: string
      enum: [full, read_only]
      description: >
        full grants every capability the agent's entry lists, now and after later changes (Full intent, FR-004, FR-011).
        read_only grants the read-only ones among them, now and after later changes, never a write capability
        (Read-only intent, plan.md R1). With a write capability mandatory for the agent, the request returns
        409 and the client sends the Read-only preset as granted_capability_ids.
    granted_capability_ids:
      type: array
      minItems: 1
      uniqueItems: true
      items: { type: string, format: uuid }
      description: >
        Explicit selection. It must include every capability mandatory for the agent and only offered capabilities.
        A selection equal to all offered capabilities is stored as Full intent, unless it also equals the Read-only preset; then it stays explicit. Either form is accepted for an agent of either Consent Granularity (FR-009).
```

The empty-object and empty-array revoke semantics are unchanged.

### Errors

| Condition | Status | `error` | `message` names |
|---|---|---|---|
| Mixed forms; object with both, neither or an unknown member; `intent` other than `full` or `read_only` | 400 | `invalid request` | — |
| Selection empty, duplicated, or not offered | 400 | `invalid capability selection` | permission set ID and capability ID |
| Capability-form selection missing a capability mandatory for the agent, for example from a screen opened before the operator made it mandatory; the grant is unchanged | 409 | `capability selection conflict` | permission set ID and capability ID |
| Selection without a capability for a mandatory service requirement the set can supply | 400 | `invalid capability selection` | permission set ID and service ID |
| `{"intent": "read_only"}` for a set with a write capability mandatory for the agent; the grant is unchanged | 409 | `read-only intent conflict` | permission set ID and the mandatory write capability IDs |
| Every existing condition | unchanged | unchanged | unchanged |

Example:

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

## 3. Grant response — `POST` (201) and `GET /api/consent/agents/{agent-id}/grants`

`UserGrant` gains two required members. `reconsent_required` is true when the grant authorizes nothing until the user approves again (`servicescope.ResolvedGrantEntries.Validity` fails). `capability_selections` is the authoritative view of a grant for both Consent Granularities. `granted_permission_sets` keeps its meaning as a derived projection: the services of the granted capabilities per set, with intents resolved, kept for the per-service screen. Likewise, the agent detail's `capabilities[]` is the authoritative offer and `service_scopes` its derived projection.

```yaml
UserGrant:
  required: [..., capability_selections, reconsent_required]
  properties:
    reconsent_required: { type: boolean, description: True when the grant authorizes nothing until the user approves again. }
    capability_selections:
      type: object
      additionalProperties:
        type: object
        required: [resolved_capability_ids]
        properties:
          intent: { type: string, enum: [full, read_only], description: The stored intent; absent for explicit IDs. }
          resolved_capability_ids:
            type: array
            items: { type: string, format: uuid }
            description: The capabilities the grant holds now, with the intent resolved at read time, in set order. Derived; for an intent entry it is not what is stored, and clients send the intent back to keep the approval. The name differs from the request's granted_capability_ids for that reason (plan.md, review naming).
      description: Keys are granted permission set UUIDs.
```

Example after Journey 2 Step 2:

```json
"capability_selections": {
  "770e8400-e29b-41d4-a716-446655440001": {
    "resolved_capability_ids": [
      "9a7e0000-0000-4000-8000-000000000001", "9a7e0000-0000-4000-8000-000000000002",
      "9a7e0000-0000-4000-8000-000000000004", "9a7e0000-0000-4000-8000-000000000007"
    ]
  }
}
```

## 4. Unchanged

- The token-exchange response, the AuthZEN permit and the OPA input (API-002). The Admin API change is in [admin-api.md](admin-api.md). The permit's `granted_capabilities` lists an intent entry's resolved capabilities and never the intent. The Grant Context grant version stays `grant.updated_at`, so it versions the stored grant, not its resolution: an intent grant can widen under an unchanged version. Result reuse stays safe because `ExchangeResultBinding` also binds the resource scope set (research R12).
- `DELETE …/grants`, `GET /api/consent/agents` and every other end-user path.

## 5. Contract tests

- `tests/integration/incremental_authorization_contract_test.go` asserts `info.version` `2.6.0`.
- A new `internal/adapters/http/handlers/consent/capability_selection_shapes_test.go` replaces the capability model's pin that grant responses never carry capability IDs (`capability_shapes_test.go`), asserting the 2.6.0 key sets of `UserGrant`, `CapabilityOffer`, agent detail `consent_granularity` and `CapabilitySelection` decoding, including every `400` row above.

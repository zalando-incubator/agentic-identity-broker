# Contract: Admin API 4.2.0 — Agent Consent Granularity

**Target files**: `api/admin/openapi.yaml` (`4.2.0` → `4.2.0`), `docs/reference/api.md` | **Spec**: FR-014, FR-016, API-002, US6 | **Research**: R16

The change is additive: one optional member on agent writes and one required member on agent responses. A 4.0.0 client that never sends the member keeps working. Its agents get the derived granularity.

## 1. Schemas

```yaml
ConsentGranularity:
  type: string
  enum: [services, capabilities]
  description: >
    Which consent screen users see for this agent. services: the per-service screen. capabilities:
    Read-only mode, presets and capability checkboxes. It does not change what a grant means.
    When omitted on create or replace, it is capabilities if any permission_sets entry lists
    capabilities, and services otherwise.

Agent:                    # response
  required: [..., consent_granularity]
  properties:
    consent_granularity: { $ref: '#/components/schemas/ConsentGranularity' }

AgentCreateRequest:       # POST /api/agents and the external-ID reconcile PUT /api/agents
  properties:
    consent_granularity: { $ref: '#/components/schemas/ConsentGranularity' }

AgentUpdateRequest:       # PUT /api/agents/{agent-id}
  properties:
    consent_granularity: { $ref: '#/components/schemas/ConsentGranularity' }
```

## 2. Write semantics

| Request | Omitted | `null` | Value |
|---|---|---|---|
| `POST /api/agents` | derived | `400 validation failed` | stored |
| `PUT /api/agents/{agent-id}`, external-ID reconcile `PUT /api/agents` (create or update) | derived again from the request's `permission_sets` | `400 validation failed` | replaced |

Add the row to the update-branch field policy table of the reconcile `PUT /api/agents` and to the `PUT /api/agents/{agent-id}` description. An unknown value is `400 validation failed`.

The no-op comparison of the reconcile `PUT /api/agents` includes the resulting value. A replay that derives the same value writes nothing, and one that changes it is an update with an `agents.agent.updated` record.

## 3. Examples

Add one example of each to `POST /api/agents`: a definition without capability lists that returns `services`, and one with `consent_granularity: capabilities` set explicitly. Use the bodies of spec Journey 5.

## 4. Unchanged

Every other agent member, the capability-group, permission-set and service paths, and every error code.

## 5. Contract tests

- The agent handler tests in `internal/adapters/http/handlers/admin/agents_handler_test.go` and `agents_reconcile_test.go` assert the derived value for both definitions, the explicit value, re-derivation on `PUT` when omitted, `400` for `null` and unknown values, and the response key set with `consent_granularity`.
- No test pins the Admin API version today; the US6 Admin API E2E asserts the member.

# Contract: Admin API 4.0.0 — Capability Groups and Capability-Based Permission Sets

**Target file**: `api/admin/openapi.yaml` (`info.version: 3.3.0` → `4.0.0`) | **Spec**: API-001, FR-021, FR-022, US1.1–US1.6 | **Research**: R3, R11

This contract needs stakeholder approval before implementation (Constitution IV, X). The OpenAPI change lands in Phase 2c, before any handler code.

## Versioning

- This is a breaking change on the existing routes, so the version becomes `4.0.0`. There is no versioned route, compatibility field or alias. This follows ARCHITECTURE.md § 5 and the precedent of ADR `047-unique-agent-external-id-reconcile`.
- `info.description` gains a 4.0.0 change summary. `docs/guides/manage-agents-and-services.md` gains "Migrate administrative consumers to Admin API 4.0.0".

## New resources

| Method | Path | Success | Errors |
|---|---|---|---|
| `GET` | `/api/capability-groups` | `200` `CapabilityGroupListResponse` | 401, 403 |
| `POST` | `/api/capability-groups` | `201` `CapabilityGroupResponse`, `Location` | 400, 401, 403 |
| `GET` | `/api/capability-groups/{capability-group-id}` | `200` `CapabilityGroupResponse` | 401, 403, 404 |
| `PUT` | `/api/capability-groups/{capability-group-id}` | `200` `CapabilityGroupResponse` | 400, 401, 403, 404, 409 |
| `DELETE` | `/api/capability-groups/{capability-group-id}` | `204` | 401, 403, 404, 409 |

- **Path ID**: `{capability-group-id}` accepts a UUID or the group's canonical ID, like `PermissionSetId`.
- **Prefer header**: `PreferCanonicalReferences` applies to every response that holds nested `service_id` or `capability_id` references.
- **Listing and authentication**: The list returns every group in `items`, without pagination, like the permission-set list. Clients must not rely on its order. Authentication follows the existing scheme.
- **Error bodies**: These use the existing error envelope.

### Schemas

```yaml
CapabilityGroupRequest:          # POST and PUT (full replacement)
  type: object
  required: [name, description, capabilities]
  properties:
    canonical_id: { $ref: '#/components/schemas/CanonicalId' }   # optional; omitted or null on PUT clears it (a permission-set PUT keeps an omitted one)
    name:        { type: string, minLength: 1, maxLength: 255 }
    description: { type: string, minLength: 1 }
    capabilities:
      type: array
      minItems: 1
      items: { $ref: '#/components/schemas/CapabilityRequest' }

CapabilityRequest:
  type: object
  required: [canonical_id, name, description, read_only, service_scopes]
  properties:
    id:           { type: string, format: uuid, description: "PUT only: keeps this capability's identity. Unknown or foreign IDs are 400, and so is an id on POST." }
    canonical_id: { $ref: '#/components/schemas/CanonicalId' }   # required, globally unique across capabilities
    name:         { type: string, minLength: 1, maxLength: 255 }
    description:  { type: string, minLength: 1 }
    read_only:    { type: boolean, description: "Operator classification. Stored and returned, never verified against the scopes, no runtime effect in 4.0.0." }
    service_scopes:
      type: array
      minItems: 1
      items: { $ref: '#/components/schemas/CapabilityServiceScope' }

CapabilityServiceScope:
  type: object
  required: [service_id, scopes]
  properties:
    service_id: { type: string, description: UUID or service canonical ID }
    scopes:     { type: array, uniqueItems: true, items: { type: string, minLength: 1 } }   # may be empty only when the service defines no scopes

CapabilityGroupResponse:
  allOf:
    - $ref: '#/components/schemas/CapabilityGroupRequest'
    - type: object
      required: [id, created_at, updated_at]
      properties:
        id: { type: string, format: uuid }
        capabilities: { type: array, items: { $ref: '#/components/schemas/CapabilityResponse' } }
        created_at: { type: string, format: date-time }
        updated_at: { type: string, format: date-time }

CapabilityResponse:              # CapabilityRequest with id required
```

### Rules

- **Capability canonical ID**: Each capability's `canonical_id` is required. It is unique within the request and globally across capabilities, and follows the canonical-ID format: 1–128 characters of `[A-Za-z0-9._-]`, not UUID-shaped. A violation is `400` (US1.2).
- **Group canonical ID**: Optional; when present it is unique among groups (`400`).
- **Service scopes**: `service_scopes` needs at least one entry with no duplicate service. Every service must exist (`400`). Scopes are non-blank and unique; they are required (`400`, `scopes are required for a scoped service`) only when the service defines scopes, so a scope-less service takes an empty list. Scope values are not checked against the service's scope list, as for the 3.1.0 permission-set scopes.
- **Fixed services (`400`, FR-022)**: On `PUT`, a capability with an `id` must name the same set of services as the stored capability. Adding or removing a service is `400` (`service_scopes services of an existing capability cannot be changed`), following the `kind cannot be changed` precedent. Its scopes within each service may change.
- **Fixed canonical ID (`400`, FR-022)**: On `PUT`, a capability with an `id` must keep its stored `canonical_id`. A rename is `400` (`canonical_id of an existing capability cannot be changed`). Policies key on the canonical ID, so a rename would silently change what existing grants allow.
- **Metadata**: Capability groups carry no `metadata` in 4.0.0. Admin API 4.1.0 adds it additively; see § Admin API 4.1.0 below.
- **`PUT` matching by `id`**: A capability with an `id` that belongs to this group is updated. One without an `id` is created. A stored capability that is omitted is deleted, which is `409` when a permission set includes it or an active grant references it (US1.5, FR-008).
- **Group `DELETE`**: `409` under the same reference rule for any of the group's capabilities. Nothing changes on `409`.

## Changed: Permission sets (`/api/permission-sets`, `/api/permission-sets/{permission-set-id}`)

```yaml
CreatePermissionSetRequest:
  type: object
  required: [name, description, capabilities]
  properties:
    canonical_id: { $ref: '#/components/schemas/CanonicalId' }
    name:         { type: string }
    description:  { type: string }
    capabilities:
      type: array
      minItems: 1          # no maxItems (FR-003)
      items: { $ref: '#/components/schemas/CapabilityEntry' }
    metadata:     { $ref: '#/components/schemas/ObjectMetadata' }   # unchanged from 3.1.0
  not:
    required: [service_scopes]

CapabilityEntry:
  type: object
  required: [capability_id, requirement_type]
  properties:
    capability_id:    { type: string, description: UUID or capability canonical ID }
    requirement_type: { type: string, enum: [mandatory, optional] }

PermissionSetResponse:
  # id, canonical_id, name, description, metadata, created_at, updated_at as today
  capabilities:
    type: array
    items:
      type: object
      required: [capability_id, canonical_id, requirement_type]
      properties:
        capability_id:    { type: string }   # UUID, or canonical ID with Prefer reference-id=canonical
        canonical_id:     { type: string }   # always present: the policy key
        requirement_type: { type: string, enum: [mandatory, optional] }
```

- `service_scopes` is removed from requests, and the request `ServiceScope` schema is deleted. Responses keep `service_scopes` as a deprecated, read-only `PermissionSetServiceScope` list derived by `capability.SetServiceView`: per service, the union of the capabilities' scopes, `mandatory` when a mandatory entry needs the service, rendered with service canonical IDs under `Prefer: reference-id=canonical`. Requests that send it are processed with it ignored. `metadata` keeps its 3.1.0 schema and write semantics (ADR `20261127-130441-object-labels-annotations`).
- **Request rules (`400`)**:
  - `capabilities` is empty.
  - An entry is duplicated.
  - An entry references an unknown capability.
- **Update rule (`409`)**: An update returns `409` when it drops a capability that an agent entry lists, makes mandatory a capability that an agent entry marks optional, newly leaves an agent's service requirement without a covering capability, or newly leaves a mandatory set ungrantable for the agent (FR-021, US1.6; research R3). The service computes both for the stored set and for the update and rejects only what the update adds. It also returns `409` when the agents that reference the set change while the update runs.
- **Filter**: `GET /api/permission-sets?service_id=` keeps working. It matches sets that include any capability that needs the service.

## Changed: Agent permission-set entries

```yaml
AgentPermissionSetEntry:
  type: object
  required: [permission_set_id, requirement_type]
  properties:
    permission_set_id: { type: string }
    requirement_type:  { type: string, enum: [mandatory, optional] }
    capabilities:
      type: array
      minItems: 1
      description: Omit to use every capability of the set with the set's requirement types.
      items: { $ref: '#/components/schemas/CapabilityEntry' }
```

- **Rules (`400`, US1.4)**:
  - Every listed capability must be in the set.
  - There are no duplicates.
  - An entry may not mark `optional` a capability the set marks `mandatory`.
  - An empty array is invalid.
- **Accepted**: Restating mandatory, tightening optional to mandatory, and listing a subset.
- **Operations**: The rules apply to `POST /api/agents`, `PUT /api/agents/{agent-id}` and the collection reconcile `PUT /api/agents?external_id=`.
- **Reconcile no-op**: A capability list counts as part of the definition for the reconcile no-op comparison.
- **Responses**: `PermissionSetDeclarationResponse` echoes `capabilities` (each `{capability_id, requirement_type}`) only when stored. `capability_id` is the UUID, or the capability canonical ID with `Prefer: reference-id=canonical`.
- **Service coverage**: The coverage rule (agents `FR-019`: service requirements must be covered by the declared sets) now gathers services through the sets' capabilities.

## Admin API 4.1.0 — Capability group and capability metadata (issue #730)

**Spec**: API-005, FR-025–FR-028, US4.1–US4.3 | **ADR**: `20261211-142229-capability-object-metadata`

- `info.version` becomes `4.1.0`, and `info.description` gains a 4.1.0 change summary. The change is additive.
- `CapabilityGroupRequest`, `CapabilityGroupResponse` and `CapabilityRequest` gain the optional `metadata: { $ref: '#/components/schemas/ObjectMetadata' }`. `CapabilityResponse` inherits it through `allOf`.
- Write semantics: a sent `metadata` replaces both maps of the group or capability, an omitted map inside it means empty, and `{}` clears. An omitted `metadata` means empty on `POST` and for a capability without `id`; a `PUT` keeps the stored metadata of the group and of each capability kept by `id`. Keys are never merged. The `ObjectMetadata` description states this one rule for every Admin resource (ADR `20261211-151203-uniform-object-metadata-omission`, issue #581). It also changes Agent `PUT`, Agent collection `PUT` and Permission Set `PUT`, which cleared metadata on omission before 4.1.0.
- Validation: the group's metadata, then each capability's in request order, before any service lookup. The fixed messages of ADR `20261127-130441-object-labels-annotations` apply; a capability's message is prefixed `capabilities[<index>]: `. Status `400`, error `validation failed`.

  ```json
  { "error": "validation failed", "message": "capabilities[1]: metadata.labels contains an invalid key" }
  ```

- Body limit: a capability-group request body is at most 2 MiB (was 512 KiB). A larger body is `400 invalid request body`.
- Responses omit `metadata` when both maps are empty and omit an empty map, as for the other resources. Permission-set capability entries, canonical references and End-User API responses do not carry capability metadata.

## Unchanged

- Error envelopes, ETags, authentication, other resources and session sweep are unchanged.
- The Admin API does not expose grants, so no grant schema changes here.

## Contract tests

- `tests/e2e/permission_sets_test.go` (rewritten for capability entries) and a new `tests/e2e/capability_groups_test.go` cover US1.1–US1.6.
- `tests/e2e/capability_metadata_test.go` covers US4.1–US4.3. `internal/adapters/http/handlers/admin/capability_groups_metadata_test.go` covers every metadata rejection on `POST` and `PUT`, the member checks, and the body limit.
- The existing OpenAPI lint and validation run in `just check`.

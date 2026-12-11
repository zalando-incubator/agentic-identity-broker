# Data Model: Capability Model for Permission Sets

**Feature**: `specs/20261127-140720-capability-model` | **Spec**: [spec.md](spec.md) | **Research**: [research.md](research.md)

## Typed IDs (ADR `013-strongly-typed-entity-ids`)

Add both to `uuidTypes` in `internal/domain/id/gen_ids.go`, regenerate `uuid_ids_gen.go`, and list them in `internal/domain/id/AGENTS.md`:

| Type | Prefix label |
|---|---|
| `CapabilityGroupID` | `capability_group` |
| `CapabilityID` | `capability` |

## Domain entities (`internal/domain/storage/capability.go`)

### CapabilityGroup (aggregate root)

| Field | Type | Rules |
|---|---|---|
| `ID` | `id.CapabilityGroupID` | Non-zero on `Validate`; generated on create |
| `CanonicalID` | `*string` | Optional; `storage.ValidateCanonicalID` (1–128 characters); unique among groups |
| `Name` | `string` | Required, ≤255 |
| `Description` | `string` | Required |
| `Capabilities` | `[]Capability` | At least one; order preserved |
| `ObjectMetadata` | `model.ObjectMetadata` | Admin-only labels and annotations; `Validate` in the entity validator; a sent value replaces both maps; an omitted value is empty on create and kept on update (FR-025, FR-026). No runtime effect |
| `CreatedAt`, `UpdatedAt` | `time.Time` | Set by the repository |

**Invariants**:

- Every capability belongs to this group.
- Capability canonical IDs are unique within the request and globally (enforced by the database).
- No two capabilities share an `ID`.

### Capability (entity inside the group)

| Field | Type | Rules |
|---|---|---|
| `ID` | `id.CapabilityID` | Generated when absent from a create or `PUT` |
| `GroupID` | `id.CapabilityGroupID` | Set by the aggregate |
| `CanonicalID` | `string` | **Required**; `canonical.Validate` (1–128, `[A-Za-z0-9._-]`, not UUID-shaped); globally unique |
| `Name` | `string` | Required, ≤255 |
| `Description` | `string` | Required |
| `ReadOnly` | `bool` | Required in the API (no default). The operator's classification: stored and returned, never verified against `ServiceScopes`, and not acted on in this feature (FR-002) |
| `ServiceScopes` | `[]CapabilityServiceScope` | At least one; no duplicate `ServiceID`. The set of `ServiceID`s is fixed after creation: a `PUT` that adds or removes one for an existing capability is `400` (FR-022). Scopes within a service may change |
| `ObjectMetadata` | `model.ObjectMetadata` | Admin-only labels and annotations; `Validate` in the entity validator; a sent value replaces both maps; an omitted value is kept for a capability kept by `id` and empty for a new one (FR-025, FR-026). Never copied into permission-set entries, grants or policy input (FR-028) |

### CapabilityServiceScope (value object)

| Field | Type | Rules |
|---|---|---|
| `ServiceID` | `id.ServiceID` | Non-zero; references an existing service (application check plus `RESTRICT` FK) |
| `Scopes` | `[]string` | Non-blank, no duplicates. At least one when the service defines scopes (`scopes are required for a scoped service`); may be empty for a scope-less service. Values are not checked against the service's scope list, as for the former `ServiceScope` |

### CapabilityEntry (value object)

| Field | Type | Rules |
|---|---|---|
| `CapabilityID` | `id.CapabilityID` | Non-zero |
| `RequirementType` | `RequirementType` | `mandatory` or `optional`, required |

### PermissionSet (changed)

The `ServiceScopes []ServiceScope` field is replaced by `Capabilities []CapabilityEntry`, which needs at least one entry, no duplicates and no upper bound (FR-003). Every entry must reference an existing capability. The `ServiceScope` type and its per-service `RequirementType` are removed from the permission set.

### AgentPermissionSetEntry (changed)

`Capabilities []CapabilityEntry` is added, with `json:"capabilities,omitempty"`.

- `nil` means every set entry with the set's requirement types (FR-007).
- An empty array is invalid, so the API rejects `[]`.
- Agent validation (`agents.Service`, at create, update and reconcile) checks against the resolved set:
  - every entry's capability is in the set (`400` otherwise);
  - there are no duplicates;
  - no entry marks `optional` a capability the set marks `mandatory` (`400`, FR-005).

### GrantedPermissionSetEntry (changed)

`IncludedServiceIDs []id.ServiceID` is replaced by `GrantedCapabilityIDs []id.CapabilityID` (JSON `granted_capability_ids`). `UserGrant.Validate` requires at least one ID per entry, each non-zero, with no duplicates. Feature 2 adds Full intent (FR-009).

### AgentReference (value object)

The expected-reference argument of `PermissionSetRepository.Update` (§ Ports, FR-021). It is never persisted.

| Field | Type | Rules |
|---|---|---|
| `AgentID` | `id.AgentID` | Non-zero |
| `UpdatedAt` | `time.Time` | The agent's `updated_at` as read by `permissionset.Service` |

## Derived views (domain functions, no storage)

### Rule ownership

Every capability rule below is a pure function in `internal/domain/capability/rules.go`, which imports only `id` and `storage`. No other package re-implements one:

| Function | Rule | Callers |
|---|---|---|
| `Effective(set, agentEntry)` | Effective capabilities (FR-005–FR-007) | `permissionset`, `agents`, `consent`, `servicescope`, `tokenexchange` |
| `ForIncludedServices(effective, defs, included)` | Capabilities that an included-service request grants, and its two rejections (FR-010, research R5) | `consent.GrantConsent`, `servicescope` consent candidates |
| `ServiceView(effective, defs)` | Listed services and their per-agent requirement type (research R6) | `consent` read models |
| `IncludedServices(grantedIDs, defs)` | Derived included services of a grant entry (FR-015) | `consent`, `servicescope.Cover`, `tokenexchange` |
| `UncoveredRequirements(agent, sets, defs)` | Service requirements no declared set covers through a capability | `agents` (agent write), `permissionset` (set update, FR-021) |

`defs` is a `map[id.CapabilityID]storage.Capability`. Consumers obtain it from one cached `capability.Resolver` (`GetByIDs`, 60 s TTL like `permissionset.Service`), which `capability.Service` implements and `internal/app/builder.go` injects into `permissionset`, `agents`, `consent`, `tokenexchange` and the `servicescope` `Evaluator` and `Resolver`. Those two already held a permission-set lookup and now also resolve capability definitions; the pure `servicescope` functions (`Cover`, `Evaluate`) take `defs` as a parameter, as they take permission sets. Each decision resolves the sets first, then every capability those sets and the grant reference in one `GetByIDs` call; a referenced capability missing from the result fails closed with the existing missing-permission-set response (`access_denied`, detail `grant_permission_set_missing`, consent `error_uri`; FR-012). Because a capability's services are fixed (FR-022), a cached definition can be stale only in its scopes, which is today's staleness bound for set scopes. PostgreSQL readers use the `user_grant_included_services` view (below) for the same derivation, and the handlers only render the read models that `consent.Service` returns.

### EffectiveCapability

`capability.Effective(set, agentEntry) []EffectiveCapability` returns `{CapabilityID, RequirementType}`:

- the agent entry's list, or every set entry when the agent entry has none;
- `RequirementType` is `mandatory` if the set entry or the agent entry says mandatory (FR-006);
- order follows the set's entry order.

### Derived service view (end-user API, unchanged shape)

For each effective capability's services:

- The service is listed when any effective capability needs it.
- It is `mandatory` when any capability that is mandatory for the agent needs it.

### Derived included services (policy and read models, FR-015)

For a grant entry, the included services are the union of the services of its granted capabilities. This feeds:

- `granted_permission_sets` in the token-exchange response and in OPA input;
- the end-user grant read model;
- the AuthZEN `permission_sets[].services`, whose scopes are the union over the granted capabilities for that set.

### Granted capability references (FR-014)

One `{id, canonical_id}` reference per granted capability in a grant, unioned across entries, de-duplicated by `id` and sorted bytewise by `canonical_id`. This is the reference shape that the permit's `agent` and `permission_sets` entries use, with `canonical_id` always present because capabilities require it.

## Relationships and lifecycle

```mermaid
erDiagram
  capability_groups ||--|{ capabilities : owns
  capabilities ||--|{ capability_service_scopes : carries
  thirdparty_oauth2_services ||--o{ capability_service_scopes : "RESTRICT"
  permission_sets ||--|{ permission_set_capabilities : includes
  capabilities ||--o{ permission_set_capabilities : "RESTRICT"
  agents ||--o{ permission_sets : "JSONB permission_sets[].capabilities[]"
  user_grants ||--o{ permission_sets : "JSONB granted_permission_sets[].granted_capability_ids[]"
```

| Change | Behavior |
|---|---|
| Delete a group | `409` if any of its capabilities is included by a set or referenced by an active grant; otherwise the group and its capabilities and scopes are removed (CASCADE inside the group) |
| `PUT` a group without a capability it had | Same `409` rule for the omitted capability |
| Update a set and drop a capability | `409` if an agent entry lists it, or if an agent's service requirement would lose its last covering capability (FR-021, R3); allowed if only grants reference it, after which exchange fails closed for those grants (US3.4) |
| Update a set and make a capability mandatory | `409` if an agent entry marks it `optional` (R3) |
| `PUT` a group that adds or removes a service of an existing capability | `400`; nothing changes (FR-022) |
| Add a capability to a set | Agents without a capability list see it on next consent; existing grants do not hold it |
| Delete a service | Blocked while any capability scope references it (`RESTRICT`), replacing today's set-scope check |

## PostgreSQL schema (migration `055_capability_catalogue`, `056_permission_set_capabilities` and `057_user_grant_capabilities`)

All `SELECT`s list explicit columns. Up and down SQL are specified in [contracts/migrations-055-057.md](contracts/migrations-055-057.md).

```sql
CREATE TABLE capability_groups (
    id           UUID PRIMARY KEY,
    canonical_id VARCHAR(128),
    name         VARCHAR(255) NOT NULL,
    description  TEXT NOT NULL,
    created_at   TIMESTAMP NOT NULL DEFAULT CURRENT_TIMESTAMP,
    updated_at   TIMESTAMP NOT NULL DEFAULT CURRENT_TIMESTAMP
);
CREATE UNIQUE INDEX uq_capability_groups_canonical_id ON capability_groups (canonical_id) WHERE canonical_id IS NOT NULL;

CREATE TABLE capabilities (
    id           UUID PRIMARY KEY,
    group_id     UUID NOT NULL,
    position     INTEGER NOT NULL,
    canonical_id VARCHAR(128) NOT NULL,
    name         VARCHAR(255) NOT NULL,
    description  TEXT NOT NULL,
    read_only    BOOLEAN NOT NULL,
    created_at   TIMESTAMP NOT NULL DEFAULT CURRENT_TIMESTAMP,
    updated_at   TIMESTAMP NOT NULL DEFAULT CURRENT_TIMESTAMP,
    CONSTRAINT fk_capabilities_group FOREIGN KEY (group_id) REFERENCES capability_groups (id) ON DELETE CASCADE,
    CONSTRAINT uq_capabilities_canonical_id UNIQUE (canonical_id),
    CONSTRAINT uq_capabilities_group_position UNIQUE (group_id, position)
);

CREATE TABLE capability_service_scopes (
    capability_id UUID NOT NULL,
    service_id    UUID NOT NULL,
    position      INTEGER NOT NULL,   -- service order within the capability
    scopes        JSONB NOT NULL,
    PRIMARY KEY (capability_id, service_id),
    CONSTRAINT fk_capability_service_scopes_capability FOREIGN KEY (capability_id) REFERENCES capabilities (id) ON DELETE CASCADE,
    CONSTRAINT fk_capability_service_scopes_service FOREIGN KEY (service_id) REFERENCES thirdparty_oauth2_services (id) ON DELETE RESTRICT
);

CREATE TABLE permission_set_capabilities (
    permission_set_id UUID NOT NULL,
    capability_id     UUID NOT NULL,
    position          INTEGER NOT NULL,
    requirement_type  TEXT NOT NULL CHECK (requirement_type IN ('mandatory', 'optional')),
    PRIMARY KEY (permission_set_id, capability_id),
    CONSTRAINT fk_permission_set_capabilities_set FOREIGN KEY (permission_set_id) REFERENCES permission_sets (id) ON DELETE CASCADE,
    CONSTRAINT fk_permission_set_capabilities_capability FOREIGN KEY (capability_id) REFERENCES capabilities (id) ON DELETE RESTRICT,
    CONSTRAINT uq_permission_set_capabilities_position UNIQUE (permission_set_id, position)
);
CREATE INDEX idx_permission_set_capabilities_capability ON permission_set_capabilities (capability_id);
CREATE INDEX idx_capability_service_scopes_service ON capability_service_scopes (service_id);

CREATE VIEW user_grant_included_services (grant_id, permission_set_id, service_id) AS
    SELECT ug.id, (entry ->> 'permission_set_id')::uuid, css.service_id
    FROM user_grants ug
    CROSS JOIN LATERAL jsonb_array_elements(ug.granted_permission_sets) AS entry
    CROSS JOIN LATERAL jsonb_array_elements_text(entry -> 'granted_capability_ids') AS cap(capability_id)
    JOIN capability_service_scopes css ON css.capability_id = cap.capability_id::uuid;

DROP TABLE permission_set_service_scopes;
```

The view repeats a row when two granted capabilities of one entry need the same service. It has no `DISTINCT`, so PostgreSQL inlines it and applies a reader's principal filter first; its readers deduplicate with `COUNT(DISTINCT …)`, `SELECT DISTINCT` or `EXISTS`.

The view is the only SQL form of the derived-included-services rule (FR-015). It holds no data of its own.

The migration names every foreign key, so the PostgreSQL adapter maps violations by constraint name: `fk_permission_set_capabilities_capability` becomes `409` (a set still includes the capability), and the unique constraints `uq_capabilities_canonical_id` and `uq_capability_groups_canonical_id` become `400`. The `position` columns keep the request order of capabilities in a group, of services in a capability and of entries in a set.

The group's `ON DELETE CASCADE` reaches its capabilities. The `RESTRICT` from `permission_set_capabilities` makes the database reject deleting a set-referenced capability even if the advisory check races.

**JSONB shapes after `055`**:

```json
// agents.permission_sets[]
{ "permission_set_id": "<uuid>", "requirement_type": "mandatory",
  "capabilities": [ { "capability_id": "<uuid>", "requirement_type": "optional" } ] }

// user_grants.granted_permission_sets[]
{ "permission_set_id": "<uuid>", "granted_capability_ids": ["<uuid>"] }
```

**Queries that change**:

- `user_grants.go`, `CountAgentsByPrincipalAndServiceID` and `ListByPrincipalAndServiceID` read services from `user_grant_included_services`.
- `thirdparty_provider.go`, the dependent-agents query of a service session, reads services from `user_grant_included_services`.
- `PermissionSetRepository.List(serviceID)` and `CountPermissionSetsForService` join through `permission_set_capabilities` and `capability_service_scopes`.

## PostgreSQL schema (migration `058_capability_metadata`, issue #730)

`capability_groups` and `capabilities` each gain `labels JSONB NOT NULL DEFAULT '{}'` and `annotations JSONB NOT NULL DEFAULT '{}'`, with the named checks `chk_<table>_labels_object` and `chk_<table>_annotations_object` (`jsonb_typeof(...) = 'object'`). Both directions lock the two tables `ACCESS EXCLUSIVE ... NOWAIT` under `statement_timeout = '1s'`, as `051_object_metadata` does. The repository's `capabilityGroupColumns` and `capabilityColumns` include both columns, so the resolver behind token exchange reads them too; reads rebuild the value with `RestoreObjectMetadata` and fail with an unknown storage error when a column is not a JSON object of strings (DB-006).

## Ports (`internal/ports/storage.go`)

| Interface | Methods (≤7, ISP) |
|---|---|
| `CapabilityGroupRepository` | `Create`, `Get`, `Update`, `Delete (bool, error)`, `List` |
| `CapabilityRepository` | `GetByIDs`, `CountPermissionSetsReferencingCapability` |
| `UserGrantRepository` (changed) | Adds `CountActiveGrantsReferencingCapability`, beside today's `CountGrantsReferencingPermissionSet`, so every JSONB query over `user_grants` stays in one repository |
| `CapabilityCanonicalIDRepository` | `ResolveGroupCanonicalID`, `ResolveCapabilityCanonicalID`, `CanonicalIDs` |
| `PermissionSetRepository` (changed) | `Create` persists capability entries. `Update(ctx, ps, expected []storage.AgentReference)` persists them and, in a serializable transaction, returns `ErrorKindConflict` when the agents that reference the set differ from `expected` (agent ID and `updated_at`). The check compares references only; the FR-021 rule stays in `permissionset.Service`. `List(serviceID)` and `CountPermissionSetsForService` join through capabilities |
| `AgentPermissionSetReferenceRepository` (new) | `ListByPermissionSet(ctx, id.PermissionSetID) ([]storage.Agent, error)`, used by the FR-021 check. It returns whole agents because the coverage part of the rule needs each agent's service requirements and all its declared sets. `CountAgentsReferencingPermissionSet` stays for deletion |

The PostgreSQL adapter implements every method (ADR `20261204-150000-postgres-only-storage`).

## Validation error mapping

| Condition | Domain error | HTTP |
|---|---|---|
| Missing, invalid or duplicate canonical ID; missing service scopes; services or canonical ID of an existing capability changed (FR-022); `read_only` absent; empty capability list; duplicate entry; unknown capability or service; `service_scopes` on a permission-set request; agent entry not a subset; agent relaxes mandatory | `ErrorKindValidation` | 400 |
| Referenced capability or group deleted; set change invalidates an agent entry or leaves a service requirement uncovered; agent references changed during the set update | `ErrorKindConflict` | 409 |
| Capability canonical ID already used (unique violation) | `ErrorKindValidation` | 400 (US1.2) |
| Consent: mandatory capability needs an excluded service; included service yields no capability | `ErrInvalidServiceInclusion` | 400 |
| Exchange or permit: granted capability no longer in set | `access_denied`, detail `grant_permission_set_missing` | 403 or AuthZEN deny with consent URL |
| Exchange or permit: granted capability not in the agent's effective list | `access_denied`, detail `grant_permission_set_undeclared` | 403 or AuthZEN deny |

## Glossary additions (`ARCHITECTURE.md`)

- **Capability**, **Capability Group**, **Capability Entry**, **Capability Service Scope**, **Effective Capability**, with the role statements of spec.md § Entities.
- Revised: **PermissionSet**, **AgentPermissionSetEntry**, **GrantedPermissionSetEntry**, **Grant Context**, and **Canonical ID** (required, globally unique and a runtime policy key for capabilities; still optional for agents, providers and permission sets).
- Removed: **ServiceScope**, replaced by Capability Service Scope.
- Replace the stale **granted_permission_set_ids** entry with **GrantedPermissionSetEntry**, because the entry is being edited anyway.

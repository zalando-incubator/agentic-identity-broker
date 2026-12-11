---
title: "Permission sets"
description: Living specification of how an administrator bundles capabilities into named permission sets and declares which ones an agent needs. Every example on this page is checked against tests.
---

# Permission sets

A provider scope such as `repo:read` means little to most users. A **Capability** names one thing
that an agent may do and lists the scopes that it needs. A **PermissionSet** bundles capabilities
under a name and a description that a user can understand. This page describes how an
administrator defines permission sets, attaches them to an **Agent**, and removes them, in the
order an administrator meets the behavior.

:::note How to read this page
This is a living specification. A badge after a sentence links to the test that proves it and
names its type: "e2e test" for an acceptance scenario on a running broker, "integration test", or
"unit test". Each HTTP exchange shown here is compared with what its scenario really sent and
received. `just living-docs` runs the comparison and fails when the page and the broker disagree.
UUIDs and timestamps are synthetic. The check compares timestamps by shape and UUIDs by which of
them are equal.
:::

## The cast

The administrator `admin@example.com` works through the admin API. The broker already knows two
third-party services:

| Service | UUID | Scopes |
|---|---|---|
| *GitHub* | `880e8400-e29b-41d4-a716-446655440010` | `repo:read`, `user:email` |
| *Google* | `880e8400-e29b-41d4-a716-446655440020` | `calendar.read` |

The administrator wants users such as Alice to see "GitHub Read Access" on the consent screen, not
a list of scope strings. The administrator also wants to say which permission sets the
*Research Assistant* and other agents cannot work without.

Each scenario behind this page creates its own data. For that reason, the names of permission sets
and agents differ between the examples.

## A permission set bundles capabilities

A permission set does not list scopes. It lists capabilities, and the capabilities carry the
scopes. The administrator therefore defines a capability first.

### A capability carries the scopes

A capability belongs to a **Capability Group**. The group is the administrator's catalogue unit
and has no other effect. A capability has a canonical ID, a name, a description, the flag
`read_only`, and one or more **Capability Service Scope** entries. Each entry pairs one service
with scopes of that service. The administrator creates a group together with its capabilities.
This is the first call of the scenario: `example:permission-sets.define.create`

```http example="permission-sets.define.create"
POST /api/capability-groups HTTP/1.1
X-Remote-User: admin@example.com
Content-Type: application/json

{
  "name": "GitHub Read Access",
  "description": "Capabilities of GitHub Read Access",
  "capabilities": [
    {
      "canonical_id": "cap-aa0e8400-e29b-41d4-a716-446655440001",
      "name": "GitHub Read Access",
      "description": "Capability of GitHub Read Access",
      "read_only": false,
      "service_scopes": [
        {
          "service_id": "880e8400-e29b-41d4-a716-446655440010",
          "scopes": ["repo:read", "user:email"]
        }
      ]
    }
  ]
}

HTTP/1.1 201 Created
Location: /api/capability-groups/660e8400-e29b-41d4-a716-446655440001
Content-Type: application/json

{
  "id": "660e8400-e29b-41d4-a716-446655440001",
  "canonical_id": null,
  "name": "GitHub Read Access",
  "description": "Capabilities of GitHub Read Access",
  "capabilities": [
    {
      "id": "990e8400-e29b-41d4-a716-446655440001",
      "canonical_id": "cap-aa0e8400-e29b-41d4-a716-446655440001",
      "name": "GitHub Read Access",
      "description": "Capability of GitHub Read Access",
      "read_only": false,
      "service_scopes": [
        {
          "service_id": "880e8400-e29b-41d4-a716-446655440010",
          "scopes": ["repo:read", "user:email"]
        }
      ]
    }
  ],
  "created_at": "2026-10-30T09:00:00Z",
  "updated_at": "2026-10-30T09:00:00Z"
}
```

The scenario generates the canonical ID of the capability and uses one name for the group, the
capability, and the permission set. An administrator would select a canonical ID such as
`github-read-repositories`. The broker gives the capability a UUID of its own.

### A permission set lists capability entries

A permission set has a name, a description, and a list of **Capability Entry** values. Each entry
names one capability and says whether it is `mandatory` or `optional`. The administrator creates
the set with one call. The broker returns the new UUID and says where the set lives:

```http example="permission-sets.define.create"
POST /api/permission-sets HTTP/1.1
X-Remote-User: admin@example.com
Content-Type: application/json

{
  "name": "GitHub Read Access",
  "description": "Read repository contents and user profile from GitHub",
  "capabilities": [
    {
      "capability_id": "cap-aa0e8400-e29b-41d4-a716-446655440001",
      "requirement_type": "optional"
    }
  ]
}

HTTP/1.1 201 Created
Location: /api/permission-sets/770e8400-e29b-41d4-a716-446655440001
Content-Type: application/json

{
  "id": "770e8400-e29b-41d4-a716-446655440001",
  "canonical_id": null,
  "name": "GitHub Read Access",
  "description": "Read repository contents and user profile from GitHub",
  "capabilities": [
    {
      "capability_id": "990e8400-e29b-41d4-a716-446655440001",
      "canonical_id": "cap-aa0e8400-e29b-41d4-a716-446655440001",
      "requirement_type": "optional"
    }
  ],
  "service_scopes": [
    {
      "service_id": "880e8400-e29b-41d4-a716-446655440010",
      "scopes": ["repo:read", "user:email"],
      "requirement_type": "optional"
    }
  ],
  "created_at": "2026-10-30T09:00:00Z",
  "updated_at": "2026-10-30T09:00:00Z"
}
```

Three details are worth noticing:

- `Location` and `id` carry [the same new UUID](assert:permission-sets.define.create "response.headers.location.endsWith('/' + response.body.id) where request.path == '/api/permission-sets'"). Agents refer to the permission set by this UUID.
- The request named the capability by its canonical ID. The response gives the UUID of the
  capability in `capability_id` and its canonical ID in `canonical_id`.
- The request carried no `service_scopes`. The response member with that name is deprecated. The
  broker derives it from the capabilities of the set, so it shows the service and the scopes of
  the one capability.

A read by UUID returns [the same representation](assert:permission-sets.define.read "response.status == 200 && request.path.endsWith('/' + response.body.id) && response.body.name == 'PS for GET test' && response.body.description == 'Test permission set for GET' where request.method == 'GET'"). `example:permission-sets.define.read`
In that scenario the capability has the one scope `repo:read` and the entry is optional. The read shows
[1](assert:permission-sets.define.read "response.body.capabilities.size() where request.method == 'GET'") capability entry of the type
[`optional`](assert:permission-sets.define.read "response.body.capabilities[0].requirement_type where request.method == 'GET'"). The derived `service_scopes` member shows the scope
[`repo:read`](assert:permission-sets.define.read "response.body.service_scopes[0].scopes[0] where request.method == 'GET'") with the same type,
[`optional`](assert:permission-sets.define.read "response.body.service_scopes[0].requirement_type where request.method == 'GET'").

On this page, a permission set *covers* a service when one of its capabilities has scopes of that
service.

### A permission set must name known capabilities

A permission set that names a capability the broker does not know is refused: `example:permission-sets.references.unresolved`

```http example="permission-sets.references.unresolved"
POST /api/permission-sets/ HTTP/1.1
X-Remote-User: admin@example.com
Content-Type: application/json

{
  "name": "Unresolved Capability Reference",
  "description": "Must not persist",
  "capabilities": [
    {
      "capability_id": "missing-capability",
      "requirement_type": "mandatory"
    }
  ]
}

HTTP/1.1 400 Bad Request

{
  "error": "validation failed",
  "message": "capabilities[0]: unknown capability_id \"missing-capability\""
}
```

Nothing is stored. Before this call, the scenario created one permission set, and the list of
permission sets still has
[1](assert:permission-sets.references.unresolved "response.body.items.size() where request.method == 'GET' && request.path == '/api/permission-sets/'") entry.

The same rule applies one level down. In the same scenario, a capability group whose capability
names an unknown service is refused with
[`400`](assert:permission-sets.references.unresolved "response.status where request.method == 'POST' && request.path == '/api/capability-groups/' && request.body.name == 'Unresolved Service Scope'"). The list of capability groups still has
[1](assert:permission-sets.references.unresolved "response.body.items.size() where request.method == 'GET' && request.path == '/api/capability-groups/'") entry.

### An update replaces the definition

The administrator changes a permission set with a `PUT` to its address. The request carries the
complete definition: name, description, and capability entries. In this scenario the set first
includes a capability with the scope `repo:read`. The administrator defines a second capability
with the scopes `repo:read` and `user:email` and puts it in the place of the first. The response shows
[the new description](assert:permission-sets.define.update "response.body.description == request.body.description && response.body.description != 'Original description' where request.method == 'PUT'") and
[the capability that the request names](assert:permission-sets.define.update "response.body.capabilities.size() == 1 && response.body.capabilities[0].canonical_id == request.body.capabilities[0].capability_id where request.method == 'PUT'") under
[the same UUID](assert:permission-sets.define.update "request.path.endsWith('/' + response.body.id) where request.method == 'PUT'"). `example:permission-sets.define.update`

### Finding the permission sets of one service

Before the administrator changes the scopes of a service, the administrator wants to know which
permission sets cover that service. Suppose two sets exist: "GitHub PS" covers GitHub and
"Google PS" covers Google. A list with the query
[`service_id=880e8400-e29b-41d4-a716-446655440010`](assert:permission-sets.define.filter-by-service "request.query.service_id == response.body.items[0].service_scopes[0].service_id where request.method == 'GET'") returns
[only](assert:permission-sets.define.filter-by-service "response.body.items.size() == 1 where request.method == 'GET'")
"[GitHub PS](assert:permission-sets.define.filter-by-service "response.body.items[0].name where request.method == 'GET'")". `example:permission-sets.define.filter-by-service`

## An agent declares the permission sets it needs

An agent carries a `permission_sets` list. Each entry names one permission set and says whether it is
[`mandatory`](assert:permission-sets.agent.declaration-order "response.body.permission_sets[0].requirement_type") or
[`optional`](assert:permission-sets.agent.declaration-order "response.body.permission_sets[1].requirement_type") for this agent. The same permission set can be mandatory for one agent
and optional for another, because the requirement type belongs to the agent's entry.

Suppose two permission sets exist: one that covers GitHub
(`770e8400-e29b-41d4-a716-446655440001`) and one that covers Google
(`770e8400-e29b-41d4-a716-446655440002`). The administrator registers an agent that needs the
first and can use the second. The broker stores the list and returns it
[in the order of the declaration](assert:permission-sets.agent.declaration-order "response.status == 201 && response.body.permission_sets == request.body.permission_sets"): `example:permission-sets.agent.declaration-order`

```http example="permission-sets.agent.declaration-order"
POST /api/agents HTTP/1.1
X-Remote-User: admin@example.com
Content-Type: application/json

{
  "client_id": "agent-ordered-ps",
  "display_name": "Ordered PS Agent",
  "description": "Agent with ordered PSets",
  "permission_sets": [
    { "permission_set_id": "770e8400-e29b-41d4-a716-446655440001", "requirement_type": "mandatory" },
    { "permission_set_id": "770e8400-e29b-41d4-a716-446655440002", "requirement_type": "optional" }
  ]
}

HTTP/1.1 201 Created
Content-Type: application/json

{
  "id": "550e8400-e29b-41d4-a716-446655440000",
  "canonical_id": null,
  "client_id": "agent-ordered-ps",
  "display_name": "Ordered PS Agent",
  "description": "Agent with ordered PSets",
  "permission_sets": [
    { "permission_set_id": "770e8400-e29b-41d4-a716-446655440001", "requirement_type": "mandatory" },
    { "permission_set_id": "770e8400-e29b-41d4-a716-446655440002", "requirement_type": "optional" }
  ],
  "created_at": "2026-10-30T09:00:00Z",
  "updated_at": "2026-10-30T09:00:00Z"
}
```

The consent screen shows the permission sets to the user in this order; the "Consent and
delegation" page describes that screen.

### Every agent declares at least one permission set

An agent without a permission set would have nothing to ask the user for. A definition that
declares none is refused: `example:permission-sets.agent.none-declared`

```http example="permission-sets.agent.none-declared"
POST /api/agents HTTP/1.1
X-Remote-User: admin@example.com
Content-Type: application/json

{
  "client_id": "test-agent-6",
  "display_name": "Test Agent 6",
  "description": "Test agent",
  "service_requirements": [
    {
      "service_id": "00000000-0000-0000-0000-000000000000",
      "requirement_type": "mandatory",
      "required_scopes": ["some:scope"]
    }
  ]
}

HTTP/1.1 400 Bad Request

{
  "error": "validation failed",
  "message": "at least one permission set entry is required"
}
```

### A declared permission set must exist

An agent cannot refer to a permission set that the broker does not know. The answer
[names the missing identifier](assert:permission-sets.agent.unknown-permission-set "response.body.message.contains(request.body.permission_sets[0].permission_set_id)"): `example:permission-sets.agent.unknown-permission-set`

```http example="permission-sets.agent.unknown-permission-set"
POST /api/agents HTTP/1.1
X-Remote-User: admin@example.com
Content-Type: application/json

{
  "client_id": "agent-invalid-ps",
  "display_name": "Agent With Invalid PS",
  "description": "Agent referencing non-existent PS",
  "permission_sets": [
    { "permission_set_id": "770e8400-e29b-41d4-a716-446655440009", "requirement_type": "mandatory" }
  ]
}

HTTP/1.1 400 Bad Request

{
  "error": "validation failed",
  "message": "validation failed: missing permission set IDs: [770e8400-e29b-41d4-a716-446655440009]"
}
```

## Permission sets and service requirements

An agent has a second list: its **ServiceRequirement** entries. A service requirement names one
third-party service, says whether the agent needs it
([`mandatory`](assert:permission-sets.service-requirements.read "response.body.service_requirements[0].requirement_type")) or can use it
([`optional`](assert:permission-sets.agent.independent-fields "response.body.service_requirements[0].requirement_type")), and
lists the scopes of that service that this agent may use.

The two lists answer different questions. Permission sets are shared by all agents and say what a
user can grant. Service requirements belong to one agent and say which services that agent works
with. Neither list refers to the other, and the agent representation
[returns both](assert:permission-sets.agent.independent-fields "response.body.service_requirements.size() == 1 && response.body.permission_sets.size() == 1"): `example:permission-sets.agent.independent-fields`

```http example="permission-sets.agent.independent-fields"
POST /api/agents HTTP/1.1
X-Remote-User: admin@example.com
Content-Type: application/json

{
  "client_id": "agent-both-fields",
  "display_name": "Agent With Both Fields",
  "description": "Agent with both service_requirements and permission_sets",
  "service_requirements": [
    {
      "service_id": "880e8400-e29b-41d4-a716-446655440010",
      "requirement_type": "optional",
      "required_scopes": ["repo:read"]
    }
  ],
  "permission_sets": [
    { "permission_set_id": "770e8400-e29b-41d4-a716-446655440001", "requirement_type": "mandatory" }
  ]
}

HTTP/1.1 201 Created
Content-Type: application/json

{
  "id": "550e8400-e29b-41d4-a716-446655440000",
  "service_requirements": [
    {
      "service_id": "880e8400-e29b-41d4-a716-446655440010",
      "service_name": "GitHub",
      "requirement_type": "optional",
      "required_scopes": ["repo:read"]
    }
  ],
  "permission_sets": [
    { "permission_set_id": "770e8400-e29b-41d4-a716-446655440001", "requirement_type": "mandatory" }
  ],
  "…": "…"
}
```

The request named the service by UUID only. The response adds
[`service_name`](assert:permission-sets.agent.independent-fields "'service_name' in response.body.service_requirements[0] && !('service_name' in request.body.service_requirements[0])"), which the broker
takes from the display name of the service. A later read of the agent shows [the same name](assert:permission-sets.service-requirements.read "response.body.service_requirements[0].service_name == 'GitHub'"). `example:permission-sets.service-requirements.read`

An update of the agent replaces the whole list of service requirements with
[the list in the request](assert:permission-sets.service-requirements.replace "response.body.service_requirements.size() == 1 && response.body.service_requirements[0].requirement_type == request.body.service_requirements[0].requirement_type && response.body.service_requirements[0].required_scopes == request.body.service_requirements[0].required_scopes"). `example:permission-sets.service-requirements.replace`

How the scopes of a service requirement limit the scopes of an issued token is described on the
"Token exchange" page.

### Every required service must be covered by a permission set

A user grants permission sets, not services. If an agent requires a service that none of its
permission sets covers, no user could ever grant access to that service. The broker therefore
refuses such an agent.

In this example the agent's only permission set covers GitHub
(`880e8400-e29b-41d4-a716-446655440010`), but the agent requires Google
(`880e8400-e29b-41d4-a716-446655440020`). The answer
[lists the uncovered service](assert:permission-sets.coverage.uncovered-service "response.body.message.contains(request.body.service_requirements[0].service_id)"): `example:permission-sets.coverage.uncovered-service`

```http example="permission-sets.coverage.uncovered-service"
POST /api/agents HTTP/1.1
X-Remote-User: admin@example.com
Content-Type: application/json

{
  "client_id": "agent-uncovered-sr",
  "display_name": "Agent with Uncovered SR",
  "description": "Agent referencing service not covered by any PS",
  "service_requirements": [
    {
      "service_id": "880e8400-e29b-41d4-a716-446655440020",
      "requirement_type": "mandatory",
      "required_scopes": ["calendar.read"]
    }
  ],
  "permission_sets": [
    { "permission_set_id": "770e8400-e29b-41d4-a716-446655440001", "requirement_type": "mandatory" }
  ]
}

HTTP/1.1 400 Bad Request

{
  "error": "validation failed",
  "message": "service_requirements reference services not covered by any permission set: [880e8400-e29b-41d4-a716-446655440020]"
}
```

The rule works in one direction only. The first agent on this page declares permission sets and
no service requirement at all, and the broker
[accepts it](assert:permission-sets.agent.declaration-order "response.status == 201 && !('service_requirements' in request.body)").

## Deleting a permission set

A permission set that no agent declares can be deleted. The broker answers
[`204`](assert:permission-sets.delete.unused "response.status where request.method == 'DELETE'") No Content, and a later read by its UUID answers
[`404`](assert:permission-sets.delete.unused "response.status where last") Not Found. `example:permission-sets.delete.unused`

A permission set that an agent declares cannot be deleted. Otherwise the agent would point to a
permission set that no longer exists. Here one agent declares the set as mandatory, and the broker
[says how many agents stand in the way](assert:permission-sets.delete.referenced-by-agent "response.body.message.contains('1 agent(s) reference it')"): `example:permission-sets.delete.referenced-by-agent`

```http example="permission-sets.delete.referenced-by-agent"
DELETE /api/permission-sets/770e8400-e29b-41d4-a716-446655440001 HTTP/1.1
X-Remote-User: admin@example.com

HTTP/1.1 409 Conflict

{
  "error": "conflict",
  "message": "cannot delete permission set: 1 agent(s) reference it"
}
```

To delete the set, the administrator first removes it from the `permission_sets` list of each
agent that declares it.

## Not yet on this page

This page covers the admin API only. These parts of the capability are specified but not shown
here:

- This page shows no scenario for these rules, so it does not state them as fact: a permission
  set name is unique; a permission set has at least one capability entry and names each
  capability at most once; a service requirement must name a known service and only scopes of
  that service, and a service at most once; a third-party service that a capability names cannot
  be deleted; a permission set that an active user grant refers to cannot be deleted; an update of
  a permission set is refused when it would make an agent's declaration invalid; the coverage rule
  and the other agent rules also hold when an agent is updated.
- The other operations on capability groups: read, list, update, and delete, and the rules for
  them. The `read_only` flag of a capability.
- The optional `capabilities` list in an agent's `permission_sets` entry. It selects some of the
  capabilities of the set for that agent.
- The `requirement_type` of a capability entry and the `require_all_scopes` flag of a service
  requirement. Their effect shows at consent and in token exchange.
- Canonical IDs such as `github-read` as an alternative to UUIDs. See the "Resource identifiers"
  page.
- The consent screen and what the user grants. See the "Consent and delegation" page.
- How a token exchange resolves the granted capabilities to scopes. See the "Token exchange" page.

## Sources

The behavior on this page was decided in `specs/019-permission-sets/spec.md`,
`specs/011-agent-permission-requirements/spec.md`, and
`specs/20261127-140720-capability-model/spec.md` with
`adrs/20261127-190555-capability-model.md`. The contract is `api/admin/openapi.yaml`.
The scenarios are in `tests/e2e/permission_sets_test.go`,
`tests/e2e/agent_permission_requirements_test.go`, and
`tests/e2e/canonical_resource_ids_test.go`.

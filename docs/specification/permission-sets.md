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

### A permission set names each capability once

The scenarios in the rest of this section use a *Google* service with calendar and Drive scopes
and a *Slack* service with the scope `chat:write`. The group "Calendar" has the capabilities
`google-calendar-view` and `google-calendar-edit`. Each one has one calendar scope of Google.

A request can name a capability by its UUID or by its canonical ID. A set that includes both
Calendar capabilities shows
[1](assert:permission-sets.define.compose "response.body.service_scopes.size() where request.method == 'POST' && request.body.name == 'Google Calendar'") entry in the derived `service_scopes` member, with
[2](assert:permission-sets.define.compose "response.body.service_scopes[0].scopes.size() where request.method == 'POST' && request.body.name == 'Google Calendar'") scopes: one from each capability. `example:permission-sets.define.compose`

The broker ignores a `service_scopes` member in a request. Here the request asks for a mandatory
Slack scope in that member, and the response shows only what the one capability gives:

```http example="permission-sets.define.compose"
POST /api/permission-sets HTTP/1.1
X-Remote-User: admin@example.com
Content-Type: application/json

{
  "name": "Calendar viewer",
  "description": "Read back from a GET",
  "capabilities": [
    {
      "capability_id": "990e8400-e29b-41d4-a716-446655440011",
      "requirement_type": "optional"
    }
  ],
  "service_scopes": [
    {
      "service_id": "880e8400-e29b-41d4-a716-446655440030",
      "scopes": ["chat:write"],
      "requirement_type": "mandatory"
    }
  ]
}

HTTP/1.1 201 Created
Location: /api/permission-sets/770e8400-e29b-41d4-a716-446655440012
Content-Type: application/json

{
  "id": "770e8400-e29b-41d4-a716-446655440012",
  "canonical_id": null,
  "name": "Calendar viewer",
  "description": "Read back from a GET",
  "capabilities": [
    {
      "capability_id": "990e8400-e29b-41d4-a716-446655440011",
      "canonical_id": "google-calendar-view",
      "requirement_type": "optional"
    }
  ],
  "service_scopes": [
    {
      "service_id": "880e8400-e29b-41d4-a716-446655440020",
      "scopes": ["https://www.googleapis.com/auth/calendar.readonly"],
      "requirement_type": "optional"
    }
  ],
  "created_at": "2026-10-30T09:00:00Z",
  "updated_at": "2026-10-30T09:00:00Z"
}
```

In the same scenario, the broker refuses these requests:

- A set with an empty `capabilities` list gets
  [`400`](assert:permission-sets.define.compose "response.status where request.method == 'POST' && request.body.name == 'Empty'").
- A set that names the same capability twice, one time by UUID and one time by canonical ID, gets
  [`400`](assert:permission-sets.define.compose "response.status where request.method == 'POST' && request.body.name == 'Duplicate'").
- A set that has a `service_scopes` member and no `capabilities` member gets
  [`400`](assert:permission-sets.define.compose "response.status where request.method == 'POST' && request.body.name == 'Legacy calendar'").
  Clients of earlier versions of the admin API sent this body.

None of them is stored. After these requests, the list of permission sets has only the
[2](assert:permission-sets.define.compose "response.body.items.size() where request.method == 'GET' && request.path == '/api/permission-sets'") sets that the broker accepted. The scenario then stores a set with
[150](assert:permission-sets.define.compose "response.body.capabilities.size() where request.method == 'POST' && request.body.name == 'All calendars'") capability entries.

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

## Capability groups

The first example on this page created a group with one capability. A group can also have a
canonical ID of its own and more than one capability. The administrator creates the group
"Calendar" for the Google service (`880e8400-e29b-41d4-a716-446655440020`): `example:permission-sets.capability-groups.create`

```http example="permission-sets.capability-groups.create"
POST /api/capability-groups HTTP/1.1
X-Remote-User: admin@example.com
Content-Type: application/json

{
  "canonical_id": "google-calendar",
  "name": "Calendar",
  "description": "Your Google calendars and events",
  "capabilities": [
    {
      "canonical_id": "google-calendar-view",
      "name": "View events",
      "description": "See your calendars and events",
      "read_only": true,
      "service_scopes": [
        {
          "service_id": "880e8400-e29b-41d4-a716-446655440020",
          "scopes": ["https://www.googleapis.com/auth/calendar.readonly"]
        }
      ]
    },
    {
      "canonical_id": "google-calendar-edit",
      "name": "Create and edit events",
      "description": "Add events and change existing ones",
      "read_only": false,
      "service_scopes": [
        {
          "service_id": "880e8400-e29b-41d4-a716-446655440020",
          "scopes": ["https://www.googleapis.com/auth/calendar.events"]
        }
      ]
    }
  ]
}

HTTP/1.1 201 Created
Location: /api/capability-groups/660e8400-e29b-41d4-a716-446655440011
Content-Type: application/json

{
  "id": "660e8400-e29b-41d4-a716-446655440011",
  "canonical_id": "google-calendar",
  "name": "Calendar",
  "description": "Your Google calendars and events",
  "capabilities": [
    {
      "id": "990e8400-e29b-41d4-a716-446655440011",
      "canonical_id": "google-calendar-view",
      "name": "View events",
      "description": "See your calendars and events",
      "read_only": true,
      "service_scopes": [
        {
          "service_id": "880e8400-e29b-41d4-a716-446655440020",
          "scopes": ["https://www.googleapis.com/auth/calendar.readonly"]
        }
      ]
    },
    {
      "id": "990e8400-e29b-41d4-a716-446655440012",
      "canonical_id": "google-calendar-edit",
      "name": "Create and edit events",
      "description": "Add events and change existing ones",
      "read_only": false,
      "service_scopes": [
        {
          "service_id": "880e8400-e29b-41d4-a716-446655440020",
          "scopes": ["https://www.googleapis.com/auth/calendar.events"]
        }
      ]
    }
  ],
  "created_at": "2026-10-30T09:00:00Z",
  "updated_at": "2026-10-30T09:00:00Z"
}
```

The response returns the capabilities in the order of the request. Each capability gets a UUID
and keeps its canonical ID, its `read_only` flag, and its service scopes.
`Location` and `id` carry [the UUID of the group](assert:permission-sets.capability-groups.create "response.headers.location == '/api/capability-groups/' + response.body.id where request.method == 'POST'").
The administrator sets `read_only` to say that a capability only reads data. The broker stores
the flag and returns it.

A read of the group by its UUID and a read by its canonical ID
[`google-calendar`](assert:permission-sets.capability-groups.create "response.body.canonical_id where request.method == 'GET' && request.path.endsWith('/google-calendar')") return this representation. The list of capability groups has
[1](assert:permission-sets.capability-groups.create "response.body.items.size() where request.method == 'GET' && request.path == '/api/capability-groups'") entry, which is this group. `example:permission-sets.capability-groups.create`

### Capabilities that the broker refuses

Suppose the broker has the group "Calendar" and a second group, "Team chat". The one capability
of "Team chat", `post-to-channel`, has scopes of two services: Google and Slack. The
administrator now tries to add a group "Tasks" with one capability. The broker answers
[`400`](assert:permission-sets.capability-groups.invalid "response.status where request.method == 'POST' && request.body.name == 'Tasks'") Bad Request when the capability has one of these faults: `example:permission-sets.capability-groups.invalid`

- It has no canonical ID.
- Its canonical ID is `google-calendar-view`, which a capability of "Calendar" already has. The
  canonical ID of a capability is unique across all groups.
- Its canonical ID has the form of a UUID.
- Its canonical ID is `google tasks/view`. A space and a `/` are not permitted.
- It has no service scopes.
- It has no `read_only` member.

The canonical ID and the services of a capability are fixed when the capability is created. An
update of a group replaces the definition of the group, but it cannot change these two parts of a
capability that exists. The administrator tries to remove the Google service from
`post-to-channel`:

```http example="permission-sets.capability-groups.invalid"
PUT /api/capability-groups/660e8400-e29b-41d4-a716-446655440012 HTTP/1.1
X-Remote-User: admin@example.com
Content-Type: application/json

{
  "canonical_id": "team-chat",
  "name": "Team chat",
  "description": "Post calendar updates to channels",
  "capabilities": [
    {
      "id": "990e8400-e29b-41d4-a716-446655440013",
      "canonical_id": "post-to-channel",
      "name": "Post to channel",
      "description": "Post events to a channel",
      "read_only": false,
      "service_scopes": [
        {
          "service_id": "880e8400-e29b-41d4-a716-446655440020",
          "scopes": ["https://www.googleapis.com/auth/calendar.readonly"]
        }
      ]
    }
  ]
}

HTTP/1.1 400 Bad Request

{
  "error": "validation failed",
  "message": "capabilities[0]: service_scopes services of an existing capability cannot be changed"
}
```

An update that adds the Slack service to `google-calendar-view`, and an update that changes that
canonical ID to
[`google-calendar-view-renamed`](assert:permission-sets.capability-groups.invalid "request.body.capabilities[0].canonical_id where request.method == 'PUT' && request.body.name == 'Calendar' && request.body.capabilities[0].service_scopes.size() == 1"), are refused in the same way. Each of the three updates gets
[`400`](assert:permission-sets.capability-groups.invalid "response.status where request.method == 'PUT'"). No refused request changes
anything: after all of them, the list of capability groups still has
[2](assert:permission-sets.capability-groups.invalid "response.body.items.size() where last") groups, and they are as they were.

### A capability in use cannot be removed

A capability is removed when its group is deleted, or when an update of the group leaves the
capability out. The broker refuses both while a permission set includes the capability or an
active user grant holds it. `example:permission-sets.capability-groups.delete-referenced`

In this scenario the set "Google Calendar" includes both capabilities of the group "Calendar".
The administrator tries to delete the group:

```http example="permission-sets.capability-groups.delete-referenced"
DELETE /api/capability-groups/660e8400-e29b-41d4-a716-446655440011 HTTP/1.1
X-Remote-User: admin@example.com

HTTP/1.1 409 Conflict

{
  "error": "conflict",
  "message": "capability 990e8400-e29b-41d4-a716-446655440011 is included by 1 permission set(s)"
}
```

The scenario also has a group "Drive" with the capabilities `google-drive-view` and
`google-drive-share`. No permission set includes `google-drive-view` now. But Alice granted it
to an agent when a set still included it, and her grant is active. The grant alone keeps the
group:

```http example="permission-sets.capability-groups.delete-referenced"
DELETE /api/capability-groups/660e8400-e29b-41d4-a716-446655440013 HTTP/1.1
X-Remote-User: admin@example.com

HTTP/1.1 409 Conflict

{
  "error": "conflict",
  "message": "capability 990e8400-e29b-41d4-a716-446655440014 is held by 1 active grant(s)"
}
```

For each group, an update that leaves out the capability in use also gets
[`409`](assert:permission-sets.capability-groups.delete-referenced "response.status where request.method == 'PUT' && request.path.startsWith('/api/capability-groups/')"), and a read shows the group with both of its capabilities.

An expired grant does not keep a capability. After Alice's grant has expired, the delete of
"Drive" answers
[`204`](assert:permission-sets.capability-groups.delete-referenced "response.status where request.method == 'DELETE' && !(response.status == 409)") No Content, and a read of the group answers
[`404`](assert:permission-sets.capability-groups.delete-referenced "response.status where last") Not Found.

### Labels and annotations on a group and its capabilities

A capability group and each of its capabilities can carry **Object Metadata**: a `metadata`
member with a `labels` map and an `annotations` map. An administrator who keeps the catalogue in
a repository can label a group with its domain and a capability with its owner, and does not
have to put that information into a name or a description. The broker stores the maps and
returns them. It does nothing else with them.

The administrator creates the group "Calendar" again, now with metadata on the group and on
"View events", and none on "Create and edit events". The block shows only some members of each
capability and only some of the labels and annotations of "View events": `example:permission-sets.capability-groups.metadata`

```http example="permission-sets.capability-groups.metadata"
POST /api/capability-groups HTTP/1.1
X-Remote-User: admin@example.com
Content-Type: application/json

{
  "canonical_id": "google-calendar",
  "name": "Calendar",
  "description": "Your Google calendars and events",
  "metadata": {
    "labels": { "catalogue.example.com/domain": "productivity" },
    "annotations": { "gitops.example.com/source": "catalogue/google-calendar.yaml" }
  },
  "capabilities": [
    {
      "canonical_id": "google-calendar-view",
      "metadata": {
        "labels": { "deployment": "local", "team.example.com/owner": "platform", "…": "…" },
        "annotations": { "gitops.example.com/revision": "4f2c9e1", "…": "…" }
      },
      "…": "…"
    },
    {
      "canonical_id": "google-calendar-edit",
      "…": "…"
    }
  ]
}

HTTP/1.1 201 Created
Content-Type: application/json

{
  "id": "660e8400-e29b-41d4-a716-446655440011",
  "canonical_id": "google-calendar",
  "metadata": {
    "labels": { "catalogue.example.com/domain": "productivity" },
    "annotations": { "gitops.example.com/source": "catalogue/google-calendar.yaml" }
  },
  "capabilities": [
    {
      "id": "990e8400-e29b-41d4-a716-446655440011",
      "canonical_id": "google-calendar-view",
      "metadata": {
        "labels": { "deployment": "local", "team.example.com/owner": "platform", "…": "…" },
        "annotations": { "gitops.example.com/revision": "4f2c9e1", "…": "…" }
      },
      "…": "…"
    },
    {
      "id": "990e8400-e29b-41d4-a716-446655440012",
      "canonical_id": "google-calendar-edit",
      "…": "…"
    }
  ],
  "…": "…"
}
```

The response returns the maps of the group and of "View events" as sent. "Create and edit
events" has
[no `metadata` member](assert:permission-sets.capability-groups.metadata "!('metadata' in response.body.capabilities[1]) where request.method == 'POST'"), because the broker omits empty metadata. The read by UUID, the read by the canonical ID
[`google-calendar`](assert:permission-sets.capability-groups.metadata "response.body.canonical_id where request.method == 'GET' && request.path.endsWith('/google-calendar')"), and the list of capability groups return the same representation. In the list, the group has the label value
[`productivity`](assert:permission-sets.capability-groups.metadata "response.body.items[0].metadata.labels['catalogue.example.com/domain'] where request.method == 'GET' && request.path == '/api/capability-groups'").

An update of a group replaces all metadata in the request, as it replaces every other member.
The broker does not merge keys. The administrator sends the group back with a `PUT`. The request
has no `metadata` for the group, the metadata of "View events" as it was, and the label `risk`
for "Create and edit events". After the update:

- The group has
  [no metadata](assert:permission-sets.capability-groups.metadata "!('metadata' in response.body) where request.method == 'PUT' && !('metadata' in request.body)").
- "View events"
  [keeps the metadata that the request sent back](assert:permission-sets.capability-groups.metadata "response.body.capabilities[0].metadata == request.body.capabilities[0].metadata where request.method == 'PUT' && 'metadata' in request.body.capabilities[0]"), under
  [the same UUID](assert:permission-sets.capability-groups.metadata "response.body.capabilities[0].id == request.body.capabilities[0].id where request.method == 'PUT' && 'metadata' in request.body.capabilities[0]").
- "Create and edit events" has the label `risk` with the value
  [`write`](assert:permission-sets.capability-groups.metadata "response.body.capabilities[1].metadata.labels.risk where request.method == 'PUT'").

The same rule holds for a capability that the update keeps. A second `PUT` names "View events"
by its `id` and has no `metadata` for it. The capability then has
[no metadata](assert:permission-sets.capability-groups.metadata "!('metadata' in response.body.capabilities[0]) where request.method == 'PUT' && !('metadata' in request.body.capabilities[0])"). A client that reads a group and sends the answer back unchanged loses nothing. A client that
leaves `metadata` out clears it.

#### Metadata that the broker refuses

The rules for keys, values, and sizes are those of agent metadata; see
[Metadata that the broker refuses](agent-registration.md#metadata-that-the-broker-refuses). The
broker checks the metadata of the group and of each capability. The stored group "Calendar" has
the metadata of the example above. The administrator sends it back with a label key in the
reserved prefix `agenticidentitybroker.dev`: `example:permission-sets.capability-groups.metadata-invalid`

```http example="permission-sets.capability-groups.metadata-invalid"
PUT /api/capability-groups/660e8400-e29b-41d4-a716-446655440011 HTTP/1.1
X-Remote-User: admin@example.com
Content-Type: application/json

{
  "canonical_id": "google-calendar",
  "name": "Calendar",
  "description": "Your Google calendars and events",
  "metadata": {
    "labels": { "agenticidentitybroker.dev/tier": "gold" }
  },
  "capabilities": [
    { "canonical_id": "google-calendar-view", "…": "…" },
    { "canonical_id": "google-calendar-edit", "…": "…" }
  ]
}

HTTP/1.1 400 Bad Request

{
  "error": "validation failed",
  "message": "metadata.labels contains a reserved key"
}
```

When the fault is in the metadata of a capability, the message starts with the position of that
capability in the request. It names the map and the rule, not the key or the value. In the
same scenario:

- An update with 65 labels on the second capability gets a message that starts with
  [`capabilities`](assert:permission-sets.capability-groups.metadata-invalid "response.body.message.split('[')[0] where request.method == 'PUT' && response.status == 400 && !('agenticidentitybroker.dev/tier' in request.body.metadata.labels)")`[1]: ` and continues with
  [`metadata.labels contains more than 64 entries`](assert:permission-sets.capability-groups.metadata-invalid "response.body.message.split('[1]: ')[1] where request.method == 'PUT' && response.status == 400 && !('agenticidentitybroker.dev/tier' in request.body.metadata.labels)").
- A new group whose first capability has annotations of 65,537 bytes gets a message that starts
  with [`capabilities`](assert:permission-sets.capability-groups.metadata-invalid "response.body.message.split('[')[0] where request.method == 'POST' && response.status == 400")`[0]: ` and continues with
  [`metadata.annotations exceeds 65536 bytes`](assert:permission-sets.capability-groups.metadata-invalid "response.body.message.split('[0]: ')[1] where request.method == 'POST' && response.status == 400").

Each of the three requests gets
[`400`](assert:permission-sets.capability-groups.metadata-invalid "response.status where request.method != 'GET' && 'message' in response.body") Bad Request with the error
[`validation failed`](assert:permission-sets.capability-groups.metadata-invalid "response.body.error where response.status == 400") and changes nothing: after each one, the list of capability groups has
[1](assert:permission-sets.capability-groups.metadata-invalid "response.body.items.size() where request.method == 'GET'") group, and it is as it was.

The scenarios that prove the shared rules for agents send the same faulty metadata for a
capability group. A group whose label key has a leading space, an upper-case prefix, or two `/`
separators is refused with
[`400`](assert:permission-sets.capability-groups.metadata-shared-rules "response.status where request.path == '/api/capability-groups'") Bad Request and the error
[`validation failed`](assert:permission-sets.capability-groups.metadata-shared-rules "response.body.error where request.path == '/api/capability-groups'"). So is a group whose label value has a trailing space or 64 characters, and a group whose
`labels` map has one key twice. No group is stored. `example:permission-sets.capability-groups.metadata-shared-rules`
The broker reads keys literally. A group keeps the labels
[`exposure`](assert:permission-sets.capability-groups.metadata-literal "'exposure' in response.body.metadata.labels where request.path == '/api/capability-groups' && response.status == 201") and
[`Exposure`](assert:permission-sets.capability-groups.metadata-literal "'Exposure' in response.body.metadata.labels where request.path == '/api/capability-groups' && response.status == 201") side by side and returns the keys of each map in ascending order. A label key with the
upper-case prefix `Example.com` gets
[`400`](assert:permission-sets.capability-groups.metadata-literal "response.status where request.path == '/api/capability-groups' && 'Example.com/owner' in request.body.metadata.labels"). `example:permission-sets.capability-groups.metadata-literal`

#### Only capability groups show this metadata

The metadata of a capability appears only in the representation of its capability group. In this
scenario "View events" has metadata. The permission set "Google Calendar" includes the
capability, and an agent declares the set. A read of the permission set in the admin API
contains no key and no value of that metadata. Neither do the consent details of the agent that
Alice reads in the end-user API. `example:permission-sets.capability-groups.metadata-admin-only`

The audit records do not contain metadata either. An administrator creates a group with metadata
on the group and on its capability, sends it again with a `PUT`, and deletes it. The broker writes
[one](assert:permission-sets.capability-groups.metadata-audit "facts.created_audit_records == 1") `capability.capability_group.created` record,
[one](assert:permission-sets.capability-groups.metadata-audit "facts.updated_audit_records == 1") `capability.capability_group.updated` record, and
[one](assert:permission-sets.capability-groups.metadata-audit "facts.deleted_audit_records == 1") `capability.capability_group.deleted` record. No log record, span, or metric
contains a key or a value of either object. `example:permission-sets.capability-groups.metadata-audit`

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
  "service_account_links": {},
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
The response also has the member `service_account_links`. It is empty here: the request names
no service account. See
[An agent that acts for itself](agent-registration.md#an-agent-that-acts-for-itself).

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

## Changing a permission set that agents declare

An update of a permission set changes what every agent that declares it can ask for. The broker
refuses an update that would make the declaration of an agent invalid. `example:permission-sets.define.update-conflict`

An agent's entry for a permission set can carry its own `capabilities` list; see
[Capabilities in a permission set entry](agent-registration.md#capabilities-in-a-permission-set-entry). Suppose the set
"Google Calendar" includes `google-calendar-view` and `google-calendar-edit` as optional. The
entry of one agent lists `google-calendar-view` as mandatory and `google-calendar-edit` as
optional. The administrator tries to remove `google-calendar-edit` from the set:

```http example="permission-sets.define.update-conflict"
PUT /api/permission-sets/770e8400-e29b-41d4-a716-446655440011 HTTP/1.1
X-Remote-User: admin@example.com
Content-Type: application/json

{
  "canonical_id": "google-calendar",
  "name": "Google Calendar",
  "description": "Work with your calendar",
  "capabilities": [
    {
      "capability_id": "google-calendar-view",
      "requirement_type": "optional"
    }
  ]
}

HTTP/1.1 409 Conflict

{
  "error": "conflict",
  "message": "agent 550e8400-e29b-41d4-a716-446655440011 lists capability 990e8400-e29b-41d4-a716-446655440012, which the update removes"
}
```

Two more updates get the same answer:

- The update keeps both capabilities and makes `google-calendar-edit` mandatory. The entry of
  the agent marks that capability as optional, and an entry cannot relax the set. The answer is
  [`409`](assert:permission-sets.define.update-conflict "response.status where request.method == 'PUT' && request.body.name == 'Google Calendar' && request.body.capabilities.size() == 2").
- A second agent requires the Google service, and only the set "Google Drive reader" covers
  Google for it. The update puts a Slack capability in the place of the one Drive capability.
  The agent would then require a service that none of its permission sets covers. The answer is
  [`409`](assert:permission-sets.define.update-conflict "response.status where request.method == 'PUT' && request.body.name == 'Google Drive reader'").

After each refusal, a read shows the set as it was before.

A user grant does not stop an update. A third agent declares the set "Google Drive files" with
the capabilities `google-drive-view` and `google-drive-share`, and its entry has no
`capabilities` list. Alice has an active grant that holds both capabilities. The administrator
removes `google-drive-share` from the set. The broker answers
[`200`](assert:permission-sets.define.update-conflict "response.status where request.method == 'PUT' && request.body.name == 'Google Drive files'"), and the set then has
[1](assert:permission-sets.define.update-conflict "response.body.capabilities.size() where last") capability,
[`google-drive-view`](assert:permission-sets.define.update-conflict "response.body.capabilities[0].canonical_id where last"). The rule for a capability group is different: there,
an active grant keeps the capability; see "A capability in use cannot be removed".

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
  set name is unique; a service requirement must name a known service and only scopes of that
  service, and a service at most once; a third-party service that a capability names cannot be
  deleted; a permission set that an active user grant refers to cannot be deleted; the coverage
  rule and the other agent rules also hold when an agent is updated.
- An update of a capability group that changes a name, a description, or scopes, and a
  capability group without a capability. The page shows a successful update only for metadata.
- For the metadata of a capability group or capability: the limit of 512 KiB for the request
  body, `"metadata": null`, a repeated or misspelled `metadata` member, and the rule that an
  unknown canonical ID in the path of a `PUT` gets `404` before the body is checked. No scenario
  on a running broker shows them. The reserved prefix, the label count, and the annotation size
  are shown for one object each, not for both the group and a capability.
- The metadata of a permission set is on the "Agent registration" page: see
  [Who sees metadata, and where else it applies](agent-registration.md#who-sees-metadata-and-where-else-it-applies).
- What a user grant gives after an update removed one of its capabilities from the permission
  set.
- The optional `capabilities` list in an agent's `permission_sets` entry is on the "Agent
  registration" page: see
  [Capabilities in a permission set entry](agent-registration.md#capabilities-in-a-permission-set-entry).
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
`adrs/20261127-190555-capability-model.md`. Metadata on capability groups and capabilities is
User Story 4 of that spec, with `adrs/20261211-142229-capability-object-metadata.md` and the
shared rules of `specs/20261127-093439-object-labels-annotations/spec.md`. The contract is
`api/admin/openapi.yaml`.
The scenarios are in `tests/e2e/permission_sets_test.go`,
`tests/e2e/capability_groups_test.go`, `tests/e2e/capability_metadata_test.go`,
`tests/e2e/object_metadata_test.go`,
`tests/e2e/agent_permission_requirements_test.go`, and
`tests/e2e/canonical_resource_ids_test.go`.

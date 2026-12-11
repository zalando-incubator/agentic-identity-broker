---
title: "Agent registration"
description: Living specification of how an administrator or governance system registers an agent and keeps its definition current. Every example on this page is checked against tests.
---

# Agent registration

An **Agent** has to be known to the broker before a user can delegate anything to it. This page
describes how an agent becomes known and how its definition is kept current, in the order a
governance team meets the behavior.

:::note How to read this page
This is a living specification. A badge after a sentence links to the test that proves it and
names its type: "e2e test" for an acceptance scenario on a running broker, "integration test", or
"unit test". Each HTTP exchange shown here is compared with what its scenario really sent and
received. `just living-docs` runs the comparison and fails when the page and the broker disagree.
UUIDs and timestamps are synthetic. The check compares timestamps by shape and UUIDs by which of
them are equal.
:::

## The cast

A company keeps its approved AI agents in an **AI registry**. The registry is the source of truth.
It knows each agent under its own identifier, such as `urn:example:ai-registry:agent:7f3a9c` for
the *Research Assistant*. A sync job copies registry entries to the broker through the admin API
as `admin@example.com`.

The broker gives every agent a UUID. Grants, sessions, and tokens refer to that UUID, so it must
never change. The registry identifier is stored next to it as the agent's **External ID**.

The broker already has a permission set that administrators call `github-read`.

## One call that creates or updates

The sync job does not ask first whether the broker knows an agent. It sends the definition it
wants under the registry identifier. This is **Agent Reconciliation**. When no agent holds the
External ID, the broker creates one and says where it lives: `example:agent-registration.reconcile.create`

```http example="agent-registration.reconcile.create"
PUT /api/agents?external_id=urn%3Aexample%3Aai-registry%3Aagent%3A7f3a9c HTTP/1.1
X-Remote-User: admin@example.com
Content-Type: application/json

{
  "display_name": "Research Assistant",
  "description": "Helps with academic research",
  "permission_sets": [
    {
      "permission_set_id": "github-read",
      "requirement_type": "mandatory"
    }
  ]
}

HTTP/1.1 201 Created
Location: /api/agents/550e8400-e29b-41d4-a716-446655440000
Content-Type: application/json

{
  "id": "550e8400-e29b-41d4-a716-446655440000",
  "canonical_id": null,
  "external_id": "urn:example:ai-registry:agent:7f3a9c",
  "display_name": "Research Assistant",
  "description": "Helps with academic research",
  "permission_sets": [
    {
      "permission_set_id": "770e8400-e29b-41d4-a716-446655440001",
      "requirement_type": "mandatory"
    }
  ],
  "created_at": "2026-10-30T09:00:00Z",
  "updated_at": "2026-10-30T09:00:00Z"
}
```

Three details are worth noticing:

- The body does not repeat the External ID. The query selector supplies it.
- [`Location` and `id` carry the same new UUID](assert:agent-registration.reconcile.create "response.headers.location == '/api/agents/' + response.body.id where request.method == 'PUT'").
  That UUID is the agent's identity from now on.
- The request names the permission set as
  [`github-read`](assert:agent-registration.reconcile.create "request.body.permission_sets[0].permission_set_id where request.method == 'PUT'").
  The response shows its UUID.

A lookup by the same identifier now returns
[exactly this agent](assert:agent-registration.reconcile.create "response.body.size() == 1 && response.body[0].external_id == 'urn:example:ai-registry:agent:7f3a9c' where request.method == 'GET'"):

```http example="agent-registration.reconcile.create"
GET /api/agents?external_id=urn%3Aexample%3Aai-registry%3Aagent%3A7f3a9c HTTP/1.1
X-Remote-User: admin@example.com

HTTP/1.1 200 OK

[
  {
    "id": "550e8400-e29b-41d4-a716-446655440000",
    "canonical_id": null,
    "external_id": "urn:example:ai-registry:agent:7f3a9c",
    "display_name": "Research Assistant",
    "description": "Helps with academic research",
    "permission_sets": [
      {
        "permission_set_id": "770e8400-e29b-41d4-a716-446655440001",
        "requirement_type": "mandatory"
      }
    ],
    "created_at": "2026-10-30T09:00:00Z",
    "updated_at": "2026-10-30T09:00:00Z"
  }
]
```

### Sending the same definition again changes nothing

Sync jobs retry. If the response to the first call is lost, the job sends the same request again.
The broker answers `200 OK` with the identical representation, including `updated_at`, and writes
nothing. `example:agent-registration.reconcile.replay` The job can therefore run on a schedule
without making every agent look recently changed.

When the registry entry does change, the same call updates the same agent. Its `id` and
`created_at` stay as they were. `example:agent-registration.reconcile.update`

If two sync workers send the first call for a new identifier at the same moment, exactly one
agent is created. One worker receives `201 Created` and the other `200 OK`, both with the same
UUID. `example:agent-registration.reconcile.concurrent-first-call`

### The definition replaces what the registry manages, not who the agent is

Suppose the Research Assistant has existed for a while. An administrator gave it the canonical ID
[`research-assistant`](assert:agent-registration.reconcile.full-replacement "response.body.canonical_id") and the client ID
[`research-upstream`](assert:agent-registration.reconcile.full-replacement "response.body.client_id"). It also has a governance URL,
a documentation URL, an interface URL, an allowed scope, and a service requirement. Alice has
granted it access.

The registry entry holds none of those extras, so the sync job sends only the short definition: `example:agent-registration.reconcile.full-replacement`

```http example="agent-registration.reconcile.full-replacement"
PUT /api/agents?external_id=urn%3Aexample%3Aai-registry%3Aagent%3A7f3a9c HTTP/1.1
X-Remote-User: admin@example.com
Content-Type: application/json

{
  "display_name": "Research Assistant",
  "description": "Helps with academic research",
  "permission_sets": [
    {
      "permission_set_id": "github-read",
      "requirement_type": "mandatory"
    }
  ]
}

HTTP/1.1 200 OK

{
  "id": "550e8400-e29b-41d4-a716-446655440000",
  "canonical_id": "research-assistant",
  "client_id": "research-upstream",
  "external_id": "urn:example:ai-registry:agent:7f3a9c",
  "display_name": "Research Assistant",
  "description": "Helps with academic research",
  "permission_sets": [
    {
      "permission_set_id": "770e8400-e29b-41d4-a716-446655440001",
      "requirement_type": "mandatory"
    }
  ],
  "created_at": "2026-10-30T09:00:00Z",
  "updated_at": "2026-10-31T14:00:00Z"
}
```

The identities survive: UUID, canonical ID, client ID, and External ID. The metadata URLs, the
scope, and the service requirement
[are gone](assert:agent-registration.reconcile.full-replacement "!('governance_url' in response.body) && !('user_documentation_url' in response.body) && !('agent_interface_url' in response.body) && !('allowed_scopes' in response.body) && !('service_requirements' in response.body)"),
because the definition no longer lists them. Alice's grant is untouched.

## An External ID belongs to one agent

Two agents cannot hold the same External ID. A second agent that claims the Research Assistant's
identifier through the ordinary create call is refused, and
[nothing is stored](assert:agent-registration.external-id.unique "response.body.size() == 2 where request.method == 'GET'"): `example:agent-registration.external-id.unique`

```http example="agent-registration.external-id.unique"
POST /api/agents HTTP/1.1
X-Remote-User: admin@example.com
Content-Type: application/json

{
  "display_name": "Research Assistant",
  "description": "Helps with academic research",
  "external_id": "urn:example:ai-registry:agent:7f3a9c",
  "permission_sets": [
    {
      "permission_set_id": "github-read",
      "requirement_type": "mandatory"
    }
  ]
}

HTTP/1.1 409 Conflict

{
  "error": "conflict",
  "message": "external_id is already held by another agent"
}
```

An update that addresses an agent by its UUID or by its canonical ID follows the same rule. It
cannot take the External ID of another agent, and both agents stay as they were. `example:agent-registration.external-id.unique-on-update`

The selector and the body cannot disagree either. A reconciliation call that addresses one
identifier and carries another in its body is rejected before anything changes: `example:agent-registration.reconcile.selector-mismatch`

```http example="agent-registration.reconcile.selector-mismatch"
PUT /api/agents?external_id=urn%3Aexample%3Aai-registry%3Aagent%3A7f3a9c HTTP/1.1
X-Remote-User: admin@example.com
Content-Type: application/json

{
  "display_name": "Research Assistant",
  "description": "Helps with academic research",
  "external_id": "urn:example:ai-registry:agent:1b44e0",
  "permission_sets": [
    {
      "permission_set_id": "github-read",
      "requirement_type": "mandatory"
    }
  ]
}

HTTP/1.1 400 Bad Request

{
  "error": "invalid external_id",
  "message": "body external_id must equal the selector"
}
```

## External IDs are matched literally

The broker does not interpret an External ID. It compares the exact characters. The same
identifier in upper case finds nothing, and the answer is
[an empty list](assert:agent-registration.external-id.lookup "response.body.size() == 0 where request.path == '/api/agents' && request.query.external_id == 'URN:EXAMPLE:AI-REGISTRY:AGENT:7F3A9C'"), not an error: `example:agent-registration.external-id.lookup`

```http example="agent-registration.external-id.lookup"
GET /api/agents?external_id=URN%3AEXAMPLE%3AAI-REGISTRY%3AAGENT%3A7F3A9C HTTP/1.1
X-Remote-User: admin@example.com

HTTP/1.1 200 OK

[]
```

An agent's canonical ID is not an External ID. Looking it up as one also
[finds nothing](assert:agent-registration.external-id.lookup "response.body.size() == 0 where request.query.external_id == 'research-assistant'"):

```http example="agent-registration.external-id.lookup"
GET /api/agents?external_id=research-assistant HTTP/1.1
X-Remote-User: admin@example.com

HTTP/1.1 200 OK

[]
```

## An agent without a registry entry

Not every agent comes from the registry. An administrator can register one directly with the
ordinary create call. The External ID is optional, and any number of agents can be without one: `example:agent-registration.by-uuid.create`

```http example="agent-registration.by-uuid.create"
POST /api/agents HTTP/1.1
X-Remote-User: admin@example.com
Content-Type: application/json

{
  "display_name": "Research Assistant",
  "description": "Helps with academic research",
  "permission_sets": [
    {
      "permission_set_id": "github-read",
      "requirement_type": "mandatory"
    }
  ]
}

HTTP/1.1 201 Created

{
  "id": "660e8400-e29b-41d4-a716-446655440002",
  "canonical_id": null,
  "display_name": "Research Assistant",
  "description": "Helps with academic research",
  "permission_sets": [
    {
      "permission_set_id": "770e8400-e29b-41d4-a716-446655440001",
      "requirement_type": "mandatory"
    }
  ],
  "created_at": "2026-10-30T09:00:00Z",
  "updated_at": "2026-10-30T09:00:00Z"
}
```

The response has [no `external_id` member](assert:agent-registration.by-uuid.create "!('external_id' in response.body)"), because the agent has none.
An empty string does not mean "none". The create call and the update call both reject `"external_id": ""` with
[`400`](assert:agent-registration.by-uuid.create "response.status where request.method != 'GET' && 'external_id' in request.body && request.body.external_id == ''") Bad Request
and the error [`validation failed`](assert:agent-registration.by-uuid.create "response.body.error where response.status == 400"). `example:agent-registration.by-uuid.create`

The administrator reads the agent at `GET /api/agents/…` with its UUID. `example:agent-registration.by-uuid.read`
`GET /api/agents` without a filter lists every agent. `example:agent-registration.by-uuid.list`

### Changing an agent by its UUID

A `PUT` to the agent's UUID changes it. Take the Research Assistant from the registry again,
with the canonical ID [`research-assistant`](assert:agent-registration.by-uuid.update "response.body.canonical_id where request.method == 'PUT'"),
a governance URL, a redirect URI, a client metadata
document URL, an allowed scope, and a service requirement. An administrator renames it and
repeats its own External ID: `example:agent-registration.by-uuid.update`

```http example="agent-registration.by-uuid.update"
PUT /api/agents/550e8400-e29b-41d4-a716-446655440000 HTTP/1.1
X-Remote-User: admin@example.com
Content-Type: application/json

{
  "display_name": "Research Assistant v2",
  "description": "Helps with academic research",
  "external_id": "urn:example:ai-registry:agent:7f3a9c",
  "permission_sets": [
    {
      "permission_set_id": "github-read",
      "requirement_type": "mandatory"
    }
  ]
}

HTTP/1.1 200 OK

{
  "id": "550e8400-e29b-41d4-a716-446655440000",
  "canonical_id": "research-assistant",
  "external_id": "urn:example:ai-registry:agent:7f3a9c",
  "display_name": "Research Assistant v2",
  "description": "Helps with academic research",
  "permission_sets": [
    {
      "permission_set_id": "770e8400-e29b-41d4-a716-446655440001",
      "requirement_type": "mandatory"
    }
  ],
  "created_at": "2026-10-30T09:00:00Z",
  "updated_at": "2026-10-31T14:00:00Z"
}
```

An agent can repeat the External ID that it already holds. That is not a conflict, and a lookup
by the identifier still returns
[this one agent](assert:agent-registration.by-uuid.update "response.body.size() == 1 where request.method == 'GET'").
As with reconciliation, the body is the whole definition: the response
[no longer shows](assert:agent-registration.by-uuid.update "!('governance_url' in response.body) && !('redirect_uris' in response.body) && !('client_uris' in response.body) && !('allowed_scopes' in response.body) && !('service_requirements' in response.body) where request.method == 'PUT'")
the URLs, the scope, or the service requirement.

### Deleting an agent

`DELETE /api/agents/…` with the agent's UUID answers
[`204`](assert:agent-registration.delete.tokens-end "response.status where request.method == 'DELETE'") No Content.
A refresh token that the broker issued to the agent then gets
[an error](assert:agent-registration.delete.tokens-end "'error' in response.body where last") and
[no tokens](assert:agent-registration.delete.tokens-end "!('access_token' in response.body) && !('refresh_token' in response.body) where last"). `example:agent-registration.delete.tokens-end`
The call can be repeated: for an agent that does not exist, the answer is also
[`204`](assert:agent-registration.delete.idempotent "facts.status") No Content. `example:agent-registration.delete.idempotent`

## Capabilities in a permission set entry

A permission set bundles capabilities, and each capability is mandatory or optional in the set;
see [Permission sets](permission-sets.md). An entry in an agent's `permission_sets` list can
carry its own `capabilities` list. With that list, the agent selects some capabilities of the set,
or makes an optional capability mandatory for itself. `example:agent-registration.capabilities.tighten-or-subset`

Suppose the permission set "Google Calendar" has two capabilities: `google-calendar-view` is
mandatory and `google-calendar-edit` is optional. The *Workspace Assistant* cannot work without
write access to the calendar, so its entry makes both mandatory. The blocks in this section show
only the members that matter here:

```http example="agent-registration.capabilities.tighten-or-subset"
POST /api/agents HTTP/1.1
X-Remote-User: admin@example.com
Content-Type: application/json

{
  "display_name": "Workspace Assistant",
  "permission_sets": [
    {
      "permission_set_id": "770e8400-e29b-41d4-a716-446655440011",
      "requirement_type": "mandatory",
      "capabilities": [
        {
          "capability_id": "990e8400-e29b-41d4-a716-446655440011",
          "requirement_type": "mandatory"
        },
        {
          "capability_id": "google-calendar-edit",
          "requirement_type": "mandatory"
        }
      ]
    }
  ],
  "…": "…"
}

HTTP/1.1 201 Created

{
  "id": "550e8400-e29b-41d4-a716-446655440011",
  "permission_sets": [
    {
      "permission_set_id": "770e8400-e29b-41d4-a716-446655440011",
      "requirement_type": "mandatory",
      "capabilities": [
        {
          "capability_id": "990e8400-e29b-41d4-a716-446655440011",
          "requirement_type": "mandatory"
        },
        {
          "capability_id": "990e8400-e29b-41d4-a716-446655440012",
          "requirement_type": "mandatory"
        }
      ]
    }
  ],
  "…": "…"
}
```

The request can name a capability by its UUID or by its canonical ID. The response gives the
UUID of each capability, and `google-calendar-edit` is now
[`mandatory`](assert:agent-registration.capabilities.tighten-or-subset "response.body.permission_sets[0].capabilities[1].requirement_type where request.path == '/api/agents' && response.status == 201 && request.body.permission_sets[0].capabilities.size() == 2 && request.body.permission_sets[0].capabilities[1].requirement_type == 'mandatory'") for this agent. The permission set does not change.

The broker accepts two more entries in the same scenario. An entry that repeats the set, with
`google-calendar-view` mandatory and `google-calendar-edit` optional, gets
[`201`](assert:agent-registration.capabilities.tighten-or-subset "response.status where request.path == '/api/agents' && request.body.permission_sets[0].capabilities.size() == 2 && request.body.permission_sets[0].capabilities[1].requirement_type == 'optional' && request.body.permission_sets[0].capabilities[1].capability_id == 'google-calendar-edit'"). An entry that lists only `google-calendar-view` gets
[`201`](assert:agent-registration.capabilities.tighten-or-subset "response.status where request.path == '/api/agents' && request.body.permission_sets[0].capabilities.size() == 1 && request.body.permission_sets[0].capabilities[0].requirement_type == 'mandatory'"), and the agent's entry then has
[1](assert:agent-registration.capabilities.tighten-or-subset "response.body.permission_sets[0].capabilities.size() where request.path == '/api/agents' && response.status == 201 && request.body.permission_sets[0].capabilities.size() == 1") capability.

An entry can only tighten the set. The broker refuses these entries, and stores no agent for
them:

- The entry marks `google-calendar-view` as optional, but the set marks it as mandatory. The
  answer is
  [`400`](assert:agent-registration.capabilities.tighten-or-subset "response.status where request.path == '/api/agents' && request.body.permission_sets[0].capabilities.size() == 1 && request.body.permission_sets[0].capabilities[0].requirement_type == 'optional'").
- The entry lists `google-drive-view`, a capability that the set does not include. The answer is
  [`400`](assert:agent-registration.capabilities.tighten-or-subset "response.status where request.path == '/api/agents' && request.body.permission_sets[0].capabilities.size() == 2 && request.body.permission_sets[0].capabilities[1].capability_id == 'google-drive-view'").
- The entry has an empty `capabilities` list. The answer is
  [`400`](assert:agent-registration.capabilities.tighten-or-subset "response.status where request.path == '/api/agents' && request.body.permission_sets[0].capabilities.size() == 0").

The message says which rule the entry breaks:

```http example="agent-registration.capabilities.tighten-or-subset"
POST /api/agents HTTP/1.1
X-Remote-User: admin@example.com
Content-Type: application/json

{
  "display_name": "Workspace Assistant",
  "permission_sets": [
    {
      "permission_set_id": "770e8400-e29b-41d4-a716-446655440011",
      "requirement_type": "mandatory",
      "capabilities": [
        {
          "capability_id": "google-calendar-view",
          "requirement_type": "optional"
        }
      ]
    }
  ],
  "…": "…"
}

HTTP/1.1 400 Bad Request

{
  "error": "validation failed",
  "message": "permission_sets[0].capabilities[0]: capability 990e8400-e29b-41d4-a716-446655440011 is mandatory in the permission set and cannot be optional"
}
```

A later update of the permission set must keep such an entry valid; see
[Changing a permission set that agents declare](permission-sets.md#changing-a-permission-set-that-agents-declare).

## Labels and annotations

An administrator categorizes an agent with **Object Metadata**: the `metadata` member of its
definition. A **Label** is a short key and value that identifies a category, such as
`deployment=local`. An **Annotation** is a note for tools and people, such as the Git revision
that a definition came from.

A second team keeps its agents in Git. Its GitOps controller reconciles the *Review Bot* under
the External ID [`review-bot`](assert:agent-registration.metadata.reconcile-label-change "response.body.external_id")
and sends both maps with the first call. The blocks in this section
show only the members that matter here: `example:agent-registration.metadata.reconcile-label-change`

```http example="agent-registration.metadata.reconcile-label-change"
PUT /api/agents?external_id=review-bot HTTP/1.1
X-Remote-User: admin@example.com
Content-Type: application/json

{
  "display_name": "Review Bot",
  "metadata": {
    "annotations": {
      "gitops.example.com/revision": "4f2c9e1",
      "sentinel.example.com/zz-annotation-7f3a9c": "zz-annotation-value-7f3a9c 東京"
    },
    "labels": {
      "deployment": "local",
      "sentinel.example.com/zz-label-7f3a9c": "zz-label-value-7f3a9c",
      "team.example.com/owner": "platform"
    }
  },
  "…": "…"
}

HTTP/1.1 201 Created
Location: /api/agents/880e8400-e29b-41d4-a716-446655440003

{
  "id": "880e8400-e29b-41d4-a716-446655440003",
  "external_id": "review-bot",
  "metadata": {
    "labels": {
      "deployment": "local",
      "sentinel.example.com/zz-label-7f3a9c": "zz-label-value-7f3a9c",
      "team.example.com/owner": "platform"
    },
    "annotations": {
      "gitops.example.com/revision": "4f2c9e1",
      "sentinel.example.com/zz-annotation-7f3a9c": "zz-annotation-value-7f3a9c 東京"
    }
  },
  "…": "…"
}
```

The ordinary create call takes the same member. The response, a read by UUID, and the list
return every key and value exactly as sent, with the keys of each map in ascending order. `example:agent-registration.metadata.create`

### Reconciliation compares the maps, not their order

A controller does not always write map keys in the same order. A reconciliation call that
carries the same labels and annotations in another key order changes nothing: the answer is
`200 OK` with the same `updated_at`, and no audit record is written. `example:agent-registration.metadata.reconcile-reordered`
When the controller changes one label, here `deployment` from
[`local`](assert:agent-registration.metadata.reconcile-label-change "request.body.metadata.labels.deployment where response.status == 201") to
[`production`](assert:agent-registration.metadata.reconcile-label-change "response.body.metadata.labels.deployment where response.status == 200"),
and nothing else, the call is a real update. `updated_at` advances and the broker writes
[one](assert:agent-registration.metadata.reconcile-label-change "facts.updated_audit_records == 1") `agents.agent.updated` audit record. No log record, span, or metric carries a key or value of
either map. `example:agent-registration.metadata.reconcile-label-change`

Metadata is part of the definition, so each write replaces it whole. This holds for a `PUT` to
the UUID and for reconciliation. A definition without `metadata`, or with `"metadata": {}`,
leaves the agent with
[no labels and no annotations](assert:agent-registration.metadata.full-replacement "!('metadata' in response.body) where 'metadata' in request.body && request.body.metadata.size() == 0").
A definition with only `labels`
[removes every annotation](assert:agent-registration.metadata.full-replacement "!('annotations' in response.body.metadata) where 'metadata' in request.body && 'labels' in request.body.metadata && !('annotations' in request.body.metadata)").
Keys are never merged. A response omits an empty map, and
[omits `metadata`](assert:agent-registration.metadata.full-replacement "!('metadata' in response.body) where !('metadata' in request.body)")
when both maps are empty. `example:agent-registration.metadata.full-replacement`

`"metadata": null` is not a way to clear. The create call, the `PUT` to the UUID, and
reconciliation reject it with
[`400`](assert:agent-registration.metadata.null "response.status where response.body.message == 'metadata must not be null'") Bad Request
and the message [`metadata must not be null`](assert:agent-registration.metadata.null "response.body.message where response.status == 400"),
and the agent stays as it was. A `null` for
[`labels`](assert:agent-registration.metadata.null "!('labels' in response.body.metadata) where response.status == 200") or for
[`annotations`](assert:agent-registration.metadata.null "!('annotations' in response.body.metadata) where request.method == 'POST' && response.status == 201")
means that this map is empty. `example:agent-registration.metadata.null`

### Metadata that the broker refuses

The broker compares keys and values literally. It does not trim them or change their case, so
an agent can carry the labels
[`exposure`](assert:agent-registration.metadata.literal "'exposure' in response.body.metadata.labels where request.path == '/api/agents' && response.status == 201") and
[`Exposure`](assert:agent-registration.metadata.literal "'Exposure' in response.body.metadata.labels where request.path == '/api/agents' && response.status == 201")
side by side. An annotation key may have upper-case letters in its prefix, as in
[`Example.com/Owner`](assert:agent-registration.metadata.literal "'Example.com/Owner' in response.body.metadata.annotations where request.path == '/api/agents' && response.status == 201").
A label key [may not](assert:agent-registration.metadata.literal "response.status == 400 where request.path == '/api/agents' && 'Example.com/owner' in request.body.metadata.labels"). `example:agent-registration.metadata.literal`

A write with metadata that breaks a rule is refused whole with
[`400`](assert:agent-registration.metadata.invalid-label "response.status where request.method == 'POST'") Bad Request and the error
[`validation failed`](assert:agent-registration.metadata.invalid-label "response.body.error where response.status == 400"), and nothing is stored. Examples are a label key with a leading space, with
an upper-case prefix, or with two `/` separators; a label value with a trailing space or with
[64](assert:agent-registration.metadata.invalid-label "request.body.metadata.labels.deployment.size() where request.path == '/api/agents' && 'deployment' in request.body.metadata.labels && request.body.metadata.labels.deployment.startsWith('vv')")
characters; and a key that appears twice in one map. `example:agent-registration.metadata.invalid-label`
An agent holds at most
[64](assert:agent-registration.metadata.limits "request.body.metadata.labels.size() where response.status == 200 && request.body.metadata.labels.size() != 0") labels.
The keys and values of its annotations together take at most
[65,536 bytes](assert:agent-registration.metadata.limits "response.body.message.endsWith('exceeds 65536 bytes') where response.status == 400 && response.body.message.startsWith('metadata.annotations')"). One label or one byte more is refused. `example:agent-registration.metadata.limits`

Keys with the prefix
[`agenticidentitybroker.dev`](assert:agent-registration.metadata.reserved-key "response.status == 400 where 'labels' in request.body.metadata && 'agenticidentitybroker.dev/tier' in request.body.metadata.labels"),
or with a prefix that ends in
[`.agenticidentitybroker.dev`](assert:agent-registration.metadata.reserved-key "response.status == 400 where 'annotations' in request.body.metadata && 'policy.agenticidentitybroker.dev/note' in request.body.metadata.annotations"),
are reserved for the broker in both maps. The message names the map
and the rule. It never repeats the key or the value: `example:agent-registration.metadata.reserved-key`

```http example="agent-registration.metadata.reserved-key"
POST /api/agents HTTP/1.1
X-Remote-User: admin@example.com
Content-Type: application/json

{
  "display_name": "Review Bot",
  "metadata": {
    "labels": {
      "agenticidentitybroker.dev/tier": "gold"
    }
  },
  "…": "…"
}

HTTP/1.1 400 Bad Request

{
  "error": "validation failed",
  "message": "metadata.labels contains a reserved key"
}
```

A prefix that only contains the reserved name, such as
[`example.agenticidentitybroker.dev.evil.com`](assert:agent-registration.metadata.reserved-key "response.status == 201 where 'labels' in request.body.metadata && 'example.agenticidentitybroker.dev.evil.com/tier' in request.body.metadata.labels"),
is an ordinary prefix and is accepted. `example:agent-registration.metadata.reserved-key`

Because an omitted `metadata` clears an agent's maps, a misspelled member must not pass as an
omitted one. The decoder refuses a body that spells the member `Metadata` or repeats it, and a
`metadata` object with a member other than `labels` and `annotations`. `example:agent-registration.metadata.single-member`

### Who sees metadata, and where else it applies

Only the admin API returns and accepts metadata. Alice's delegation overview and agent detail carry
[no `metadata`](assert:agent-registration.metadata.admin-only "!('metadata' in response.body.data.agent) where request.method == 'GET' && request.path.startsWith('/api/consent/agents/') && !request.path.endsWith('/grants')"), and a `metadata` member in an end-user request writes
[nothing](assert:agent-registration.metadata.admin-only "facts.end_user_metadata_written == null"). Consent,
token exchange, and tool approval give the same results for resources with and without
metadata. `example:agent-registration.metadata.admin-only`
A token claims policy can select Agent labels on purpose; see
[Token issuance and refresh](token-issuance-and-refresh.md).

Permission sets, third-party services, and service accounts take the same `metadata` member
under the same rules. `example:agent-registration.metadata.permission-set`
One difference matters: an update of
[a service](assert:agent-registration.metadata.service "!('metadata' in request.body) && 'labels' in response.body.metadata && 'annotations' in response.body.metadata where request.method == 'PUT'") or of
[a service account](assert:agent-registration.metadata.service-account "!('metadata' in request.body) && 'labels' in response.body.metadata && 'annotations' in response.body.metadata where request.method == 'PUT'")
that omits `metadata` keeps the stored maps. `example:agent-registration.metadata.service` `example:agent-registration.metadata.service-account`

## Upgrading a broker that holds duplicate External IDs

Earlier broker versions did not require an External ID to be unique. A database from that time
can hold two agents with the same External ID, or an agent whose External ID is the empty string.

The schema migration that adds the rule does not run on such a database. It stops with an error
that names the UUIDs of the affected agents, and it changes no agent, grant, or client metadata
document URL. The broker that was already running still serves the agents. `example:agent-registration.upgrade.blocked-on-duplicates`
An empty External ID blocks the migration in the same way, and the error reports both kinds
together. `example:agent-registration.upgrade.blocked-on-empty`

The migration never chooses which agent keeps an identifier. An administrator decides, and
corrects the other agents on the old broker with a `PUT` to each UUID: the definition carries
another External ID, or none. After that the migration succeeds and changes no row, and a new
agent that claims a taken External ID gets `409 Conflict`. `example:agent-registration.upgrade.remediated`
The migration can be rolled back and applied again. Agents and grants are the same after each
step. `example:agent-registration.upgrade.rollback`

[Storage and encryption](storage-and-encryption.md) describes the migration itself. The operator
runbook `docs/operations/agent-external-id-uniqueness.md` gives the inventory queries and the
full procedure.

## Not yet on this page

- No test shows what happens to an agent's user grants when the agent is deleted, so the page
  does not state it.
- No scenario sends a `metadata` member that is misspelled, repeated, or holds an unknown
  member to a running broker. Only a unit test of the decoder proves that rule.
- The page gives examples of refused keys and values, not the full grammar. Rules such as the
  length of a key prefix, or that an annotation value cannot hold a NUL character, are not stated
  here because no scenario on a running broker proves them.
- No scenario on this page shows which capabilities an agent asks for when its entry has no
  `capabilities` list, or how the list changes the consent screen. See
  [Consent and delegation](consent-and-delegation.md).
- How an agent is registered as an OAuth2 client is on
  [Client registration and authentication](client-registration-and-authentication.md).

## Sources

The behavior on this page was decided in `specs/054-agent-external-id-filter/spec.md`,
`specs/055-agent-external-id-upsert/spec.md`,
`specs/20261127-093439-object-labels-annotations/spec.md`,
`specs/20261127-140720-capability-model/spec.md`,
`adrs/047-unique-agent-external-id-reconcile.md`,
`adrs/20261127-130441-object-labels-annotations.md`, and
`adrs/20261127-190555-capability-model.md`. The contract is `api/admin/openapi.yaml`.
The scenarios are in `tests/e2e/agent_external_id_upsert_test.go`,
`tests/e2e/canonical_resource_ids_test.go`, `tests/e2e/refresh_consent_e2e_test.go`,
`tests/e2e/object_metadata_test.go`, and `tests/e2e/agent_permission_requirements_test.go`. The decoder test is
`internal/adapters/http/handlers/admin/object_metadata_test.go`.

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
  "service_account_links": {},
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
    "service_account_links": {},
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
  "service_account_links": {},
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
  "service_account_links": {},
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
  "service_account_links": {},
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

## An agent that acts for itself

The agents above act for a user. An agent can also be set up to act for itself, with a
**Service Account** in place of a user's session; see [Service accounts](service-accounts.md).
The administrator records two things, and both are on this page. The agent's definition names
the service account that the agent uses at each service. The agent's **self-grant** names the
capabilities that the administrator grants the agent for its own use.

The company's *Triage bot* sorts the issues on a third-party service, the *Platform*. The broker
holds one service account for the Platform, `platform-triage`, with the **Ceiling** `read`,
`write`, and `drive`. Two permission sets exist. "Reader" has the mandatory capability
`platform-read`, with the scope `read`. "Operator" has `platform-read` as a mandatory capability
and `platform-write`, with the scope `write`, as an optional one. The Triage bot declares
"Reader" as mandatory and "Operator" as optional.

### Choosing the service account

The member `service_account_links` of an agent's definition is a map. Each key is the UUID of a
service, and the value is the UUID of one service account of that service. The administrator
creates a second Triage bot with a link. The blocks in this section show only the members that
matter here: `example:agent-registration.account-links.replace`

```http example="agent-registration.account-links.replace"
POST /api/agents HTTP/1.1
X-Remote-User: admin@example.com
Content-Type: application/json

{
  "display_name": "Triage bot",
  "external_id": "platform/linked-triage",
  "service_account_links": {
    "880e8400-e29b-41d4-a716-446655440020": "aa0e8400-e29b-41d4-a716-446655440020"
  },
  "…": "…"
}

HTTP/1.1 201 Created

{
  "id": "550e8400-e29b-41d4-a716-446655440020",
  "external_id": "platform/linked-triage",
  "service_account_links": {
    "880e8400-e29b-41d4-a716-446655440020": "aa0e8400-e29b-41d4-a716-446655440020"
  },
  "…": "…"
}
```

A read by UUID, a lookup by External ID, and the list return the same map. The map is part of
the definition, so a `PUT` to the UUID and a reconciliation call each replace it whole. A
definition that names another account of the Platform moves the link to that account. A
definition without the member
[removes every link](assert:agent-registration.account-links.replace "response.body.service_account_links.size() == 0 where request.method == 'PUT' && !('service_account_links' in request.body)"),
and so does `null` or an empty map. A reconciliation call that repeats the stored definition and
the stored links changes nothing: `updated_at` stays, and the broker writes no audit record.
`example:agent-registration.account-links.replace`

The broker never chooses an account. The Platform holds exactly one account, and an agent that
is created without links still has
[none](assert:agent-registration.account-links.explicit-only "response.body.service_account_links.size() == 0 where request.method == 'POST' && request.path == '/api/agents' && response.status == 201"). `example:agent-registration.account-links.explicit-only`
A link names UUIDs only, because the name of an account can change. The broker refuses these
maps with
[`400`](assert:agent-registration.account-links.explicit-only "response.status where request.method != 'GET' && response.body.error == 'validation failed'") Bad Request
and the error
[`validation failed`](assert:agent-registration.account-links.explicit-only "response.body.error where response.status == 400"):

- A key or a value is not a UUID. This includes the canonical ID of the service or of the
  account. The message is
  [`service_account_links keys and values must be UUIDs`](assert:agent-registration.account-links.explicit-only "response.body.message where response.status == 400 && 'platform' in request.body.service_account_links").
- The value is the UUID of no account, or of an account that belongs to another service. The
  message [names the account and the service](assert:agent-registration.account-links.explicit-only "response.body.message.startsWith('service account ') && response.body.message.contains(' is not an account of service ') where response.status == 400 && !response.body.message.endsWith('UUIDs')").

The create call, the `PUT` to the UUID, and reconciliation give the same answers. A refused
write changes nothing, also when only one entry of the map is wrong: the agent keeps its
definition, its links, and its `updated_at`. `example:agent-registration.account-links.explicit-only`

What a link means for the account, such as when the account can be deleted, is on
[Service accounts](service-accounts.md#an-agent-links-an-account).

### Granting capabilities to the agent itself

The Triage bot is now linked to `platform-triage`. It has no self-grant yet, so a read of
`/api/agents/…/self-grant` answers
[`404`](assert:agent-registration.self-grant.create "response.status where request.method == 'GET' && request.path.endsWith('/self-grant') && response.body.error == 'not found'") Not Found
with the message
[`agent has no self-grant`](assert:agent-registration.self-grant.create "response.body.message where response.status == 404").
The administrator grants the optional capability `platform-write` of "Operator" for one hour: `example:agent-registration.self-grant.create`

```http example="agent-registration.self-grant.create"
PUT /api/agents/550e8400-e29b-41d4-a716-446655440021/self-grant HTTP/1.1
X-Remote-User: admin@example.com
Content-Type: application/json

{
  "granted_permission_sets": [
    {
      "permission_set_id": "770e8400-e29b-41d4-a716-446655440022",
      "granted_capability_ids": ["990e8400-e29b-41d4-a716-446655440022"]
    }
  ],
  "valid_until": "2026-12-18T10:00:00Z"
}

HTTP/1.1 201 Created
Location: /api/agents/550e8400-e29b-41d4-a716-446655440021/self-grant
ETag: "bb0e8400-e29b-41d4-a716-446655440020:1"

{
  "granted_permission_sets": [
    {
      "permission_set_id": "770e8400-e29b-41d4-a716-446655440021",
      "granted_capability_ids": ["990e8400-e29b-41d4-a716-446655440021"]
    },
    {
      "permission_set_id": "770e8400-e29b-41d4-a716-446655440022",
      "granted_capability_ids": [
        "990e8400-e29b-41d4-a716-446655440021",
        "990e8400-e29b-41d4-a716-446655440022"
      ]
    }
  ],
  "valid_until": "2026-12-18T10:00:00Z"
}
```

The request asked for one capability, and the saved self-grant has more. The broker added the
agent's mandatory permission set, "Reader", and the mandatory capability `platform-read` of each
granted set. It adds nothing that is optional. A read returns the saved self-grant with the same
`ETag`. The broker writes one audit record,
[`consent.agent_grant.created`](assert:agent-registration.self-grant.create "facts.audit_event"),
which names the agent and the administrator. `example:agent-registration.self-grant.create`

An agent has at most one self-grant, and each `PUT` replaces it whole. An empty body, `{}`, asks
for the mandatory entries only. `example:agent-registration.self-grant.link-required`
The body of a read can go back unchanged. The answer is then
[`200`](assert:agent-registration.self-grant.replay "response.status where request.method == 'PUT' && request.path.endsWith('/self-grant') && 'if-match' in request.headers") OK
with the same body and the same `ETag`, and the broker writes nothing: the only audit record of
the scenario is the
[`consent.agent_grant.created`](assert:agent-registration.self-grant.replay "facts.audit_event")
of the first write. The order of the sets and of the capabilities in a request does not matter.
The self-grant holds UUIDs only, so it also stays the same when an administrator renames a
permission set, or changes the order of the agent's declarations. `example:agent-registration.self-grant.replay`

#### What the administrator can select

The selection follows the agent's definition. The broker refuses a write with
[`400`](assert:agent-registration.self-grant.not-eligible "response.status where request.method == 'PUT' && request.path.endsWith('/self-grant') && 'if-match' in request.headers") Bad Request
and the error
[`validation failed`](assert:agent-registration.self-grant.not-eligible "response.body.error where response.status == 400"),
and keeps the saved self-grant, in these cases:

- The request selects a permission set that the agent does not declare. The message
  [ends with `is not declared by the agent`](assert:agent-registration.self-grant.not-eligible "response.body.message.endsWith(' is not declared by the agent') where response.status == 400 && response.body.message.startsWith('permission set')"). `example:agent-registration.self-grant.not-eligible`
- The request selects a capability that the agent's entry for the set leaves out; see
  [Capabilities in a permission set entry](#capabilities-in-a-permission-set-entry). The message
  [names the capability and the set](assert:agent-registration.self-grant.not-eligible "response.body.message.contains(' is not effective for the agent in permission set ') where response.status == 400 && response.body.message.startsWith('capability')"). `example:agent-registration.self-grant.not-eligible`
- The request selects an optional set and no capability of it, and the set has no mandatory
  capability. The message
  [starts with `select at least one capability for permission set`](assert:agent-registration.self-grant.empty-selection "response.body.message.startsWith('select at least one capability for permission set ') where response.status == 400 && !response.body.message.startsWith('unknown')"). `example:agent-registration.self-grant.empty-selection`
- A mandatory set of the agent has no mandatory capability, and the request selects none. The
  broker does not select an optional capability by itself. The message is the same, and the
  administrator must name a capability. `example:agent-registration.self-grant.mandatory-set-choice`
- The request names a permission set or a capability that does not exist, for example
  [`unknown or invalid capability reference no-such-capability`](assert:agent-registration.self-grant.empty-selection "response.body.message where response.status == 400 && response.body.message.contains('capability reference')"). `example:agent-registration.self-grant.empty-selection`

An optional set that the request does not select stays ungranted. When the administrator later
adds one optional capability to a saved self-grant, the broker writes one
[`consent.agent_grant.updated`](assert:agent-registration.self-grant.empty-selection "facts.audit_event")
audit record. `example:agent-registration.self-grant.empty-selection`

#### The selection must fit the links and the Ceilings

A self-grant is of no use without an account, so the broker compares each write with the
agent's links. Suppose the Triage bot has no link yet. Its mandatory capability `platform-read`
needs the Platform, and the broker refuses the self-grant: `example:agent-registration.self-grant.link-required`

```http example="agent-registration.self-grant.link-required"
PUT /api/agents/550e8400-e29b-41d4-a716-446655440021/self-grant HTTP/1.1
X-Remote-User: admin@example.com
Content-Type: application/json

{}

HTTP/1.1 400 Bad Request

{
  "error": "validation failed",
  "message": "mandatory capability requires an account link for service 880e8400-e29b-41d4-a716-446655440020"
}
```

Nothing is saved, and the broker does not link the Platform's only account by itself: the
agent's map is still
[empty](assert:agent-registration.self-grant.link-required "response.body.service_account_links.size() == 0 where request.method == 'GET' && !request.path.endsWith('/self-grant')").
After the administrator adds the link, the same request gets
[`201`](assert:agent-registration.self-grant.link-required "response.status where request.method == 'PUT' && request.path.endsWith('/self-grant') && response.status != 400") Created. `example:agent-registration.self-grant.link-required`
Only a mandatory capability needs a link. A self-grant whose only capability at the Platform is
optional is saved without a link, also when the agent has a mandatory service requirement for
the Platform, and the broker
[creates no link](assert:agent-registration.self-grant.optional-unlinked "response.body.service_account_links.size() == 0 where last"). `example:agent-registration.self-grant.optional-unlinked`

For each linked service, the scopes of the granted capabilities must be in the Ceiling of the
linked account. The broker compares the scope names literally. A capability with the scope
`drive.readonly` does not fit the Ceiling `read`, `write`, `drive`, and the answer is
[`400`](assert:agent-registration.self-grant.ceiling "response.status where request.method == 'PUT' && request.path.endsWith('/self-grant') && response.body.error == 'validation failed'") Bad Request
with a message that
[starts with `granted scopes exceed account ceiling for service`](assert:agent-registration.self-grant.ceiling "response.body.message.startsWith('granted scopes exceed account ceiling for service ') where response.status == 400").
After the administrator adds `drive.readonly` to the Ceiling, the broker saves the same request.
The comparison uses every scope of the granted capabilities. The required scopes of an agent's
service requirement do not reduce them. `example:agent-registration.self-grant.ceiling`

#### Later changes are never blocked

The broker makes these comparisons when a self-grant is written, and at no other time. They are
feedback for the administrator. A later change to the agent, to a permission set, to a
capability, or to an account is never refused because of a saved self-grant, so an administrator
can always reduce access during an incident.

- A change to a link, or its removal, leaves the saved self-grant as it is. This also holds for
  a link to an account with a smaller Ceiling. `example:agent-registration.account-links.grant-independent`
- A saved self-grant holds the capability UUIDs from the time of the write. When a permission
  set or the agent's entry later includes more capabilities, a read still returns the saved
  UUIDs and no others. `example:agent-registration.self-grant.saved-selection`
- The administrator can remove `platform-write` from the agent's entry while the self-grant
  holds it. A read still returns the saved self-grant. A write of that body is now refused with
  a message that
  [names the capability and the set](assert:agent-registration.self-grant.stale-declaration "response.body.message.contains(' is not effective for the agent in permission set ') where response.status == 400"),
  until the administrator sends a selection that fits. A capability that becomes mandatory
  later enters the self-grant only with the next write. `example:agent-registration.self-grant.stale-declaration`
- The administrator can reduce the Ceiling of the linked account to `read`, or add a scope to
  a granted capability. A read still returns the saved self-grant. A write of that body gets
  [`400`](assert:agent-registration.self-grant.stale-ceiling "response.status where request.method == 'PUT' && request.path.endsWith('/self-grant') && response.body.error == 'validation failed'") Bad Request
  until the Ceiling covers the scopes again. `example:agent-registration.self-grant.stale-ceiling`

#### Expiry, concurrent changes, and removal

`valid_until` is optional. A self-grant without it, or with `null`, has no expiry. A write with
a `valid_until` that is not in the future is refused with the message
[`valid_until must be in the future`](assert:agent-registration.self-grant.expiry "response.body.message where response.status == 400").
The broker does not delete a self-grant at its expiry. A read still returns it, with its
`valid_until`, until an administrator replaces or deletes it. `example:agent-registration.self-grant.expiry`

The `ETag` changes with each change of the self-grant. A `PUT` or a `DELETE` can carry it in
`If-Match`. When another administrator changed the self-grant in the meantime, the answer is
[`412`](assert:agent-registration.self-grant.stale-if-match "response.status where response.body.error == 'precondition failed'") Precondition Failed
with the message
[`self-grant version does not match`](assert:agent-registration.self-grant.stale-if-match "response.body.message where response.status == 412"),
and nothing changes. Without `If-Match`, the last write wins. `DELETE` answers
[`204`](assert:agent-registration.self-grant.stale-if-match "response.status where request.method == 'DELETE' && response.status != 412") No Content,
and the agent has no self-grant afterwards. A self-grant that is created again has a new
`ETag`, also when its content is the same, so an `ETag` of the deleted self-grant gets `412`
too. `example:agent-registration.self-grant.stale-if-match`

#### Who can manage a self-grant

The self-grant exists only on the admin API. On the end-user API the path does not exist, and a
user gets
[`404`](assert:agent-registration.self-grant.admin-only "response.status where request.headers['x-remote-user'] == 'user@example.com'") Not Found
for a read, a write, and a deletion. On the admin API, a request without an administrator gets
[`401`](assert:agent-registration.self-grant.admin-only "response.status where !('x-remote-user' in request.headers)") Unauthorized.
Neither answer shows a self-grant or changes one, and the only audit record of the scenario is
the [`consent.agent_grant.created`](assert:agent-registration.self-grant.admin-only "facts.audit_event")
of the administrator's own write. `example:agent-registration.self-grant.admin-only`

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

Permission sets, third-party services, service accounts, capability groups, and capabilities take
the same `metadata` member under the same rules. For capability groups and capabilities, see
[Labels and annotations on a group and its capabilities](permission-sets.md#labels-and-annotations-on-a-group-and-its-capabilities). `example:agent-registration.metadata.permission-set`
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
- No test shows an agent that obtains a token with its self-grant and its service-account
  links. The broker stores both, and the decision
  `adrs/20261211-130600-agent-self-grants-and-service-account-links.md` leaves their use at
  request time to a later step. A token exchange still rejects an agent subject; see
  [Impersonation](impersonation.md).
- The page does not show that a user with the same principal text as an agent's UUID keeps
  separate grants and sessions. The scenarios for that rule are in
  `tests/e2e/principal_kind_isolation_test.go`.
- No scenario shows a self-grant write that is refused because the linked account has a Kind
  without a scope grammar, or two administrators who write a self-grant at the same moment.
  Unit and integration tests cover these cases.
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
`specs/20261211-122920-agent-grants-account-links/spec.md`,
`adrs/047-unique-agent-external-id-reconcile.md`,
`adrs/20261127-130441-object-labels-annotations.md`,
`adrs/20261127-190555-capability-model.md`, and
`adrs/20261211-130600-agent-self-grants-and-service-account-links.md`. The contract is
`api/admin/openapi.yaml`.
The scenarios are in `tests/e2e/agent_external_id_upsert_test.go`,
`tests/e2e/canonical_resource_ids_test.go`, `tests/e2e/refresh_consent_e2e_test.go`,
`tests/e2e/object_metadata_test.go`, `tests/e2e/agent_permission_requirements_test.go`,
`tests/e2e/agent_service_account_links_test.go`, `tests/e2e/agent_self_grant_test.go`, and
`tests/e2e/agent_self_grant_validation_test.go`. The decoder test is
`internal/adapters/http/handlers/admin/object_metadata_test.go`.

# Feature Specification: Per-agent service requirements sub-resource

**Feature Branch**: `speckit/issue-771`

**Created**: 2026-12-22

**Status**: Draft

**Input**: User description: "we need a targeted per-agent service_requirements CRUD sub-resource. see https://github.com/zalando-incubator/agentic-identity-broker/issues/771"

## Clarifications

### Session 2026-12-23

- Q: Must this feature offer a way to replace the whole requirement set of an agent in one step? → A: No. The existing full agent replacement covers the cases that cannot be done one service at a time. The API description and the administrator guide explain this.
- Q: Must a change to one requirement be rejected because a different, unchanged requirement of the same agent names a scope that no longer exists? → A: No. Service and scope checks apply only to the requirement being written. The permission-set rules (FR-013 and FR-014) still apply to the complete resulting set.

## User Scenarios & Testing *(mandatory)*

The actor in every story is an administrator, or automation that acts for one, on the Admin API. Each numbered scenario maps to one E2E test in `tests/e2e/`.

Today an administrator can change an agent's service requirements only by replacing the whole agent definition. To add one service, they must read the agent, edit the list, and send every other field back unchanged. A forgotten field is cleared, and a change that another administrator made in between is lost.

### User Story 1 - Add one service requirement (Priority: P1)

An administrator adds a service to an agent by naming only that service and how the agent uses it. They can list the agent's requirements and read a single one.

**Why this priority**: This is the most frequent change and the one that most often damages unrelated fields today.

**Independent Test**: Take one agent with `client_id` and one with `client_uris`, each with every other optional field set. Add one requirement to each, read it back, and compare the rest of each agent with its earlier state.

**Acceptance Scenarios**:

1. **Given** an agent with one service requirement and every other optional field set that its client mode permits (`client_id` or `client_uris`, not both), **When** an administrator adds a valid requirement for a second service, **Then** the response confirms the addition and shows both requirements, with the new one last, and no other agent field changes except the update time.
2. **Given** an agent with two service requirements, **When** an administrator lists them and reads each one, **Then** each requirement has the same content as in the full agent representation. An agent without requirements returns an empty list.
3. **Given** an agent that already has a requirement for a service, **When** an administrator adds a requirement for that service again, **Then** the request fails with a conflict and the stored requirement does not change, even if the content is identical.
4. **Given** an agent and a service that both have canonical IDs, **When** an administrator uses UUIDs, canonical IDs, or a mix of both to address them, **Then** every operation acts on the same requirement. Service references in responses are UUIDs by default and canonical IDs when the administrator requests canonical references.
5. **Given** an agent, **When** an administrator names an unknown agent, an unknown service in the address, or a known service for which the agent has no requirement, **Then** the request reports "not found" and the message says which of the three is missing.

---

### User Story 2 - Set one service requirement to a desired state (Priority: P1)

Automation declares what the requirement for one service must be. It does not need to know whether the requirement exists, and it can repeat the request safely.

**Why this priority**: Registry and deployment automation needs a repeatable operation. Without one it must read first and handle races.

**Independent Test**: Send the same desired requirement three times: when it is absent, when it differs, and when it is identical. Observe the outcome, the update time, and the audit records.

**Acceptance Scenarios**:

1. **Given** an agent without a requirement for a service that its permission sets cover, **When** automation sets that requirement, **Then** the response reports that the requirement was added.
2. **Given** an agent with an optional requirement for a service, **When** automation sets it to mandatory with a different scope list, **Then** the requirement is replaced completely, keeps its position in the list, and all other requirements stay unchanged.
3. **Given** a requirement that already equals the desired state, **When** automation sends the same request again, **Then** the request succeeds, the agent's update time does not change, and no audit record is written.
4. **Given** a request whose body also names a service, **When** that service is not the one in the address, **Then** the request is rejected and nothing changes. A body that names the same service by UUID or canonical ID is accepted.

---

### User Story 3 - Remove one service requirement (Priority: P1)

An administrator removes one service from an agent and sees what was removed and what remains.

**Why this priority**: Removal completes the lifecycle. It is also the change with the greatest effect on access, so its result must be explicit.

**Independent Test**: Remove one of two requirements, confirm the result, then remove the last one and inspect the agent.

**Acceptance Scenarios**:

1. **Given** an agent with two requirements, **When** an administrator removes one that no mandatory permission set needs, **Then** the response shows the removed requirement and the remaining set, and a later read of the removed requirement reports "not found".
2. **Given** a requirement that was already removed, **When** an administrator removes it again, **Then** the request reports "not found" and nothing changes.
3. **Given** an agent with exactly one requirement, **When** an administrator removes it, **Then** the removal succeeds, the resulting set is empty, and the agent has the same access behavior as an agent that never had service requirements: its permission sets alone limit access.

---

### User Story 4 - Keep concurrent changes (Priority: P1)

Several administrators or pipelines change different service requirements of one agent at the same time. No accepted change disappears.

**Why this priority**: Lost updates are the main defect that this feature removes.

**Independent Test**: Send many changes for different services of one agent in parallel and compare the final set with the accepted responses.

**Acceptance Scenarios**:

1. **Given** an agent whose permission sets cover several services, **When** requirements for different services are added in parallel, **Then** every accepted requirement is present in the final set.
2. **Given** an agent without a requirement for a service, **When** two administrators add one for that service at the same time, **Then** exactly one succeeds and the other receives a conflict.
3. **Given** a requirement change and a permission-set or capability change that together would leave the requirement uncovered, **When** both are sent at the same time, **Then** at most one of them is accepted, and the stored state satisfies all the rules in User Story 5.

---

### User Story 5 - Refuse changes that break the agent (Priority: P1)

The targeted operations apply the same rules as a full agent replacement, so they cannot create an agent that users can never authorize.

**Why this priority**: A second write path with weaker rules would bypass existing protection.

**Independent Test**: Send each kind of invalid change and confirm that it is refused, that the message identifies the cause, and that the agent is unchanged.

**Acceptance Scenarios**:

1. **Given** an agent, **When** an administrator adds a requirement for a service that does not exist, or with a scope that the service does not define, **Then** the request is rejected with a message that names the service or scope.
2. **Given** an agent, **When** an administrator sends a requirement with an unknown requirement type, an empty scope name, or both a scope list and "require all scopes", **Then** the request is rejected and nothing changes.
3. **Given** an agent whose permission sets do not cover a service, **When** an administrator adds or sets a requirement for that service, **Then** the request is rejected with a message that identifies the uncovered service.
4. **Given** an agent with a mandatory permission set whose only capability needs service A, and requirements for services A and B, **When** an administrator removes the requirement for A, **Then** the request is rejected with a message that identifies the permission set, and both requirements remain.
5. **Given** an agent without service requirements and with two mandatory permission sets that need different services, **When** an administrator adds a requirement for only one of the services, **Then** the request is rejected, because the other mandatory permission set could never be granted, and the agent still has no requirements. A full agent replacement that sets both requirements at once is accepted.
6. **Given** an agent with a requirement whose scope the service no longer defines, **When** an administrator adds, changes, or removes a valid requirement for a different service, **Then** the change is accepted and the outdated requirement stays as it is. Setting the outdated requirement again with the same scope is rejected, and setting it with a valid scope is accepted.

---

### User Story 6 - Trace changes and keep existing clients working (Priority: P2)

An auditor can see who changed a requirement and what it was before. Clients that use the full agent replacement see no difference.

**Why this priority**: The audit trail and compatibility are release conditions, but they add no new ability for the administrator.

**Independent Test**: Make one change of each kind and compare the audit records with the before and after states. Run the existing agent replacement tests without changes.

**Acceptance Scenarios**:

1. **Given** an agent, **When** an administrator adds, changes, and removes a requirement, **Then** each accepted change writes exactly one "agent updated" audit record with the complete requirement set before and after that change.
2. **Given** an agent, **When** a request is rejected, only reads, or changes nothing, **Then** no "agent updated" audit record is written, and no log record contains a rejected value from the request body.
3. **Given** an agent with requirements, **When** a client replaces the agent by ID or by External ID without the service requirements field, **Then** the requirements are cleared, as they are today.

### Edge Cases

- **First requirement**: An agent without requirements lets every service of its permission sets through. The first requirement turns this into a restriction: capabilities that need any other service become unavailable to users. Rejection follows User Story 5, Scenario 5.
- **Services that depend on each other**: If a mandatory permission set needs services A and B together, or two mandatory permission sets need A and B separately, an administrator cannot go from no requirements to both, or from both to none, one service at a time. Each intermediate state breaks a rule. The administrator uses the existing full agent replacement for this case.
- **Last requirement**: Removing the last requirement widens access, because the permission sets alone then limit it. The operation is allowed, as it is with a full replacement. The API description and the administrator guide must state this effect.
- **Older invalid requirements**: A service can drop a scope that an agent still requires, so an agent can hold an outdated requirement. It does not block changes to other requirements, so an administrator can repair several outdated requirements one at a time. A full agent replacement still checks every requirement.
- **Removal of an invalid requirement**: An administrator can remove a requirement whose own scopes are no longer valid, if the remaining set satisfies the rules.
- **Shared coverage**: A capability can need several services. Removing one of them can leave another requirement without a covering capability. The removal is then rejected.
- **Scope-less service**: A requirement for a service without scopes is valid with no scope list or an empty one. No list and an empty list are the same state.
- **Scope order**: The order of a scope list is stored as sent. A request that changes only the order is a change, as it is for External ID reconciliation.
- **Agent deleted during a change**: The change reports "not found" and does not recreate the agent.
- **Existing grants**: A requirement change does not modify stored grants or account links. The new requirements apply to later authorization decisions exactly as they do after a full agent replacement, and a user may need to consent again.
- **An agent's own grant**: A requirement change can alter which capabilities an agent's self-grant must or may contain. The self-grant can then stop matching the agent's definition, and the broker refuses its use until an administrator writes an updated self-grant or restores a compatible agent definition (`adrs/20261218-132438-agent-subject-token-exchange.md` on `main`). A full agent replacement has the same effect. The targeted change is still accepted, and the administrator guide must mention this effect.
- **Full replacement during a targeted change**: The two are applied one after the other. A full replacement still overwrites the whole set, so a client that sends an old copy of the agent can still undo a targeted change.

## Concrete Example Journeys *(mandatory)*

All names, IDs, and times are synthetic. The new paths and bodies are the proposed contract, to be defined in `api/admin/openapi.yaml` before implementation. This feature has no user interface and issues no tokens, so there are no wireframes or JWT examples.

### Shared cast and configuration

Administrator Morgan (`morgan@example.com`) and pipeline Registry Sync (`registry-sync@example.com`) reach the Admin API through the trusted admin proxy, which authorizes them. All times are 2026-12-22 UTC.

| Object | Canonical ID | UUID | Definition |
| --- | --- | --- | --- |
| Agent Triage bot | `triage-bot` | `550e8400-e29b-41d4-a716-446655440000` | Declares the three permission sets below |
| Service GitHub | `github-prod` | `880e8400-e29b-41d4-a716-446655440010` | Scopes `repo`, `read:org` |
| Service Jira | `jira-prod` | `880e8400-e29b-41d4-a716-446655440011` | Scopes `read:jira-work`, `write:jira-work` |
| Service PagerDuty | `pagerduty-prod` | `880e8400-e29b-41d4-a716-446655440012` | Scope `incidents.read` |
| Service Slack | `slack-prod` | `880e8400-e29b-41d4-a716-446655440013` | Scope `chat:write`; in none of the agent's permission sets |
| Permission set Code triage | `code-triage` | `770e8400-e29b-41d4-a716-446655440001` | Mandatory for the agent; its only capability needs GitHub `repo` |
| Permission set Ticket triage | `ticket-triage` | `770e8400-e29b-41d4-a716-446655440002` | Optional for the agent; its only capability needs both Jira scopes |
| Permission set Incident triage | `incident-triage` | `770e8400-e29b-41d4-a716-446655440003` | Optional for the agent; its only capability needs PagerDuty `incidents.read` |

At the start, Triage bot has one requirement: GitHub, mandatory, scopes `[repo]`. It was last updated at 08:00:00.

This feature adds no configuration. The relevant existing excerpt is:

```yaml
server:
  admin:
    public_url: "https://admin.broker.example.com"  # authority in the Host headers below
    authentication:
      preauth:
        principal_header_name: "X-Remote-User"      # set by the proxy; attributed in audit records
```

### Journey 1 — Morgan adds, changes, and removes Jira (User Stories 1, 2, 3, and 6; Scenarios 1.1, 1.2, 1.4, 1.5, 2.2, 2.3, 3.1, 6.1, 6.2)

**Step 1 — 09:00:00: Morgan checks the current requirements**

```http
GET /api/agents/triage-bot/service-requirements HTTP/1.1
Host: admin.broker.example.com
X-Remote-User: morgan@example.com

HTTP/1.1 200 OK
Content-Type: application/json
Vary: Prefer

{
  "service_requirements": [
    {
      "service_id": "880e8400-e29b-41d4-a716-446655440010",
      "service_name": "GitHub",
      "requirement_type": "mandatory",
      "required_scopes": ["repo"]
    }
  ]
}
```

**Step 2 — 09:01:00: Morgan adds Jira as an optional service**

```http
POST /api/agents/triage-bot/service-requirements HTTP/1.1
Host: admin.broker.example.com
X-Remote-User: morgan@example.com
Content-Type: application/json
Prefer: reference-id=canonical

{
  "service_id": "jira-prod",
  "requirement_type": "optional",
  "required_scopes": ["read:jira-work"]
}

HTTP/1.1 201 Created
Content-Type: application/json
Location: /api/agents/550e8400-e29b-41d4-a716-446655440000/service-requirements/880e8400-e29b-41d4-a716-446655440011
Preference-Applied: reference-id=canonical
Vary: Prefer

{
  "service_requirement": {
    "service_id": "jira-prod",
    "service_name": "Jira",
    "requirement_type": "optional",
    "required_scopes": ["read:jira-work"]
  },
  "service_requirements": [
    {
      "service_id": "github-prod",
      "service_name": "GitHub",
      "requirement_type": "mandatory",
      "required_scopes": ["repo"]
    },
    {
      "service_id": "jira-prod",
      "service_name": "Jira",
      "requirement_type": "optional",
      "required_scopes": ["read:jira-work"]
    }
  ]
}
```

The agent's update time is now 09:01:00. Its name, permission sets, redirect URIs, links, and metadata are unchanged. One audit record is written (excerpt):

```json
{
  "event": "agents.agent.updated",
  "agent_id": "550e8400-e29b-41d4-a716-446655440000",
  "previous_observed_service_requirements": [
    {"service_id": "880e8400-e29b-41d4-a716-446655440010", "requirement_type": "mandatory", "required_scopes": ["repo"]}
  ],
  "service_requirements": [
    {"service_id": "880e8400-e29b-41d4-a716-446655440010", "requirement_type": "mandatory", "required_scopes": ["repo"]},
    {"service_id": "880e8400-e29b-41d4-a716-446655440011", "requirement_type": "optional", "required_scopes": ["read:jira-work"]}
  ]
}
```

**Step 3 — 09:02:00: Morgan makes Jira mandatory and allows all its scopes**

```http
PUT /api/agents/triage-bot/service-requirements/jira-prod HTTP/1.1
Host: admin.broker.example.com
X-Remote-User: morgan@example.com
Content-Type: application/json

{
  "requirement_type": "mandatory",
  "require_all_scopes": true
}

HTTP/1.1 200 OK
Content-Type: application/json
Vary: Prefer

{
  "service_requirement": {
    "service_id": "880e8400-e29b-41d4-a716-446655440011",
    "service_name": "Jira",
    "requirement_type": "mandatory",
    "required_scopes": null,
    "require_all_scopes": true
  },
  "service_requirements": [
    {
      "service_id": "880e8400-e29b-41d4-a716-446655440010",
      "service_name": "GitHub",
      "requirement_type": "mandatory",
      "required_scopes": ["repo"]
    },
    {
      "service_id": "880e8400-e29b-41d4-a716-446655440011",
      "service_name": "Jira",
      "requirement_type": "mandatory",
      "required_scopes": null,
      "require_all_scopes": true
    }
  ]
}
```

The request replaces the whole requirement, so the earlier scope list is gone.

**Step 4 — 09:03:00: Morgan's client repeats step 3 after a network error.** The response is again `200 OK` with the same body. The agent's update time stays 09:02:00, and no audit record is written.

**Step 5 — 09:10:00: Morgan removes Jira**

```http
DELETE /api/agents/triage-bot/service-requirements/jira-prod HTTP/1.1
Host: admin.broker.example.com
X-Remote-User: morgan@example.com

HTTP/1.1 200 OK
Content-Type: application/json
Vary: Prefer

{
  "service_requirement": {
    "service_id": "880e8400-e29b-41d4-a716-446655440011",
    "service_name": "Jira",
    "requirement_type": "mandatory",
    "required_scopes": null,
    "require_all_scopes": true
  },
  "service_requirements": [
    {
      "service_id": "880e8400-e29b-41d4-a716-446655440010",
      "service_name": "GitHub",
      "requirement_type": "mandatory",
      "required_scopes": ["repo"]
    }
  ]
}
```

**Step 6 — 09:10:05: Morgan confirms the removal**

```http
GET /api/agents/triage-bot/service-requirements/jira-prod HTTP/1.1
Host: admin.broker.example.com
X-Remote-User: morgan@example.com

HTTP/1.1 404 Not Found
Content-Type: application/json

{
  "error": "service requirement not found",
  "message": "the agent has no requirement for this service"
}
```

**Observable result**: Triage bot has only its GitHub requirement again. Three audit records show the addition, the change, and the removal. Morgan never sent any other agent field.

### Journey 2 — Two writers change the agent at the same time (User Stories 1, 2, and 4; Scenarios 1.3, 2.1, 4.1, 4.2)

**Step 1 — 10:00:00: Morgan and Registry Sync write in parallel.** The agent again has only the GitHub requirement. Morgan adds Jira as in Journey 1, step 2. At the same moment Registry Sync declares PagerDuty:

```http
PUT /api/agents/550e8400-e29b-41d4-a716-446655440000/service-requirements/pagerduty-prod HTTP/1.1
Host: admin.broker.example.com
X-Remote-User: registry-sync@example.com
Content-Type: application/json

{
  "requirement_type": "optional",
  "required_scopes": ["incidents.read"]
}

HTTP/1.1 201 Created
Content-Type: application/json
Location: /api/agents/550e8400-e29b-41d4-a716-446655440000/service-requirements/880e8400-e29b-41d4-a716-446655440012
Vary: Prefer

{
  "service_requirement": {
    "service_id": "880e8400-e29b-41d4-a716-446655440012",
    "service_name": "PagerDuty",
    "requirement_type": "optional",
    "required_scopes": ["incidents.read"]
  },
  "service_requirements": [ ... ]
}
```

Morgan's request also returns `201 Created`. The abbreviated set shows the state right after each write, so it contains the other writer's requirement only if that write was first.

**Step 2 — 10:00:05: a second administrator, who has not seen Morgan's change, also adds Jira**

```http
POST /api/agents/triage-bot/service-requirements HTTP/1.1
Host: admin.broker.example.com
X-Remote-User: alex@example.com
Content-Type: application/json

{
  "service_id": "jira-prod",
  "requirement_type": "mandatory",
  "require_all_scopes": true
}

HTTP/1.1 409 Conflict
Content-Type: application/json

{
  "error": "conflict",
  "message": "the agent already has a requirement for this service"
}
```

This request comes after Morgan's (Scenario 1.3). If both arrive at the same moment, exactly one of them returns `201 Created` and the other one returns this conflict (Scenario 4.2).

**Observable result**: The agent has requirements for GitHub, Jira, and PagerDuty. Jira is still optional with `read:jira-work`, as Morgan defined it.

### Journey 3 — The broker refuses harmful changes (User Stories 3 and 5; Scenarios 3.3, 5.1, 5.3, 5.4)

This journey does not continue Journey 2. At its start, the agent has only the GitHub and Jira requirements.

**Step 1 — 11:00:00: Morgan adds Slack, which no permission set of the agent covers.**

```http
POST /api/agents/triage-bot/service-requirements HTTP/1.1
Host: admin.broker.example.com
X-Remote-User: morgan@example.com
Content-Type: application/json

{
  "service_id": "slack-prod",
  "requirement_type": "optional",
  "required_scopes": ["chat:write"]
}

HTTP/1.1 400 Bad Request
Content-Type: application/json

{
  "error": "validation failed",
  "message": "service_requirements reference services not covered by any permission set: [880e8400-e29b-41d4-a716-446655440013]"
}
```

**Step 2 — 11:01:00: Morgan sets Jira with a scope that Jira does not define**

```http
PUT /api/agents/triage-bot/service-requirements/jira-prod HTTP/1.1
Host: admin.broker.example.com
X-Remote-User: morgan@example.com
Content-Type: application/json

{
  "requirement_type": "optional",
  "required_scopes": ["admin:jira"]
}

HTTP/1.1 400 Bad Request
Content-Type: application/json

{
  "error": "validation failed",
  "message": "scope admin:jira not found in service Jira"
}
```

**Step 3 — 11:02:00: Morgan removes GitHub, which the mandatory Code triage set needs**

```http
DELETE /api/agents/triage-bot/service-requirements/github-prod HTTP/1.1
Host: admin.broker.example.com
X-Remote-User: morgan@example.com

HTTP/1.1 400 Bad Request
Content-Type: application/json

{
  "error": "validation failed",
  "message": "permission_sets[0]: mandatory permission set 770e8400-e29b-41d4-a716-446655440001 has no capability whose services are all among the service requirements, so consent could never grant it"
}
```

After these three requests, the agent still has its GitHub and Jira requirements, its update time is unchanged, and there is no audit record.

**Step 4 — 11:05:00: Morgan removes Jira first, and then GitHub.** Both requests return `200 OK`. The second one returns an empty set:

```http
DELETE /api/agents/triage-bot/service-requirements/github-prod HTTP/1.1
Host: admin.broker.example.com
X-Remote-User: morgan@example.com

HTTP/1.1 200 OK
Content-Type: application/json
Vary: Prefer

{
  "service_requirement": {
    "service_id": "880e8400-e29b-41d4-a716-446655440010",
    "service_name": "GitHub",
    "requirement_type": "mandatory",
    "required_scopes": ["repo"]
  },
  "service_requirements": []
}
```

**Observable result**: The agent no longer has service requirements. Users can now grant every capability of its three permission sets, including those for Jira and PagerDuty. This is the existing behavior of an agent without requirements.

### Journey 4 — Work with states that one targeted change cannot reach or must not block (User Story 5; Scenarios 5.5, 5.6)

**Step 1 — 12:00:00: Morgan starts to restrict a new agent.** Agent On-call bot (`oncall-bot`, `550e8400-e29b-41d4-a716-446655440001`) has no service requirements. It declares two mandatory permission sets: Code triage, which needs GitHub, and Incident triage, which needs PagerDuty.

```http
POST /api/agents/oncall-bot/service-requirements HTTP/1.1
Host: admin.broker.example.com
X-Remote-User: morgan@example.com
Content-Type: application/json

{
  "service_id": "github-prod",
  "requirement_type": "mandatory",
  "required_scopes": ["repo"]
}

HTTP/1.1 400 Bad Request
Content-Type: application/json

{
  "error": "validation failed",
  "message": "permission_sets[1]: mandatory permission set 770e8400-e29b-41d4-a716-446655440003 has no capability whose services are all among the service requirements, so consent could never grant it"
}
```

**Step 2 — 12:02:00: Morgan sets both requirements with the existing full agent replacement**

```http
PUT /api/agents/oncall-bot HTTP/1.1
Host: admin.broker.example.com
X-Remote-User: morgan@example.com
Content-Type: application/json

{
  "display_name": "On-call bot",
  "description": "Supports the on-call engineer",
  "permission_sets": [
    {"permission_set_id": "code-triage", "requirement_type": "mandatory"},
    {"permission_set_id": "incident-triage", "requirement_type": "mandatory"}
  ],
  "service_requirements": [
    {"service_id": "github-prod", "requirement_type": "mandatory", "required_scopes": ["repo"]},
    {"service_id": "pagerduty-prod", "requirement_type": "mandatory", "required_scopes": ["incidents.read"]}
  ]
}

HTTP/1.1 200 OK
Content-Type: application/json

{
  "id": "550e8400-e29b-41d4-a716-446655440001",
  ...
}
```

**Step 3 — 13:00:00: GitHub's scope definition changes.** Another administrator replaces the scope `repo` of the GitHub service, and the capability that uses it, with `contents:read`. The GitHub requirement of On-call bot still names `repo` and is now outdated.

**Step 4 — 13:05:00: Morgan makes PagerDuty optional.** The outdated GitHub requirement does not block this change.

```http
PUT /api/agents/oncall-bot/service-requirements/pagerduty-prod HTTP/1.1
Host: admin.broker.example.com
X-Remote-User: morgan@example.com
Content-Type: application/json

{
  "requirement_type": "optional",
  "required_scopes": ["incidents.read"]
}

HTTP/1.1 200 OK
Content-Type: application/json
Vary: Prefer

{
  "service_requirement": {
    "service_id": "880e8400-e29b-41d4-a716-446655440012",
    "service_name": "PagerDuty",
    "requirement_type": "optional",
    "required_scopes": ["incidents.read"]
  },
  "service_requirements": [
    {
      "service_id": "880e8400-e29b-41d4-a716-446655440010",
      "service_name": "GitHub",
      "requirement_type": "mandatory",
      "required_scopes": ["repo"]
    },
    {
      "service_id": "880e8400-e29b-41d4-a716-446655440012",
      "service_name": "PagerDuty",
      "requirement_type": "optional",
      "required_scopes": ["incidents.read"]
    }
  ]
}
```

**Step 5 — 13:06:00: Morgan repairs the GitHub requirement.** A request that sets `repo` again returns `400 Bad Request` with `scope repo not found in service GitHub`. The same request with `contents:read` returns `200 OK`.

**Observable result**: On-call bot has a mandatory GitHub requirement with `contents:read` and an optional PagerDuty requirement. Only the first setup needed the full agent definition.

## Requirements *(mandatory)*

### Functional Requirements

**Operations**

- **FR-001**: Administrators MUST be able to list all service requirements of one agent, and to read the requirement for one service, without reading the rest of the agent definition.
- **FR-002**: Administrators MUST be able to add one requirement. If the agent already has a requirement for that service, the request MUST fail with a conflict and change nothing.
- **FR-003**: Administrators MUST be able to set the requirement for one service to a desired state. The operation MUST add an absent requirement, completely replace a different one, and leave an identical one as it is. The response MUST distinguish an addition from the other two outcomes.
- **FR-004**: Administrators MUST be able to remove the requirement for one service. A requirement that does not exist MUST be reported as "not found".
- **FR-005**: Every successful add, set, and remove MUST return the affected requirement and the complete resulting set.
- **FR-006**: A targeted change MUST NOT change any other part of the agent, except its update time. Other requirements MUST keep their content and order. A new requirement goes last, and a replaced one keeps its position.
- **FR-007**: A set operation that changes nothing MUST NOT store anything, change the update time, or write an audit record. Two requirements are identical when their service, requirement type, "require all scopes" value, and ordered scope list are equal. An absent scope list equals an empty one.

**Addressing and representation**

- **FR-008**: Every operation MUST accept a UUID or a canonical ID for the agent and for the service.
- **FR-009**: Every successful response MUST honor the existing canonical-reference preference and use UUIDs without it. The content of a requirement MUST match its content in the full agent representation.
- **FR-010**: When a set request also names a service in its body, that service MUST be the one in the address. Otherwise the request MUST be rejected.
- **FR-011**: An unknown agent or an unknown service in the address MUST be reported as "not found". An unknown agent is reported first, even if the service is also unknown. An unknown service in the body of an add request MUST be reported as a validation failure.

**Rules**

- **FR-012**: Adding or setting a requirement MUST apply to that requirement the rules that a full agent replacement applies to each service requirement: the service exists, each required scope is defined by the service, the requirement type is valid, no scope name is empty, and a scope list is not combined with "require all scopes". A scope in another, unchanged requirement that its service no longer defines MUST NOT cause a rejection.
- **FR-013**: A change MUST be rejected if a requirement in the resulting set is for a service that no effective, grantable capability of the agent's permission sets needs.
- **FR-014**: A change MUST be rejected if the resulting set is not empty and leaves a mandatory permission set without a grantable capability. This rule and FR-013 apply to add, set, and remove, and always to the complete resulting set.
- **FR-015**: Removing the last requirement MUST be allowed. The agent MUST then behave as an agent without service requirements.
- **FR-016**: A rejected change MUST leave the agent unchanged. Its message MUST identify the service, scope, or permission set that caused it, and MUST NOT contain internal operation names.

**Concurrency**

- **FR-017**: Concurrent targeted changes to one agent MUST be applied one after the other, each to the result of the previous one. No accepted change may be lost.
- **FR-018**: Targeted changes MUST be coordinated with full agent replacement and with permission-set and capability changes, so that no combination of concurrent requests stores a state that violates FR-013 or FR-014.

**Audit and compatibility**

- **FR-019**: Each accepted change MUST write exactly one existing `agents.agent.updated` audit record with its existing fields. The requirement sets before and after MUST describe exactly that change, without the effect of any concurrent change.
- **FR-020**: Reads, rejected changes, and changes that store nothing MUST NOT write that record. The log records that the new operations write about rejected changes MUST NOT contain any value from the request, and no log record may contain a rejected value from the request body. The existing request log is unchanged. It contains the request path, and with it the references in the address.
- **FR-021**: The behavior of full agent replacement, by ID and by External ID, MUST NOT change. This includes clearing the requirements when the field is absent or null.

### Domain Model *(if applicable - document before API or database design)*

No new domain concept is introduced. The Service Requirement stays a value object inside the Agent aggregate. The service identifies it within one agent.

```mermaid
erDiagram
    Agent ||--o{ ServiceRequirement : "declares, at most one per service"
    Agent }o--o{ PermissionSet : "declares as mandatory or optional"
    PermissionSet }o--o{ Capability : "includes"
    Capability }o--o{ Service : "needs scopes on"
    ServiceRequirement }o--|| Service : "names"
    ServiceRequirement {
        uuid service_id
        string requirement_type
        string required_scopes
        boolean require_all_scopes
    }
```

```mermaid
flowchart TD
    A["Targeted change for one service"] --> B{"Agent found?"}
    B -- No --> N["Not found"]
    B -- "Yes, set or remove" --> P{"Service in path found?"}
    P -- No --> N
    P -- Yes --> C["Take the agent's current set, one change at a time"]
    B -- "Yes, add" --> S{"Service in body found?"}
    S -- No --> H["Rejected, agent unchanged"]
    S -- Yes --> C
    C --> D{"Allowed for current state?"}
    D -- "Add, already present" --> E["Conflict"]
    D -- "Remove, not present" --> N
    D -- "Remove, present" --> G
    D -- "Add or set" --> V{"Written requirement valid?"}
    V -- No --> H
    V -- "Set, identical" --> F["Success, nothing stored"]
    V -- Yes --> G{"Resulting set covered and grantable?"}
    G -- No --> H
    G -- Yes --> I["Store the set and write one audit record"]
```

**Entities**: Agent (existing aggregate root). It owns the ordered set of its service requirements and keeps the rules in FR-012 to FR-015.

**Value Objects**: Service Requirement (existing), with a service, a requirement type, and either a scope list or "require all scopes".

**Domain Events**: None new. Accepted changes use the existing `agents.agent.updated` audit record.

### API Requirements *(if applicable - design before database)*

- **API-001**: The Admin API MUST offer these operations, documented in `api/admin/openapi.yaml` before implementation. The End-User API does not change.

  | Method and path | Purpose | Results |
  | --- | --- | --- |
  | `GET /api/agents/{agent-id}/service-requirements` | List | `200`, `400`, `404` |
  | `POST /api/agents/{agent-id}/service-requirements` | Add one | `201`, `400`, `404`, `409` |
  | `GET /api/agents/{agent-id}/service-requirements/{service-id}` | Read one | `200`, `400`, `404` |
  | `PUT /api/agents/{agent-id}/service-requirements/{service-id}` | Set one | `201` added, `200` replaced or unchanged, `400`, `404` |
  | `DELETE /api/agents/{agent-id}/service-requirements/{service-id}` | Remove one | `200`, `400`, `404` |

- **API-002**: The operations MUST use the existing Admin API error envelope, authentication, and server-error and timeout responses.
- **API-003**: The list response MUST carry `service_requirements`. Responses to `POST`, `PUT`, and `DELETE` MUST carry `service_requirement` and `service_requirements`. A `201` response MUST carry a `Location` with UUIDs. The add request MUST have the members of the existing `ServiceRequirementRequest` schema. Requests MUST accept `null` as an empty scope list, and the schemas of the new operations MUST permit every value that the operations accept or return, including canonical IDs. Existing schemas do not change.
- **API-004**: The change MUST be additive and ship in a minor version of the Admin API. No operation for renaming is offered, because another service is another requirement.
- **API-005**: The API description and the administrator guide MUST explain the effect of the first requirement and of removing the last one, and that the full agent replacement is the way to make changes that cannot be done one service at a time.
- **API-006**: The maintainer MUST approve the contract before implementation begins (Constitution Principle X).

### Database Requirements *(if applicable)*

- **DB-001**: Service requirements MUST stay in their current storage with the agent. This feature MUST NOT need a schema migration.
- **DB-002**: Reading the current set, checking the rules, and storing the result MUST be one atomic unit with exclusive access to the agent's record.
- **DB-003**: Integration tests against PostgreSQL MUST cover concurrent targeted changes to one agent, and targeted changes concurrent with a full agent replacement, an agent deletion, and a permission-set change.

### Security Requirements *(mandatory for security-critical features)*

- **SR-001**: Only the existing administrator access boundary may reach these operations.
- **SR-002**: If a rule cannot be checked, for example because a permission set or capability cannot be loaded, the change MUST fail and store nothing.
- **SR-003**: The operations MUST NOT decrypt, return, or log service credentials.
- **SR-004**: Accepted changes MUST be attributable to the administrator, as full agent replacements are. Log and telemetry output MUST follow the binding coding standards.

### Key Entities *(include if feature involves data)*

- **Agent**: The registered AI agent. It declares permission sets and, optionally, service requirements.
- **Service Requirement**: States that the agent needs, or can use, one third-party service, and limits the scopes it can receive there. There is at most one per agent and service.
- **Service**: The third-party OAuth2 service that a requirement names. It defines the valid scopes.
- **Permission Set and Capability**: Determine which services an agent can use at all, and therefore which requirements are valid.

## Success Criteria *(mandatory)*

### Measurable Outcomes

- **SC-001**: An administrator can add, change, or remove one service requirement with one request that contains only that requirement.
- **SC-002**: In a test with 50 parallel targeted changes to different services of one agent, 100% of the accepted changes are present in the final state.
- **SC-003**: In every lifecycle test, all agent fields other than the service requirements and the update time are identical before and after a targeted change.
- **SC-004**: For an agent whose other requirements are valid, every change that a full agent replacement rejects is also rejected as a targeted change, and leaves the agent unchanged.
- **SC-005**: Repeating an identical set request 10 times produces one stored change at most and one audit record at most.
- **SC-006**: Every accepted change can be reconstructed from its audit record alone: who made it, and the complete requirement set before and after.
- **SC-007**: All existing acceptance tests for agent creation, replacement, and reconciliation pass without modification.

## Assumptions

- Issue [zalando-incubator/agentic-identity-broker#771](https://github.com/zalando-incubator/agentic-identity-broker/issues/771) is the source of scope. Its endpoint list, status codes, and storage decision are taken as given.
- The issue describes the grantability rule only for removing and changing a requirement. This specification also applies it to adding one, because a full agent replacement does so.
- Targeted changes and full agent replacements share one set of rules. The only difference is that a targeted change does not check the scopes of unchanged requirements again. [zalando-incubator/agentic-identity-broker#691](https://github.com/zalando-incubator/agentic-identity-broker/issues/691), which would reject an empty scope list for a service that has scopes, is open and stays separate. Until it is resolved, both paths accept this input. Afterwards, both reject it.
- Clean messages (FR-016) and logs without request values (FR-020) apply to the new operations from the start. Correcting the existing agent operations stays with [zalando-incubator/agentic-identity-broker#704](https://github.com/zalando-incubator/agentic-identity-broker/issues/704) and [zalando-incubator/agentic-identity-broker#430](https://github.com/zalando-incubator/agentic-identity-broker/issues/430).
- The existing coordination of agent, permission-set, and capability changes is used as it is. Its known gap when a database session ends early belongs to [zalando-incubator/agentic-identity-broker#688](https://github.com/zalando-incubator/agentic-identity-broker/issues/688).
- Out of scope: an operation that replaces the whole requirement set, a separate table for service requirements, version-based conditional requests on agents, different treatment of absent fields in full agent replacement, equivalent sub-resources for other agent fields, and any user interface.

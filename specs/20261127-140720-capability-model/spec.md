# Feature Specification: Capability Model for Permission Sets

**Feature Branch**: `speckit/issue-579`

**Created**: 2026-11-27

**Status**: Draft

**Input**: [Issue #579 — Capability model for permission sets, with capability-based policy input](https://github.com/zalando-incubator/agentic-identity-broker/issues/579), part 1 of 2 of [issue #285](https://github.com/zalando-incubator/agentic-identity-broker/issues/285). Feature 2, [Read-Only Mode and Capability-Level Consent](https://github.com/zalando-incubator/agentic-identity-broker/blob/speckit/issue-580/specs/20261127-103502-consent-capability-narrowing/spec.md), builds on this model.

Operators define **capabilities** in **capability groups**. Each capability has a canonical ID, a read-only flag, and the service scopes it needs.
Permission sets include capabilities instead of carrying service scopes directly, and an agent's permission-set entry can tighten the set's capability entries.
Grants store the granted capabilities. At token exchange, the broker derives each service's scopes from them, and ExtProc policy receives them as `{id, canonical_id}` references, so operator Rego can map MCP tools to capabilities.
Users see no change in this feature. The consent screen and the end-user grant request keep their current shape, and every existing permission set, agent, grant and policy behaves as before the upgrade.

**Amendment 2026-12-11** ([issue #730](https://github.com/zalando-incubator/agentic-identity-broker/issues/730)): User Story 4 adds Object Metadata (labels and annotations) to capability groups and capabilities, under ADR `20261211-142229-capability-object-metadata`. It is Admin-only and has no runtime effect.

## Clarifications

### Session 2026-11-27

- Q: How should the migration record old grants in which the user left out an optional service, so that no grant gains access it didn't have before? → A: Split each legacy permission set into one capability per service scope entry. Each capability keeps that entry's `requirement_type`, and a left-out service becomes a capability that the grant does not hold.
- Q: Should the list of granted capability IDs reach ExtProc policy through the token-exchange response, through the ADR `048-authzen-delegation-pip` delegation permit, or through both? → A: Only through the ADR `048-authzen-delegation-pip` delegation permit. Capability-based policy requires `grant_context.enabled: true`, and disabled mode and the token-exchange response stay unchanged.
- Q: How should the Admin API version and compatibility handle permission sets switching from `service_scopes` to `capabilities[]`? → A: Bump the Admin API to `4.0.0` on the existing routes and replace `service_scopes` cleanly. Requests set capabilities through `capabilities[]`, which is required. Revised in review: responses keep `service_scopes` as a deprecated, read-only field derived from the capabilities, so clients that read a set's services from it keep working, and writes ignore it.
- Q: On its branch, #580 has resolved its open question as "Full is stored as intent", which adds a per-set Full-intent marker to this feature's grant entry. Should this feature add that marker, or should #580 add it? → A: #580 adds it, with its own migration and reader changes. In this feature, every granted permission set entry holds explicit capability IDs only.

### Session 2026-11-28 (document review)

- Q: Should a capability's display field be `label`, or `name` as for capability groups and permission sets? → A: `name`, everywhere (API, domain, schema).
- Q: Should `granted_capabilities` be a list of canonical ID strings, or follow the `{id, canonical_id}` reference shape that `permission_sets` entries already use? → A: The reference shape. Each entry is `{id, canonical_id}`, both always present, sorted by `canonical_id`.
- Q: When a set holds a mandatory and an optional capability on the same service, how does today's service-level consent behave? → A: It keeps today's service-level semantics. The service is required on today's screen, and approving it grants every listed capability whose services are all included. Optional capabilities on a required service ride along, as optional scopes in a mandatory service do today. Rejecting such grants, granting only the mandatory capabilities, and limiting sets to one capability per service were rejected (research R5).

### Session 2026-12-11 (issue #730, capability metadata)

- Q: When a group `PUT` keeps a capability by `id` but omits that capability's `metadata`, is the stored metadata kept or cleared? → A: Cleared. A group `PUT` replaces every field of the group and its capabilities, so `metadata` follows the Permission Set row of the Object Metadata write matrix: omitted means empty, for the group and for each capability. Keeping it, as Service `PUT` does, was rejected because a client could then not tell the replacement semantics from the request alone (ADR `20261211-142229-capability-object-metadata`, Alternatives).
- Q: How large may a capability-group request body be once every capability can carry up to 65,536 bytes of annotations? → A: 512 KiB, the cap that capability-group writes already share with Agent writes and that Service Account writes use. The annotation limit stays per object. A group whose combined metadata does not fit must be split.
- Q: How does an operator tell which capability's metadata failed? → A: The fixed metadata message gets the prefix `capabilities[<index>]: `. The index is the only added text, so no message repeats a submitted key or value. The group's metadata is checked first, then each capability in order.
- Q: Do permission-set capability entries, canonical references or the End-User API carry capability metadata? → A: No. Capability metadata appears only in capability-group responses.
- Q: Which behaviour should capability metadata share with the metadata of Agents, Services, Permission Sets and Service Accounts? → A: All of it, unless the nesting of capabilities forces a difference: the `ObjectMetadata` schema and fixed messages, the Permission Set write semantics for a full-replacement `PUT`, the 512 KiB body limit of Agent and Service Account writes, a `with_metadata` request example, and the cross-resource validation and leak scenarios. The only additions are the `capabilities[<index>]: ` prefix that every other capability validation message already carries, and metadata on each capability.

## User Scenarios & Testing *(mandatory)*

Each numbered acceptance scenario requires one corresponding E2E scenario under `tests/e2e/` (Constitution XIII).
Policy-input scenarios run in the ExtProc E2E suite against the embedded OPA engine. Migration scenarios also require PostgreSQL integration tests. The down migration is an operator step outside any user journey, so DB-005 states it as a requirement that PostgreSQL integration tests verify.

### User Story 1 - Operators Define Capabilities and Compose Permission Sets (Priority: P1)

An operator creates capability groups and their capabilities through the Admin API.
The operator then composes permission sets from capability entries, and can tighten individual entries per agent.

**Why this priority**: Every later narrowing, whether by policy or on the consent screen, needs capabilities that operators have defined.

**Independent Test**: Use the Admin API to create a group with capabilities, a set that includes them, and an agent entry that tightens one capability. Verify validation and deletion protection.

**Acceptance Scenarios**:

1. **US1.1 — Create a group with capabilities**: **Given** an authorized operator, **When** the operator creates group `google-calendar` with *View events* (`read_only: true`) and *Create and edit events*, each with at least one service scope, **Then** Admin reads and listings return both capabilities, their canonical IDs, flags and service scopes.
2. **US1.2 — Capability validation**: **Given** a capability request without a canonical ID, with a canonical ID that another capability uses, with a UUID-shaped or non-URL-safe canonical ID, or without service scopes, or a group `PUT` that renames an existing capability or adds or removes one of its services, **When** it is submitted, **Then** it is rejected with `400`. Nothing is stored or changed (FR-022).
3. **US1.3 — Compose a set**: **Given** existing capabilities, **When** the operator creates a permission set with capability entries `{capability_id, requirement_type}`, **Then** the set is stored. The response carries the deprecated, read-only `service_scopes` derived from the capabilities, and a request that sends `service_scopes` back alongside `capabilities` is stored with `service_scopes` ignored. An empty entry list, a duplicate entry, or a pre-`4.0.0` request without `capabilities` is rejected with `400`. The broker accepts any number of entries.
4. **US1.4 — Agent entries tighten, never relax**: **Given** a set that marks a capability mandatory, **When** an operator saves an agent entry that marks the same capability optional, **Then** the request is rejected with `400`. Restating mandatory, tightening optional to mandatory, and listing a subset of the set's entries are accepted. An entry that lists a capability the set does not include is rejected.
5. **US1.5 — Referenced entities cannot be deleted**: **Given** a capability that a permission set or an active grant references, **When** the operator deletes it or its group, **Then** the broker responds `409` and nothing changes. The same applies to permission sets today. An expired grant does not block the deletion.
6. **US1.6 — Set updates cannot invalidate agent entries**: **Given** an agent entry that lists *Create and edit events* as optional, **When** the operator updates the set so that it drops that capability, marks it mandatory, or drops the only capability that covers a service the agent requires, **Then** the broker responds `409` and nothing changes. **When** the operator drops a capability that only grants reference, **Then** the update succeeds, and those grants fail closed at exchange (US3.4).
7. **US1.7 — A newly mandatory capability needs consent again**: **Given** an agent entry without a capability list for a set with the optional capabilities *View events* (Google) and *Post to channel* (Slack), and Alice's grant that includes only Google, **When** the operator updates the set to make *Post to channel* mandatory, **Then** the update succeeds (FR-021). Alice's next authorization request redirects to the consent page, where Slack is required, instead of issuing a code (FR-023). Token exchange keeps using the capabilities her grant holds.

### User Story 2 - Existing Permission Sets and Grants Keep Working After Upgrade (Priority: P1)

An operator upgrades a broker that has existing permission sets, agents and grants.
No user loses access they granted, and no user gains access they did not grant.

**Why this priority**: The data model changes shape, and the migration must preserve existing delegations, which carry security weight.

**Independent Test**: Seed a pre-upgrade database with a set that spans a mandatory and an optional service, and grants with and without the optional service. Apply the migrations, then exchange tokens for both grants.

**Acceptance Scenarios**:

1. **US2.1 — Sets become capabilities**: **Given** a permission set with service scopes before the upgrade, **When** the migration runs, **Then** the set includes one capability per former service scope entry, each carrying that entry's scopes and `requirement_type`, in a capability group named after the set. The agents that reference the set remain valid without changes.
2. **US2.2 — Grants are not broadened**: **Given** a pre-upgrade grant that omitted an optional service of a set, **When** the migration runs and the agent exchanges a token, **Then** the grant holds only the capabilities generated for its included services, and the capability generated for the omitted service is not granted (FR-018). The effective scopes and the `granted_permission_sets` policy input are identical to those before the upgrade.
3. **US2.3 — Consent is unchanged for users**: **Given** an upgraded broker, **When** Alice consents to an agent through today's consent screen and grant request, **Then** the request and response shapes are unchanged. The broker stores the capabilities that match her included services (FR-010), and token exchange yields the same scopes as before the upgrade.
4. **US2.4 — A required service carries its optional capabilities**: **Given** an agent entry that marks *View events* mandatory and *Create and edit events* optional, both needing Google, **When** Alice opens today's consent screen and approves, **Then** Google is shown as required, and the grant holds both capabilities.
5. **US2.5 — An included service must yield a capability**: **Given** an optional permission set whose only capability, the optional *Post to channel*, needs both Google and Slack, **When** Alice's grant request includes Slack but not Google for that set, **Then** the request is rejected with `400` and no grant is stored. **When** the request includes both services, **Then** the grant holds *Post to channel* (FR-010).

### User Story 3 - Policy Receives the Granted Capabilities (Priority: P1)

The operator maps each MCP tool to one capability canonical ID in Rego.
In grant-context mode (`grant_context.enabled: true`, ADR `048-authzen-delegation-pip`), ExtProc gives policy the grant's capabilities as a flat list of `{id, canonical_id}` references, the shape that `permission_sets` entries already use, next to today's inputs.

**Why this priority**: Operators can write and test capability-based policy before users can narrow, and Feature 2 then only changes which capabilities a grant holds.

**Independent Test**: Use the ExtProc E2E suite with grant-context mode enabled and the sample policy under `examples/`. Exchange a token for a migrated grant and send `tools/call` requests. Repeat with grant-context mode disabled to confirm the policy input carries no capability list.

**Acceptance Scenarios**:

1. **US3.1 — Capabilities reach policy**: **Given** a grant that holds the capabilities `google-calendar-view` and `google-calendar-edit`, and the sample policy, **When** the agent calls `calendar_create_event`, **Then** OPA receives `input.context.granted_capabilities` with one `{id, canonical_id}` reference for each. The call is forwarded to the MCP target server.
2. **US3.2 — Unmapped capability denies the tool**: **Given** the same grant, **When** the agent calls `drive_share_file`, which the sample policy maps to `google-drive-share`, **Then** ExtProc denies the call before it reaches the MCP target server.
3. **US3.3 — Union across sets**: **Given** a grant in which two granted sets both include `google-drive-view`, **When** policy input is built, **Then** `google-drive-view` appears exactly once in the list, which is sorted by `canonical_id`. The input does not identify which set granted it.
4. **US3.4 — Stale capability fails closed**: **Given** a stored grant that references a capability its set no longer includes, **When** token exchange or permit resolution runs for that grant, **Then** it fails closed. The response matches the existing handling for a missing permission set, and the caller receives the consent-page error URI.
5. **US3.5 — Existing policies keep working**: **Given** a deployed policy that reads only today's `granted_permission_sets` input, **When** the feature ships, **Then** that policy produces the same decisions for an upgraded grant as before the upgrade, in both grant-context modes.
6. **US3.6 — Disabled mode carries no capabilities**: **Given** grant-context mode is disabled, **When** the agent calls a tool, **Then** the policy input has no `granted_capabilities` member, and the token-exchange response is unchanged. The sample policy therefore denies every capability-mapped tool.

### User Story 4 - Operators Label and Annotate Capability Groups and Capabilities (Priority: P3)

The operator syncs the capability catalogue from a GitOps repository. They label each group by domain and each capability by owner or risk, and annotate both with the source file, without encoding that in names or descriptions.

**Why this priority**: It is catalogue hygiene with no runtime effect. Users, policies and grants behave the same with or without it.

**Independent Test**: Create a capability group with metadata on the group and one capability through the Admin API, read and replace it, send invalid metadata, and check that permission-set and consent responses never carry it.

**Acceptance Scenarios**:

1. **US4.1 — Metadata is stored, returned and fully replaced**: **Given** a capability group request with labels and annotations on the group and on *View events*, and none on *Create and edit events*, **When** the operator creates it, **Then** the response, the read by UUID and by canonical ID, and the list return the same metadata, with keys in ascending order and empty metadata omitted. **When** the operator then sends the group back with `PUT`, omitting the group's `metadata` and adding labels to *Create and edit events*, **Then** the group's metadata is empty, *View events* keeps the metadata it was sent with, and *Create and edit events* has exactly the new labels. **When** a later `PUT` omits *View events*' `metadata`, **Then** its metadata is empty and its `id` is unchanged.
2. **US4.2 — Invalid metadata is rejected and changes nothing**: **Given** a stored group, **When** the operator sends a reserved group label key, 65 labels on the second capability, or more than 65,536 bytes of annotations on the first capability of a new group, **Then** the broker responds `400 validation failed` with the fixed messages `metadata.labels contains a reserved key`, `capabilities[1]: metadata.labels contains more than 64 entries` and `capabilities[0]: metadata.annotations exceeds 65536 bytes`, and no group changes.
3. **US4.3 — Metadata has no runtime surface**: **Given** a capability whose labels and annotations hold sentinel values, a permission set that includes it, and an agent that declares the set, **When** the operator reads the permission set and the user reads the agent's consent details, **Then** neither response contains any sentinel key or value.
4. **US4.4 — Metadata stays out of audit records and telemetry**: **Given** a capability group with sentinel metadata on the group and on a capability, **When** the operator creates, replaces and deletes it, **Then** each write emits its existing audit record, and no log record, span or metric contains a sentinel key or value, as for the other resources with metadata.

### Edge Cases

- **A set marks a capability optional and the agent entry makes it mandatory**: The capability is mandatory for this agent (FR-006). Today's consent screen shows it through the service it needs, which is then mandatory for the agent.
- **An agent entry without `capabilities[]`**: It means every capability in the set, with the set's requirement types. Today's agents stay valid (FR-007).
- **A capability needs two services**: Under FR-010, today's included-service request grants it only when both services are included. A request that includes only one of them is rejected with `400` when no other effective capability needs that service (US2.5).
- **An operator narrows an agent entry after a grant**: The grant still holds a capability the agent no longer declares. Exchange and permit resolution fail closed with the undeclared-permission-set response (FR-012) until the user consents again.
- **A capability becomes mandatory after a grant**: The grant stays usable for token exchange, but the next authorization or local impersonation asks the user to consent again, and the consent page requires the capability's services (FR-023, US1.7).
- **Concurrent operator and consent writes**: Two permission-set updates, an agent write and a set update, or a grant write and a capability removal can no longer both pass checks that only one may pass. One waits for the other and checks the committed result (FR-024).
- **A capability is deleted while a grant references it**: The broker blocks the deletion with `409` while the grant is active (US1.5). An expired grant does not block it. Such a grant cannot be exchanged, and a later consent replaces its entries. Readers treat its unresolvable capability like an expired grant's deleted permission set today. If a set stops including a capability that a grant references, exchange fails closed (US3.4).
- **A policy maps a tool to a canonical ID that no capability uses**: The tool is denied for every grant. This is operator policy, not a broker error.
- **Disabled versus enabled grant-context mode** (ADR `048-authzen-delegation-pip`): Only enabled mode carries `granted_capabilities` (FR-016). In disabled mode the member is absent, so a capability-based policy denies its mapped tools (US3.6).
- **A legacy grant includes a service its set no longer defines**: The migration aborts and changes nothing (FR-018). The operator finds and revokes such grants before upgrading.
- **Two legacy sets migrated under the same name**: Each gets its own group. Generated canonical IDs stay unique (FR-019).
- **A client sends a group back without capability metadata**: Every omitted `metadata` member clears what is stored (FR-026). A client that reads a group and sends the response back unchanged keeps every value.
- **A group with many heavily annotated capabilities**: Each object stays within 65,536 bytes of annotations, but the request body is capped at 512 KiB, as for the other metadata writes (FR-027). The operator splits the group.
- **Migrated groups and capabilities**: Groups and capabilities that migrations `055`–`057` created, and every group stored before migration `058`, read as having empty metadata.

## Concrete Example Journeys *(mandatory)*

All IDs, tokens and accounts are synthetic. All times are 2026-11-27 UTC. Scope names abbreviate `https://www.googleapis.com/auth/<name>`.

### Journey 1 — An operator models Google Calendar as capabilities (User Story 1, Scenarios US1.1, US1.3, US1.4; User Story 3, Scenarios US3.1–US3.2)

**Cast**: Operator with Admin API access at `broker-admin.example.com`. Service *Google* `880e8400-e29b-41d4-a716-446655440010`. Agent *Workspace Assistant* `550e8400-e29b-41d4-a716-446655440000`. User Alice, `alice@example.com`.

**Step 1 — 09:00:00: the operator creates the Calendar group**

```http
POST /api/capability-groups HTTP/1.1
Host: broker-admin.example.com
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
        { "service_id": "880e8400-e29b-41d4-a716-446655440010",
          "scopes": ["https://www.googleapis.com/auth/calendar.readonly"] }
      ]
    },
    {
      "canonical_id": "google-calendar-edit",
      "name": "Create and edit events",
      "description": "Add events and change existing ones",
      "read_only": false,
      "service_scopes": [
        { "service_id": "880e8400-e29b-41d4-a716-446655440010",
          "scopes": ["https://www.googleapis.com/auth/calendar.events"] }
      ]
    }
  ]
}

HTTP/1.1 201 Created
Content-Type: application/json

{
  "id": "3f1c0000-0000-4000-8000-000000000001",
  "canonical_id": "google-calendar",
  "name": "Calendar",
  "capabilities": [
    { "id": "9a7e0000-0000-4000-8000-000000000001", "canonical_id": "google-calendar-view", "...": "..." },
    { "id": "9a7e0000-0000-4000-8000-000000000002", "canonical_id": "google-calendar-edit", "...": "..." }
  ]
}
```

The full request and response schemas are in the Admin API 4.0.0 contract (`contracts/admin-api.md`, API-001). This exchange shows the information that the operator supplies.

**Step 2 — 09:01:00: the operator composes the *Google Calendar* set and the agent entry**

```json
{
  "canonical_id": "google-calendar",
  "name": "Google Calendar",
  "description": "Work with your calendar",
  "capabilities": [
    { "capability_id": "9a7e0000-0000-4000-8000-000000000001", "requirement_type": "optional" },
    { "capability_id": "9a7e0000-0000-4000-8000-000000000002", "requirement_type": "optional" }
  ]
}
```

The agent entry makes *View events* mandatory for Workspace Assistant (US1.4):

```json
{
  "permission_set_id": "770e8400-e29b-41d4-a716-446655440003",
  "requirement_type": "mandatory",
  "capabilities": [
    { "capability_id": "9a7e0000-0000-4000-8000-000000000001", "requirement_type": "mandatory" },
    { "capability_id": "9a7e0000-0000-4000-8000-000000000002", "requirement_type": "optional" }
  ]
}
```

**Step 3 — 09:30:00: Alice consents through today's screen**. The *Google Calendar* card lists Google as required, because the agent entry makes *View events* mandatory and it needs Google (FR-010). Today's card names services, not scopes or capabilities. Approving includes Google, so the grant holds both capabilities: *Create and edit events* rides along with the required service, as optional scopes in a mandatory service do today (US2.4).

**Step 4 — 09:40:00: the agent calls tools through the gateway**. ExtProc runs with `grant_context.enabled: true` and builds the capability list from the delegation permit. Policy receives, abbreviated:

```json
{
  "type": "mcp_tool_call",
  "mcp": { "tool_name": "drive_share_file" },
  "context": {
    "principal": "alice@example.com",
    "permission_sets": [
      { "id": "770e8400-e29b-41d4-a716-446655440003", "canonical_id": "google-calendar",
        "services": [ { "id": "880e8400-e29b-41d4-a716-446655440010",
                        "scopes": ["https://www.googleapis.com/auth/calendar.events", "https://www.googleapis.com/auth/calendar.readonly"] } ] }
    ],
    "granted_capabilities": [
      { "id": "9a7e0000-0000-4000-8000-000000000002", "canonical_id": "google-calendar-edit" },
      { "id": "9a7e0000-0000-4000-8000-000000000001", "canonical_id": "google-calendar-view" }
    ]
  }
}
```

The other enabled-mode members (`agent`, `resource`, `grant`, `granted_permission_sets`) are unchanged and omitted here.

The sample policy under `examples/`:

```rego
tool_requirements := {
  "calendar_list_events":  "google-calendar-view",
  "calendar_create_event": "google-calendar-edit",
  "drive_share_file":      "google-drive-share",
}

granted := {c.canonical_id | some c in input.context.granted_capabilities}

allow contains {"reason": "capability granted"} if {
  input.type == "mcp_tool_call"
  tool_requirements[input.mcp.tool_name] in granted
}
```

**Observable result**: `calendar_create_event` is forwarded. `drive_share_file` receives the existing ExtProc policy-denial response and never reaches the MCP target server.

### Journey 2 — Upgrade preserves a grant that excluded an optional service (User Story 2, Scenarios US2.1, US2.2, US2.3)

**Cast**: User Alice, `alice@example.com`. Agent *Ops Copilot* `550e8400-e29b-41d4-a716-446655440001`, whose service requirements list GitHub Production as mandatory and Slack as optional. Legacy set *Ops Tools* `770e8400-e29b-41d4-a716-446655440002` (canonical `ops-tools`, "Repositories and team chat"), which Ops Copilot declares as mandatory. Its service scopes are GitHub Production `880e8400-e29b-41d4-a716-446655440011` (canonical `github-production`, mandatory, `repo:read`) and Slack `880e8400-e29b-41d4-a716-446655440012` (canonical `slack`, optional, `chat:write`). Before the upgrade, Alice consented with GitHub only.

**Step 1 — before the upgrade**: The stored grant entry is:

```json
{ "permission_set_id": "770e8400-e29b-41d4-a716-446655440002",
  "included_service_ids": ["880e8400-e29b-41d4-a716-446655440011"] }
```

**Step 2 — the migration runs**. It creates group *Ops Tools* with two capabilities:

| Capability ID | Canonical ID | Name | Service | Scopes | Set entry | `read_only` |
|---|---|---|---|---|---|---|
| `9a7e0000-0000-4000-8000-000000000011` | `ops-tools-github-production` | GitHub Production | GitHub Production | `repo:read` | mandatory | false |
| `9a7e0000-0000-4000-8000-000000000012` | `ops-tools-slack` | Slack | Slack | `chat:write` | optional | false |

The grant entry now holds the GitHub capability only. Migration cannot know whether legacy scopes are read-only, so it sets `read_only: false` (FR-018). Each capability takes its service's display name as its name.

```json
{ "permission_set_id": "770e8400-e29b-41d4-a716-446655440002",
  "granted_capability_ids": ["9a7e0000-0000-4000-8000-000000000011"] }
```

**Step 3 — 10:00:00: the gateway exchanges Alice's token for GitHub** (abbreviated, synthetic credentials):

```http
POST /oauth2/token HTTP/1.1
Host: broker.example.com
Content-Type: application/x-www-form-urlencoded

grant_type=urn:ietf:params:oauth:grant-type:token-exchange
&subject_token=eyJhbGciOiJSUzI1NiJ9.alice.sig
&subject_token_type=urn:ietf:params:oauth:token-type:jwt
&resource=https://mcp.example.com/github
&client_assertion_type=urn:ietf:params:oauth:client-assertion-type:jwt-bearer
&client_assertion=eyJhbGciOiJSUzI1NiJ9.gateway.sig

HTTP/1.1 200 OK
Content-Type: application/json

{
  "access_token": "gho_synthetic_0001",
  "issued_token_type": "urn:ietf:params:oauth:token-type:access_token",
  "token_type": "Bearer",
  "expires_in": 3600,
  "granted_permission_sets": { "770e8400-e29b-41d4-a716-446655440002": ["880e8400-e29b-41d4-a716-446655440011"] },
  "principal": "alice@example.com",
  "agent_id": "550e8400-e29b-41d4-a716-446655440001"
}
```

The broker requests `repo:read` from GitHub, as before the upgrade. The response is byte-for-byte the pre-upgrade shape (FR-016).

**Step 4 — 10:30:00: Alice opens the consent screen for Ops Copilot**. `GET /api/consent/agents/550e8400-e29b-41d4-a716-446655440001` returns the permission set in today's shape. The broker derives `service_scopes` from the agent's capabilities: a service is listed when a capability needs it, and is mandatory when a mandatory capability needs it (research R6).

```json
{
  "permission_sets": [
    {
      "permission_set": {
        "id": "770e8400-e29b-41d4-a716-446655440002",
        "name": "Ops Tools",
        "description": "Repositories and team chat",
        "service_scopes": [
          { "service_id": "880e8400-e29b-41d4-a716-446655440011", "requirement_type": "mandatory" },
          { "service_id": "880e8400-e29b-41d4-a716-446655440012", "requirement_type": "optional" }
        ]
      },
      "requirement_type": "mandatory"
    }
  ]
}
```

State A — the screen as loaded. It is the same as before the upgrade: Slack is off because her grant does not hold the Slack capability.

![State A: consent screen after the upgrade, Slack off](wireframes/journey-2-a-after-upgrade.svg)

<details><summary>Wireloom source</summary>

```wireloom
window "Consent Management":
  header:
    row:
      text "Agentic Identity Broker" bold
      spacer
      text "alice@example.com" muted
  panel:
    text "Ops Copilot" bold size=large
    text "Triages incidents across repositories and team chat" muted
  section "Agent Permissions":
    text "Review the permissions this agent is requesting." size=small
    slot "Ops Tools" id="ps-card":
      text "Repositories and team chat" muted
      row:
        chip "Required"
      text "Services" size=small muted
      row:
        toggle "GitHub Production" on disabled label-right id="github"
        spacer
        toggle "Slack" off label-right id="slack"
  section "Connect Your Accounts":
    slot "GitHub Production":
      row:
        text "Connected" size=small
    slot "Slack":
      row:
        text "Needed only if Slack is included" muted size=small
        spacer
        button "Login"
  row align=right:
    button "Approve & Delegate" primary

annotation "Same card as before the upgrade.\nServices come from the set's capabilities." target="ps-card" position=left
annotation "Locked: a mandatory capability needs it." target="github" position=right
annotation "Off: the grant does not hold\nops-tools-slack." target="slack" position=right
```

</details>

Action: Alice turns **Slack** on, logs in to Slack and selects **Approve & Delegate**.

State B — Slack included:

![State B: Slack included and connected](wireframes/journey-2-b-slack-included.svg)

<details><summary>Wireloom source</summary>

```wireloom
window "Consent Management":
  header:
    row:
      text "Agentic Identity Broker" bold
      spacer
      text "alice@example.com" muted
  panel:
    text "Ops Copilot" bold size=large
    text "Triages incidents across repositories and team chat" muted
  section "Agent Permissions":
    text "Review the permissions this agent is requesting." size=small
    slot "Ops Tools":
      text "Repositories and team chat" muted
      row:
        chip "Required"
      text "Services" size=small muted
      row:
        toggle "GitHub Production" on disabled label-right
        spacer
        toggle "Slack" on label-right id="slack"
  section "Connect Your Accounts":
    slot "GitHub Production":
      row:
        text "Connected" size=small
    slot "Slack":
      row:
        text "Connected" size=small
  row align=right:
    button "Approve & Delegate" primary id="approve"

annotation "Action: Alice selects Approve & Delegate" target="approve" position=left
```

</details>

**Step 5 — 10:31:00: the screen sends today's grant request** (US2.3):

```http
POST /api/consent/agents/550e8400-e29b-41d4-a716-446655440001/grants HTTP/1.1
Host: broker.example.com
Content-Type: application/json

{
  "granted_permission_sets": {
    "770e8400-e29b-41d4-a716-446655440002": [
      "880e8400-e29b-41d4-a716-446655440011",
      "880e8400-e29b-41d4-a716-446655440012"
    ]
  }
}

HTTP/1.1 201 Created
Content-Type: application/json

{
  "data": {
    "id": "990e8400-e29b-41d4-a716-446655440020",
    "principal": "alice@example.com",
    "agent_id": "550e8400-e29b-41d4-a716-446655440001",
    "valid_until": null,
    "granted_permission_sets": {
      "770e8400-e29b-41d4-a716-446655440002": [
        "880e8400-e29b-41d4-a716-446655440011",
        "880e8400-e29b-41d4-a716-446655440012"
      ]
    },
    "created_at": "2026-11-27T10:31:00Z",
    "updated_at": "2026-11-27T10:31:00Z"
  }
}
```

The request and response bodies are unchanged. The broker stores every capability whose services are all included (FR-010):

```json
{ "permission_set_id": "770e8400-e29b-41d4-a716-446655440002",
  "granted_capability_ids": ["9a7e0000-0000-4000-8000-000000000011", "9a7e0000-0000-4000-8000-000000000012"] }
```

**Observable result**: Before Step 5, no Slack scopes are requested, and `granted_permission_sets` maps the set to GitHub Production only. In grant-context mode, `granted_capabilities` holds one reference, with `canonical_id` `ops-tools-github-production`. After Step 5, an exchange for Slack requests `chat:write`, and policy receives both `ops-tools-github-production` and `ops-tools-slack`.

### Journey 3 — A capability that becomes mandatory asks for consent again (User Story 1, Scenario US1.7)

Alice's grant from Journey 2, Step 1 includes only GitHub Production, so it holds `ops-tools-github-production`. The *Ops Copilot* agent entry for *Ops tools* lists no capabilities.

**Step 1 — 11:00:00: the operator makes the Slack capability mandatory** (abbreviated):

```http
PUT /api/permission-sets/770e8400-e29b-41d4-a716-446655440002 HTTP/1.1
Host: broker.example.com
Content-Type: application/json

{
  "name": "Ops tools",
  "description": "GitHub and Slack",
  "capabilities": [
    { "capability_id": "ops-tools-github-production", "requirement_type": "mandatory" },
    { "capability_id": "ops-tools-slack", "requirement_type": "mandatory" }
  ]
}

HTTP/1.1 200 OK
```

No agent entry marks `ops-tools-slack` optional, so the update is accepted (FR-021).

**Step 2 — 11:05:00: Ops Copilot starts an authorization for Alice**:

```http
GET /oauth2/authorize?client_id=550e8400-e29b-41d4-a716-446655440001&redirect_uri=https%3A%2F%2Fops.example.com%2Fcb&response_type=code&state=s1 HTTP/1.1
Host: broker.example.com

HTTP/1.1 302 Found
Location: https://broker.example.com/agents/550e8400-e29b-41d4-a716-446655440001?session_token=eyJhbGciOiJBMjU2R0NNS1ciLCJlbmMiOiJBMjU2R0NNIn0.synthetic
```

**Observable result**: The broker issues no code. The consent page shows Slack as required, and approving it stores both capabilities. Until then, token exchange for GitHub keeps working with `repo:read`, because the grant still holds `ops-tools-github-production` (FR-023).

### Journey 4 — The operator labels the Calendar catalogue (User Story 4, Scenarios US4.1–US4.4)

**Cast**: As in Journey 1. The catalogue lives in `catalogue/google-calendar.yaml` of the operator's GitOps repository.

**Step 1 — 12:00:00: the operator creates the group with metadata** (capabilities abbreviated):

```http
POST /api/capability-groups HTTP/1.1
Host: broker-admin.example.com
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
    { "canonical_id": "google-calendar-view", "name": "View events", "...": "...",
      "metadata": { "labels": { "team.example.com/owner": "workspace", "risk": "low" } } },
    { "canonical_id": "google-calendar-edit", "name": "Create and edit events", "...": "..." }
  ]
}

HTTP/1.1 201 Created
Location: /api/capability-groups/3f2a8c10-5b7e-4d21-9a6f-0c1d2e3f4a5b
Content-Type: application/json

{
  "id": "3f2a8c10-5b7e-4d21-9a6f-0c1d2e3f4a5b",
  "canonical_id": "google-calendar",
  "name": "Calendar",
  "description": "Your Google calendars and events",
  "capabilities": [
    { "id": "9a7e0000-0000-4000-8000-000000000001", "canonical_id": "google-calendar-view", "...": "...",
      "metadata": { "labels": { "risk": "low", "team.example.com/owner": "workspace" } } },
    { "id": "9a7e0000-0000-4000-8000-000000000002", "canonical_id": "google-calendar-edit", "...": "..." }
  ],
  "metadata": {
    "labels": { "catalogue.example.com/domain": "productivity" },
    "annotations": { "gitops.example.com/source": "catalogue/google-calendar.yaml" }
  },
  "created_at": "2026-11-27T12:00:00Z",
  "updated_at": "2026-11-27T12:00:00Z"
}
```

Label keys come back in ascending order, and *Create and edit events* has no `metadata` member.

**Step 2 — 12:05:00: a typo in the second capability is rejected**:

```http
PUT /api/capability-groups/google-calendar HTTP/1.1
Host: broker-admin.example.com
Content-Type: application/json

{ "...": "...", "capabilities": [ { "...": "..." },
  { "id": "9a7e0000-0000-4000-8000-000000000002", "...": "...",
    "metadata": { "labels": { "risk level": "high" } } } ] }

HTTP/1.1 400 Bad Request
Content-Type: application/json

{ "error": "validation failed", "message": "capabilities[1]: metadata.labels contains an invalid key" }
```

**Step 3 — 12:06:00: the corrected `PUT` sends every value it wants to keep**. It sends the group's and *View events*' metadata unchanged and adds `{"labels": {"risk": "high"}}` to *Create and edit events*. The response carries all three.

**Observable result**: `GET /api/permission-sets/calendar-basic` lists `google-calendar-view` and `google-calendar-edit` as `{capability_id, canonical_id, requirement_type}` entries without metadata. Alice's `GET /api/consent/agents/550e8400-e29b-41d4-a716-446655440000`, her consent screen, the token-exchange response and ExtProc policy input are byte-for-byte the same as without metadata.

## Requirements *(mandatory)*

### Functional Requirements

**Capability model**

- **FR-001**: Operators MUST be able to create, read, update, list and delete **capability groups**. A group has a name, a description and an optional canonical ID, and it owns its capabilities.
- **FR-002**: Each **capability** MUST belong to exactly one group. It has a required canonical ID that is unique across all capabilities and follows the existing canonical-ID rules (1–128 characters, URL-safe, not UUID-shaped). It also has a name, a description, a `read_only` flag, and at least one service scope `{service_id, scopes[]}`. `read_only` is the operator's classification of the capability: the broker stores and returns it, never verifies it against the scopes, and does not act on it in this feature.
- **FR-003**: A permission set MUST include one or more capability entries `{capability_id, requirement_type}` with no duplicates, and the broker MUST set no upper bound on their number. These entries replace the set's direct service scopes.
- **FR-004**: The same capability MAY be included by several permission sets.
- **FR-005**: An agent's permission-set entry MAY list capability entries `{capability_id, requirement_type}`. They MUST be a subset of the set's entries with no duplicates. An agent entry MUST NOT mark optional a capability that the set marks mandatory, and the broker MUST reject such an entry with a validation error instead of silently overriding it. Consent can grant an agent with service requirements only capabilities whose services are all among them. Only those capabilities cover a service requirement, and an agent write MUST be rejected with a validation error when a set the agent declares as mandatory has none of them, because consent could never grant that set.
- **FR-006**: A capability is mandatory for an agent when the set's entry or the agent's entry marks it mandatory. Capability requirement types replace today's per-service requirement type inside a set and nothing else. The agent's set-entry `requirement_type` (whether the user must grant the set) and the agent's service requirements (provider scope ceiling, coverage and session needs) keep today's meanings. A mandatory capability in an optional set is therefore mandatory only when the user grants the set, as a mandatory service inside an optional set is today.
- **FR-007**: An agent entry without a capability list MUST mean every capability in the set, with the set's requirement types.
- **FR-008**: The broker MUST reject with `409`, and leave unchanged, the deletion of a capability that any permission set or any active (unexpired) grant references, and the deletion of a group that owns such a capability. This matches today's permission-set deletion rule. Expired grants do not block deletion.
- **FR-021**: A permission set update MUST be rejected with `409`, and leave the set unchanged, when it would invalidate an agent that declares the set: it drops a capability that an agent entry lists, makes mandatory a capability that an agent entry marks optional (FR-005), newly leaves one of the agent's service requirements without a covering capability in its declared sets, or newly leaves a set the agent declares as mandatory without a capability that consent can grant the agent (FR-005). A requirement that was already uncovered, or a mandatory set that consent already could not grant, before the update MUST NOT block it: such agents, for example from before the upgrade, are reported by grant diagnostics instead. The broker MUST NOT rewrite agent entries to fit. An update MAY drop a capability that only grants reference; those grants then fail closed under FR-012.
- **FR-022**: The set of services that a capability needs MUST be fixed when the capability is created. A group `PUT` that adds a service to, or removes a service from, an existing capability MUST be rejected with `400` and change nothing. The scopes within each of its services MAY change, as a set's scopes for a service may change today. An operator who needs a different set of services creates a new capability. This keeps a grant from ever covering a service that the user did not include (FR-010). The canonical ID of an existing capability MUST also be fixed: a group `PUT` that changes it MUST be rejected with `400` and change nothing, because policy keys on it and a rename would silently change what existing grants allow.
- **FR-024**: The broker MUST serialize, across replicas, the writes whose checks read other entities: agent creates and updates (capability lists and service-requirement coverage), permission-set updates (FR-021), capability and group removal (FR-008), and grant writes (FR-010). Each check MUST read the permission sets it depends on from storage, not from a cache, so that two concurrent writes cannot both pass a check that only one of them may pass. A grant write MUST NOT hold the serialization while it checks the user's sessions, which can wait on a provider; it MUST repeat its capability checks under the serialization and check the sessions again when they changed.

**Grants and token exchange**

- **FR-009**: For each granted set, the grant MUST store the granted capabilities as explicit capability IDs, and this replaces the stored included-service list. This feature MUST NOT add a Full-intent marker or any other stored preset; Feature 2 adds the marker with its own migration.
- **FR-010**: Until Feature 2 ships capability selection, the end-user grant request MUST keep its current included-service shape. For each set, the broker MUST store every capability that the agent entry lists and whose services are all included. The request MUST be rejected with `400` when a capability that is mandatory for the agent needs a service that the request excludes, and when an included service yields no stored capability, so the broker never silently narrows what the user approved (SR-003). Today's consent screen MUST show a service as mandatory when any capability that is mandatory for the agent needs it; optional capabilities on that service are then granted with it. A grant MUST never hold a capability that needs a service the user did not include. Every other grant validation stays as today. For migrated data, every capability needs exactly one service, so the second rejection never changes a pre-upgrade consent journey.
- **FR-011**: At token exchange, the scopes for each service MUST be the union of the granted capabilities' scopes for that service, capped by the agent's service-requirement ceiling as today. The same per-service union MUST decide Virtual Service Scope coverage and usability (ADR `20261106-141214-virtual-service-scopes` and its revisions), at authorization, consent, refresh, local issuance and token exchange. A set covers a service through the capabilities that need it.
- **FR-012**: Token exchange and permit resolution MUST fail closed when a grant references a capability that its set no longer includes, with the same response and consent-page error URI as for a missing permission set. They MUST also fail closed when a grant references a capability that is no longer in the agent's effective capabilities (FR-005–FR-007), for example after an operator narrows the agent entry, with the same response as for a permission set the agent no longer declares.
- **FR-013**: The end-user API and the consent screen MUST NOT expose capabilities in this feature. Feature 2 adds them.
- **FR-023**: The consent check that runs before the broker issues an authorization code or a local impersonation token MUST require consent again when a granted set lacks a capability that is now mandatory for the agent (FR-006) and whose services the agent's service requirements allow. This happens when an operator makes such a capability mandatory after consent, for an agent entry without a capability list. Token exchange keeps using the capabilities the grant holds until the user consents again.

**Policy input**

- **FR-014**: In grant-context mode, ExtProc policy input MUST carry the granted capabilities, unioned across all granted sets, as `input.context.granted_capabilities`. It is a flat list of `{id, canonical_id}` references in the shape that `permission_sets` entries already use, with both members always present, one entry per capability, sorted by `canonical_id`.
- **FR-015**: Today's `granted_permission_sets` and enabled-mode `permission_sets` inputs MUST remain populated with unchanged meaning. For a set, the included services are the union of the services of its granted capabilities.
- **FR-016**: The capability list MUST reach policy only through the ADR `048-authzen-delegation-pip` delegation permit, and ExtProc MUST take it from the permit, never from the token-exchange response. The token-exchange response MUST NOT gain a capability field. When `grant_context.enabled` is `false`, the policy input MUST NOT contain `granted_capabilities`, and disabled mode stays unchanged byte for byte.
- **FR-017**: The broker MUST NOT learn or store MCP tool names. A sample policy under `examples/` MUST map tools to capability canonical IDs and deny by default.

**Migration**

- **FR-018**: The migration MUST convert each existing permission set into one capability per former service scope entry, in a capability group named after the set. Each capability MUST carry exactly that entry's service and scopes, have `read_only: false`, and be included by the set with that entry's `requirement_type`. Each migrated grant entry MUST hold exactly the capabilities whose service was in its included-service list. The migration MUST NOT keep a legacy inclusion mask or mark grants for re-consent. Existing agents MUST stay valid without operator action. When a stored grant includes a service that its set no longer defines, the migration MUST abort and change nothing, because no capability can represent that inclusion without narrowing or broadening the grant. The operator then revokes the affected grants, so their users consent again, and reruns the upgrade. The upgrade guide MUST give a query that finds such grants before the upgrade.
- **FR-019**: Generated canonical IDs MUST be unique, valid under FR-002, and derived deterministically from the set's canonical ID, or from its UUID when it has none. The mapping is specified in `contracts/migrations-055-057.md` § Generated capability canonical IDs.
- **FR-020**: For every existing grant, the effective scopes, policy-visible permission-set contents, and Virtual Service Scope coverage and usability outcomes after migration MUST equal those before migration. The migration MUST NOT broaden any grant (US2.2).

**Capability metadata (User Story 4, issue #730)**

- **FR-025**: A capability group and each capability MUST carry Object Metadata (labels and annotations) with every rule of ADR `20261127-130441-object-labels-annotations`: key grammar, reserved prefix, at most 64 labels and at most 65,536 bytes of annotations per object, strict decoding of each `metadata` member, and fixed messages that never repeat a submitted key or value (ADR `20261211-142229-capability-object-metadata`).
- **FR-026**: A group `POST` or `PUT` MUST replace the group's metadata and every capability's metadata in full. An omitted `metadata` member, or an omitted map inside it, MUST mean empty, also for a capability that a `PUT` keeps by `id`. Keys MUST never be merged.
- **FR-027**: The broker MUST check the group's metadata first and then each capability's metadata in request order, before any other request validation, service lookup or write. As for Permission Set `PUT`, a `PUT` first resolves a canonical ID in the path, so an unknown canonical ID is `404`; a UUID in the path is not looked up first. A capability's rejection message MUST start with `capabilities[<index>]: `. Every rejection MUST be `400 validation failed` and change nothing. A capability-group request body MUST be at most 512 KiB, as for Agent and Service Account writes.
- **FR-028**: Capability group and capability metadata MUST have no runtime effect. It MUST NOT appear in permission-set capability entries, canonical references, End-User API responses, the consent screen, the token-exchange response, the AuthZEN Grant Context, ExtProc or OPA policy input, CEL, audit records or telemetry.

### Domain Model

```mermaid
classDiagram
  direction LR
  class Agent {
    UUID id
    String canonical_id
    List~AgentPermissionSetEntry~ permission_sets
  }
  class AgentPermissionSetEntry {
    UUID permission_set_id
    RequirementType requirement_type
    List~CapabilityEntry~ capabilities
  }
  class PermissionSet {
    UUID id
    String canonical_id
    String name
    List~CapabilityEntry~ capabilities
  }
  class CapabilityEntry {
    UUID capability_id
    RequirementType requirement_type
  }
  class CapabilityGroup {
    UUID id
    String canonical_id
    String name
    String description
    ObjectMetadata metadata
  }
  class Capability {
    UUID id
    String canonical_id
    String name
    String description
    bool read_only
    ObjectMetadata metadata
    List~ServiceScope~ service_scopes
  }
  class CapabilityServiceScope {
    UUID service_id
    List~String~ scopes
  }
  class UserGrant {
    UUID id
    Principal principal
    UUID agent_id
    List~GrantedPermissionSetEntry~ granted_permission_sets
  }
  class GrantedPermissionSetEntry {
    UUID permission_set_id
    List~UUID~ granted_capability_ids
  }
  Agent "1" *-- "1..*" AgentPermissionSetEntry : declares
  AgentPermissionSetEntry ..> PermissionSet : references
  AgentPermissionSetEntry "1" *-- "0..*" CapabilityEntry : tightens
  PermissionSet "1" *-- "1..*" CapabilityEntry : includes
  CapabilityEntry ..> Capability : references
  CapabilityGroup "1" *-- "1..*" Capability : owns
  Capability "1" *-- "1..*" CapabilityServiceScope : carries
  UserGrant "1" *-- "0..*" GrantedPermissionSetEntry : grants
  GrantedPermissionSetEntry ..> Capability : granted subset
```

```mermaid
flowchart LR
  B["Broker: UserGrant holds granted capabilities"] --> T["Token exchange: scopes from granted capabilities"]
  B --> G["Delegation permit (grant-context mode): granted capabilities"]
  T --> E["ExtProc: context input"]
  G -- "granted_capabilities" --> E
  E --> O["OPA: input.context.granted_capabilities"]
  P["Operator policy: tool to capability canonical ID"] -.-> O
  O --> M["MCP target server (allow only)"]
```

**Entities**:

- **Capability**: An operator-defined unit of agent behaviour that a grant can hold or withhold and that policy matches by canonical ID. Its canonical ID is the policy key and never replaces its UUID in storage or references. Invariants: it belongs to exactly one group, it has at least one service scope, its set of services and its canonical ID are fixed (FR-022), and its canonical ID is unique.
- **Capability Group**: Aggregate root that owns capabilities. It is the operator's catalogue unit and has no runtime meaning: agents never declare it and grants never reference it. Feature 2 uses its name as a consent-screen heading.
- **Permission Set** (changed): Still the unit that agents declare and users consent to, now composed of capability entries instead of service scopes. A capability can appear in several sets; a group owns it in exactly one.
- **Capability Service Scope**: One `{service_id, scopes[]}` pair of a capability. It replaces the permission set's former ServiceScope and is unrelated to a Virtual Service Scope or a Service-Scope Binding.

**Aggregates**:

- **CapabilityGroup**: Root of its capabilities. Invariants: capability canonical IDs are globally unique, each capability has at least one service scope, and referenced capabilities cannot be deleted.

**Value Objects**:

- **CapabilityEntry** `{capability_id, requirement_type}`: The reference shape used by permission sets and agent entries.

**Domain Events**: Changes to capability groups and capabilities are audited like other Admin API mutations. Grant audit events include the granted capability IDs.

*New glossary terms for `ARCHITECTURE.md`: Capability, Capability Group, Capability Entry, Capability Service Scope, Effective Capability. Revised: PermissionSet, AgentPermissionSetEntry, GrantedPermissionSetEntry, Grant Context, and Canonical ID, which becomes required, globally unique and a runtime policy key for capabilities. ServiceScope is removed.*

**Effective Capability**: A capability of a permission set as it applies to one agent, with its requirement type for that agent (FR-005–FR-007).

### API Requirements

- **API-001**: The Admin API (`api/admin/openapi.yaml`) MUST add capability-group resources with nested capabilities, replace permission-set `service_scopes` with `capabilities[]`, and add optional `capabilities[]` to agent permission-set entries. Permission sets keep their Object Metadata (`metadata`, ADR `20261127-130441-object-labels-annotations`) unchanged. Capability groups initially carried no `metadata`; API-005 adds it additively. This breaks the Admin API `3.3.0` that adds capability groups, so the version MUST move to `4.0.0` on the existing routes, following the precedent of ADR `047-unique-agent-external-id-reconcile`. Permission-set responses MUST include `service_scopes` as a deprecated, read-only field derived from the set's capabilities (per service, the union of their scopes; `mandatory` when a mandatory capability entry needs the service), so clients that read a set's services from it keep working. Create and update requests MUST ignore `service_scopes`; `capabilities[]` is required. The API keeps no compatibility write path.
- **API-002**: The AuthZEN delegation permit MUST carry the granted capabilities as `{id, canonical_id}` references (FR-014, FR-016). The token-exchange response MUST stay unchanged. Existing permit members keep their meaning.
- **API-003**: The end-user grant request and response MUST stay unchanged (FR-010, FR-013).
- **API-004**: All API changes MUST follow the Zalando RESTful API Guidelines and receive stakeholder approval before implementation (Constitution IV, X).
- **API-005**: Admin API `4.1.0` MUST add the optional `metadata` member (`ObjectMetadata`) to `CapabilityGroupRequest`, `CapabilityGroupResponse`, `CapabilityRequest` and `CapabilityResponse` (FR-025–FR-028). The change is additive; the End-User API is unchanged.

### Database Requirements

- **DB-001**: New tables for capability groups and capabilities, and new shapes for permission-set entries, agent entries and grant entries, MUST ship as new `migrations/NNN_*.{up,down}.sql` pairs after `054`.
- **DB-002**: Each migration MUST be atomic (Constitution IX). The data migration MUST satisfy FR-018 to FR-020.
- **DB-003**: The PostgreSQL adapter MUST implement the new repositories, with integration tests for both migration directions (ADR `20261204-150000-postgres-only-storage`).
- **DB-004**: Queries MUST list explicit columns.
- **DB-005**: When an upgraded database's capabilities, sets and grants are still the ones the migration created, the down migration MUST return permission sets and grants to their pre-upgrade shape and values. When the data cannot return without changing what a grant allows, the down migration MUST fail and change nothing. PostgreSQL migration integration tests verify both cases.
- **DB-006**: Atomic migration `058_capability_metadata` MUST add `labels` and `annotations` as `JSONB NOT NULL DEFAULT '{}'` with named object-type checks to `capability_groups` and `capabilities`, taking its locks with `NOWAIT` under a one-second statement timeout in both directions, as migration `051` does. Rollback MUST lose only capability metadata. PostgreSQL integration tests verify both directions, the checks and lock contention.

### Security Requirements

- **SR-001**: The broker MUST request scopes only for granted capabilities.
- **SR-002**: Capability enforcement depends on every upstream call passing through ExtProc. ADR `029-token-exchange-client-assertion-trust-anchor` is Proposed, not Accepted. This feature's ADR MUST therefore state the deployment controls that keep agents away from direct token exchange and direct upstream access.
- **SR-003**: Every validation failure in FR-005, FR-010, FR-012, FR-021 and FR-022 MUST fail closed. There is no silent narrowing, broadening or fallback to "all capabilities" on bad data.
- **SR-004**: Log records and spans MUST follow `coding-standards/LOGGING.md` and `coding-standards/OPENTELEMETRY.md`. Capability canonical IDs are configuration identifiers, not credentials, and principals appear only as `id.Principal`.

### Key Entities

- **Capability Group**, **Capability**, **Capability Entry**: See Domain Model.
- **Granted Permission Set Entry** (changed): Explicit granted capability IDs replace the stored included-service list. Feature 2 adds a Full-intent alternative.

## Success Criteria *(mandatory)*

### Measurable Outcomes

- **SC-001**: After upgrade, 100% of pre-existing grants in the migration test fixtures yield identical effective scopes and identical `granted_permission_sets` policy input.
- **SC-002**: Deployed policies that use only today's inputs make the same decisions before and after the upgrade.
- **SC-003**: In the ExtProc E2E suite, every tool that the sample policy maps to a capability the grant does not hold is denied, and every tool mapped to a held capability is allowed (100% of mapped tools).
- **SC-004**: An operator with grant-context mode enabled can define a capability group, compose a set from it and see the result in policy input without any consent-screen or end-user grant API change.
- **SC-005**: An operator can label and annotate a capability group and each capability in one request, and no sentinel metadata value appears in any permission-set, End-User API or policy-input response (US4.3), audit record or telemetry signal (US4.4).

## Assumptions

- Capability enforcement is only as strong as the operator's policy. A tool without a mapping falls to the policy's default, which is deny in the sample.
- The upstream provider token keeps the OAuth2 scopes that the granted capabilities imply. The broker does not downscope further, and the gateway is the enforcement point.
- Capability names and descriptions are operator-supplied plain text, as permission-set names are today.
- ADR `048-authzen-delegation-pip`'s permit freshness, result binding and deprecation timeline remain in force. This feature adds a member to the permit and to enabled-mode policy context, and changes no existing member.
- A new ADR for the capability model, its invariants and the gateway-only enforcement assumption accompanies the plan of this feature.
- Feature 2 depends on this feature and can start planning once this feature's API contracts are approved. Feature 2 extends the granted permission set entry with its Full-intent marker in its own migration (FR-009).

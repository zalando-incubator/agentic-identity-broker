# Feature Specification: Activity Read Path

**Feature Branch**: `jb/quirky-lamport-g7pda0`

**Feature**: `20261202-084134-activity-read-path`

**Created**: 2026-12-02

**Status**: Draft

**Input**: User description: "for the new domain event ledger capability, we need an activity read path, bundling the requirements from the #525 and #526 issues. keep in narrowly scoped – there are more related feature requirement issues that wait to build on top of this"

Sources: [issue #525 — Activity: Add principal-scoped ledger reads](https://github.com/zalando-incubator/agentic-identity-broker/issues/525)
and [issue #526 — Activity: Add GET /api/me/activity](https://github.com/zalando-incubator/agentic-identity-broker/issues/526).
Both issues name the ledger by its earlier working name, `business_events`. This specification uses
the merged names: domain event ledger, `domain_events`, and ADR
`20261118-125900-domain-events-as-typed-log-records`.

The domain event ledger stores what happened, but nothing can read it. This feature adds the first
read path: a signed-in user asks the broker for their own activity and receives a bounded,
newest-first page of events that they are allowed to see. The first and only event is
`consent.grant.revoked`. The feature delivers the read rules that every later activity feature
depends on: who owns an event, which events can be disclosed, which fields leave the broker, and
how a long history is paged.

## Scope

In scope:

- An owner-scoped, paged read of the domain event ledger (issue #525).
- One end-user API operation, `GET /api/me/activity`, that returns the signed-in user's activity
  (issue #526).
- The rule that matches a signed-in user to the principal stored in the ledger, and its fail-closed
  behavior (ADR `20261118-125900-domain-events-as-typed-log-records`, Decision 7).
- The disclosure rule for events and fields (the same ADR, Decision 10), applied to
  `consent.grant.revoked`.
- The display names of related objects that the ledger records with an event, served as Event
  References (ADR `20261202-115313-domain-event-references`, Decision 9).

Out of scope, each tracked separately:

| Topic | Issue |
|---|---|
| Activity page, navigation, and any other UI | #527 |
| Plain-language summaries, details, and links | #528 |
| Grouping by day | #529 |
| Attention state | #537 |
| Filters by agent, service, grant, time range, or outcome | #538 |
| Recording more event types | #530 to #536, #540 |
| Erasure of one principal's events | #539 |
| Events from ExtProc and agentgateway | #541 |
| SSF delivery | #542 |

Also out of scope: a lookup of names or of current state when activity is read, an operator or Admin API read of the ledger, a read of another user's activity,
changes to how events are written or retained, and any change to the ledger's stored shape.

## Clarifications

- Q: Where should the future activity page get the display names of the agent, permission sets, and services that an activity entry refers to? → A: From the Event References recorded at event time (ADR `20261202-115313-domain-event-references`, Decision 9). `references` is an allowed attribute of `consent.grant.revoked`. This feature does not look up names when activity is read.
- Q: How should the future activity page learn whether activity is offered on a deployment, so that it can show or hide the Activity link? → A: The `404` of `GET /api/me/activity` is the only signal. No other operation reports availability.
- Q: Should an activity entry carry an explicit outcome member in this first API version? → A: No. The meaning of `consent.grant.revoked` comes from its identifier. Issue #538 adds an optional outcome member when events with different outcomes exist.
- Q: What should the broker do when a request carries a query parameter that this operation does not define? → A: Reject it with `400` and return no event data, so that a filter of a later version is never silently dropped.
- Q: How should the future activity page learn whether an agent or service named in an entry still exists, so that it never shows a broken link? → A: The client checks on demand. An entry is enough to show the timeline. The page asks the consent or session operation of the object for its current state only when the user opens or follows an entry. The activity API does not change.
- Q: Should an activity entry carry what the page needs to show an agent logo or a service icon next to the name? → A: No. The timeline shows the client's own icon for each reference type. An agent logo or a service icon is current state and appears only where the user opens or follows an entry. The activity API does not change.

## User Scenarios & Testing *(mandatory)*

Each numbered acceptance scenario requires one corresponding E2E scenario under `tests/e2e/`
(Constitution XIII). The feature has no browser scenarios.

### User Story 1 - A user reads their own grant revocation (Priority: P1)

Alice revoked an agent's access. Later she asks the broker what happened on her account. The
broker returns the revocation: when it happened, which agent lost access, and which access was
removed, each with the name it had at that time. The grant itself no longer exists, so the
activity entry is the only place where Alice can still see it.

**Why this priority**: This is the smallest end-to-end slice that proves the ledger is readable by
its owner. Every later activity feature consumes this response.

**Independent Test**: Enable the ledger, create and revoke a grant through the end-user API, and
read `GET /api/me/activity` as the same user. The test needs no UI.

**Acceptance Scenarios**:

1. **US1.1 — Revocation is readable after the grant is gone**: **Given** the ledger is enabled and
   Alice has revoked her grant for an agent, so that the consent API reports no grant for that
   agent, **When** Alice reads her activity, **Then** the response is `200` with exactly one entry.
   The entry has the stored event ID, the event `consent.grant.revoked`, the time of the
   revocation, the agent ID, the grant ID, the IDs of the permission sets that the grant held,
   and one reference with the recorded display name for the agent, for each permission set, and
   for each service that the granted capabilities needed.
2. **US1.2 — Only documented fields leave the broker**: **Given** the same entry, whose stored
   occurrence also holds the principal, the actor, the trace ID, the storage time, the granted
   capability IDs, `valid_until`, `updated_at`, and `revoked_at`, **When** Alice reads her
   activity, **Then** the entry contains only `id`, `event`, `occurred_at`, and `attributes` with
   `agent_id`, `grant_id`, `granted_permission_sets`, and `references`. Each element of
   `granted_permission_sets` contains only `permission_set_id`. None of the other stored values
   appears anywhere in the response.
3. **US1.3 — No activity**: **Given** the ledger is enabled and Alice has no stored events,
   **When** Alice reads her activity, **Then** the response is `200` with an empty list and no
   continuation cursor.
4. **US1.4 — Not signed in**: **Given** a request without an authenticated user, **When** it reads
   activity, **Then** the response is `401` and contains no event data.
5. **US1.5 — A recorded name outlives its object**: **Given** Alice has revoked her grant for an
   agent, and an operator has then renamed the agent and deleted it, **When** Alice reads her
   activity, **Then** the entry still has the agent's reference with the name from the time of
   the revocation.
6. **US1.6 — An entry without recorded names**: **Given** the ledger holds a revocation of Alice
   that has no references, as every occurrence stored before names were recorded, **When** Alice
   reads her activity, **Then** the entry is returned with its IDs and without a `references`
   member.

---

### User Story 2 - Nobody sees an event that is not theirs to see (Priority: P1)

Bob must never see Alice's activity, whatever he sends. Alice must never see an event that the
broker has not declared safe for owners, even when that event is stored under her name.

**Why this priority**: The ledger holds personal data and internal audit data. A read path that
discloses either to the wrong person is worse than no read path. This story has the same priority
as User Story 1 because the two cannot ship apart.

**Independent Test**: Store events for two users, plus events that are not eligible, and read
activity as each user.

**Acceptance Scenarios**:

1. **US2.1 — Cross-user isolation**: **Given** Alice and Bob have each revoked a grant, **When**
   Bob reads his activity, **Then** the response contains Bob's revocation and nothing of Alice's.
2. **US2.2 — The request cannot name another user**: **Given** the same state, **When** Bob reads
   activity and adds `principal=alice@example.com` to the request, **Then** the response is `400`
   and contains no event data.
3. **US2.3 — Exact ownership only**: **Given** the ledger holds one event without a principal and
   one event whose principal is `Alice@example.com`, **When** `alice@example.com` reads her
   activity, **Then** neither event is returned.
4. **US2.4 — Unsupported events stay hidden**: **Given** the ledger holds an event stored under
   Alice's principal whose identifier is not a supported activity event, **When** Alice reads her
   activity, **Then** that event is not returned.
5. **US2.5 — Only supported references leave the broker**: **Given** a stored revocation of Alice
   whose references hold one valid agent entry, one entry of a type that the activity API does
   not support, and one valid service entry with a member besides `type`, `id`, and
   `display_name`, **When** Alice reads her activity, **Then** the entry has the agent and service
   references with `type`, `id`, and `display_name` only, and the unsupported reference and the
   extra member appear nowhere in the response.

---

### User Story 3 - A user pages through a long history (Priority: P2)

Alice has many events. A client asks for a page, receives the newest events and a continuation
cursor, and asks again with that cursor. Every event appears one time, newest first, and no
request returns more than the page limit.

**Why this priority**: Histories grow with every event type that later features record. The
paging contract must be fixed before a UI or a filter depends on it. One page is already useful,
so this story follows the first two.

**Independent Test**: Store more events than one page holds and follow the cursors to the end.

**Acceptance Scenarios**:

1. **US3.1 — Follow the cursor to the end**: **Given** Alice has three revocations, **When** she
   reads activity with a limit of 2 and then reads again with the returned cursor, **Then** the
   first page has the two newest entries and a cursor, the second page has the oldest entry and no
   cursor, and each entry appears exactly one time.
2. **US3.2 — Events at the same instant**: **Given** Alice has three events with the same event
   time, **When** she pages with a limit of 1, **Then** three pages return the three events in
   descending ID order, with no entry repeated or skipped.
3. **US3.3 — Hidden events use no page slot**: **Given** Alice has two revocations and, between
   them in time, events that are not eligible for her, **When** she reads activity with a limit of
   2, **Then** the page has both revocations and no cursor.
4. **US3.4 — Isolation holds on every page**: **Given** Alice's and Bob's revocations alternate in
   time, **When** Alice pages with a limit of 1 to the end, **Then** every page holds only her
   entries. **When** Bob reads activity with a cursor that Alice received, **Then** the response
   holds only Bob's entries.
5. **US3.5 — A new event does not disturb older pages**: **Given** Alice has read the first page
   of her history, **When** she revokes another grant and then reads with the cursor from the
   first page, **Then** the second page is the same as it would be without the new event.
6. **US3.6 — Invalid paging input is rejected**: **Given** a signed-in user, **When** the request
   carries a cursor value that the broker cannot read, a limit that is not an integer from 1 to
   100 written in decimal without a sign or leading zeros, a repeated or empty `limit` or
   `cursor`, or a query string that cannot be decoded, **Then** the response is `400` and contains
   no event data.

---

### User Story 4 - Activity is unavailable when the ledger is off (Priority: P3)

The ledger is off by default. When it is off the broker records nothing and deletes nothing, so
stored events would be stale and could be older than the retention period. A client must be able
to tell "activity is not offered here" from "nothing happened".

**Why this priority**: It affects only deployments that keep the default or switch the ledger off
again. It still must be defined, because the default deployment reaches it.

**Independent Test**: Start the broker with the ledger disabled and read activity.

**Acceptance Scenarios**:

1. **US4.1 — Ledger disabled**: **Given** the ledger is disabled and holds events for Alice from an
   earlier enabled period, **When** Alice reads her activity, **Then** the response is `404` and
   contains no event data.

---

### Edge Cases

- A revocation committed but its ledger write failed: activity has no entry for it. This is the
  accepted limit of the ledger; the consent pages remain the source of current state.
- A revocation returned an error to the user because follow-up cleanup failed after the grant was
  deleted: activity shows one revocation entry. The internal cleanup result is not disclosed.
- An event's actor differs from its principal: only the principal can read the event. Being the
  actor never grants access.
- Retention deletes entries between two page reads: the next page continues from the cursor's
  position. Deleted entries do not appear, and remaining entries are not repeated or skipped.
- A cursor refers to an entry that no longer exists: the cursor is a position, not a reference,
  and stays valid.
- A cursor positioned past the oldest entry: `200` with an empty list and no cursor.
- A related object was already deleted when the event was recorded: the entry has no reference
  for that object. The ID of an agent or a permission set is still in the entry, and a client
  shows its own fallback. A service appears only as a reference, so the entry does not name that
  service.
- The broker could not find the services of the granted capabilities when the event was recorded:
  the entry has no `service` reference. The agent and permission set references are not affected.
- A revocation was stored before the capability model: each stored element of
  `granted_permission_sets` has `included_service_ids` and no capability IDs. The entry returns
  the `permission_set_id` of each element, as for a newer occurrence.
- The name read failed when the event was recorded, or the occurrence is older than name
  recording: the entry has no `references` member. A client cannot tell these cases apart and
  needs no such distinction.
- An object was renamed after the event: the entry keeps the recorded name. The broker does not
  replace it with the current name.
- A related object was deleted after the event: the entry does not change and does not say so. A
  client learns it from the `404` of that object's own operation when the user opens or follows
  the entry (API-004).
- A stored attribute does not have the expected form, for example because another build wrote it:
  that attribute is omitted. The entry is still returned.
- A later build no longer declares an event, or no longer marks it owner-visible: its stored
  occurrences disappear from activity without a data change.
- A principal contains characters that have a special meaning in a pattern, such as `%` or `_`:
  the comparison is literal.
- A client sends a parameter that only a later version defines (for example a filter), or a query
  string that cannot be decoded (for example invalid percent-encoding or a `;` separator): `400`.
  The broker never answers with unfiltered history.
- A request repeats `limit` or `cursor`, or sends one of them without a value, for example
  `cursor=`: `400` with the error of that parameter. An empty cursor is not an absent cursor.
- Activity is unavailable (ledger disabled or principal policy not owner-matchable) and the
  request also carries invalid or unsupported query parameters: `404` takes precedence over `400`
  (FR-007, FR-019); `401` still precedes `404`.
- The storage read fails or times out: `500` with the generic error body. No partial page is
  returned.
- The broker's rendering of principals changes in a later build: activity is unavailable until a
  separate decision defines how history from before the change is matched and how rows written
  under the new policy are kept from being read on rollback (FR-007).

## Concrete Example Journeys *(mandatory)*

**Shared cast**: Alice (`alice@example.com`) and Bob (`bob@example.com`), each asserted by the SSO
proxy as `X-Remote-User`. Agent *Data Analysis Assistant*
(`550e8400-e29b-41d4-a716-446655440000`) and agent *Document Processor*
(`660e8400-e29b-41d4-a716-446655440001`). Permission set *GitHub Read Access*
(`770e8400-e29b-41d4-a716-446655440001`). The capability that each grant holds from this set
(`aa0e8400-e29b-41d4-a716-446655440003`) needs service *GitHub Production*
(`880e8400-e29b-41d4-a716-446655440002`). All times are 2026-12-02 UTC. All IDs and cursors are
synthetic. A cursor is opaque; its content has no meaning for a client.

The proposed response shape follows the `data` envelope of the end-user API. The names and error
bodies become final in `api/enduser/openapi.yaml` during planning (API-002).

### Journey 1 — Alice finds her revocation after the grant is gone (US1.1, US1.2, US1.3, US2.2)

**Step 1 — Broker configuration (excerpt)**

```yaml
domain_events:
  enabled: true   # default false; when false the broker records no events and serves no activity
```

**Step 2 — 10:15:00: Alice revokes her grant for Data Analysis Assistant**

```http
DELETE /api/consent/agents/550e8400-e29b-41d4-a716-446655440000/grants HTTP/1.1
Host: broker.example.com
X-Remote-User: alice@example.com

HTTP/1.1 204 No Content
```

The ledger now holds one occurrence for Alice. The read path uses the marked columns only.

| Column | Value | Used by the read path |
|---|---|---|
| `id` | `01a23640-191b-7c1e-9d2a-3f4b5c6d7e8f` | Returned; tie-break for order |
| `event` | `consent.grant.revoked` | Returned; eligibility |
| `occurred_at` | `2026-12-02T10:15:00.123456Z` | Returned; order |
| `principal` | `alice@example.com` | Ownership; never returned |
| `actor` | `alice@example.com` | Not used; never returned |
| `trace_id` | `4bf92f3577b34da6a3ce929d0e0e4736` | Not used; never returned |
| `recorded_at` | `2026-12-02T10:15:00.125Z` | Not used; never returned |
| `attributes` | `agent_id`, `grant_id`, `granted_permission_sets`, `references`, `valid_until`, `updated_at`, `revoked_at` | First four returned; the others never returned |

The stored `granted_permission_sets` holds one element:
`{"permission_set_id": "770e8400-e29b-41d4-a716-446655440001", "granted_capability_ids": ["aa0e8400-e29b-41d4-a716-446655440003"]}`.
The read path returns its `permission_set_id` only (FR-011).

**Step 3 — 10:16:00: the consent API no longer knows the grant**

```http
GET /api/consent/agents/550e8400-e29b-41d4-a716-446655440000/grants HTTP/1.1
Host: broker.example.com
X-Remote-User: alice@example.com

HTTP/1.1 200 OK
Content-Type: application/json

{"data": null}
```

**Step 4 — 10:16:05: Alice reads her activity**

```http
GET /api/me/activity HTTP/1.1
Host: broker.example.com
X-Remote-User: alice@example.com

HTTP/1.1 200 OK
Content-Type: application/json

{
  "data": [
    {
      "id": "01a23640-191b-7c1e-9d2a-3f4b5c6d7e8f",
      "event": "consent.grant.revoked",
      "occurred_at": "2026-12-02T10:15:00.123456Z",
      "attributes": {
        "agent_id": "550e8400-e29b-41d4-a716-446655440000",
        "grant_id": "990e8400-e29b-41d4-a716-446655440020",
        "granted_permission_sets": [
          {"permission_set_id": "770e8400-e29b-41d4-a716-446655440001"}
        ],
        "references": [
          {"type": "agent", "id": "550e8400-e29b-41d4-a716-446655440000", "display_name": "Data Analysis Assistant"},
          {"type": "permission_set", "id": "770e8400-e29b-41d4-a716-446655440001", "display_name": "GitHub Read Access"},
          {"type": "service", "id": "880e8400-e29b-41d4-a716-446655440002", "display_name": "GitHub Production"}
        ]
      }
    }
  ]
}
```

The response has no `next_cursor` because no older entry exists. A client selects a reference by
`type` and `id`. The position in the list has no meaning.

**Step 5 — 10:17:00: Bob reads his activity**

Bob has no stored events.

```http
GET /api/me/activity HTTP/1.1
Host: broker.example.com
X-Remote-User: bob@example.com

HTTP/1.1 200 OK
Content-Type: application/json

{"data": []}
```

**Step 6 — 10:17:30: Bob tries to name Alice**

```http
GET /api/me/activity?principal=alice%40example.com HTTP/1.1
Host: broker.example.com
X-Remote-User: bob@example.com

HTTP/1.1 400 Bad Request
Content-Type: application/json

{"error": "bad request", "message": "query parameter is not supported"}
```

The broker takes the user from the authenticated request only. The operation defines `limit` and
`cursor` and rejects every other query parameter. The message does not repeat the parameter.

**Observable result**: Alice sees her revocation with the agent, the grant, the permission set,
and the service that lost access, although the grant is gone. The agent, the permission set, and
the service have their names from that time. She sees no principal, actor, trace ID, capability
ID, or grant bookkeeping value. Bob sees nothing of Alice's.

### Journey 2 — Alice pages through three revocations (US3.1, US3.4, US3.6)

**Initial state**: the ledger is enabled. Alice revoked grants three times. Bob revoked one grant
in between.

| `id` | `occurred_at` | `principal` | Agent |
|---|---|---|---|
| `01a23649-4375-7a3b-8e4f-5a6b7c8d9e0f` | `10:25:00.789000Z` | `alice@example.com` | Data Analysis Assistant |
| `01a23644-ae48-7b2c-8d3e-4f5a6b7c8d9e` | `10:20:00.456000Z` | `alice@example.com` | Document Processor |
| `01a23642-d8ba-7f01-a2b3-c4d5e6f7a8b9` | `10:18:00.250000Z` | `bob@example.com` | Data Analysis Assistant |
| `01a23640-191b-7c1e-9d2a-3f4b5c6d7e8f` | `10:15:00.123456Z` | `alice@example.com` | Data Analysis Assistant |

**Step 1 — 10:30:00: Alice asks for the two newest entries**

```http
GET /api/me/activity?limit=2 HTTP/1.1
Host: broker.example.com
X-Remote-User: alice@example.com

HTTP/1.1 200 OK
Content-Type: application/json

{
  "data": [
    {
      "id": "01a23649-4375-7a3b-8e4f-5a6b7c8d9e0f",
      "event": "consent.grant.revoked",
      "occurred_at": "2026-12-02T10:25:00.789Z",
      "attributes": {"agent_id": "550e8400-e29b-41d4-a716-446655440000", "grant_id": "990e8400-e29b-41d4-a716-446655440022", "granted_permission_sets": [...], "references": [...]}
    },
    {
      "id": "01a23644-ae48-7b2c-8d3e-4f5a6b7c8d9e",
      "event": "consent.grant.revoked",
      "occurred_at": "2026-12-02T10:20:00.456Z",
      "attributes": {"agent_id": "660e8400-e29b-41d4-a716-446655440001", "grant_id": "990e8400-e29b-41d4-a716-446655440021", "granted_permission_sets": [...], "references": [...]}
    }
  ],
  "next_cursor": "AQAGYaP8SMlAAaI2RK5IeyyNPk9aa3yNng"
}
```

**Step 2 — 10:30:05: Alice follows the cursor**

```http
GET /api/me/activity?limit=2&cursor=AQAGYaP8SMlAAaI2RK5IeyyNPk9aa3yNng HTTP/1.1
Host: broker.example.com
X-Remote-User: alice@example.com

HTTP/1.1 200 OK
Content-Type: application/json

{
  "data": [
    {
      "id": "01a23640-191b-7c1e-9d2a-3f4b5c6d7e8f",
      "event": "consent.grant.revoked",
      "occurred_at": "2026-12-02T10:15:00.123456Z",
      "attributes": {"agent_id": "550e8400-e29b-41d4-a716-446655440000", "grant_id": "990e8400-e29b-41d4-a716-446655440020", "granted_permission_sets": [...], "references": [...]}
    }
  ]
}
```

Bob's event lies between the two pages in time. It is on neither page.

**Step 3 — 10:31:00: a client sends a cursor value that the broker cannot read**

```http
GET /api/me/activity?cursor=not-a-cursor HTTP/1.1
Host: broker.example.com
X-Remote-User: alice@example.com

HTTP/1.1 400 Bad Request
Content-Type: application/json

{"error": "bad request", "message": "cursor is not valid"}
```

A limit of `0`, `101`, `abc`, `050`, or `+5` gets the same status with the message
`limit must be between 1 and 100`. An empty or a repeated `limit` gets that message too. An empty
or a repeated `cursor` gets `cursor is not valid`. A query string that cannot be decoded (such as
`?limit=5&x=%`, `?limit=5;x=1`, or `?limit=%ZZ`) gets `400` with
`query parameter is not supported`. The broker does not fall back to the first page or to the
default limit.

**Step 4 — 10:32:00: Bob sends the cursor that Alice received**

```http
GET /api/me/activity?limit=2&cursor=AQAGYaP8SMlAAaI2RK5IeyyNPk9aa3yNng HTTP/1.1
Host: broker.example.com
X-Remote-User: bob@example.com

HTTP/1.1 200 OK
Content-Type: application/json

{
  "data": [
    {
      "id": "01a23642-d8ba-7f01-a2b3-c4d5e6f7a8b9",
      "event": "consent.grant.revoked",
      "occurred_at": "2026-12-02T10:18:00.25Z",
      "attributes": {"agent_id": "550e8400-e29b-41d4-a716-446655440000", "grant_id": "990e8400-e29b-41d4-a716-446655440030", "granted_permission_sets": [...], "references": [...]}
    }
  ]
}
```

The cursor is a position only. Bob gets his own entry that is older than that position, and
nothing of Alice's.

**Observable result**: two requests return Alice's three entries, newest first, each one time.
The last page has no cursor. Invalid input returns no event data. A cursor of another user gives
no access to that user's entries.

### Journey 3 — A stored event that is not supported stays hidden (US2.4, US3.3)

**Initial state**: the ledger is enabled. Besides two revocations, the ledger holds an occurrence
under Alice's principal with the identifier `consent.grant.created`. This build does not declare
that event. The row stands for any occurrence that is not eligible: written by another build, not
marked owner-visible, or not yet supported by the activity API.

| `id` | `event` | `occurred_at` | `principal` | Eligible for Alice |
|---|---|---|---|---|
| `01a23649-4375-7a3b-8e4f-5a6b7c8d9e0f` | `consent.grant.revoked` | `10:25:00.789000Z` | `alice@example.com` | Yes |
| `01a23646-8140-7d4e-9f5a-6b7c8d9e0f1a` | `consent.grant.created` | `10:22:00.000000Z` | `alice@example.com` | No |
| `01a23640-191b-7c1e-9d2a-3f4b5c6d7e8f` | `consent.grant.revoked` | `10:15:00.123456Z` | `alice@example.com` | Yes |

**Step 1 — 10:30:00: Alice asks for two entries**

```http
GET /api/me/activity?limit=2 HTTP/1.1
Host: broker.example.com
X-Remote-User: alice@example.com

HTTP/1.1 200 OK
Content-Type: application/json

{
  "data": [
    {"id": "01a23649-4375-7a3b-8e4f-5a6b7c8d9e0f", "event": "consent.grant.revoked", "occurred_at": "2026-12-02T10:25:00.789Z", "attributes": {...}},
    {"id": "01a23640-191b-7c1e-9d2a-3f4b5c6d7e8f", "event": "consent.grant.revoked", "occurred_at": "2026-12-02T10:15:00.123456Z", "attributes": {...}}
  ]
}
```

**Observable result**: the page is full with the two revocations. The hidden occurrence used no
page slot, left no gap, and produced no cursor. Nothing in the response shows that it exists.

### Journey 4 — Activity is unavailable while the ledger is off (US4.1)

**Step 1 — Broker configuration (excerpt)**

```yaml
domain_events:
  enabled: false   # the default; rows from an earlier enabled period stay in storage
```

**Step 2 — 10:30:00: Alice reads her activity**

```http
GET /api/me/activity HTTP/1.1
Host: broker.example.com
X-Remote-User: alice@example.com

HTTP/1.1 404 Not Found
Content-Type: application/json

{"error": "not found", "message": "activity is not available"}
```

**Observable result**: Alice gets no event data, although the ledger still holds her revocation
from Journey 1. A client can tell this response from the empty list of US1.3.

### Journey 5 — The recorded name outlives the agent (US1.5)

**Initial state**: the state after Journey 1, Step 2. Operator Olivia (`olivia@example.com`)
administers the broker through `https://admin.broker.example.com`.

**Step 1 — 11:00:00: Olivia renames the agent to Research Assistant**

```http
PUT /api/agents/550e8400-e29b-41d4-a716-446655440000 HTTP/1.1
Host: admin.broker.example.com
X-Remote-User: olivia@example.com
Content-Type: application/json

{"display_name": "Research Assistant", ...}

HTTP/1.1 200 OK
```

**Step 2 — 11:05:00: Olivia deletes the agent**

```http
DELETE /api/agents/550e8400-e29b-41d4-a716-446655440000 HTTP/1.1
Host: admin.broker.example.com
X-Remote-User: olivia@example.com

HTTP/1.1 204 No Content
```

The consent API now answers `404` for this agent. No current name exists anywhere in the broker.

**Step 3 — 11:10:00: Alice reads her activity**

```http
GET /api/me/activity HTTP/1.1
Host: broker.example.com
X-Remote-User: alice@example.com

HTTP/1.1 200 OK
Content-Type: application/json

{
  "data": [
    {
      "id": "01a23640-191b-7c1e-9d2a-3f4b5c6d7e8f",
      "event": "consent.grant.revoked",
      "occurred_at": "2026-12-02T10:15:00.123456Z",
      "attributes": {
        "agent_id": "550e8400-e29b-41d4-a716-446655440000",
        "grant_id": "990e8400-e29b-41d4-a716-446655440020",
        "granted_permission_sets": [...],
        "references": [
          {"type": "agent", "id": "550e8400-e29b-41d4-a716-446655440000", "display_name": "Data Analysis Assistant"},
          {"type": "permission_set", "id": "770e8400-e29b-41d4-a716-446655440001", "display_name": "GitHub Read Access"},
          {"type": "service", "id": "880e8400-e29b-41d4-a716-446655440002", "display_name": "GitHub Production"}
        ]
      }
    }
  ]
}
```

**Observable result**: the entry is the same as in Journey 1, Step 4. Alice reads *Data Analysis
Assistant*, the name at the time of the revocation, not *Research Assistant* and not a bare ID.

## Requirements *(mandatory)*

### Functional Requirements

**Reading**

- **FR-001**: A signed-in user MUST be able to read their own activity through one end-user API
  operation. The operation is read-only and changes no stored data.
- **FR-002**: The operation MUST take the user only from the authenticated request, as the other
  `/api/me` and consent operations do. The request MUST have no input that selects a user. An
  identity sent in a header other than the configured authentication input, or in the body, MUST
  have no effect, and one sent as a query parameter is rejected by FR-021.
- **FR-003**: An activity entry MUST contain exactly: the ID of the stored occurrence, the event
  identifier, the event time as an RFC 3339 UTC timestamp, and the attributes that FR-011 allows
  for that event.
- **FR-004**: An activity response MUST NOT contain the stored attribute document, the principal,
  the actor, the trace ID, the storage time, or any attribute that FR-011 does not allow.
- **FR-005**: Reading activity MUST NOT record a domain event or add a ledger row.

**Ownership**

- **FR-006**: An occurrence belongs to the signed-in user only when its stored principal is equal
  to the broker's current rendering of the authenticated principal. The comparison is exact and
  literal: case-sensitive, without trimming, normalization, or pattern matching. An occurrence
  without a principal belongs to no user. The actor of an occurrence gives no ownership.
- **FR-007**: The broker MUST serve activity only while principals are rendered in a way that this
  feature declares safe for ownership matching: the same principal always gives the same stored
  value, and two different principals never give the same stored value. Such a rendering is an
  Owner-Matchable Principal Policy. The current rendering, which stores the principal unchanged,
  is the only one declared safe. Under any other rendering
  every authenticated activity request MUST get the unavailable response of FR-019 and no event
  data. A change of rendering MUST NOT restore activity until a separate accepted decision defines
  how occurrences stored before the change are matched and how rows written under the new policy
  are kept from being read by an older build on rollback.
- **FR-008**: The ownership condition MUST apply to every page. A cursor MUST NOT carry, replace,
  or widen the identity of the reader.

**Disclosure**

- **FR-009**: An occurrence is eligible for activity only when all of these are true: this build
  declares its event identifier, that declaration marks the event as visible to its owner, and
  the identifier is in the supported activity events of FR-010. An occurrence that fails any
  condition MUST NOT be returned, counted, or revealed by a gap, a short page, or a cursor.
- **FR-010**: The supported activity events are an explicit list owned by the activity feature.
  The list selects events for which FR-011 defines allowed attributes. It MUST NOT make an event
  visible that its declaration does not mark as visible to its owner. In this feature the list
  holds exactly `consent.grant.revoked`.
- **FR-011**: For each supported event, an explicit list names the attributes that an entry can
  contain. For `consent.grant.revoked` the list is:

  | Stored attribute | In the entry | Reason |
  |---|---|---|
  | `agent_id` | Yes | The agent that lost access |
  | `grant_id` | Yes | Identifies the revoked grant |
  | `granted_permission_sets`: `permission_set_id` of each element | Yes | The permission sets that the grant held |
  | `granted_permission_sets`: `granted_capability_ids` of each element | No | The end-user API shows no capability to a user. A later version can add the member (API-004) |
  | `granted_permission_sets`: `included_service_ids` of each element | No | Only occurrences from before the capability model have it. The `service` references name the services |
  | `references`: entries of type `agent`, `permission_set`, or `service`, each with `type`, `id`, `display_name` | Yes | The names at the time of the event (FR-022) |
  | `references_truncated` | No | A client treats an ID without a reference as unnamed in every case |
  | `valid_until`, `updated_at` | No | Grant bookkeeping; no use without the grant |
  | `revoked_at` | No | `occurred_at` is the event time |
  | `refresh_cleanup` | No | Internal diagnostic |
  | Any other attribute | No | Not on the list |

- **FR-012**: An allowed attribute MUST be included only when its stored value has the expected
  form. Each ID is a UUID in canonical lowercase form (36 characters, 8-4-4-4-12, lowercase hex).
  A value with another form MUST be omitted, and the entry MUST still be returned.
- **FR-022**: An entry MUST return the stored Event References of its occurrence as `references`,
  under these rules (ADR `20261202-115313-domain-event-references`, Decision 9):
  - A reference is returned only when its `type` is one that the activity API supports for the
    event, its `id` is a UUID in canonical lowercase form, and its `display_name` is text of at
    most 255 bytes. Other stored members are not returned and do not omit the reference, so a
    member that a later writer adds keeps the recorded name. A reference that fails a condition
    MUST be omitted. The
    other references and the entry MUST still be returned.
  - A returned reference has exactly `type`, `id`, and `display_name`.
  - An entry has at most 64 references. When no reference remains, the entry has no `references`
    member.
  - The broker MUST return the recorded name unchanged. It MUST NOT look up, add, or replace a
    name when activity is read.
  - A reference names an object. It MUST NOT decide ownership, eligibility, or which entries are
    returned.

**Paging**

- **FR-013**: Entries MUST be ordered newest first by event time. Entries with the same event time
  MUST be ordered by ID, descending. The order is total and the same on every request.
- **FR-014**: Every response MUST be bounded. The request can set a limit from 1 to 100, written
  in decimal digits without a sign or leading zeros. The default is 50. A value outside the range,
  not an integer, or not in that spelling (for example `050` or `+5`) MUST be rejected with `400`;
  it MUST NOT be clamped or replaced by the default.
- **FR-015**: A response MUST contain a continuation cursor exactly when at least one older
  eligible entry exists for the user. A page MUST hold the full limit of entries whenever that
  many eligible entries remain.
- **FR-016**: A request with a cursor MUST return the entries that follow the cursor's position in
  the order of FR-013. The position MUST come from stored values, so that paging is exact.
  Entries added or deleted between requests MUST NOT cause an older entry to be
  repeated or skipped.
- **FR-017**: A cursor MUST be opaque to clients and MUST encode a position only. A value that the
  broker cannot read as a cursor MUST be rejected with `400`; it MUST NOT be treated as an absent
  cursor.

**Availability**

- **FR-019**: When the ledger is disabled, every authenticated request MUST return `404` and no
  event data, whether or not occurrences are stored. Availability (`404`) takes precedence over
  query parameter validation (FR-014, FR-017, FR-021); authentication (`401`) still precedes
  `404`. The existing ledger flag controls this; the feature adds no setting. This response is the
  only availability signal: a client asks for activity to learn whether it is offered, and no
  other operation gains an availability member.
- **FR-020**: When the read fails, the operation MUST return the generic `500` error and no
  partial page.

**Request validation**

- **FR-021**: The operation defines the query parameters `limit` and `cursor` only. When activity
  is available, a request with any other query parameter, or with a query string that cannot be
  decoded (for example invalid percent-encoding or a `;` separator), MUST be rejected with `400`
  and no event data. The error for such a request MUST NOT repeat a parameter name or raw query
  content. A request that repeats `limit` or `cursor`, or sends one of them with an empty value,
  MUST be rejected with `400` and no event data, with the error of that parameter (FR-014,
  FR-017). An error MUST NOT repeat a value of the request. When activity is unavailable, FR-019
  and FR-007 take precedence and the request gets `404`.

### Domain Model

```mermaid
erDiagram
    DomainEventOccurrence {
        uuid id PK
        string event
        timestamp occurredAt
        string principal
        json attributes
    }
    ActivityEntry {
        uuid id
        string event
        timestamp occurredAt
        json allowedAttributes
    }
    SupportedActivityEvent {
        string event PK
        list allowedAttributes
    }
    DomainEventOccurrence ||--o| ActivityEntry : "projects to"
    SupportedActivityEvent ||--o{ ActivityEntry : "shapes"
```

Which event identifiers are eligible (FR-009):

```mermaid
flowchart TD
    A["Event identifier"] --> B{Declared in this build?}
    B -- no --> X["Not eligible"]
    B -- yes --> C{Visible to its owner?}
    C -- no --> X
    C -- yes --> D{Supported activity event?}
    D -- no --> X
    D -- yes --> E["Eligible"]
```

One read:

```mermaid
sequenceDiagram
    actor Alice
    participant API as End-user API
    participant Activity as Activity
    participant Ledger as Domain event ledger

    Alice->>API: GET /api/me/activity?limit=2
    API->>Activity: authenticated principal, limit, cursor
    Activity->>Activity: determine eligible event identifiers
    Activity->>Ledger: owner, eligible identifiers, position, limit
    Ledger-->>Activity: stored occurrences, newest first
    Activity->>Activity: keep allowed attributes per event
    Activity-->>API: entries and continuation
    API-->>Alice: 200 OK
```

**Entities**: none new. The Domain Event Occurrence stays immutable; this feature never writes it.

**Value Objects**:

- **Activity Entry**: the owner-facing view of one occurrence: ID, event identifier, event time,
  allowed attributes. It exists only in a response.
- **Supported Activity Event**: one event identifier together with the attributes that an entry
  can contain for it. It narrows what the event's declaration permits and never widens it.
- **Event Reference** (existing term): the type, ID, and recorded display name of one related
  object. An Activity Entry carries the references that FR-022 allows.
- **Activity Cursor**: an opaque position in a user's history, made from the event time and ID of
  the last entry on a page. It holds no identity and no authorization.

**Other terms**:

- **Owner-Matchable Principal Policy**: a rendering of principals that FR-007 declares safe for
  ownership matching. The broker serves activity only under such a policy.

**Domain Events**: none new.

*Add Activity Entry, Supported Activity Event, Activity Cursor, and Owner-Matchable Principal
Policy to the `ARCHITECTURE.md` glossary. Update the Domain Event Ledger entry, which states today
that the ledger has no read.*

### API Requirements

- **API-001**: The end-user API gains one operation, `GET /api/me/activity`. The Admin API does
  not change.
- **API-002**: `api/enduser/openapi.yaml` MUST define the operation before implementation: the
  `limit` and `cursor` parameters, the entry schema with the per-event attribute schema, the
  reference schema with its closed `type` list, the continuation cursor, the `400`, `401`, `404`,
  `500`, and `503` responses, the rejection of undefined query parameters, and examples that agree
  with the journeys above. The `401`, the `503`, and one `400` come from the shared
  authentication of the end-user API, which this feature does not change.
- **API-003**: The change is additive. Existing operations and schemas do not change.
- **API-004**: The contract MUST state how it grows, so that later versions stay compatible:
  - An entry can gain optional members and attributes. A client MUST ignore those it does not
    know.
  - The API can gain event identifiers. A client MUST accept an identifier it does not know, for
    example with a generic entry, and MUST NOT fail.
  - The `type` list of a reference can gain values. A client MUST ignore a reference whose type
    it does not know.
  - A `display_name` is plain text from an operator. A client MUST show it as text, never as
    markup, and MUST select a reference by `type` and `id`, never by position. An ID can have no
    reference.
  - An entry describes the past. It does not state whether a related object still exists. A page
    of entries MUST be enough to show a timeline without a further request. A client gets the
    current state of a related object from that object's own end-user operation, for example
    `GET /api/consent/agents/{agent-id}`, which answers `404` when the agent is gone. It does so
    only for an entry that the user opens or follows, not for each entry of a page.
  - An entry has no logo and no icon. A client shows its own icon for the `type` of a reference.
    The logo of an agent and the icon of a service are current state, and a client reads them in
    the same way.
  - The operation can gain query parameters. A version that does not define a parameter rejects it
    (FR-021).
  - The cursor is opaque. A client MUST discard it when it changes any parameter other than
    `limit`. A later version can bind a cursor to its filter values.
  - An entry has no outcome member in this version. The event identifier gives the meaning of
    `consent.grant.revoked`.
  - `occurred_at` is an instant. The API does not group entries and takes no time zone.
- **API-005**: The contract is confirmed by the maintainer before implementation begins
  (Constitution Principle X). The names in this specification are the proposal.
- **API-006**: The contract MUST serve the planned activity UI without a breaking change. The
  table states what each UI issue needs, what this version provides, and what that issue adds.

  | Issue | Needs from the API | Provided by this version | Added by the issue, additively |
  |---|---|---|---|
  | #527 timeline, states, long histories | A bounded page, a continuation, a stable entry ID, and distinct loading results | `data`, `next_cursor`, `id`; `200` with an empty list, `404` when not offered, `401`, `500`, `503` when authentication is not available; at most 100 entries | Nothing |
  | #528 summaries, details, links | An identifier to key the wording, IDs of related objects for details and links, and a way to show no broken link | `event`; `agent_id`, `grant_id`, permission set IDs; `references` with the IDs and the names of the agent, the permission sets, and the services at the time of the event; no member for current state, including a logo or an icon, which the client reads on demand from the object's own operation (API-004) | Allowed attributes and reference types of later events; an optional capability member of `granted_permission_sets` |
  | #529 grouping by day | Exact instants, a total order, and entry IDs to merge a day across pages | `occurred_at` as a UTC instant; the order of FR-013; `id` | Nothing; the client sets the day boundary |
  | #537 attention state | Entry and related-object IDs to connect an event with current state | `id` and the allowed attributes | An optional attention member; the session events of #531 and #532 |
  | #538 filters | Filters applied before paging, with ownership and eligibility kept | Eligibility before paging (FR-009, FR-015); undefined parameters rejected (FR-021); opaque cursor | Filter parameters; an optional outcome member; cursors bound to filter values |

### Database Requirements

- **DB-001**: The feature adds no migration and changes no table, column, or index.
- **DB-002**: The owner-scoped read MUST be served by the ledger's existing principal history
  index. A further index needs a measured need and its own change.
- **DB-003**: The PostgreSQL read MUST have integration tests for ownership, eligibility, order,
  equal event times, and page boundaries. The tests use the production migrations.

### Security Requirements

- **SR-001**: The read path is deny by default. An occurrence is returned only when the ownership
  rule (FR-006), the rendering rule (FR-007), and the eligibility rule (FR-009) all pass. Any
  check that cannot be completed excludes the occurrence or makes activity unavailable.
- **SR-002**: The declaration of an event is the only authority for owner visibility. Tests MUST
  show that a supported-event entry for an identifier that is unknown or not marked
  owner-visible discloses nothing.
- **SR-003**: Ownership is decided by the broker from the authenticated request and the stored
  principal. No value supplied by the client, including the cursor, takes part in that decision.
- **SR-004**: The response is built from allowed, form-checked values only (FR-011, FR-012). The
  stored attribute document is never copied to the response.
- **SR-005**: The feature adds no stored copy of a principal and no second identity for matching.
  The ledger keeps only the policy-rendered principal (ADR
  `20261118-125900-domain-events-as-typed-log-records`, Decision 7).
- **SR-006**: A test MUST fail when the rendering of principals changes while FR-007 still
  declares activity available.
- **SR-007**: Error responses MUST NOT reveal whether occurrences exist for any user.
- **SR-008**: A display name reaches the response only through a reference that passes FR-022.
  The names are operator-defined labels that the same user can see in the consent API while the
  object exists. The feature adds no other source of names.

### Key Entities

- **Domain Event Occurrence**: one stored event in the ledger. Read by this feature, never
  changed.
- **Activity Entry**: what the owner receives for one occurrence.
- **Supported Activity Event**: the events the activity API serves and the attributes it serves
  for each.
- **Event Reference**: the recorded name of a related object, as the ledger stores it.
- **Activity Cursor**: the position from which the next page continues.

## Success Criteria *(mandatory)*

### Measurable Outcomes

- **SC-001**: A user who revokes a grant finds that revocation in their activity on the first read
  after the revocation, whenever the ledger stored it.
- **SC-002**: Across the acceptance suite, zero responses contain an event of another user, an
  event that is not eligible, or a field outside the documented set.
- **SC-003**: A user with 250 events who reads in pages of 50 receives all 250 in five requests,
  each event one time, newest first, and the fifth response has no continuation cursor.
- **SC-004**: No response contains more than 100 entries, whatever the size of the history.
- **SC-006**: A later feature can serve one more event type by adding one supported activity event
  with its allowed attributes. It needs no change to stored data, ownership, or paging.
- **SC-007**: The feature ships with no schema migration and no new configuration setting.
- **SC-008**: For every entry stored with references, a user reads the same names before and
  after the related objects are renamed or deleted.

## Assumptions

- The ownership rule of FR-006 and FR-007 fulfils the contract that Decision 7 of ADR
  `20261118-125900-domain-events-as-typed-log-records` leaves to the first per-owner reader.
  ADR `20261216-071624-activity-owner-matching-and-pagination` records the rule, and this spec and
  `ARCHITECTURE.md` state it. The accepted ADR does not change.
- Today the broker stores a principal in the ledger unchanged, and no setting alters that. A
  different rendering can arrive only with a code change, and FR-007 then keeps activity
  unavailable until its own decision exists.
- Activity trusts the stability of the authenticated principal to the same degree as grants and
  sessions do. A deployment that reassigns a principal value to another person has that exposure
  for all three.
- One flag controls the capability. Activity is served only while the ledger is enabled, because a
  disabled ledger neither records new events nor deletes old ones.
- `404` is the unavailable response because the path has no variable part: on this operation it
  can only mean that activity is not offered.
- A page limit of 50 by default and 100 at most suits a timeline client. The values are fixed in
  the API contract and are not configurable.
- IDs of agents, grants, permission sets, and services in an entry are IDs that the same user can
  already see through the consent API.
- A grant stores the capabilities that it holds for each permission set (ADR
  `20261127-190555-capability-model`). The end-user API shows no capability to a user, so an
  entry returns no capability ID. The permission set IDs and the `service` references describe
  the access that was removed. A later version can add an optional capability member without a
  breaking change. The maintainer confirms this form with the contract (API-005).
- The broker has one storage option, PostgreSQL (ADR `20261204-150000-postgres-only-storage`).
  Issue #525 asks for the same behavior on both storage options of that time. That requirement
  no longer applies.
- Display names come only from the Event References that the ledger records when an event happens
  (PR #615). This feature neither stores a name nor looks one up when activity is read.
- Occurrences stored before PR #615 have no references and are not backfilled. Their entries carry
  IDs only, and a client shows its own fallback.
- The activity API supports all three reference types of ADR
  `20261202-115313-domain-event-references` for `consent.grant.revoked`: `agent`,
  `permission_set`, and `service`. A type that a later ADR adds is not returned until the
  activity API supports it.
- An entry reports no current state. Whether a related object still exists, and its logo or icon,
  are questions for the consent and session operations, which already answer `404` for an object
  that is gone. The activity page asks them for one entry at a time, when the user opens or
  follows it.
- The ledger records no logo and no icon. A reference keeps exactly the three members of ADR
  `20261202-115313-domain-event-references`, Decision 1. The timeline needs a name and a type
  only.
- The read returns what is stored. An entry can be missing after a failed ledger write and
  disappears when retention deletes it. Activity is a history, not the source of current state.
- The rejection of undefined query parameters (FR-021) applies to this operation only. Other
  end-user operations keep their behavior.
- Outcome, attention state, and filters are not part of this version. API-006 shows that each can
  be added without a breaking change.

### Dependencies

- The domain event ledger of feature `20261118-125900-domain-event-ledger` (PR #467, merged),
  including its principal history order and the owner-visible declaration of
  `consent.grant.revoked`.
- Event References with display-name snapshots (PR #615, merged; ADR
  `20261202-115313-domain-event-references`), which `consent.grant.revoked` records.
- The capability model (ADR `20261127-190555-capability-model`, merged), which sets the stored
  form of `granted_permission_sets` in `consent.grant.revoked`.
- The existing pre-authentication of the end-user API.

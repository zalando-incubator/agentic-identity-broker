# Feature Specification: Activity Timeline Page Behind a Feature Flag

**Feature Branch**: `jb/friendly-archimedes-q4f2ij`

**Feature**: `20261218-162810-activity-timeline-ui`

**Created**: 2026-12-18

**Status**: Draft

**Input**: User description: "domain event ledger user inferface behind feature flag. See https://github.com/zalando-incubator/agentic-identity-broker/issues/527"

Source: [issue #527 — Activity: Add the timeline route and navigation](https://github.com/zalando-incubator/agentic-identity-broker/issues/527).
The feature flag comes from the user description, not from the issue.

The domain event ledger records what happened on a user's account, and `GET /api/me/activity`
lets the user read it. No page shows it. This feature adds the first page: an **Activity** link in
the navigation and a timeline at `/activity` that lists the user's activity, newest first. Each
event appears as a generic entry, because wording for single event types does not exist yet
(issue #528).

The page is off by default. An operator switches it on with a feature flag. The flag changes only
what the web UI shows. The activity API behaves the same with the flag on or off.

## Scope

In scope:

- A feature flag that an operator sets, off by default, and a way for the web UI to learn its
  value.
- The Activity link in the navigation and the `/activity` page.
- A generic timeline entry for every entry that the activity API returns.
- The loading, empty, error, next-page, end-of-history, and not-available states of the page.
- Bounds on requests and on the number of entries that the page keeps.
- A Storybook story for the timeline.

Out of scope, each tracked separately:

| Topic | Issue |
|---|---|
| Wording for single event types, expandable details, and links to related objects | #528 |
| Grouping by day and the time zone of day boundaries | #529 |
| Attention state | #537 |
| Filters by agent, service, grant, time range, or outcome | #538 |
| Recording more event types | #530 to #536, #540 |
| Navigation at narrow widths, translation resources, and a locale setting for the whole web UI | #131 |

Also out of scope: any change to `GET /api/me/activity`, to the ledger, or to what the ledger
records; automatic refresh of an open timeline; an operator view of activity; and a flag that
differs between users.

## Clarifications

### Session 2026-12-18

- Q: Issue #527 has no feature flag, and the activity read path specification says that the `404`
  of `GET /api/me/activity` is the only signal for the Activity link. What does "behind feature
  flag" mean for the page? → A: A UI-only flag. A new broker setting, off by default, shows or
  hides the Activity link and the `/activity` page. The activity API stays as released. The broker
  tells the web UI the flag value through one additive member of the end-user API. This narrows
  Clarification 2 of `specs/20261202-084134-activity-read-path/spec.md` for the web UI only: the
  `404` still tells an API client whether activity is offered, and the web UI reads the flag.

## User Scenarios & Testing *(mandatory)*

Each numbered acceptance scenario requires one corresponding E2E scenario under `tests/e2e/`
(Constitution XIII). Browser scenarios are in `tests/e2e/frontend/` and capture a screenshot of
each meaningful state. US2.2 and US2.3 need no browser.

In every scenario, "the flag is on" means `ui.activity.enabled: true` with
`domain_events.enabled: true`. The browser time zone is UTC and the browser locale is `en-US`.

### User Story 1 - A user sees their activity on a page (Priority: P1)

Alice revoked an agent's access. Later she wants to check what happened on her account. She
selects **Activity** in the navigation and sees a timeline. Her revocation is the newest entry. It
shows when it happened and the names of the agent, the permission set, and the service, as they
were at that time.

**Why this priority**: This is the smallest slice that makes the ledger visible to its owner.
Every later activity feature (#528, #529, #537, #538) changes this page.

**Independent Test**: Start the broker with the flag on, revoke a grant as a user, and open the
web UI as that user. Follow the Activity link and read the entry.

**Acceptance Scenarios**:

1. **US1.1 — Link and timeline entry**: **Given** the flag is on and Alice has revoked her grant
   for *Data Analysis Assistant* at 10:15:00 UTC on December 2, 2026, **When** Alice opens the
   web UI and selects **Activity** in the navigation, **Then** the browser shows `/activity`, the
   Activity link is marked as the current page, and the timeline has exactly one entry. The entry
   shows the title "Consent grant revoked", the time "Dec 2, 2026, 10:15 AM", "Agent: Data
   Analysis Assistant", "Permission set: GitHub Read Access", and "Service: GitHub Production".
   The entry is not a link and has no control.
2. **US1.2 — No activity**: **Given** the flag is on and Alice has no activity, **When** she opens
   `/activity`, **Then** the page shows "No activity yet" with a one-sentence explanation, and no
   entry, no error, and no control to load more.
3. **US1.3 — An entry without recorded names**: **Given** the flag is on and Alice's ledger holds
   one revocation without references, **When** she opens `/activity`, **Then** the entry shows the
   title and the time only. The page shows no empty label and no identifier (UUID).
4. **US1.4 — A name is shown as plain text**: **Given** the flag is on and Alice's ledger holds a
   revocation whose agent reference has the display name
   `<img src=x onerror=alert(1)>Analyst`, **When** she opens `/activity`, **Then** the entry shows
   these exact characters as text, the page creates no image element from the name, and no script
   runs.
5. **US1.5 — Loading**: **Given** the flag is on and the first activity response is delayed,
   **When** Alice opens `/activity`, **Then** the page shows a loading state with the accessible
   status "Loading activity" until the response arrives. It does not show "No activity yet" during
   that time.
6. **US1.6 — Direct address**: **Given** the flag is on and Alice has one revocation, **When**
   she enters the address of `/activity` in a new browser tab, **Then** the page shows the
   timeline with that entry, as in US1.1.

---

### User Story 2 - The page stays hidden until an operator turns it on (Priority: P1)

An operator installs a broker version that contains the Activity page and has the ledger enabled.
Nothing changes for users: there is no Activity link, and the address `/activity` shows the usual
"Page Not Found" page. When the operator is ready, the operator sets the flag. The operator can
unset it again at any time. The flag never changes what the activity API returns, and it deletes
nothing.

**Why this priority**: The page ships before event-specific wording, details, and day grouping
exist. The flag lets the page merge and be evaluated without showing an unfinished view to every
user of a deployment that records events. It has the same priority as User Story 1 because the
user description requires the two together.

**Independent Test**: Start the broker with the ledger enabled and no flag, with a stored
revocation. Open the web UI and read the activity API directly.

**Acceptance Scenarios**:

1. **US2.1 — Off by default**: **Given** `domain_events.enabled: true`, no `ui` setting, and a
   stored revocation for Alice, **When** Alice opens the web UI and then enters the address of
   `/activity`, **Then** the navigation has no Activity link, `/activity` shows the "Page Not
   Found" page, and the browser sends no request to `GET /api/me/activity`.
2. **US2.2 — The activity API works with the flag off**: **Given** the same state, **When** a
   client reads `GET /api/me` and `GET /api/me/activity` as Alice, **Then** `GET /api/me` returns
   `200` with `features.activity` equal to `false`, and `GET /api/me/activity` returns `200` with
   Alice's revocation.
3. **US2.3 — The flag changes only what the web UI is told**: **Given** the flag is on and a
   stored revocation for Alice, **When** a client reads `GET /api/me` and `GET /api/me/activity`
   as Alice, **Then** `GET /api/me` returns `200` with `features.activity` equal to `true`, and
   the activity response has the same members and values as with the flag off.

---

### User Story 3 - A user looks through a long history (Priority: P2)

Alice has many entries. The page shows the newest 25 and a control to load older activity. Each
use of the control adds the next 25 below the entries that she already sees. The page keeps at
most 200 entries, so that a long history does not slow the browser down.

**Why this priority**: Histories grow with each event type that later features record. One page
of entries is already useful, so this story follows the first two.

**Independent Test**: Store more entries than one request returns, open `/activity`, and use the
control until it is no longer offered.

**Acceptance Scenarios**:

1. **US3.1 — Load older activity**: **Given** the flag is on and Alice has 30 revocations,
   **When** she opens `/activity`, **Then** the page shows the 25 newest entries, newest first,
   and the control "Load older activity". **When** she activates the control, **Then** the page
   shows all 30 entries, newest first, each exactly one time. The control is no longer shown, and
   the page shows "No older activity".
2. **US3.2 — One request for one action**: **Given** the same history and a delayed response for
   older activity, **When** Alice activates the control two times before the response arrives,
   **Then** the browser sends exactly one request for older activity, and the page shows each of
   the 30 entries exactly one time.
3. **US3.3 — The page keeps at most 200 entries**: **Given** the flag is on and Alice has 201
   revocations, **When** she activates the control until it is no longer shown, **Then** the page
   shows the 200 newest entries and the text "Showing your 200 most recent events. Older activity
   is not shown." The browser has sent exactly 8 requests to `GET /api/me/activity`.
4. **US3.4 — Keyboard and focus**: **Given** the flag is on and Alice has 30 revocations,
   **When** she moves to the control with the Tab key and activates it with the Enter key,
   **Then** the 25 entries already shown stay in place, keyboard focus is on the first newly
   loaded entry (the 26th), and the page announces "5 older events loaded" as a status message.

---

### User Story 4 - A failure does not lose what the user already sees (Priority: P2)

Sometimes a request fails. Alice sees a clear message and a way to try again. Entries that the
page already shows stay where they are.

**Why this priority**: The page is read-only, so a failure loses no data. A failure that empties
the page or shows a message on the wrong page still makes the timeline unreliable to use.

**Independent Test**: Make single activity requests fail in the browser test and use the retry
control.

**Acceptance Scenarios**:

1. **US4.1 — The first request fails**: **Given** the flag is on, Alice has one revocation, and
   the first activity request returns `500`, **When** she opens `/activity`, **Then** the page
   shows "Activity could not be loaded." and the control "Try again", and no entry. **When** she
   activates "Try again" and the request succeeds, **Then** the page shows the entry.
2. **US4.2 — A request for older activity fails**: **Given** the flag is on, Alice has 30
   revocations, and the request for older activity returns `500`, **When** she activates "Load
   older activity", **Then** the 25 entries stay, and below them the page shows "Older activity
   could not be loaded." and the control "Try again". **When** she activates "Try again" and the
   request succeeds, **Then** the page shows all 30 entries, each exactly one time.
3. **US4.3 — The activity API does not offer activity**: **Given** the flag is on and the
   activity request returns `404`, **When** Alice opens `/activity`, **Then** the page shows
   "Activity is not available." and no entry, no "Try again" control, and no "Page Not Found"
   heading.
4. **US4.4 — A response arrives after the user left the page**: **Given** the flag is on and the
   first activity response is delayed and then fails, **When** Alice opens `/activity` and selects
   **Agent Delegations** before the response arrives, **Then** the delegations page shows no
   activity error and no activity entry.

---

### User Story 5 - The page works at a narrow width and without motion (Priority: P3)

Alice uses a high zoom level. Bob has asked his system to reduce motion. Both can read the
timeline and load older activity.

**Why this priority**: The first four stories already use accessible components. This story
verifies the two conditions that those components do not guarantee by themselves for a new,
growing list.

**Independent Test**: Open `/activity` in a 320 CSS pixel wide viewport, and with the
reduced-motion preference set.

**Acceptance Scenarios**:

1. **US5.1 — Narrow viewport**: **Given** the flag is on, Alice has 30 revocations, and the
   viewport is 320 CSS pixels wide (the same as 400% zoom of a 1280 pixel wide window), **When**
   she opens `/activity` by its address, **Then** the page has no horizontal scrolling, each entry
   shows its title, time, and names without cut-off text, and "Load older activity" is visible
   and works.
2. **US5.2 — Reduced motion**: **Given** the flag is on, Alice has 30 revocations, and the
   browser reports the reduced-motion preference, **When** she opens `/activity` and loads older
   activity, **Then** no animation runs in the timeline, and the loading states are still
   recognizable by their text.

---

### Edge Cases

- The flag is on and the ledger is off: the broker does not start. The startup error names both
  settings (CFG-003).
- The flag is on, but the broker does not offer activity for a reason that no setting controls
  (the principal policy is not owner-matchable): `features.activity` is `false`, and the web UI
  behaves as with the flag off.
- Replicas differ during a rollout: one answers `GET /api/me` with `features.activity` `true`,
  another answers `GET /api/me/activity` with `404`. The page shows "Activity is not available."
  (US4.3).
- `GET /api/me` fails, or its response has no `features` member (an older broker): the web UI
  treats the flag as off.
- An operator changes the flag while a browser has the web UI open: the browser uses the new
  value after its next full page load.
- The activity request returns `401`: the page shows the first-request error state and no entry.
  Sign-in handling is the same as on every other page.
- A request for older activity returns `400` (for example, the broker no longer accepts the
  cursor): the page handles it as any failed request for older activity. A reload of the page
  starts again from the newest entries.
- New activity happens while the page is open: the page does not add it. It appears after a
  reload or the next visit.
- Retention deletes entries while the page is open: entries that the page already shows stay
  until the next reload. Older requests continue from the cursor.
- The activity API returns an event identifier that this web UI version does not know: the page
  shows a generic entry for it, with a title from the identifier (FR-010).
- A reference has a type that the web UI does not know: the entry ignores that reference.
- An entry has several references of one type: the entry shows the plural label and the names in
  alphabetical order, separated by commas.
- A display name is 255 characters long or has no space: the name wraps inside the entry. It does
  not widen the page.
- The last request returns exactly the 25th entry of a history of 25: the response has no cursor,
  the control is not shown, and the page shows "No older activity".
- A response would take the page past 200 entries: the page shows the newest 200 and drops the
  rest of that response.
- A response for older activity has a cursor and no entries: the page adds nothing and keeps the
  control.
- The user leaves `/activity` and returns: the page starts again from the newest entries.
- The viewport is narrower than the width at which the existing navigation is shown: the Activity
  link is hidden with the other links, and `/activity` works by its address. Navigation at narrow
  widths is issue #131.

## Concrete Example Journeys *(mandatory)*

**Shared cast**: Alice (`alice@example.com`, asserted by the SSO proxy as `X-Remote-User`). Agent
*Data Analysis Assistant* (`550e8400-e29b-41d4-a716-446655440000`) and agent *Document Processor*
(`660e8400-e29b-41d4-a716-446655440001`). Permission set *GitHub Read Access*
(`770e8400-e29b-41d4-a716-446655440001`). Service *GitHub Production*
(`880e8400-e29b-41d4-a716-446655440002`). All times are 2026-12-02 UTC. Alice's browser uses the
time zone UTC and the locale `en-US`. All IDs and cursors are synthetic. A cursor is opaque.

The `features` member of `GET /api/me` and the setting `ui.activity.enabled` are proposed here.
Their names become final in `api/enduser/openapi.yaml` and `internal/ports/config.go` during
planning (API-002, CFG-001). The exchanges with `GET /api/me/activity` follow the released
contract (End-User API 2.4.0) and do not change it.

### Journey 1 — Alice finds her revocation on the Activity page (US1.1, US1.6, US2.3)

**Step 1 — Broker configuration (excerpt)**

```yaml
domain_events:
  enabled: true     # the broker records events and serves GET /api/me/activity
ui:
  activity:
    enabled: true   # default false; true shows the Activity link and the /activity page
```

**Step 2 — 10:15:00: Alice revokes her grant for Data Analysis Assistant**

```http
DELETE /api/consent/agents/550e8400-e29b-41d4-a716-446655440000/grants HTTP/1.1
Host: broker.example.com
X-Remote-User: alice@example.com

HTTP/1.1 204 No Content
```

**Step 3 — 10:20:00: Alice opens the web UI, which learns the flag value**

```http
GET /api/me HTTP/1.1
Host: broker.example.com
X-Remote-User: alice@example.com

HTTP/1.1 200 OK
Content-Type: application/json

{
  "data": {
    "principal": "alice@example.com",
    "displayName": "alice@example.com"
  },
  "features": {
    "activity": true
  }
}
```

State A — the delegations page with the Activity link:

![State A: delegations page with the Activity link](wireframes/journey-1-a-navigation.svg)

<details><summary>Wireloom source</summary>

```wireloom
window "Consent Management":
  header:
    row:
      text "Agentic Identity Broker" bold
      spacer
      button "Agent Delegations" primary
      button "Tool Authorizations"
      button "Third-Party Sessions"
      button "Activity" id="nav-activity"
      text "alice@example.com" muted
  panel:
    text "Agent Delegations" bold size=large
    text "No agents have access to your account." muted

annotation "New link, shown only when features.activity is true" target="nav-activity" position=bottom
```

</details>

Action: Alice selects **Activity**.

**Step 4 — 10:20:05: the page requests the newest activity**

```http
GET /api/me/activity?limit=25 HTTP/1.1
Host: broker.example.com
X-Remote-User: alice@example.com

HTTP/1.1 200 OK
Content-Type: application/json
Cache-Control: no-store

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

The generic entry uses `event`, `occurred_at`, and `references` only. It does not read
`agent_id`, `grant_id`, or `granted_permission_sets` (FR-009).

State B — the timeline with one entry:

![State B: timeline with one generic entry](wireframes/journey-1-b-timeline.svg)

<details><summary>Wireloom source</summary>

```wireloom
window "Consent Management":
  header:
    row:
      text "Agentic Identity Broker" bold
      spacer
      button "Agent Delegations"
      button "Tool Authorizations"
      button "Third-Party Sessions"
      button "Activity" primary
      text "alice@example.com" muted
  panel:
    text "Activity" bold size=large
    text "What happened on your account, newest first." muted
    list:
      slot "Consent grant revoked" id="entry":
        text "Dec 2, 2026, 10:15 AM" muted size=small
        text "Agent: Data Analysis Assistant" size=small
        text "Permission set: GitHub Read Access" size=small
        text "Service: GitHub Production" size=small
    text "No older activity" muted size=small

annotation "Title from the event identifier; names from the references" target="entry" position=right
```

</details>

**Observable result**: Alice sees one entry, "Consent grant revoked", dated "Dec 2, 2026,
10:15 AM", with the agent, permission set, and service names from the time of the revocation. The
grant itself no longer exists.

### Journey 2 — The page stays hidden while the flag is off (US2.1, US2.2)

**Step 1 — Broker configuration (excerpt)**

```yaml
domain_events:
  enabled: true     # the broker records events and serves GET /api/me/activity
# no "ui" setting: ui.activity.enabled has its default, false
```

The ledger holds Alice's revocation from Journey 1, Step 2.

**Step 2 — 10:20:00: Alice opens the web UI**

```http
GET /api/me HTTP/1.1
Host: broker.example.com
X-Remote-User: alice@example.com

HTTP/1.1 200 OK
Content-Type: application/json

{
  "data": {
    "principal": "alice@example.com",
    "displayName": "alice@example.com"
  },
  "features": {
    "activity": false
  }
}
```

Action: Alice enters the address `https://broker.example.com/activity`.

State A — no Activity link, and the usual page for an unknown address:

![State A: page not found, no Activity link](wireframes/journey-2-a-hidden.svg)

<details><summary>Wireloom source</summary>

```wireloom
window "Consent Management":
  header:
    row id="nav":
      text "Agentic Identity Broker" bold
      spacer
      button "Agent Delegations"
      button "Tool Authorizations"
      button "Third-Party Sessions"
      text "alice@example.com" muted
  panel:
    text "404" bold size=large
    text "Page Not Found" bold
    text "The page you're looking for doesn't exist or has been moved." muted
    button "Go to Home" primary

annotation "No Activity link" target="nav" position=bottom
```

</details>

The browser sends no request to `GET /api/me/activity`.

**Step 3 — 10:21:00: an API client reads Alice's activity; the flag does not matter**

```http
GET /api/me/activity HTTP/1.1
Host: broker.example.com
X-Remote-User: alice@example.com

HTTP/1.1 200 OK
Content-Type: application/json
Cache-Control: no-store

{
  "data": [
    {
      "id": "01a23640-191b-7c1e-9d2a-3f4b5c6d7e8f",
      "event": "consent.grant.revoked",
      "occurred_at": "2026-12-02T10:15:00.123456Z",
      "attributes": { ... }
    }
  ]
}
```

`attributes` is the same as in Journey 1, Step 4.

**Observable result**: Alice sees no trace of the Activity page. The activity API returns her
revocation as before.

### Journey 3 — Alice loads older activity, and one request fails (US3.1, US3.4, US4.2)

**Cast addition**: Alice has 30 revocations, one each minute from 09:31:00 to 10:00:00. Entry 1
is the newest (10:00:00) and entry 30 is the oldest (09:31:00). The configuration is the same as
in Journey 1.

**Step 1 — 10:20:05: Alice opens `/activity`; the page requests the newest 25 entries**

```http
GET /api/me/activity?limit=25 HTTP/1.1
Host: broker.example.com
X-Remote-User: alice@example.com

HTTP/1.1 200 OK
Content-Type: application/json
Cache-Control: no-store

{
  "data": [
    {"id": "01a23632-5d00-7a00-8000-000000000030", "event": "consent.grant.revoked", "occurred_at": "2026-12-02T10:00:00Z", "attributes": { ... }},
    ...
    {"id": "01a2361c-6480-7a00-8000-000000000006", "event": "consent.grant.revoked", "occurred_at": "2026-12-02T09:36:00Z", "attributes": { ... }}
  ],
  "next_cursor": "AQAGYaP8SMlAAaI2RK5IeyyNPk9aa3yNng"
}
```

The response holds entries 1 to 25. `next_cursor` is present, so the page offers the control.

State A — 25 entries and the control:

![State A: 25 entries and the control to load older activity](wireframes/journey-3-a-first-page.svg)

<details><summary>Wireloom source</summary>

```wireloom
window "Consent Management":
  header:
    row:
      text "Agentic Identity Broker" bold
      spacer
      button "Agent Delegations"
      button "Tool Authorizations"
      button "Third-Party Sessions"
      button "Activity" primary
      text "alice@example.com" muted
  panel:
    text "Activity" bold size=large
    text "What happened on your account, newest first." muted
    list:
      slot "Consent grant revoked":
        text "Dec 2, 2026, 10:00 AM" muted size=small
        text "Agent: Data Analysis Assistant" size=small
      slot "Consent grant revoked":
        text "Dec 2, 2026, 9:59 AM" muted size=small
        text "Agent: Document Processor" size=small
      item "... 22 more entries ..."
      slot "Consent grant revoked":
        text "Dec 2, 2026, 9:36 AM" muted size=small
        text "Agent: Data Analysis Assistant" size=small
    row align=center:
      button "Load older activity" id="more"

annotation "Shown only when the last response has next_cursor" target="more" position=right
```

</details>

Action: Alice moves to **Load older activity** with the Tab key and presses Enter.

**Step 2 — 10:20:20: the request for older activity fails**

```http
GET /api/me/activity?limit=25&cursor=AQAGYaP8SMlAAaI2RK5IeyyNPk9aa3yNng HTTP/1.1
Host: broker.example.com
X-Remote-User: alice@example.com

HTTP/1.1 500 Internal Server Error
Content-Type: application/json
Cache-Control: no-store

{"error": "internal server error", "message": "an unexpected error occurred"}
```

While the request is pending, the control is disabled and shows "Loading older activity". A
second activation sends no request (US3.2).

State B — the entries stay, with an error and a retry control below them:

![State B: entries kept, error for older activity](wireframes/journey-3-b-next-page-error.svg)

<details><summary>Wireloom source</summary>

```wireloom
window "Consent Management":
  header:
    row:
      text "Agentic Identity Broker" bold
      spacer
      button "Agent Delegations"
      button "Tool Authorizations"
      button "Third-Party Sessions"
      button "Activity" primary
      text "alice@example.com" muted
  panel:
    text "Activity" bold size=large
    text "What happened on your account, newest first." muted
    list:
      slot "Consent grant revoked":
        text "Dec 2, 2026, 10:00 AM" muted size=small
        text "Agent: Data Analysis Assistant" size=small
      item "... 23 more entries ..."
      slot "Consent grant revoked":
        text "Dec 2, 2026, 9:36 AM" muted size=small
        text "Agent: Data Analysis Assistant" size=small
    row align=center:
      text "Older activity could not be loaded." accent=danger id="error"
      button "Try again" id="retry"

annotation "The 25 entries stay" target="error" position=left
annotation "Sends the same request again" target="retry" position=right
```

</details>

Action: Alice activates **Try again**.

**Step 3 — 10:20:30: the same request succeeds**

```http
GET /api/me/activity?limit=25&cursor=AQAGYaP8SMlAAaI2RK5IeyyNPk9aa3yNng HTTP/1.1
Host: broker.example.com
X-Remote-User: alice@example.com

HTTP/1.1 200 OK
Content-Type: application/json
Cache-Control: no-store

{
  "data": [
    {"id": "01a2361b-7a20-7a00-8000-000000000005", "event": "consent.grant.revoked", "occurred_at": "2026-12-02T09:35:00Z", "attributes": { ... }},
    ...
    {"id": "01a23617-d0a0-7a00-8000-000000000001", "event": "consent.grant.revoked", "occurred_at": "2026-12-02T09:31:00Z", "attributes": { ... }}
  ]
}
```

The response holds entries 26 to 30 and no `next_cursor`.

State C — all 30 entries, end of the history:

![State C: all entries, no older activity](wireframes/journey-3-c-end.svg)

<details><summary>Wireloom source</summary>

```wireloom
window "Consent Management":
  header:
    row:
      text "Agentic Identity Broker" bold
      spacer
      button "Agent Delegations"
      button "Tool Authorizations"
      button "Third-Party Sessions"
      button "Activity" primary
      text "alice@example.com" muted
  panel:
    text "Activity" bold size=large
    text "What happened on your account, newest first." muted
    list:
      slot "Consent grant revoked":
        text "Dec 2, 2026, 10:00 AM" muted size=small
        text "Agent: Data Analysis Assistant" size=small
      item "... 24 more entries ..."
      slot "Consent grant revoked" active id="first-new":
        text "Dec 2, 2026, 9:35 AM" muted size=small
        text "Agent: Data Analysis Assistant" size=small
      item "... 3 more entries ..."
      slot "Consent grant revoked":
        text "Dec 2, 2026, 9:31 AM" muted size=small
        text "Agent: Document Processor" size=small
    text "No older activity" muted size=small

annotation "Entry 26: keyboard focus moves here; status: 5 older events loaded" target="first-new" position=right
```

</details>

**Observable result**: Alice sees all 30 entries, newest first, each one time. The failed request
removed nothing, and the retry added entries 26 to 30 below entry 25.

**Variant (US3.3)**: with 201 revocations, the eighth response brings the page to 200 entries and
still has a `next_cursor`. The page does not offer the control. It shows the limit text:

![Variant: the page keeps at most 200 entries](wireframes/journey-3-d-limit.svg)

<details><summary>Wireloom source</summary>

```wireloom
window "Consent Management":
  header:
    row:
      text "Agentic Identity Broker" bold
      spacer
      button "Agent Delegations"
      button "Tool Authorizations"
      button "Third-Party Sessions"
      button "Activity" primary
      text "alice@example.com" muted
  panel:
    text "Activity" bold size=large
    text "What happened on your account, newest first." muted
    list:
      slot "Consent grant revoked":
        text "Dec 2, 2026, 10:00 AM" muted size=small
        text "Agent: Data Analysis Assistant" size=small
      item "... 199 more entries ..."
    text "Showing your 200 most recent events. Older activity is not shown." muted size=small id="limit"

annotation "No control and no further request" target="limit" position=bottom
```

</details>

### Journey 4 — Nothing to show: no activity, and a failed first request (US1.2, US4.1)

The configuration is the same as in Journey 1.

**Step 1 — Alice has no activity and opens `/activity`**

```http
GET /api/me/activity?limit=25 HTTP/1.1
Host: broker.example.com
X-Remote-User: alice@example.com

HTTP/1.1 200 OK
Content-Type: application/json
Cache-Control: no-store

{"data": []}
```

State A — the empty state:

![State A: no activity yet](wireframes/journey-4-a-empty.svg)

<details><summary>Wireloom source</summary>

```wireloom
window "Consent Management":
  header:
    row:
      text "Agentic Identity Broker" bold
      spacer
      button "Agent Delegations"
      button "Tool Authorizations"
      button "Third-Party Sessions"
      button "Activity" primary
      text "alice@example.com" muted
  panel:
    text "Activity" bold size=large
    text "What happened on your account, newest first." muted
    panel:
      text "No activity yet" bold
      text "Changes to the access that you gave to agents appear here." muted
```

</details>

**Step 2 — Another time, the first request fails**

```http
GET /api/me/activity?limit=25 HTTP/1.1
Host: broker.example.com
X-Remote-User: alice@example.com

HTTP/1.1 500 Internal Server Error
Content-Type: application/json
Cache-Control: no-store

{"error": "internal server error", "message": "an unexpected error occurred"}
```

State B — the error state:

![State B: activity could not be loaded](wireframes/journey-4-b-error.svg)

<details><summary>Wireloom source</summary>

```wireloom
window "Consent Management":
  header:
    row:
      text "Agentic Identity Broker" bold
      spacer
      button "Agent Delegations"
      button "Tool Authorizations"
      button "Third-Party Sessions"
      button "Activity" primary
      text "alice@example.com" muted
  panel:
    text "Activity" bold size=large
    text "What happened on your account, newest first." muted
    panel:
      text "Activity could not be loaded." accent=danger
      button "Try again" primary id="retry"

annotation "Sends GET /api/me/activity?limit=25 again" target="retry" position=right
```

</details>

Action: Alice activates **Try again**. The request succeeds, and the page shows the timeline or
the empty state.

**Observable result**: Alice can tell "nothing happened" (State A) from "the page could not load"
(State B). She never sees an empty timeline without an explanation.

## Requirements *(mandatory)*

### Functional Requirements

**Feature flag**

- **FR-001**: The broker MUST have a setting that switches the Activity page of the web UI on. Its
  default MUST be off.
- **FR-002**: The broker MUST tell the web UI, for an authenticated request, whether the web UI
  offers the Activity page. The value MUST be true only when the setting is on and the broker
  offers activity under the rule of `GET /api/me/activity` (the ledger is enabled and the
  principal policy is owner-matchable).
- **FR-003**: The setting MUST NOT change any response of `GET /api/me/activity`, what the ledger
  records, or what retention deletes.
- **FR-004**: When the value of FR-002 is false, absent, or cannot be read, the web UI MUST show
  no Activity link, MUST show the existing "Page Not Found" page at `/activity`, and MUST NOT send
  a request to `GET /api/me/activity`.
- **FR-005**: Until the web UI knows the value of FR-002, it MUST show no Activity link and MUST
  NOT show the timeline or the "Page Not Found" page at `/activity`. It shows the loading state
  of the web UI instead.

**Navigation and page**

- **FR-006**: When the value of FR-002 is true, the navigation MUST have the link "Activity"
  after "Third-Party Sessions". The link MUST lead to `/activity` and MUST be marked as the
  current page there, as the other links are.
- **FR-007**: The page at `/activity` MUST work when the user enters its address directly or
  reloads it.
- **FR-008**: The page MUST read activity only from `GET /api/me/activity`. It MUST NOT call
  another operation to complete an entry, and it MUST NOT send a parameter that selects a user.

**Generic timeline entry**

- **FR-009**: The page MUST show one generic entry for each entry of a response, in response
  order (newest first). The generic entry MUST use only `id`, `event`, `occurred_at`, and
  `attributes.references`. It MUST NOT show another attribute, an identifier of an object, or the
  raw content of a response.
- **FR-010**: The entry title MUST come from the event identifier by one rule for all events:
  replace each `.` and `_` with a space and write the first letter in upper case
  (`consent.grant.revoked` becomes "Consent grant revoked"). An event identifier that the web UI
  does not know MUST get the same generic entry. The page MUST NOT fail or drop it.
- **FR-011**: The entry MUST show the event time as date and time to the minute, in the locale
  and time zone of the browser. The exact instant MUST be available to assistive technology and
  programs in a machine-readable form.
- **FR-012**: The entry MUST show the display names of its references, grouped by type in the
  order agent, permission set, service, each group with a label in singular or plural ("Agent",
  "Permission set", "Service"). Names in a group MUST be in alphabetical order. A group without a
  reference MUST NOT be shown. A reference of an unknown type MUST be ignored.
- **FR-013**: The page MUST show a display name as plain text only.
- **FR-014**: A generic entry MUST NOT be a link and MUST NOT have a control. Links and details
  are issue #528.

**States**

- **FR-015**: While the first request is pending, the page MUST show a loading state with the
  accessible status "Loading activity".
- **FR-016**: When the first response has no entry, the page MUST show "No activity yet" and one
  sentence that says what appears on the page.
- **FR-017**: When the first request fails, the page MUST show "Activity could not be loaded."
  and the control "Try again", which sends the first request again. The page MUST NOT show an
  error detail from the response.
- **FR-018**: When the activity request returns `404`, the page MUST show "Activity is not
  available." without a retry control.
- **FR-019**: When the last response has a continuation cursor and the page has fewer entries
  than the limit of FR-024, the page MUST show the control "Load older activity" below the
  entries. Otherwise the page MUST NOT show it.
- **FR-020**: While a request for older activity is pending, the entries MUST stay, and the
  control MUST be disabled and MUST show "Loading older activity".
- **FR-021**: When a request for older activity fails, the entries MUST stay in place, and the
  page MUST show "Older activity could not be loaded." and the control "Try again" where the load
  control was. "Try again" MUST send the same request again.
- **FR-022**: When the last response has no continuation cursor and the page shows at least one
  entry, the page MUST show "No older activity" below the entries.

**Bounds**

- **FR-023**: Each request MUST ask for at most 25 entries. One user action (opening the page,
  "Load older activity", or "Try again") MUST send at most one request. The page MUST NOT send a
  request without a user action, and at most one activity request MUST be pending at a time.
- **FR-024**: The page MUST keep at most 200 entries. When it reaches 200 and older entries
  exist, it MUST show "Showing your 200 most recent events. Older activity is not shown." and
  MUST NOT offer or send a further request.
- **FR-025**: The page MUST add older entries below the existing ones without drawing the
  existing entries again: the existing entries keep their position, and the scroll position does
  not jump.
- **FR-026**: The page MUST ignore a response that arrives after the user left `/activity` or
  after a newer request replaced it. Such a response MUST NOT add an entry or show a message.
- **FR-027**: Each visit of `/activity` MUST start from the newest entries. The web UI MUST NOT
  keep activity entries or cursors after the user leaves the page.

**Documentation and developer preview**

- **FR-028**: A Storybook story MUST show the timeline, without a network request, in each of
  these states: loading; no activity; entries (with references, without references, with several
  references of one type, and with an unknown event identifier); loading older activity; failed
  request for older activity; failed first request; limit reached; end of history; and not
  available. Each state MUST pass the accessibility check of Storybook.
- **FR-029**: The end-user documentation MUST describe the Activity page and state that an
  operator must switch it on. The configuration reference MUST describe the setting (CFG-004).

### Domain Model *(if applicable - document before API or database design)*

The feature adds no stored entity, aggregate, or domain event. It reads Activity Entries (an
existing term) and adds presentation terms and one setting.

**Timeline states**:

```mermaid
stateDiagram-v2
    [*] --> Hidden: flag value false or unknown
    [*] --> Loading: flag value true and page opened
    Hidden --> [*]
    Loading --> Empty: first response has no entry
    Loading --> Entries: first response has entries
    Loading --> Failed: first request fails
    Loading --> NotAvailable: response is 404
    Failed --> Loading: Try again
    Entries --> LoadingOlder: Load older activity
    LoadingOlder --> Entries: response adds entries
    LoadingOlder --> OlderFailed: request fails
    OlderFailed --> LoadingOlder: Try again
    Entries --> EndOfHistory: no cursor
    Entries --> LimitReached: 200 entries and a cursor
```

**Flag flow**:

```mermaid
sequenceDiagram
    actor Operator
    actor Alice
    participant WebUI as Web UI
    participant Broker

    Operator->>Broker: sets ui.activity.enabled true and restarts
    Alice->>WebUI: opens any page
    WebUI->>Broker: GET /api/me
    Broker-->>WebUI: 200 with features.activity true
    WebUI-->>Alice: navigation with the Activity link
    Alice->>WebUI: selects Activity
    WebUI->>Broker: GET /api/me/activity?limit=25
    Broker-->>WebUI: 200 with entries and an optional next_cursor
    WebUI-->>Alice: timeline
```

**Terms** (to be added to the `ARCHITECTURE.md` glossary):

- **Activity Page Flag**: The operator setting that switches the Activity page of the web UI on.
  It is a presentation switch. It is not an access control, and it does not change the activity
  API or the ledger.
- **Activity Timeline**: The page at `/activity` that lists the signed-in user's Activity
  Entries, newest first.
- **Generic Timeline Entry**: The presentation of an Activity Entry that needs no knowledge of
  its event: a title from the event identifier, the event time, and the names from its Event
  References. It is the fallback for every event that has no wording of its own.

### Configuration Requirements *(if applicable - document before implementation)*

**Configuration Parameters**:

- **`ui.activity.enabled`**: Boolean. Switches the Activity link and the `/activity` page of the
  web UI on. Default `false`. Environment variable `IDENTITY_BROKER_UI_ACTIVITY_ENABLED`, CLI flag
  `--ui.activity.enabled`. Example: `true`.

**Requirements**:

- **CFG-001**: The setting MUST be part of the broker configuration in `internal/ports/config.go`
  and MUST support the configuration file, the environment variable, and the CLI flag, with the
  existing precedence.
- **CFG-002**: A change of the setting MUST take effect at the next broker start. No runtime
  change is required.
- **CFG-003**: The broker MUST refuse to start when `ui.activity.enabled` is `true` and
  `domain_events.enabled` is `false`. The error MUST name both settings.
- **CFG-004**: `docs/configuration.md`, the example configuration, and the Helm chart
  (`values.yaml`, the configuration template, and the chart README if it lists parameters) MUST
  have the setting with its default.
- **CFG-005**: The setting is a feature flag for the period in which the Activity page is
  incomplete. Its documentation MUST say that a later release can change the default or remove
  the setting.

**Example YAML Configuration**:

```yaml
domain_events:
  enabled: true     # required for the Activity page; the broker refuses to start without it
ui:
  activity:
    enabled: true   # default false; shows the Activity link and the /activity page
```

**Configuration Location**: Added to `examples/config/domain-events.yaml`, which
`examples/config/README.md` already references.

### API Requirements *(if applicable - design before database)*

- **API-001**: `GET /api/me` MUST gain an object member `features` beside `data`, with the
  boolean member `activity`. The member MUST be present in every `200` response of a broker with
  this feature. Its value follows FR-002.
- **API-002**: The change MUST be defined in `api/enduser/openapi.yaml` before implementation, as
  an additive change (End-User API 2.5.0), with examples for `true` and `false`. The description
  MUST state that the member tells the web UI what to show, that it grants no access, and that a
  client treats an absent member as `false`.
- **API-003**: `GET /api/me/activity` and its schemas MUST NOT change. Its `404` remains the
  signal for an API client. The description of `features.activity` MUST state how the two differ.
- **API-004**: `features` MUST be able to gain members later. A client MUST ignore members that
  it does not know.
- **API-005**: The feature MUST NOT add an operation and MUST NOT change the Admin API.
- **API-006**: The stakeholder MUST confirm the names `features` and `activity` before
  implementation starts (Constitution X).
- **API-007**: `ARCHITECTURE.md` MUST record the flag, the `features` member, and the rule that a
  feature flag of the web UI is reported through this member. Planning decides whether this rule
  needs an ADR.

### Security Requirements *(mandatory for security-critical features)*

- **SR-001**: The flag is not a security control. Access to activity MUST stay protected by the
  rules of `GET /api/me/activity` alone, with the flag on or off. No requirement of this feature
  relies on the flag to keep data from a user.
- **SR-002**: The page MUST fail closed on the flag: an absent or unreadable value means off
  (FR-004).
- **SR-003**: The page MUST show operator-defined and stored text (display names, event
  identifiers) as plain text. It MUST NOT interpret such text as markup, a link, or a style.
- **SR-004**: The web UI MUST NOT write activity entries, cursors, or display names to persistent
  browser storage, to its response cache, to the address of the page, or to the browser console.
- **SR-005**: The page MUST NOT send activity data to another origin and MUST NOT load a resource
  from another origin.
- **SR-006**: The page MUST show a generic message for a failed request. It MUST NOT show the
  body of an error response.
- **SR-007**: `features.activity` MUST be the same for every authenticated user of a deployment.
  It MUST NOT reveal whether a user has activity.

### Frontend/Design System Requirements *(if applicable - document before implementation)*

**Design System Compliance**:

- All components of this feature MUST use the design system in `web/src/design-system/`.
- Documentation entrypoint: [web/src/design-system/docs/INDEX.md](../../web/src/design-system/docs/INDEX.md)
- Before implementation, review:
  - [DECISION_TREES.md](../../web/src/design-system/docs/DECISION_TREES.md) for variant selection
  - [COMPONENT_PAIRING_GUIDE.md](../../web/src/design-system/docs/COMPONENT_PAIRING_GUIDE.md) for composition patterns
  - [COMMON_MISTAKES.md](../../web/src/design-system/docs/COMMON_MISTAKES.md) to avoid anti-patterns

**Component Classification**:

- **Application-Specific Components**: the activity page, the timeline, the generic timeline
  entry, and the control area below the entries.
  - Location: `web/src/components/activity/` and `web/src/pages/`
  - They MUST use design system primitives for the button, the loading placeholder, the empty
    state, and the error message.
- **Universal Components**: none. The timeline depends on the activity API and stays outside the
  design system.

**Requirements**:

- **FE-001**: The Storybook story of FR-028 MUST be next to the timeline component. Storybook
  MUST find and build it. The feature extends the story discovery for this purpose and does not
  move the timeline into the design system.
- **FE-002**: The components MUST use semantic design tokens only, in the single light theme.
- **FE-003**: The timeline MUST be a list in the page structure, with one list item for each
  entry, under a page heading "Activity". Each entry title MUST be exposed as text that
  assistive technology can reach from the list.
- **FE-004**: All controls MUST work with the keyboard and MUST have a visible focus indicator.
- **FE-005**: After older entries are added, keyboard focus MUST be on the first newly added
  entry. After a failed request for older activity, focus MUST be on "Try again". Focus MUST
  never move to the start of the page because of a load.
- **FE-006**: The page MUST announce results and failures to assistive technology without moving
  focus for the announcement: "N older events loaded" as a status message, and failures as an
  alert.
- **FE-007**: The page MUST have no horizontal scrolling at a viewport width of 320 CSS pixels,
  and text MUST wrap inside an entry.
- **FE-008**: With the reduced-motion preference, the timeline MUST run no animation. No state
  MUST be recognizable only by motion or only by color.
- **FE-009**: Text and controls MUST meet WCAG 2.1 AA contrast (4.5:1 for text, 3:1 for UI
  components).
- **FE-010**: User-facing text of this feature is English, as in the rest of the web UI. Dates
  and times use the browser locale.

### Key Entities *(include if feature involves data)*

- **Activity Entry** (existing): one event of the signed-in user as the activity API returns it.
  This feature reads its ID, event identifier, event time, and Event References.
- **Event Reference** (existing): the type, ID, and recorded display name of a related agent,
  permission set, or service.
- **Activity Page Flag** (new): one boolean for a deployment. It has no relation to a user or to
  stored data.

## Success Criteria *(mandatory)*

### Measurable Outcomes

- **SC-001**: With the flag on, a signed-in user reaches their newest activity entry from any
  page of the web UI with one selection, and sees the first entries within 2 seconds on a normal
  connection.
- **SC-002**: With the default configuration, 0 elements of the web UI lead to the Activity page,
  and the web UI sends 0 activity requests.
- **SC-003**: Switching the flag changes 0 responses of the activity API and 0 stored records.
- **SC-004**: 100% of the entries that the activity API returns appear as a readable entry with a
  title and a time. No entry is blank, and no entry shows only an identifier.
- **SC-005**: For a history of any length, the page shows at most 200 entries and sends at most
  one activity request for each user action.
- **SC-006**: After a failed request for older activity, 100% of the entries already shown stay
  on the page, and one action continues from the same position.
- **SC-007**: A user can do every task of the page with the keyboard only, and at a viewport
  width of 320 CSS pixels without horizontal scrolling. The automated accessibility check reports
  0 violations for every state of the story.

## Assumptions

- **Flag location and name**: The setting is `ui.activity.enabled`, and the web UI reads its
  effect from a new `features.activity` member of `GET /api/me`. `GET /api/me` is the request
  that the web UI already sends on every page. Planning can change the names; the behavior in
  FR-001 to FR-005 is fixed.
- **Flag and ledger**: The flag needs the ledger. The broker refuses to start with the flag on
  and the ledger off, as it does for other settings that depend on each other. The alternative,
  a flag that silently has no effect, was rejected because an operator would not see the mistake.
- **Flag lifetime**: The flag is temporary. A later feature (expected with issue #528) decides
  whether the default changes or the setting is removed.
- **Page size and limit**: 25 entries per request and at most 200 entries on the page. With one
  recorded event type and 90 days of default retention, 200 entries cover the full history of
  nearly every user. A user with more cannot reach older entries on this page until filters
  exist (issue #538). The activity API still returns them.
- **Append model**: Older entries are added below the existing ones ("Load older activity"), not
  shown as separate numbered pages. Issue #529 groups a day across requests, which needs one
  growing list.
- **Generic entry content**: The generic entry reads only the Event References, because they
  have the same form for every event. It does not read event-specific attributes such as
  `agent_id`. An entry without references therefore shows a title and a time only.
- **Title rule**: The title comes from the event identifier by a text rule. It is English only
  and is the fallback that issue #528 keeps.
- **Time display**: The entry shows the event time in the time zone and locale of the browser.
  Issue #529 decides the time zone of day boundaries and can change this.
- **No automatic refresh**: An open timeline does not change by itself. A reload shows new
  activity.
- **Narrow navigation**: The existing navigation is hidden below a width threshold and has no
  replacement there. This feature adds the Activity link to the existing navigation and does not
  add navigation for narrow widths (issue #131). The page itself works at 320 CSS pixels.
- **E2E means**: Browser tests make single activity requests slow or failing by intercepting
  them in the browser, as existing browser tests do. They store many entries directly in the
  ledger with the existing test helper.
- **Dependencies**: `GET /api/me/activity` (issue #526, End-User API 2.4.0) and the domain event
  ledger are merged. This feature needs no other open issue.

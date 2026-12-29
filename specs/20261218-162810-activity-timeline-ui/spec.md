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

The page is off by default. Each user switches it on for their own browser, at any time, with a
query parameter: `feature.activity=on`. The browser keeps the choice until the user switches it
off with `feature.activity=off`. The flag lives only in the browser. It changes only what the web
UI shows. The broker, its configuration, and its API do not change.

## Scope

In scope:

- A feature flag in the browser, off by default, that each user switches with the query
  parameter `feature.activity`.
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

Also out of scope: any change to the broker, its configuration, the Helm chart, or an API; a flag
that an operator sets for a deployment; a flag that follows a user's account to another browser
or device; a page or control in the web UI that lists or switches flags; automatic refresh of an
open timeline; and an operator view of activity.

## Clarifications

### Session 2026-12-18

- Q: Issue #527 has no feature flag, and the activity read path specification says that the `404`
  of `GET /api/me/activity` is the only signal for the Activity link. What does "behind feature
  flag" mean for the page? → A: A UI-only flag that does not change the activity API. The first
  answer also chose an operator setting that the broker reports through the end-user API. The
  next answer supersedes that part.
- Q: Should the per-user query-parameter flag replace the operator setting (`ui.activity.enabled`
  plus the `features.activity` member of `GET /api/me`), or be added on top of it? → A: Replace
  it. The flag lives only in the browser. The feature adds no broker setting, no Helm change, and
  no API change.
- Q: After a user switches the Activity page on with the query parameter, how long should it stay
  on for that user? → A: Until the user switches it off. The browser keeps the choice across
  reloads, tabs, and later visits. The choice belongs to that browser, not to the account on
  other devices.
- Q: What should the query parameter look like that switches the Activity page on and off? → A:
  `feature.activity=on` and `feature.activity=off`. One parameter for each feature, with the
  prefix `feature.` and an explicit value.
- Q: When a user has switched the flag on but the deployment does not offer activity (the activity
  API answers `404`), what should the web UI show? → A: The Activity link depends on the flag
  alone. The page then shows "Activity is not available." The web UI sends no activity request
  before the user opens the page. While the flag exists, this replaces Clarification 2 of
  `specs/20261202-084134-activity-read-path/spec.md` (the `404` decides whether the link is
  shown) for the web UI. The `404` still tells an API client whether activity is offered.

## User Scenarios & Testing *(mandatory)*

Each numbered acceptance scenario requires one corresponding E2E scenario in
`tests/e2e/frontend/` (Constitution XIII). Each scenario captures a screenshot of each meaningful
state.

In every scenario, "the flag is on" means that the user has opened the web UI with
`feature.activity=on` in this browser before, and has not switched it off. Unless a scenario says
otherwise, the broker runs with `domain_events.enabled: true`. The browser time zone is UTC and
the browser locale is `en-US`.

### User Story 1 - A user sees their activity on a page (Priority: P1)

Alice revoked an agent's access. Later she wants to check what happened on her account. She
selects **Activity** in the navigation and sees a timeline. Her revocation is the newest entry. It
shows when it happened and the names of the agent, the permission set, and the service, as they
were at that time.

**Why this priority**: This is the smallest slice that makes the ledger visible to its owner.
Every later activity feature (#528, #529, #537, #538) changes this page.

**Independent Test**: Start the broker with the ledger enabled and revoke a grant as a user. Open
the web UI as that user with `feature.activity=on`, follow the Activity link, and read the entry.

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

### User Story 2 - The page stays hidden until a user switches it on (Priority: P1)

A broker version that contains the Activity page is installed. Nothing changes for users: there
is no Activity link, and the address `/activity` shows the usual "Page Not Found" page. Alice
wants to try the page. She opens the web UI one time with `feature.activity=on` in the address.
The Activity link appears at once and stays in her browser on later visits. Bob, who did not do
this, sees no change. Alice can switch the page off again with `feature.activity=off`. Nobody
restarts or reconfigures the broker.

**Why this priority**: The page ships before event-specific wording, details, and day grouping
exist. The flag lets the page merge and lets single users evaluate it, without showing an
unfinished view to every user. It has the same priority as User Story 1 because the user
description requires the two together.

**Independent Test**: Open the web UI in a new browser profile without the parameter, then with
`feature.activity=on`, then with `feature.activity=off`, and observe the navigation and
`/activity` each time.

**Acceptance Scenarios**:

1. **US2.1 — Off by default**: **Given** Alice has a stored revocation and has never used the
   parameter in this browser, **When** she opens the web UI and then enters the address of
   `/activity`, **Then** the navigation has no Activity link, `/activity` shows the "Page Not
   Found" page, and the browser sends no request to `GET /api/me/activity`.
2. **US2.2 — Switch on with the parameter**: **Given** the same state, **When** Alice opens
   `/delegations?feature.activity=on&ref=mail`, **Then** the delegations page shows the Activity
   link without a further page load, the address is `/delegations?ref=mail`, and the Back button
   of the browser does not return to an address with the parameter. **When** she selects
   **Activity**, **Then** the timeline shows her revocation.
3. **US2.3 — The choice stays**: **Given** Alice has switched the flag on, **When** she closes
   the tab, opens a new tab in the same browser, and opens the web UI without the parameter,
   **Then** the navigation has the Activity link, and `/activity` shows the timeline.
4. **US2.4 — Switch off with the parameter**: **Given** the flag is on, **When** Alice opens
   `/activity?feature.activity=off`, **Then** the page shows "Page Not Found", the navigation has
   no Activity link, the address is `/activity`, and the browser sends no request to
   `GET /api/me/activity`. **When** she reloads the page, **Then** it shows the same.
5. **US2.5 — One user's choice does not change another user's browser**: **Given** Alice has
   switched the flag on in her browser, **When** Bob opens the web UI in his browser, **Then**
   Bob's navigation has no Activity link, and `/activity` shows "Page Not Found" for him.
6. **US2.6 — Other values change nothing**: **Given** Alice has never used the parameter in this
   browser, **When** she opens `/delegations?feature.activity=yes`, then
   `/delegations?feature.activity=ON`, then
   `/delegations?feature.activity=on&feature.activity=off`, and then
   `/delegations?feature.other=on`, **Then** after each address the navigation has no Activity
   link. **Given** the flag is on, **When** she opens the same four addresses, **Then** after each
   address the navigation has the Activity link.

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
page already shows stay where they are. When the deployment does not record activity, the page
says so.

**Why this priority**: The page is read-only, so a failure loses no data. A failure that empties
the page or shows a message on the wrong page still makes the timeline unreliable to use.

**Independent Test**: Make single activity requests fail in the browser test and use the retry
control. Start a broker with the ledger off and open `/activity` with the flag on.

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
3. **US4.3 — The deployment does not offer activity**: **Given** the broker runs with
   `domain_events.enabled: false` and the flag is on, **When** Alice opens the web UI and selects
   **Activity**, **Then** the navigation has the Activity link, and the page shows "Activity is
   not available." with no entry, no "Try again" control, and no "Page Not Found" heading. The
   browser has sent exactly one request to `GET /api/me/activity`, after she selected the link.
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

**Independent Test**: Open `/activity` in a 320 and in a 1024 CSS pixel wide viewport, and with
the reduced-motion preference set.

**Acceptance Scenarios**:

1. **US5.1 — Narrow viewport**: **Given** the flag is on, Alice has 30 revocations, and the
   viewport is 320 CSS pixels wide (the same as 400% zoom of a 1280 pixel wide window), **When**
   she opens `/activity` by its address, **Then** the page has no horizontal scrolling, each entry
   shows its title, time, and names without cut-off text, and "Load older activity" is visible
   and works. **When** the viewport is 1024 CSS pixels wide, **Then** the navigation shows the
   Activity link, and the page has no horizontal scrolling.
2. **US5.2 — Reduced motion**: **Given** the flag is on, Alice has 30 revocations, and the
   browser reports the reduced-motion preference, **When** she opens `/activity` and loads older
   activity, **Then** no animation runs in the timeline, and the loading states are still
   recognizable by their text.

---

### Edge Cases

- The flag is on and the deployment does not offer activity (the ledger is off, which is the
  broker default): the Activity link is shown, and the page shows "Activity is not available."
  (US4.3).
- The browser cannot keep the choice (storage is blocked or full): the flag stays off, and the
  web UI shows no error.
- The stored text is not exactly the text that the web UI writes for "on" (for example, after a
  manual edit): the flag is off.
- The user clears the browser data, or uses a private window or another browser profile: the
  flag is off there.
- Several people use one browser profile: the flag applies to all of them. It holds no personal
  data. The broker gives each person only their own activity, but an open page keeps the entries
  that it shows until the next action or page load. The end-user documentation tells people who
  share a browser to close the page.
- Somebody sends Alice a link with `feature.activity=on` or `feature.activity=off`: her browser
  applies it. The flag gives access to nothing that she could not read before (SR-001).
- Two tabs are open, and the user switches the flag in one tab: the other tab uses the new value
  after its next full page load.
- The parameter is in an address that also has other parameters, for example the
  `session_token` of a consent page: the web UI removes only `feature.activity`. The other
  parameters, the path, and the fragment stay as they are.
- The parameter is in the address of a broker endpoint that is not a page of the web UI: nothing
  reads it. Only pages of the web UI apply the parameter.
- The parameter has the value of the current choice (for example `on` while the flag is on): the
  choice stays, and the web UI removes the parameter.
- The first request or a request for older activity returns `401`: the page shows the first-request
  error state and no entry. After a `401` the page does not know who is signed in, so it removes the
  entries that it shows and the user in the header. "Try again" starts a new visit. Sign-in handling
  is the same as on every other page.
- A request for older activity returns `400` (for example, the broker no longer accepts the
  cursor) or `404` (the ledger was switched off in the meantime): the page handles it as any
  failed request for older activity. A reload of the page starts again from the newest entries.
- New activity happens while the page is open: the page does not add it. It appears after a
  reload or the next visit.
- Retention deletes entries while the page is open: entries that the page already shows stay
  until the next reload. Older requests continue from the cursor.
- The activity API returns an event identifier that this web UI version does not know: the page
  shows a generic entry for it, with a title from the identifier (FR-014).
- A reference has a type that the web UI does not know: the entry ignores that reference.
- An entry has several references of one type: the entry shows the plural label and the names in
  alphabetical order, separated by commas.
- A display name is 255 characters long or has no space: the name wraps inside the entry. It does
  not widen the page.
- The last request returns exactly the 25th entry of a history of 25: the response has no cursor,
  the control is not shown, and the page shows "No older activity".
- A response would take the page past 200 entries: the page shows the newest 200 and drops the
  rest of that response. It shows the limit text, also when that response has no cursor.
- The last response fills the page to exactly 200 entries, drops nothing, and has no cursor: the
  page shows "No older activity".
- A response for older activity has a cursor and no entries: the page adds nothing and keeps the
  control.
- The user leaves `/activity` and returns: the page starts again from the newest entries.
- The user opens another site from `/activity` and selects Back, and the browser restores the page
  from its back/forward cache: the page shows no earlier entry. It shows the loading state and
  sends the first request again, without a cursor. A different user can be signed in at that time.
  The header shows no user until the page knows the current user. It then shows the user whose
  entries the page requests (FR-035).
- Another user signs in through a different tab while the page shows Alice's entries, and the page
  then gets a response for older activity: the API accepts Alice's cursor and returns entries of
  the new user. The page adds none of them. It removes Alice's entries and starts a new visit for
  the new user (FR-035). Until an action on the page, Alice's entries and her name stay.
- Another user signs in through a different tab after the page read Alice as the user, and before the
  first activity request: the response has the entries of the new user. The page shows none of them
  under Alice's name, also when the response is the only page. It starts one new visit for the new
  user (FR-035).
- The viewport is narrower than the width at which the existing navigation is shown: the Activity
  link is hidden with the other links, and `/activity` works by its address. Navigation at narrow
  widths is issue #131.

## Concrete Example Journeys *(mandatory)*

**Shared cast**: Alice (`alice@example.com`) and Bob (`bob@example.com`), each asserted by the SSO
proxy as `X-Remote-User`, each with their own browser. Agent *Data Analysis Assistant*
(`550e8400-e29b-41d4-a716-446655440000`) and agent *Document Processor*
(`660e8400-e29b-41d4-a716-446655440001`). Permission set *GitHub Read Access*
(`770e8400-e29b-41d4-a716-446655440001`). Service *GitHub Production*
(`880e8400-e29b-41d4-a716-446655440002`). All times are 2026-12-02 UTC. Both browsers use the
time zone UTC and the locale `en-US`. All IDs and cursors are synthetic. A cursor is opaque.

The exchanges with `GET /api/me` and `GET /api/me/activity` follow the released contract (End-User
API 2.4.0 or later). This feature does not change it. Each visit of `/activity` reads `GET /api/me`
with `Cache-Control: no-cache` before its first activity request and after each `200` activity
response (FR-035). The flag causes no HTTP exchange: the web UI reads the parameter from the
address and keeps the choice in the browser.

### Journey 1 — Alice switches the page on and finds her revocation (US2.2, US1.1)

**Step 1 — Broker configuration (excerpt)**

```yaml
domain_events:
  enabled: true     # existing setting: the broker records events and serves GET /api/me/activity
# The Activity page has no broker setting. Each user switches it on in the browser.
```

**Step 2 — 10:15:00: Alice revokes her grant for Data Analysis Assistant**

```http
DELETE /api/consent/agents/550e8400-e29b-41d4-a716-446655440000/grants HTTP/1.1
Host: broker.example.com
X-Remote-User: alice@example.com

HTTP/1.1 204 No Content
```

**Step 3 — 10:20:00: Alice opens the web UI with the parameter**

Alice enters this address:

```text
https://broker.example.com/delegations?feature.activity=on
```

The web UI switches the flag on, keeps the choice in the browser, and changes the address to
`https://broker.example.com/delegations`. It sends no request for this.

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

annotation "New link, shown only while the flag is on in this browser" target="nav-activity" position=bottom
```

</details>

Action: Alice selects **Activity**.

**Step 4 — 10:20:05: the page reads the signed-in user, requests the newest activity, and confirms the user**

```http
GET /api/me HTTP/1.1
Host: broker.example.com
X-Remote-User: alice@example.com
Cache-Control: no-cache

HTTP/1.1 200 OK
Content-Type: application/json

{"data": {"principal": "alice@example.com", "displayName": "Alice Smith"}}
```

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

```http
GET /api/me HTTP/1.1
Host: broker.example.com
X-Remote-User: alice@example.com
Cache-Control: no-cache

HTTP/1.1 200 OK
Content-Type: application/json

{"data": {"principal": "alice@example.com", "displayName": "Alice Smith"}}
```

Both `GET /api/me` reads return `alice@example.com`, so the page shows the entry under Alice's name
(FR-035).

The generic entry uses `event`, `occurred_at`, and `references` only. It does not read
`agent_id`, `grant_id`, or `granted_permission_sets` (FR-013).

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
grant itself no longer exists. On her next visit, without the parameter, the Activity link is
still there (US2.3).

### Journey 2 — The page is hidden for Bob, and for Alice after she switches it off (US2.1, US2.4, US2.5)

The broker configuration is the same as in Journey 1. Alice's browser has the flag on (Journey 1).
Bob has never used the parameter. Bob also revoked a grant, at 10:18:00.

**Step 1 — 10:25:00: Bob opens the web UI and enters the address of the page**

```text
https://broker.example.com/activity
```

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
      text "bob@example.com" muted
  panel:
    text "404" bold size=large
    text "Page Not Found" bold
    text "The page you're looking for doesn't exist or has been moved." muted
    button "Go to Home" primary

annotation "No Activity link while the flag is off in this browser" target="nav" position=bottom
```

</details>

Bob's browser sends no request to `GET /api/me/activity`. Alice's choice has no effect on it.

**Step 2 — 10:26:00: an API client reads Bob's activity; the flag is not involved**

```http
GET /api/me/activity HTTP/1.1
Host: broker.example.com
X-Remote-User: bob@example.com

HTTP/1.1 200 OK
Content-Type: application/json
Cache-Control: no-store

{
  "data": [
    {
      "id": "01a23642-d8ba-7f01-a2b3-c4d5e6f7a8b9",
      "event": "consent.grant.revoked",
      "occurred_at": "2026-12-02T10:18:00.25Z",
      "attributes": { ... }
    }
  ]
}
```

The flag hides a page. It does not protect data: the activity API answers Bob as it did before
this feature (SR-001).

**Step 3 — 10:30:00: Alice switches the page off**

Alice enters this address:

```text
https://broker.example.com/activity?feature.activity=off
```

The web UI switches the flag off, keeps the choice in the browser, and changes the address to
`https://broker.example.com/activity`. Alice's browser now shows State A with her own name, and
it sends no request to `GET /api/me/activity`.

**Observable result**: Bob never sees the Activity page. Alice does not see it again until she
opens the web UI with `feature.activity=on`.

### Journey 3 — Alice loads older activity, and one request fails (US3.1, US3.4, US4.2)

**Cast addition**: Alice has 30 revocations, one each minute from 09:31:00 to 10:00:00. Entry 1
is the newest (10:00:00) and entry 30 is the oldest (09:31:00). The broker configuration is the
same as in Journey 1, and Alice's browser has the flag on.

**Step 1 — 10:20:05: Alice opens `/activity`; the page reads the signed-in user, requests the newest 25 entries, and confirms the user**

```http
GET /api/me HTTP/1.1
Host: broker.example.com
X-Remote-User: alice@example.com
Cache-Control: no-cache

HTTP/1.1 200 OK
Content-Type: application/json

{"data": {"principal": "alice@example.com", "displayName": "Alice Smith"}}
```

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

```http
GET /api/me HTTP/1.1
Host: broker.example.com
X-Remote-User: alice@example.com
Cache-Control: no-cache

HTTP/1.1 200 OK
Content-Type: application/json

{"data": {"principal": "alice@example.com", "displayName": "Alice Smith"}}
```

Both `GET /api/me` reads return `alice@example.com`, so the page shows entries 1 to 25.
`next_cursor` is present, so the page offers the control.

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
second activation sends no request (US3.2). Because the response is not `200`, the page shows no
new entry and sends no `GET /api/me` read after it.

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

**Step 3 — 10:20:30: the same request succeeds, and the page confirms the signed-in user**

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

```http
GET /api/me HTTP/1.1
Host: broker.example.com
X-Remote-User: alice@example.com
Cache-Control: no-cache

HTTP/1.1 200 OK
Content-Type: application/json

{"data": {"principal": "alice@example.com", "displayName": "Alice Smith"}}
```

The `GET /api/me` read still returns `alice@example.com`, so the page adds entries 26 to 30 below
entry 25. There is no `next_cursor`.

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

The broker configuration is the same as in Journey 1, and Alice's browser has the flag on.

**Step 1 — Alice has no activity and opens `/activity`**

```http
GET /api/me HTTP/1.1
Host: broker.example.com
X-Remote-User: alice@example.com
Cache-Control: no-cache

HTTP/1.1 200 OK
Content-Type: application/json

{"data": {"principal": "alice@example.com", "displayName": "Alice Smith"}}
```

```http
GET /api/me/activity?limit=25 HTTP/1.1
Host: broker.example.com
X-Remote-User: alice@example.com

HTTP/1.1 200 OK
Content-Type: application/json
Cache-Control: no-store

{"data": []}
```

```http
GET /api/me HTTP/1.1
Host: broker.example.com
X-Remote-User: alice@example.com
Cache-Control: no-cache

HTTP/1.1 200 OK
Content-Type: application/json

{"data": {"principal": "alice@example.com", "displayName": "Alice Smith"}}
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
GET /api/me HTTP/1.1
Host: broker.example.com
X-Remote-User: alice@example.com
Cache-Control: no-cache

HTTP/1.1 200 OK
Content-Type: application/json

{"data": {"principal": "alice@example.com", "displayName": "Alice Smith"}}
```

```http
GET /api/me/activity?limit=25 HTTP/1.1
Host: broker.example.com
X-Remote-User: alice@example.com

HTTP/1.1 500 Internal Server Error
Content-Type: application/json
Cache-Control: no-store

{"error": "internal server error", "message": "an unexpected error occurred"}
```

Because the response is not `200`, the page sends no `GET /api/me` read after it.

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

### Journey 5 — The flag is on, but the deployment does not offer activity (US4.3)

**Step 1 — Broker configuration (excerpt)**

```yaml
domain_events:
  enabled: false    # the broker default: no events are recorded, and GET /api/me/activity returns 404
```

Alice's browser has the flag on. The navigation shows the Activity link, because the link depends
on the flag alone. The web UI has sent no activity request yet.

**Step 2 — Alice selects Activity**

```http
GET /api/me HTTP/1.1
Host: broker.example.com
X-Remote-User: alice@example.com
Cache-Control: no-cache

HTTP/1.1 200 OK
Content-Type: application/json

{"data": {"principal": "alice@example.com", "displayName": "Alice Smith"}}
```

```http
GET /api/me/activity?limit=25 HTTP/1.1
Host: broker.example.com
X-Remote-User: alice@example.com

HTTP/1.1 404 Not Found
Content-Type: application/json
Cache-Control: no-store

{"error": "not found", "message": "activity is not available"}
```

Because the response is not `200`, the page sends no `GET /api/me` read after it.

State A — the not-available state:

![State A: activity is not available](wireframes/journey-5-a-not-available.svg)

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
    panel id="state":
      text "Activity is not available." bold
      text "This installation does not offer activity." muted

annotation "No retry control; not the Page Not Found page" target="state" position=right
```

</details>

**Observable result**: Alice can tell that the flag worked and that this installation has no
activity to show. She does not see an error that asks her to try again.

## Requirements *(mandatory)*

### Functional Requirements

**Feature flag**

- **FR-001**: The web UI MUST have a flag for the Activity page. The flag belongs to one browser.
  Its default MUST be off.
- **FR-002**: Each page of the web UI MUST read the query parameter `feature.activity` when it
  loads. The value `on` MUST switch the flag on, and the value `off` MUST switch it off.
- **FR-003**: A switch MUST take effect on the same page load, before the page shows its
  navigation. The user MUST NOT need a reload, a sign-in, or an action of an operator.
- **FR-004**: After the web UI applied the parameter, it MUST remove `feature.activity` from the
  address without a page load and without a new entry in the browser history. The path, the other
  query parameters, and the fragment MUST stay as they are.
- **FR-005**: The browser MUST keep the choice across reloads, tabs, and later visits, until the
  user switches it or clears the browser data. The web UI MUST store only the state of the flag
  for this purpose.
- **FR-006**: The web UI MUST ignore `feature.activity` with any other value (the values are
  case-sensitive), a `feature.activity` parameter that occurs more than one time, and a
  `feature.` parameter with a name that it does not know. In each case the choice MUST stay as it
  is, and the web UI MUST store nothing.
- **FR-007**: While the flag is off, the web UI MUST show no Activity link, MUST show the
  existing "Page Not Found" page at `/activity`, and MUST NOT send a request to
  `GET /api/me/activity`.
- **FR-008**: The flag MUST work without a request of its own to the broker. The web UI MUST NOT
  add the flag to the parameters, the headers, or the body of an API request. The feature MUST NOT
  change the broker, its configuration, the Helm chart, or an API. The address that the user opens
  is outside this rule: the browser sends its query to the server of the web UI and can repeat it
  in the `Referer` header of same-origin requests (see Assumptions).
- **FR-009**: When the browser cannot keep or read the choice, the flag MUST be off, and the web
  UI MUST show no error.

**Navigation and page**

- **FR-010**: While the flag is on, the navigation MUST have the link "Activity" after
  "Third-Party Sessions". The link MUST lead to `/activity` and MUST be marked as the current
  page there, as the other links are. The link depends on the flag alone. The web UI MUST NOT
  send an activity request to decide whether it shows the link.
- **FR-011**: While the flag is on, the page at `/activity` MUST work when the user enters its
  address directly or reloads it.
- **FR-012**: The page MUST read activity only from `GET /api/me/activity`. It reads the signed-in
  user from `GET /api/me` for FR-035 and for the header only. It MUST NOT call another operation to
  complete an entry, and it MUST NOT send a parameter that selects a user.

**Generic timeline entry**

- **FR-013**: The page MUST show one generic entry for each entry of a response, in response
  order (newest first). The generic entry MUST use only `id`, `event`, `occurred_at`, and
  `attributes.references`. It MUST NOT show another attribute, an identifier of an object, or the
  raw content of a response.
- **FR-014**: The entry title MUST come from the event identifier by one rule for all events:
  replace each `.` and `_` with a space and write the first letter in upper case
  (`consent.grant.revoked` becomes "Consent grant revoked"). An event identifier that the web UI
  does not know MUST get the same generic entry. The page MUST NOT fail or drop it.
- **FR-015**: The entry MUST show the event time as date and time to the minute, in the locale
  and time zone of the browser. The exact instant MUST be available to assistive technology and
  programs in a machine-readable form.
- **FR-016**: The entry MUST show the display names of its references, grouped by type in the
  order agent, permission set, service, each group with a label in singular or plural ("Agent",
  "Permission set", "Service"). Names in a group MUST be in alphabetical order. A group without a
  reference MUST NOT be shown. A reference of an unknown type MUST be ignored.
- **FR-017**: The page MUST show a display name as plain text only.
- **FR-018**: A generic entry MUST NOT be a link and MUST NOT have a control. Links and details
  are issue #528.

**States**

- **FR-019**: While the first request is pending, the page MUST show a loading state with the
  accessible status "Loading activity".
- **FR-020**: When the first response has no entry, the page MUST show "No activity yet" and one
  sentence that says what appears on the page.
- **FR-021**: When the first request fails, the page MUST show "Activity could not be loaded."
  and the control "Try again", which sends the first request again. The page MUST NOT show an
  error detail from the response.
- **FR-022**: When the first request returns `404`, the page MUST show "Activity is not
  available." without a retry control. It MUST NOT show the "Page Not Found" page.
- **FR-023**: When the last response has a continuation cursor, the page shows at least one entry
  and fewer entries than the limit of FR-028, and no request for older activity is pending (FR-024)
  or failed (FR-025), the page MUST show the control "Load older activity" below the entries.
  Otherwise the page MUST NOT show it; FR-024 and FR-025 govern the footer control while a request
  for older activity is pending or after it fails.
- **FR-024**: While a request for older activity is pending, the entries MUST stay. The control
  MUST show "Loading older activity", MUST be exposed as disabled to assistive technology, MUST
  ignore activation, and MUST keep keyboard focus.
- **FR-025**: When a request for older activity fails, the entries MUST stay in place, and the
  page MUST show "Older activity could not be loaded." and the control "Try again" where the load
  control was. "Try again" MUST send the same request again. A `401` is the exception: the page MUST
  remove the entries and show the state of FR-021.
- **FR-026**: When the last response has no continuation cursor, the page shows at least one
  entry, and the limit of FR-028 dropped no entry of that response, the page MUST show "No older
  activity" below the entries.

**Bounds**

- **FR-027**: Each request MUST ask for at most 25 entries. One user action (opening the page,
  "Load older activity", or "Try again") MUST send at most one activity request. The page MUST NOT
  send a request without a user action, and at most one activity request MUST be pending at a time.
  The new visit of FR-035 after a change of the user is the one exception: it sends one more
  activity request for the same action. One user action MUST start at most one such visit. If that
  visit finds a change again, the page MUST show the state of FR-021 without entries and without a
  user.
- **FR-028**: The page MUST keep at most 200 entries. When it has 200 entries and older entries
  exist, it MUST show "Showing your 200 most recent events. Older activity is not shown." and
  MUST NOT offer or send a further request. Older entries exist when the last response has a
  continuation cursor, or when the page dropped an entry of that response because of the limit. An
  entry that is already on the page does not count as dropped.
- **FR-029**: The page MUST add older entries below the existing ones without drawing the
  existing entries again: the existing entries keep their position, and the scroll position does
  not jump.
- **FR-030**: The page MUST ignore a response that arrives after the user left `/activity` or
  after a newer request replaced it. Such a response MUST NOT add an entry or show a message.
- **FR-031**: Each visit of `/activity` MUST start from the newest entries. The web UI MUST NOT
  keep activity entries or cursors after the user leaves the page. A return to the page with Back
  or Forward is a new visit, also when the browser restores the page from its back/forward cache.
- **FR-035**: The page MUST bind each visit to the signed-in user that it reads from the broker,
  MUST name that user in the header of the page, and MUST NOT show or combine entries when an
  observed read names a different user (a change to another user and back between two reads is
  outside what separate reads can detect; see Assumptions). Each visit MUST read the signed-in user
  from the broker before its first activity request. After each `200` of an activity request, the
  first one included, the page MUST read the signed-in user again before it shows a result of that
  response. A cache of the web UI or of the browser MUST NOT answer these reads. If the user is not
  the user of the visit, the page MUST NOT show an entry of the response. It MUST remove the entries
  and the cursor that it holds and start a new visit, within the bound of FR-027. If the page cannot
  read the user, it MUST NOT show an entry of the response, and it handles the failure as a failure
  of the activity request. When the user leaves the page (FR-031), the page MUST also remove the
  user from the header.

**Documentation and developer preview**

- **FR-032**: A Storybook story MUST show the timeline, without a network request, in each of
  these states: loading; no activity; entries (with references, without references, with several
  references of one type, and with an unknown event identifier); loading older activity; failed
  request for older activity; failed first request; limit reached; end of history; and not
  available. Each state MUST pass the accessibility check of Storybook.
- **FR-033**: The end-user documentation MUST describe the Activity page as a preview, MUST give
  the two addresses that switch it on and off, and MUST state that the choice belongs to one
  browser and that the page needs a deployment that records activity.
- **FR-034**: `ARCHITECTURE.md` MUST record the flag mechanism of the web UI (the `feature.`
  parameter, the stored choice, and the rule that such a flag is never an access control), and
  the glossary terms below. Planning decides whether the mechanism and its library need an ADR.

### Domain Model *(if applicable - document before API or database design)*

The feature adds no stored entity, aggregate, or domain event in the broker. It reads Activity
Entries (an existing term) and adds presentation terms and one flag in the browser.

**Timeline states**:

```mermaid
stateDiagram-v2
    [*] --> Hidden: flag off
    [*] --> Loading: flag on and page opened
    Hidden --> [*]
    Loading --> Empty: first response has no entry
    Loading --> Entries: first response has entries
    Loading --> Failed: first request fails, or the user changed again
    Loading --> Loading: the signed-in user changed
    Loading --> NotAvailable: first response is 404
    Failed --> Loading: Try again
    LoadingOlder --> Failed: 401
    LoadingOlder --> Loading: the signed-in user changed
    Entries --> LoadingOlder: Load older activity
    LoadingOlder --> Entries: response adds entries
    LoadingOlder --> OlderFailed: request fails
    OlderFailed --> LoadingOlder: Try again
    Entries --> EndOfHistory: no cursor and no dropped entry
    Entries --> LimitReached: 200 entries, and a cursor or a dropped entry
```

**Flag flow**:

```mermaid
sequenceDiagram
    actor Alice
    participant WebUI as Web UI
    participant Store as Browser storage
    participant Broker

    Alice->>WebUI: opens /delegations?feature.activity=on
    WebUI->>Store: keeps "activity is on"
    WebUI-->>Alice: address /delegations and navigation with the Activity link
    Alice->>WebUI: selects Activity
    WebUI->>Broker: GET /api/me
    Broker-->>WebUI: 200 with the signed-in user
    WebUI->>Broker: GET /api/me/activity?limit=25
    Broker-->>WebUI: 200 with entries and an optional next_cursor
    WebUI->>Broker: GET /api/me
    Broker-->>WebUI: 200 with the same user
    WebUI-->>Alice: timeline
    Alice->>WebUI: later visit without the parameter
    WebUI->>Store: reads the choice
    WebUI-->>Alice: navigation with the Activity link
```

**Terms** (to be added to the `ARCHITECTURE.md` glossary):

- **Preview Flag**: A switch of the web UI for a feature that is not complete. It belongs to one
  browser, is off by default, and is switched with the query parameter `feature.<name>=on` or
  `feature.<name>=off`. It is a presentation switch. It is not an access control, and the broker
  does not know it.
- **Activity Page Flag**: The Preview Flag with the name `activity`. It shows the Activity link
  and the Activity Timeline.
- **Activity Timeline**: The page at `/activity` that lists the signed-in user's Activity
  Entries, newest first.
- **Generic Timeline Entry**: The presentation of an Activity Entry that needs no knowledge of
  its event: a title from the event identifier, the event time, and the names from its Event
  References. It is the fallback for every event that has no wording of its own.

### API Requirements *(if applicable - design before database)*

- **API-001**: The feature MUST NOT change `api/enduser/openapi.yaml` or `api/admin/openapi.yaml`.
- **API-002**: The page MUST use `GET /api/me/activity` as the released contract (End-User API
  2.4.0 or later) defines it, with its compatibility rules: ignore members that it does not know, show a
  generic entry for an event identifier that it does not know, ignore a reference of a type that
  it does not know, and treat `next_cursor` as opaque.

### Security Requirements *(mandatory for security-critical features)*

- **SR-001**: The flag is not a security control. Every signed-in user can switch it, and a link
  from another person can switch it. Access to activity MUST stay protected by the rules of
  `GET /api/me/activity` alone. No requirement of this feature relies on the flag to keep data
  from a user.
- **SR-002**: The flag MUST fail closed: an absent, unreadable, or unknown stored value means off
  (FR-009).
- **SR-003**: The web UI MUST accept only the names and values of FR-002 from the address. It
  MUST NOT store, show, or run any other text from a `feature.` parameter. This rule includes a
  page address that the web UI stores for another purpose, for example the return address of the
  consent page.
- **SR-004**: The page MUST show operator-defined and stored text (display names, event
  identifiers) as plain text. It MUST NOT interpret such text as markup, a link, or a style.
- **SR-005**: The web UI MUST NOT write activity entries, cursors, or display names to persistent
  browser storage, to its response cache, to the address of the page, or to the browser console.
  The stored choice of the flag MUST hold no identity of a user.
- **SR-006**: The timeline and the flag code MUST NOT send activity data or the flag to another
  origin and MUST NOT load a resource from another origin. The flag MUST need no external flag
  service. The shared header is outside this rule: on every page of the web UI it shows the
  profile picture of the user, whose address (`pictureUrl` of `GET /api/me`) can have another
  origin. This feature does not change that.
- **SR-007**: The page MUST show a generic message for a failed request. It MUST NOT show the
  body of an error response.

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

- **FE-001**: The Storybook story of FR-032 MUST be next to the timeline component. Storybook
  MUST find and build it. The feature extends the story discovery for this purpose and does not
  move the timeline into the design system.
- **FE-002**: The components MUST use semantic design tokens only, in the single light theme.
- **FE-003**: The timeline MUST be a list in the page structure, with one list item for each
  entry, under a page heading "Activity". Each entry title MUST be exposed as text that
  assistive technology can reach from the list.
- **FE-004**: All controls MUST work with the keyboard and MUST have a visible focus indicator.
- **FE-005**: After older entries are added, keyboard focus MUST be on the first newly added
  entry. When a request for older activity fails and the entries stay, focus MUST be on "Try again"
  below the entries. When such a request removes the entries, because of a `401` or a change of the
  signed-in user (FR-025, FR-035), focus MUST move to the timeline region.
  When a response adds no entry, focus MUST stay on the control, or move to the text that replaces
  it. After "Try again" for the first request, focus MUST move to the timeline region. Focus MUST
  never move to the start of the page because of a load. If the user moved focus out of the timeline
  while a request for older activity was pending, focus MUST stay where the user put it.
- **FE-006**: The page MUST announce results and failures to assistive technology without moving
  focus for the announcement: "N older events loaded" as a status message, and failures as an
  alert.
- **FE-007**: The page MUST have no horizontal scrolling at a viewport width of 320 CSS pixels,
  and text MUST wrap inside an entry. The Activity link MUST NOT cause horizontal scrolling at a
  viewport width of 1024 CSS pixels or more.
- **FE-008**: With the reduced-motion preference, the timeline MUST run no animation. No state
  MUST be recognizable only by motion or only by color.
- **FE-009**: Text and controls MUST meet WCAG 2.1 AA contrast (4.5:1 for text, 3:1 for UI
  components).
- **FE-010**: User-facing text of this feature is English, as in the rest of the web UI. Dates
  and times use the browser locale.
- **FE-011**: The web UI MUST evaluate the flag through an established, vendor-neutral
  open-source library for feature flags, not through a mechanism of its own. The library MUST
  work in the browser without a flag service. Planning selects the library and records the
  choice; the candidate is the OpenFeature React SDK with its provider for browser local storage.
- **FE-012**: Components MUST ask for the flag by its name in one way, so that a later Preview
  Flag needs no new mechanism, and so that removing the flag is one change.

### Key Entities *(include if feature involves data)*

- **Activity Entry** (existing): one event of the signed-in user as the activity API returns it.
  This feature reads its ID, event identifier, event time, and Event References.
- **Event Reference** (existing): the type, ID, and recorded display name of a related agent,
  permission set, or service.
- **Activity Page Flag** (new): one on/off choice in one browser. It has no relation to an
  account, to a deployment, or to stored data of the broker.

## Success Criteria *(mandatory)*

### Measurable Outcomes

- **SC-001**: A signed-in user switches the Activity page on or off with one visit of one
  address, in less than 5 seconds, without an operator, a restart, or a change of the deployment.
- **SC-002**: With the flag on, the user reaches their newest activity entry from any page of the
  web UI with one selection, and sees the first entries within 2 seconds without network throttling.
- **SC-003**: In a browser that never used the parameter, 0 elements of the web UI lead to the
  Activity page, and the web UI sends 0 activity requests.
- **SC-004**: One user's choice changes the web UI of 0 other browsers, 0 responses of the
  broker, and 0 stored records.
- **SC-005**: 100% of the entries that the activity API returns appear as a readable entry with a
  title and a time, except the entries that the limit of FR-028 drops. No entry is blank, and no
  entry shows only an identifier.
- **SC-006**: For a history of any length, the page shows at most 200 entries and sends at most
  one activity request for each user action. A change of the signed-in user (FR-035) adds at most
  one activity request to the action that finds it.
- **SC-007**: After a failed request for older activity, 100% of the entries already shown stay
  on the page, and one action continues from the same position. A `401` is the exception (FR-025).
- **SC-008**: A user can do every task of the page with the keyboard only, and at a viewport
  width of 320 CSS pixels without horizontal scrolling. The automated accessibility check reports
  0 violations for every state of the story.

## Assumptions

- **Change of the signed-in user**: The activity API does not name the user of a response, and this
  feature does not change the API. The page thus reads `GET /api/me` separately, before the first
  activity request and after each `200`. If the user changes one time between two of these reads,
  the page finds it before it shows the response. A change to another user and back between two of
  these reads is not found: the response of the other user can then be on the page under the first
  name. This is accepted.
- **Per browser, not per account**: "Per user" means the user's browser. The choice does not
  follow the account to another browser or device, and several people who share one browser
  profile share the choice. A flag that follows the account needs storage in the broker and is
  out of scope.
- **Anyone can switch**: Every signed-in user who knows the parameter can switch the page on.
  This is accepted, because the page shows only what `GET /api/me/activity` already returns to
  that user.
- **Link without a check**: While the flag exists, the Activity link depends on the flag alone,
  also where the deployment does not offer activity. When the flag is removed, the rule of the
  activity read path specification (the `404` decides whether the link is shown) must be decided
  again.
- **Flag lifetime**: The flag is temporary. A later feature (expected with issue #528) removes it
  and shows the page to every user, or keeps it. The stored choice then has no effect.
- **Library**: The flag uses an established open-source library (FE-011). The OpenFeature React
  SDK is the candidate because it is a vendor-neutral standard, and its local-storage provider
  needs no service. That provider has no reader for query parameters, so the web UI passes the
  value of `feature.activity` to it. Planning confirms the choice, the license, and the size.
- **Parameter handling**: The web UI removes the parameter from the address after it applied it,
  so that a reload or a copied address does not switch the flag again. Values are exactly `on`
  and `off`.
- **Parameter in server logs**: The address with the parameter is a normal page address. The
  browser sends it to the server of the web UI before any script runs, so it can appear in the
  logs of the broker or of a proxy. This is accepted, because the parameter holds no personal data
  and no secret.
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
  The feature makes the shared header fit that width, because the page cannot do so otherwise.
  It also makes the header title smaller below 1280 CSS pixels, because the Activity link needs
  the space. The header is still too wide from 768 to about 854 CSS pixels (issue #781).
- **E2E means**: Each browser test starts with a new browser profile, so the flag is off. A test
  switches it on by a visit with the parameter. Tests make single activity requests slow or
  failing by intercepting them in the browser, as existing browser tests do. They store many
  entries directly in the ledger with the existing test helper. US4.3 uses a broker with the
  ledger off and needs no interception.
- **Dependencies**: `GET /api/me/activity` (issue #526, End-User API 2.4.0 or later) and the domain event
  ledger are merged. This feature needs no other open issue.

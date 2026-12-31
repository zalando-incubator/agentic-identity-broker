# Data Model: Activity Timeline Page Behind a Feature Flag

**Date**: 2026-12-20 | **Spec**: [spec.md](./spec.md) | **Plan**: [plan.md](./plan.md)

The feature adds no entity, aggregate, table, or domain event to the broker. All models below
exist in the browser only. The broker models Activity Entry and Event Reference are unchanged and
are defined by `api/enduser/openapi.yaml` (End-User API 2.4.0 or later).

## Overview

```mermaid
flowchart LR
    Address["Address: feature.activity=on|off"] --> Switch["Feature Parameter Switch"]
    Switch --> Stored["Stored choice (localStorage)"]
    Stored --> Flag["Preview Flag value (one evaluation for each page load)"]
    Flag --> Link["Activity link"]
    Flag --> Route["Route /activity"]
    Route --> State["Timeline State"]
    API["GET /api/me/activity"] --> Page["Activity Page (response)"]
    Page --> State
    State --> View["Generic Timeline Entry (view)"]
```

## Preview Flag

A switch of the web UI for a feature that is not complete (glossary term of the spec).

| Field | Type | Rule |
|---|---|---|
| name | text | A name from the registry of the web UI. This feature registers `activity` only |
| value | boolean | `true` (on) or `false` (off). The default is `false` |

**Registry**: a constant list of the known names. The parameter reader, the root evaluation, and
the type of `usePreviewFlag` all use it. A name that is not in the list does not exist for the web
UI (FR-006).

**Lifetime of a value**: The web UI evaluates each flag one time for each page load
([research R5](./research.md#r5--one-evaluation-for-each-page-load)) and keeps the result as an
immutable snapshot. The value does not change until the next full page load, also when the root
renders again after a change of the stored entry.

## Stored Choice

The record that keeps a Preview Flag value in one browser (FR-005).

| Field | Value |
|---|---|
| Storage | `localStorage` of the origin of the web UI |
| Key | `feature.<name>`; for this feature `feature.activity` |
| Value | The text `true` when the flag is on. No entry when the flag is off |

**Rules**:

- A stored text other than `true` gives the value `false` (SR-002).
- When the browser cannot read or write `localStorage`, the value is `false`, and the web UI shows
  no error (FR-009).
- The record holds no identity of a user, no entry, no cursor, and no text from the address
  (SR-003, SR-005).

## Feature Parameter Switch

The result of reading the address at a page load (FR-002, FR-006). It is a value, not a stored
record.

| Field | Type | Meaning |
|---|---|---|
| switch | `on`, `off`, or none | The change to apply to the Activity Page Flag |
| query | text | The query string for the address after the read |

**Rules** ([contracts/preview-flag.md](./contracts/preview-flag.md#parameter-rules) has the full
table):

- A switch exists only when the query has exactly one `feature.activity` parameter and its value
  is exactly `on` or `off`.
- When a switch exists, `query` is the raw query without that one parameter. Otherwise `query` is
  the raw query without a change.

## Activity Page (response, existing contract)

The body of a `200` response of `GET /api/me/activity`. The web UI reads these members and ignores
every other member (API-002).

| Member | Type | Use |
|---|---|---|
| `data` | list of Activity Entry | The entries of this response, newest first |
| `next_cursor` | text, optional | Opaque. Present only when older entries exist. Sent back without a change |

## Activity Entry (existing contract)

| Member | Type | Use in the generic entry |
|---|---|---|
| `id` | UUID text | List key, and the check that an entry is on the page one time |
| `event` | text | Source of the title (FR-014) |
| `occurred_at` | date-time text, UTC | Shown time and the machine-readable instant (FR-015) |
| `attributes.references` | list of Event Reference, optional | Source of the names (FR-016) |
| other `attributes` members | any | Not read and not shown (FR-013) |

## Event Reference (existing contract)

| Member | Type | Use |
|---|---|---|
| `type` | `agent`, `permission_set`, `service`; later versions add values | Group of the name. An unknown value makes the web UI ignore the reference |
| `id` | UUID text | Not read and not shown |
| `display_name` | text of at most 255 bytes | Shown as plain text (FR-017) |

## Generic Timeline Entry (view model)

What the page shows for one Activity Entry. A pure function builds it from the entry
([research R10](./research.md#r10--generic-entry)).

| Field | Type | Rule |
|---|---|---|
| id | text | The entry `id` |
| title | text | The event identifier with each `.` and `_` replaced by a space and the first character in upper case |
| instant | text | The `occurred_at` value without a change, for the `dateTime` attribute |
| time | text | Date and time to the minute in the locale and time zone of the browser |
| groups | list of Reference Group | In the order agent, permission set, service. A group without a name is absent |

**Reference Group**:

| Field | Type | Rule |
|---|---|---|
| label | text | "Agent", "Permission set", or "Service" for one name; "Agents", "Permission sets", or "Services" for more |
| names | list of text | Non-empty display names of the references of this type, in alphabetical order |

**Validation**:

- A reference is ignored when its `type` is unknown, or its `display_name` is absent, not text, or
  empty.
- When `attributes` or `references` is absent or is not a list, the entry has no group.
- An unknown event identifier gets the same title rule. No entry is dropped for its event (FR-014).

## Timeline State

The state of the mounted Activity page. It exists only in memory and ends when the user leaves
`/activity` (FR-031). The user leaves the page when the page unmounts or when the browser hides the
document (`pagehide`).

| Field | Type | Meaning |
|---|---|---|
| status | see below | The state of the page |
| entries | list of Activity Entry, at most 200 | In response order, each `id` one time |
| cursor | text or none | The `next_cursor` of the last successful response |
| user | user of `GET /api/me`, or none | The user of the visit. The visit reads entries under this user (subject to the FR-035 limit), and the header shows this user (FR-035) |
| firstNewId | text or none | The `id` of the first entry that the last request for older activity added |
| addedCount | number | The number of entries that the last request for older activity added |

**Status values**:

| Status | Condition | What the page shows |
|---|---|---|
| `loading` | The first request, or a read of the user before or after it, is pending | Placeholders and the status "Loading activity" |
| `empty` | The first response has no entry | "No activity yet" with one sentence |
| `failed` | The first request, or a read of the user before or after it, failed with a status other than a `404` of the activity request, or without a response; or a request for older activity or the read after it returned `401`; or a new visit after a change of the user found another change | "Activity could not be loaded." and "Try again" |
| `notAvailable` | The first request returned `404` | "Activity is not available." without a control |
| `ready` | Entries, a cursor, and fewer than 200 entries | The entries and "Load older activity" |
| `loadingOlder` | A request for older activity is pending | The entries and the disabled control "Loading older activity" |
| `olderFailed` | A request for older activity, or the read of the user after it, failed with a status other than `401`, or without a response | The entries, "Older activity could not be loaded.", and "Try again" |
| `end` | Entries, no cursor, and no entry lost to the limit | The entries and "No older activity" |
| `limitReached` | 200 entries, and the last response had a cursor or lost entries to the limit | The entries and the limit text |

**Transitions**:

```mermaid
stateDiagram-v2
    [*] --> loading: page opened
    loading --> empty: 200, no entry
    loading --> ready: 200, entries and cursor
    loading --> end: 200, entries, no cursor
    loading --> failed: failure other than 404, or the user changed again
    loading --> loading: another user is signed in
    loading --> notAvailable: 404
    failed --> loading: Try again
    ready --> loadingOlder: Load older activity
    loadingOlder --> ready: 200, cursor, fewer than 200 entries
    loadingOlder --> end: 200, no cursor, nothing lost
    loadingOlder --> limitReached: 200 entries, cursor or lost entries
    loadingOlder --> olderFailed: any failure other than 401
    loadingOlder --> failed: 401
    loadingOlder --> loading: another user is signed in
    olderFailed --> loadingOlder: Try again
```

The transitions from `loadingOlder` to `failed` and to `loading` remove the entries, the cursor, and
the user. From `loading`, a `401` (of the first activity request or of a user read) and the two
transitions after a change of the user discard any response and remove the user. A new visit then
sets the user again.

One more transition starts from every status: `pagehide` gives `loading` without entries, without a
cursor, without a user, and without a pending request. A `pageshow` with `persisted` then starts a
new visit, which reads the user and sends the first request.

**Rules**:

- The page has at most one pending request. An action while a request is pending does nothing
  (FR-027).
- `loading` includes the reads of the user before the first request and after its `200`.
  `loadingOlder` includes the read of the user after the response. A new action has no effect during
  these reads.
- One user action (opening or restoring the page, "Load older activity", or "Try again") starts at
  most one new visit because of a change of the user. If that visit finds another change, the status
  is `failed` without entries, a cursor, or a user (FR-027, FR-035).
- "Try again" sends the same request again: the first request without a cursor, or the request for
  older activity with the cursor of the state (FR-021, FR-025).
- A response is applied only when its request is the pending request of the mounted page. Every
  other response is ignored (FR-030).
- An entry is lost to the limit when its `id` is not on the page and the page already has 200
  entries. `limitReached` has precedence over `end`: a response without a cursor that lost an entry
  gives `limitReached`. 190 entries and a last response of 10 new entries without a cursor give
  `end` (FR-026, FR-028).
- A response for older activity with a cursor and no entry keeps the status `ready` with the new
  cursor.
- A first response with entries and a cursor that fills 200 entries does not occur: a request asks
  for 25 entries. The reducer still applies the limit to every response.

## Constants

| Name | Value | Source |
|---|---|---|
| Entries for each request | 25 | FR-027 |
| Entries on the page | at most 200 | FR-028 |
| Parameter name | `feature.activity` | FR-002 |
| Parameter values | `on`, `off` | FR-002 |
| Stored key | `feature.activity` | [research R2](./research.md#r2--flag-type-stored-key-and-stored-value) |

## Volume

The page holds at most 200 entries.

| Case | References for each entry | Size of the display names |
|---|---|---|
| Typical history | About 3 (one agent, one permission set, one service) with short names | Less than 100 kB for 200 entries |
| Largest page that the API permits | 64 (`maxItems` of `references`), each name 255 bytes | 200 × 64 × 255 = 3,264,000 bytes, about 3.3 MB |

The IDs, the other attributes, and the overhead of the JavaScript objects come on top of the names.
The number of DOM nodes does not increase with the references: an entry has at most three groups, and
the names of a group are one text. The story ManyReferences shows the largest page, so that its
rendering is checked and not only calculated. The Stored Choice is one short entry.

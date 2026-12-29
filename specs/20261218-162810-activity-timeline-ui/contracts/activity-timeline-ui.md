# Contract: Activity Timeline Page

**Date**: 2026-12-20 | **Spec**: [spec.md](../spec.md) | **Plan**: [plan.md](../plan.md)

This contract defines what a user, assistive technology, and a browser test can observe of the
Activity page: the route, the structure, the texts, the controls, and the requests. The texts are
those of the spec. A change of a text here needs a change of the spec first.

## Route and navigation

| Item | Value |
|---|---|
| Route | `/activity`, registered only while the Activity Page Flag is on ([preview-flag.md](./preview-flag.md#effect-of-the-flag)) |
| Navigation link | Text "Activity", target `/activity`, after "Third-Party Sessions" |
| Current page | The link has `aria-current="page"` at `/activity`, as the other links have at their pages |
| Narrow viewport | Below the `md` width the existing navigation is hidden with all its links. The page works by its address (issue #131) |

## Page structure

```text
main
├── h1 "Activity"
├── p  "What happened on your account, newest first."
├── status region (role="status", data-testid="activity-status", always in the page):
│   "Loading activity" | empty state | not-available state | "N older events loaded" | no text
├── one of: loading placeholders (data-testid="activity-placeholder") | error state | list | nothing
│   └── ol (role="list", data-testid="activity-timeline")
│       └── li (data-testid="activity-entry", tabindex="-1"), one for each entry
│           ├── title (text)
│           ├── time (element <time>, attribute datetime = occurred_at)
│           └── dl, one dt/dd pair for each reference group
└── footer area (data-testid="activity-footer"), only below a list
```

`EmptyState` is inside the status region and gets `role={undefined}` and `aria-live={undefined}`, so
the page has one status region. "Loading activity" is visible text. "N older events loaded" is
visually hidden, so it moves no entry (FR-029). The title of `EmptyState` stays an `h3`, as on the other pages. `Skeleton` also has
`role="status"` by default. Each placeholder gets `aria-hidden="true"`, `role={undefined}`,
`aria-label={undefined}`, and `aria-live={undefined}`.

**Entry** (FR-013 to FR-018):

| Part | Content | Example |
|---|---|---|
| Title | From the event identifier | `consent.grant.revoked` → "Consent grant revoked" |
| Time | Date and time to the minute, locale and time zone of the browser | "Dec 2, 2026, 10:15 AM" |
| `datetime` | The `occurred_at` value of the response | `2026-12-02T10:15:00.123456Z` |
| Group label | Singular for one name, plural for more | "Agent", "Permission sets" |
| Group names | Alphabetical order, separated by ", " | "Data Analysis Assistant, Document Processor" |

- The groups have the order agent, permission set, service. A group without a name is absent.
- An entry has no link and no control.
- An entry shows no identifier (UUID) and no other attribute.
- Every text from a response is a text node.

## States and texts

| State | Visible text | Role | Control |
|---|---|---|---|
| Loading | placeholders | status "Loading activity" | none |
| No activity | "No activity yet" and "Changes to the access that you gave to agents appear here." | status | none |
| First request failed | "Activity could not be loaded." | alert | button "Try again" |
| Not available | "Activity is not available." and "This installation does not offer activity." | status | none |
| Entries, older exist | the list | — | button "Load older activity" |
| Loading older | the list | — | button "Loading older activity" with `aria-disabled="true"` |
| Older request failed | the list and "Older activity could not be loaded." | alert | button "Try again" |
| End of history | the list and "No older activity" | — | none |
| Limit reached (also when the last response has no cursor but lost entries to the limit) | the list and "Showing your 200 most recent events. Older activity is not shown." | — | none |

- The states "No activity", "First request failed", and "Not available" show no list and no
  footer area.
- "Not available" does not show the heading "Page Not Found".
- No state shows text from the body of an error response (SR-007).
- No state is recognizable only by color or only by motion (FE-008).

## Focus and announcements

| Event | Focus | Announcement |
|---|---|---|
| Page opened, or restored from the back/forward cache | not moved, or on the timeline region when the focused control was removed | status "Loading activity" while the first request is pending |
| Older entries added | on the first new entry (`li`) | status "N older events loaded"; "1 older event loaded" for one |
| Older request failed, the entries stay (`olderFailed`) | on "Try again" in the footer area | the alert text |
| First request failed | not moved | the alert text |
| A response adds no entry, control stays | stays on the control | none |
| A response adds no entry, control is removed | on the text that replaces it (`tabindex="-1"`) | none |
| "Try again" after a failed first request | on the timeline region (`tabindex="-1"`) | status "Loading activity" |
| A request for older activity finds another user, or returns `401` | on the timeline region | status "Loading activity", or the alert text |
| A request for older activity ends after the user moved focus to another element, for example a header link or an entry | not moved | as in the row of the result |

The states `ready`, `loadingOlder`, and `olderFailed` use the same button element with a different
label, so focus survives the change. The button never has the native `disabled` attribute. The
timeline region is the root element of `ActivityTimeline`.

Focus never moves to the start of the page because of a load (FE-005). Every control works with
the Tab, Enter, and Space keys and has the focus indicator of the design system (FE-004).

## Layout rules

- At a viewport width of 320 CSS pixels the document and `<main>` have no horizontal scrolling (FE-007).
- At a viewport width of 1024 CSS pixels or more, the header with the Activity link causes no
  horizontal scrolling (FE-007).
- A title, a time, and a name wrap inside the entry. No text is cut off or replaced by an
  ellipsis.
- With `prefers-reduced-motion: reduce`, no animation runs on the timeline, on an element inside
  it, or on an element that contains it (FE-008).
- Existing entries keep their DOM nodes and their position when older entries are added (FR-029).

## Requests

The page uses one operation, `GET /api/me/activity`, as `api/enduser/openapi.yaml` (End-User API
2.4.0 or later) defines it. This feature does not change the operation (API-001).

| User action | Request |
|---|---|
| Opens `/activity`; returns to it with Back or Forward; "Try again" after a failed first request | `GET /api/me/activity?limit=25` |
| "Load older activity"; "Try again" after a failed request for older activity | `GET /api/me/activity?limit=25&cursor=<next_cursor of the last response>` |

- One user action sends at most one activity request, except after a change of the user (see
  "Signed-in user"). At most one activity request is pending (FR-027).
- The page sends no request without a user action: no polling, no refresh, and no request before
  the user opens `/activity`.
- When the browser hides the document (`pagehide`), the page aborts the pending request and removes
  the entries, the cursor, and the user in the header before the event ends. When the browser
  restores the document from its back/forward cache (`pageshow` with `persisted`), the page sends the first request again, without
  a cursor. No earlier entry is visible (FR-031).
- The cursor is sent as received. The page does not read it or change it.
- The page sends no other query parameter and no value that selects a user (FR-012).
- The page calls no other operation for the timeline, except `GET /api/me` for the signed-in user.
  The header gets its user from the page and sends no request of its own on `/activity`.

**Signed-in user** (FR-035):

| Moment | Read of `GET /api/me`, not from a cache | Result |
|---|---|---|
| Start of each visit: page opened, restored, or "Try again" from "First request failed" | before the first activity request | The user of the visit. The header shows this user. If the read fails, the page sends no activity request and shows "Activity could not be loaded." |
| `200` of the first activity request, also without entries | after the response, before the page shows a result of it | Same `principal`: the response is shown. Another `principal`: the response and the user are discarded, and a new visit starts. `401`: "Activity could not be loaded.", and the user is removed. Another failure: "Activity could not be loaded." |
| `200` for older activity | after the response, before the page adds an entry | Same `principal`: the entries are added. Another `principal`: the response, the entries, and the cursor are discarded, and a new visit starts. `401`: as a `401` of the activity request. Another failure: "Older activity could not be loaded.", and "Try again" sends the same cursor |

- The order is fixed: read, activity request, read. Equal reads before and after the activity
  request detect an observed change of the signed-in user; they do not prove response ownership on
  their own, because `GET /api/me/activity` returns no owner field. A read that runs at the same
  time as an activity request does not bracket the request.
- Limit: a change to another user and back between two reads is not found.
- One user action starts at most one new visit because of a change of the user. If that visit finds
  another change, the page shows "Activity could not be loaded." without entries and without a user.
  "Try again" starts a new visit (FR-027).
- Each read sends the request header `Cache-Control: no-cache`, so the HTTP cache of the browser does
  not answer it without the broker.
- The header shows no user while the page does not know the user.
- Another response than `200` shows no entry and needs no read after it.

**Response handling**:

| Response | First request | Request for older activity |
|---|---|---|
| `200` with entries | list | entries added below |
| `200` without entries, no `next_cursor` | "No activity yet" | "No older activity" |
| `200` with more new entries than the limit of 200 permits, with or without `next_cursor` | does not occur | entries added up to 200, the limit text |
| `200` without entries, with `next_cursor` | "No activity yet" | nothing added, control stays |
| `404` | "Activity is not available." | "Older activity could not be loaded." |
| `401` | The user is removed: "Activity could not be loaded." | The entries, the cursor, and the user are removed: "Activity could not be loaded." |
| `400`, `5xx`, time-out, no connection | "Activity could not be loaded." | "Older activity could not be loaded." |
| Arrives after the user left, after `pagehide`, or after the request was replaced | ignored | ignored |

Compatibility with later API versions (API-002): the page ignores members that it does not know,
shows a generic entry for an unknown event identifier, and ignores a reference of an unknown type.

## Component interface

```ts
// web/src/types/activity.ts
export interface EventReference { type: string; id: string; display_name: string }
export interface ActivityEntry {
  id: string;
  event: string;
  occurred_at: string;
  attributes: { references?: unknown } & Record<string, unknown>;
}
export interface ActivityPage { data: ActivityEntry[]; next_cursor?: string }

// web/src/services/api/activity.ts
export const ACTIVITY_PAGE_SIZE = 25;
export const activityApi: {
  list(options?: { cursor?: string; signal?: AbortSignal }): Promise<ActivityPage>;
};

// web/src/hooks/useActivityTimeline.ts
export const ACTIVITY_ENTRY_LIMIT = 200;
export type TimelineStatus =
  | 'loading' | 'empty' | 'failed' | 'notAvailable'
  | 'ready' | 'loadingOlder' | 'olderFailed' | 'end' | 'limitReached';
export interface TimelineState {
  status: TimelineStatus;
  entries: ActivityEntry[];
  firstNewId?: string;
  addedCount: number;
}
export function useActivityTimeline(): TimelineState & {
  /** The user of the visit; null while the user is not known. */
  user: UserInfo | null;
  loadOlder(): void;
  retry(): void;
};

// web/src/services/api/consent.ts
// getUserInfo gets options. "fresh" neither reads nor writes the response cache, and sends
// "Cache-Control: no-cache".
getUserInfo(options?: { fresh?: boolean; signal?: AbortSignal }): Promise<UserInfo>;

// web/src/components/layout/AppLayout.tsx
interface AppLayoutProps {
  children: ReactNode;
  header?: React.ComponentType<Record<string, never>> | null;
  /** When set, also to null, the header shows this user and sends no request. */
  userInfo?: UserInfo | null;
}

// web/src/components/activity/ActivityTimeline.tsx
export function ActivityTimeline(props: {
  state: TimelineState;
  onLoadOlder(): void;
  onRetry(): void;
}): React.ReactElement;
```

`ActivityTimeline` makes no request and reads no flag. `web/src/pages/ActivityPage.tsx` joins it
with `useActivityTimeline` inside `AppLayout` and gives the `user` of the hook to `AppLayout`.

## Stories

`web/src/components/activity/ActivityTimeline.stories.tsx` has one story for each row (FR-032).
Each story renders without a network request and passes the accessibility check.

| Story | State and content |
|---|---|
| Loading | `loading` |
| NoActivity | `empty` |
| EntriesWithReferences | `end`, one entry with an agent, a permission set, and a service |
| EntryWithoutReferences | `end`, one entry with a title and a time only |
| SeveralReferencesOfOneType | `end`, one entry with two agents and two services |
| UnknownEvent | `end`, one entry with an event identifier that the web UI does not know |
| OlderAvailable | `ready`, 25 entries |
| LoadingOlder | `loadingOlder`, 25 entries |
| OlderFailed | `olderFailed`, 25 entries |
| FirstRequestFailed | `failed` |
| LimitReached | `limitReached`, 200 entries |
| EndOfHistory | `end`, 30 entries |
| NotAvailable | `notAvailable` |

Two further stories cover extreme content. ManyReferences shows `limitReached` with 200 entries of 64
references each, every name 255 characters long (the largest page that the API permits, see
[data-model.md](../data-model.md#volume)). LongName shows a name of 255 characters without a space at
a width of 320
pixels.

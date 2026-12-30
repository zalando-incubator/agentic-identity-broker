# Research: Activity Timeline Page Behind a Feature Flag

**Date**: 2026-12-20 | **Spec**: [spec.md](./spec.md) | **Plan**: [plan.md](./plan.md)

The spec has no open clarification. It gives three decisions to planning: the flag library
(FE-011), the need for an ADR (FR-034), and the technical design. Each section below gives one
decision, its rationale, and the alternatives.

Facts about the libraries come from the published npm packages, which were read for this plan:
`@openfeature/web-sdk` 1.10.0, `@openfeature/react-sdk` 1.4.1, `@openfeature/core` 1.12.0, and
`@openfeature/localstorage-provider` 0.1.2.

## R1 — Flag library

**Decision**: Use the OpenFeature Web SDK with the OpenFeature React SDK and the OpenFeature
`localStorage` provider. The feature adds four dependencies to `web/package.json`:

| Package | Version | License | Role |
|---|---|---|---|
| `@openfeature/core` | `^1.12.0` | Apache-2.0 | Shared types. Peer dependency of the Web SDK |
| `@openfeature/web-sdk` | `^1.10.0` | Apache-2.0 | Flag evaluation API for the browser |
| `@openfeature/react-sdk` | `^1.4.1` | Apache-2.0 | `OpenFeatureProvider` and `useOpenFeatureClient` |
| `@openfeature/localstorage-provider` | `^0.1.2` | Apache-2.0 | Provider that reads and writes `localStorage` |

The provider declares `tslib` as a dependency. Its browser build does not import it.

**Rationale**:

- FE-011 requires an established, vendor-neutral open-source library that works without a flag
  service. OpenFeature is a vendor-neutral standard of the CNCF. The provider needs no service:
  it reads `localStorage` only.
- All four packages have the Apache-2.0 license, which the project already uses for dependencies.
- Size: the four packages add 32.7 kB of minified code, 9.4 kB with gzip. The measurement used
  esbuild 0.28.1 with React as an external module.
- The React SDK supports React 19 (`react >=16.8.0`). The provider supports the Web SDK from
  `1.6.0`.
- The React SDK has `OpenFeatureTestProvider`, so component tests set a flag without `localStorage`.

**Risk**: The provider has a version below `1.0.0`, so its API can change in a minor version. Only
one module of the web UI uses the provider ([contracts/preview-flag.md](./contracts/preview-flag.md#module-interface)).
A change of the provider changes that module only.

**Alternatives considered**:

- Own code on `localStorage`: FE-011 forbids a mechanism of the web UI's own.
- The `InMemoryProvider` of the Web SDK with own storage code: the storage part is again a
  mechanism of the web UI's own.
- Unleash, GrowthBook, flagd, or the OFREP provider: each needs a flag service (SR-006, FR-008).
- A build-time flag (Vite environment variable): the user cannot switch it (FR-002).

## R2 — Flag type, stored key, and stored value

**Decision**: The Activity Page Flag is a boolean flag with the key `activity`. The provider gets
the prefix `feature.`, so the stored key is `feature.activity`, the same text as the query
parameter. The value `on` stores the text `true`. The value `off` removes the entry.

**Rationale**:

- The provider resolves a boolean flag only from the exact texts `true` and `false`. Every other
  text raises a parse error in the provider, and the SDK then returns the default, `false`
  (SR-002).
- Removing the entry for `off` gives two stored states only: absent and `true`. The web UI stores
  nothing in the default state (FR-005, SR-005).
- One name for the parameter and the stored key makes the flag easy to find in the browser tools.

A manual edit to any other text, `on` included, gives the state off. Approval item STORE in
[plan.md](./plan.md#approval-items).

**Alternatives considered**:

- A string flag with the stored texts `on` and `off`: matches the parameter values, but a string
  flag has no closed set of values in the provider, so the web UI must compare texts itself.
- The default prefix `openfeature.`: works, but the stored key then differs from the parameter.
- Storing `false` for `off`: adds a third stored state without a use.

## R3 — The flag is ready before the first render

**Decision**: `web/src/main.tsx` calls one start function before `ReactDOM.createRoot(...).render`.
The function applies the query parameter, changes the address, and registers the provider with
`OpenFeature.setProvider`. All steps are synchronous.

**Rationale**: FR-003 requires the switch on the same page load, before the navigation is shown.
The provider has no `initialize` function. For such a provider, `setProvider` sets the status
`READY` in the same call (read in `@openfeature/core` 1.12.0). The first evaluation in the first
render therefore returns the stored value. No loading state and no suspense boundary are needed
for the flag.

The start function also runs before React Router reads the address. The router never sees the
parameter, and the redirect from `/` to `/delegations` cannot carry it.

**Alternatives considered**:

- Applying the parameter in a React effect: the first paint shows the old state (FR-003).
- `setProviderAndWait` with an awaited render: not necessary, because the provider is ready at
  once.

## R4 — Reading the parameter and changing the address

**Decision**: A pure function reads the raw query string and returns the switch and the new query
string ([contracts/preview-flag.md](./contracts/preview-flag.md#parameter-rules)).

- It splits the raw query at `&` and decodes each name and value by the form-encoding rules.
- A switch applies only when exactly one segment has the name `feature.activity` and its value is
  exactly `on` or `off`.
- When a switch applies, the function removes that one segment and joins the other raw segments
  again. It does not encode them again.
- The start function then calls `history.replaceState(history.state, '', path + query + hash)`.

**Rationale**:

- FR-004 requires that the path, the other parameters, and the fragment stay as they are. Joining
  the untouched raw segments keeps each byte. `URLSearchParams.toString()` can change the encoding
  of other parameters, such as a `session_token`.
- `replaceState` adds no history entry and causes no page load (US2.2).
- The start function removes the parameter also when `localStorage` rejects the write. The address
  is then clean, and the flag is off (FR-009).

**Ignored parameters stay in the address**: FR-004 removes the parameter "after the web UI applied
it". A parameter that FR-006 ignores is not applied, so the web UI does not touch the address. No
text of an ignored parameter is stored, shown, or run (SR-003). Approval item PARAM in
[plan.md](./plan.md#approval-items).

**Return address of the consent page** (SR-003): `AgentGrantDetailPage` stores its full address in
`sessionStorage` before a service login (`handleServiceLogin` calls `saveConsentSelections`). An
ignored parameter is still in that address, so its text would be stored. The page therefore removes
every `feature.` parameter from the address that it stores, with a second pure function of the same
module. The function has the same segment and decoding rules, so one module knows the prefix. It
keeps the `session_token`, the other parameters, and the fragment. The other pages build their
return address from the origin and a path only.

**Limit of the network guarantee** (FR-008): the start function cannot recall requests that the
browser already sent. The navigation request has the query, and `web/index.html` preloads three
fonts before `main.tsx` runs, so their `Referer` header can have it also. The guarantee covers what
the web UI controls: no additional request, and no flag in an API parameter, header, or body. The
address can appear in server logs. The parameter holds no personal data and no secret.

**Alternatives considered**:

- Limiting SR-003 to the storage of the flag: leaves text from a link of another person in
  `sessionStorage`, and the correction is one call.
- Removing every `feature.*` parameter from the address at the page load: changes addresses that the
  web UI did not act on, and it removes parameters of a later web UI version that this version does
  not know.
- A React Router navigation with `replace`: needs a rendered router, which is too late for FR-003.

## R5 — One evaluation for each page load

**Decision**: A component `PreviewFlagsProvider` at the application root evaluates each registered
Preview Flag one time, at its first render. It gets the client with `useOpenFeatureClient` of the
React SDK, calls `getBooleanValue(name, false)` for each registered name in the initializer of one
`useState`, and never sets that state again. It gives this immutable snapshot to the components
through a React context. Components read a flag only with `usePreviewFlag(name)`.

**Rationale**:

- `useBooleanFlagValue` of the React SDK returns a live value. It evaluates when its component
  mounts, again when the ready handler fires directly after the mount, on provider events, and when
  its component renders again. This was tested with the versions above, the
  production build of React, and jsdom: after the stored entry was removed, a render of the same
  provider tree changed the hook from `true` to `false`. A snapshot in the same tree stayed `true`.
  A live value in the context can thus remove the route of an open tab.
- Each page renders its own `AppLayout`, so the header mounts again on each navigation. A hook in
  the header would read the stored value again. A hook at the router can keep an earlier value.
  After a switch in another tab, the header can show the Activity link while the route still shows
  "Page Not Found".
- One evaluation at the root gives the link and the route the same value. It also gives the
  behavior of the spec for two tabs: a tab uses a new value after its next full page load.
- FE-012 requires one way to ask for a flag. `usePreviewFlag` is that way. A later Preview Flag
  adds one name to the registry. Removing a flag removes the name and the `usePreviewFlag` calls.

**Alternatives considered**:

- `useBooleanFlagValue` in each component: the inconsistent state above.
- `useBooleanFlagValue` at the root, with its live value in the context: the value can change without
  a page load, as the test above shows.
- A `storage` event listener that updates open tabs: the spec does not ask for it, and an open
  timeline would disappear while the user reads it.

## R6 — Navigation link and route

**Decision**:

- The navigation is the `Header` function inside `web/src/components/layout/AppLayout.tsx`. It
  adds `{ label: 'Activity', href: '/activity' }` after "Third-Party Sessions" when the flag is on.
- `web/src/App.tsx` registers the route `/activity` only when the flag is on. When the flag is
  off, the address falls through to the existing `*` route with `ErrorPage` (FR-007).
- `ActivityPage` is a lazy page, as the other pages are. With the flag off, the browser does not
  load its code.

**Rationale**: The existing `*` route already gives the "Page Not Found" page with the navigation.
A missing route needs no second "not found" code path. The link uses the existing rule for the
current page (`location.pathname === link.href` and `aria-current="page"`), as FR-010 requires.

The broker serves the SPA for every browser `GET` outside the reserved API namespaces, so
`/activity` works by its address without a broker change (FR-011, ADR `035-root-mounted-spa`).

## R7 — The rule "the `404` decides the link" is replaced for the web UI

**Decision**: While the flag exists, the link depends on the flag alone (FR-010). The feature
changes no ADR for this.

**Rationale**: The rule is Clarification 2 of `specs/20261202-084134-activity-read-path/spec.md`.
No ADR and no section of `ARCHITECTURE.md` states it. Clarification 5 of this spec replaces it for
the web UI. The `404` of the operation keeps its meaning for API clients, and
`docs/api/enduser-api.md` stays correct. The new ADR of R15 records that the rule must be decided
again when the flag is removed.

## R8 — Activity API in the web UI

**Decision**: A new service `web/src/services/api/activity.ts` has one method. It sends
`GET /api/me/activity` through the existing `apiClient` with `limit=25` and an optional `cursor`,
and it accepts an `AbortSignal`. The types are in `web/src/types/activity.ts` and follow the
schemas `ActivityPage`, `ActivityEntry`, and `EventReference` of `api/enduser/openapi.yaml`.

- The service does not use `apiCache` (SR-005, FR-031).
- The service sends no parameter other than `limit` and `cursor` (FR-012). The broker rejects
  every other query parameter with `400`.
- The existing response interceptor turns `401`, `403`, `404`, `409`, `410`, `5xx`, and a missing
  response into an `ApiError` with a status (`0` without a response). For `400` it rejects with the
  response body, which has no `status`. The page needs only the status `404`. It handles every
  other value, and an absent one, as a failed request. It never shows the message of a response
  (FR-021, SR-007).

**Rationale**: This is the pattern of `sessions.ts` and `approvals.ts`. The interceptor already
gives the status `404` that FR-022 needs.

## R9 — Timeline state and request rules

**Decision**: A hook `useActivityTimeline` holds the state of the page in a reducer. The states
are those of the state diagram in the spec ([data-model.md](./data-model.md#timeline-state)).

- **One request at a time** (FR-027): a ref holds the pending request. The functions `loadOlder`
  and `retry` return at once when the ref is set. The ref changes in the same call, before React
  renders again, so two activations in one frame send one request (US3.2).
- **Leaving the page** (FR-030): the hook aborts the pending request when the page unmounts. A
  response is applied only when its request is still the pending one. An aborted or replaced
  request changes no state and shows no message (US4.4).
- **Back/forward cache** (FR-031): a navigation to another document does not unmount React. The
  browser can keep the document and restore it with Back or Forward, with the old entries and the
  old cursor, also when a different user is signed in. `Cache-Control: no-store` of the API applies
  to the response, not to the document. The hook therefore listens to two events of `window`:
  - On `pagehide`, it aborts the pending request, clears the pending ref, and sets the state to
    `loading` without entries, without a cursor, and without a user (R18). It does this for each `pagehide`. When
    the browser discards the document, the reset has no effect.
  - On `pageshow` with `persisted` equal to `true`, it sends the first request, as a new visit does.
    It ignores the `pageshow` of a normal load, because the mount already sent the request.

  The state change on `pagehide` is inside `flushSync` of `react-dom`. A normal state update
  renders later, and the browser can freeze the document first. The old entries are then visible for
  a moment after the restore. A test with jsdom showed this: directly after the event, the old text
  was still in the DOM without `flushSync`, and it was gone with `flushSync`.
- **Limit** (FR-028): the hook keeps at most 200 entries. It drops the entries of a response that
  would exceed 200. The state is "limit reached" when the page has 200 entries and the last
  response had a cursor or lost entries to the limit. This state has precedence over the end of the
  history: 190 entries and a last response of 15 new entries without a cursor give "limit reached".
  190 entries and a last response of 10 give the end of the history. With 25 entries for each
  request, 200 entries need 8 requests (US3.3).
- **Each entry one time**: the hook ignores an entry whose `id` is already on the page. The API
  does not repeat entries, and this check keeps the list keys unique in every case.
- **Append only** (FR-029): the list uses the entry `id` as the React key and adds new entries at
  the end. React keeps the existing DOM nodes.
- **No storage** (FR-031, SR-005): entries and cursors exist only in the state of the mounted
  hook. The hook writes nothing to `localStorage`, the response cache, the address, or the
  console.
- **A cursor without entries**: the hook keeps the new cursor and the control (edge case of the
  spec).

**React StrictMode**: In the development server, StrictMode mounts, cleans up, and remounts each
component synchronously. Because R18 awaits `GET /api/me` before the first activity request,
StrictMode aborts and resends the initial `GET /api/me` read before `GET /api/me/activity` starts.
This is development behavior of React. The production build sends each request once, and the
request counts of US3.3 and US4.3 apply to it.

**Alternatives considered**:

- A data-fetching library (for example TanStack Query): ADR `006-frontend-stack` decides on React
  hooks without an external state library, and such a library keeps responses in a cache
  (SR-005).
- `useState` for each value: the transitions of FR-019 to FR-028 are easier to test as one
  reducer.

## R10 — Generic entry

**Decision**: Three pure functions in `web/src/components/activity/presentation.ts` give the
content of an entry.

- **Title** (FR-014): replace each `.` and `_` of the event identifier with a space, and write the
  first character in upper case. The rule knows no event.
- **Time** (FR-015): `new Intl.DateTimeFormat(undefined, { dateStyle: 'medium', timeStyle: 'short' })`.
  In the locale `en-US` and the time zone UTC this gives "Dec 2, 2026, 10:15 AM". The entry shows
  the text in a `<time>` element whose `dateTime` attribute has the `occurred_at` value of the
  response.
- **Names** (FR-016): read `attributes.references` only. Keep a reference when its `type` is
  `agent`, `permission_set`, or `service` and its `display_name` is a non-empty string. Group by
  type in that order. Sort the names of a group with `Intl.Collator`. The label is "Agent" or
  "Agents", "Permission set" or "Permission sets", "Service" or "Services".

React writes each text as a text node. The components use no `dangerouslySetInnerHTML`, build no
link from a name, and put no name into a `style` or `className` (FR-017, SR-004).

**Space before "AM"**: Some ICU versions write a narrow no-break space (U+202F) before "AM".
Tests do not depend on that character. Unit tests compare with the output of `Intl` in the test
runtime for a fixed locale and time zone. Playwright text matching treats every white-space
character as one space.

**Alternatives considered**:

- `date-fns` formats: the project has the library, but FE-010 requires the browser locale, and
  `Intl` gives it without locale data in the bundle.
- A table of titles for known events: that is issue #528.

## R11 — Structure, focus, and announcements

**Decision** ([contracts/activity-timeline-ui.md](./contracts/activity-timeline-ui.md)):

- The page has the heading "Activity" (`h1`) and one ordered list (`ol` with `role="list"`). Each
  entry is one `li` (FE-003). The title is plain text in the entry, not a heading: 200 headings
  would fill the heading navigation of a screen reader.
- The names are a description list (`dl`): the label is the term, and the names are the
  description.
- After older entries are added, the hook result names the first new entry. The timeline moves
  focus to its `li`, which has `tabIndex={-1}` (FE-005). After a failed request for older
  activity that keeps the entries, focus moves to "Try again". After a `401` or a change of the user,
  the footer area is gone, and focus moves to the timeline region. If the user moved focus to
  another element while the request was pending, focus does not move.
- The explicit `role="list"` keeps the list semantics in Safari, which drops them for a list without
  markers. The lint rule `jsx-a11y/no-redundant-roles` reports it, so the element has one inline
  exception with this reason.
- One `role="status"` region, which stays in the page, announces "Loading activity" and
  "N older events loaded" ("1 older event loaded" for one). Failures are `role="alert"` (FE-006).
- The control for older activity is a design-system `Button`. While the request is pending it has
  `aria-disabled="true"`, ignores activation, and has the label "Loading older activity" (FR-024).
  It does not use the native `disabled` attribute: a browser removes focus from a disabled button.

**Rationale**: A live region that is in the page before its text changes is announced reliably.
Focus on the first new entry keeps a keyboard user at the reading position (US3.4).

## R12 — Design system

**Decision**: The feature adds no component to the design system. The timeline is specific to the
activity API (Constitution XI, spec "Component Classification").

| Need | Design-system part |
|---|---|
| "Load older activity", "Try again" | `primitives/Button` |
| Loading placeholders | `feedback/Skeleton`, one element for each placeholder, with `aria-hidden="true"` and without its own `role`, `aria-label`, and `aria-live`; the status region has the text |
| "No activity yet", "Activity is not available." | `feedback/EmptyState` |
| "Activity could not be loaded.", "Older activity could not be loaded." | `feedback/InlineError` with a `Button` beside it |
| Entry container | A bordered list item with semantic tokens (see the review below) |
| Spacing and width | `layout/Stack` outside the list, and spacing utilities inside it |

- The application wrapper `web/src/components/ui/InlineError.tsx` is not used: the user can
  dismiss it, and the retry control would then be lost.
- The components use semantic tokens only (FE-002). They copy no raw palette class from existing
  pages.
- Long names wrap with `break-words` and `min-w-0`. No entry text uses `truncate` (FE-007).

**Review of the design-system documents** (Phase 2): `INDEX.md`, `DECISION_TREES.md`,
`COMPONENT_PAIRING_GUIDE.md`, `COMMON_MISTAKES.md`, and `ACCESSIBILITY_GUIDE.md` were read against
the table above.

| Part | Result |
|---|---|
| `Button` | Used. Variant `outline`: "Load older activity" and "Try again" are supporting actions, and the page has no primary action. The part styles only the native `disabled` state, so the timeline adds `aria-disabled:` variants |
| `Skeleton` | Used as planned. Each placeholder has `data-testid="activity-placeholder"` |
| `EmptyState` | Used as planned, with the size `default` |
| `InlineError` | Used as planned. It has its own `role="alert"` |
| `Card` | Not used. It renders only `div`, `section`, or `article`, and the entry must be the `li` itself, which gets the focus. A `Card` inside the `li` would put the focus ring on another element than the border. The replacement is a bordered `li` with the same tokens as the variant `bordered` |
| `Stack` | Used for the vertical spacing of the timeline region. It renders a `div`, so it does not replace the `ol`. The list uses `space-y-4` |

The feature adds no universal component to the design system.

**Tokens**, from `web/src/design-system/docs/TOKEN_GUIDE.md`. The utility has the prefix of the
property, because Tailwind builds it from the full token name:

| Need | Token | Utility |
|---|---|---|
| Entry border | `border-primary` | `border-border-primary` |
| Entry background | `bg-elevated` | `bg-bg-elevated` |
| Entry title | `trust-deep` | `text-trust-deep` |
| Entry time, group labels, introduction, end and limit texts | `text-secondary` | `text-text-secondary` |
| Group names | `neutral-700` (body text) | `text-neutral-700` |
| Error text | `error-dark`, and `error-primary` for its icon | Both come from `InlineError` |
| Focus indicator | `trust`, the value of `border-focus` | `focus:ring-2 focus:ring-trust focus:ring-offset-2`, as `Button` has it |

**Reduced motion** (FE-008, US5.2):

- Each placeholder stops its pulse with `motion-reduce:animate-none`. The timeline uses single
  `Skeleton` elements: with `count` above 1, `Skeleton` gives `className` to its wrapper, and the
  pulse continues. The pending control shows text, not the spinner of `Button`.
- `AppLayout` wraps every page in the class `animate-fade-in-up`, which moves and fades the page
  content for 0.6 s. No rule switches it off for the reduced-motion preference. The timeline is
  inside that wrapper, so it moves on each visit. The feature adds one rule to
  `web/src/styles/index.css` that sets `animation: none` for this class under
  `prefers-reduced-motion: reduce`. The rule also applies to the other pages. This is the minimum
  correction for the feature path (Constitution, Feature Scope). Approval item MOTION in
  [plan.md](./plan.md#approval-items).

**Header at 320 CSS pixels** (FE-007, US5.1): the `Header` function of `AppLayout.tsx` is about
650 pixels wide in a 320 pixel viewport. Its title renders larger than its `text-base` class, and
its user block does not shrink. Below `md`, the feature hides the name and email, removes the
padding and border of the user block, and reduces the gap. Below `xl`, it applies the `text-base`
size to the title. This is the minimum correction for the feature path. Approval item HEADER in
[plan.md](./plan.md#approval-items).

**Header with four links** (FE-007, US5.1): measured in Chromium with the built web UI, a mocked
API, and the name and email `user@example.com`. The width depends on the length of the name.

| Header | Width that the document needs from `md` |
|---|---|
| Three links (before the feature) | 993 pixels |
| Four links, large title | 1070 to 1078 pixels |
| Four links, `text-base` title below `xl` | 855 pixels |

The smaller title starts at `xl` and not at `lg`, because the header with the large title does not
fit at 1024 pixels. The overflow from 768 to about 854 pixels stays with #781.

**Alternative considered**: Hide the name and email below `lg` also. The header then fits at every
measured width, but every page loses the name and email at more widths. The maintainer chose the
smaller title only.

**Alternative considered**: Leave the page animation and limit US5.2 to elements inside the
timeline. Rejected: the user sees the timeline move, and FE-008 allows no animation of it.

## R13 — Storybook story and its accessibility check

**Decision**:

- `ActivityTimeline` is a component without a network call. It gets the timeline state and the
  two actions as props. `ActivityPage` joins it with `useActivityTimeline`.
- `web/src/components/activity/ActivityTimeline.stories.tsx` has one story for each state of
  FR-032 ([contracts/activity-timeline-ui.md](./contracts/activity-timeline-ui.md#stories)). The
  stories set `parameters.a11y.test` to `'error'`.
- `web/.storybook/main.ts` gets one more story pattern,
  `../src/components/activity/**/*.stories.@(ts|tsx)` (FE-001). The story imports only through
  aliases that Storybook already has. `ActivityTimeline` reads the entry limit from the module of the
  hook, and that module imports `@services`, so `main.ts` also gets this alias of the application.
- A Vitest test, `ActivityTimeline.stories.test.tsx`, composes the stories with `composeStories`
  of Storybook and the project annotations, including those of `@storybook/addon-a11y`. It runs
  each story and fails on an accessibility violation. The test runs in `just web-test` and in CI.
  Outside the Vitest mode of Storybook, the addon does not throw. It adds a report to the story, and
  the test checks this report. One story with a violation shows that the test can fail. The option
  `resultTypes: ['violations']` of axe runs every rule and does not describe the passing elements,
  which takes most of the time for 200 entries in jsdom.
- Phase N runs `npm run build-storybook` one time to show that Storybook finds and builds the
  story.

**Rationale**: The repository has no Storybook job in CI and no Storybook test runner. FR-032 and
SC-008 require an automated check for each state. Portable stories run the same stories with the
same accessibility engine (axe) in the existing Vitest setup, without a new tool.

**Limits**, stated so that nobody reads more into the check:

- jsdom has no layout, so axe cannot measure color contrast there. FE-009 is met by semantic
  tokens whose contrast the design system documents, and by one check of each story in the
  accessibility panel of Storybook in Phase N.
- T066 must prove the check can fail in jsdom by confirming that a deliberately violating story
  fails the test. If the `@storybook/addon-a11y` annotations do not fail a story outside browser
  mode, stop and ask the maintainer before adding a dependency or changing A11Y.

Approval item A11Y in [plan.md](./plan.md#approval-items).

**Alternatives considered**:

- `@storybook/addon-vitest` with the browser mode of Vitest: checks contrast too, but adds a
  browser test stack to `web/` and a CI job, and it would run every design-system story. That is
  tooling for the whole catalog, not for this feature.
- Moving the timeline into the design system: the spec rejects it (FE-001).

## R14 — Browser acceptance tests

**Decision**: One file, `tests/e2e/frontend/activity_timeline_test.go`, has one `It` for each of
the 22 acceptance scenarios. A page object `tests/e2e/pages/activity_page.go` holds the selectors.

- **Mode**: the outer `Describe` has `Label("built-frontend")`, as `agent_icons_test.go` has. The
  scenarios open the address of their own broker, so they do not go through the Vite proxy, which
  adds `X-Remote-User` in the dev mode. The suite sets that header only in the built mode, and the
  dev mode (`just test-e2e-frontend-dev`) excludes only the specs with this label.
- **Broker**: each scenario builds its broker with `bootstrap.NewTestServerBuilder` on
  `GetTestStorage()`, as `incremental_authorization_test.go` does. A small fixture function sets
  the ledger settings on a configuration; `fixtures.DomainEventConfig` uses the same function.
  US4.3 sets `domain_events.enabled` to `false`. The scenarios run in the built mode
  (`just test-e2e-frontend`), as the other scenarios with an own broker do.
- **Entries**: `helpers.AppendDomainEvent` stores occurrences through the production port
  `GetTestStorage().DomainEvents()`, with set instants and with or without `references`. Retention
  deletes by storage time, not by event time, so an entry dated December 2, 2026 stays.
- **Cast**: Alice is `fixtures.DefaultPrincipal()`. Bob is `fixtures.AnotherPrincipal()` in a
  second browser context with his own `X-Remote-User` header (US2.5).
- **Flag**: each browser context starts without stored data, so the flag is off. A scenario
  switches it on by a visit with `feature.activity=on`. US2.3 closes the page and opens a new one
  in the same context.
- **Slow and failing requests**: `page.Route` on `**/api/me/activity*` holds, fails, or continues
  a request, as `selection_preservation_test.go` does for other operations. The same handler
  counts the requests (US2.1, US2.4, US3.2, US3.3, US4.3).
- **Rendering**: the suite already sets the locale `en-US`, the time zone UTC, and a viewport of
  1280 pixels. US5.1 sets 320 pixels, then 1024 pixels. US5.2 uses `EmulateMedia` with reduced motion and reads
  `document.getAnimations()` in each loading state and after each response.

**Not in the browser tests**: a restore from the back/forward cache. The Chromium of Playwright
does not restore a page from that cache: `pageshow` after Back has `persisted` equal to `false`. The
hook tests send the two events, and the [quickstart](./quickstart.md) has a manual step.

No scenario needs a new production API. The test plan with the mapping table is in
[plan.md](./plan.md#testing-strategy).

## R15 — One ADR for the Preview Flag mechanism

**Decision**: The feature adds one ADR with the slug `web-ui-preview-flags`. Phase 2 creates the
file as `adrs/<UTC creation time>-web-ui-preview-flags.md` with the status "Accepted". Later text
refers to it by that full file stem. The ADR extends `006-frontend-stack` and supersedes nothing.

The ADR records:

1. A Preview Flag is a switch of the web UI for one browser, off by default, switched with
   `feature.<name>=on` or `feature.<name>=off`, and kept in `localStorage`.
2. A Preview Flag is never an access control, and the broker does not know it. No requirement may
   rely on a flag to keep data from a user. The web UI adds no flag to an API request, but the
   address with the parameter can appear in server logs (R4).
3. The web UI evaluates flags through the OpenFeature Web SDK and React SDK with the `localStorage`
   provider (R1). It evaluates each flag one time for each page load and keeps an immutable snapshot
   (R5). Components ask with `usePreviewFlag` only.
4. A flag is temporary. The feature that completes a preview removes the flag, its name in the
   registry, and its documentation. For the Activity Page Flag, that feature decides again how the
   web UI learns that a deployment offers activity (R7).

**Rationale**: FR-034 gives this decision to planning. Constitution II requires an ADR for a major
decision and for a pattern that later work must follow. The feature adds a library category that
`006-frontend-stack` does not have, and a mechanism that later previews reuse (FE-012). Without an
ADR, the rule "never an access control" exists only in a spec that a later feature does not read.

**Alternative considered**: `ARCHITECTURE.md` text only. Rejected: the library choice and the
security rule are decisions that later features must follow, which is the purpose of an ADR.

## R16 — Documents that change

| Document | Change |
|---|---|
| `adrs/<UTC creation time>-web-ui-preview-flags.md` | New ADR (R15) |
| `ARCHITECTURE.md` section 3.1.2 | The route `/activity`, the Preview Flag mechanism, and the rule that a flag is never an access control (FR-034) |
| `ARCHITECTURE.md` section 10 | The new ADR |
| `ARCHITECTURE.md` section 12 | Glossary terms Preview Flag, Activity Page Flag, Activity Timeline, Generic Timeline Entry |
| `AGENTS.md` | The four glossary terms and the ADR index row |
| `web/AGENTS.md` | Source structure, the route, the activity endpoint, the flag modules, and the Storybook sentence that limits stories to the design system |
| `tests/e2e/frontend/AGENTS.md`, `tests/e2e/AGENTS.md` | The page object `activity_page.go` |
| `docs/guides/view-your-activity.md`, `assets/docusaurus/sidebars.js` | New end-user page (FR-033): the Activity page is a preview, the two addresses, the choice belongs to one browser, and the page needs a deployment that records activity |

The feature changes no OpenAPI document, no configuration document, no example configuration, no
Helm file, and no migration (FR-008, API-001). It changes no Go file under `internal/` or `cmd/`,
so `docs/reference/telemetry.md` does not change.

## R17 — Findings outside the feature

These findings are not tasks of this feature (Constitution, Feature Scope & Deferred Findings).
The maintainer decides whether to file an issue for each. Each finding has an issue.

1. `web/src/components/layout/Header.tsx` is not used by the application. The navigation is the
   `Header` function in `AppLayout.tsx`. The unused file has an old list of links and its own test
   ([#826](https://github.com/zalando-incubator/agentic-identity-broker/issues/826)).
2. `LoadingFallback` in `web/src/App.tsx`, `ErrorPage.tsx`, and the header in `AppLayout.tsx` use
   raw palette classes (`blue-500`, `blue-600`, `slate-700`), which Constitution XI forbids for
   new code ([#796](https://github.com/zalando-incubator/agentic-identity-broker/issues/796)). This feature does
   not copy them.
3. The design-system documents require that all animations respect the reduced-motion preference,
   but the shared components and styles do not do this
   ([#827](https://github.com/zalando-incubator/agentic-identity-broker/issues/827)). R12 corrects the page entry
   animation only, because the timeline needs it.
4. The repository builds and checks Storybook in no CI job. R13 adds a check for the stories of
   this feature only ([#828](https://github.com/zalando-incubator/agentic-identity-broker/issues/828)).
5. The header is too wide at viewport widths from 768 to about 990 pixels. R12 reduces the range
   but does not remove it
   ([#781](https://github.com/zalando-incubator/agentic-identity-broker/issues/781)).
6. The API client drops the status of `400`, `422`, and `429` responses
   ([#782](https://github.com/zalando-incubator/agentic-identity-broker/issues/782)). R8 handles an
   absent status.
7. After a change of the signed-in user, the other pages of the web UI can show data of the earlier
   user: `apiCache` keeps `/me` and the delegations for five minutes, and a restore from the
   back/forward cache keeps the whole page
   ([#815](https://github.com/zalando-incubator/agentic-identity-broker/issues/815)). R18 corrects
   `/activity` only.
8. A toast message at the top right covers links of the main navigation for about four seconds,
   also the Activity link ([#825](https://github.com/zalando-incubator/agentic-identity-broker/issues/825)).

## R18 — One user for each visit

**Decision** (FR-035): `useActivityTimeline` holds the user of the visit.

1. A visit first reads `GET /api/me` with `consentApi.getUserInfo({ fresh: true })`, which neither
   reads nor writes `apiCache` and sends the request header `Cache-Control: no-cache`. It then sends
   the first activity request.
2. After each `200` of an activity request, the first one included, and before it changes the state,
   the hook reads the user again in the same way. If the `principal` is the same, it applies the
   response. If not, it discards the response, the entries, the cursor, and the user and starts a new
   visit.
3. One user action starts at most one such new visit. If that visit also finds another `principal`,
   the hook gives `failed` without entries and without a user (FR-027).
4. A `401` of the activity request or of a read gives `failed` without entries and without a user.
   Another failure of the read after a response discards the response. It gives `failed` for the
   first response and `olderFailed` for a response for older activity.
5. The hook returns the user. `ActivityPage` gives it to `AppLayout` with the new optional property
   `userInfo`. When the property is set, the header shows this user and does not call `useConsent`.
   The other pages do not set it and do not change.

**Rationale**:

- A cursor is not bound to a user. The example `cursorOfAnotherUser` of `api/enduser/openapi.yaml`
  shows a `200` with the entries of the reader for the cursor of another user. The session can change
  in another tab, and the open document gets no event. Without a check, one list can hold the entries
  of two people.
- No response of the activity API names its user, and API-001 excludes an API change. `GET /api/me`
  is the only source.
- Each activity request is between two reads. If both reads give the same user, and the user did not
  change and change back between them, the response belongs to that user. The read before the first
  request alone is not sufficient: the user can change before the broker answers. If the new user
  has only one page, no later action then finds the wrong name. The read after the first response
  alone is also not sufficient: the user can change between the response and the read.
- `apiCache` is not the only cache. The `/me` handler of the broker sets no `Cache-Control`, and a
  proxy can add one, for example `private, max-age=300`. A test with Chromium and Axios 1.20.0
  showed the result: after a change of the user, a plain request returned the earlier user from the
  HTTP cache and sent nothing to the server. With the request header `Cache-Control: no-cache`, the
  request went to the server and returned the new user. The activity API already sends `no-store`.
- The header and the entries must name the same person. `useConsent` reads only on mount, and
  `getUserInfo` keeps `/me` for five minutes. The header can thus show the earlier user after a
  restore and also after a normal navigation to `/activity`. One source for both removes the
  difference.
- After a `401` the page does not know who is at the browser. Without entries it fails closed.

**Cost**: two small requests for the first entries, and one for each load of older activity. The
header no longer requests the delegations on this page.

**Limits**: A change to another user and back between two reads is not found. The response of the
other user can then be on the page under the name of the first user. An open page without an action
keeps its entries, because the page does not refresh by itself. These limits are not specific to
this page: the other pages do not compare the user at all. A solution for all pages belongs to
[#815](https://github.com/zalando-incubator/agentic-identity-broker/issues/815).

**Tests**: hook tests with a principal that changes between the requests, and
`web/src/pages/ActivityPage.test.tsx`, which renders the whole page with the real header.

**Alternatives considered**:

- Clearing `/me` in `apiCache` and a refetch in `useConsent`: the header and the timeline then have
  two reads that can give two users.
- `Cache-Control: no-store` on the `/me` response of the broker: also correct, but a broker change,
  which this feature excludes. The request header needs no broker change and does not depend on a
  proxy.
- An unlimited number of new visits until two reads agree: rejected. One action could then send any
  number of requests, against FR-027.
- A user member in the activity response, or a cursor that is bound to a user: the better solution
  for every client, but an API change (API-001).
- Initials instead of the profile picture on `/activity`, so that the page loads nothing from another
  origin: rejected. The same header loads the same picture on every other page, so the user gains no
  privacy, and the header changes between pages. SR-006 covers the timeline and the flag code.

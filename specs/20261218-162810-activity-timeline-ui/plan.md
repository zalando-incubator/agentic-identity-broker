# Implementation Plan: Activity Timeline Page Behind a Feature Flag

**Branch**: `jb/friendly-archimedes-q4f2ij` | **Date**: 2026-12-20 | **Spec**: [spec.md](./spec.md)

**Input**: Feature specification from `/specs/20261218-162810-activity-timeline-ui/spec.md`

## Summary

A signed-in user sees their activity on a page of the web UI. The feature adds the link "Activity"
to the navigation and a timeline at `/activity`. The timeline reads `GET /api/me/activity` and
shows each entry in a generic form: a title from the event identifier, the event time, and the
recorded names of the related agent, permission set, and service.

The page is off by default. A user switches it on or off for one browser with the query parameter
`feature.activity=on` or `feature.activity=off`. The web UI keeps the choice in `localStorage` and
evaluates it through the OpenFeature Web SDK and React SDK with the OpenFeature `localStorage`
provider ([research R1](./research.md#r1--flag-library)). The flag changes only what the web UI
shows. It is not an access control.

The feature changes the web UI, its browser tests, and documents. It changes no Go code of the
broker, no API, no configuration, no Helm file, and no migration. It adds four npm dependencies
and one ADR for the Preview Flag mechanism
([research R15](./research.md#r15--one-adr-for-the-preview-flag-mechanism)).
[research.md](./research.md) holds the design decisions (R1 to R18).

## Technical Context

**Language/Version**: TypeScript and React 19 (versions from `web/package.json`). Go only for the browser tests (version from `go.mod`).
**Primary Dependencies**: React Router 7, Axios 1, Tailwind CSS 4, and the design system in `web/src/design-system/` (all existing). New: `@openfeature/core` `^1.12.0`, `@openfeature/web-sdk` `^1.10.0`, `@openfeature/react-sdk` `^1.4.1`, `@openfeature/localstorage-provider` `^0.1.2`, all Apache-2.0.
**Storage**: One `localStorage` entry in the browser, `feature.activity` ([data-model.md](./data-model.md#stored-choice)). No broker storage and no schema change.
**Testing**: Vitest 4 with React Testing Library and jsdom (`just web-test`). Ginkgo with Playwright Go in `tests/e2e/frontend/` on embedded PostgreSQL, without Docker (`just test-e2e-frontend`). Storybook 10 stories, checked as portable stories in Vitest ([research R13](./research.md#r13--storybook-story-and-its-accessibility-check)).
**Target Platform**: The browsers of the existing web UI. The broker Deployment and ExtProc are not changed.
**Project Type**: web. Frontend only; the backend is not changed.
**Performance Goals**: The first entries are visible within 2 seconds without network throttling (SC-002). The flag library adds 9.4 kB (gzip) to the main bundle. The Activity page is a lazy route bundle.
**Constraints**: At most 25 entries for each request, at most 200 entries on the page, at most one pending activity request, no activity request while the flag is off, no activity data in persistent browser storage, WCAG 2.1 AA, and no horizontal scrolling at 320 CSS pixels.
**Scale/Scope**: One route, one page, one timeline component with its entry and footer parts, two hooks, one API method, one Preview Flag, 22 browser acceptance scenarios.

No item is marked NEEDS CLARIFICATION. [research.md](./research.md) resolves every design question.

## Approval Items

The spec gives the library choice and the ADR question to planning (FE-011, FR-034). The items
below are the decisions of this plan that needed an answer before Phase 2 starts. The maintainer
approved each item as recommended on 2026-12-24.

| ID | Item | Where | Status |
|---|---|---|---|
| LIB | Add four OpenFeature packages to `web/package.json` (Apache-2.0, 9.4 kB gzip). The `localStorage` provider has a version below `1.0.0`. | [research R1](./research.md#r1--flag-library) | Approved 2026-12-24 |
| ADR | Add one ADR with the slug `web-ui-preview-flags`. It extends `006-frontend-stack` and records the mechanism, the library, the rule "never an access control", and the removal of a flag. | [research R15](./research.md#r15--one-adr-for-the-preview-flag-mechanism) | Approved 2026-12-24 |
| STORE | The stored key is `feature.activity`. The stored text for "on" is `true`; "off" removes the entry. | [research R2](./research.md#r2--flag-type-stored-key-and-stored-value) | Approved 2026-12-24 |
| PARAM | A parameter that FR-006 ignores stays in the address. Only an applied parameter is removed. | [research R4](./research.md#r4--reading-the-parameter-and-changing-the-address) | Approved 2026-12-24 |
| A11Y | The automated accessibility check of FR-032 and SC-008 is a Vitest run of the stories. It does not measure color contrast. Contrast is checked one time in the accessibility panel of Storybook. No Storybook job is added to CI. | [research R13](./research.md#r13--storybook-story-and-its-accessibility-check) | Approved 2026-12-24 |
| MOTION | One CSS rule switches off the page entry animation of `AppLayout` for the reduced-motion preference. The rule applies to every page, not only to `/activity`. | [research R12](./research.md#r12--design-system) | Approved 2026-12-24 |
| HEADER | Below the `md` width, the shared header hides the user's name and email, keeps the avatar, and uses a smaller gap. Below the `xl` width (1280 pixels), it uses a smaller title. This applies to every page. Without it, each page is wider than 320 CSS pixels, and the Activity link causes horizontal scrolling at 1024 pixels. Navigation at narrow widths stays with #131. | [research R12](./research.md#r12--design-system) | Approved 2026-12-24; title below `xl` instead of `md` approved 2026-12-24 |
| RED-US2.1 | US2.1 describes the default state (no link, no page, no request). This is also the state before the feature, so its test passes before the implementation. | [Complexity Tracking](#complexity-tracking) | Accepted 2026-12-24 |

The feature changes no API, so Principle X needs no API confirmation.

## Constitution Check

*GATE: Must pass before Phase 0 research. Re-check after Phase 1 design.*

A checked item records a completed design artifact, a planned task with a named owner phase, or a
confirmed non-applicable requirement.

**Design Preconditions (BLOCKING)**:

- [x] **Domain Model**: [data-model.md](./data-model.md) documents the browser models Preview Flag, Stored Choice, Feature Parameter Switch, Generic Timeline Entry, and Timeline State. The feature adds no entity, aggregate, or domain event to the broker.
- [x] **Domain Concepts**: Phase 2 adds the terms Preview Flag, Activity Page Flag, Activity Timeline, and Generic Timeline Entry to the `ARCHITECTURE.md` glossary and the `AGENTS.md` glossary (FR-034).
- [x] **Entity IDs**: Not applicable. No new entity. The page reads the existing entry `id` as text.
- [x] **Configuration Design**: Not applicable. The feature adds no configuration key (FR-008). The journeys of the spec show the existing key `domain_events.enabled`.
- [x] **Config Examples**: Not applicable. No key changes.
- [x] **Helm Deployment Contract**: Not applicable. No value, template, or schema change (FR-008).
- [x] **API Design First**: Not applicable. The feature changes no operation (API-001). The page uses `GET /api/me/activity` of End-User API 2.4.0 or later as it is ([contracts/activity-timeline-ui.md](./contracts/activity-timeline-ui.md#requests)).
- [x] **API Documentation**: Not applicable. `api/enduser/openapi.yaml` and `api/admin/openapi.yaml` do not change.
- [x] **API Changes**: Not applicable. None.
- [x] **Database Design**: Not applicable. No migration.
- [x] **E2E Acceptance Tests**: Phase 2 writes all 22 scenarios in `tests/e2e/frontend/activity_timeline_test.go` before the implementation.
- [x] **E2E Test Mapping**: One `It()` for each scenario (table in [Testing Strategy](#testing-strategy)).
- [x] **E2E Red Phase**: Before the implementation, 21 scenarios fail on a real assertion: the parameter has no effect, the Activity link does not exist, and `/activity` shows "Page Not Found". US2.1 is the exception ([Complexity Tracking](#complexity-tracking)). No run output is recorded (Principle VIII).
- [x] **Frontend Playwright E2E**: The 22 scenarios are Playwright tests in `tests/e2e/frontend/` with a new page object `tests/e2e/pages/activity_page.go`.
- [x] **Frontend Screenshots**: Each scenario captures its states (screenshot column in [Testing Strategy](#frontend-playwright-e2e-tests)). The screenshot workflow publishes them to `tests/e2e/screenshots/`.

**Implementation Considerations**:

- [x] **Security-First**: The flag fails closed: an absent, unreadable, or unknown stored value means off (SR-002). The flag is not a security control, and no requirement relies on it (SR-001). Access to activity stays with the authentication and ownership rules of `GET /api/me/activity`, which the feature does not change. The page shows every name and identifier as text (SR-004), keeps no activity data (SR-005), and its timeline and flag code load nothing from another origin (SR-006). The page binds each visit to one observed signed-in user: it reads `GET /api/me` uncached before the first activity request and after each `200` response before showing entries (FR-035; a switch to another user and back between two reads is an accepted limit under Assumptions).
- [x] **Architecture Docs**: `ARCHITECTURE.md` section 3.1.2 gets the route and the Preview Flag mechanism, section 10 gets the ADR, and section 12 gets the four terms ([research R16](./research.md#r16--documents-that-change)).
- [x] **ADRs**: One new ADR, slug `web-ui-preview-flags`, with the status "Accepted". It extends `006-frontend-stack` and supersedes nothing. The feature follows `035-root-mounted-spa` (the SPA serves `/activity`), `006-frontend-stack` (React hooks, no state library), and `20261216-071624-activity-owner-matching-and-pagination` (cursor paging as a client).
- [x] **Library-First Security**: No cryptography. The flag uses an established library, not a mechanism of its own (FE-011).
- [x] **Zalando Guidelines**: Not applicable. No API change. The page uses the cursor as an opaque value, as the guidelines and the contract require.
- [x] **End-User Docs**: A new page `docs/guides/view-your-activity.md` (FR-033). `docs/api/enduser-api.md` stays correct and does not change.
- [x] **Migration Testing**: Not applicable. No migration.
- [x] **Hexagonal Architecture**: Not applicable to the backend, which does not change. In the web UI the page depends on a typed API service and a hook, as the existing pages do.
- [x] **Persistence Patterns**: Not applicable. No broker persistence.

**Principle XI detail**: The feature adds application components in `web/src/components/activity/`
and one page. They use the design-system parts `Button`, `Skeleton`, `EmptyState`, `InlineError`,
and layout parts ([research R12](./research.md#r12--design-system)). They use semantic tokens only
and the single light theme. No part is universal, so the design system gets no new component. The
story is next to the timeline component, and Storybook gets one more story pattern (FE-001).

**Principle XV (coding standards)**: The feature adds no log record, span, or metric. It changes no
Go file under `internal/` or `cmd/`, so `docs/reference/telemetry.md` does not change and no
`contracts/observability.md` is necessary. The new Go test code follows `tests/AGENTS.md`.

**Feature scope**: Each planned change traces to a requirement of the spec. Seven findings outside
the feature are in [research R17](./research.md#r17--findings-outside-the-feature). They are not
tasks.

**Future Work**: The maintainer approved an issue for each of these findings:

- [#781](https://github.com/zalando-incubator/agentic-identity-broker/issues/781): the header is too wide at viewport widths from 768 to about 990 pixels. With this feature, the range is 768 to about 854 pixels.
- [#782](https://github.com/zalando-incubator/agentic-identity-broker/issues/782): the API client dropped the status of `400`, `422`, and `429` responses. This is corrected on `main`.
- [#815](https://github.com/zalando-incubator/agentic-identity-broker/issues/815): the other pages can show cached data of the earlier user after a change of the signed-in user. This feature corrects `/activity` only. The limits of R18 also belong to this issue.
- [#825](https://github.com/zalando-incubator/agentic-identity-broker/issues/825): a toast message covers links of the main navigation.
- [#826](https://github.com/zalando-incubator/agentic-identity-broker/issues/826): `web/src/components/layout/Header.tsx` is not used.
- [#827](https://github.com/zalando-incubator/agentic-identity-broker/issues/827): the animations of the web UI ignore the reduced-motion preference. This feature corrects the page entry animation and the timeline only.
- [#828](https://github.com/zalando-incubator/agentic-identity-broker/issues/828): no CI job builds Storybook.
- [#796](https://github.com/zalando-incubator/agentic-identity-broker/issues/796), an earlier issue: a lint rule for raw palette classes and the correction of the existing ones.

**Result before Phase 0**: Pass. One recorded exception (US2.1 red phase).

**Result after Phase 1 design**: Pass. The design added one rule that the spec does not state: the
web UI evaluates a flag one time for each page load and keeps an immutable snapshot
([research R5](./research.md#r5--one-evaluation-for-each-page-load)). It keeps the link and the
route consistent and matches the two-tab edge case of the spec.

## Project Structure

### Documentation (this feature)

```text
specs/20261218-162810-activity-timeline-ui/
├── spec.md
├── plan.md
├── research.md
├── data-model.md
├── quickstart.md
├── contracts/
│   ├── preview-flag.md
│   └── activity-timeline-ui.md
├── checklists/
│   └── requirements.md
├── wireframes/
└── tasks.md             # /speckit-tasks output, not created by this plan
```

### Source Code (repository root)

```text
web/package.json, web/package-lock.json                 # four OpenFeature packages
web/.storybook/main.ts                                  # story pattern for components/activity
web/src/main.tsx                                        # startPreviewFlags() before the render
web/src/App.tsx                                         # providers, /activity route behind the flag
web/src/services/flags/                                 # new
├── previewFlags.ts                                     # registry of flag names
├── featureParameter.ts                                 # pure reader of the query string
├── bootstrap.ts                                        # provider, stored choice, address change
└── *.test.ts
web/src/components/flags/PreviewFlagsProvider.tsx       # new: one evaluation for each page load
web/src/hooks/usePreviewFlag.ts                         # new: the one way to ask for a flag
web/src/hooks/useActivityTimeline.ts                    # new: timeline state and request rules
web/src/hooks/index.ts, web/src/types/index.ts          # barrel exports
web/src/types/activity.ts                               # new: types of the activity contract
web/src/services/api/activity.ts                        # new: activityApi.list
web/src/services/api/index.ts                           # barrel export
web/src/services/api/consent.ts                         # getUserInfo with the option "fresh"
web/src/components/activity/                            # new
├── ActivityTimeline.tsx                                # list, states, footer, focus, status region
├── TimelineEntry.tsx                                   # generic entry
├── presentation.ts                                     # title, time, reference groups
├── ActivityTimeline.stories.tsx
├── ActivityTimeline.stories.test.tsx                   # stories as tests, accessibility
└── *.test.ts, *.test.tsx
web/src/pages/ActivityPage.tsx                          # new: lazy route component
web/src/pages/AgentGrantDetailPage.tsx                  # stored return address without feature. parameters
web/src/components/layout/AppLayout.tsx                 # Activity link while the flag is on; user from a property; header fits 320 and 1024 pixels
web/src/styles/index.css                                # reduced-motion rule for the entry animation
tests/e2e/frontend/activity_timeline_test.go            # new: 22 scenarios
tests/e2e/pages/activity_page.go                        # new: page object
tests/e2e/fixtures/domain_events.go                     # ledger settings for a given configuration
tests/e2e/helpers/domain_events.go                      # references for a seeded revocation
adrs/<UTC creation time>-web-ui-preview-flags.md        # new ADR
ARCHITECTURE.md
AGENTS.md, web/AGENTS.md, tests/e2e/AGENTS.md, tests/e2e/frontend/AGENTS.md
docs/guides/view-your-activity.md                       # new end-user page
assets/docusaurus/sidebars.js
```

**Structure Decision**: The existing layout of `web/src/` with its path aliases. New code goes to
`services/flags`, `components/flags`, `components/activity`, `hooks`, `types`, `services/api`, and
`pages`. No new alias is necessary. The browser tests extend the existing suite in
`tests/e2e/frontend/` and the page objects in `tests/e2e/pages/`.

## Delivery

One branch, `jb/friendly-archimedes-q4f2ij`, and one pull request. Commit reviewable groups of
tests and implementation in the dependency order below. Tests precede the behavior that they
exercise.

The pull request has one merge point, after Phase N. No earlier phase can merge: Phase 2 adds all 22
browser scenarios, CI runs the full browser suite, and the scenarios of a story fail until its phase
is complete. The flag does not change this, because the scenarios switch it on.

## Implementation Phase Overview

*`tasks.md` (from `/speckit-tasks`) holds the task breakdown.*

| Phase | Purpose | Required? | Content for this feature |
|-------|---------|-----------|--------------------------|
| **Phase 0** | Pre-implementation refactoring | Skipped | none |
| **Phase 1** | Setup: approvals and dependencies | Customizable | The approval items, then the four npm packages |
| **Phase 2** | Design Preconditions | **MANDATORY** | ADR, glossary and architecture text, design-system review, browser tests for all 22 scenarios with their page object |
| **Phase 2.7** | Entity Boilerplate | Skipped | none |
| **Phase 2.5** | Foundational Infrastructure | Customizable | Preview Flag modules, activity types, and the API method |
| **Phase 3** | User Story 2 (P1) | Customizable | Flag start, link, and route |
| **Phase 4** | User Story 1 (P1) | Customizable | First request, generic entry, loading and empty states |
| **Phase 5** | User Story 3 (P2) | Customizable | Older activity, the limit, focus, and the status message |
| **Phase 6** | User Story 4 (P2) | Customizable | Failure states, the not-available state, late responses |
| **Phase 7** | User Story 5 (P3) | Customizable | Narrow width and reduced motion |
| **Phase 8** | Story and documents | Customizable | Storybook story with its test (FR-032), end-user page (FR-033) |
| **Phase N** | Constitution Compliance verification | **MANDATORY** | Documents of research R16, `just check`, the full gate |

- [x] Phase 0 (refactoring): skip. The feature adds modules. In existing code it adds one link, one optional property, and the width classes of the header to `AppLayout.tsx`, one option to `getUserInfo`, one route and two providers to `App.tsx`, one call to `main.tsx`, one call to `AgentGrantDetailPage.tsx`, and one CSS rule.
- [x] Phase 2.7 (entity boilerplate): skip. The feature adds no domain entity, no port, no repository, and no handler.

## Detailed Implementation Phases

Each phase writes its tests before the behavior. Names follow
[contracts/preview-flag.md](./contracts/preview-flag.md#module-interface) and
[contracts/activity-timeline-ui.md](./contracts/activity-timeline-ui.md#component-interface).

### Phase 1: setup

**Entry**: Each approval item has an answer.

Add the four packages of [research R1](./research.md#r1--flag-library) to `web/package.json` and
update the lockfile. `just web-test` and `just web-build` still pass.

### Phase 2: design preconditions

1. Write the ADR `adrs/<UTC creation time>-web-ui-preview-flags.md` with the status "Accepted" and
   the four decisions of [research R15](./research.md#r15--one-adr-for-the-preview-flag-mechanism).
   Add it to the ADR index of `AGENTS.md` and to `ARCHITECTURE.md` section 10.
2. Add the four terms to the glossary of `ARCHITECTURE.md` and of `AGENTS.md`. Add the route and
   the Preview Flag mechanism to `ARCHITECTURE.md` section 3.1.2.
3. Review `DECISION_TREES.md`, `COMPONENT_PAIRING_GUIDE.md`, `COMMON_MISTAKES.md`, and
   `ACCESSIBILITY_GUIDE.md` of the design system against
   [research R12](./research.md#r12--design-system). Record a part that cannot be used as planned.
4. Write `tests/e2e/pages/activity_page.go` and `tests/e2e/frontend/activity_timeline_test.go`
   with all 22 scenarios, the fixture function for the ledger settings, and the helper that adds
   references to a seeded revocation. The tests use no new production symbol.

**Exit**: The test file compiles. 21 scenarios fail on a real assertion, and US2.1 passes. No
behavior of the feature exists.

### Phase 2.5: foundation

Two independent groups. Each starts with a compiling scaffold whose functions return fixed empty
values, so that the tests fail on an assertion.

**a. Preview Flag modules**: the registry, `readFeatureParameters`, `removeFeatureParameters`,
`startPreviewFlags`, `PreviewFlagsProvider`, and `usePreviewFlag`. Tests cover each row of the
parameter rules and the address examples, the stored states, a `localStorage` that throws on read and on write, and that
`usePreviewFlag` gives one value to all callers of a page load, also when the root renders again
after a change of the stored entry.

**b. Activity contract**: `web/src/types/activity.ts`, `activityApi.list`, and the option `fresh` of
`consentApi.getUserInfo`. Tests cover the query (`limit=25`, the cursor as received, no other
parameter), the abort signal, that `activityApi.list` and a fresh read of the user use no response
cache, and that a fresh read sends `Cache-Control: no-cache`.

**Exit**: The unit tests of both groups pass. No visible behavior changes: nothing calls the start
function yet.

### Phase 3: User Story 2 — the flag switches the link and the route

Call `startPreviewFlags()` in `main.tsx`. Render `OpenFeatureProvider` and `PreviewFlagsProvider`
in `App.tsx`. Add the link to the header of `AppLayout.tsx` and the route `/activity` behind
`usePreviewFlag('activity')`. The route renders a page scaffold with the heading "Activity".
Remove every `feature.` parameter from the return address that `AgentGrantDetailPage.tsx` stores
(SR-003).

Tests: the header shows the link in the right position and marks it as the current page only with
the flag on. With the flag off, `/activity` renders the existing `ErrorPage`. The stored return
address of the consent page has no `feature.` parameter.

**Exit**: US2.1, US2.4, US2.5, and US2.6 pass. US2.2 and US2.3 pass up to their timeline
assertions, which Phase 4 completes.

### Phase 4: User Story 1 — the timeline shows the entries

Implement the presentation functions, `TimelineEntry`, the first request of `useActivityTimeline`,
and the states `loading`, `empty`, `end`, and `ready` of `ActivityTimeline` without the control for
older activity. The hook reads the user before the first request and again before it shows the
response. `ActivityPage` joins the hook and the component and gives the user to the header (FR-035).

Tests: the title rule for known and unknown identifiers, the time format with the `datetime`
attribute, each reference rule of [data-model.md](./data-model.md#generic-timeline-entry-view-model), a name
with markup characters as text, no identifier in the output, and the reducer transitions of the
first request, and a changed user between the first read and the first response.

**Exit**: US1.1 to US1.6 and US2.1 to US2.6 pass. The ten scenarios of User Stories 3 to 5 can still
fail. This is a validation checkpoint, not a merge point.

### Phase 5: User Story 3 — older activity

Add `loadOlder`, the check of the user before entries are added, the pending-request guard, the limit of 200, the check for repeated entries, the
footer area with its texts, focus on the first new entry, and the status message.

Tests: a changed user between two requests, one request for two activations, the cursor of the last response in the next request, a
response with a cursor and no entry, the limit with a cursor and with lost entries, the exact fit of
200 entries without a cursor, the end of the history, unchanged DOM nodes of existing entries,
focus, and the singular and plural status text.

**Exit**: US3.1 to US3.4 pass.

### Phase 6: User Story 4 — failures

Add the states `failed`, `notAvailable`, and `olderFailed` with `retry`, the abort on unmount, and
the rule that only the pending request of the mounted page changes the state. Clear the timeline on
`pagehide`, and start a new visit on a persisted `pageshow` (FR-031).

Tests: each row of the response table of
[contracts/activity-timeline-ui.md](./contracts/activity-timeline-ui.md#requests), "Try again"
sends the same request, focus on "Try again" in `olderFailed` and on the timeline region after a
`401` or a changed user, at most one automatic new visit for each action, no text of
an error body in the output, no state change after unmount, and a restore from the back/forward cache
with no earlier entry and a first request without a cursor. The page test renders the whole page with
the header and a changed user.

**Exit**: US4.1 to US4.4 pass.

### Phase 7: User Story 5 — narrow width and reduced motion

Check the wrap rules of the entry and the footer area at 320 pixels. Add the `motion-reduce`
variants to the placeholders and the reduced-motion rule for the entry animation in
`web/src/styles/index.css` (approval item MOTION). Make the shared header fit 320 pixels below the
`md` width, and use the smaller title below the `xl` width (approval item HEADER).

**Exit**: US5.1 and US5.2 pass.

### Phase 8: story and documents

Write `ActivityTimeline.stories.tsx` with the stories of the
[story table](./contracts/activity-timeline-ui.md#stories), the story pattern in
`web/.storybook/main.ts`, and `ActivityTimeline.stories.test.tsx`. Write
`docs/guides/view-your-activity.md` and add it to `assets/docusaurus/sidebars.js`.

**Exit**: The story test passes in `just web-test`. `npm run build-storybook` succeeds.

### Phase N: compliance

Complete the documents of [research R16](./research.md#r16--documents-that-change), including
`web/AGENTS.md` and the two test instruction files. Run `just check`, `just web-test`,
`just test-e2e-frontend`, the [quickstart](./quickstart.md), and the full gate of
`CONTRIBUTING.md`. Check each story in the accessibility panel of Storybook one time, including
color contrast. Check that the ADR, `ARCHITECTURE.md`, and the code agree. Check that
`git diff --merge-base origin/main` shows no change under `api/`, `charts/`, `migrations/`, `internal/`, `cmd/`,
`configs/`, and `examples/config/`. Report every check that did not run.

**Exit**: All 22 scenarios pass, the compliance checks are complete, and the feature includes no
wording for single events, no day grouping, no filter, and no broker change.

### Dependencies

Phase 1 and Phase 2 precede everything. The two groups of Phase 2.5 are independent. Phase 3 needs
group a. Phase 4 needs Phase 3 and group b. Phases 5 and 6 need Phase 4 and change the same hook,
so they run in this order. Phase 7 needs Phase 6. Phase 8 needs Phase 6. Phase N is last.

## Testing Strategy

### End-to-End (E2E) Acceptance Tests

The feature has no backend behavior, so it adds no scenario to `tests/e2e/*_test.go`. All 22
acceptance scenarios are browser scenarios (next section). `tests/e2e/activity_read_path_test.go`
already covers the operation that the page reads.

### Frontend Playwright E2E Tests

**Test Location**: `tests/e2e/frontend/activity_timeline_test.go`

**Framework**: Ginkgo with Playwright Go through the harness in `tests/e2e/frontend/` and the page
object `tests/e2e/pages/activity_page.go`

**Test Organization**: `Describe("Activity timeline")` → one `Context` for each user story and
precondition (ledger on, ledger off) → one `It` for each scenario. The `Describe` has
`Label("built-frontend")`, so the dev mode excludes the scenarios. Each `It` has the comment
`// Scenario USx.y from specs/20261218-162810-activity-timeline-ui/spec.md (User Story x)`.

**Scenario Mapping** (the last column is the line of the `It` in the test file):

| Spec Scenario | Test Description | Data and means | Screenshots | Line |
|---|---|---|---|---|
| US1.1 | `It("should show the Activity link and the revocation entry")` | Seeded revocation at `2026-12-02T10:15:00.123456Z` with three references | `activity_nav_link`, `activity_timeline_one_entry` | 136 |
| US1.2 | `It("should show the empty state when the user has no activity")` | None | `activity_timeline_empty` | 165 |
| US1.3 | `It("should show the title and the time only for an entry without references")` | Seeded revocation without references; no UUID in the list text | `activity_entry_without_references` | 177 |
| US1.4 | `It("should show a display name with markup characters as plain text")` | Seeded reference name `<img src=x onerror=alert(1)>Analyst`; no `img` element in the list; no dialog event | `activity_entry_name_as_text` | 192 |
| US1.5 | `It("should show the loading state until the first response arrives")` | Held first request | `activity_timeline_loading` | 213 |
| US1.6 | `It("should show the timeline when the address is entered in a new tab")` | Seeded revocation; a new page of the same context | `activity_timeline_direct_address` | 230 |
| US2.1 | `It("should hide the link and the page by default and send no activity request")` | Seeded revocation; request counter | `activity_hidden_page_not_found` | 257 |
| US2.2 | `It("should switch the page on with the parameter and clean the address")` | `/delegations?feature.activity=on&ref=mail`; one navigation entry of the document; Back does not reach an address with the parameter | `activity_switched_on` | 268 |
| US2.3 | `It("should keep the choice in a new tab of the same browser")` | Close the page, open a new page in the same context | `activity_choice_kept` | 292 |
| US2.4 | `It("should switch the page off with the parameter and keep it off after a reload")` | Request counter | `activity_switched_off` | 307 |
| US2.5 | `It("should not change the browser of another user")` | A second context for `fixtures.AnotherPrincipal()` | `activity_other_user_hidden` | 321 |
| US2.6 | `It("should ignore other values, repeated parameters, and unknown names")` | The four addresses, first with the flag off, then with the flag on | `activity_ignored_flag_off`, `activity_ignored_flag_on` | 344 |
| US3.1 | `It("should add older entries below and show the end of the history")` | 30 seeded revocations, one for each minute | `activity_first_page`, `activity_end_of_history` | 377 |
| US3.2 | `It("should send one request when the control is activated two times")` | 30 seeded; held request for older activity; request counter | `activity_loading_older` | 393 |
| US3.3 | `It("should keep at most 200 entries and send 8 requests")` | 201 seeded; request counter | `activity_limit_reached` | 414 |
| US3.4 | `It("should keep the entries in place, move focus to the first new entry, and announce the result")` | 30 seeded; Tab and Enter keys; DOM node identity and position of entry 25 | `activity_focus_first_new_entry` | 430 |
| US4.1 | `It("should show an error with a retry control when the first request fails")` | First request answered with `500` in the browser, then continued | `activity_first_request_failed`, `activity_first_request_retried` | 458 |
| US4.2 | `It("should keep the entries when a request for older activity fails")` | 30 seeded; request for older activity answered with `500`, then continued | `activity_older_request_failed`, `activity_older_request_retried` | 478 |
| US4.3 | `It("should show that activity is not available when the ledger is off")` | Broker with `domain_events.enabled: false`; request counter | `activity_not_available` | 530 |
| US4.4 | `It("should ignore a response that arrives after the user left the page")` | Held first request, then `500` after the user selected "Agent Delegations" | `activity_left_page_no_error` | 499 |
| US5.1 | `It("should work at viewport widths of 320 and 1024 CSS pixels")` | 30 seeded; viewport 320 pixels; scroll widths of the document, `<main>`, the footer area, and each entry; visible, uncut title, time, and names on each entry; "Load older activity" visible and activated to load all 30 entries; then viewport 1024 pixels, the Activity link, and the scroll width of the document | `activity_narrow_viewport`, `activity_narrow_viewport_loaded`, `activity_navigation_1024` | 566 |
| US5.2 | `It("should run no animation with the reduced-motion preference")` | 30 seeded; `EmulateMedia`; `document.getAnimations()` empty and visible loading text ("Loading activity" while the held first request is pending, "Loading older activity" while the held request for older activity is pending), plus `document.getAnimations()` empty after each response | `activity_reduced_motion_loading`, `activity_reduced_motion_loading_older` | 589 |

**Red Phase Requirements**: As in the plan template. No `XIt`, `PIt`, or `Skip()`. Assertions
target the address, the navigation, visible text, roles, focus, the number of entries, and the
number of requests.

**Test Data Strategy** ([research R14](./research.md#r14--browser-acceptance-tests)):

- Existing fixtures for principals, agents, and placeholder grant data from `tests/e2e/fixtures/`.
- A fixture function sets the ledger settings on a given configuration.
  `fixtures.DomainEventConfig` uses the same function.
- The existing `helpers.AppendDomainEvent` stores occurrences through the production port
  `GetTestStorage().DomainEvents()`. A new helper adds a `references` list to the attributes of
  `helpers.GrantRevokedAttributes`. No test-only production API is added.
- Alice is `fixtures.DefaultPrincipal()`, and Bob is `fixtures.AnotherPrincipal()`.

**Bootstrap Strategy**:

- Each scenario builds its broker with `bootstrap.NewTestServerBuilder` on `GetTestStorage()`,
  with the ledger on, or off for US4.3. The page object uses the URL of that broker.
- The scenarios run in the built mode. The harness gives each test a new browser context, so the
  flag is off at the start.

**Helper Utilities**:

- Page object `ActivityPage`: open an address, the Activity link, the entries, the footer area,
  the status and alert texts, the focused entry, and the screenshot calls.
- Request control: one `page.Route` handler for `**/api/me/activity*` that counts, holds, fails,
  or continues requests.
- Custom matchers: none. Mock services: none.

**Test Execution**:

- `just test-e2e-frontend`, or `ginkgo -v --focus "Activity timeline" ./tests/e2e/frontend/` after
  `just web-build`.
- Screenshots: `E2E_CAPTURE_SCREENSHOTS=true` with one worker.

### Unit & Integration Tests

**Unit and component tests** (Vitest, in `just web-test`):

- `web/src/services/flags/*.test.ts`: parameter rules, removal of all `feature.` parameters, address change, stored states, storage that throws.
- `web/src/hooks/usePreviewFlag.test.tsx`, `web/src/components/flags/PreviewFlagsProvider.test.tsx`: one value for each page load, default off, no change after a new render with the real provider.
- `web/src/pages/AgentGrantDetailPage.returnAddress.test.tsx`: the stored return address has no `feature.` parameter.
- `web/src/components/layout/AppLayout.test.tsx`: the link with the flag on and off, position, `aria-current`.
- `web/src/App.test.tsx`: the route with the flag on and off.
- `web/src/services/api/activity.test.ts`: query, abort signal, no cache.
- `web/src/components/activity/presentation.test.ts`: title, time, reference groups.
- `web/src/components/activity/TimelineEntry.test.tsx`: entry structure, names as text, no identifier, no control.
- `web/src/hooks/useActivityTimeline.test.ts`: every transition and request rule.
- `web/src/services/api/consent.test.ts`: a fresh read of the user without the response cache and with `Cache-Control: no-cache`.
- `web/src/pages/ActivityPage.test.tsx`: the whole page with the header after a change of the user.
- `web/src/components/activity/ActivityTimeline.test.tsx`: states, texts, roles, focus, announcements.
- `web/src/components/activity/ActivityTimeline.stories.test.tsx`: each story renders without an accessibility violation.
- Strategy: TDD. Write each test first and see it fail.

**Integration Tests**: none. The feature has no adapter, repository, or migration.

**Requirements without an E2E scenario** (covered by the tests above):

| Requirement | Test |
|---|---|
| FR-004: other parameters and the fragment stay byte for byte | Parameter reader tests with encoded values and a fragment |
| FR-009, SR-002: storage cannot be read or written | Start function tests with a `localStorage` that throws |
| SR-003: the stored return address of the consent page has no `feature.` parameter | Consent page test with an ignored parameter, a `session_token`, another parameter, and a fragment |
| FR-026, FR-028: a last response without a cursor that exceeds the limit, and one that fits exactly | Hook tests with 190 entries and 15 or 10 more |
| FR-031: a restore from the back/forward cache is a new visit | Hook tests with `pagehide` and `pageshow` events; one manual step of the quickstart |
| FR-035: the entries and the header show one user | Hook tests and page tests with a changed principal, for the first page (also a single page without a cursor), older activity, "Try again", and a restore |
| FR-025: a `401` for older activity removes the entries | Hook test |
| FR-012: no parameter that selects a user | API method test: the query has `limit` and `cursor` only |
| FR-014: unknown event identifier | Presentation test and the story UnknownEvent |
| FR-016: plural label, alphabetical names, unknown reference type | Presentation tests and the story SeveralReferencesOfOneType |
| FR-028 edge: a response that would exceed 200 entries | Hook test with a response of fewer than 25 entries before the limit |
| Edge: a response with a cursor and no entry | Hook test |
| Edge: `400` or `404` for older activity, `401` for the first request | Hook tests for each status |
| SR-005: no activity data in storage, cache, address, or console | Hook test with spies on `localStorage`, `sessionStorage`, `apiCache`, `history`, and `console` |
| FR-032, SC-008: each story state passes the accessibility check | Story test; contrast in the Storybook panel in Phase N |
| FE-012: one way to ask for a flag | Review check in Phase N: only `PreviewFlagsProvider` imports a hook of `@openfeature/react-sdk` |

**Test Coverage Goals**:

- Unit tests: every branch of the parameter reader, the start function, the presentation functions, and the timeline reducer.
- Integration tests: not applicable.
- E2E tests: 100% of the 22 acceptance scenarios (Principle XIII), all in `tests/e2e/frontend/`.
- Frontend E2E coverage: the same 22 scenarios, each with its screenshots.

## Complexity Tracking

| Violation | Why Needed | Simpler Alternative Rejected Because |
|-----------|------------|-------------------------------------|
| The test of US2.1 does not fail before the implementation (Principles VIII and XIII: tests start red) | US2.1 requires the default state: no link, no page, and no activity request. The web UI before the feature has this state. | Leaving the scenario without a test breaks the 1:1 mapping of Principle XIII. An extra assertion that fails before the feature would test something that US2.1 does not state. The scenario is the guard that the page stays hidden, and it fails when the default changes. |

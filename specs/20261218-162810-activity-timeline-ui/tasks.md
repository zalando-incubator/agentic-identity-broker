# Tasks: Activity Timeline Page Behind a Feature Flag

**Input**: Design documents from `specs/20261218-162810-activity-timeline-ui/`.
**Prerequisites**: `spec.md`, `plan.md`, `research.md`, `data-model.md`, `contracts/preview-flag.md`, `contracts/activity-timeline-ui.md`, `quickstart.md`.
**Delivery**: One branch, `jb/friendly-archimedes-q4f2ij`, and one pull request, [PR 770](https://github.com/zalando-incubator/agentic-identity-broker/pull/770). The phases below are the order of work and of commits.
**Tests**: Mandatory red-green-refactor under Principles VIII and XIII. A test is written before the behavior that it exercises. A red test compiles and fails on a real assertion. Each group of tests follows a compiling scaffold. Red-run evidence is not required.
**Format**: `- [ ] T001 [P?] [USn?] Description with file path`. Paths are repository-relative.
**Organization**: Phase 2 and Phase N keep the required template sections. User Stories 1 and 2 are both P1. User Story 2 comes first (Phase 3), because User Story 1 needs the route and the flag (plan.md, Dependencies).
**Skipped phases**: Phase 0 (no refactoring: the feature adds modules and changes existing web files by a few lines) and Phase 2.7 (no new entity). Phase 2g does not apply: the feature adds no log record, span, or metric, and changes no Go file under `internal/` or `cmd/`.
**Parallel rule**: `[P]` applies only after the task's stated prerequisites and only between tasks that change different files.
**Names**: Module, function, and type names are those of `contracts/preview-flag.md` (Module interface) and `contracts/activity-timeline-ui.md` (Component interface). Visible texts are those of `contracts/activity-timeline-ui.md` (States and texts). A task does not repeat them.

## 🔒 Feature Scope [MANDATORY]

Every task cites a requirement, an acceptance scenario, a success criterion, or a binding
principle. The feature ends with the Activity link, the page at `/activity` with generic entries,
and the Preview Flag `activity`.

Out of scope, by `spec.md`: wording for single event types, details, and links (#528), day grouping
(#529), the attention state (#537), filters (#538), more event types, navigation at narrow widths
(#131), automatic refresh, and any change to the broker, its configuration, the Helm chart, or an
API.

A finding outside this scope is reported to the user and is not fixed here. The seven findings of
research R17 are not tasks.

**Validation ownership**: `just web-test` needs Node.js only. `just test-e2e-frontend` builds the
web UI and starts embedded PostgreSQL. It needs no Docker. When the caller is `root`, set
`TEST_POSTGRES_RUN_AS` to a non-root account name. If a recipe cannot run, report its tests as
unvalidated.

---

## Phase 1: Setup — approvals and dependencies

**Purpose**: Record the confirmations that implementation depends on, then add the flag library.

- [x] T001 Record the maintainer's answer to each approval item (LIB, ADR, STORE, PARAM, A11Y, MOTION, HEADER, RED-US2.1) in the Status column of the Approval Items table of `specs/20261218-162810-activity-timeline-ui/plan.md`. Infer no approval. When an answer is not the recommended one, correct the affected design document and the affected tasks of this file before Phase 2 starts (FE-011, FR-034, plan.md Approval Items)
- [x] T002 Add the four OpenFeature packages with the version ranges of research R1 to `web/package.json`, and update `web/package-lock.json` with `npm install` in `web/`. Add no other dependency. Run `just web-test` and `just web-build`; both pass. Requires the answer to LIB in T001 (FE-011, SR-006, research R1)

**Checkpoint**: Each approval item has an answer. No task of Phase 2 or later starts before T001.

---

## 🔒 Phase 2: Design Preconditions (Blocking Prerequisites) [MANDATORY]

**Purpose**: Complete domain, configuration, API, database, design-system, journey, and E2E design before implementation.

**⚠️ CRITICAL**: No code of the feature is written until this phase is complete.

### Phase 2a: Domain Model & Glossary [MANDATORY]

**Constitution Reference**: Principles II and V

- [x] T003 Check `specs/20261218-162810-activity-timeline-ui/data-model.md` against the Domain Model, the Terms, and the Key Entities of `spec.md`: Preview Flag, Stored Choice, Feature Parameter Switch, Generic Timeline Entry, Timeline State, and the status values against the state diagram of the spec. Correct a difference in `data-model.md` (Principle V)
- [x] T004 Write the ADR `adrs/<UTC creation time>-web-ui-preview-flags.md` (file name `YYYYMMDD-HHMMSS-web-ui-preview-flags.md`) with the status "Accepted" and the four decisions of research R15. It extends `006-frontend-stack` and supersedes nothing. It refers to other ADRs by their full file stems. Requires the answers to ADR, LIB, and STORE in T001 (Principle II, FR-034, FE-011, FE-012, SR-001)
- [x] T005 [P] Add the terms Preview Flag, Activity Page Flag, Activity Timeline, and Generic Timeline Entry (spec.md, Terms) to the Domain Glossary of `AGENTS.md`, and add the row of the new ADR to its ADR Decision Index with the full file stem. Requires T004 (Principles II and V, FR-034)
- [x] T006 [P] Change `ARCHITECTURE.md`: in section 3.1.2 add the route `/activity`, the Preview Flag mechanism (the `feature.` parameter, the stored choice, one evaluation for each page load with an immutable snapshot, and the rule that a flag is never an access control), and the source-map rows for the new directories; in section 10 add the new ADR; in section 12 add the four glossary terms. Requires T004 (Principles II and V, FR-034, research R16)

**Checkpoint**: Domain model, glossary, and ADR are complete.

### Phase 2b: Configuration Design [MANDATORY]

**Constitution Reference**: Principle VII

- [x] T007 Confirm that the feature adds no configuration parameter and no deployment change: no change to `internal/ports/config.go`, `docs/configuration.md`, `examples/config/`, `configs/`, or `charts/agentic-identity-broker/`. The journeys of the spec use only the existing key `domain_events.enabled` (FR-008, Principle VII)

**Checkpoint**: No key, example, value, or template changes.

### Phase 2c: API Design [MANDATORY]

**Constitution Reference**: Principles IV and X

- [x] T008 Confirm that `api/enduser/openapi.yaml` and `api/admin/openapi.yaml` need no change. Check the Requests section of `specs/20261218-162810-activity-timeline-ui/contracts/activity-timeline-ui.md` against the operation `GET /api/me/activity` of `api/enduser/openapi.yaml` (End-User API 2.4.0 or later): the parameters `limit` and `cursor`, the members `data` and `next_cursor`, and the statuses `400`, `401`, and `404`. Correct a difference in the contract of the feature, not in the OpenAPI file. The feature changes no operation, so no API confirmation is necessary (API-001, API-002, Principle X)

**Checkpoint**: The page uses the released contract as it is.

### Phase 2d: PostgreSQL Schema Design [MANDATORY]

**Constitution Reference**: Principle IX

- [x] T009 Confirm that the feature needs no schema change. Add no file to `migrations/` (FR-008)

**Checkpoint**: No schema change.

### Phase 2e: Frontend/Design System Review [MANDATORY IF FRONTEND]

**Constitution Reference**: Principle XI

- [x] T010 Review `web/src/design-system/docs/INDEX.md`, `DECISION_TREES.md`, `COMPONENT_PAIRING_GUIDE.md`, `COMMON_MISTAKES.md`, and `ACCESSIBILITY_GUIDE.md` against the part table of research R12 (`Button`, `Skeleton`, `EmptyState`, `InlineError`, `Card`, `Stack`). Record a part that cannot be used as planned, with its replacement, in section R12 of `specs/20261218-162810-activity-timeline-ui/research.md`. Confirm that the feature adds no universal component to the design system (Principle XI, FE-001, spec.md Component Classification)
- [x] T011 [P] Record in section R12 of `specs/20261218-162810-activity-timeline-ui/research.md` the semantic tokens for the entry border, the secondary text, the error text, and the focus indicator, from `web/src/design-system/docs/TOKEN_GUIDE.md`. Name no raw palette class (FE-002, FE-009, Principle XI)

**Checkpoint**: The design-system parts and tokens of the feature are named.

### Phase 2f: E2E Acceptance Test Design [MANDATORY]

**Constitution Reference**: Principles XIII and XIV

- [x] T012 Add a function to `tests/e2e/fixtures/domain_events.go` that sets the ledger settings (enabled or not, with the existing timeout and retention values) on a given `*ports.Config`. Change `fixtures.DomainEventConfig` to use it, without a change of its result (plan.md Test Data Strategy, US4.3, research R14)
- [x] T013 [P] Add a helper to `tests/e2e/helpers/domain_events.go` that returns the attributes of `helpers.GrantRevokedAttributes` with a `references` list built from given types, IDs, and display names. Add no test-only production API (plan.md Test Data Strategy, US1.1, US1.4)
- [x] T014 [P] Create the page object `ActivityPage` in `tests/e2e/pages/activity_page.go`: open an address, the Activity link, the list and its entries, the footer area, the status and alert texts, the focused entry, and the screenshot calls. It uses the roles, texts, and `data-testid` values of the Page structure of `contracts/activity-timeline-ui.md`. Add the request control: one `page.Route` handler for `**/api/me/activity*` that counts, holds, fails, and continues requests, as `tests/e2e/frontend/selection_preservation_test.go` does for other operations (plan.md Helper Utilities, research R14)
- [x] T015 Create `tests/e2e/frontend/activity_timeline_test.go` with `Describe("Activity timeline", Label("built-frontend"), ...)`, as `tests/e2e/frontend/agent_icons_test.go` does, so that `just test-e2e-frontend-dev` excludes all 22 scenarios (research R14), one `Context` for each user story and precondition, and one `It` for each of US1.1 to US1.6. Use the descriptions, data, and screenshot names of the scenario mapping of `plan.md`, and the comment `// Scenario USx.y from specs/20261218-162810-activity-timeline-ui/spec.md (User Story x)`. Each scenario builds its broker with `bootstrap.NewTestServerBuilder` on `GetTestStorage()` with the ledger on (T012), stores occurrences with `helpers.AppendDomainEvent` for `fixtures.DefaultPrincipal()`, and switches the flag on by a visit with `feature.activity=on`. The file uses no new production symbol. Requires T012 to T014 (Principle XIII, US1.1 to US1.6)
- [x] T016 Add one `It` for each of US2.1 to US2.6 to `tests/e2e/frontend/activity_timeline_test.go`. US2.1, US2.4: the request counter is 0. US2.2: the address is `/delegations?ref=mail`, and Back does not reach an address with the parameter. US2.3: a new page of the same browser context. US2.5: first assert that Alice's navigation has the Activity link, then open a second context for `fixtures.AnotherPrincipal()`. US2.6: the four addresses, first with the flag off, then with the flag on (Principle XIII, FR-001 to FR-007)
- [x] T017 Add one `It` for each of US3.1 to US3.4 to `tests/e2e/frontend/activity_timeline_test.go`: 30 and 201 seeded revocations, one for each minute; the request counter (1 request for older activity in US3.2, 8 requests in US3.3); each entry one time; DOM node identity and position of entry 25, focus on entry 26, and the status text in US3.4. US3.2 activates the control two times with the Enter key. (Principle XIII, FR-023 to FR-029, FE-005, FE-006)
- [x] T018 Add one `It` for each of US4.1 to US4.4 to `tests/e2e/frontend/activity_timeline_test.go`. US4.3 is in a `Context` whose broker has the ledger off (T012) and uses no interception; its request counter is 1. US4.4 holds the first request, selects "Agent Delegations", and then answers `500`. It asserts that the request was received before it leaves the page. (Principle XIII, FR-021, FR-022, FR-025, FR-030, SC-007)
- [x] T019 Add one `It` for each of US5.1 and US5.2 to `tests/e2e/frontend/activity_timeline_test.go`. US5.1: a viewport of 320 CSS pixels; for the document, `<main>` (it has its own horizontal scrolling), the footer area, and each entry, the scroll width is not larger than the client width; each entry shows its title, time, and names visibly without cut-off text; and "Load older activity" is visible and works (activating it loads all 30 entries). Then, at a viewport of 1024 CSS pixels, the Activity link is visible, and the scroll width of the document is not larger than its client width. US5.2: `EmulateMedia` with reduced motion; an empty `document.getAnimations()` while a held first request is pending (with the loading placeholders visible, the text "Loading activity" recognizable, and screenshot `activity_reduced_motion_loading`), after the first response, while a held request for older activity is pending (with the text "Loading older activity" recognizable and screenshot `activity_reduced_motion_loading_older`), and after older activity is loaded (Principle XIII, FE-007, FE-008)
- [x] T020 Run `just web-build` and `ginkgo -v --focus "Activity timeline" ./tests/e2e/frontend/`. Check that 21 scenarios fail on a real assertion and that US2.1 passes (approval item RED-US2.1), with no `XIt`, `PIt`, or `Skip()`, no placeholder assertion, and no comment about a red phase. Record no run output. Write the line of each `It` into the scenario mapping of `specs/20261218-162810-activity-timeline-ui/plan.md` (Principles VIII and XIII, plan.md Complexity Tracking)
- [x] T021 Review Journeys 1 to 5 of `specs/20261218-162810-activity-timeline-ui/spec.md` against the scenarios that they name: the configuration excerpts, the HTTP exchanges against `api/enduser/openapi.yaml`, and each Wireloom source against its SVG in `specs/20261218-162810-activity-timeline-ui/wireframes/` (`just render-wireframes` gives no difference). The feature has no JWT output (Principle XIV)

**Checkpoint**: The 22 scenarios are written before the implementation. No behavior of the feature exists.

---

## Phase 2.5: Foundational Infrastructure

**Purpose**: The Preview Flag modules and the activity contract of the web UI. All user stories need them.

**⚠️ CRITICAL**: No user story starts before this phase is complete. Nothing calls `startPreviewFlags` in this phase, so no visible behavior changes.

### Group a: Preview Flag modules (contracts/preview-flag.md, Module interface)

- [x] T022 Add a compiling scaffold. `web/src/services/flags/previewFlags.ts`: the registry in its final form (data-model.md `Preview Flag.name`). `web/src/services/flags/featureParameter.ts`: `readFeatureParameters` returns no switch and the input unchanged, and `removeFeatureParameters` returns the input unchanged. `web/src/services/flags/bootstrap.ts`: `startPreviewFlags` does nothing. `web/src/components/flags/PreviewFlagsProvider.tsx`: gives `false` for each registered flag. `web/src/hooks/usePreviewFlag.ts`: reads that value (Principle VIII: a red test compiles; FE-012)
- [x] T023 [P] Write the table-driven `web/src/services/flags/featureParameter.test.ts` for data-model.md `Feature Parameter Switch.switch` and `Feature Parameter Switch.query` (in code: `switches` and `search`): each row of the Parameter rules table and each row of the address table of `contracts/preview-flag.md`; names and values decoded by the form-encoding rules before the comparison; the other segments byte for byte and in the same order, with an encoded value (`session_token=a%2Bb`); no `?` when no segment remains; no text of an ignored parameter in the result except the unchanged input. For `removeFeatureParameters`: it removes each segment whose decoded name starts with `feature.` (known, unknown, repeated, with any value, and with an encoded name); it keeps every other segment byte for byte and in order, including `session_token=a%2Bb` and a name that only contains `feature.`; no `?` when no segment remains (FR-002, FR-004, FR-006, SR-003, research R4)
- [x] T024 [P] Write `web/src/services/flags/bootstrap.test.ts` for data-model.md `Stored Choice.Storage`, `Stored Choice.Key`, and `Stored Choice.Value`: `on` stores the entry, `off` removes it, a parameter with the value of the current choice changes no entry, and an ignored parameter writes nothing and does not change the address. An applied parameter gives one call `history.replaceState(history.state, '', path + query + hash)` with the fragment unchanged and no `pushState`. Each row of the Stored state table of `contracts/preview-flag.md` gives the stated flag value in a synchronous evaluation directly after the start. A `localStorage` that throws on read gives the flag off. A `localStorage` that throws on write gives the flag off and still removes the parameter. `startPreviewFlags` never throws and writes no other entry (FR-003, FR-004, FR-005, FR-009, SR-002, SR-003, SR-005, research R2 to R4)
- [x] T025 [P] Write `web/src/components/flags/PreviewFlagsProvider.test.tsx` and `web/src/hooks/usePreviewFlag.test.tsx` for data-model.md `Preview Flag.value`: the default is `false`; with `OpenFeatureTestProvider` around `PreviewFlagsProvider` the flag is `true`; all callers below one provider get the same value; the value does not change when a caller mounts again. One test uses the real `LocalStorageProvider` with the prefix `feature.`, registered with `OpenFeature.setProvider`, below `OpenFeatureProvider`: with the stored entry `true`, render the root tree, remove the entry, and render the same root tree again; the flag stays `true`, also for a caller that mounts after the change. The same test in the other direction stays `false`. A new root, which stands for a new document, gets the new value (FR-001, FE-012, research R5)
- [x] T026 Implement `readFeatureParameters` and `removeFeatureParameters` in `web/src/services/flags/featureParameter.ts` for data-model.md `Feature Parameter Switch.switch` and `Feature Parameter Switch.query`, by research R4: split the raw query at `&`, decode for the comparison only, and join the untouched raw segments. Requires T023 (FR-002, FR-004, FR-006)
- [x] T027 Implement `startPreviewFlags` in `web/src/services/flags/bootstrap.ts`: apply the switch to the stored choice (data-model.md `Stored Choice.Storage`, `Stored Choice.Key`, `Stored Choice.Value`), change the address with `history.replaceState`, and register the OpenFeature `localStorage` provider with the prefix `feature.`, all synchronous. This is the only module that imports the provider package. Requires T024 and T026 (FR-003, FR-005, FR-008, FR-009, SR-002, SR-006, research R2 to R4)
- [x] T028 Implement `PreviewFlagsProvider` for data-model.md `Preview Flag.value` in `web/src/components/flags/PreviewFlagsProvider.tsx` (one evaluation of each registered flag with the client of `useOpenFeatureClient` in a `useState` initializer, default `false`, the immutable snapshot in a React context, and no `useBooleanFlagValue`) and `usePreviewFlag` in `web/src/hooks/usePreviewFlag.ts`. Export the hook from `web/src/hooks/index.ts`. Requires T025 (FE-011, FE-012, research R5)

### Group b: Activity contract (contracts/activity-timeline-ui.md, Component interface)

- [x] T029 [P] Add the types of the contract to `web/src/types/activity.ts` for data-model.md `Activity Page.data`, `Activity Page.next_cursor`, `Activity Entry.id`, `Activity Entry.event`, `Activity Entry.occurred_at`, `Activity Entry.attributes.references`, `Event Reference.type`, `Event Reference.id`, and `Event Reference.display_name`, and export them from `web/src/types/index.ts`. Add a compiling scaffold to `web/src/services/api/activity.ts`: `ACTIVITY_PAGE_SIZE` (data-model.md Constants, "Entries for each request") and `activityApi.list`, which resolves to a page without entries and sends no request (API-002, Principle VIII)
- [x] T030 Write `web/src/services/api/activity.test.ts`, as `web/src/services/api/sessions.test.ts` does for its service: the first request has the query `limit=25` only; a request with a cursor has `limit=25` and the cursor as received, also for a cursor with `+`, `/`, and `=` characters; no other parameter and no value that selects a user; the `AbortSignal` reaches the request; the method reads and writes no `apiCache` entry; the body of a `200` response is the result; a request that fails with `401`, `404`, or `500`, or without a response, rejects with the `ApiError` of the existing interceptor and its status; a `400` rejects, and the test makes no assertion about its status (#782). Requires T029 (FR-012, FR-027, FR-031, SR-005, research R8)
- [x] T031 Implement `activityApi.list` in `web/src/services/api/activity.ts` through the existing `apiClient`, and export it from `web/src/services/api/index.ts`. Requires T030 (FR-012, FR-027, API-002)
- [x] T031a [P] Add to `web/src/services/api/consent.test.ts`: `getUserInfo({ fresh: true })` sends `GET /me` also when `apiCache` has a valid `/me` entry, returns the user of the response, does not change the `apiCache` entry, passes the `AbortSignal`, and sends the request header `Cache-Control: no-cache`. `getUserInfo()` without options keeps its behavior: it sends no `Cache-Control` header, and the second call sends no request (FR-035, SR-005, research R18)
- [x] T031b Add the options `fresh` and `signal` to `getUserInfo` in `web/src/services/api/consent.ts`. `fresh` skips `apiCache` and sets the request header `Cache-Control: no-cache`, so the HTTP cache of the browser does not answer. Change no other method. Requires T031a (FR-035, research R18)

### Foundation check

- [x] T032 Run `just web-test` and `cd web && npm run lint`. The tests of both groups pass. `git grep startPreviewFlags -- web/src` shows no caller outside `web/src/services/flags/` (plan.md Phase 2.5 exit)

**Checkpoint**: The unit tests of both groups pass. T022 to T028 and T029 to T031b are two independent groups.

---

## Phase 3: User Story 2 - The page stays hidden until a user switches it on (Priority: P1) 🎯 MVP part 1

**Goal**: The parameter switches the flag for one browser. The Activity link and the route `/activity` exist only while the flag is on.

**Independent Test**: Open the web UI in a new browser profile without the parameter, then with `feature.activity=on`, then with `feature.activity=off`, and observe the navigation and `/activity` each time.

### Tests for User Story 2 [MANDATORY - Principle VIII] ⚠️

- [x] T033 [P] [US2] Write `web/src/components/layout/AppLayout.test.tsx`: with the flag on (`OpenFeatureTestProvider` and `PreviewFlagsProvider`), the navigation has the link "Activity" to `/activity` directly after "Third-Party Sessions", and the link has `aria-current="page"` at `/activity` and not at `/delegations`. With the flag off, the navigation has no such link. In both cases `activityApi.list` is not called (FR-007, FR-010, US2.1, US2.2)
- [x] T034 [P] [US2] Add to `web/src/App.test.tsx`: with the flag on, the address `/activity` shows the heading "Activity"; with the flag off, it shows "Page Not Found" from the existing `ErrorPage`, and `activityApi.list` is not called (FR-007, FR-011, US2.1, US2.4)
- [x] T034a [P] [US2] Add `web/src/pages/AgentGrantDetailPage.returnAddress.test.tsx`: at `/agents/<id>?feature.activity=yes&session_token=sealed&ref=mail&feature.other=on#grants`, a service login stores a record in `sessionStorage` whose `returnURL` has no `feature.` parameter and none of its text, and keeps `session_token`, `ref`, and the fragment. At `/agents/<id>?feature.activity=yes` without a selection, the login stores no record. The address of the page does not change before the login (SR-003, FR-006, contracts/preview-flag.md Guarantees)

### Implementation for User Story 2

- [x] T035 [P] [US2] Create the page scaffold `web/src/pages/ActivityPage.tsx` as a default export: `AppLayout`, the heading "Activity" (`h1`), and the introduction sentence of the Page structure of `contracts/activity-timeline-ui.md`. It sends no request yet (FE-003, FR-011)
- [x] T036 [P] [US2] Call `startPreviewFlags()` one time in `web/src/main.tsx`, before `ReactDOM.createRoot(...).render` (FR-002, FR-003, research R3)
- [x] T037 [US2] Change `web/src/App.tsx`: render `OpenFeatureProvider` and `PreviewFlagsProvider` above the router, add `ActivityPage` as a lazy page, and register the route `/activity` only while `usePreviewFlag('activity')` is `true`, so that the address falls through to the `*` route with the flag off. Add the route to the comment at the top of the file. Requires T034 and T035 (FR-007, FR-011, research R6)
- [x] T038 [P] [US2] Add `{ label: 'Activity', href: '/activity' }` after "Third-Party Sessions" to the links of the `Header` function in `web/src/components/layout/AppLayout.tsx` while `usePreviewFlag('activity')` is `true`. The link uses the existing rule for the current page. Requires T033 (FR-010, research R6)
- [x] T038a [P] [US2] In `handleServiceLogin` of `web/src/pages/AgentGrantDetailPage.tsx`, apply `removeFeatureParameters` to the query of the return address before the check for an empty query and before `saveConsentSelections`. Change nothing else in the consent flow. Requires T026 and T034a (SR-003, research R4)
- [x] T039 [US2] Run `just web-test`, `just web-build`, and `ginkgo -v --focus "Activity timeline" ./tests/e2e/frontend/`. US2.1, US2.4, US2.5, and US2.6 pass. US2.2 and US2.3 pass up to their timeline assertions, which Phase 4 completes (plan.md Phase 3 exit)

**Checkpoint**: The flag switches the link and the route. The page shows its heading only.

---

## Phase 4: User Story 1 - A user sees their activity on a page (Priority: P1) 🎯 MVP part 2

**Goal**: The page requests the newest activity and shows each entry in the generic form, with the loading and empty states.

**Independent Test**: Start the broker with the ledger enabled and revoke a grant as a user. Open the web UI as that user with `feature.activity=on`, follow the Activity link, and read the entry.

**Scope of this phase**: The hook sends the first request only. `ActivityTimeline` shows the states `loading`, `empty`, `end`, and `ready`, the last without a control for older activity. The tests of this phase assert nothing about the footer area of `ready` and nothing about a failed request, so Phases 5 and 6 reverse no assertion.

### Scaffold

- [x] T040 [US1] Add a compiling scaffold without behavior. `web/src/components/activity/presentation.ts`: the three functions of research R10 (title, time, reference groups) and the view-model types of data-model.md "Generic Timeline Entry" and "Reference Group"; each function returns an empty text or an empty list. `web/src/components/activity/TimelineEntry.tsx`: an empty list item. `web/src/components/activity/ActivityTimeline.tsx`: the props of the contract and no content. `web/src/hooks/useActivityTimeline.ts`: `ACTIVITY_ENTRY_LIMIT` (data-model.md Constants, "Entries on the page"), `TimelineStatus`, `TimelineState`, and a hook that returns a fixed state with the status `loading` and two actions that do nothing (Principle VIII: a red test compiles)

### Tests for User Story 1 [MANDATORY - Principle VIII] ⚠️

- [x] T041 [P] [US1] Write the table-driven `web/src/components/activity/presentation.test.ts` for data-model.md `Generic Timeline Entry.id`, `Generic Timeline Entry.title` (known and unknown identifiers, `.` and `_`), `Generic Timeline Entry.instant`, `Generic Timeline Entry.time`, `Generic Timeline Entry.groups`, `Reference Group.label`, and `Reference Group.names`, and for each rule under "Validation" of that section. The time cases compare with the `Intl.DateTimeFormat` output of the test runtime for the locale `en-US` and the time zone UTC and do not depend on the white-space character before "AM" (FR-013 to FR-016, FE-010, SC-005, API-002, research R10)
- [x] T042 [P] [US1] Write `web/src/components/activity/TimelineEntry.test.tsx` for the Entry part of the Page structure of `contracts/activity-timeline-ui.md`: the list item with its `data-testid` and `tabindex`, the title as text and not as a heading, the `time` element with the `datetime` attribute equal to `occurred_at`, one `dt`/`dd` pair for each group with the names separated by ", ". The name `<img src=x onerror=alert(1)>Analyst` is a text node and creates no `img` element. For an entry with `agent_id`, `grant_id`, and reference IDs, the output has no UUID. The entry has no link and no control (FR-013, FR-015 to FR-018, SR-004, FE-003, US1.3, US1.4)
- [x] T043 [P] [US1] Write `web/src/hooks/useActivityTimeline.test.ts` with a mocked `activityApi` for the first request and data-model.md `Timeline State.status`, `Timeline State.entries`, and `Timeline State.cursor`: mounting sends one request without a cursor; the status is `loading` while it is pending; a response without entries gives `empty`, also when it has a cursor; entries with a cursor give `ready`; entries without a cursor give `end`; the entries keep the response order. With a mocked `consentApi.getUserInfo`, for data-model.md `Timeline State.user`: the hook calls it with `fresh: true`, sends no activity request before it resolves, and then returns that user; `user` is `null` before. After the first `200`, also one without entries, the hook reads the user again with `fresh: true`, and the status stays `loading` until this read resolves. With another `principal`, no entry of the response is ever in the state, `user` becomes `null`, and one new visit starts: a read, one activity request without a cursor, and a read (FR-013, FR-019, FR-020, FR-027, FR-031, FR-035, research R9, research R18)
- [x] T044 [P] [US1] Write `web/src/components/activity/ActivityTimeline.test.tsx` for the rows Loading, No activity, End of history, and "Entries, older exist" (list only) of States and texts in `contracts/activity-timeline-ui.md`: the `role="status"` region is in the page in every state; `loading` shows placeholders that are hidden from assistive technology, the status "Loading activity", and not "No activity yet"; `empty` shows its two texts, no list, no footer area, and no control; `end` and `ready` show one `ol` with `role="list"` and its `data-testid`, with one item for each entry in order; `end` shows "No older activity" in the footer area. Exactly one element has `role="status"` in every state. (FR-019, FR-020, FR-026, FE-003, FE-006, US1.2, US1.5)
- [x] T044a [P] [US1] Add to `web/src/components/layout/AppLayout.test.tsx`: with the property `userInfo` set to a user, the header shows this user, and neither `consentApi.getUserInfo` nor `consentApi.getAgentDelegations` is called; with `null`, the header shows no user and sends no request; without the property, the header shows the user of `useConsent` as before (FR-035, research R18)

### Implementation for User Story 1

- [x] T045 [P] [US1] Implement the three presentation functions in `web/src/components/activity/presentation.ts` for data-model.md `Generic Timeline Entry.id`, `Generic Timeline Entry.title`, `Generic Timeline Entry.instant`, `Generic Timeline Entry.time`, `Generic Timeline Entry.groups`, `Reference Group.label`, and `Reference Group.names`, with `Intl.DateTimeFormat` and `Intl.Collator` (research R10). Read `attributes.references` only. Requires T041 (FR-013 to FR-016, FE-010, SC-005)
- [x] T046 [US1] Implement `TimelineEntry` in `web/src/components/activity/TimelineEntry.tsx` with the parts and tokens of T010 and T011. Every text from a response is a text node: no `dangerouslySetInnerHTML`, no link from a name, and no name in a `style` or `className`. Requires T042 and T045 (FR-017, FR-018, SR-004, FE-002, research R11)
- [x] T047 [P] [US1] Implement the reducer and the first request of `useActivityTimeline` in `web/src/hooks/useActivityTimeline.ts` for data-model.md `Timeline State.status`, `Timeline State.entries`, and `Timeline State.cursor`. The hook first reads the user with `consentApi.getUserInfo({ fresh: true })`, then sends the activity request, and returns the user (data-model.md `Timeline State.user`). After a `200`, it reads the user again before it changes the state, and it starts one new visit when the `principal` is different (research R18). The cursor stays inside the hook; it is not a member of the exported `TimelineState` of the contract. The hook writes nothing to storage, the response cache, the address, or the console. Export the hook from `web/src/hooks/index.ts`. Requires T043 (FR-019, FR-020, FR-027, FR-031, FR-035, SR-005, research R9, research R18)
- [x] T048 [US1] Implement the states `loading`, `empty`, `end`, and `ready` of `ActivityTimeline` in `web/src/components/activity/ActivityTimeline.tsx` with `Skeleton`, `EmptyState`, and the list of `TimelineEntry` items keyed by the entry `id`. The component makes no request and reads no flag. Requires T044 and T046. Render `EmptyState` inside the status region without its own `role` and `aria-live`. Render each placeholder as a single `Skeleton` (no `count`) with `aria-hidden="true"` and without its own `role`, `aria-label`, and `aria-live`. (FR-013, FR-019, FR-020, FR-026, FE-003, research R11 to R13)
- [x] T048a [P] [US1] Add the optional property `userInfo` to `AppLayout` in `web/src/components/layout/AppLayout.tsx`. When it is not `undefined`, the header shows it and does not call `useConsent`. Move the markup of the header into one component that both cases use. Requires T038 and T044a (FR-035, research R18)
- [x] T049 [US1] Join `useActivityTimeline` and `ActivityTimeline` in `web/src/pages/ActivityPage.tsx`, and give the `user` of the hook to `AppLayout` as `userInfo`. Requires T047, T048, and T048a (FR-011, FR-012, FR-035)
- [x] T050 [US1] Run `just web-test`, `just web-build`, and `ginkgo -v --focus "Activity timeline" ./tests/e2e/frontend/`. US1.1 to US1.6 and US2.1 to US2.6 pass. The ten scenarios of User Stories 3 to 5 can still fail until Phases 5 to 7 are complete (plan.md Phase 4 exit)

**Checkpoint**: User Stories 1 and 2 work together. This is a validation checkpoint only. The pull request merges after Phase N (plan.md Delivery).

---

## Phase 5: User Story 3 - A user looks through a long history (Priority: P2)

**Goal**: "Load older activity" adds the next 25 entries below the existing ones, up to 200 entries, with one request for each action.

**Independent Test**: Store more entries than one request returns, open `/activity`, and use the control until it is no longer offered.

### Tests for User Story 3 [MANDATORY - Principle VIII] ⚠️

- [x] T051 [P] [US3] Add to `web/src/hooks/useActivityTimeline.test.ts`, for data-model.md `Timeline State.entries` (at most 200, each `id` one time), `Timeline State.cursor`, `Timeline State.firstNewId`, and `Timeline State.addedCount`, and for the transitions from `ready` and `loadingOlder` of the Transitions diagram: `loadOlder` sends the cursor of the last response; two calls before the response send one request; `loadOlder` does nothing in a state other than `ready`; a response with a cursor and no entry keeps `ready` with the new cursor and adds nothing; an entry whose `id` is on the page is ignored; 200 entries with a cursor give `limitReached`; a response that would exceed 200 keeps the newest 200 and gives `limitReached`, also when it has no cursor (190 entries and 15 new ones); 190 entries and 10 new ones without a cursor give `end`; a response without a cursor whose only surplus entries are already on the page gives `end`; no request follows `limitReached`; 201 stored entries need 8 activity requests. For the user of the visit: after each `200` for older activity the hook reads the user with `fresh: true` before it changes the state; with the same `principal` the entries are added; with another `principal`, no entry of the response is ever in the state, the entries, the cursor, and the user are removed, and a new visit reads the user and sends one request without a cursor; its response alone gives the entries. During the read, `loadOlder` does nothing (FR-035, FR-023, FR-026 to FR-028, SC-005, SC-006, US3.2, US3.3, research R9)
- [x] T052 [P] [US3] Add to `web/src/components/activity/ActivityTimeline.test.tsx`, for the rows "Entries, older exist", Loading older, End of history, and Limit reached of States and texts and for the rows "Older entries added" and both rows "A response adds no entry" of Focus and announcements in `contracts/activity-timeline-ui.md`: the footer area of `ready` has the button "Load older activity", which calls `onLoadOlder` with a click and with the Enter and Space keys; `loadingOlder` keeps the entries and shows the button "Loading older activity" with `aria-disabled="true"`, without the `disabled` attribute and without a spinner; it is the same DOM node as in `ready`, keeps focus, and does not call `onLoadOlder`; `limitReached` shows the limit text and no control; after a render with more entries the existing items are the same DOM nodes; focus is on the item of `firstNewId`; the status region has "5 older events loaded", and "1 older event loaded" for one; with `addedCount` 0 nothing is announced, and focus stays on the control, or moves to the replacing text when the control is removed (FR-023, FR-024, FR-026, FR-028, FR-029, FE-004 to FE-006, US3.4)

### Implementation for User Story 3

- [x] T053 [US3] Add `loadOlder` to `useActivityTimeline` in `web/src/hooks/useActivityTimeline.ts`: the ref for the pending request, the limit of data-model.md `Timeline State.entries` applied to every response, the check for repeated entries, the check of the user of research R18 before entries are added, and data-model.md `Timeline State.firstNewId` and `Timeline State.addedCount`. Requires T051 (FR-023, FR-027, FR-028, research R9)
- [x] T054 [US3] Add the footer area with its texts, the `Button` for older activity, focus on the first new entry, and the status message to `web/src/components/activity/ActivityTimeline.tsx`. New entries go to the end of the list. Requires T052. Use `aria-disabled`, not `disabled`, with `aria-disabled:` variants for the disabled style. (FR-023, FR-024, FR-026, FR-028, FR-029, FE-004 to FE-006, research R11)
- [x] T055 [US3] Run `just web-test`, `just web-build`, and `ginkgo -v --focus "Activity timeline" ./tests/e2e/frontend/`. US3.1 to US3.4 pass, and the scenarios of Phases 3 and 4 still pass (plan.md Phase 5 exit)

**Checkpoint**: A long history is readable up to the limit.

---

## Phase 6: User Story 4 - A failure does not lose what the user already sees (Priority: P2)

**Goal**: A failed request shows a generic message and a retry control, keeps the entries, and never shows a message on another page. A deployment without activity gives the not-available state.

**Independent Test**: Make single activity requests fail in the browser test and use the retry control. Start a broker with the ledger off and open `/activity` with the flag on.

### Tests for User Story 4 [MANDATORY - Principle VIII] ⚠️

- [x] T056 [P] [US4] Add to `web/src/hooks/useActivityTimeline.test.ts`, for the status values `failed`, `notAvailable`, and `olderFailed` of data-model.md `Timeline State.status` and for each row of Response handling in `contracts/activity-timeline-ui.md`: a first request with `404` gives `notAvailable`; with `400`, `500`, a time-out, or no connection it gives `failed`; with `401` it gives `failed` without a user; a request for older activity with `400`, `404`, `500`, a time-out, or no connection gives `olderFailed` and keeps the entries and the cursor; with `401` it gives `failed` without entries, cursor, and user; a read of the user before the first request that fails gives `failed` and sends no activity request, also for `404`; a read of the user after the first `200` that fails gives `failed` without entries, and with `401` also without a user; a new visit after a change of the user that finds another `principal` again gives `failed` without entries, cursor, and user, and sends no third activity request, both when the first page and when `loadOlder` found the first change; `retry` then starts a visit that can again start one new visit; a read of the user after a response for older activity that fails with `401` gives `failed` without entries, and with another failure `olderFailed` without the entries of the response; `retry` from `olderFailed` with a changed user starts a new visit; `retry` from `failed` sends the first request without a cursor; `retry` from `olderFailed` sends the same cursor; `retry` does nothing in another state or while a request is pending; unmounting aborts the pending request; a response or a failure after the unmount, or of a replaced request, changes no state. For the back/forward cache, with `PageTransitionEvent` on `window`: from `ready` after a second page, from `loadingOlder`, and from `failed`, a `pagehide` aborts the pending request, and directly after the event, without a wait, the rendered output has no entry, the status is `loading`, and `user` is `null`; a late response of the aborted request changes nothing; a following `pageshow` with `persisted: true` sends exactly one request without a cursor, and its response alone gives the entries; a `pageshow` with `persisted: false` sends no request; after the unmount, neither event has an effect. With spies: the hook calls no `localStorage`, `sessionStorage`, `apiCache`, `history`, or `console` function in any transition. The mocked `400` has no `status` member, as the interceptor gives it. (FR-021, FR-022, FR-025, FR-027, FR-030, FR-031, FR-035, SR-005, SC-007, US4.4, research R9, research R18)
- [x] T057 [P] [US4] Add to `web/src/components/activity/ActivityTimeline.test.tsx`, for the rows First request failed, Not available, and Older request failed of States and texts and for the rows "Older request failed, the entries stay", "First request failed", and `"Try again" after a failed first request` of Focus and announcements in `contracts/activity-timeline-ui.md`: `failed` shows its text as an alert and the button "Try again", which calls `onRetry`, with no list and no footer area, and focus does not move; `notAvailable` shows its two texts, no control, and no heading "Page Not Found"; `olderFailed` keeps the entries, shows its alert and "Try again" in the footer area, and has focus on "Try again"; after "Try again" from `failed`, focus is on the timeline region; after a change from `loadingOlder` to `loading` or to `failed`, focus is on the timeline region (FR-021, FR-022, FR-025, SR-007, FE-005, FE-006, US4.1 to US4.3)
- [x] T057a [P] [US4] Write `web/src/pages/ActivityPage.test.tsx`, which renders the whole page with the real `AppLayout`, hook, and `apiCache`, and mocks only `apiClient`. `apiCache` has Alice as `/me`. Case 1: Alice's page shows her entries; after a `pagehide`, the document has neither her name nor an entry; `/me` then returns Bob; after a persisted `pageshow`, the header and the entries are Bob's, and the first activity request has no cursor. Case 2: `/me` changes to Bob between the first page and "Load older activity"; the activity API answers `200` with Bob's older entries for Alice's cursor; the page never shows Alice's and Bob's entries together and ends with Bob's name and his newest entries. Case 3: as case 2, for "Try again" after a failed request for older activity. Case 4: `apiCache` still has Alice when Bob opens `/activity`; the header shows Bob. Case 5: `/me` returns Alice, and the first activity request answers with Bob's only page, which has no cursor; the next `/me` returns Bob; the page never shows Bob's entries under Alice's name and ends with Bob's name and entries after two activity requests. Case 6: as case 5, after a persisted `pageshow` and after "Try again" from "Activity could not be loaded." (FR-031, FR-035, research R18)

### Implementation for User Story 4

- [x] T058 [US4] Add the states `failed`, `notAvailable`, and `olderFailed`, `retry`, the abort on unmount, and the rule that only the pending request of the mounted page changes the state to `web/src/hooks/useActivityTimeline.ts`. Add the `pagehide` listener, which aborts the pending request and clears the entries and the cursor inside `flushSync`, and the `pageshow` listener, which starts a new visit when `persisted` is `true`. The `pagehide` listener also removes the user. Remove both listeners on unmount. Any `401` (of the first activity request, of a request for older activity, or of a read of the user) removes the entries, the cursor, and the user. One user action starts at most one new visit because of a change of the user; another change in that visit gives `failed` (FR-027). The hook reads only the status of a rejection and handles an absent status as a failure other than `404`. Requires T056 (FR-021, FR-022, FR-025, FR-030, FR-031, FR-035, SR-007, research R8, research R9, research R18)
- [x] T059 [US4] Add the three states to `web/src/components/activity/ActivityTimeline.tsx` with the design-system `InlineError`, `Button`, and `EmptyState`. Do not use `web/src/components/ui/InlineError.tsx`. Requires T057. Keep one button element for `ready`, `loadingOlder`, and `olderFailed`. (FR-021, FR-022, FR-025, SR-007, FE-005, FE-006, research R12)
- [x] T060 [US4] Run `just web-test`, `just web-build`, and `ginkgo -v --focus "Activity timeline" ./tests/e2e/frontend/`. The page test of T057a passes. US4.1 to US4.4 pass, and the scenarios of Phases 3 to 5 still pass (plan.md Phase 6 exit)

**Checkpoint**: Every row of the response table has its state.

---

## Phase 7: User Story 5 - The page works at a narrow width and without motion (Priority: P3)

**Goal**: No horizontal scrolling at 320 CSS pixels and at 1024 CSS pixels or wider, and no animation of the timeline with the reduced-motion preference.

**Independent Test**: Open `/activity` in a 320 and in a 1024 CSS pixel wide viewport, and with the reduced-motion preference set.

### Tests for User Story 5 [MANDATORY - Principle VIII] ⚠️

The tests of this story are the browser scenarios US5.1 and US5.2 of T019. jsdom has no layout
and runs no animation, so a component test cannot check these rules. The story LongName of T067
shows the wrap rule in Storybook.

### Implementation for User Story 5

- [x] T061 [P] [US5] Check the wrap rules of `web/src/components/activity/TimelineEntry.tsx` against Layout rules of `contracts/activity-timeline-ui.md`: the title, the time, and the names wrap inside the entry (`break-words`, `min-w-0`), and no entry text uses `truncate`. Correct a difference (FE-007, US5.1, research R12)
- [x] T061a [P] [US5] In the `Header` function of `web/src/components/layout/AppLayout.tsx`, below the `md` width: hide the name and email, keep the avatar, remove the left padding and border of the user block, and use `gap-4`. Below the `xl` width: apply the `text-base` size to the title (`max-xl:text-base!`). Change nothing else at `md` and wider, and nothing at `xl` and wider. Requires the answer to HEADER in T001 (FE-007, SC-008, US5.1, research R12)
- [x] T062 [P] [US5] In `web/src/components/activity/ActivityTimeline.tsx`, let the footer area wrap at 320 CSS pixels, and add `motion-reduce:animate-none` to each `Skeleton` to stop the pulse of the loading placeholders. Add `motion-reduce:transition-none` to each `Button` of the timeline. (FE-007, FE-008, US5.1, US5.2, research R12)
- [x] T063 [P] [US5] Add one rule to `web/src/styles/index.css` that sets `animation: none` for the class `animate-fade-in-up` under `prefers-reduced-motion: reduce`. Change no other animation. Requires the answer to MOTION in T001 (FE-008, US5.2, research R12)
- [x] T064 [US5] Run `just web-test`, `just web-build`, and `ginkgo -v --focus "Activity timeline" ./tests/e2e/frontend/`. US5.1 and US5.2 pass, and all 22 scenarios pass (plan.md Phase 7 exit)

**Checkpoint**: All five user stories pass their scenarios.

---

## Phase 8: Story and end-user page

**Purpose**: The Storybook story with its automated check (FR-032, SC-008) and the end-user documentation (FR-033). The story needs the states of Phase 6.

- [x] T065 Add the story pattern `../src/components/activity/**/*.stories.@(ts|tsx)` to `web/.storybook/main.ts`, and add a compiling scaffold `web/src/components/activity/ActivityTimeline.stories.tsx` with the story metadata and no story. The story file imports only through aliases that Storybook has (FE-001, research R13)
- [x] T066 Write `web/src/components/activity/ActivityTimeline.stories.test.tsx`: compose the stories with `composeStories` and the project annotations of `web/.storybook/preview.ts`, including those of `@storybook/addon-a11y`. For each name of the Stories table of `contracts/activity-timeline-ui.md`, for ManyReferences, and for LongName, the story exists, renders its state without a call of `activityApi.list`, and has no accessibility violation. Confirm during implementation that a deliberately violating story fails the test in jsdom; if the addon annotations do not fail a story in jsdom, stop and ask the maintainer instead of adding another dependency. Requires T065 and the answer to A11Y in T001 (FR-032, SC-008, research R13)
- [x] T067 Write the 15 stories in `web/src/components/activity/ActivityTimeline.stories.tsx`: one for each row of the Stories table of `contracts/activity-timeline-ui.md`, ManyReferences (200 entries with 64 references each and names of 255 characters, built in code), and LongName (a name of 255 characters without a space at a width of 320 pixels). Each story gives a fixed `TimelineState` and sets `parameters.a11y.test` to `'error'`. Requires T066 (FR-032, FE-001, FE-007)
- [x] T068 Run `just web-test` and `cd web && npm run build-storybook`. The story test passes, and the build lists the stories of `ActivityTimeline` (FR-032, FE-001, plan.md Phase 8 exit)
- [x] T069 [P] Write the end-user page `docs/guides/view-your-activity.md` and add it to `assets/docusaurus/sidebars.js`: the Activity page is a preview, the two addresses that switch it on and off, the choice belongs to one browser, and the page needs a deployment that records activity. It has no operational procedure and no implementation description (FR-033, AGENTS.md Documentation Scope)

**Checkpoint**: Each state of the timeline has a story that passes the automated accessibility check.

---

## 🔒 Phase N: Constitution Compliance Verification [MANDATORY COMPLIANCE SECTION]

**Purpose**: Verify constitution requirements and feature-scope compliance. Report every check that did not run. Run `git fetch origin main` before the `git diff` checks. They compare with the merge base, so later commits on `main` do not appear.

### 🔒 Constitution Compliance Verification [MANDATORY]

#### Design Phase Verification [MANDATORY]

**Constitution Reference**: PRECONDITIONS checklist

- [x] T070 Verify that every task of `specs/20261218-162810-activity-timeline-ui/tasks.md` traces to a requirement, an acceptance scenario, or a binding constraint, and that the diff has no change without such a task (Feature Scope & Deferred Findings)
- [x] T071 [P] Verify that the four terms are in the glossary of `ARCHITECTURE.md` and of `AGENTS.md` with the wording of spec.md (Principle V, FR-034)
- [x] T072 [P] Verify that the feature needs no configuration example: `git diff --merge-base origin/main -- examples/config/ docs/configuration.md configs/ charts/` prints nothing (Principle VII, FR-008)
- [x] T073 [P] Verify that `git diff --merge-base origin/main -- api/` prints nothing and that `just openapi-validate` passes. No API confirmation was necessary (Principles IV and X, API-001)
- [x] T074 [P] Verify that `git diff --merge-base origin/main -- migrations/` prints nothing (Principle IX, FR-008)
- [x] T075 [P] Verify that the design-system review of T010 and T011 is recorded in section R12 of `specs/20261218-162810-activity-timeline-ui/research.md` and that no universal component was necessary (Principle XI)
- [x] T076 [P] Verify that Journeys 1 to 5 of `specs/20261218-162810-activity-timeline-ui/spec.md` still agree with the implemented texts, requests, and wireframes (Principle XIV)
- [x] T077 Verify that `tests/e2e/frontend/activity_timeline_test.go` has one `It` for each of the 22 scenarios, each with its scenario comment, in the order `Describe` → `Context` → `It`, and that the scenario mapping of `plan.md` has the line of each `It` (Principle XIII)
- [x] T078 [P] Verify that the scenarios have realistic expectations and no placeholder assertion, no `XIt`, `PIt`, or `Skip()`, and no comment about a red phase (Principles VIII and XIII)
- [x] T079 Run `E2E_CAPTURE_SCREENSHOTS=true GINKGO_FRONTEND_PROCS=1 just test-e2e-frontend`. Verify one image for each name of the screenshot column of `plan.md` under `tests/e2e/frontend/coverage/screenshots/`. The screenshot workflow publishes them to `tests/e2e/screenshots/` (Principle XIII)
- [x] T080 [P] Verify that the feature adds no log record, span, or metric: `git diff --merge-base origin/main -- internal/ cmd/` prints nothing, so `docs/reference/telemetry.md` does not change (Principle XV)

#### Implementation Phase Verification [MANDATORY]

**Constitution Reference**: Implementation Phase checklist

**Feature Scope** (Development Requirements):

- [x] T081 Verify that the diff has no unrelated remediation and none of the seven findings of research R17. Findings 5, 6, and 7 have the approved issues #781, #782, and #815. Describe only findings 1 to 4 to the user and ask whether to file an issue. Record only approved issue URLs under the `Future Work` note in `specs/20261218-162810-activity-timeline-ui/plan.md` (Feature Scope & Deferred Findings)
- [x] T082 [P] Verify the exit condition of plan.md Phase N in `web/src/`: no wording for single events, no day grouping, no filter, no automatic refresh, and no page or control that lists or switches flags (spec.md Scope)

**API & Documentation** (Principles IV, X):

- [x] T083 [P] Verify that the requests of the page match `api/enduser/openapi.yaml` exactly and that `docs/api/enduser-api.md` is still correct without a change (API-001, API-002, research R7)
- [x] T084 [P] Run `just docs-build` and `just docs-lint`. The page `docs/guides/view-your-activity.md` builds, is in the sidebar, and has the four statements of FR-033 (FR-033)

**Architecture & Documentation** (Principle II):

- [x] T085 Verify that the ADR `20261229-103603-web-ui-preview-flags`, section 3.1.2 of `ARCHITECTURE.md`, `contracts/preview-flag.md`, and the code in `web/src/services/flags/` agree. Before the merge, correct the ADR in this pull request when they differ (Principle II, FR-034)
- [x] T086 [P] Update `web/AGENTS.md`: the source structure (`services/flags`, `components/flags`, `components/activity`), the route `/activity`, the activity endpoint, the rule that components ask for a flag with `usePreviewFlag` only, and the Storybook sentence that limits stories to the design system (research R16, FE-001, FE-012)
- [x] T087 [P] Add the page object `activity_page.go` (`ActivityPage`) to the page-object lists of `tests/e2e/AGENTS.md` and `tests/e2e/frontend/AGENTS.md` (research R16)

**Configuration** (Principle VII):

- [x] T088 [P] Verify that the flag uses no configuration system of the broker and no build-time variable: `git diff --merge-base origin/main -- internal/ports/config.go charts/` prints nothing, and `web/src/` has no new `import.meta.env` use (Principle VII, FR-008)

**Database & Persistence** (Principle IX):

- [x] T089 [P] Verify that the feature adds no migration, repository, or port, and that the only new stored record is the `localStorage` entry of data-model.md "Stored Choice" (Principle IX, FR-005, FR-008)

**Security** (Principles I, III):

- [x] T090 Verify in `web/src/services/flags/` and its tests that the flag fails closed for an absent, unreadable, and unknown stored value, and that no code path treats the flag as an access control (SR-001, SR-002, Principle I)
- [x] T091 [P] Verify in `web/src/components/activity/` and `web/src/pages/ActivityPage.tsx`: no `dangerouslySetInnerHTML`, no link, style, or class name built from response text, no text of an error body, no resource from another origin (the profile picture of the shared header is outside SR-006), and no write of activity data to storage, the response cache, the address, or the console (SR-003 to SR-007)
- [x] T092 [P] Verify that the feature adds no cryptography and that the four packages of `web/package.json` are the only new runtime dependencies (Principle III, FE-011)

**Coding Standards** (Principle XV):

- [x] T093 Run `just check` and `cd web && npm run lint`. Both pass with no new suppression and no new exclusion. The new Go test code follows `tests/AGENTS.md`, including "Every Test Can Fail" (Principle XV)

**Architecture Patterns** (Principle VI):

- [x] T094 [P] Verify that `ActivityPage` depends on `useActivityTimeline` and `activityApi` as the existing pages depend on their hooks and services, and that `ActivityTimeline` makes no request and reads no flag (Principle VI, research R13)
- [x] T095 [P] Verify the single way to ask for a flag: `git grep "@openfeature/" -- web/src` shows imports only in `web/src/services/flags/bootstrap.ts`, `web/src/components/flags/PreviewFlagsProvider.tsx`, `web/src/App.tsx` (the `OpenFeatureProvider` component only), and test files. Only `PreviewFlagsProvider` uses a hook of the React SDK, and `git grep useBooleanFlagValue -- web/src` prints nothing. No component reads `localStorage` or the query string for a flag (FE-012, contracts/preview-flag.md Rules for callers)

**Testing** (Principle VIII):

- [x] T096 Verify that each test file of the feature preceded its implementation task, that the tests changed only by additions after they were written, and that no Bash script checks code correctness. Run `just web-test`; all tests pass (Principle VIII)
- [x] T097 [P] Verify that each requirement of the table "Requirements without an E2E scenario" of `plan.md` has its test (FR-004, FR-009, FR-012, FR-014, FR-016, FR-025, FR-026, FR-028, FR-031, FR-035, SR-002, SR-003, SR-005, FR-032, FE-012)

**E2E Acceptance Testing** (Principle XIII):

- [x] T098 Verify that `tests/e2e/frontend/activity_timeline_test.go` changed after T020 by fixture adjustments only (Principle XIII)
- [x] T099 Run `just test-e2e-frontend`. All 22 scenarios and the existing browser scenarios pass (Principle XIII)

**Frontend** (Principle XI):

- [x] T100 [P] Verify that the components in `web/src/components/activity/` and `web/src/pages/ActivityPage.tsx` use design-system primitives and semantic tokens only, with no raw palette class, and that `web/src/styles/index.css` has only the one new rule of T063 (FE-002, Principle XI)
- [x] T101 Run `cd web && npm run storybook` and check each story of `ActivityTimeline` one time in the accessibility panel, including color contrast (4.5:1 for text, 3:1 for UI components). Do the check of the story ManyReferences from section 4 of `quickstart.md`, and report its time. If no browser is available, report this check as not run (FE-009, SC-008, research R13)

**Final gate**:

- [x] T102 Do the steps of `specs/20261218-162810-activity-timeline-ui/quickstart.md`, including section 5 (`git diff --merge-base --stat origin/main -- api/ charts/ migrations/ internal/ cmd/ configs/ examples/config/` prints nothing). Report each step that did not run. Report the two times of section 3. (FR-008, API-001, SC-001 to SC-004)
- [x] T103 Run the full gate of `CONTRIBUTING.md` (`just verify`). Report each recipe that did not run and its tests as unvalidated (Principles VIII and XIII)

---

## Dependencies & Execution Order

### Phase Dependencies

- **Phase 1**: T001 first. T002 needs the answer to LIB.
- **Phase 2**: needs Phase 1. Phases 2a to 2f can proceed in parallel. In 2a, T005 and T006 need T004. In 2f, T015 needs T012 to T014; T016 to T019 change the same file and follow T015 in order; T020 needs T015 to T019.
- **Phase 2.5**: needs all of Phase 2. Group a (T022 to T028) and group b (T029 to T031b) are independent. T032 needs both.
- **Phase 3 (US2)**: needs group a.
- **Phase 4 (US1)**: needs Phase 3 and group b.
- **Phase 5 (US3)** and **Phase 6 (US4)**: need Phase 4. Both change `useActivityTimeline.ts` and `ActivityTimeline.tsx`, so they run in this order.
- **Phase 7 (US5)**: needs Phase 6. T062 also changes the controls of Phase 6, and T064 expects all 22 scenarios.
- **Phase 8**: needs Phase 6. T069 needs only Phase 2.
- **Phase N**: last.

### User Story Dependencies

```text
US2 (P1) ──> US1 (P1) ──> US3 (P2) ──> US4 (P2) ──> US5 (P3)
                                           │
                                           └──> Phase 8 (story)
```

- **US2** needs no other story. Its scenarios US2.2 and US2.3 end with a timeline assertion, which US1 completes.
- **US1** needs the route and the flag of US2. The spec requires the two together.
- **US3** and **US4** extend the hook and the component of US1.
- **US5** checks the entries and the footer area of US1 and US3, and the controls of US4.

### Within Each User Story

- The scaffold, then the tests, then the implementation.
- Presentation functions before the entry, the entry before the timeline, the hook and the timeline before the page.
- Each story ends with a run of the unit tests and of the browser scenarios.

### Parallel Opportunities

- Phase 2: T005 and T006; T007 to T011; T013 and T014.
- Phase 2.5: group a and group b; in group a T023, T024, and T025; in group b T031a with T030.
- Phase 3: T033, T034, and T034a; then T035, T036, T038, and T038a.
- Phase 4: T041 to T044a; then T045, T047, and T048a.
- Phases 5 and 6: the hook test and the component test of each phase, and T057a in Phase 6.
- Phase 7: T061, T061a, T062, and T063.
- Phase 8: T069 with every other task.
- Phase N: the tasks marked `[P]`.

---

## Parallel Example: Phase 2.5

```text
# Group a and group b at the same time:
Task: "T022 Scaffold of the Preview Flag modules"      Task: "T029 Types and scaffold of activityApi"
Task: "T023 featureParameter.test.ts"                  Task: "T030 activity.test.ts"
Task: "T024 bootstrap.test.ts"                         Task: "T031 Implement activityApi.list"
Task: "T025 PreviewFlagsProvider and usePreviewFlag tests"
```

## Parallel Example: User Story 1

```text
# After the scaffold T040, write the four test files together:
Task: "T041 presentation.test.ts"
Task: "T042 TimelineEntry.test.tsx"
Task: "T043 useActivityTimeline.test.ts"
Task: "T044 ActivityTimeline.test.tsx"

# Then implement the two independent parts together:
Task: "T045 presentation.ts"
Task: "T047 useActivityTimeline.ts (first request)"
```

---

## Implementation Strategy

### MVP First (User Stories 2 and 1)

1. Phase 1: approvals and the four packages.
2. Phase 2: ADR, glossary, design-system review, and the 22 browser scenarios.
3. Phase 2.5: the Preview Flag modules and the activity contract.
4. Phase 3: User Story 2. The flag switches the link and the route.
5. Phase 4: User Story 1. The page shows the entries.
6. **STOP and VALIDATE**: US1.1 to US1.6 and US2.1 to US2.6 pass. Do not merge here: the scenarios of User Stories 3 to 5 are in the suite and still fail.

### Incremental Delivery

1. Add User Story 3 (Phase 5): older activity and the limit. US3.1 to US3.4 pass.
2. Add User Story 4 (Phase 6): failure states. US4.1 to US4.4 pass.
3. Add User Story 5 (Phase 7): narrow width and reduced motion. US5.1 and US5.2 pass.
4. Phase 8: the stories and the end-user page.
5. Phase N: compliance and the full gate. This is the only merge point of the pull request.

Each phase leaves the earlier scenarios green.

### One Developer or Agent

Follow the task numbers. Use `[P]` only to order work inside a phase.

---

## Notes

- `[P]` tasks change different files and have no open prerequisite.
- A `[USn]` label maps a task to its user story.
- A test task comes before the implementation task that names it under "Requires".
- Commit after each task or reviewable group. Tests precede the behavior that they exercise.
- A run task records no output. It reports a recipe that could not run.
- In the development server, React StrictMode aborts and resends the initial `GET /api/me` read before the first activity request starts (research R9). Check request counts only with the built web UI.

# Quickstart: Validate the Activity Timeline Page

**Date**: 2026-12-20 | **Spec**: [spec.md](./spec.md) | **Plan**: [plan.md](./plan.md)

This guide shows how to check that the feature works. It is a validation guide. Implementation
steps are in `tasks.md`. Run all commands from the repository root.

## Prerequisites

- Node.js 24 or later, Go as `go.mod` requires, and the tools of `just install-tools`.
- `just web-install` (installs the dependencies, including the OpenFeature packages).
- `just postgres-prefetch` one time on a new machine. The browser tests need no Docker.

## 1. Unit and component tests

```bash
just web-test
```

Expected: all tests pass. The run includes these groups:

| Group | Checks |
|---|---|
| Parameter reader | Each row of the [parameter rules](./contracts/preview-flag.md#parameter-rules), and the address examples |
| Start function | A blocked or full `localStorage` gives the flag off and no error |
| Consent page | The stored return address has no `feature.` parameter |
| Navigation and route | The Activity link and the route exist only with the flag on |
| Presentation functions | Title rule, time format, reference groups |
| `useActivityTimeline` | Each transition of the [timeline state](./data-model.md#timeline-state), one request for two activations, the limit of 200, a response after unmount, a restore from the back/forward cache |
| Activity page with the header | After a change of the user, the header and the entries show the new user only |
| `ActivityTimeline` | Each row of [states and texts](./contracts/activity-timeline-ui.md#states-and-texts), focus, and announcements |
| Stories | Each story of the [story table](./contracts/activity-timeline-ui.md#stories) renders and has no accessibility violation |

## 2. Browser acceptance tests

```bash
ginkgo -v --focus "Activity timeline" ./tests/e2e/frontend/   # after: just web-build
just test-e2e-frontend                                        # whole browser suite
```

Expected: the 22 scenarios US1.1 to US5.2 pass. When the caller is `root`, set
`TEST_POSTGRES_RUN_AS` to a non-root account name.

To write the screenshots, run with one worker:

```bash
E2E_CAPTURE_SCREENSHOTS=true GINKGO_FRONTEND_PROCS=1 just test-e2e-frontend
```

Expected: one image for each state in the
[screenshot table](./plan.md#frontend-playwright-e2e-tests) under
`tests/e2e/frontend/coverage/screenshots/`.

## 3. Manual check in a browser

Start a broker that records activity, and the web UI. The broker needs
`domain_events.enabled: true` (see `examples/config/domain-events.yaml`), a PostgreSQL database,
and one agent with a permission set (see `docs/guides/manage-agents-and-services.md`).

```bash
just dev        # broker on port 8000, with your configuration
just web-dev    # web UI on port 3000; the proxy signs you in as dev@example.com
```

| Step | Action | Expected |
|---|---|---|
| 1 | Open `http://localhost:3000/delegations` in a new browser profile | No Activity link |
| 2 | Open `http://localhost:3000/activity` | "Page Not Found" |
| 3 | Open `http://localhost:3000/delegations?feature.activity=on&ref=mail` | The Activity link is there. The address is `/delegations?ref=mail`. The Back button does not return to an address with the parameter |
| 4 | Give access to an agent, then revoke it on the agent page | The grant is gone |
| 5 | Select **Activity** | One entry "Consent grant revoked" with the time and the names of the agent, the permission set, and the service |
| 6 | Close the tab. Open `http://localhost:3000/` in a new tab | The Activity link is still there |
| 7 | Open the developer tools, Application, Local Storage | One entry `feature.activity` with the value `true`, and no entry with activity data |
| 8 | Select **Activity**. In the same tab, enter the address of another site, then select Back. Use a browser with the back/forward cache on, and look at the network panel | The page shows no earlier entry before the response arrives. The request is `GET /api/me/activity?limit=25`, without a cursor |
| 9 | Open `http://localhost:3000/activity?feature.activity=off` | "Page Not Found", no Activity link, the address is `/activity` |
| 10 | Stop the broker, set `domain_events.enabled: false`, start it, and repeat step 3. Select **Activity** | "Activity is not available." without a "Try again" control |

For step 8, use the built web UI. The open connection of the development server can prevent the
cache. In step 8, the browser decides whether it uses the cache. The Application panel of the Chromium
developer tools has a test for it (**Back/forward cache**). If the browser did not restore the page
from the cache, report step 8 as not run.

**Times**: Use the built web UI without network throttling. In step 3, the Activity link is visible
less than 5 seconds after you enter the address (SC-001). In step 5, the first entry is visible
within 2 seconds after you select **Activity** (SC-002). Report both times.

In the development server, React StrictMode aborts and resends the initial `GET /api/me` read
before the first activity request starts
([research R9](./research.md#r9--timeline-state-and-request-rules)). Do not check request counts
there. The browser acceptance tests check them with the built web UI.

## 4. Storybook

```bash
cd web && npm run build-storybook
cd web && npm run storybook      # port 6006
```

Expected: the build succeeds and lists the stories of `ActivityTimeline`. In the running
Storybook, the accessibility panel of each story of the
[story table](./contracts/activity-timeline-ui.md#stories) shows no violation, including color
contrast.

Open the story ManyReferences, which has the largest page that the API permits (about 3.3 MB of
names). The list is visible within 2 seconds, and you can scroll to its end. Report the time.

## 5. Checks that nothing else changed

```bash
git fetch origin main
git diff --merge-base --stat origin/main -- api/ charts/ migrations/ internal/ cmd/ configs/ examples/config/
just check
just openapi-validate
```

Expected: the `git diff` prints nothing (FR-008, API-001). It compares with the merge base, so later
commits on `main` do not appear. `just check` and
`just openapi-validate` pass.

## Where the details are

| Topic | Document |
|---|---|
| Parameter, stored choice, and module interface | [contracts/preview-flag.md](./contracts/preview-flag.md) |
| Page structure, texts, requests, and stories | [contracts/activity-timeline-ui.md](./contracts/activity-timeline-ui.md) |
| States and view model | [data-model.md](./data-model.md) |
| Decisions and their reasons | [research.md](./research.md) |

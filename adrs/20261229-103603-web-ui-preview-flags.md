# Preview Flags of the Web UI

**Status**: Accepted
**Date**: 2026-12-29
**Feature**: 20261218-162810-activity-timeline-ui (issue #527)
**Extends**: [006-frontend-stack](006-frontend-stack.md)

## Context

The web UI gets some features in more than one step. The Activity page is the first one: its first step shows generic entries, and later steps add wording for each event, day groups, and filters. The project wants each step on `main` without a page that every user sees before it is complete.

[006-frontend-stack](006-frontend-stack.md) selects the libraries of the web UI. It has no library and no rule for a feature that only some users see. Without a decision, each preview can get its own switch, and a reader can take such a switch for an access control.

## Decision

### 1. A Preview Flag is a switch of one browser

A Preview Flag has a name from a registry in the web UI. It is off by default. A user switches it with the query parameter `feature.<name>=on` or `feature.<name>=off` on any address of the web UI. The web UI applies the parameter before the first render, removes it from the address, and keeps the choice in `localStorage` under the key `feature.<name>`. The stored text for "on" is `true`. "Off" removes the entry.

The flag fails closed. An absent entry, any other stored text, and a `localStorage` that the web UI cannot read all mean "off". The web UI ignores an unknown name, any other value, and a repeated parameter. It does not store, show, or run their text.

### 2. A Preview Flag is never an access control

Every user can switch a flag, and a link from another person can switch it. The broker does not know the flag. The web UI adds it to no parameter, header, or body of an API request. No requirement can rely on a flag to keep data from a user. The API operation behind a preview protects its data with its own rules, with the flag on and with the flag off.

The address with the parameter goes to the server of the web UI, so it can appear in server logs. A flag must therefore not contain personal data or a secret.

### 3. OpenFeature evaluates the flags, one time for each page load

The web UI evaluates flags with the OpenFeature Web SDK, the OpenFeature React SDK, and the OpenFeature `localStorage` provider. These packages are vendor-neutral, have the Apache-2.0 license, and need no flag service.

One component at the application root evaluates each registered flag at its first render and keeps an immutable snapshot. The value stays the same until the next full page load, so the navigation and the routes always agree. Components ask for a flag with `usePreviewFlag` only. One module imports the provider package, because its version is below `1.0.0` and its interface can change.

### 4. A Preview Flag is temporary

The feature that completes a preview removes the flag, its name in the registry, and its documentation. For the flag `activity`, that feature also decides how the web UI learns that a deployment offers activity. While the flag exists, the Activity link depends on the flag alone, and the page handles the `404` of `GET /api/me/activity`.

## Consequences

- A later preview adds one name to the registry and asks with `usePreviewFlag`. It needs no new mechanism.
- The choice belongs to one browser. A user with two browsers switches the flag two times, and two users of one browser profile share the choice.
- A switch in one tab has an effect in another open tab only after a full page load of that tab.
- The web UI gets four runtime dependencies: `@openfeature/core`, `@openfeature/web-sdk`, `@openfeature/react-sdk`, and `@openfeature/localstorage-provider`.
- An operator cannot switch a flag for a deployment. A preview that needs such control needs another decision.

## Alternatives Considered

- **A switch of our own on `localStorage`**: It repeats the evaluation, default, and test support that a maintained library has.
- **A build-time variable**: A user cannot switch it, and each value needs its own build.
- **A flag service** (Unleash, GrowthBook, flagd): It adds a deployment and sends flag requests to it. A preview for one browser does not need this.
- **A live flag value in each component**: The value can change without a page load. The navigation can then show a link to a route that does not exist.

## References

- [Feature specification](../specs/20261218-162810-activity-timeline-ui/spec.md)
- [Preview flag contract](../specs/20261218-162810-activity-timeline-ui/contracts/preview-flag.md)
- [Library research](../specs/20261218-162810-activity-timeline-ui/research.md#r1--flag-library)

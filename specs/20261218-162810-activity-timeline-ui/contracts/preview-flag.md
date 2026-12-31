# Contract: Preview Flag of the Web UI

**Date**: 2026-12-20 | **Spec**: [spec.md](../spec.md) | **Plan**: [plan.md](../plan.md)

This contract defines what a user and a test can observe of the Activity Page Flag: the query
parameter, the stored choice, the address after a page load, and the interface that components
use. The broker has no part in it (FR-008).

## Parameter

| Item | Value |
|---|---|
| Name | `feature.activity` |
| Values | `on`, `off` (lower case, exact) |
| Where | The query string of any address that loads the web UI |
| When | Each full page load, before the first render (FR-002, FR-003) |

```text
https://broker.example.com/delegations?feature.activity=on
https://broker.example.com/activity?feature.activity=off
```

## Parameter rules

The web UI decodes each name and value of the query by the form-encoding rules
(`application/x-www-form-urlencoded`) before it compares them.

| Query (other parameters can be present) | Flag after the load | Stored entry | Address after the load |
|---|---|---|---|
| no `feature.activity` | as stored | not changed | not changed |
| `feature.activity=on` | on | `feature.activity` = `true` | the parameter is removed |
| `feature.activity=off` | off | no entry | the parameter is removed |
| `feature.activity=on`, flag already on | on | not changed | the parameter is removed |
| `feature.activity=off`, flag already off | off | not changed | the parameter is removed |
| `feature.activity=yes`, `=ON`, `=1`, `=true`, `=` | as stored | not changed | not changed |
| `feature.activity` two or more times, with any values | as stored | not changed | not changed |
| `feature.other=on` (unknown name) | as stored | not changed | not changed |
| `feature.activity=on`, and `localStorage` rejects the write | off | none | the parameter is removed |

**Address change** (FR-004):

- The web UI removes exactly the one applied `feature.activity` segment.
- The path, every other query segment (byte for byte, in the same order), and the fragment stay.
- When no segment remains, the address has no `?`.
- The change adds no history entry and causes no page load and no request.

| Address before | Address after |
|---|---|
| `/delegations?feature.activity=on&ref=mail` | `/delegations?ref=mail` |
| `/activity?feature.activity=off` | `/activity` |
| `/agents/550e8400-e29b-41d4-a716-446655440000?session_token=a%2Bb&feature.activity=on#grants` | `/agents/550e8400-e29b-41d4-a716-446655440000?session_token=a%2Bb#grants` |
| `/delegations?feature.activity=yes` | `/delegations?feature.activity=yes` |

## Stored choice

| Item | Value |
|---|---|
| Storage | `localStorage` of the origin of the web UI |
| Key | `feature.activity` |
| Value for on | `true` |
| Value for off | no entry |

| Stored state | Flag |
|---|---|
| no entry | off |
| `true` | on |
| any other text (`false`, `on`, `TRUE`, `1`, empty) | off |
| `localStorage` cannot be read | off |

The web UI writes this entry only for an applied parameter. It writes no other entry for the flag
(FR-005, SR-003, SR-005).

## Effect of the flag

| Flag | Navigation | Address `/activity` | Activity requests |
|---|---|---|---|
| off | no Activity link | the existing "Page Not Found" page | none (FR-007) |
| on | link "Activity" after "Third-Party Sessions" | the Activity page | only after the user opens `/activity` (FR-010) |

The value of the flag is fixed for the lifetime of the document. No render, no event of the flag
library, and no change of the stored entry changes it. A switch in another tab takes effect in this
tab at its next full page load. A restore from the back/forward cache is not a page load, so the
value stays.

## Guarantees

- The flag causes no additional HTTP request. The web UI adds the flag to no parameter, header, or
  body of an API request (FR-008, SR-006).
- The first guarantee does not cover the address that the user opens. The browser sends the query of
  `/delegations?feature.activity=on` to the server of the web UI. It can also send it in the
  `Referer` header of same-origin requests, for example for the fonts that `web/index.html` loads
  before the address changes. An ignored parameter stays in the address, so later same-origin
  requests of that page can carry it in `Referer` also. The parameter can appear in server logs.
- The flag is not an access control. `GET /api/me/activity` answers the same with the flag on or
  off (SR-001).
- The web UI never stores, shows, or runs the text of a `feature.` parameter (SR-003). The consent
  page stores its address in `sessionStorage` as the return address before a service login. It first
  removes every `feature.` parameter from that address. The `session_token`, the other parameters,
  and the fragment stay. After the login, the address has no `feature.` parameter.

## Module interface

Components and tests use these declarations. Names are final; bodies are implementation.

```ts
// web/src/services/flags/previewFlags.ts
export const PREVIEW_FLAGS = ['activity'] as const;
export type PreviewFlagName = (typeof PREVIEW_FLAGS)[number];

// web/src/services/flags/featureParameter.ts
export interface FeatureParameterResult {
  /** Switches to apply, at most one for each known flag. */
  switches: Partial<Record<PreviewFlagName, boolean>>;
  /** The query string for the address, with a leading "?" or empty. */
  search: string;
}
export function readFeatureParameters(search: string): FeatureParameterResult;
/** Removes each parameter with the prefix "feature.", known or not. The other segments stay byte for byte. */
export function removeFeatureParameters(search: string): string;

// web/src/services/flags/bootstrap.ts
/** Applies the parameter, changes the address, and registers the provider. Never throws. */
export function startPreviewFlags(): void;

// web/src/components/flags/PreviewFlagsProvider.tsx
/** Evaluates each registered flag at its first render and gives this fixed snapshot to its children. */
export function PreviewFlagsProvider(props: { children: React.ReactNode }): React.ReactElement;

// web/src/hooks/usePreviewFlag.ts
/** The only way for a component to ask for a Preview Flag (FE-012). */
export function usePreviewFlag(name: PreviewFlagName): boolean;
```

**Rules for callers**:

- `web/src/main.tsx` calls `startPreviewFlags()` one time, before it renders.
- `web/src/App.tsx` renders `OpenFeatureProvider` and `PreviewFlagsProvider` above the router.
- Only `PreviewFlagsProvider` evaluates a flag. It uses `useOpenFeatureClient` of
  `@openfeature/react-sdk` and no hook that returns a live flag value. `App.tsx` imports only
  `OpenFeatureProvider` from it, and `bootstrap.ts` imports the Web SDK and the provider package. No
  other production module imports from `@openfeature/*`. No component reads `localStorage` or the
  query string for a flag.
- `AgentGrantDetailPage` calls `removeFeatureParameters` before it stores its return address. It
  does not read a flag from the query string.
- A component test sets a flag with `OpenFeatureTestProvider` of the React SDK around
  `PreviewFlagsProvider`.

# Data Model: Incremental Service Authorization

**Feature**: [spec.md](./spec.md) | **Research**: [research.md](./research.md) | **Date**: 2026-10-29

This feature adds one bounded context, `internal/domain/servicescope/`. It extends existing
aggregates and adds no aggregate root. It adds no typed entity ID, because no new entity has its
own UUID primary key (ADR 013).

## Value objects (`internal/domain/servicescope/`)

### VirtualServiceScope

| Field | Type | Rule |
|---|---|---|
| `Raw` | `string` | The exact requested string. It is never rewritten when granted (research R2). |
| `Identifier` | `string` | The text after `<public URL>/sessions/` |
| `Form` | `uuid` \| `canonical` | `uuid` only for the lowercase canonical UUID text. `canonical` when `canonical.Validate` accepts the text. |

- `Parse(raw, publicURL) (VirtualServiceScope, Kind)` returns one of three kinds:
  - `KindOrdinary`: the value does not start with the exact `<public URL>/sessions/` prefix;
  - `KindVirtual`;
  - `KindMalformed`: the value has the prefix but an invalid remainder.
- `Format(publicURL, service)` emits `<public URL>/sessions/<canonical_id>` when the service has a
  canonical ID, and `<public URL>/sessions/<uuid>` otherwise.
- `publicURL` is always `server.enduser.public_url` with trailing slashes removed. It is never taken
  from the request Host (FR-002, SR-004).

### ServiceScopeBinding

`map[string]id.ServiceID`, keyed by `VirtualServiceScope.Raw`. It is created when the authorization
endpoint resolves the scope and exists only inside the sealed authorization continuation
(AuthorizationSessionClaims). Consent and authorize re-entry recheck that each scope still resolves
to the bound service. It is never persisted: authorization codes and refresh-token sessions carry
no bindings (DEC-004 withdrawn, 2026-12-03). JSON form:
`{"https://broker.example.com/sessions/github":"880e8400-e29b-41d4-a716-446655440010"}`.

### RequestedServiceSet

An ordered list with no duplicates of `{ServiceID, Scopes []VirtualServiceScope}`. Duplicate canonical
and UUID scopes for one service merge into one entry (spec Edge Cases). Resolution rules:

1. Resolve each identifier through the service repository: `Get` for a UUID, `GetByCanonicalID`
   otherwise. A not-found result is an `ErrUnknownService`, which surfaces as `invalid_scope`.
2. Check eligibility against the agent (research R4). Failure is an `ErrServiceNotEligible`, which
   also surfaces as `invalid_scope`.
3. When a continuation binding exists, the resolved UUID must equal the bound UUID. A mismatch is
   an `ErrBindingMismatch`, which surfaces as `invalid_scope` and fails closed. Refresh resolves
   named scopes without bindings, against current service identities.

A repository failure surfaces as `server_error`. It is never treated as unknown.

### ServiceRequirementOutcome (result of `Evaluate`)

| Field | Meaning |
|---|---|
| `ServiceID` | The requested service |
| `CoveringPermissionSetIDs` | The agent's declared sets whose `service_scopes` include the service. These are the candidates, whether or not they are selected. |
| `Selected` | The service is included in at least one selected grant entry. |
| `RequiredScopesCovered` | The union of selected-set scopes, intersected with the ceiling, is a superset of the requirement's `required_scopes`. With `require_all_scopes` or no explicit requirements, inclusion and definition suffice for coverage, but usability still requires the full effective union. |
| `EffectiveScopes` | Selected permission-set union for this service, intersected with `required_scopes` only for an explicit fixed-scope requirement. All-scopes and agents without requirements use the full union. Preserve exchange's structural/inclusion/definition and empty-intersection denials (research R4). |
| `Usability` | One of `usable`, `missing`, `unusable_definitive`, or `unverifiable_transient`, verified against `EffectiveScopes`, not just configured required scopes (see SessionUsability) |
| `Satisfied` | `Selected && RequiredScopesCovered && Usability == usable` |

### SessionUsability

This value is returned by `OAuth2SessionService.CheckServiceUsability` for an explicit
`effectiveScopes` input. It is not persisted. Identity and scope checks apply whether access is
currently valid or refreshed. Absent refresh alone cannot disqualify valid access, but a recorded
`RefreshRejectedAt` always disqualifies it, even before access expiry (ADR 046). Refresh-token expiry
is never predicted.
Consent evaluates baseline and candidate contributions against one verified session snapshot,
then combines the selected candidates (research R4); submission recomputes the full live union.

| Value | Produced when |
|---|---|
| `usable` | No refresh rejection is recorded; access is valid (even without a refresh token), or an eligible expired-access refresh succeeded; stored scopes cover the effective scopes and established client identity matches. |
| `missing` | No session row exists. |
| `unusable_definitive` | A refresh rejection is recorded, even before access expiry; or access is expired and refresh is absent; or stored scopes do not cover the effective scopes; or established client identity does not match. Only observed HTTP 4xx `invalid_grant` (excluding 429) persists the rejection marker. |
| `unverifiable_transient` | Provider 5xx or 429, network error, storage error, or cancellation. No marker is written. |

## Extended aggregates and records

### AuthorizationSessionClaims (JWE, `internal/domain/oauth2/sessiontoken/`)

| New field | JSON | Rule |
|---|---|---|
| `RequestedServiceIDs` | `requested_service_ids` (omitted when empty) | Derived on the server when the token is issued. It is never accepted from the browser. |
| `ServiceScopeBindings` | `service_scope_bindings` (omitted when empty) | Bindings for the virtual scopes in `original_url` |

The TTL (10 min), the principal binding, the agent binding, and `original_url` normalization are
unchanged (ADR 016). Validate these properties independently at consent detail/submission and
subsequent authorize re-entry. Successful Save appends the same `session_token` JWE to the sealed
`original_url` in the server-built continuation URL, without renewing expiry. On re-entry remove
only that transport parameter for request comparison, use the sealed original request, and freshly
resolve its scopes against the sealed bindings before code issuance or proxy redirect. Changed
identity fails with `invalid_scope`; invalid/mismatched context fails existing session validation.
No code/upstream redirect is produced on failure, and browser-supplied IDs never replace bindings.

### AuthorizationCode and RefreshTokenSession (unchanged schema)

Authorization codes and refresh-token sessions store granted virtual scopes only as ordinary
strings in `Scope`. They carry no Service-Scope Bindings, and code exchange does not re-resolve
the services that authorize checked.

- Refresh narrowing applies to the new access token only. The successor refresh token keeps the
  predecessor's `Scope` (RFC 6749 §6): `refreshTokenScopeContextKey` carries the original scope from
  the refresh handler to successor creation.
- A requested scope outside the refresh token's `Scope` is widening and returns `invalid_scope`
  before rotation.
- A refresh checks only the Virtual Service Scopes its `scope` parameter names, against current
  identity, eligibility, grant coverage and usability, before rotation. A refresh that names none
  performs no service check.

Example three-step sequence (synthetic): code exchange grants `openid offline_access
https://broker.example.com/sessions/github`; refresh requesting only `openid offline_access` returns
an access token with those two scopes, and a successor refresh token that keeps all three, without
a service check. Scope-less refresh of the successor returns all three scopes, also without a
service check. A refresh of the successor that names the GitHub scope rechecks GitHub; if GitHub is
unusable, it returns non-consuming `invalid_scope`.

### UserSession (unchanged schema)

The **definitive unusability state** is ADR 046's observed rejection (DEC-003): `RefreshRejectedAt`
is set to the rejection time under `WithLockedSession`. Derived states:

| Derived state | Condition |
|---|---|
| Access valid now | `HasValidAccessToken()`; verified usability additionally requires effective scopes and matching client identity. |
| Refreshable | `CanRefresh()` |
| Definitively unusable | `RequiresReauthentication()`: a recorded rejection, even while the access token is valid, or an expired access token without a refresh token. |

A reconnect writes a new row state under the same lock. `setSessionTokens` clears the marker. A
termination deletes the row, and a late refresh finds `current == nil` and returns
`ErrSessionNotFound`. Neither path is changed (FR-018).

## No migration (DEC-004 withdrawn)

The planned migration `054_add_service_scope_bindings` is withdrawn with DEC-004 (2026-12-03). This
feature adds no migration.

## State transitions

```mermaid
stateDiagram-v2
    [*] --> Missing
    Missing --> Usable: provider login (callback stores session)
    Usable --> RefreshDue: access token expires
    RefreshDue --> Usable: refresh succeeds (single-flight, locked)
    RefreshDue --> Unusable: provider invalid_grant (marker persisted)
    RefreshDue --> RefreshDue: transient failure (no write)
    Unusable --> Usable: deliberate re-login (marker cleared)
    Usable --> Missing: terminate (row deleted)
    Unusable --> Missing: terminate
```

```mermaid
stateDiagram-v2
    [*] --> Requested: authorize with virtual scope(s)
    Requested --> Consent: any requested service unsatisfied
    Consent --> Consent: provider login round trip (selection preserved)
    Consent --> Requested: Save accepted (same authorize request plus original JWE)
    Requested --> CodeIssued: all satisfied (local)
    Requested --> UpstreamRedirect: all satisfied (proxy; virtual scopes stripped)
    CodeIssued --> RefreshGrant: code exchanged (virtual scopes are plain granted scopes)
    RefreshGrant --> RefreshGrant: refresh naming no virtual scope (no service check; access token may narrow, refresh scope kept)
    RefreshGrant --> RefreshGrant: named virtual scopes pass the check (access token may narrow, refresh scope kept)
    RefreshGrant --> RefreshGrant: named check fails → invalid_scope or server_error (not rotated)
```

## Glossary additions (`ARCHITECTURE.md`)

| Term | Definition |
|---|---|
| **Virtual Service Scope** | A scope string `<public URL>/sessions/<canonical-id-or-UUID>`. It asks that the authenticated user hold a usable, grant-covered session for one ThirdpartyOAuth2Service. It is never sent upstream and never advertised in discovery. |
| **Requested Service Set** | The deduplicated services named by an authorization request's Virtual Service Scopes, or by the virtual scopes a refresh request's `scope` parameter names. These requirements do not alter permanent agent configuration. |
| **Service-Scope Binding** | The map from a requested Virtual Service Scope string to its service UUID, sealed in the authorization continuation JWE. It pins identity through consent and authorize re-entry. It is not persisted on authorization codes or refresh tokens. |
| **Session Usability** | The verified ability of a UserSession to supply the configured service access now: `usable`, `missing`, `unusable_definitive`, or `unverifiable_transient`. |

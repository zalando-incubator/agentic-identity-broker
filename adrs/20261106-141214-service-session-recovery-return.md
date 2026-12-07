# Service-Specific Session Recovery Return

**Status**: Accepted (approved by mjungsbluth on 2026-11-13: https://github.com/zalando-incubator/agentic-identity-broker/pull/323#issuecomment-6857846872)
**Date**: 2026-10-29
**Scope**: End-User API RFC 8693 recoverable session errors, third-party session recovery, stored session usability
**Feature**: [055-incremental-service-authorization](../specs/055-incremental-service-authorization/spec.md)

## Supersedes

This ADR supersedes exactly two clauses of
[ADR 044: Service-Specific Session Recovery URL](044-service-specific-session-recovery-url.md):

1. The fixed `/sessions` return URI in the `error_uri` that ADR 044 defines.
2. The sentence "Provider refresh rejection leaves the stored session unchanged."

Every other ADR 044 decision remains binding:

- The authorization origin is the configured `PublicURL`, and the service UUID comes from resource
  resolution.
- The broker never uses the request Host, a query value, or a provider URL to build the link.
- The flow is a PKCE-protected browser GET, and same-origin `redirect_uri` validation still applies.
- Grant denials point to `/agents/{agent-id}`.
- Non-recoverable errors have no `error_uri`.
- The broker's `/oauth2/token` sends no `WWW-Authenticate` header.
- ExtProc forwards the URI unchanged.

ADR 044 is not edited in place.

## Context

Feature 055 lets users and MCP clients recover one broker-managed service. Each service has a
session page, `/sessions/{canonical-id-or-UUID}`. That page URL is also the service's Virtual
Service Scope. ADR 044 returns the browser to the generic `/sessions` list after provider sign-in,
so the user lands away from the service they are repairing (spec FR-006, SC-003).

ADR 044 also states that provider refresh rejection leaves the stored session unchanged. Since #271,
the broker has persisted a definitive `invalid_grant` refresh rejection, and
[ADR 046](046-observed-refresh-token-rejection.md) now defines that state as
`UserSession.RefreshRejectedAt` with `requires_reauthentication`. Consent, session pages, tool
exchange, and background maintenance must all agree on this state (spec FR-008, FR-018), so the
stale ADR 044 sentence must not remain binding.

## Decision

### 1. Recovery return target

For a recoverable RFC 8693 provider-session failure, the broker returns `400 invalid_grant` with:

```text
<public URL>/api/third-party/{serviceId}/oauth2/authorize?redirect_uri=<url.QueryEscape(<public URL>/sessions/{identifier})>
```

`{serviceId}` is the resolved service UUID. `{identifier}` is the service's current canonical ID,
or its UUID when it has none. For `PublicURL=https://broker.example.com`, service UUID
`880e8400-e29b-41d4-a716-446655440010`, and canonical ID `github`, the link is:

```text
https://broker.example.com/api/third-party/880e8400-e29b-41d4-a716-446655440010/oauth2/authorize?redirect_uri=https%3A%2F%2Fbroker.example.com%2Fsessions%2Fgithub
```

The authorize handler's same-origin `redirect_uri` validation does not change, and already accepts
this target. After the provider callback, the browser returns to the service page. The existing
callback result parameters are appended. Visiting the page or completing provider sign-in never
creates or changes an agent grant.

### 2. Rejected sessions follow ADR 046

The stale ADR 044 sentence is replaced by ADR 046 without change: only an observed HTTP 4xx
`invalid_grant` refresh response, recorded as `RefreshRejectedAt` under the locked update-only
refresh callback, marks a refresh token as rejected. Transient failures never record it, and a
successful provider callback clears it. A session requires reauthentication when its refresh token
was rejected, or when its access token has expired and no refresh token is stored. Feature 055 adds no second unusability state: a
recorded rejection makes the service `unusable_definitive` for Virtual Service Scopes and consent,
even while the stored access token has not expired, and the service page offers Login. No schema
change is required.

## Consequences

- Users who follow an exchange recovery link, or Login on a service page, return to that service's
  page.
- Clients that treated the encoded return target as exactly `/sessions` must accept the
  service-specific path. Both are broker-selected values of the existing optional `error_uri`, so
  End-User API versioning follows the rule recorded in ADR 044.
- A canonical-ID rename changes the return path of newly issued links. Links that were already
  issued with the old canonical path land on the not-found page after a rename, and the user can
  navigate from the session list.
- ADR 044, ADR 046, and this ADR now describe one rejected-refresh behavior.

## Alternatives considered

- **Keep `/sessions`**: Rejected. The user must find the service again in a list, and SC-003
  requires reaching the same service page directly.
- **Always use the UUID in the return path**: Rejected. The page URL would differ from the emitted
  Virtual Service Scope and from the identifier users see.
- **Accept a caller-supplied return path**: Rejected. It reopens open-redirect and parameter
  injection risks that ADR 044 closed.
- **Add a new `unusable_at` column**: Rejected. ADR 046's `RefreshRejectedAt` already expresses the
  state consistently, and a second field would need reconciliation.

## References

- [ADR 044](044-service-specific-session-recovery-url.md) (partially superseded)
- [ADR 046](046-observed-refresh-token-rejection.md) (observed refresh-token rejection)
- [ADR 038](038-proactive-token-refresh.md) (refresh concurrency and update-only termination)
- [ADR 016](016-authorization-session-anti-spoofing.md)
- Feature 055 [spec](../specs/055-incremental-service-authorization/spec.md) FR-006, FR-008, FR-016, FR-018. [research.md](../specs/055-incremental-service-authorization/research.md) R3 and R9.

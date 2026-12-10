# Contract: OpenAPI Description Changes (API Draft)

**Feature**: [../spec.md](../spec.md) | **Status**: Draft, needs maintainer confirmation (Principles IV, X)

No schema, status code, parameter, or response shape changes. Only descriptions and the patch
versions change. Patch versions apply rather than major bumps: unlike End-User 2.0.0
(`ARCHITECTURE.md:1283`, which changed human-category local impersonation and replaced `403
access_denied` while leaving third-party token exchange on its established contract), third-party
token exchange already returns `400 invalid_grant` with the service-specific recovery `error_uri`
and `scope` for unusable sessions (`adrs/046-observed-refresh-token-rejection.md`), so adding
client-ID invalidation as another cause stays within the documented recovery purpose
(`ARCHITECTURE.md:1281,1285`). Admin `PUT /api/services/{service-id}` keeps its existing request,
response, and conflict contract while documenting its operational effect on third-party sessions.

## 1. End-User API (`api/enduser/openapi.yaml`, 2.2.0 → 2.2.1)

`components.schemas.UserSessionSummary.properties.requires_reauthentication.description`:

```yaml
description: |
  True when the broker cannot obtain another access token for this session: the
  provider rejected the stored refresh token with `invalid_grant`, the access token
  expired and no refresh token is stored, or the service's client ID changed after the
  session was established. A recorded rejection or client-ID change takes effect even
  while the stored access token has not expired. A client-ID change stays in effect if
  the client ID later changes back. An expired access token with a stored, not-rejected
  refresh token does not require reauthentication. Connect the service again to clear
  this state.
```

## 2. Admin API (`api/admin/openapi.yaml`, 3.2.0 → 3.2.1)

Append to the `PUT /api/services/{service-id}` description:

```yaml
  **Effect on user sessions**: When the update changes the service's stored client ID,
  including a switch between `static` and `cimd` client registration or a change from
  `filesystem` to `stored` credentials, every user session of this service that was not
  established with the new client ID is invalid from that commit on. Affected
  users must connect the service again; agents receive `invalid_grant` with a reconnection
  `error_uri` until they do. A change back to an earlier client ID does not restore
  invalidated sessions. A change to `filesystem` credentials invalidates nothing at commit;
  the broker compares each session with the client-ID file when the session is next used.
  Secret rotation, a repeated client ID, and changes to the icon, scopes, metadata, or
  protected resources invalidate nothing. A rejected update invalidates nothing.
```

## 3. Not changed

- Token-exchange error responses and `error_uri` targets (API-003).
- Session-list, session-detail, consent, and impersonation response shapes.

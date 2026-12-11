# Contract: OpenAPI Description Changes (API Draft)

**Feature**: [../spec.md](../spec.md) | **Status**: Draft, needs maintainer confirmation (Principles IV, X)

No schema, status code, parameter, or response shape changes. Only descriptions and the patch
versions change. Patch versions apply rather than major bumps: unlike End-User 2.0.0
(`ARCHITECTURE.md` §5, "End-User API 2.0.0", which changed human-category local impersonation and replaced `403
access_denied` while leaving third-party token exchange on its established contract), third-party
token exchange already returns `400 invalid_grant` with the service-specific recovery `error_uri`
and `scope` for unusable sessions (`adrs/046-observed-refresh-token-rejection.md`), so adding
client-ID invalidation as another cause stays within the documented recovery purpose
(`ARCHITECTURE.md` §5, "API versioning" and "End-User API 2.1.0"). Admin `PUT /api/services/{service-id}` keeps its existing request,
response, and conflict contract while documenting its operational effect on third-party sessions.

## 1. End-User API (`api/enduser/openapi.yaml`, 2.3.0 → 2.3.1)

`components.schemas.UserSessionSummary.properties.requires_reauthentication.description`:

```yaml
description: |
  True when the broker cannot obtain another access token for this session: the
  provider rejected the stored refresh token with `invalid_grant`, the access token
  expired and no refresh token is stored, or the broker recorded that the service's
  client ID changed after the session was established. A credential-file change is
  recorded when the session is next used (token request, refresh, or sweep). A recorded
  rejection or client-ID change takes effect even while the stored access token has not
  expired. A client-ID change stays in effect if the client ID later changes back. An
  expired access token with a stored, not-rejected
  refresh token does not require reauthentication. Connect the service again to clear
  this state.
```

`paths./api/third-party/{serviceId}/session/refresh.post.responses.409.description` (replace full `409` response description, preserving `refresh_rejected`):

```yaml
description: |
  The session cannot be refreshed. `refresh_unavailable` means no refresh token is
  stored, or the session was invalidated by a service client-ID change (no provider
  refresh request is sent even if a refresh token is stored; reconnect the service to
  obtain a new session). `refresh_rejected` means the provider already rejected the stored
  refresh token with `invalid_grant`; the broker does not contact the provider again and
  the user must log in to the service again.
```

## 2. Admin API (`api/admin/openapi.yaml`, 4.0.0 → 4.0.1)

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

Update `POST /api/sessions/sweep` operation description (failed-candidates paragraph) and its response schema `failed` field description:

```yaml
  # Operation description (failed candidates):
  Failed candidates leave stored tokens unchanged, except that a provider `invalid_grant`
  records refresh rejection and the first detection of a changed client-ID file on a due
  filesystem session persists client-ID invalidation (later sweeps exclude the session).

  # Response `failed` field description:
  Number of due candidates whose refresh failed. Stored tokens stay unchanged; a provider
  `invalid_grant` records refresh rejection, and first detection of a changed client-ID
  file on a filesystem session records client-ID invalidation so later sweeps exclude it.
```

## 3. Not changed

- Token-exchange error responses and `error_uri` targets (API-003).
- Session-list, session-detail, consent, and impersonation response shapes.

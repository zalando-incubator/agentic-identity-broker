# Contract: Client-ID Session Invalidation

**Feature**: [../spec.md](../spec.md) | **Data model**: [../data-model.md](../data-model.md)

This contract defines the observable behavior. It is the source for the OpenAPI description
changes ([openapi-descriptions.md](openapi-descriptions.md)), the ADR, and the E2E assertions.
The HTTP shapes of every response in this contract already exist. No new field, status, or
error code is added (API-001–API-003).

## 1. Admin API updates (`PUT /api/services/{service-id}`, every service kind)

An update that changes the effective stored client ID commits, in its own transaction, one Client
Identity Epoch increment and one change-history row. It writes no session row and waits for no
session lock. From that commit on, every session read derives the invalidation (data-model §3). A
request that is rejected for any reason (`400`, `404`, `409`, `412`, `422`, `5xx`) records nothing.

| Change in the committed update | Epoch and history | Sessions invalidated from the commit on |
|---|---|---|
| Stored `client_id` A → B (shared-secret, public, Google flavor, discovered static) | +1, row B | Every session of the service whose Established Client ID is not B, including none recorded |
| `client_registration` `static` ↔ `cimd` (the stored client ID changes to or from the derived CIMD URL) | +1, row with the new stored client ID | Same rule, with the new stored client ID |
| `credential_source` `filesystem` → `stored` with `client_id` B | +1, row B | Same rule, with B |
| `credential_source` `stored` → `filesystem` | None | None at commit (FR-003); detection at use (§2), which also invalidates sessions without an Established Client ID |
| `filesystem` → `filesystem` (any change) | None | None at commit; detection at use (§2) |
| Repeated `client_id` A, secret rotation, icon, scopes, metadata, protected resources, display name, discovery status | None | None |
| Issuer change or DCR re-registration on a service with protected-resource discovery, with sessions | None | Unchanged: `409`, nothing committed (a manual issuer change on a stored service without protected-resource discovery commits and follows the client-ID rules above) |

A session that a change left behind stays invalid when the client ID later changes back to its
Established Client ID, because the history row of the intermediate client lies after the session's
epoch (US1.8). A session that already used the new client ID before the change stays usable (US1.7).

Sessions whose Established Client ID already differs from the stored client ID when the feature is
deployed have `client_id_invalidated_at` set by migration `059` (after schema migration `058`), so
their deployment-time invalidation is durable even if the client ID later changes to that value (research §6).

## 2. Use of a session (token release and refresh)

The broker evaluates the steps in order. The first step that applies decides.

| Step | Condition | Result |
|---|---|---|
| 1 | No session | Existing `session_missing` behavior |
| 2 | Session is client-ID invalidated: derived (superseded) or persisted | `client_id_invalidated`. No decryption, no provider request. |
| 3 | Service is `filesystem` and `ReadClientID` fails (missing binding, not found, permission denied, empty, too large, not regular, read failed) | Existing `credential_source_unavailable` server error without `error_uri`. Nothing is written (US2.3). |
| 4 | Service is `filesystem` and the file value differs from the Established Client ID, or none is recorded | Persist `client_id_invalidated_at` on this session under the session lock if the callback generation is unchanged; if a newer callback generation committed before the lock, leave the new session untouched and return `client_id_invalidated` for this request without retrying. |
| 5 | Otherwise | Existing behavior: release a valid token, or refresh. At refresh, an `identity_mismatch` or `identity_missing` result persists the invalidation as in step 4 only when the comparison used a provider read taken after the session lock or the locked row's callback generation matches the refresh start, keeps the existing `session.oauth2.credential_source_failed` (`operation=refresh`) log, and returns `client_id_invalidated` (joining `ErrClientIDInvalidated`, `ErrReauthenticationRequired`, and `ErrRefreshNotAvailable`). |

Steps 3 and 4 use the service credential source resolved at the start of the request. Step 3 reads
only the client-ID file. The refresh path keeps its existing `ReadPair` call. Background refresh,
on-demand refresh, `POST /api/third-party/{serviceId}/session/refresh`, and the session sweep all
use these steps. Forced refresh joins `ErrClientIDInvalidated` with `ErrRefreshNotAvailable` and
returns `409 refresh_unavailable` with no provider request even when a refresh token is stored
(documented in `contracts/openapi-descriptions.md`). Background refresh and the sweep skip a
session that is already invalidated at step 2 and count no failure; on a due filesystem session
whose client-ID file changed, a real sweep's first detection at step 4/5 persists
`client_id_invalidated_at` and counts the candidate as `failed`, and later sweeps exclude it.

Every flight recipient that receives a session from a refresh started by another request checks
`ClientIDInvalidated()` on the returned session before it decrypts anything, independent of the
epoch comparison (closing the same-epoch case where another request persisted a file-detected
invalidation before the flight locked the row and a background flight returned that row with a nil
error). In addition, when the request's own service entity has a greater Client Identity Epoch than
the one that the refresh's read saw, the request reads the session again and repeats step 2 before
it decrypts anything. A token that such a refresh obtained is therefore never released to requests
that start after the Admin update response.

## 3. Third-party token exchange response (FR-009)

```http
HTTP/1.1 400 Bad Request
Content-Type: application/json
Cache-Control: no-store
Pragma: no-cache

{
  "error": "invalid_grant",
  "error_description": "User session is unavailable. Please re-authenticate.",
  "error_uri": "<public URL>/api/third-party/<service-id>/oauth2/authorize?redirect_uri=<url-encoded public URL>/sessions/<service-identifier>",
  "scope": "<public URL>/sessions/<service-identifier>"
}
```

`<service-identifier>` is the service's current canonical ID when set, otherwise its UUID
(`adrs/044-service-specific-session-recovery-url.md`,
`adrs/20261106-141214-service-session-recovery-return.md`).

| Diagnostic field | Value |
|---|---|
| stage | `session_lookup` (release) or `refresh` |
| detail | `credential_identity_changed` |
| outcome | `reauth_required` |
| recovery | `reauthenticate`, target `provider_session` |

The `error_description` text is the existing one for every reauthentication outcome. An ExtProc
gateway forwards the `error_uri` in its existing `403` challenge and URL-elicitation body.

## 4. Session views (FR-011, FR-012)

| Surface | Invalidated session |
|---|---|
| `GET /api/third-party/sessions`, session detail | `requires_reauthentication: true`, `is_expired: true`. Other fields unchanged. `access_token_expired` still reports the stored expiry. |
| Sessions page | Existing "Login required" badge, "Log in to reconnect" hint, Login and Terminate actions |
| Agent consent screen | The service is listed as not connected |
| Impersonation consent check | `consent_included_session_unusable` or `consent_mandatory_session_unusable` with the agent consent URL |
| AuthZEN access evaluation | Unchanged. The evaluation decides on the grant only and reads no session; the gateway's later token exchange returns the §3 response |
| Session health metrics | Counted with `refresh_usable=false` |

The session list never reads credential files. It reports the recorded state.

## 5. Recovery (FR-013)

The existing authorize flow with the current client ID replaces the session in place: a new callback
generation, the new Established Client ID, the current Client Identity Epoch, cleared
`client_id_invalidated_at` and refresh rejection, and new tokens. A callback whose state was sealed with another client ID fails before code exchange,
as `041-oauth2-client-secret-file-overrides` already defines, now for every service kind. Terminate deletes the session as before.

## 6. Data that never leaves the broker (SR-003)

Invalidation, detection, and recovery responses, and all logs, spans, and metrics never contain
token values, client secrets, credential file paths, or file contents. Client IDs appear only where
the existing Admin API and its existing `oauth2 service updated` log already record them. In
token-request paths and every signal added by
this feature, neither the Established Client ID, the Client Identity Epoch, the change history, nor
`client_id_invalidated_at` appears in any API response, log, span, or metric.

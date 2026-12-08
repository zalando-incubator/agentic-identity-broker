# Contract: Client-ID Session Invalidation

**Feature**: [../spec.md](../spec.md) | **Data model**: [../data-model.md](../data-model.md)

This contract defines the observable behavior. It is the source for the OpenAPI description
changes ([openapi-descriptions.md](openapi-descriptions.md)), the ADR, and the E2E assertions.
The HTTP shapes of every response in this contract already exist. No new field, status, or
error code is added (API-001–API-003).

## 1. Admin API updates (`PUT /api/services/{service-id}`, every service kind)

The update and the invalidation commit in one transaction. A request that is rejected for any
reason (`400`, `404`, `409`, `412`, `422`, `5xx`) invalidates nothing.

| Change in the committed update | Sessions invalidated at commit |
|---|---|
| Stored `client_id` A → B (shared-secret, public, Google flavor, discovered static) | Every session of the service whose Established Client ID is not B, including none recorded |
| `client_registration` `static` ↔ `cimd` (the stored client ID changes to or from the derived CIMD URL) | Same rule, with the new stored client ID |
| `credential_source` `filesystem` → `stored` with `client_id` B | Same rule, with B |
| `credential_source` `stored` → `filesystem` | None at commit; detection at use (§2) |
| `filesystem` → `filesystem` (any change) | None at commit; detection at use (§2) |
| Repeated `client_id` A, secret rotation, icon, scopes, metadata, protected resources, display name, discovery status | None |
| Issuer change or DCR re-registration with sessions | Unchanged: `409`, nothing committed |

An already invalidated session keeps its original `client_id_invalidated_at`. A later change back to
the session's Established Client ID does not clear it (US1.8).

## 2. Use of a session (token release and refresh)

The broker evaluates the steps in order. The first step that applies decides.

| Step | Condition | Result |
|---|---|---|
| 1 | No session | Existing `session_missing` behavior |
| 2 | Session is client-ID invalidated | `client_id_invalidated`. No decryption, no provider request. |
| 3 | Service is `filesystem` and `ReadClientID` fails (missing binding, not found, permission denied, empty, too large, not regular, read failed) | Existing `credential_source_unavailable` server error without `error_uri`. Nothing is written (US2.3). |
| 4 | Service is `filesystem` and the file value differs from the Established Client ID, or none is recorded | Persist the invalidation under the session lock if the callback generation is unchanged. Then `client_id_invalidated`. |
| 5 | Service is `stored`, `credential_source_transitioned` is true, and no Established Client ID is recorded | As step 4 (ADR 041 `identity_missing`) |
| 6 | Otherwise | Existing behavior: release a valid token, or refresh. At refresh, an `identity_mismatch` or `identity_missing` result persists the invalidation as in step 4. |

Step 3 reads only the client-ID file. The refresh path keeps its existing `ReadPair` call.
Background refresh, on-demand refresh, `POST /api/third-party/sessions/{service-id}/refresh`, and
the session sweep all use these steps. Background refresh and the sweep skip a session that is
already invalidated at step 2 and count no failure.

## 3. Third-party token exchange response (FR-009)

```http
HTTP/1.1 400 Bad Request
Content-Type: application/json
Cache-Control: no-store

{
  "error": "invalid_grant",
  "error_description": "User session is unavailable. Please re-authenticate.",
  "error_uri": "<public URL>/api/third-party/<service-id>/oauth2/authorize?redirect_uri=<url-encoded public URL>/sessions"
}
```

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
| Impersonation and AuthZEN consent check | `consent_included_session_unusable` or `consent_mandatory_session_unusable` with the agent consent URL |
| Session health metrics | Counted with `refresh_usable=false` |

The session list never reads credential files. It reports the recorded state.

## 5. Recovery (FR-013)

The existing authorize flow with the current client ID replaces the session in place: a new callback
generation, the new Established Client ID, cleared `client_id_invalidated_at` and refresh rejection,
and new tokens. A callback whose state was sealed with another client ID fails before code exchange,
as ADR 041 already defines, now for every service kind. Terminate deletes the session as before.

## 6. Data that never leaves the broker (SR-003)

Responses, logs, spans, and metrics never contain token values, client secrets, credential file
paths, or file contents. Client IDs appear only where the existing Admin API already returns them.
Neither the Established Client ID nor `client_id_invalidated_at` appears in any API response, log,
span, or metric.

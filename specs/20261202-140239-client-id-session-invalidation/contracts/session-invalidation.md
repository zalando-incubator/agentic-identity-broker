# Contract: Client-ID Session Invalidation

**Feature**: [../spec.md](../spec.md) | **Data model**: [../data-model.md](../data-model.md)

This contract defines the observable behavior. It is the source for the OpenAPI description
changes ([openapi-descriptions.md](openapi-descriptions.md)), the ADR, and the E2E assertions.
The HTTP shapes of every response in this contract already exist. No new field, response shape, or
error code is added, while End-User API bumps its major version (`2.5.0 → 3.0.0`) because previously
successful token releases after an Admin client-ID change now return `400 invalid_grant` and forced
refresh on a filesystem client-ID mismatch changes from `500 internal_error` to `409 refresh_unavailable`
(API-001–API-003; [openapi-descriptions.md](openapi-descriptions.md)).

## 1. Admin API updates (`PUT /api/services/{service-id}`, every service kind)

An update that changes the effective stored client ID commits, in its own transaction, one Client
Identity Epoch increment and one change-history row. It writes no session row and waits for no
session lock. From that commit on, every session read derives the invalidation (data-model §3). A
request that is rejected for any reason (`400`, `404`, `409`, `412`, `422`, `5xx`) makes no epoch,
history, or session change; the existing discovery-failure status write is unchanged.

| Change in the committed update | Epoch and history | Sessions invalidated from the commit on |
|---|---|---|
| Stored `client_id` A → B (shared-secret, public, Google flavor, discovered static) | +1, row B | Every session of the service whose Established Client ID is not B, including none recorded |
| `client_registration` `static` ↔ `cimd` (when the stored client ID changes to or from the derived CIMD URL; an equal stored client ID records no change) | +1, row with the new stored client ID | Same rule, with the new stored client ID |
| `credential_source` `filesystem` → `stored` with `client_id` B | +1, row B | Same rule, with B |
| `credential_source` `stored` → `filesystem` | None | None at commit (FR-003); detection at use (§2), which also invalidates sessions without an Established Client ID |
| `filesystem` → `filesystem` (any change) | None | None at commit; detection at use (§2) |
| Repeated `client_id` A, secret rotation, icon, scopes, metadata, protected resources, display name, discovery status | None | None |
| Issuer change or DCR re-registration on a service with protected-resource discovery, with sessions | None | Unchanged: `409`, no epoch, history, or session change; the existing discovery-failure status write is unchanged (a manual issuer change on a stored service without protected-resource discovery commits and follows the client-ID rules above) |

A session that a change left behind stays invalid when the client ID later changes back to its
Established Client ID, because the history row of the intermediate client lies after the session's
epoch (US1.8). A session that already used the new client ID before the change stays usable (US1.7).

Sessions whose Established Client ID already differs from the stored client ID when the feature is
deployed have `client_id_invalidated_at` set by migration `063` (after schema migration `062`), so
their deployment-time invalidation is durable even if the client ID later changes to that value (research §6).
Migration `063` also marks sessions without a recorded client ID on stored services that were
transitioned from file-based credentials, because their tokens may come from the previous file
client ID.

## 2. Use of a session (token release and refresh)

The broker evaluates the steps in order. The first step that applies decides.

| Step | Condition | Result |
|---|---|---|
| 1 | No session | Existing `session_missing` behavior |
| 2 | Session is client-ID invalidated: derived (superseded) or persisted | `client_id_invalidated`. No decryption, no provider request. |
| 3 | Service is `filesystem` and `ReadClientID` fails (missing binding, not found, permission denied, empty, too large, not regular, read failed) | Existing `credential_source_unavailable` server error without `error_uri`. Nothing is written (US2.3). |
| 4 | Service is `filesystem` and the file value differs from the Established Client ID, or none is recorded | Persist `client_id_invalidated_at` on this session under the session lock only if the post-lock read shows the compared callback generation and the compared locked service state (version, credential source, canonical ID). If a newer callback generation committed before the lock, leave the new session untouched and re-evaluate the request once from step 1 with the new session; a second newer generation returns the transient `session_changed` detail without writing. If the locked service state changed, write nothing and re-evaluate the request once from step 1 with a fresh session and service read; a second stale service state returns the step 3 failure without writing. |
| 5 | Otherwise | Existing behavior: release a valid token, or refresh. For a `filesystem` service at refresh, an `identity_mismatch` or `identity_missing` result persists the invalidation as in step 4 only when the comparison used a provider read taken after the session lock or the locked row's callback generation matches the refresh start, keeps the existing `session.oauth2.credential_source_failed` (`operation=refresh`) log, and returns `client_id_invalidated` (joining `ErrClientIDInvalidated`, `ErrReauthenticationRequired`, and `ErrRefreshNotAvailable`). On a previously transitioned `stored` service, a legacy session without a recorded client ID that migration `063` did not mark keeps its existing non-persistent refresh refusal (`041-oauth2-client-secret-file-overrides`). |

Steps 3 and 4 use the service credential source resolved at the start of the request. Each replica reads its own mount: while mounts disagree after a publication, the result depends on the replica that serves the request (FR-005, SC-002). Step 3 reads
only the client-ID file. In `refreshLockedSession`, a `filesystem` service runs steps 3 and 4
(`ReadClientID` and comparison) before the `CanRefresh` check and before `ReadPair`, so a changed
client-ID file is detected and persisted even when the secret file is missing or no refresh token
is stored; once steps 3 and 4 pass, refresh keeps its existing `ReadPair` call to load the pair.
Background refresh, on-demand refresh, `POST /api/third-party/{serviceId}/session/refresh`, and the
session sweep all use these steps. Forced refresh joins `ErrClientIDInvalidated` with
`ErrRefreshNotAvailable` and returns `409 refresh_unavailable` with no provider request even when a
refresh token is stored (documented in `contracts/openapi-descriptions.md`). Background refresh and
the sweep skip a session that is already invalidated at step 2 and count no failure; on a due
filesystem session whose client-ID file changed, a real sweep's first detection at step 4/5 persists
`client_id_invalidated_at` and counts the candidate as `failed`, and later sweeps exclude it. A due candidate without a refresh token reaches `checkUnrefreshableSweepCandidate` instead of `refreshLockedSession`; its locked, still-due branch runs steps 3 and 4 with the credential source and service state from the post-lock read, without a provider lookup or secret read, before it returns unavailable. A dry run reads no file and writes nothing. Selection and counts follow [openapi-descriptions.md](openapi-descriptions.md) §2.

Virtual Service Scope evaluation (`ServiceSessionSnapshot` via `GetValidAccessToken`) also applies
steps 3 and 4 for `filesystem` services: a client-ID mismatch or missing Established Client ID maps
to `unusable_definitive`, and a `ReadClientID` failure maps to `unverifiable_transient` (producing
`temporarily_unavailable` in browser authorization, `server_error` in impersonation, and
`500 server_error` in server-mode refresh).

Every flight recipient that receives a session from a refresh started by another request checks
`ClientIDInvalidated()` on the returned session before it decrypts anything (closing the case where
another request persisted a file-detected invalidation before the flight locked the row and a
background flight returned that row with a nil error). Because the flight key is principal and service, a recipient also consumes the result only when its session ID and callback generation match the session that the recipient read; otherwise it discards the result and its error without decrypting and re-evaluates its own session once. If the user reconnected in the meantime, the request fails with the transient `session_changed` detail (token exchange `session_changed`, `infrastructure_error`, `retry`) and does not act on the replacement session. A recipient whose session generation matches but whose returned access token expired before release also re-evaluates once; if the token expires again, the request fails with the transient `refreshed_token_expired` detail (token exchange `refreshed_token_expired`, `infrastructure_error`, `retry`) and releases no token. `GetValidAccessTokenForService`, `GetValidAccessToken`, and `ForceRefreshSession` apply this. A background refresh that joins another generation's flight discards that result and runs one due check for its own generation under the same lock guard. Every request that starts after an Admin
client-ID change commits reads the committed epoch and history on its first session read and rejects
at step 2 without joining any refresh flight, so no token obtained by an earlier flight is released
to requests starting after the Admin update response.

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
| AuthZEN access evaluation | Unchanged. The evaluation decides on the grant only and reads no session (`adrs/048-authzen-delegation-pip.md`, `docs/api/authzen-evaluation.md`); the gateway's later token exchange returns the §3 response |
| Session health metrics | Counted with `refreshable=false` |

The session list never reads credential files. It reports the recorded state.


## 5. Recovery (FR-013)

The existing authorize flow with the current client ID replaces the session in place: a new callback
generation, the new Established Client ID, the current Client Identity Epoch, cleared
`client_id_invalidated_at` and refresh rejection, and new tokens. Initiation keeps sealing only the full client ID for the kinds sealed before this feature (so a
previous-release pod can serve the callback and existing state tokens do not grow) and seals a
fixed-size SHA-256 digest of the initiating client ID for the other kinds (so long public/DCR client
IDs stay within the 6,000-byte state limit). The session records the client ID that the successful
code exchange used. A callback whose sealed identity differs from the current client ID at callback fails before code exchange, as
`041-oauth2-client-secret-file-overrides` already defines, now for every service kind. Terminate
deletes the session as before.

## 6. Data that never leaves the broker (SR-003)

Invalidation, detection, and recovery responses, and all logs, spans, and metrics never contain
token values, client secrets, credential file paths, or file contents. Client IDs appear only where
the existing Admin API and its existing `oauth2 service updated` log already record them. In
token-request paths and every signal added by
this feature, neither the Established Client ID, the Client Identity Epoch, the change history, nor
`client_id_invalidated_at` appears in any API response, log, span, or metric.

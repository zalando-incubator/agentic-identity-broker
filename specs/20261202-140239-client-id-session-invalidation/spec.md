# Feature Specification: Invalidate Sessions After a Service Client-ID Change

**Feature Branch**: `jb/confident-pasteur-d7zqb3`

**Created**: 2026-12-02

**Status**: Implemented — the API description confirmation (`tasks.md` T013) is recorded in `plan.md`

**Input**: User description: "I need sessions to get invalidated after service client-id change" — [Issue #388 — Invalidate tokens after service client-id change](https://github.com/zalando-incubator/agentic-identity-broker/issues/388)

When the OAuth client ID that the broker uses for a third-party service changes, every user
session that the broker established with the previous client ID must stop working at once. The
broker must not release, refresh, or rely on tokens that it obtained with the old client. Each
affected user must get the existing one-step reconnection link the next time an agent needs that
service. Sessions for other services and all user delegations stay unchanged.

**Current behavior** (read on 2026-12-02 from `internal/domain/oauth2session/` and
`adrs/041-oauth2-client-secret-file-overrides.md`):

- New sessions of shared-secret services record the client ID that established them. Static
  public, CIMD, and Google-flavor services record none.
- The broker compares that recorded client ID with the current client ID only at code exchange
  and at refresh. A still-valid stored access token is released without a comparison. An agent
  can therefore keep receiving a token obtained with the old client until that token expires.
- After an Admin API client-ID change, sessions without a recorded client ID on unmarked stored
  services try to refresh with the new client; a provider `invalid_grant` already yields a recovery
  link, while other provider or server failures end in a broker `500`. Previously transitioned stored
  services and filesystem services already refuse a missing identity at code exchange and refresh.
- No Admin API write connects a client-ID change to the sessions it affects. Users and operators
  find out only through failing agent requests.

## Clarifications

### Session 2026-12-02

- Q: When the client ID later returns to the value that established an invalidated session, does that session become usable again? → A: No. An invalidated session stays unusable until the user reconnects or terminates it.
- Q: Must ExtProc stop injecting provider tokens it cached before a client-ID change? → A: No. Those tokens run out within the existing ExtProc cache lifetime, bounded by `cache.max_ttl`. ExtProc is not changed.
- Q: When a session on a filesystem-sourced service has no recorded client ID (a legacy session, or one created before a stored-to-filesystem transition), what happens at its next use? → A: The broker treats it as a mismatch. It invalidates the session, returns the recovery `error_uri`, and releases no token.
- Q: Does the feature need its own audit record, for example with an invalidated-session count? → A: No. The existing audit logging under `coding-standards/LOGGING.md` is sufficient. The feature defines no dedicated audit record and no count.

### Session 2026-12-13

- Q: Is the ExtProc cache window (FR-016) acceptable for issue #388, which asks for sessions to become unusable immediately? → A: Yes. The issue owner accepted the window that `cache.max_ttl` bounds.
- Q: May a legacy session without a recorded client ID on a previously transitioned stored service keep releasing its access token until the next client-ID change? → A: No. Migration `063` invalidates these sessions at deployment, because no rule can tell which client issued their tokens. Sessions without a recorded client ID on never-transitioned stored services stay usable.

## User Scenarios & Testing *(mandatory)*

Each numbered acceptance scenario requires one corresponding E2E scenario under `tests/e2e/`
(Constitution XIII). Scenario US3.3 is a browser scenario under `tests/e2e/frontend/`.

### User Story 1 - Operator Changes a Service's Client ID Through the Admin API (Priority: P1)

An operator registers a new OAuth client with a provider and updates the broker service to use
its client ID. For every token request that starts after the update succeeds, the broker releases
or refreshes no token from a session that was established with the previous client ID. This applies
to every kind of service whose client ID an operator can change.

**Why this priority**: The operator story is the security guarantee of the issue. Without it, a
provider token obtained under a retired or compromised client keeps flowing to agents.

**Independent Test**: Establish sessions for two users on one service and one session on an
unrelated service. Change the first service's client ID through the Admin API. Then run token
exchanges for all three sessions.

**Acceptance Scenarios**:

1. **US1.1 — Valid access token no longer released**: **Given** a user session for a stored-credential, shared-secret service, established with client ID A and holding an unexpired access token, **When** an operator replaces the service's client ID with B through the Admin API and an agent then requests a token for that service on the user's behalf, **Then** the broker answers `400 invalid_grant` with the service-specific recovery `error_uri` and does not return the stored access token.
2. **US1.2 — No refresh with any client**: **Given** the session from US1.1 with an expired access token and a stored refresh token, **When** an agent requests a token after the change or the user requests a manual refresh via `POST /api/third-party/{serviceId}/session/refresh`, **Then** the broker sends no refresh request to the provider, answers the token exchange as in US1.1, and answers the manual refresh with `409 refresh_unavailable`.
3. **US1.3 — Every service kind**: **Given** sessions established on a static public service, on a Google-flavor service, and on a static service whose operator switches it to CIMD client registration (changing the stored client ID), **When** each service's effective client ID changes through the Admin API, **Then** every one of those sessions is invalidated as in US1.1.
4. **US1.4 — Sessions without a recorded client ID**: **Given** a session created before the broker recorded client IDs for that service kind, **When** the service's client ID changes through the Admin API, **Then** that session is invalidated as in US1.1.
5. **US1.5 — Changes that keep the client ID**: **Given** a session established with client ID A, **When** an operator rotates only the client secret, changes only the icon, scopes, or metadata, or repeats client ID A in a full replacement, **Then** the session stays usable and the agent receives a token.
6. **US1.6 — Failed update changes nothing**: **Given** a session established with client ID A, **When** an Admin API update to client ID B fails validation or loses a version conflict, **Then** the session stays usable.
7. **US1.7 — Only superseded sessions**: **Given** two sessions established with client ID A and one session already established with client ID B on the same service (for example, established under a `filesystem` credential source that rotated to B before an Admin `filesystem` → `stored` update to B), **When** the Admin update sets the service's stored client ID to B, **Then** both A sessions are invalidated as in US1.1, and the B session stays usable.
8. **US1.8 — Invalidation survives a revert**: **Given** a session established with client ID A and invalidated by a change to B, **When** an operator changes the client ID back to A through the Admin API and an agent requests a token, **Then** the broker answers as in US1.1, and the session still reports `requires_reauthentication: true`.

---

### User Story 2 - Client ID Changes in a Mounted Credential File (Priority: P1)

An operator rotates a filesystem-sourced service to a new client by publishing a new client-ID file
and secret file. No Admin API write occurs. The first time the broker would use a session
established with the old client ID, it detects that the current client ID differs. It then
invalidates the session instead of releasing its token.

**Why this priority**: The issue explicitly names the credential file as a change path. File
rotation bypasses every Admin API hook, so it is the path most likely to leak old-client tokens.

**Independent Test**: Establish a session on a filesystem-sourced service. Publish a new client-ID
and secret pair, then run a token exchange while the stored access token is still valid.

**Acceptance Scenarios**:

1. **US2.1 — Detection before release**: **Given** a session on a filesystem-sourced service, established with the client ID read from the mounted file (A) and holding an unexpired access token, **When** the operator publishes a new pair with client ID B and an agent then requests a token, **Then** the broker reads the current client ID, answers `400 invalid_grant` with the service-specific recovery `error_uri`, and does not return the stored access token.
2. **US2.2 — Detection is recorded**: **Given** the session invalidated in US2.1, **When** the user lists their sessions, **Then** that session reports `requires_reauthentication: true`.
3. **US2.3 — Unreadable file fails closed**: **Given** a session on a filesystem-sourced service with an unexpired access token, **When** the client-ID file is missing or unreadable and an agent requests a token, **Then** the broker releases no token and answers with the existing `credential_source_unavailable` server error. The session is not invalidated.
4. **US2.4 — Same-identity rotation continues**: **Given** a session established with file client ID A, **When** the operator publishes a new secret with the same client ID A, **Then** the agent receives the stored token, and later refreshes use the new secret.
5. **US2.5 — No recorded client ID**: **Given** a session on a filesystem-sourced service that has no recorded client ID and holds an unexpired access token, **When** an agent requests a token, **Then** the broker answers as in US2.1, does not return the stored access token, and the session reports `requires_reauthentication: true`.

---

### User Story 3 - User Reconnects in One Step (Priority: P2)

A user whose session was invalidated does not troubleshoot. The next agent request that needs the
service returns the existing service-specific reconnection link. Opening it starts the provider's
sign-in and consent with the new client and returns the user to the sessions page, where the
service is connected again. The sessions page and the consent screen show the service as needing
login until then. The user's other connections and delegations keep working throughout.

**Why this priority**: It turns a security cutoff into a guided recovery. It reuses the recovery
link from `adrs/044-service-specific-session-recovery-url.md` and `adrs/20261106-141214-service-session-recovery-return.md`, so it depends on Stories 1 and 2.

**Independent Test**: Invalidate a session through either change path, follow the `error_uri` from
the failed exchange, complete the provider login, and repeat the agent's request.

**Acceptance Scenarios**:

1. **US3.1 — Reconnect replaces the session**: **Given** an invalidated session, **When** the user opens the recovery `error_uri` and completes provider authorization with the new client ID B, **Then** the broker replaces the session with one established with B, and the agent's next token request succeeds.
2. **US3.2 — Unrelated services and delegations unaffected**: **Given** a user with an invalidated session for one service, a usable session for a second service, and a grant to an agent covering both, **When** the agent requests a token for the second service, **Then** it succeeds, and the grant is unchanged.
3. **US3.3 — Sessions page shows login required**: **Given** an invalidated session, **When** the user opens the sessions page, **Then** that service shows the existing "Login required" state with its Login action, and Login starts provider authorization for that service.
4. **US3.4 — Impersonation consent check**: **Given** a grant that includes a service whose session is invalidated, **When** the agent requests an impersonation token, **Then** the broker answers with the existing `consent_included_session_unusable` (or `consent_mandatory_session_unusable`) denial and the agent consent URL, and the consent screen lists the service as not connected.
5. **US3.5 — Terminate still works**: **Given** an invalidated session, **When** the user terminates it, **Then** the broker deletes it as it deletes any other session.

---

### Edge Cases

- **Refresh in flight during an Admin API change**: A refresh that started with client ID A and
  finishes after the client-ID change commits must not leave a usable session. Its tokens must not
  be released to requests that start after the Admin update response.
- **Authorization in flight**: After FR-001, a provider callback for a flow started with client ID A
  that returns while the service's current client ID differs from A fails before code exchange for
  every service kind (today this holds only for shared-secret services under
  `adrs/041-oauth2-client-secret-file-overrides.md`). If the client ID changed from A to B and back
  to A before the callback returns, the callback sees A and succeeds with the current epoch. A flow
  started with B after the change succeeds normally.
- **Client ID changes back**: After a change from A to B and back to A, sessions invalidated by
  the first change stay invalidated until the user reconnects or terminates them (US1.8). A
  rolled-back rotation therefore requires affected users to log in again.
- **Filesystem file changes back before first use**: When the file changes from A to B and back to A
  before any token request for a session, the broker never observes B for that session, and the
  session stays usable with A. The broker detects file changes at use; it does not watch files.
- **Replicas with divergent mounts**: While one replica's mount shows B and another's still shows A,
  the lagging replica can release a token of an unmarked session established with A, and it can
  invalidate a session newly established with B; that user reconnects once more after the mounts
  agree. Operators shorten the window by publishing the pair with a rolling restart and by keeping
  the session sweep off until every replica shows the new pair.
- **Rollback to the previous release**: The previous release ignores the change history and the
  persisted invalidation. Rollback is supported only when no broker replica serves traffic until
  the migration rollback has folded both into the refresh-rejection state. An image-only rollback
  that keeps the new schema is not supported.
- **Source transitions**: A stored-to-filesystem transition does not read files and invalidates
  nothing at commit. The first use compares sessions with the file's client ID. A session without a
  recorded client ID is invalidated at that first use (FR-005). A
  filesystem-to-stored transition invalidates, at commit, every session whose recorded client ID
  differs from the supplied stored client ID, including sessions with no recorded client ID.
- **ExtProc token cache**: ExtProc can hold a provider token that it received from the broker
  before the change. ExtProc keeps injecting it until its cache entry expires, which
  `cache.max_ttl` bounds (FR-016). Its next exchange with the broker receives the recovery
  `error_uri`. The broker itself releases no old-client token after the change.
- **Sessions page after a file rotation**: Until a token request, refresh, or sweep detects the
  file change, the sessions page reports the session state that the broker has recorded.
- **Sessions page client-side cache**: Returning to the sessions page in the same browser tab
  reflects the server state within the existing two-minute client-side sessions-list cache
  (consistent with refresh rejections).
- **Issuer change and DCR re-registration**: For services with protected-resource discovery, these
  already require zero sessions and return `409`. They are not changed. A manual issuer change on a
  stored service without protected-resource discovery commits and follows the client-ID rules
  (FR-002–FR-004).
- **CIMD client ID derived from the public URL**: A changed public URL already stops broker
  startup through CIMD identity verification. It is not changed.
- **Background refresh and sweep**: Proactive refresh and the operator session sweep skip
  invalidated sessions and send no provider requests for them.

## Concrete Example Journeys *(mandatory)*

All IDs, client IDs, tokens, and times are synthetic. All times are 2026-12-02 UTC.

### Journey 1 — An operator moves Acme CRM to a new OAuth client and Alice reconnects (User Story 1, Scenario US1.1; User Story 3, Scenarios US3.1 and US3.3)

**Cast**: Broker at `https://broker.example.com`. Service *Acme CRM*
(`880e8400-e29b-41d4-a716-446655440010`, stored credentials, shared-secret static client, issuer
`https://login.acme.example`, protected resource `https://api.acme.example`, current ETag `"7"`).
Old client ID `crm-broker-2025`, new client ID `crm-broker-2026`. User Alice
(`alice@example.com`) with session `660e8400-e29b-41d4-a716-446655440001` on Acme CRM,
established at 08:00:00 with `crm-broker-2025`, access token valid until 10:00:00. Alice also has
a usable session on *GitHub Production* (`990e8400-e29b-41d4-a716-446655440020`). Agent *Data
Analysis Assistant* (`550e8400-e29b-41d4-a716-446655440000`) holds Alice's grant for both services.
One other user also has an Acme CRM session with `crm-broker-2025`.

**Step 1 — 09:00:00: the operator replaces the client ID**

```http
PUT /api/services/880e8400-e29b-41d4-a716-446655440010 HTTP/1.1
Host: broker-admin.example.com:14000
Content-Type: application/json

{
  "display_name": "Acme CRM",
  "client_id": "crm-broker-2026",
  "client_secret": "synthetic-new-secret",
  "issuer_uri": "https://login.acme.example",
  "discovery": { "enable_discovery": true },
  "scopes": [ { "scope_value": "crm.read", "description": "Read CRM records" } ]
}

HTTP/1.1 200 OK
ETag: "8"
Content-Type: application/json

{ "id": "880e8400-e29b-41d4-a716-446655440010", "client_id": "crm-broker-2026", ... }
```

The response shape is unchanged. The update and the invalidation of both `crm-broker-2025`
sessions commit together.

**Step 2 — 09:00:05: the agent's gateway requests an Acme CRM token for Alice**

```http
POST /oauth2/token HTTP/1.1
Host: broker.example.com
Content-Type: application/x-www-form-urlencoded

grant_type=urn%3Aietf%3Aparams%3Aoauth%3Agrant-type%3Atoken-exchange
&subject_token=eyJ...&subject_token_type=urn%3Aietf%3Aparams%3Aoauth%3Atoken-type%3Aaccess_token
&client_assertion=eyJ...&client_assertion_type=urn%3Aietf%3Aparams%3Aoauth%3Aclient-assertion-type%3Ajwt-bearer
&resource=https%3A%2F%2Fapi.acme.example

HTTP/1.1 400 Bad Request
Content-Type: application/json
Cache-Control: no-store
Pragma: no-cache

{
  "error": "invalid_grant",
  "error_description": "User session is unavailable. Please re-authenticate.",
  "error_uri": "https://broker.example.com/api/third-party/880e8400-e29b-41d4-a716-446655440010/oauth2/authorize?redirect_uri=https%3A%2F%2Fbroker.example.com%2Fsessions%2F880e8400-e29b-41d4-a716-446655440010",
  "scope": "https://broker.example.com/sessions/880e8400-e29b-41d4-a716-446655440010"
}
```

The stored access token is still valid until 10:00:00, but the broker does not return it. The
exchange diagnostics are `credential_identity_changed`, outcome `reauth_required`, and recovery
`reauthenticate` targeting `provider_session`. An ExtProc gateway forwards the `error_uri`
unchanged in its existing `403 insufficient_scope` challenge and URL-elicitation body.

**Step 3 — 09:00:10: Alice opens her sessions page**

```http
GET /api/third-party/sessions HTTP/1.1
Host: broker.example.com
X-Remote-User: alice@example.com

HTTP/1.1 200 OK
Content-Type: application/json

{
  "data": {
    "sessions": [
      {
        "id": "660e8400-e29b-41d4-a716-446655440001",
        "service_id": "880e8400-e29b-41d4-a716-446655440010",
        "service_display_name": "Acme CRM",
        "token_type": "Bearer",
        "scope": ["crm.read"],
        "initiated_at": "2026-12-02T08:00:00Z",
        "requires_reauthentication": true,
        "is_expired": true,
        "access_token_expired": false,
        "has_refresh_token": true,
        "dependent_agent_count": 1,
        "is_encrypted": true
      },
      { "service_id": "990e8400-e29b-41d4-a716-446655440020", "service_display_name": "GitHub Production", "requires_reauthentication": false, ... }
    ]
  }
}
```

State A — sessions page with the invalidated Acme CRM session:

![State A: Acme CRM requires login, GitHub Production active](wireframes/journey-1-a-login-required.svg)

<details><summary>Wireloom source</summary>

```wireloom
window "Third-Party Sessions":
  header:
    row:
      text "Agentic Identity Broker" bold
      spacer
      text "alice@example.com" muted
  slot "Acme CRM":
    row:
      chip "Login required"
      spacer
      button "Login" primary id="login"
      button "Terminate"
    text "Log in to reconnect" muted
    text "1 agent · Encrypted" size=small
  slot "GitHub Production":
    row:
      chip "Active"
      spacer
      button "Refresh"
      button "Terminate"
    text "1 agent · Encrypted" size=small

annotation "Action: Alice clicks Login" target="login" position=right
```

</details>

Action: Alice clicks **Login** (or opens the `error_uri` from Step 2; both start the same flow).

**Step 4 — 09:00:12: provider authorization with the new client**

```http
GET /api/third-party/880e8400-e29b-41d4-a716-446655440010/oauth2/authorize?redirect_uri=https%3A%2F%2Fbroker.example.com%2Fsessions%2F880e8400-e29b-41d4-a716-446655440010 HTTP/1.1
Host: broker.example.com
X-Remote-User: alice@example.com

HTTP/1.1 302 Found
Location: https://login.acme.example/authorize?client_id=crm-broker-2026&response_type=code&redirect_uri=...&state=...&code_challenge=...&code_challenge_method=S256
```

Alice signs in and consents at Acme. The provider callback establishes a new session recorded with
`crm-broker-2026`, and the broker redirects Alice to `/sessions/880e8400-e29b-41d4-a716-446655440010`.

State B — sessions page after reconnection:

![State B: Acme CRM active again](wireframes/journey-1-b-reconnected.svg)

<details><summary>Wireloom source</summary>

```wireloom
window "Third-Party Sessions":
  header:
    row:
      text "Agentic Identity Broker" bold
      spacer
      text "alice@example.com" muted
  slot "Acme CRM":
    row:
      chip "Active"
      spacer
      button "Refresh"
      button "Terminate"
    text "1 agent · Encrypted" size=small
  slot "GitHub Production":
    row:
      chip "Active"
      spacer
      button "Refresh"
      button "Terminate"
    text "1 agent · Encrypted" size=small
```

</details>

**Step 5 — 09:01:00: the agent retries Step 2**

The same request returns `200 OK` with the access token from the new session. The GitHub
Production exchange succeeded throughout, and Alice's grant to the agent never changed.

**Observable result**: No Acme CRM token obtained with `crm-broker-2025` was released to a request
that started after the 09:00:00 update response. Alice reconnected with one Login click and one
provider sign-in.

### Journey 2 — A mounted client-ID file rotates (User Story 2, Scenarios US2.1 and US2.2)

**Cast**: Service *Zalando Platform* (`880e8400-e29b-41d4-a716-446655440030`, canonical ID
`zalando-platform`, `credential_source: filesystem`). Bob (`bob@example.com`) has session
`660e8400-e29b-41d4-a716-446655440002`, established at 08:30:00 with file client ID
`zp-broker-blue`, access token valid until 10:30:00.

**Step 1 — Broker configuration (initial state; excerpt)**

```yaml
third_party_oauth2:
  credential_files:
    zalando-platform:                                         # exact canonical ID of the service
      client_id_file: /meta/credentials/employee-client-id    # read anew before each token release
      client_secret_file: /meta/credentials/employee-client-secret
```

**Step 2 — 09:15:00: the secret manager publishes a new pair**

`/meta/credentials/employee-client-id` now contains `zp-broker-green`, with its matching secret.
No Admin API call occurs. The broker does not watch the files.

**Step 3 — 09:20:00: an agent requests a Zalando Platform token for Bob**

The broker reads the current client ID file (no secret read), finds `zp-broker-green`, and
compares it with `zp-broker-blue`, which established Bob's session. It records the session as
invalidated, and returns the same `400 invalid_grant` body as Journey 1 Step 2 with
`error_uri`
`https://broker.example.com/api/third-party/880e8400-e29b-41d4-a716-446655440030/oauth2/authorize?redirect_uri=https%3A%2F%2Fbroker.example.com%2Fsessions%2Fzalando-platform`
and `scope` `https://broker.example.com/sessions/zalando-platform`.

**Observable result**: Bob's still-valid `zp-broker-blue` access token was not released.
`GET /api/third-party/sessions` reports `requires_reauthentication: true` for the session from
09:20:00. Reconnection follows Journey 1 Steps 3–5.

## Requirements *(mandatory)*

### Functional Requirements

**Recording the establishing client ID**

- **FR-001**: Every newly established session MUST record the full client ID that the broker used for its successful code exchange (for a filesystem-sourced service, the value read from the client-ID file for that exchange). The authorization state token MUST bind the initiating client ID: for the kinds whose state token carried the full client ID before this feature, it keeps carrying only that full client ID, so their state tokens do not grow and a callback served by a previous release still finds the identity; for the other kinds, it carries a fixed-size digest (SHA-256), so long client IDs (such as stateless DCR public clients) stay within the state token size cap. This applies to every service kind (shared-secret, static public, CIMD, and Google-flavor) across every supported credential source (`stored` for all kinds; `filesystem` where supported by the service validation rules). Refresh MUST NOT change the recorded client ID. Only a new authorization callback can replace it. During a rolling upgrade, a callback whose state token was minted by a previous release without a sealed client-ID digest or legacy sealed client ID creates a legacy session without an Established Client ID, which the next client-ID change invalidates (FR-002, FR-005). (US1.3, US3.1)

**Invalidation through the Admin API**

- **FR-002**: When an Admin API update changes a service's effective client ID, the broker MUST invalidate every session of that service whose recorded client ID differs from the new client ID. This includes sessions without a recorded client ID. The update and the invalidation MUST commit together, so that every token request that starts after the update response observes the invalidation. (US1.1–US1.4)
- **FR-003**: An effective client-ID change includes a new operator `client_id`, a switch between `static` and `cimd` client registration that changes the stored client ID, and a filesystem-to-stored transition whose supplied `client_id` differs from a session's recorded client ID. A stored-to-filesystem transition MUST NOT read files and MUST NOT invalidate sessions at commit. (US1.3, Edge Cases)
- **FR-004**: An update that leaves the effective client ID unchanged MUST NOT invalidate sessions. This includes secret rotation, a repeated client ID, and changes to icon, scopes, metadata, or protected resources. A rejected update (validation failure, `409`, or `412`) MUST NOT invalidate sessions. (US1.5, US1.6)

**Invalidation through credential files**

- **FR-005**: Before the broker releases a stored access token or refreshes a session of a filesystem-sourced service (using the service credential source resolved at the start of the request), it MUST read the current client ID under the existing credential-file rules. When the read succeeds, the broker MUST compare the file value with the session's recorded client ID; on a difference, or when the session has no recorded client ID, the broker MUST invalidate the session. A read failure follows FR-006. Each broker replica acts on the file value that its own mount shows. The broker MUST persist the invalidation only when the service credential source and version and the session's callback generation that the comparison used are still current under the session lock; otherwise it MUST write nothing. (US2.1, US2.2, US2.5; Edge Cases)
- **FR-006**: If the client ID cannot be read, the broker MUST release no token, MUST return the existing `credential_source_unavailable` infrastructure failure without a recovery URI, and MUST NOT invalidate the session. (US2.3)
- **FR-007**: A matching client ID MUST let the operation continue, including after a secret-only rotation. (US2.4)

**Effect of invalidation**

- **FR-008**: An invalidated session MUST NOT release a stored access token, MUST NOT be refreshed by on-demand, forced manual, background, or sweep refresh, and MUST NOT count as usable for any consent or impersonation check. No provider request may use its stored refresh token. (US1.1, US1.2, US3.4, Edge Cases)
- **FR-009**: A third-party token exchange for an invalidated session MUST return `400 invalid_grant` with the service-specific recovery `error_uri` and `scope` from `adrs/044-service-specific-session-recovery-url.md` and `adrs/20261106-141214-service-session-recovery-return.md`. Its diagnostics MUST use `credential_identity_changed`, outcome `reauth_required`, and recovery `reauthenticate` targeting `provider_session`. (US1.1, US2.1)
- **FR-010**: Invalidation MUST persist. An invalidated session MUST stay invalidated across broker restarts and replicas until the user reconnects or terminates it. It MUST stay invalidated when a later refresh that started before the invalidation completes, and when the service's client ID later returns to the session's recorded client ID. (US1.8, US2.2, Edge Cases)
- **FR-011**: The session list and detail MUST report an invalidated session with `requires_reauthentication: true` and `is_expired: true`. The sessions page MUST show the existing "Login required" state and Login action (reflecting server state within the existing two-minute client-side sessions-list cache). (US2.2, US3.3)
- **FR-012**: The consent screen MUST treat a service whose session is invalidated as not connected, so the user can connect it from there. (US3.4)
- **FR-013**: A successful authorization callback with the service's current client ID MUST replace the invalidated session with a usable one. Terminating an invalidated session MUST behave as for any other session. (US3.1, US3.5)
- **FR-014**: Invalidation MUST NOT change sessions of other services, other sessions of the same service that match the current client ID, user grants, permission sets, or agents. (US1.7, US3.2)

**Audit**

- **FR-015**: Audit logging follows `coding-standards/LOGGING.md` and the existing service-update and credential-source records. The feature defines no dedicated audit record and no invalidated-session count.

**ExtProc cache**

- **FR-016**: ExtProc behavior MUST NOT change. A provider token that ExtProc cached before an invalidation MAY be injected until its cache entry expires, which `cache.max_ttl` bounds. The ExtProc token cache reference documentation MUST state this window for client-ID changes. (Edge Cases)

### Domain Model

**Domain Entity Diagram**:

```mermaid
erDiagram
    ThirdpartyOAuth2Service {
        uuid id PK
        string client_id "stored, file-sourced, or CIMD-derived"
        string credential_source "stored or filesystem"
    }
    UserSession {
        uuid id PK
        string principal
        uuid service_id FK
        string upstream_client_id "client ID that established the session"
        timestamp invalidated_at "set once the establishing client ID is superseded"
        timestamp refresh_rejected_at
    }
    ThirdpartyOAuth2Service ||--o{ UserSession : "has"
```

The column names are illustrative. The plan selects the persistence design.

**Session usability lifecycle**:

```mermaid
stateDiagram-v2
    [*] --> Usable: authorization callback records client ID
    Usable --> Usable: refresh with matching client ID
    Usable --> RequiresReauthentication: provider refresh rejection or expiry without refresh token
    Usable --> ClientIDInvalidated: Admin API client ID change or file client ID differs at use
    RequiresReauthentication --> ClientIDInvalidated: client ID change
    RequiresReauthentication --> Usable: new authorization callback
    ClientIDInvalidated --> Usable: new authorization callback with current client ID
    Usable --> [*]: user terminates
    RequiresReauthentication --> [*]: user terminates
    ClientIDInvalidated --> [*]: user terminates
```

`RequiresReauthentication` here groups the existing refresh-rejected and access-expired states,
which `data-model.md` §3 shows separately. The API reports both `RequiresReauthentication` and
`ClientIDInvalidated` as `requires_reauthentication: true`.

**Entities**:

- **UserSession** (existing): Gains a durable invalidation state. Its recorded client ID becomes mandatory for new sessions of every service kind.
- **ThirdpartyOAuth2Service** (existing): Its effective client ID is the stored `client_id`, the current file value, or the broker-derived CIMD client ID.

**Value Objects**:

- **Established Client ID**: The client ID that obtained a session's tokens. It is non-secret and immutable for the life of the session.

New glossary terms for `ARCHITECTURE.md`: **Established Client ID** and **Client-ID Invalidation** (the persistence design in `data-model.md` §4 also adds **Client Identity Epoch**).

### Configuration Requirements

This feature adds no configuration parameters. It uses `third_party_oauth2.credential_files`
unchanged. Invalidation is always on and cannot be disabled (Constitution I).

### API Requirements

- **API-001**: The End-User API response shapes do not change, and `api/enduser/openapi.yaml` bumps its major version (`2.5.0 → 3.0.0`, Constitution Principle X) because two released behaviors change on existing routes: an unexpired, unrejected session after an Admin client-ID change now returns `400 invalid_grant` instead of releasing its token, and `POST /api/third-party/{serviceId}/session/refresh` on a filesystem client-ID mismatch returns `409 refresh_unavailable` instead of `500 internal_error`. The `UserSessionSummary.requires_reauthentication` description MUST name recorded client-ID invalidation as a cause (noting that a credential-file change is recorded at next use), and the `POST /api/third-party/{serviceId}/session/refresh` `409 refresh_unavailable` description MUST state that it also applies to client-ID-invalidated sessions even when a refresh token is stored.
- **API-002**: The Admin API request and response shapes do not change. In `api/admin/openapi.yaml`, the `PUT /api/services/{service-id}` description MUST state which updates invalidate sessions, and the `POST /api/sessions/sweep` Selection, Processing, and Dry run descriptions and its `skipped` and `failed` field descriptions MUST state how client-ID invalidation changes candidate selection and counts, including that first detection of a changed client-ID file on a due filesystem session persists client-ID invalidation and counts as `failed`.
- **API-003**: The token-exchange and impersonation error responses and their `error_uri` targets do not change.

### Database Requirements

- **DB-001**: Durable invalidation state (FR-010) needs new atomic migrations in `migrations/` with UP and DOWN, implemented in the PostgreSQL storage adapter and tested in PostgreSQL integration tests (Constitution IX; `adrs/20261204-150000-postgres-only-storage.md`).
- **DB-002**: The migration MUST NOT infer a client ID for existing sessions.

### Security Requirements

- **SR-001**: Invalidation is on by default and has no switch to disable it.
- **SR-002**: The broker MUST fail closed. If it cannot determine the current client ID or the session's state, it MUST release no token.
- **SR-003**: Invalidation, detection, and recovery MUST NOT expose secrets, tokens, file paths, or file contents in responses, logs, spans, or metrics. In token-request paths and signals added by this feature, Established Client IDs, Client Identity Epochs, change history, and `client_id_invalidated_at` MUST NOT appear in any API response, log, span, or metric (existing Admin `oauth2 service updated` logs remain unchanged).
- **SR-004**: The broker MUST check invalidation before it decrypts a stored token for release.

### Frontend/Design System Requirements

No new component is needed. The sessions page reuses the existing "Login required" badge, hint,
and Login action in `web/src/components/sessions/SessionCard.tsx`.

### Key Entities

- **UserSession**: A user's connection to one third-party service. It gains a durable invalidation state and always records its established client ID.
- **ThirdpartyOAuth2Service**: Supplies the current effective client ID that sessions are compared with.

## Success Criteria *(mandatory)*

### Measurable Outcomes

- **SC-001**: After an Admin API client-ID change, the broker returns 0 tokens obtained with the previous client ID for token requests that start after the update response. The acceptance suite verifies this for every service kind.
- **SC-002**: After a mounted client-ID change, each broker replica returns 0 tokens obtained with the previous client ID, starting with the first token request that the replica serves after its mount shows the new pair. The fleet-wide guarantee starts when every replica's mount shows the new pair (FR-005, Edge Cases).
- **SC-003**: An affected user regains access with one link or Login click and one provider sign-in, with no other steps. The agent's next request succeeds.
- **SC-004**: 100% of sessions on unaffected services, and 100% of user grants, keep working without change.
- **SC-005**: Invalidated sessions cause 0 provider refresh requests.

## Assumptions

- The issue's "consent screen" for a third-party token request is the provider's sign-in and
  consent, reached through the existing recovery link from
  `adrs/044-service-specific-session-recovery-url.md` and `adrs/20261106-141214-service-session-recovery-return.md`. For impersonation, it is the broker's
  agent consent screen. No new link type is introduced.
- Provider tokens that ExtProc cached before a change run out within the existing cache lifetime
  (FR-016). This matches the consequence that
  `adrs/046-observed-refresh-token-rejection.md` accepts for a provider refresh rejection.

- Provider tokens that the broker already released are not revoked at the provider. Recovery
  means a new connection, not provider-side revocation.
- File changes are detected at use, not by watching files. One extra read of the small client-ID
  file before each token release from a filesystem-sourced service is acceptable.
- The session list reports the recorded state. It does not read credential files.
- Sessions of a never-transitioned stored service without a recorded client ID stay usable for token
  release until the service's client ID changes. This keeps the existing legacy behavior. On a
  previously transitioned stored service, migration `063` invalidates these sessions at deployment,
  because their tokens may come from the previous file client ID.
- Reusing `credential_identity_changed` keeps clients and dashboards stable. No new error code is
  added.
- **Dependency — ADR**: This feature supersedes the affected parts of
  `adrs/041-oauth2-client-secret-file-overrides.md` (client-ID recording for all service kinds,
  checks before release as well as at refresh, and invalidating legacy sessions without a recorded
  client ID on change) and `adrs/046-observed-refresh-token-rejection.md` (extending
  `RequiresReauthentication` and `CanRefresh` with client-ID invalidation; DOWN deletes invalidated
  sessions so the previous binary fails closed without reusing `refresh_token_expires_at`), and
  `adrs/044-client-registration-independent-of-authentication.md` (decision 7: established-identity
  checks for every service kind, so a client-ID switch invalidates sessions of the previous client
  ID). These need a new ADR, accepted in the same PR (Constitution II), without amending the decisions
  of `041-oauth2-client-secret-file-overrides`, `044-client-registration-independent-of-authentication`
  or `046-observed-refresh-token-rejection` in place.
- **Dependency — existing behavior**: The recovery link and service-page return from
  `adrs/044-service-specific-session-recovery-url.md` and
  `adrs/20261106-141214-service-session-recovery-return.md`, the reauthentication state from
  `adrs/046-observed-refresh-token-rejection.md`, and the credential-file reader from
  `adrs/041-oauth2-client-secret-file-overrides.md`.

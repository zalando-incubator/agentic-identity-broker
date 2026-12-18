# Contract: Port and Domain-Service Changes

**Feature**: [../spec.md](../spec.md) | **Research**: [../research.md](../research.md) §3–§8

Signatures are design targets. Names can change in review. The behavior cannot.

## 1. `ports.ThirdpartyOAuth2ProviderRepository` (`internal/ports/thirdparty_provider.go`)

New method:

```go
// UpdateWithClientIdentityChange applies Update with a required expected version. In the same
// transaction it increments client_identity_epoch and appends one ClientIdentityChange
// {epoch: new epoch, client_id: current, changed_at: changedAt}. It writes no session row and
// takes no session lock. On success it sets entity.ClientIdentityEpoch. Any error leaves the
// service and its history unchanged.
UpdateWithClientIdentityChange(ctx context.Context, entity *model.ThirdpartyOAuth2ProviderEntity,
    expectedVersion int64, current id.ClientID, changedAt time.Time) error
```

- `Update` is unchanged. It never writes the epoch or the history.
- `Get`, `List`, and every other provider read return `ClientIdentityEpoch`.
- Errors are the same as `Update`: NotFound, Conflict (version, issuer, resource, DCR identity),
  Validation, Connection, Timeout.
- PostgreSQL shares one private implementation with `Update` (Principle IX).
- Every test double that implements the port gains the method. The E2E observing repository in
  `tests/e2e/bootstrap/test_server.go` forwards it.

## 2. Session reads (`ports.UserSessionRepository`, `ports.UserSessionRefreshRepository`, `ports.UserSessionExpiryRepository`, `ports.UserSessionHealthRepository`)

No signature change. Contract text added to each interface:

> Every returned session carries `ClientIdentitySuperseded`, computed in the same read from the
> service's client identity and change history (`storage.ClientIdentitySuperseded`). Usability
> filters and counts treat a superseded or persisted-invalidated session as unusable. A session
> read never locks a service or history row.

`WithLockedSession` contract text:

> The adapter persists `ClientIDInvalidatedAt` and `ClientIdentityEpoch`. A callback can set
> `ClientIDInvalidatedAt`. Only a new callback generation can clear it or change the epoch;
> otherwise the adapter keeps the stored values and returns the merged session. The session that the
> callback receives carries a `ClientIdentitySuperseded` value read after the row lock was acquired,
> so it reflects every client-identity change committed while the call waited for the lock. The same
> post-lock read fills `LockedService` (service version, credential source, canonical ID). A callback
> persists a file-detected `ClientIDInvalidatedAt` only when that service state and the callback generation
> match the ones its comparison used.

`Create` and `CreateIfAbsent` contract text:

> A new row and an upsert replacement store the session's `ClientIdentityEpoch` and
> `ClientIDInvalidatedAt`, which is `nil` for every new connection.

## 3. `thirdparty.ThirdpartyOAuth2ProviderService` (`internal/domain/thirdparty/service.go`)

### `Update`

After every existing validation, CIMD derivation, key-readiness check, secret encryption, and the existing `expectedVersion == nil` fallback (`internal/domain/thirdparty/service.go`):

1. `basis` is the persisted entity that the update was built from (`persisted`, or
   `persistedDiscovery` for a discovered update).
2. If `expectedVersion != basis.Version`, return the same storage Conflict that the repository
   version check returns today. The handler maps it to the same status as today.
3. `current, changed := model.EffectiveClientIDChange(basis, entity)`.
4. `changed` → `repo.UpdateWithClientIdentityChange(ctx, entity, *expectedVersion, current, time.Now().UTC())`.
   Otherwise → `repo.Update(ctx, entity, expectedVersion)`.
5. Error handling and audit records are unchanged.

### `GetWithoutSecret`

```go
// GetWithoutSecret reads a service entity without decrypting its stored client secret.
func (s *ThirdpartyOAuth2ProviderService) GetWithoutSecret(
    ctx context.Context, serviceID id.ServiceID) (*model.ThirdpartyOAuth2ProviderEntity, error)
```

- Calls `s.repo.Get(ctx, serviceID)` and enforces the same ID consistency guard as `GetForTokenAcquisition` (`entity == nil || entity.ID != serviceID` → `ErrProviderConfiguration`).
- Never calls `decryptSecret`.
- `OAuth2SessionService.providerService` already holds `*thirdparty.ThirdpartyOAuth2ProviderService`, so no consumer interface or builder wiring changes.

## 4. `oauth2session.OAuth2SessionService`

| Member | Change |
|---|---|
| `initiateOAuth2Flow` | Keep sealing only the full `UpstreamClientID` for the kinds that seal it today, so their state tokens do not grow and a callback served by a previous-release pod during a rollout or image-only rollback still finds the identity. Seal a fixed-size SHA-256 digest (`UpstreamClientIDHash`) of the initiating client ID for the other kinds, so long public/DCR client IDs never exceed the 6,000-byte state cap. |
| `selectCredentials` | Compare the established identity for every kind at code exchange (comparing the full sealed `UpstreamClientID` when the state carries one, including state tokens minted by a previous release, and otherwise the sealed SHA-256 digest against the digest of the callback client ID) and at refresh, and return the selected client ID so the callback records it. Keep the `041-oauth2-client-secret-file-overrides` legacy rule for a missing identity (including an in-flight rolling-upgrade callback whose state token was minted by a previous release without a sealed client-ID digest or legacy `UpstreamClientID`, which creates a legacy session invalidated on the next client-ID change). |
| `HandleCallback` / `createSession` | Record as the Established Client ID (`UpstreamClientID`) the client ID that the successful code exchange used (returned by `selectCredentials`; for a filesystem service, the file value read for that exchange, because a filesystem entity has no `ClientID`) and the `ClientIdentityEpoch` of the entity used for the code exchange. Keep the `041-oauth2-client-secret-file-overrides` legacy exception for callbacks without a sealed identity. A reconnect clears `ClientIDInvalidatedAt` with the new callback generation. |
| `GetValidAccessTokenForService(ctx, principal, service *model.ThirdpartyOAuth2ProviderEntity) (*storage.UserSession, string, error)` | **New**. Applies [session-invalidation.md](session-invalidation.md) §2 before decryption, including the flight-recipient checks: the returned session's ID and callback generation must match the session that the request read, and `ClientIDInvalidated()` must be false; otherwise the result is discarded without decrypting and the current session is re-evaluated. |
| `GetValidAccessToken(ctx, principal, serviceID)` | Reads the session first (returning `session_missing` when the principal has no session even if the service entity cannot be read, preserving existing order), returns `client_id_invalidated` for an already invalidated session before it reads the service, so a failed service read cannot hide a known invalidation (the re-evaluation after a stale file comparison reads the session the same way before its second service read), then reads the service via `providerService.GetWithoutSecret(ctx, serviceID)` (secret acquisition stays in the refresh path via `GetForTokenAcquisition`) and evaluates steps 2–5 of [session-invalidation.md](session-invalidation.md) §2. Kept for `GetSessionWithValidToken` and `ServiceSessionSnapshot`, so an undecryptable stored client secret does not turn valid-token, missing, or invalidated session checks into `unverifiable_transient`, while a filesystem `ReadClientID` failure maps to `UsabilityUnverifiableTransient` in `ServiceSessionSnapshot`. It applies the same flight-recipient checks. Token exchange no longer calls it. |
| `refreshLockedSession` | Returns early at step 2 for an invalidated session: `nil` error for background and sweep triggers, `client_id_invalidated` otherwise. For a `filesystem` service, runs steps 3 and 4 (`ReadClientID` and comparison) before the `CanRefresh` check and before `ReadPair` so a changed client-ID file is detected and persisted even when no refresh token is stored or the secret file is missing. On `identity_mismatch` or `identity_missing` from a `filesystem` refresh, sets `ClientIDInvalidatedAt` inside the locked callback returning `(true, nil)` (so `WithLockedSession` commits the write) only when the comparison used a provider read taken after the session lock or the locked row's callback generation matches the refresh start, keeps the `session.oauth2.credential_source_failed` (`operation=refresh`) log, and returns a `DetailClientIDInvalidated` error (joining `ErrClientIDInvalidated`, `ErrReauthenticationRequired`, and `ErrRefreshNotAvailable`) after commit so forced refresh returns `409 refresh_unavailable` and background/sweep failure counters record `failure_detail="client_id_invalidated"`. Legacy missing-identity refusals on previously transitioned `stored` services stay non-persistent. |
| `checkUnrefreshableSweepCandidate` | Skips an invalidated session. In its locked, still-due branch, before it returns unavailable, runs steps 3 and 4 for a `filesystem` service with the credential source and service state from `LockedService`, without a provider lookup or secret read; a first detection persists `ClientIDInvalidatedAt` and returns `DetailClientIDInvalidated`, so a real sweep counts `failed`. Stored services keep today's behavior. |
| `ForceRefreshSession` | Returns `ErrClientIDInvalidated` joined with `ErrRefreshNotAvailable` (and `ErrReauthenticationRequired`) for an invalidated session (no provider request), so `POST /api/third-party/{serviceId}/session/refresh` returns `409 refresh_unavailable`. |
| `usabilityFromError` | Maps `DetailClientIDInvalidated` to `UsabilityUnusableDefinitive` so `ServiceSessionSnapshot` treats invalidated sessions as definitively unusable in authorization, impersonation, and consent detail. |

New in `internal/domain/oauth2session/errors.go`:

```go
// ErrClientIDInvalidated marks a session whose established client ID was superseded.
var ErrClientIDInvalidated = errors.New("session client ID invalidated")

// DetailClientIDInvalidated means the service's client ID no longer matches the one that
// established the session, so the user must reconnect to the service. The session stays
// unusable even if the client ID changes back.
DetailClientIDInvalidated ErrorDetail = "client_id_invalidated" // kind: session
```

Every `DetailClientIDInvalidated` error joins `ErrClientIDInvalidated`, `ErrReauthenticationRequired`,
and `ErrRefreshNotAvailable` (the last matches the existing `409 refresh_unavailable` mapping in
`internal/adapters/http/oauth2_sessions/handler.go`).

## 5. `storage` (domain)

```go
// ServiceClientIdentity is the part of a service that decides whether a session is superseded.
type ServiceClientIdentity struct {
    CredentialSource model.CredentialSource
    ClientID         id.ClientID
}

func ClientIdentitySuperseded(established *id.ClientID, sessionEpoch int64,
    service ServiceClientIdentity, changes []model.ClientIdentityChange) bool
```

`changes` holds the service's history rows after `sessionEpoch`, so the service epoch is not an
input. The PostgreSQL adapter projects it into SQL ([data-model §3](../data-model.md#3-derived-rule-clientidentitysuperseded)), and domain unit tests use focused port fakes.

A parity test checks the Go function and the SQL expression against one table.

## 6. `tokenexchange`

- `Service.Exchange` calls `GetValidAccessTokenForService(sessionCtx, principal, service)` with the
  resolved entity.
- `sessionDiagnostic` maps `oauth2session.DetailClientIDInvalidated` to `DetailCredentialIdentityChanged`.
  The `credential_identity_changed` doc comment adds the client-ID invalidation as a cause.

## 7. Wiring

No builder change. `UpdateWithClientIdentityChange` belongs to the provider repository that
`internal/app/builder.go` already injects.

# Contract: Port and Domain-Service Changes

**Feature**: [../spec.md](../spec.md) | **Research**: [../research.md](../research.md) §3–§5

Signatures are design targets. Names can change in review. The behavior cannot.

## 1. `ports.ThirdpartyOAuth2ProviderRepository` (`internal/ports/thirdparty_provider.go`)

New method:

```go
// UpdateAndInvalidateSessions applies Update with a required expected version. In the same
// transaction, after the version-checked write and every guard, it sets
// client_id_invalidated_at = invalidatedAt and updated_at = invalidatedAt on each session of the
// service whose client_id_invalidated_at is null and whose upstream_client_id is not current
// (null included). Any error leaves both the service and its sessions unchanged.
UpdateAndInvalidateSessions(ctx context.Context, entity *model.ThirdpartyOAuth2ProviderEntity,
    expectedVersion int64, current id.ClientID, invalidatedAt time.Time) error
```

- `Update` is unchanged and never invalidates.
- Errors are the same as `Update`: NotFound, Conflict (version, issuer, resource, DCR identity),
  Validation, Connection, Timeout.
- PostgreSQL and memory share one private implementation with `Update` (Principle IX).
- Every test double that implements the port gains the method. The E2E observing repository in
  `tests/e2e/bootstrap/test_server.go` forwards it.

## 2. `ports.UserSessionRefreshRepository.WithLockedSession` (contract text only)

Add to the interface comment:

> The adapter persists `ClientIDInvalidatedAt`. A callback can set it. Only a new callback generation
> can clear it; otherwise the adapter keeps the stored non-null value and returns the merged session.

No signature change.

## 3. `UserSessionRepository.Create` and `CreateIfAbsent` (contract text only)

A new row and an upsert replacement store the session's `ClientIDInvalidatedAt`, which is `nil` for
every new connection.

## 4. `thirdparty.ThirdpartyOAuth2ProviderService.Update`

After every existing validation, CIMD derivation, key-readiness check, and secret encryption:

1. `basis` is the persisted entity that the update was built from (`persisted`, or
   `persistedDiscovery` for a discovered update).
2. If `expectedVersion != basis.Version`, return the same storage Conflict that the repository
   version check returns today. The handler maps it to the same status as today.
3. `current, changed := model.EffectiveClientIDChange(basis, entity)`.
4. `changed` → `repo.UpdateAndInvalidateSessions(ctx, entity, *expectedVersion, current, time.Now().UTC())`.
   Otherwise → `repo.Update(ctx, entity, expectedVersion)`.
5. Error handling and audit records are unchanged.

`ServiceAccountService` keeps calling `repo.Update`. It never changes the client ID.

## 5. `oauth2session.OAuth2SessionService`

| Member | Change |
|---|---|
| `initiateOAuth2Flow` | Seal `UpstreamClientID` for every service kind. |
| `selectCredentials` | Compare the established identity for every kind at code exchange and refresh. Keep the ADR 041 legacy rule for a missing identity. |
| `GetValidAccessTokenForService(ctx, principal, service *model.ThirdpartyOAuth2ProviderEntity) (*storage.UserSession, string, error)` | **New**. Applies [session-invalidation.md](session-invalidation.md) §2 before decryption. |
| `GetValidAccessToken(ctx, principal, serviceID)` | Reads the entity through `providerService.GetForTokenAcquisition` and delegates to `GetValidAccessTokenForService`. Kept for `GetSessionWithValidToken`; token exchange no longer calls it. |
| `refreshLockedSession` | Returns early for an invalidated session: `nil` error for background and sweep triggers, `client_id_invalidated` otherwise. Persists an invalidation on `identity_mismatch` or `identity_missing` from refresh. |
| `checkUnrefreshableSweepCandidate` | Skips an invalidated session. |
| `createSession` (reconnect path) | Clears `ClientIDInvalidatedAt` with the new callback generation. |
| `ForceRefreshSession` | Returns `client_id_invalidated` for an invalidated session (no provider request). |

New in `internal/domain/oauth2session/errors.go`:

```go
// ErrClientIDInvalidated marks a session whose established client ID was superseded.
var ErrClientIDInvalidated = errors.New("session client ID invalidated")

// DetailClientIDInvalidated means the service's client ID no longer matches the one that
// established the session, so the user must reconnect to the service. The session stays
// unusable even if the client ID changes back.
DetailClientIDInvalidated ErrorDetail = "client_id_invalidated" // kind: session
```

## 6. `tokenexchange`

- `Service.Exchange` calls `GetValidAccessTokenForService(sessionCtx, principal, service)` with the
  resolved entity.
- `sessionDiagnostic` maps `oauth2session.DetailClientIDInvalidated` to `DetailCredentialIdentityChanged`.
  The `credential_identity_changed` doc comment adds the persisted invalidation as a cause.

## 7. Wiring

No builder change. `UpdateAndInvalidateSessions` is part of the provider repository that
`internal/app/builder.go` already injects. The memory provider repository already receives the
session repository through `WithUserSessionRepository`. If that link is missing,
`UpdateAndInvalidateSessions` fails closed with a Conflict, as the issuer guard does.

# Data Model: Token exchange for agent-subject tokens

**Feature**: `specs/20261218-123735-agent-token-exchange` | **Research**: [research.md](research.md)

No new aggregate and no new UUID-keyed entity. The feature reads Agent Grant, Account Link and Service Account at request time and gives the existing session record an agent-kind form.

## Entities

### Service Account Session (`storage.UserSession`, `principal_kind = agent`)

| Field | Type | Rule |
|---|---|---|
| `ID` | `id.SessionID` | Kept when the session is replaced in place |
| `PrincipalKind` | `id.PrincipalKind` | `agent` |
| `Principal` | `id.Principal` | Canonical text of the owning agent's UUID (existing check and foreign key, cascade with the agent) |
| `ServiceID` | `id.ServiceID` | One session per (agent, service) through the existing unique constraint |
| `ServiceAccountID` *(new)* | `*id.ServiceAccountID` | The account the token came from; set on every agent row, nil on every human row |
| `ServiceAccountVersion` *(new)* | `*int64` | The account's version when the token was obtained; same presence rule |
| `RequestedScopes` *(new)* | `[]string` | The effective scopes the token was obtained for, sorted and unique. A non-nil slice on every agent row, empty for a scope-less service; nil on every human row. The adapter writes an empty array, never `NULL`, for an empty slice, and reads `NULL` as nil |
| `Scope` | `[]string` | The scopes the token carries, as its source reported them |
| `EncryptedAccessToken` | `[]byte` | Encrypted under the service's context, as for a human session |
| `EncryptedRefreshToken` | `[]byte` | Always empty |
| `TokenType` | `string` | From the source; `Bearer` for a stored JWT |
| `AccessTokenExpiresAt` | `*time.Time` | From the source; nil when the stored JWT states no `exp` |
| `EncryptionContext` | `EncryptionContext` | `service_id` only (ADR `008-encryption-context-optimization`) |

`UserSession.Validate` gains the presence rule for the three new fields and refuses a refresh token on an agent row.

**Reusable** for a request (pure method on the session): account ID and version equal the account read for this request, `RequestedScopes` equals the effective scopes as a set, and `AccessTokenExpiresAt` is nil or in the future.

**Lifecycle**:

```text
absent ──exchange passes every check──▶ present
present ──exchange: account, version or scopes differ, or token expired──▶ replaced (same row)
present ──sweep: grant missing or expired, or link absent or changed──▶ removed
present ──agent deleted──▶ removed (cascade)
present ──linked account deleted after unlinking──▶ removed (cascade)
```

A service-account session is a cache. No transition grants access: every exchange runs the agent-subject decision before it looks at the session.

### Agent Grant, Account Link, Service Account (existing)

Read only. Fields used at request time:

| Entity | Fields read | By |
|---|---|---|
| Agent Grant | `ID`, `Version`, `ValidUntil`, `UpdatedAt`, `GrantedPermissionSets` | resolver (check and exchange), sweep |
| Account Link | service UUID → account UUID | resolver, sweep |
| Service Account | `ID`, `ServiceID`, `Kind`, `Scopes` | resolver (credential-free read) |
| Service Account | the above plus `Version`, `CredentialExpiresAt`, `Credential` | exchange only |

## Value objects

| Name | Go type | Definition |
|---|---|---|
| Subject Category | `id.SubjectCategory` | `human` or `agent`; `impersonation.SubjectCategory` becomes an alias |
| Token Source | `oauth2session.TokenSource` | How one account kind obtains a token for given scopes (research R8) |
| Service Account Token | `oauth2session.ServiceAccountToken{AccessToken model.Secret, TokenType, ExpiresAt, Scopes}` | Result of a source |
| Excess Access | `[]string` | Scopes the token carries minus the effective scopes, sorted; empty when none |
| Grant Revision | `storage.GrantRevision` (existing) | `(GrantID, Version)`; carried in agent permits and the gateway binding |

`ResolvedGrant` gains `SubjectCategory` and `Account *model.ServiceAccount`, the credential-free value the ceiling reader returns (nil for a human). `Principal` is empty for an agent. `AuthorizationRef` gains `SubjectCategory`, `GrantVersion` and `ServiceAccountID`.

## Decision rules (order is binding)

Steps 1–4 are today's and are shared by both categories.

1. Validate the subject token and the client assertion.
2. Classify the subject. A detection failure is a server error.
3. Authorize the caller, resolve the resource to a service, load the agent, compare the optional agent anchor.
4. Not an agent subject: today's human path, unchanged. Stop here.
5. Read the agent grant. Absent → `grant_missing`. `ValidUntil` passed → `grant_expired`.
6. Resolve the granted sets and capability definitions. `AgentGrantStale` → `grant_stale`.
7. Coverage with `servicescope.Cover` for the requested service → existing coverage details, or the effective scopes. An undeclared or missing permission set found here → `grant_stale`.
8. Load the agent's links. No link for the service → `account_link_missing`.
9. Read the linked account without credential columns. Kind without grammar → `account_kind_unsupported`. Effective scopes not within the ceiling → `account_ceiling_exceeded`.
10. **Delegation check stops**: permit.
11. **Exchange only**: read the full account; repeat step 9 on it; status not `ready` → `account_not_ready`.
12. Reuse the service-account session when reusable; otherwise obtain a token from the source of the account's kind under the lock and replace the session. Requests are coalesced only when they agree on the account, its version and the effective scopes.
13. Compute Excess Access; answer.

Any read failure in steps 5–12 is a server error (SR-001).

## Ports

All in `internal/ports/storage.go`, marked `//repolint:drivenport`, implemented in `internal/adapters/storage/postgres/`.

### New

```go
// ServiceAccountSessionRepository serves agent-kind sessions only.
type ServiceAccountSessionRepository interface {
    FindByAgentAndService(ctx context.Context, agentID id.AgentID, serviceID id.ServiceID) (*storage.UserSession, error)
    // WithLockedServiceAccountSession serializes replacement per (agent, service). replace receives the
    // current session or nil and returns the session to store, or nil to keep the current one.
    WithLockedServiceAccountSession(ctx context.Context, agentID id.AgentID, serviceID id.ServiceID,
        replace func(context.Context, *storage.UserSession) (*storage.UserSession, error)) (*storage.UserSession, error)
}

// ServiceAccountSessionSweepRepository lists and removes agent-kind sessions for the session sweep.
type ServiceAccountSessionSweepRepository interface {
    ListServiceAccountSessions(ctx context.Context, after id.SessionID, limit int) ([]*storage.UserSession, error)
    // DeleteUnchanged removes the session only if it still has the given updated_at.
    DeleteUnchanged(ctx context.Context, sessionID id.SessionID, updatedAt time.Time) (bool, error)
}
```

`ListServiceAccountSessions` returns metadata only: no token column is selected.

### Reused without change

| Port | Method | Consumer |
|---|---|---|
| `AgentGrantRepository` | `Get` | resolver through `AgentGrantReader`; sweep |
| `AgentServiceAccountLinkLoader` | `LoadServiceAccountLinks` | resolver; sweep |
| `ServiceAccountCeilingReader` | `GetCeilings` | resolver |
| `ServiceAccountRepository` | `Get` | `ServiceAccountSessionService` through a one-method consumer interface |
| `EncryptionPort` | `Encrypt`, `Decrypt` | `StoredJWTSource`, `ServiceAccountSessionService` |

Every existing human grant and session port keeps its signature and its `principal_kind = 'human'` filter.

## Domain services

| Type | Package | Responsibility | Dependencies (closed list, research R16) |
|---|---|---|---|
| `GrantResolver` (changed) | `tokenexchange` | Steps 1–9 | existing ones plus `AgentGrantReader`, `AgentServiceAccountLinkLoader`, `ServiceAccountCeilingReader`, clock |
| `AccessEvaluationService` (changed) | `tokenexchange` | Step 10, permit projection with category and grant version, agent-subject denial classification | unchanged |
| `TokenExchangeService` (changed) | `tokenexchange` | Routes an agent-subject decision to the service-account token provider; builds the response | plus `ServiceAccountTokenProvider` (consumer interface) |
| `ServiceAccountSessionService` (new) | `oauth2session` | Steps 11–13 | `ServiceAccountSessionRepository`, account reader, `EncryptionPort`, `map[ServiceAccountKind]TokenSource`, clock, logger |
| `StoredJWTSource` (new) | `oauth2session` | Token Source for `jwt_bearer` | `EncryptionPort` |
| `SessionSweepService` (changed) | `oauth2session` | service-account pass | plus `ServiceAccountSessionSweepRepository`, `AgentGrantRepository` (`Get`), `AgentServiceAccountLinkLoader` |

Wiring is in `internal/app/builder.go` only (Principle XII). Handlers gain no dependency.

## Wire projections

Formal shapes are in [contracts/enduser-api.md](contracts/enduser-api.md), [contracts/admin-api.md](contracts/admin-api.md) and [contracts/gateway.md](contracts/gateway.md).

| Projection | Agent subject | Human subject |
|---|---|---|
| Permit `subject` | absent | `id` is the principal, as today |
| Permit `subject_category` | `agent` | `human` |
| Permit `grant.version` | grant version | absent |
| Exchange `principal` | absent | as today |
| Exchange `agent_id` | agent UUID | as today |
| Exchange `subject_category` | `agent` | `human` |
| Denial `reason_user` | absent | consent URL, as today |
| Gateway binding | category, agent, scopes, grant ID, grant version | principal, agent, scopes, `updated_at`, as today |

## Glossary changes (`ARCHITECTURE.md`, root `AGENTS.md`)

- **Add**: Service Account Session, Token Source, Excess Access.
- **Revise**: Agent-Subject Token (third-party exchange enters the agent-subject path; approvals still reject), Subject Category (impersonation still classifies by a verified `sub` equal to the target UUID; at token exchange and in the delegation check the category is the outcome of `agent_subject_expression` detection, and the wire member `subject_category` in permits, exchange responses, policy input and audit records states that outcome), Agent Grant (read at request time), UserSession (agent production writer exists; new fields), Grant Context (agent permits; `grant.version`), ExchangeResultBinding (agent binding to the Grant Revision), Self-Agent Issuance (its tokens can now be exchanged), Service Account (runtime agent-subject access for `jwt_bearer`), Grant Decision (an agent-subject denial has no consent URL), Grant Revision (agent permits and the gateway binding carry it; the "#473 must" wording goes), Resolved Grant (has a human form and an agent form; the agent form carries the linked account and no principal), PermitResolver (an agent permit has no `subject`, so no principal reaches the policy input; the agent is `agent.id`).

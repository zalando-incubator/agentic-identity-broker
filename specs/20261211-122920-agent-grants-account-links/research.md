# Research: Agent Grants and Service-Account Links

**Feature**: `specs/20261211-122920-agent-grants-account-links` | **Date**: 2026-12-11 | **Spec**: [spec.md](spec.md)

Each section records a decision, its rationale, and the alternatives considered. The spec has no open NEEDS CLARIFICATION marker. Its one clarification (FR-006, empty selections) was accepted on 2026-12-11. The decisions below follow from the spec and from these sources.

## Sources read

- `.specify/memory/constitution.md`, `AGENTS.md`, `internal/AGENTS.md`, `ARCHITECTURE.md` (glossary, session refresh concurrency, ServiceAccountService).
- ADRs: `20261125-154231-service-accounts-stored-jwt` (decisions 7 and 8), `20261127-190555-capability-model` (§§ 3–5), `045-agent-subject-impersonation`, `048-authzen-delegation-pip`, `20261118-125900-domain-events-as-typed-log-records`, `047-unique-agent-external-id-reconcile`, `013-strongly-typed-entity-ids`, `004-storage-layer-architecture`, `039-concurrent-session-expiry-index`.
- Domain: `internal/domain/storage/{user_grant,user_session,agent}.go`, `internal/domain/capability/rules.go`, `internal/domain/consent/{service,events}.go`, `internal/domain/agents/{service,reconcile}.go`, `internal/domain/thirdparty/service_account_service.go`, `internal/domain/model/service_account.go`, `internal/domain/oauth2session/{service,background_refresh}.go`.
- Ports and adapters: `internal/ports/storage.go` (`UserGrantRepository`, `UserSessionRepository`, `UserSessionRefreshRepository`, `ServiceAccountRepository`, `CapabilityModelWriteLock`), `internal/adapters/storage/postgres/{user_grants,user_session,thirdparty_provider,permission_set_repository,capability_model_lock}.go`.
- Migrations `003`, `004`, `023`, `036`, `050`, `053`, `057`, and `api/admin/openapi.yaml` 4.0.0 (agents, service accounts, `ServiceAccountETag`, `ServiceAccountIfMatch`, `ServiceAccountPreconditionFailed`).

## R1. Principal kind on grants and sessions (FR-016, DB-002)

**Decision**: Add `principal_kind VARCHAR(16) NOT NULL` with `CHECK (principal_kind IN ('human','agent'))` to `user_grants` and `user_sessions`. The migration adds it with `DEFAULT 'human'`, which classifies every existing row, and then drops the default. The unique constraints become `(principal_kind, principal, agent_id)` and `(principal_kind, principal, service_id)`, and the principal indexes gain the kind as their first column. A second check, `principal_kind <> 'agent' OR principal = agent_id::text`, makes an agent-kind grant always a self-grant.

In Go, a value type `id.PrincipalKind` (`human`, `agent`) lives next to `id.Principal`. `storage.UserGrant` and `storage.UserSession` gain `PrincipalKind`, and their `Validate` rejects an empty or unknown kind. An agent-kind grant whose principal is not its agent UUID's text is also rejected.

**Rationale**: Without a default, every writer must state the kind. Inference from the principal text is impossible by construction (FR-016). The self-grant check rules out an agent-kind row that impersonates another agent.

**Alternatives considered**: A boolean `is_agent` column was rejected: #474–#477 may add owners, and a named kind reads better in SQL. Keeping the default `'human'` was rejected because a forgotten writer would silently create human state. Mapping kinds into the principal string (`agent:<uuid>`) was rejected: it changes every existing human principal or still lets a human principal collide with the prefix.

## R2. Which code paths select which kind (FR-016, SR-001, SR-002)

**Decision**: Every existing method of `UserGrantRepository`, `UserSessionRepository`, `UserSessionRefreshRepository`, `UserSessionExpiryRepository` and `UserSessionHealthRepository` is documented and implemented as **human-kind only**. Its SQL adds `principal_kind = 'human'` to each `WHERE` and `ON CONFLICT` target, and its inserts write `'human'`. An adapter that receives an entity with another kind returns `ErrorKindValidation`. Exceptions, which count every kind because they protect deletion:

| Query | Kind filter | Why |
|---|---|---|
| `UserSessionRepository.CountByService` (service deletion, issuer and audience changes) | none | Protects every session |
| `thirdparty_provider.go` active-grant reference check (service deletion) | none | Protects every grant |
| `UserGrantRepository.CountGrantsReferencingPermissionSet`, `CountActiveGrantsReferencingCapability`, permission-set deletion count | none | An agent grant must also block deletion of what it references |

Agent-kind grants are reachable only through the new `ports.AgentGrantRepository` (R6). This feature adds no agent-kind session operation (FR-017). #473 adds one.

Refresh coalescing keys (`backgroundKey`, the `refreshGroup` key in `oauth2session.Service`) include the kind. Today the kind is always human, so the key changes in shape only. The expiry sweep, background refresh and the `oauth2session.sessions` gauge read human-kind sessions only. An agent-kind session row (from test fixtures, or from #473 later) is therefore never refreshed through a human path and never counted in a human metric.

**Rationale**: A kind parameter on dozens of human call sites would change every caller for no second user. Human-only method contracts keep the selection explicit in SQL, where reviewers and integration tests can see it. Counting every kind in deletion checks fails closed.

**Alternatives considered**: A `PrincipalRef{Kind, Principal}` parameter on every method was rejected for this step (see the ADR draft, Alternatives). Filtering by kind in Go after loading rows was rejected because a missed filter would leak rows, and uniqueness would still collide in the database.

## R3. Same-text collisions in human side effects (FR-016, Story 4)

**Decision**: Deleting a self-grant calls none of the human revocation side effects. Human revocation (`consent.Service.revokeRefreshSessions`, `RefreshTokenSessionRepository.RevokeByPrincipalAndAgent`) is keyed by `(principal, agent_id)` without a kind. For a self-grant, those values are `(agent UUID, agent UUID)`, so the call would revoke the refresh tokens of a human whose principal text is that UUID. The self-grant delete does not emit `consent.grant.revoked`, the owner-visible ledger event, for the same reason. Refresh-token sessions, authorization codes and tool approvals stay human-only and need no kind column: only human consent creates them.

**Rationale**: Scenario 4.1 requires that a self-grant delete leaves the same-text human's state unchanged. A test asserts this on refresh-token sessions.

## R4. Agent Grant as a consent-context entity (FR-001–FR-008, FR-017)

**Decision**: Add `consent.AgentGrantService` in `internal/domain/consent/agent_grant.go`. It owns the self-grant lifecycle (`Get`, `Replace`, `Delete`) and depends only on ports and resolvers:

- `ports.AgentGrantRepository` (R6);
- `ports.AgentRepository`, read under the lock for the agent's declarations and links;
- the storage-backed permission-set lookup that `consent.Service.WithWriteLock` already receives;
- `capability.Resolver`;
- a narrow `consent.ServiceAccountReader` (`Get(serviceID, accountID)`), which `ports.ServiceAccountRepository` satisfies;
- `ports.CapabilityModelWriteLock`, the clock and the logger.

It is a separate service in the existing `consent` package, not a new `domain/X/`, because the spec places Agent Grant in the consent context and it stores the same record. The builder wires it (Principle XII).

**Rationale**: The service enforces the invariants. The handler only decodes, resolves references and maps errors (Principle VI). Keeping it apart from `consent.Service` avoids adding admin-only paths to the end-user consent service.

## R5. Selection rule ownership (FR-003–FR-006)

**Decision**: Add a pure rule `capability.AgentGrantSelection(agent, sets, defs, requested) ([]storage.GrantedPermissionSetEntry, error)` to `internal/domain/capability/rules.go`, the owner of capability rules under ADR `20261127-190555-capability-model` §5. Steps:

1. Reject a requested set that the agent does not declare, or a duplicate set entry.
2. For each requested capability, reject a duplicate or one outside `Effective(set, agentEntry)`.
3. Add every set whose agent entry is mandatory.
4. In each granted set, add every effective capability whose effective requirement is mandatory.
5. Reject a granted set with no capability, naming the set (FR-006).
6. Order sets by the agent's declaration order, and capability IDs by the set's capability order.

A typed `capability.SelectionError` carries the offending permission-set or capability UUID for the message.

Two more pure functions serve the write-time checks:

- `capability.MandatoryServices(entries, effectiveBySet, defs)`: the services that a granted capability needs when its effective requirement is mandatory.
- `capability.ScopesByService(entries, defs)`: the per-service union of the granted capabilities' scopes. A capability granted through several sets counts once.

**Rationale**: One deterministic order makes a read-to-write round trip a no-op (FR-005, FR-007, Scenario 1.2). The rules are pure, so they get table-driven tests over every edge case in the spec.

## R6. Persistence of the self-grant (FR-002, FR-005, FR-007, DB-001)

**Decision**: Add `ports.AgentGrantRepository` with three methods. Every method selects `principal_kind = 'agent' AND principal = agent_id::text`.

- `Get(ctx, agentID) (*storage.UserGrant, error)` returns `not_found` when the agent has no self-grant. It includes expired grants (FR-008).
- `Save(ctx, grant, expectedVersion *int64) (created bool, err error)`:
  - With no row, it inserts with version 1. An `expectedVersion` with no row is a conflict wrapping `ErrAgentGrantVersionMismatch`.
  - With a row, it updates the selections, `valid_until` and `updated_at` and sets `version = version + 1`. An `expectedVersion` that differs from the stored version is the same conflict.
  - A unique violation from a concurrent insert is retried once as an update.
- `Delete(ctx, agentID, expectedVersion *int64) (*storage.UserGrant, error)` returns the deleted row, with the same version rule.

`user_grants.version` (migration `059`) increments on every committed change of any row. The human `Create` upsert also sets `version = version + 1` on conflict, so the column means one thing for both kinds.

**Rationale**: The service-account precedent: a strong ETag from a stored version (ADR `20261125-154231-service-accounts-stored-jwt` decision 7). The repository enforces the version inside the write statement, so a stale `If-Match` cannot win a race.

**Alternatives considered**: An ETag hashed from the representation was rejected: identical selections written twice would get the same ETag, so a lost update between two identical writes could not be detected, and the hash would depend on the encoding. An ETag from `updated_at` was rejected: two writes within the clock resolution would share it.

## R7. Self-grant write algorithm and error order (FR-003–FR-015, API-003)

**Decision**: `AgentGrantService.Replace` does the following:

1. The handler checks body syntax and `If-Match` syntax (`400`), then resolves references (unknown `400`) and the agent (`404`).
2. Under `CapabilityModelWriteLock`:
   1. Read the agent with its links from storage, its declared permission sets from storage, and the definitions of every capability the sets offer (`capability.Resolve`).
   2. Validate `valid_until`, which must be after the current time when present (`400`).
   3. Compute the selection (R5; `400` names the set or capability).
   4. Check mandatory links: every service in `MandatoryServices` must be linked (`400` names the first service in UUID order).
   5. Check ceilings: for each linked service in `ScopesByService`, read the linked account and call `ServiceAccount.CeilingContains(scopes)`. A failure answers `400` and names the service. A linked account that no longer exists cannot occur, because of the `RESTRICT` key.
   6. Load the stored self-grant. If its selection and `valid_until` equal the result, return `Unchanged` with the stored version. A matching `If-Match` is not required for a no-op. A stale one still answers `412`, because the request asserted a version.
   7. Save with `expectedVersion` from `If-Match` (`412` on mismatch).
3. After commit, log the audit record and return `Created` (`201`) or `Replaced`/`Unchanged` (`200`).

Validation precedes the version check, so an invalid request answers `400` even with a stale `If-Match`, as for service accounts. `Delete` checks the version in the statement (`412`), answers `404` without a self-grant, and does not take the lock: a delete cannot violate an invariant.

**Rationale**: It follows the spec's error statuses and the service-account conventions. Ceiling reads happen under the lock but are not serialized with service-account updates (R9).

## R8. Ceiling containment by account kind (FR-013, FR-014)

**Decision**: Add `(*model.ServiceAccount).CeilingContains(required []string) (missing []string)` in `internal/domain/model/service_account.go`. It dispatches on `Kind`: `jwt_bearer` uses literal byte-equal set containment. A kind without a defined grammar returns every required scope as missing, so it fails closed. #476 adds the ordered `permission:level` grammar with its kind. The rule ignores colons in flat scopes.

**Rationale**: The kind owns the grammar (FR-014). Placing the rule on the entity keeps it next to `Narrowing()`, which is also derived from the kind.

## R9. Concurrency and consistency (DB-003, FR-010, FR-011, FR-015)

**Decision**:

- Self-grant writes, like agent writes, run under the capability-model write lock (ADR `20261127-190555-capability-model` §3). Permission-set updates and capability-group updates already take it. Under the lock, declarations, sets, capability definitions and links are stable.
- Service-account ceiling updates do not take the lock. A ceiling change that commits while a grant write is checking leaves the same state as committing it right after the write, and FR-015 permits that state. The check therefore sees a consistent combination at a single point in a serial order.
- Links are rows in `agent_service_account_links` with a composite `RESTRICT` foreign key to `service_accounts(id, service_id)`. A concurrent account delete and link insert cannot both commit. The loser gets a foreign-key violation:
  - On link insert, the agent repository maps it to `ErrorKindValidation` (`400`: the account is not an account of that service).
  - On account delete, the service-account repository maps it to `ErrorKindConflict` wrapping `ports.ErrServiceAccountLinked`, which the domain service maps to `ErrServiceAccountBound` (`409`).
- The domain check in `ServiceAccountService.Delete` stays, for the precise message, and now uses the link repository (`IsBound`).

**Alternatives considered**: Taking the lock on service-account updates was rejected (ADR draft, Alternatives). A serializable transaction across agent, grant and account reads was rejected: the lock already gives the guarantee, and serialization retries would add a second mechanism.

## R10. Account links on the agent (FR-009–FR-011, API-002)

**Decision**:

- **Entity**: `storage.Agent` gains `ServiceAccountLinks map[id.ServiceID]id.ServiceAccountID` (`db:"-"`), stored in `agent_service_account_links` in the agent repository's existing transaction, the same way `ClientURIs` and `ObjectMetadata` use child rows. Every agent read loads the map. `List` and `GetByIDs` load it with one batched query. `Copy` and the reconcile comparison include it, so an identical replay is still `ReconcileUnchanged`.
- **Validation**: `agents.Service` reads each linked account through `ServiceAccountRepository.Get(serviceID, accountID)` before writing. A missing account, or an account of another service, answers `400 validation failed` and names the service. The check runs on create, update and reconciliation, under the existing agent write lock.
- **Wire format**: the request member is a JSON object. Keys must be service UUIDs, values account UUIDs, and canonical IDs are not accepted. An omitted or `null` member clears the links, like the other optional members of a full-replacement agent `PUT` (FR-009). `{}` also clears them. Responses always carry the member, `{}` when empty, and `Prefer: reference-id=canonical` does not change it: the map is keyed by stable UUIDs (FR-010).
- **Audit**: agent audit records gain `service_account_links` and `previous_observed_service_account_links`.
- **Deletion**: links cascade with their agent.

**Rationale**: FR-010 forbids renamable names. UUID-only keys avoid a second resolution path for map keys.

**Alternatives considered**: Preserving links when the member is omitted, the way `canonical_id` is preserved, was rejected. It contradicts FR-009, and reconciliation must converge on the desired definition. Because it is a compatibility consequence, it is part of approval item A1.

## R11. Self-grant wire format (API-001–API-004)

**Decision**: See [contracts/admin-api.md](contracts/admin-api.md).

- `permission_set_id` and `granted_capability_ids` accept a UUID or a canonical ID, like agent permission-set entries and capability entries do today. Unknown references answer `400`.
- Responses render UUIDs. With `Prefer: reference-id=canonical`, they render canonical IDs where one exists, as other admin resources do.
- Unknown members, a non-array `granted_permission_sets`, and duplicate sets or IDs answer `400`.
- `valid_until` is RFC 3339. It is omitted in responses when absent, and `null` is accepted in requests as absent.
- `If-Match` follows `ServiceAccountIfMatch`: a strong ETag. A weak or malformed value answers `400`. `If-Match` on an absent self-grant answers `412` (RFC 9110 §13.1.1). `GET` and `PUT` return `ETag`.
- The body limit is 64 KiB.

**Rationale**: Reusing the existing reference convention is derived from the existing pattern, not a new decision. The read representation is exactly the write representation, so `GET` → `PUT` round trips (Scenario 1.2).

## R12. Admin API version and compatibility (API-005)

**Decision**: Admin API `4.0.0` → `4.1.0`. Everything is additive: a new resource, a new response member and a new optional request member. The `409` on account deletion keeps its status and envelope, and its message and description change from "bound by an agent grant" to "linked by an agent". Before this version no link can exist, so omitting the new member on an agent `PUT` changes nothing for existing clients until an administrator sets links (ADR draft, Consequences). The end-user API is unchanged.

## R13. Observability (SR-004, Principle XV)

**Decision**: See [contracts/observability.md](contracts/observability.md).

- New repository methods get storage spans in the existing per-method pattern, with entries in `docs/reference/telemetry-descriptions.yaml`.
- No metric, span attribute or non-storage span is added.
- Audit events `consent.agent_grant.created`, `.updated` and `.revoked` are string-identifier audit records, not typed ledger events. They carry no `principal` (R3).
- Agent events gain link fields.
- `service.service_account.*` events are unchanged.

## R14. Configuration

**Decision**: No configuration parameter, no Helm change and no `examples/config/` change (spec: "This feature introduces no new runtime setting").

## R15. Migrations (DB-002–DB-004)

**Decision**: Three atomic pairs, specified in [contracts/migrations-058-060.md](contracts/migrations-058-060.md):

- `058_principal_kind` (guarded down);
- `059_user_grant_version`;
- `060_agent_service_account_links`.

The migration integration tests cover up, down, re-up, the guard, and the preservation of existing human grants and sessions as human. ADR `039-concurrent-session-expiry-index` is not extended: the index rebuilds are transactional.

## R16. Architecture decision

**Decision**: New ADR draft [adrs/20261211-130600-agent-self-grants-and-service-account-links.md](adrs/20261211-130600-agent-self-grants-and-service-account-links.md), status Accepted. Merging the PR accepts it.

- It supersedes in part decision 8 of ADR `20261125-154231-service-accounts-stored-jwt`: an agent link binds an account, not a grant.
- It extends ADR `20261127-190555-capability-model` (grant identity, lock scope).
- It leaves ADR `045-agent-subject-impersonation` decision 6 for #473.

## R17. E2E harness

**Decision**: All scenarios run in the backend Ginkgo suite on the PostgreSQL clone (`bootstrap.NewAdminTestServer`, `NewEndUserTestServer`).

- **New fixtures**: Journey 4 needs agent-kind session rows. No API creates them in this feature, so `tests/e2e/fixtures/sessions.go` gains a helper that inserts an agent-kind row through SQL into the test database. The helper is test-only and lives in `tests/`. Pre-upgrade human rows (Scenario 4.3) are seeded at migration version `057` with `bootstrap.NewPostgresFixtureAtVersion`, following `capability_model_upgrade_test.go`.
- **Containers**: No container beyond embedded PostgreSQL is needed, so the suite is not `Label("docker")`.

## Deferred findings (not tasks of this feature)

None identified during planning.

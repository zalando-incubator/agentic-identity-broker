# Research: Agent Grants and Service-Account Links

**Feature**: `specs/20261211-122920-agent-grants-account-links` | **Date**: 2026-12-11 | **Spec**: [spec.md](spec.md)

Each section records a decision, its rationale, and the alternatives considered. The spec has no open NEEDS CLARIFICATION marker. Its one clarification (FR-006, empty selections) was accepted on 2026-12-11. The decisions below follow from the spec and from these sources.

## Sources read

- `.specify/memory/constitution.md`, `AGENTS.md`, `internal/AGENTS.md`, `ARCHITECTURE.md` (glossary, session refresh concurrency, ServiceAccountService).
- ADRs: `20261125-154231-service-accounts-stored-jwt` (decisions 7 and 8), `20261127-190555-capability-model` (§§ 3–5), `045-agent-subject-impersonation`, `048-authzen-delegation-pip`, `20261118-125900-domain-events-as-typed-log-records`, `047-unique-agent-external-id-reconcile`, `013-strongly-typed-entity-ids`, `004-storage-layer-architecture`, `039-concurrent-session-expiry-index`.
- Domain: `internal/domain/storage/{user_grant,user_session,agent}.go`, `internal/domain/capability/rules.go`, `internal/domain/consent/{service,events}.go`, `internal/domain/agents/{service,reconcile}.go`, `internal/domain/thirdparty/service_account_service.go`, `internal/domain/model/service_account.go`, `internal/domain/oauth2session/{service,background_refresh}.go`.
- Ports and adapters: `internal/ports/storage.go` (`UserGrantRepository`, `UserSessionRepository`, `UserSessionRefreshRepository`, `ServiceAccountRepository`, `CapabilityModelWriteLock`), `internal/adapters/storage/postgres/{user_grants,user_session,thirdparty_provider,permission_set_repository,capability_model_lock}.go`.
- Migrations `003`, `004`, `023`, `036`, `050`, `053`, `057` and accepted `058_capability_metadata`, and `api/admin/openapi.yaml` 4.1.0 on the default branch (agents, service accounts, `ServiceAccountETag`, `ServiceAccountIfMatch`, `ServiceAccountPreconditionFailed`). ADR `20261211-142229-capability-object-metadata` reserves migration 058 and Admin API 4.1.0; this feature starts at 059 and adds API 4.2.0 without altering that accepted decision (review F1).

## R1. Principal kind on grants and sessions (FR-016, DB-002)

**Decision**: Add `principal_kind VARCHAR(16) NOT NULL` with `CHECK (principal_kind IN ('human','agent'))` to `user_grants` and `user_sessions`. The migration adds it with `DEFAULT 'human'`, which classifies every existing row, and then drops the default. The unique constraints become `(principal_kind, principal, agent_id)` and `(principal_kind, principal, service_id)`, and the principal indexes gain the kind as their first column. A second check, `principal_kind <> 'agent' OR principal = agent_id::text`, makes an agent-kind grant always a self-grant.

**Proposed (D1; review F5, retain-schema alternative)**: For agent-kind sessions, a generated `principal_agent_id` UUID references `agents(id) ON DELETE CASCADE`, with a check that `principal = principal_agent_id::text`. This establishes the ownership shape that #473 must inherit: canonical existing-agent UUID owners and deletion cascade, independent of same-text human sessions. #473 must use this shape or introduce a superseding ADR and migration. No machine-session writer or API is enabled here; test SQL is the only agent-session producer. Restricting the CHECK to human until #473 is the main alternative. Retaining the owner shape both satisfies DB-002/FR-016 isolation coverage against the production schema and avoids leaving future session ownership unspecified; it deliberately commits this part of #473's design, not just a fixture convenience.

In Go, a value type `id.PrincipalKind` (`human`, `agent`) lives next to `id.Principal`. `storage.UserGrant` and `storage.UserSession` gain `PrincipalKind`, and their `Validate` rejects an empty or unknown kind. An agent-kind grant whose principal is not its agent UUID's text is also rejected.

**Rationale**: Without a default, every writer must state the kind. Inference from the principal text is impossible by construction (FR-016). The self-grant check rules out an agent-kind row that impersonates another agent.

**Alternatives considered**: A boolean `is_agent` column was rejected: #474–#477 may add owners, and a named kind reads better in SQL. Keeping the default `'human'` was rejected because a forgotten writer would silently create human state. Mapping kinds into the principal string (`agent:<uuid>`) was rejected: it changes every existing human principal or still lets a human principal collide with the prefix.

## R2. Which code paths select which kind (FR-016, SR-001, SR-002)

**Decision**: Every method of `UserGrantRepository`, `UserGrantQueryRepository`, `UserSessionRepository`, `UserSessionQueryRepository`, `UserSessionRefreshRepository`, `UserSessionExpiryRepository` and `UserSessionHealthRepository` is **human-kind only**. SQL predicates select `principal_kind = 'human'`, inserts write `'human'`, and conflict targets include the kind. By-ID `Get`, `Update` and `Delete` also filter human: an agent row is indistinguishable from absence, using the existing not-found/idempotent-delete semantics. Wrong-kind entity input returns `ErrorKindValidation`. `DeleteByAgent` deletes human grants only; deleting the Agent itself cascades both kinds through its foreign key.

Split human storage contracts before changing behavior (C2): `UserGrantRepository` retains six methods (`Create`, `Get`, `Update`, `Delete`, `DeleteByAgent`, `DeleteByPrincipalAndAgentID`); `UserGrantQueryRepository` receives five (`ListByPrincipalAndAgent`, `FindByPrincipalAndAgent`, `ListByPrincipal`, `CountAgentsByPrincipalAndServiceID`, `ListByPrincipalAndServiceID`). `UserSessionRepository` retains six (`Create`, `CreateIfAbsent`, `Get`, `FindByPrincipalAndService`, `Delete`, `DeleteByPrincipalAndService`); `UserSessionQueryRepository` receives four (`ListByPrincipal`, `ListSummariesByPrincipal`, `ListActiveServiceIDsByPrincipal`, `ListActiveByPrincipal`). Move `CountByService`, `CountGrantsReferencingPermissionSet` and `CountActiveGrantsReferencingCapability` into distinct one-method `ServiceSessionReferenceCounter`, `PermissionSetGrantReferenceCounter` and `CapabilityGrantReferenceCounter` respectively, preserving all-kind deletion/issuer/audience protection and existing expiry rules (F7). Preserve every signature and operation. Data-model Ports defines factory accessors, consumer wiring and markers; no embedding may reconstruct an oversized port. Commit this interface/accessor/consumer/fake refactor separately with existing tests unchanged and passing before human-kind SQL changes. Wire each protection caller to only its own counter, not a human CRUD repository or aggregate counter. The existing permission-set deletion and `thirdparty_provider.go` active-grant reference SQL also remains all-kind; retain existing active/expired semantics.

Agent-kind grants are reachable only through the new `ports.AgentGrantRepository` (R6). This feature adds no agent-kind session operation (FR-017). #473 adds one.

Refresh coalescing keys (`backgroundKey`, the `refreshGroup` key in `oauth2session.Service`) include the kind. Today the kind is always human, so the key changes in shape only. The expiry sweep, background refresh and the `oauth2session.sessions` gauge read human-kind sessions only. An agent-kind session row (from test fixtures, or from #473 later) is therefore never refreshed through a human path and never counted in a human metric.

**Enforcement (review F2)**: A reflection-backed integration test in `internal/adapters/storage/postgres/principal_kind_test.go` enumerates the method sets of `UserGrantRepository`, `UserGrantQueryRepository`, `UserSessionRepository`, `UserSessionQueryRepository`, `UserSessionRefreshRepository`, `UserSessionExpiryRepository` and `UserSessionHealthRepository`. Match interface/method pairs exactly to registered, executed same-text agent-row matrix cases, including callbacks and mutations, not merely a list of claimed coverage. Fail on missing/stale entries and execute each case against production migrations. All-kind cases for the three one-method reference counters are separate. A method-count assertion limits each new/narrowed interface to seven methods; inventory coverage includes each extracted query interface, not just its former parent. A new method cannot silently evade the behavioral isolation suite. The main alternative is a SQL-predicate repolint analyzer; behavioral coverage is recommended because it also verifies inserts, conflict targets and locked callbacks.

**Rationale**: A kind parameter on dozens of human call sites would change every caller for no second user. Human-only method contracts keep the selection explicit in SQL and executable integration coverage. Counting every kind in deletion checks fails closed.

**Alternatives considered**: A `PrincipalRef{Kind, Principal}` parameter on every method was rejected for this step (see the ADR draft, Alternatives). Filtering by kind in Go after loading rows was rejected because a missed filter would leak rows, and uniqueness would still collide in the database.

## R3. Same-text collisions in human side effects (FR-016, Story 4)

**Decision**: Deleting a self-grant calls none of the human revocation side effects. Human revocation (`consent.Service.revokeRefreshSessions`, `RefreshTokenSessionRepository.RevokeByPrincipalAndAgent`) is keyed by `(principal, agent_id)` without a kind. For a self-grant, those values are `(agent UUID, agent UUID)`, so the call would revoke the refresh tokens of a human whose principal text is that UUID. The self-grant delete does not emit `consent.grant.revoked`, the owner-visible ledger event, for the same reason. Refresh-token sessions, authorization codes and tool approvals stay human-only. The complete principal-keyed state inventory is:

| Store or cache | Kind treatment and reason |
|---|---|
| `user_grants`, `user_sessions`; locked refresh and foreground/background refresh coalescing | Kind-qualified by R1/R2; agent sessions are fixtures only until #473. |
| `refresh_token_sessions` / `RefreshTokenSessionRepository` | Kind-less, human-only local OAuth2 issuance/rotation/revocation. Self-grant operations never call it. |
| `authorization_codes` / `AuthorizationCodeRepository`; sealed authorization continuations | Kind-less, human-only browser consent/local OAuth2 flows; the administrative resource issues none. |
| `tool_approvals` / CRUD, query, sync and rate-limit ports | Kind-less, human-only approval authentication; detected agent subjects stay rejected. |
| Approval rate-limiter `(principal, agent)` buckets and sync pair grouping/broadcasts | Kind-less, human-only consumers of tool approvals, never invoked by self-grant CRUD. |
| `domain_events` / principal-filtered ledger reads | Kind-less owner visibility means human. Self-grant events do not enter this ledger; operational audit `actor` is the human administrator, not the agent owner. |
| ExtProc approval cache pair keys and principal-filtered snapshot ordering | Kind-less human approvals only; no agent approval identity is emitted. |
| ExtProc permit/result caches and exchange-result identity binding | Human-only runtime results; this feature never resolves an agent grant, emits an agent permit or populates these caches with an agent owner. |
| Request principal/profile context | Human authentication data, not a persisted owner cache. The admin target UUID never replaces the operator principal. |
| Capability, permission-set, service and key resolver caches | Keyed by object IDs/URIs, not an owner principal; kind is not applicable. |

Before #473 lets an agent own any currently human-only store, continuation, side effect or cache entry above, it must add a kind discriminator end to end (persistence, lookup, mutation, revocation, key and wire identity as applicable), or explicitly keep that facility unavailable to agents. Merely avoiding one call is not a permanent kind-isolation design.

**Enforcement (review F1)**: `AgentGrantService` has an explicit dependency allow-list: `AgentGrantRepository`, read-only `AgentGrantAgentReader` (`Get` and `GetByCanonicalID` only), the storage-backed permission-set lookup, storage-backed `capability.Resolver`, `ServiceAccountCeilingReader`, `CapabilityModelWriteLock`, clock and logger, as enumerated in R4. It must not embed or retain `consent.Service`, a storage factory, a human revoker, an OAuth2/approval service, a ledger publisher or an unrestricted callback/interface. A source-level dependency test in `internal/domain/consent/agent_grant_dependencies_test.go` checks constructor/option parameters, receiver fields and service-owned helper dependencies against that allow-list, including interface method sets rather than names alone; adding a human-state/ledger dependency makes it fail. Behavior tests additionally assert unchanged same-text refresh tokens and no owner-visible ledger entry. #473 must extend this same allow-list test and the inventory above for each newly enabled facility, with kind-qualified storage/cache/wire identity or a tested continuing prohibition; it must not simply inject the human consent service.

**Rationale**: Scenario 4.1 requires that a self-grant delete leaves the same-text human's state unchanged. Narrow dependencies and an executable dependency boundary prevent an accidentally added human revocation call, rather than relying only on omitted calls. Adding discriminators to all currently unused human-only stores now is the main alternative; it expands schema and runtime scope without an agent consumer.

## R4. Agent Grant as a consent-context entity (FR-001–FR-008, FR-017)

**Decision**: Add `consent.AgentGrantService` in `internal/domain/consent/agent_grant.go`. It owns the self-grant lifecycle (`Get`, `Replace`, `Delete`) and depends only on ports and resolvers:

- `ports.AgentGrantRepository` (R6);
- `ports.AgentGrantAgentReader` (`Get` and `GetByCanonicalID` only), for domain-owned target UUID/canonical resolution and a locked reread by resolved UUID of declarations/links; never the wider mutable `AgentRepository` (F7);
- the storage-backed permission-set lookup that `consent.Service.WithWriteLock` already receives;
- a **storage-backed** `capability.Resolver`, wired to `b.storage.Capabilities()` (`CapabilityRepository.GetByIDs`), not the cached `capability.Service`; every locked validation uses `capability.Resolve` on this reader and rejects missing definitions;
- `ports.ServiceAccountCeilingReader.GetCeilings(ctx, links)`, which reads all linked account IDs, service IDs, kinds and ceilings in **one SELECT/database statement snapshot**, with no credential columns; missing/mismatched rows fail closed;
- `ports.CapabilityModelWriteLock`, the clock and the logger.

It is a separate service in the existing `consent` package, not a new `domain/X/`, because the spec places Agent Grant in the consent context and it stores the same record. The builder wires it (Principle XII). R3's dependency test enforces this closed dependency list.

**Decision awaiting pipeline sign-off (ADR1 has Status Accepted; review F2)**: Every writer's validation under `CapabilityModelWriteLock` uses the storage-backed `capability.Resolver`, not only Agent Grant. This covers agent create/update/reconciliation, permission-set writes, capability-group update/delete validation and human grant writes, as well as the new self-grant writer. Builder supplies a distinct current-definition reader for locked checks; ordinary runtime/read paths keep the shared TTL cache. Human consent retains pre-lock session/provider checks and bounded rechecking: its locked pass re-resolves current definitions from storage and, when changed, releases the lock and repeats session checks as today. No provider call moves under the lock. Add two-instance stale-cache regressions for every locked consumer. This supersedes `20261127-190555-capability-model` decision 5 for locked writers only. The alternative is keeping cached definitions for existing writers and accepting stale invariant checks; rejected because the shared lock cannot serialize checks against stale inputs. This is necessary consistency work on the shared feature boundary, not a general cache removal.

**Rationale**: The service enforces the invariants. The handler only decodes, resolves references and maps errors (Principle VI). Keeping it apart from `consent.Service` avoids adding admin-only paths to the end-user consent service.

## R5. Selection rule ownership (FR-003–FR-006)

**Decision**: Add a pure rule `capability.AgentGrantSelection(agent, sets, defs, requested) ([]storage.GrantedPermissionSetEntry, error)` to `internal/domain/capability/rules.go`, the owner of capability rules under ADR `20261127-190555-capability-model` §5. Steps:

1. Reject a requested set that the agent does not declare, or a duplicate set entry.
2. For each requested capability, reject a duplicate or one outside `EffectiveForAgent(agent, set, agentEntry, defs)`, the same eligibility used by human consent, including explicit service-requirement exclusions.
3. Add every set whose agent entry is mandatory.
4. In each granted set, add every effective capability whose effective requirement is mandatory.
5. Reject a granted set with no capability, naming the set (FR-006).
6. Order sets by the agent's declaration order, and capability IDs by the set's capability order.

A typed `capability.SelectionError` carries the offending permission-set or capability UUID for the message.

**Shared declaration rules (review F4)**: Extract pure declared-set membership and mandatory-set presence checks into `capability/rules.go`, used by both `AgentGrantSelection` and `consent.Service.validateGrantStructureWithResolved`. The self-grant caller fills mandatory sets before the shared presence check; human consent keeps rejecting omitted mandatory sets and maps the typed result to its existing errors/messages. Human included-service validation and nonempty-request rules remain human-specific; explicit capability selection and automatic mandatory filling remain agent-specific. Test both callers so extracting common rules does not change human consent behavior. Keeping independent copies is the main alternative; rejected because declaration and mandatory-set invariants have one capability-model owner.

For each selected set, retain its granted `EffectiveForAgent` entries and feed them to existing `capability.ServiceView`; merge its service rows, upgrading a service to mandatory if any selected-set row is mandatory and deduplicating scopes. That derived view is the sole source of required links and the raw per-service scope union. An unselected optional set contributes nothing. Missing definitions fail before `ServiceView`, which otherwise skips them. Do not add `MandatoryServices` or `ScopesByService`.

**Scope authority (uncapped feedback; choice awaiting sign-off, ADR1 has Status Accepted)**: FR-013 intentionally checks the **uncapped** scopes of selected capabilities against account ceilings. `servicescope.Cover` instead intersects with an agent's explicit required scopes and can report an empty intersection; using it here would silently weaken that feedback contract. Reuse `ServiceView` for the raw view rather than introducing a second union implementation. For example, selected scopes `[read, write]`, agent required scopes `[read]`, account ceiling `[read]` must fail this write, even though `Cover` could authorize `[read]`. #473 must use `servicescope.Cover` for runtime effective scopes and must not reuse this uncapped write-time projection as authorization. Required links come from mandatory capabilities within selected sets, not from a separate mandatory service-requirement flag (F3 alternative). A mandatory `Agent.ServiceRequirement` alone does not require an account link: it constrains eligibility and runtime coverage, not whether an optional capability was granted as mandatory. Thus selecting an optional capability for such an unlinked service still succeeds; an unselected optional set contributes no required link. This preserves FR-012 and existing `ServiceView` semantics instead of expanding write requirements. The main alternative, requiring every mandatory ServiceRequirement to be linked even without a mandatory granted capability, is rejected because it couples independent agent service declarations to administrative capability selection.

**Equality and ordering (U2)**: R5's ordering applies only when creating or committing a changed selection. After full current-input validation and precondition checking, compare selections as a map of set UUID to the set of capability UUIDs, independent of both array orders; compare expiry by instant, with nil equal only to nil. Equal effective membership and expiry returns the original saved arrays/bytes, timestamps and revision without Save or mutation audit. Do not normalize the stored row to today's order on a no-op. Tests reorder unchanged agent declarations and permission-set capability entries before replaying the saved body with its ETag, and also permute input order. Invalid/stale requests still fail before equality can succeed. Deterministic new-write order plus order-independent equality preserves FR-005/FR-007 across reordering; pure selection and service equality tests cover the distinction.

## R6. Persistence of the self-grant (FR-002, FR-005, FR-007, DB-001)

**Decision**: Add `ports.AgentGrantRepository` with three methods. Every method selects `principal_kind = 'agent' AND principal = agent_id::text`.

- `Get(ctx, agentID) (*storage.UserGrant, error)` returns `not_found` when the agent has no self-grant. It includes expired grants (FR-008).
- `Save(ctx, grant, expected *storage.GrantRevision) (created bool, err error)`:
  - `GrantRevision` is `{GrantID id.GrantID, Version int64}`. Nil means **insert only if absent**, with a fresh GrantID and version 1. A concurrent insert returns conflict wrapping `ErrAgentGrantVersionMismatch`; the adapter never silently changes an insert into an update.
  - Nonnil means update only the agent-kind row matching **both** ID and version atomically, retaining its ID and incrementing version. A missing row or mismatch returns the same sentinel. Success copies committed metadata to the entity.
- `Delete(ctx, agentID, expected *storage.GrantRevision) (*storage.UserGrant, error)` returns the actual deleted row. A nonnil revision predicates ID and version atomically; nil is an unconditional single-statement delete. Absence is not-found for nil and version-mismatch for nonnil.

The strong ETag is `"<grant UUID>:<version>"`, where the UUID is the persisted GrantID and the positive decimal version changes on each update. Deletion/recreation allocates a different GrantID, even for an identical body; a validator from any previous incarnation can never match. `storage.GrantRevision` is an internal value object, not another persisted column.

`user_grants.version` (migration `060`) increments on every committed change of any row. The human `Create` upsert also sets `version = version + 1` on conflict, so the column means one thing for both kinds. **Proposed (D4/ADR1; review F4)**: `(GrantID, Version)` is the authoritative persisted revision; `updated_at` is timestamp metadata. #473 must bind agent permits and exchange-result reuse to this pair, not a same-tick-colliding timestamp; ADR1 supersedes `048-authzen-delegation-pip` §10 only for future agent-kind binding (F1). Existing human runtime/wire timestamp projections stay unchanged here; migrating them needs later approved contracts/ADR. Keeping the timestamp as authority is the rejected main alternative.

**Rationale**: Follow the service-account stored-version/CAS precedent (`20261125-154231-service-accounts-stored-jwt` decision 7), adding GrantID to distinguish recreation at this stable per-agent resource URI. The repository enforces both ID and version inside the statement, so a stale `If-Match` cannot win a race.

**Alternatives considered**: An ETag hashed from the representation was rejected: identical selections written twice would get the same ETag, so a lost update between two identical writes could not be detected, and the hash would depend on the encoding. An ETag from `updated_at` was rejected: two writes within the clock resolution would share it.

## R7. Self-grant write algorithm and error order (FR-003–FR-015, API-003)

**Decision**: `AgentGrantService.Replace` does the following:

1. The handler checks body syntax and `If-Match` syntax (`400`) and resolves UUID/canonical input references through existing domain services (unknown set/capability `400`). It preserves duplicates for domain validation and never decides whether expiry is future or the target Agent exists. The existing AgentId path contract accepts UUID/canonical references. AgentGrantService.Get/Replace/Delete resolves that target through read-only AgentGrantAgentReader.Get/GetByCanonicalID and owns unknown-agent `404` before grant access; the handler passes the target reference, not a pre-checked Agent. For Replace the service resolves before locking, then re-reads by the resolved UUID under the lock; absence at either read is `404`. A canonical rename cannot retarget an in-flight write once its UUID is resolved.
2. Under `CapabilityModelWriteLock`:
   1. Read the agent with its links and declared permission sets from storage. Read every capability definition the sets offer via `capability.Resolve` on the storage-backed resolver (R4), bypassing all TTL caches. Reject missing definitions. Obtain one snapshot of every linked account ceiling through `GetCeilings`; a missing/mismatched account fails validation. Check the kind of every snapshot row with `model.ValidateServiceAccountKind`, independent of the selection and of whether the service is scope-less or appears in the view; an unsupported kind fails closed with `400` naming the service, in service-UUID order (R8).
   2. Validate `valid_until`, which must be after the current time when present (`400`).
   3. Compute the selection (R5; `400` names the set or capability).
   4. Check mandatory links from R5's selected-set `capability.ServiceView`: every mandatory service must be linked (`400` names the first service in UUID order).
   5. For each linked service in that view, call `ServiceAccount.CeilingContains(scopes)` on its ceiling snapshot. Missing scopes answer `400` and name the service; a returned error fails the write closed in the same way, even when the scopes are empty. All ceilings come from the same statement snapshot, not per-account reads.
   6. Load the stored self-grant. Compare any `If-Match` with both its GrantID and version; absence or mismatch answers `412`. If effective membership (set UUIDs and per-set capability UUIDs, order-independent) and expiry instant equal the result (R5), return `Unchanged` with the original saved arrays/bytes, timestamps and revision; never reorder the saved row. A stale precondition never becomes a no-op success.
   7. Always Save against the **revision just read**, or nil for insert-only absence, even without `If-Match`. On a revision/insert conflict, an explicit `If-Match` fails `412`. Without it, release the lock, re-read and repeat the entire check with fresh inputs, up to three attempts, following `20261125-154231-service-accounts-stored-jwt` decision 7. Exhaustion returns the existing precondition-failed envelope (`412`), never an unchecked save. No-op returns linearize at the stored-row read; a later delete is a subsequent operation.
3. After commit, log the audit record and return `Created` (`201`) or `Replaced`/`Unchanged` (`200`).

Validation precedes the version check, so an invalid request answers `400` even with a stale `If-Match`, as for service accounts. `Delete` checks both incarnation and version in the statement (`412`), answers `404` without a self-grant when unconditional, and does not take the lock: a delete cannot violate an invariant.

**Rationale**: It follows the spec's error statuses and the service-account conventions. Ceiling reads happen under the lock but are not serialized with service-account updates (R9).

## R8. Ceiling containment by account kind (FR-013, FR-014)

**Decision**: Add `(*model.ServiceAccount).CeilingContains(required []string) (missing []string, err error)` in `internal/domain/model/service_account.go`. It dispatches on `Kind`: `jwt_bearer` uses literal byte-equal set containment. A kind without a defined grammar, including the empty kind, returns an error wrapping the new sentinel `model.ErrServiceAccountKindUnsupported` regardless of `required`. #476 adds the ordered `permission:level` grammar with its kind. The rule ignores colons in flat scopes.

**Fail closed on unknown kinds (plan direction, analysis I1)**: Returning "every required scope missing" for an unknown kind is not fail-closed: for a scope-less service the required set is empty, so the result equals success. The database accepts any non-empty `service_accounts.kind` (migration `050`); the broker enforces the accepted set, so a row written by a newer release or by direct SQL can carry a kind this release cannot interpret. Two independent checks therefore apply: `AgentGrantService` validates the kind of every linked account in the ceiling snapshot with the existing `model.ValidateServiceAccountKind` before selection and containment (R7 step 2.1), and `CeilingContains` itself errors on any unsupported kind. Either check alone refuses the write; the second is defense in depth for future callers such as #473. The refusal is `400` (`ErrorKindValidation`) with the message `linked service account for service <uuid> has an unsupported kind`, log reason `unsupported_account_kind`, and no mutation. The administrator repairs it by linking a supported account or removing the link. Link writes do not check the kind, because a link grants nothing before #473 and FR-015 keeps link changes possible; #473 must re-check the kind at request time.

**Rationale**: The kind owns the grammar (FR-014). Placing the rule on the entity keeps it next to `Narrowing()`, which is also derived from the kind. An error, not an empty or full missing list, is the only result that cannot be confused with containment (SR-002).

**Alternatives considered**: Answering `500` for an unsupported stored kind was rejected: the request is well-formed and the administrator can repair it by changing the link, so the validation envelope naming the service is more actionable and still changes nothing. Refusing link writes to unsupported-kind accounts was rejected: it would add a read to every agent write and could block incident-driven link removal or rebinding (FR-015), while the self-grant write and #473 already fail closed.

## R9. Concurrency and consistency (DB-003, FR-010, FR-011, FR-015)

**Decision**:

- Self-grant writes, like agent writes, run under the capability-model write lock (ADR `20261127-190555-capability-model` §3). Permission-set updates and capability-group updates already take it. Under the lock, declarations, sets, capability definitions and links are stable.
- **Proposed (D2)**: Service-account ceiling updates do not take the lock. `ServiceAccountCeilingReader.GetCeilings` reads all relevant rows in one SELECT under PostgreSQL's statement snapshot, with no credential read. Together with stable locked definitions, that gives one coherent validation point: validation orders at that snapshot, and ceiling changes visible only afterward are permitted subsequent tightening under FR-015. This is not a claim of serializable grant/account commits or permanent validity. Independent per-account SELECTs are forbidden because they can accept a combination that never existed.
- Links are rows in `agent_service_account_links` with a composite `RESTRICT` foreign key to `service_accounts(id, service_id)`. A concurrent account delete and link insert cannot both commit. The loser gets a foreign-key violation:
  - On link insert, the agent repository maps it to `ErrorKindValidation` (`400`: the account is not an account of that service).
  - On account delete, the service-account repository maps it to `ErrorKindConflict` wrapping `ports.ErrServiceAccountLinked`, which the domain service maps to `ErrServiceAccountLinked` (`409`).
- The domain check in `ServiceAccountService.Delete` stays, for the precise message, and now uses `ServiceAccountLinkChecker` through the link repository (`IsLinked`). Rename the existing binding checker, null implementation, fields, constructor parameters and conflict sentinel to link vocabulary throughout their affected call sites and tests; no compatibility alias is needed for these internal Go APIs.

**Alternatives considered**: Taking the lock on service-account updates was rejected (ADR draft, Alternatives). A serializable transaction across agent, grant and account reads was rejected: the existing lock plus one statement snapshot provides the stated advisory check without a second serialization/retry mechanism. The lock-session-loss gap already accepted by `20261127-190555-capability-model` decision 3 remains; this feature does not claim to resolve #688.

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
- **Proposed (A1; analysis I1)**: Responses always render saved UUIDs in stored order with deterministic encoding; ignore `Prefer: reference-id=canonical` and return neither `Preference-Applied` nor preference-related `Vary`. GET and successful PUT produce the same bytes at a revision. Renaming a permission set or changing current declaration order cannot change them. Input canonical references remain supported. The alternative is representation-aware validators accounting for referenced-name changes while preserving incarnation-safe CAS; rejected as unnecessary dependency versioning for saved selections.
- Unknown members or a non-array `granted_permission_sets` answer `400` at syntax decoding. AgentGrantService owns duplicate set/ID checks after reference resolution, including UUID/canonical aliases resolving to the same UUID, and future-expiry checks. Handler tests cover parsing/resolution and mapping typed domain errors, not independent business validation (F4).
- `valid_until` is RFC 3339. It is omitted in responses when absent, and `null` is accepted in requests as absent.
- `If-Match` follows `ServiceAccountIfMatch`'s optional strong-precondition convention, but uses the incarnation-safe `"<grant UUID>:<version>"` validator from R6. A weak or malformed value answers `400`. `If-Match` on an absent self-grant answers `412` (RFC 9110 §13.1.1). `GET` and `PUT` return `ETag`.
- The body limit is 64 KiB.

**Rationale**: UUID/canonical input resolution follows existing domain-service conventions. A UUID-only saved-selection response is an explicit proposed API choice, not a derivation from other resources: it prevents different representations or permission-set renames from sharing a strong validator. The read representation is accepted as a write, so `GET` → `PUT` round trips even after a referenced permission-set rename (Scenario 1.2). The handler receives AgentGrantService for lifecycle calls and only PermissionSetService and CapabilityService for selection-reference resolution; AgentGrantService owns target-path UUID/canonical resolution through its narrow reader; storage-backed readers remain inside domain services (review F3).

## R12. Admin API version and compatibility (API-005)

**Decision**: Admin API `4.1.0` → `4.2.0`. Everything is additive: a new resource, a new response member and a new optional request member. The `409` on account deletion keeps its status and envelope, and its message and description change from "bound by an agent grant" to "linked by an agent". Before this version no link can exist, so omitting the new member on an agent `PUT` changes nothing for existing clients until an administrator sets links (ADR draft, Consequences). The end-user API is unchanged.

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

**Decision**: Three atomic pairs, specified in [contracts/migrations-059-061.md](contracts/migrations-059-061.md):

- `059_principal_kind` (guarded down);
- `060_user_grant_version`;
- `061_agent_service_account_links`.

The migration integration tests cover up, down, re-up, the guard, and the preservation of existing human grants and sessions as human. ADR `039-concurrent-session-expiry-index` is not extended: the index rebuilds are transactional.

## R16. Architecture decision

**Decision**: New ADR draft [adrs/20261211-130600-agent-self-grants-and-service-account-links.md](adrs/20261211-130600-agent-self-grants-and-service-account-links.md), status Accepted. Merging the PR accepts it; no later status transition or standalone ADR-acceptance vote applies. The pipeline still requires maintainer sign-off of the API, consequential choices and ADR text before implementation/relocation, not a second ADR acceptance step (F6; plan Approval Items).

- It supersedes in part decision 8 of ADR `20261125-154231-service-accounts-stored-jwt`: an agent links an account; the grant owns no link.
- It extends ADR `20261127-190555-capability-model` (grant identity and lock scope), and supersedes decision 5 for every locked writer's storage-backed capability resolver. Existing cached runtime resolution is unchanged.
- It leaves ADR `045-agent-subject-impersonation` decision 6 for #473. It supersedes `048-authzen-delegation-pip` §10 only for that feature's future agent-kind permit/result revision component, requiring `(GrantID, Version)` (D4); human bindings, other identity/scope checks and current wire/runtime behavior remain unchanged (F1).

## R17. E2E harness

**Decision**: All scenarios run in the backend Ginkgo suite on the PostgreSQL clone (`bootstrap.NewAdminTestServer`, `NewEndUserTestServer`).

- **New fixtures**: Journey 4 needs agent-kind session rows. No API creates them in this feature, so `tests/e2e/fixtures/sessions.go` gains a helper that inserts an agent-kind row through SQL into the test database with the canonical UUID of an existing Agent owner. The production generated-owner FK/check remains enabled; do not relax it in fixtures. Owner deletion/cascade tests preserve the same-text human session. The helper is test-only and lives in `tests/`. Pre-upgrade human rows (Scenario 4.3) are seeded at migration version `058` with `bootstrap.NewPostgresFixtureAtVersion`, following `capability_model_upgrade_test.go`.
- **Containers**: No container beyond embedded PostgreSQL is needed, so the suite is not `Label("docker")`.

## R18. Upgrade and rollback boundary (DB-004; analysis U1)

**Proposed (D3)**: Use a stop-the-world broker upgrade across migration `059`. Drain requests and stop **all** old kind-unaware broker instances and broker jobs sharing the database before applying `059`–`061`; only kind-aware binaries compatible with all three migrations may start afterward. There is a planned broker availability interruption, and no rolling mixed-version coexistence or old-binary read-only mode. Failed legacy inserts are not an isolation barrier: old reads and deletes lack kind predicates and can expose or erase agent grants. Migration SQL does not itself enforce the operational drain.

For binary rollback while retaining schema/data at `061`, keep all brokers stopped until a schema-compatible, kind-aware rollback binary is selected. Never start a pre-059 binary against the new schema, even if self-grants have not yet been created. To return to a kind-unaware release, drain/stop all kind-aware brokers and jobs, preflight the absence of agent-kind grants/sessions before any down migration, then apply `061` down (loses account choices), `060` down and guarded `059` down. Only after reaching `058` may old binaries restart. If preflight/guard fails, retain the kind-aware release or explicitly remove agent-owned rows before retrying; never bypass the guard. Keep brokers stopped throughout schema transitions and after a partial down failure.

**Rationale**: A deployment boundary isolates old readers/deleters without adding a second compatibility mechanism. It preserves the same-text guarantee, at the explicit cost of downtime and restricted binary rollback. Record the compatibility warning in release-facing architecture guidance and the validation sequence in quickstart, not as a new operations runbook in `docs/`.

**Main alternative**: Support rolling coexistence through database-enforced isolation (separate restricted roles/views or separate storage) and a compatibility phase before any agent-kind rows are admitted. This adds a deployment/schema mechanism absent from the existing repository patterns and is not selected.

**Transition validation**: Extend Scenario 4.3's historical-058 journey: seed/read human data under the legacy shape, stop legacy servers before migration, migrate with no broker active, start only new production Builder servers, create a colliding self-grant, and verify human isolation. Separately test kind-aware restart at `061`, rollback preflight/guard refusal with agent data, and a stopped-broker down-to-058/restart sequence after cleanup, preserving human data. Do not execute legacy kind-unaware readers against agent-kind production-shaped rows as a supported path.

## R19. Saved-versus-current runtime authority (FR-015; F2)

**Proposed (D5/ADR1)**: #473 may authorize only the intersection of explicit saved membership, current `EffectiveForAgent` eligibility, current account links and current account ceilings, with expiry and current mandatory conditions satisfied. It must deny requested access on any mismatch, missing link, unsupported account kind or ceiling failure rather than silently dropping stale entries, auto-filling newly mandatory capabilities, adding access from current declarations or trusting write-time validation. `servicescope.Cover` remains the runtime scope authority, including agent caps; R5's raw write-time scope view is never authorization. This establishes precedence, not a new runtime path, protocol status, policy member or error code in this feature; #473 implements and tests it in its own approved design.

**Rationale**: Stored selections are an upper bound, not a frozen authorization snapshot. Current definitions, links and ceilings can only narrow it. This makes Journey 3's denial-until-repair promise binding without blocking incident changes. Main alternative: defer precedence entirely to #473's ADR; rejected because it would leave the current feature's stale-grant promise unspecified. Current human runtime semantics, including their mandatory-capability handling, do not change.

## Deferred findings (not tasks of this feature)

None identified during planning.

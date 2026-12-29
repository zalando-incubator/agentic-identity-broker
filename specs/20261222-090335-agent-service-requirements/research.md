# Research: Per-agent service requirements sub-resource

**Feature**: `specs/20261222-090335-agent-service-requirements` | **Date**: 2026-12-24 | **Spec**: [spec.md](spec.md)

Each section records a decision, its rationale, and the alternatives. The spec has no open clarification: Q1 (no one-step set replacement) and Q2 (scope checks only on the written requirement) were accepted on 2026-12-23.

## Sources read

- `.specify/memory/constitution.md`, `AGENTS.md`, `ARCHITECTURE.md`, `internal/ports/AGENTS.md`, `coding-standards/LOGGING.md`, `coding-standards/OPENTELEMETRY.md`.
- ADRs: `20261127-190555-capability-model` (decisions 3 and 5), `20261211-130600-agent-self-grants-and-service-account-links`, `20261218-132438-agent-subject-token-exchange`, `030-normalize-protected-resources`, `047-unique-agent-external-id-reconcile`, `004-storage-layer-architecture`, `013-strongly-typed-entity-ids`.
- Domain: `internal/domain/agents/{service,reconcile}.go`, `internal/domain/capability/rules.go`, `internal/domain/thirdparty/service.go`, `internal/domain/permissionset/service.go`, `internal/domain/storage/{agent,service_requirement}.go`.
- Adapters: `internal/adapters/storage/postgres/{agent_repository,capability_model_lock,service_account_session_repository,user_session,thirdparty_provider,refresh_token_session_repo,helpers,span}.go`, `internal/adapters/http/handlers/admin/{agents_handler,agent_self_grant_handler,protected_resources_handler}.go`, `internal/adapters/http/routing/admin.go`.
- `api/admin/openapi.yaml` 4.4.0 and the PostgreSQL 17 documentation, [Explicit Locking](https://www.postgresql.org/docs/17/explicit-locking.html).

## R1. Atomic read, check, and write (FR-017, FR-018, DB-002)

**Decision**: Every targeted change takes two locks, always in this order:

1. The existing capability-model write lock (`ports.WithCapabilityModelWriteLock`).
2. The agent's row, through the new port `AgentServiceRequirementRepository.WithLockedServiceRequirements`. The adapter begins a transaction, locks the row, reads the committed definition, and passes it to a domain callback. The callback returns the new set, or nothing to store. The adapter then updates two columns and commits.

The lock and the read are two statements. Under `READ COMMITTED`, the second statement has a new snapshot, so it sees every change that committed while the first one waited.

**Rationale**: The write lock already serializes agent creates and updates, permission-set updates, and capability-group updates across replicas, so it gives FR-018. It does not cover agent deletion. It can also end early when PostgreSQL ends its session ([zalando-incubator/agentic-identity-broker#688](https://github.com/zalando-incubator/agentic-identity-broker/issues/688)). The row lock covers both cases for targeted changes: no two of them can read the same old set, and a deletion waits or wins. A callback under a lock is an established pattern (`WithLockedSession`, `WithLockedServiceAccountSession`).

**Pool and deadlock check**:

- The callback reads permission sets, capabilities, and one service on other pool connections. These are plain `SELECT` statements, which wait for no row lock.
- Each storage step has a configured timeout, as in `WithLockedServiceAccountSession`: the write timeout for the connection, the row lock, and the final writes, and the read timeout for the definition. The callback runs with the caller's context. A step that takes too long returns a timeout `StorageError` and becomes `504`. A timeout before `COMMIT` stores nothing; a timeout during `COMMIT` leaves the commit and audit outcome unknown, because PostgreSQL can still commit while the post-commit audit step does not run (`ServiceRequirementTimeout`).
- The write lock admits one holder per replica, so targeted changes use at most three connections of a replica's pool of 25. No extra admission limit is needed.
- Service deletion locks the service row and only reads `agents`. It never waits for the agent row, so there is no cycle with R4.

**Alternatives considered**:

- *Only the write lock, then a narrow `UPDATE`*: simpler, but it depends completely on a lock with a known gap, and the issue asks for a row lock.
- *Compare-and-set on `updated_at` with retries*: needs a retry limit and an error for exhaustion that the contract does not have.
- *A `SERIALIZABLE` transaction*: the rule inputs are read by other repositories on other connections, so it would not protect them.

## R2. Lock strength: `FOR NO KEY UPDATE` instead of `FOR UPDATE`

**Decision**: Lock with `SELECT id FROM agents WHERE id = $1 FOR NO KEY UPDATE`. The issue suggests `FOR UPDATE`. This is a small, deliberate difference (approval item D1).

**Rationale**: Both modes exclude each other, every `UPDATE`, and every `DELETE` of the row. They differ only for `FOR KEY SHARE`: `FOR UPDATE` blocks it. Two unrelated runtime paths take `FOR KEY SHARE` on the agent row: refresh-token rotation (`RefreshTokenSessionRepo.MarkUsed`) and every insert with a foreign key to `agents`, such as an authorization code or a tool approval. With `FOR UPDATE`, an administrator's change would make these requests wait while the rules are checked. Grant writes are not a reason for this choice: they take the capability-model write lock, so they wait for a targeted change with both modes, as they do for a full replacement. `FOR NO KEY UPDATE` is also the lock that the following `UPDATE` takes in any case, because it changes no key column.

**Alternatives considered**: `FOR UPDATE` as in the issue. It is correct, but it blocks more than the feature needs.

## R3. Storage stays a JSONB column (DB-001)

**Decision**: Keep `agents.service_requirements`. The write is `UPDATE agents SET service_requirements = $2, updated_at = $3 WHERE id = $1`. An empty resulting set is stored as SQL `NULL`, which is what a full replacement without the field stores. There is no migration.

A written requirement always stores `required_scopes` as an array, never as JSON `null`. A full agent write without a scope list stores `null`, today and after this feature (FR-021). Such a requirement stays as it is until a targeted request changes it. Responses show each empty list as `null`, as `GET /api/agents/{agent-id}` does. `null` equals an empty list (FR-007), so a client that sends the object back changes nothing.

**Rationale**: The set is small, it is always read with the agent, and service deletion already protects it through the GIN index. `030-normalize-protected-resources` normalized a child because it needed uniqueness across all services. A service requirement needs uniqueness only inside one agent, and the aggregate enforces that.

**Alternatives considered**: A child table was rejected in the issue and the spec. An in-place `jsonb_set` was rejected because SQL would then own ordering and uniqueness rules that belong to the domain.

## R4. Which rules run, and in which order (FR-007, FR-012 to FR-015)

**Decision**: All rules run in `agents.Service`, inside the callback, in this order:

1. **Presence**: Add with an existing requirement is a conflict. Remove without one is "not found".
2. **Written requirement** (add and set): `ServiceRequirement.Validate`, then the service exists and defines each scope. Only this requirement is checked.
3. **No change** (set): If the stored requirement is equal, stop. Nothing is stored.
4. **Complete resulting set**: the existing `validatePermissionSetCapabilities`, unchanged, on a copy of the agent with the new set.

Step 2 is before step 3 because scenario 5.6 requires that an outdated requirement is rejected when it is set again with the same scope. The flowchart in the spec showed the opposite order and was corrected with this plan.

**Rationale**: Reusing `validatePermissionSetCapabilities` without a change means that both write paths share one implementation of FR-013 and FR-014, with the same messages. It also checks the agent's capability lists. Decision 3 of `20261127-190555-capability-model` rejects every permission-set update that would make such a list invalid, so the check causes no unrelated rejection. The only exception is a list that became invalid through the lock gap of [zalando-incubator/agentic-identity-broker#688](https://github.com/zalando-incubator/agentic-identity-broker/issues/688). The change is then rejected, which is the safe result. If a set or capability cannot be loaded, it returns an error and nothing is stored (SR-002).

An agent from before the capability model can already hold two uncovered requirements. Repairing one of them is then still rejected, because the rules apply to the complete set. The full replacement repairs both. This follows from the accepted answer to Q2.

**Alternatives considered**: Running the full `updateCandidate` was rejected. It checks the scopes of every requirement, which Q2 excludes, and client-ID uniqueness and links, which do not change.

## R5. One scope rule, two callers (FR-012, FR-016, FR-020)

**Decision**: `ThirdpartyOAuth2ProviderService` gains `ValidateServiceRequirement(ctx, requirement)`. It and the existing `ValidateServiceRequirements` call one shared function that finds the first undefined scope. The new method returns a clean message and logs nothing. The consumer interface `agents.ServiceRequirementValidator` gains the method.

**Rationale**: The existing method logs the rejected scope and adds `(index 0)` to its message. Both conflict with FR-016 and FR-020 for the new operations, and FR-021 keeps the old behavior. A shared scope function means that a later rule, such as [zalando-incubator/agentic-identity-broker#691](https://github.com/zalando-incubator/agentic-identity-broker/issues/691), changes both paths together.

**Alternatives considered**: Calling the existing method with one element and rewriting its message was rejected. It would still log the scope, and decisions on error text are not permitted.

## R6. Service deleted during a change (FR-011)

**Decision**: Before the `UPDATE`, the adapter locks the written service's row with `FOR SHARE`, as `AgentRepository.Update` does. If the row is gone, the method returns an error that wraps `ports.ErrRequiredServiceNotFound`. The scope check of R5 wraps the same sentinel for an unknown service. The handler maps it to `404` for `PUT`, where the service is in the address, and to `400` for `POST`, where it is in the body.

**Rationale**: A full replacement returns `409` in this race. The contract has no `409` for `PUT`, and "not found" is the state that the client sees on its next request. Other services in the set cannot disappear, because deletion is refused while the agent references them. Removal locks no service.

## R7. HTTP boundary (API-001 to API-003, FR-008 to FR-011)

**Decision**: A new `admin.AgentServiceRequirementsHandler`, built in `internal/app/builder.go` and mounted next to `/{agent-id}/self-grant`. It depends on small interfaces that `agents.Service`, `thirdparty.ThirdpartyOAuth2ProviderService`, and test doubles satisfy.

- **Access boundary**: The routes inherit the existing `/api/agents` boundary — the trusted admin reverse proxy enforces administrator authentication, `OptionalPrincipalMiddleware` extracts the operator principal when present, and `/api` middleware enforces Host, cross-origin, and JSON checks — matching `AgentsHandler` and `CapabilityGroupsHandler` without adding a handler-level `401`.
- **References**: Owned by `agents.Service`, matching decision 3 of `20261211-130600-agent-self-grants-and-service-account-links`: the handler passes raw agent and service references to `agents.Service` and never probes target existence. Because `ResolveID` accepts any well-formed UUID without a lookup, `agents.Service` verifies the agent exists (`Get` for UUID, `GetByCanonicalID` for canonical ID) before resolving any service reference through `ServiceRequirementValidator.ResolveExistingServiceID` (which checks existence without decrypting secrets). Writes re-check the agent under the row lock, because it can be deleted in between. This reports a missing agent first for UUIDs and canonical IDs alike (FR-011) and lets scenario 1.5 say which of the three objects is missing. The handler reads the resolved `AgentID` from `ServiceRequirementChange` (for `201 Location`) or `ServiceRequirementError` (for rejection logging after check 2, matching `AgentGrantWriteError`).
- **Bodies**: At most 64 KiB, like the self-grant body. Unknown members are ignored, as in the full replacement, so a client can send back an object that it read, including `service_name`.
- **Body `service_id` on `PUT`**: Absent and `null` are equal. Any other value is passed to `SetServiceRequirement`, which resolves it after the path service and returns `ErrServiceReferenceMismatch` whenever it does not resolve to the path service — including when it names an unknown service (never `ports.ErrRequiredServiceNotFound`, which stays reserved for check 3; storage errors still propagate).
- **Audit context**: The handler calls `FinalizeRequestSecurityContext` before the domain call, as `UpdateAgent` does, so the audit record carries `actor`.
- **Response**: `AgentsHandler` and the new handler share one mapping function from domain to response, so the two representations cannot drift (FR-009).

- **Schemas**: The responses use the new schema `AgentServiceRequirement`, and the add request uses `ServiceRequirementAddRequest`. The existing `ServiceRequirement` declares `service_id` as a UUID, so a canonical ID fails validation, and neither existing schema permits a `null` scope list. The existing schemas do not change, because the full agent operations use them.

**Alternatives considered**: Methods on `AgentsHandler` were rejected. That file already has more than 1,000 lines, and the self-grant sub-resource set the precedent of a separate handler. Rejecting unknown members was rejected, because the full replacement accepts them and reading then writing would fail on `service_name`.

## R8. Service names and canonical IDs without decryption (SR-003, FR-009)

**Decision**: `ThirdpartyOAuth2ProviderService` gains `GetByIDsWithoutSecrets`. One query returns the display names and canonical IDs for a complete set. The new handler never calls a method that decrypts a client secret. The repository still loads the ciphertext column with the entity, as every existing read of a service does. SR-003 permits this: the secret is never decrypted, returned, or logged. The handler uses only the name and the canonical ID.

If this lookup fails, the request fails with `500` or `504`, also after a committed change. The client cannot see whether the change was stored, and without `If-Match` it cannot exclude another writer. It must read the current requirement and compare it with its intent before it repeats the request. Only without a write in between does a repeated `PUT` store nothing, and do `409` for a repeated `POST` and `404` for a repeated `DELETE` show that the first request was stored.

**Rationale**: The full agent representation decrypts each service's secret only to read its name. The new operations must not copy that. The existing agent operations are not changed here.

**Alternatives considered**: `GetWithoutSecret` for each requirement needs one query per requirement. Omitting names on failure would break FR-009.

## R9. Audit and logs (FR-019, FR-020, SR-004)

**Decision**: Extract the audit call of `persistUpdate` into one function and call it from both write paths. The targeted path passes the definition that was read under the row lock, including its account links, and the stored set. The record is written after the commit and before the write lock is released, as today.

Rejections write one `Warn` record without request values. Details are in [contracts/observability.md](contracts/observability.md).

**Rationale**: The "before" and "after" sets come from the transaction that made the change, so no concurrent change can be mixed in. The event, its message, and its field set do not change, and the existing key-set test in `tests/e2e/grant_diagnostics_test.go` still applies.

**Alternatives considered**: New event names, such as `agents.service_requirement.added`, were rejected in the issue. Consumers would have to combine two event families to follow one agent.

The record has no `operator_principal` key, although `coding-standards/LOGGING.md` section 8 requires one. The key set stays, and the standard gets a scoped exception ([contracts/observability.md](contracts/observability.md) § 1).

## R10. API version and documentation (API-004, API-005)

**Decision**: Admin API `4.4.0` becomes `4.5.0`. The operations and their schemas are additive. `docs/guides/manage-agents-and-services.md` gets one section, and `ARCHITECTURE.md` gets the endpoint list, the version entry, and one sentence in the ServiceRequirement glossary entry. If another change takes `4.5.0` first, use the next minor version.

`docs/api/` holds only end-user API documentation, so it does not change.

## R11. ADR

**Decision**: Add one ADR, `<UTC creation time>-agent-service-requirement-subresource`, in the design phase of the implementation. It records:

1. The sub-resource changes one element of the Agent aggregate. The storage stays JSONB, unlike `030-normalize-protected-resources`.
2. Scope checks apply to the written requirement only. Coverage and grantability apply to the complete resulting set. No one-step set replacement is offered.
3. The lock order (write lock, then agent row) and `FOR NO KEY UPDATE`.
4. The existing `agents.agent.updated` event is reused.

**Rationale**: From then on, two write paths differ on purpose. Without a record, a later contributor could "fix" the difference, or add a third lock order. No accepted ADR is superseded: decision 3 of `20261127-190555-capability-model` already states that writes under the lock use their own transactions and read definitions from storage.

**Alternatives considered**: Recording this only in the spec was rejected. Specs are not binding after the feature is complete.

## R12. Tests against a real race

**Decision**: Repository and concurrency tests run on embedded PostgreSQL in `internal/adapters/storage/postgres`, with the `integration` build tag. They use two adapters on one database to represent two replicas. Tests order the steps with channels and observe waiting sessions in `pg_stat_activity`, as `agent_grant_concurrency_integration_test.go` does. They do not use fixed sleeps.

The race that could break coverage is the one with a permission-set update. A capability-group update cannot uncover a requirement: the services of an existing capability are fixed, and a capability that a permission set includes cannot be removed. For this writer, the test shows only that the two changes are applied one after the other.

**Rationale**: Two adapters bypass the in-process queue of the write lock, so the database locks are tested and not only the semaphore. E2E tests cover the same promises through HTTP (scenarios 4.1 to 4.3).

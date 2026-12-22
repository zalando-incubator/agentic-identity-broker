# Tasks: Token exchange for agent-subject tokens

**Input**: Design documents from `specs/20261218-123735-agent-token-exchange/`

**Prerequisites**: [plan.md](plan.md), [spec.md](spec.md), [research.md](research.md), [data-model.md](data-model.md), [contracts/](contracts/), [quickstart.md](quickstart.md)

**Tests**: Per Constitution Principle VIII, automated tests are mandatory. Each test task comes before the implementation task it drives. Every test must have a reachable failure call (`tests/AGENTS.md`, Every Test Can Fail).

**Organization**: Tasks are grouped by user story. Story phases follow the delivery order of plan.md: User Stories 1 and 2 (broker), 5 (kept protections), 3 (gateway), 4 (rotation and sweep).

## Format: `[ID] [P?] [Story] Description`

- **[P]**: Can run in parallel (different files, no dependency on an incomplete task)
- **[Story]**: The user story of spec.md the task belongs to
- Paths are relative to the repository root. "R*n*" refers to research.md. "Rule *n*" refers to data-model.md, Decision rules.

## 🔒 Feature Scope [MANDATORY]

- Every task below cites a requirement, an acceptance scenario or a binding constraint. No task adds remediation or an improvement that the feature does not need.
- A finding outside this scope is described to the user, who decides whether to file an issue. An approved issue URL is recorded under a `Future Work` note, never as a task.
- Expanding the scope needs the user's approval and an update of spec.md and this file first.

**Approval gate**: T020 records the maintainer's decision on approval items A1–A3, D1–D3 and ADR1 of plan.md. No task after Phase 2 starts before it.

---

## Phase 0: Pre-implementation Refactoring

**Purpose**: Two extractions without behaviour change, each in its own commit ahead of the feature commits (plan.md, Design and Implementation Approach step 2).

- [X] T001 Add `id.SubjectCategory` with the constants `human` and `agent` in `internal/domain/id/subject_category.go`, make `impersonation.SubjectCategory` and its constants aliases in `internal/domain/impersonation/subject_category.go`, and document the type in `internal/domain/id/AGENTS.md` (R14; ADR `013-strongly-typed-entity-ids`)
- [X] T002 Extract `CELEvaluator.ResolveSubject` (category, principal, agent ID; detection failure as today) in `internal/domain/tokenexchange/human_subject.go` and make `ResolveHumanSubject` delegate to it and keep its rejection (R1; FR-003, SR-006)
- [X] T003 Run `just check` and `just test` and confirm that no existing test changed and all pass; commit T001 and T002 as two separate commits (Constitution, Task List Requirements, Phase 0)

**Checkpoint**: Refactoring complete, all existing tests pass unchanged

---

## Phase 1: Setup

- [X] T004 Move `specs/20261218-123735-agent-token-exchange/adrs/20261218-132438-agent-subject-token-exchange.md` to `adrs/`, and fix the links to it in `specs/20261218-123735-agent-token-exchange/plan.md` (FR-001, FR-002; Principle II)
- [X] T005 Add the ADR's row to the ADR Decision Index in `AGENTS.md` and to the ADR table in `ARCHITECTURE.md`, and mark `045-agent-subject-impersonation`, `048-authzen-delegation-pip` and `033-request-security-context-propagation` as partly superseded there (FR-001)

---

## 🔒 Phase 2: Design Preconditions (Blocking Prerequisites) [MANDATORY]

**⚠️ CRITICAL**: No implementation begins until this phase is complete and T020 records the approvals.

### Phase 2a: Domain Model & Glossary [MANDATORY]

- [X] T006 Review data-model.md against the spec's Domain Model: entities, value objects and the binding order of decision rules 1–13 (FR-004 to FR-016; Principle V)
- [X] T007 [P] Add Service Account Session, Token Source and Excess Access to the glossary in `ARCHITECTURE.md` and to the Domain Glossary in `AGENTS.md` (spec Domain Model, Glossary changes)
- [X] T008 Revise Agent-Subject Token, Subject Category, Agent Grant, UserSession, Grant Context, ExchangeResultBinding, Self-Agent Issuance, Service Account, Grant Decision, Grant Revision, Resolved Grant and PermitResolver in `ARCHITECTURE.md` and `AGENTS.md` as data-model.md, Glossary changes, lists (spec Domain Model)
- [X] T009 Document in `ARCHITECTURE.md` the agent-subject branch of the token-exchange flow, the invariants "checks before any session" and "a Service Account Session is a cache", and the extended principal-state inventory of the ADR's decision 12 (FR-002, SR-002; Principle II)

**Checkpoint**: Domain model and glossary documented

### Phase 2b: Configuration Design [MANDATORY]

- [X] T010 Confirm that no configuration key is added for the broker or the gateway and record it in the PR description (CFG-001; R21)
- [X] T011 [P] Change the description of `token_exchange.claim_extraction.agent_subject_expression` in `docs/configuration.md` and in the comments of the files under `examples/config/` that set it: a match takes the agent-subject path; keep the warning that an override must keep matching broker self tokens (CFG-002)
- [X] T012 [P] State in `docs/guides/token-exchange-gateway.md` where `subject_category` comes from for each value of the gateway's `grant_context.enabled` (CFG-003)
- [X] T013 Verify that `charts/agentic-identity-broker/` needs no change, because no parameter of a chart-managed workload changes and ExtProc keeps its own configuration path under ADR `011-extproc-standalone-binary` (Principle VII)

**Checkpoint**: Configuration descriptions updated; deployment contract verified unchanged

### Phase 2c: API Design [MANDATORY]

- [X] T014 Write contracts/enduser-api.md into `api/enduser/openapi.yaml` at version `3.1.0`: `subject_category` and `grant.version` on `GrantContext`, `subject` optional and omitted on an agent permit, the `AccessEvaluationDenial` changes and codes, `subject_category` on `TokenExchangeResponse`, the `400` description, the `403` examples and the examples `agent-permit`, `agent-denial-grant-missing`, `agent-subject-exchange`, `agent-subject-denial-ceiling` (API-001 to API-006)
- [X] T015 [P] Write contracts/admin-api.md into `api/admin/openapi.yaml` at version `4.3.0`: `service_account_sessions_removed` on `SessionSweepResult`, the operation description and the example (API-007)
- [X] T016 Run `just openapi-validate` and `just openapi-routes` and correct the documents until both pass (Principle IV)
- [X] T017 [P] Update the API version statements in `ARCHITECTURE.md` and regenerate the rendered reference under `docs/reference/api.md` and `docs/api/` (Principle IV)

**Checkpoint**: Both OpenAPI documents hold the design

### Phase 2d: PostgreSQL Schema Design [MANDATORY]

- [X] T018 Write the migration tests of contracts/migration-064.md § Tests in `tests/integration/migrations/service_account_sessions_migration_test.go` (DB-004)
- [X] T019 Create `migrations/064_service_account_sessions.up.sql` and `migrations/064_service_account_sessions.down.sql` exactly as contracts/migration-064.md states, for the fields data-model.md `Service Account Session.ServiceAccountID`, `Service Account Session.ServiceAccountVersion`, `Service Account Session.RequestedScopes` and `Service Account Session.EncryptedRefreshToken`, and document the `user_sessions` changes in the storage section of `ARCHITECTURE.md` (DB-001, DB-002; Principle IX)

**Checkpoint**: Migration and its tests exist. Existing tests that seed an agent-kind session fail from here until the seed repairs in Phase 2.7 and Phase 2.5; T054 is the first full PostgreSQL run.

### Approval gate

- [X] T020 Obtain the maintainer's decision on A1, A2, A3, D1, D2, D3 and ADR1 of plan.md § Approval Items, record the reference in the PR description, and revise the affected contract, ADR and tasks if an item is decided differently (Principles IV, X)

### Phase 2e: Frontend/Design System Review

Not applicable: the feature changes no UI (spec, Concrete Example Journeys).

### Phase 2f: E2E Acceptance Test Design [MANDATORY]

- [X] T021 Create the fixture `tests/e2e/fixtures/agent_subject_exchange.go` with the spec's shared cast, seeded through the Admin API on top of `tests/e2e/fixtures/agent_self_grant.go`, and a signer for synthetic stored JWTs with chosen `sub`, `scope` and `exp` (plan.md, Test data)
- [X] T022 [P] Add request helpers for the journeys' exchange and delegation-check calls and for obtaining self tokens by `client_credentials` and by agent-subject impersonation in `tests/e2e/helpers/agent_subject_exchange.go` (Scenarios 1.1, 1.2)
- [X] T023 [P] Write the six `It` blocks for Scenarios 1.1–1.6 in `tests/e2e/agent_subject_exchange_test.go` with the descriptions of plan.md's mapping table and a `// Scenario X.Y from specs/20261218-123735-agent-token-exchange/spec.md` comment each (Principle XIII)
- [X] T024 [P] Write the eight `It` blocks for Scenarios 2.1–2.8 in `tests/e2e/agent_subject_exchange_denial_test.go`; for 2.4, reach the state through an optional capability on a second service that the grant holds and the agent does not link; 2.7 also asserts the permit's `subject_category: agent`, the absent `subject` and `grant.version` after the rewrite (Principle XIII)
- [X] T025 [P] Write the four `It` blocks for Scenarios 4.1–4.4 in `tests/e2e/service_account_session_lifecycle_test.go`, using a stored JWT with a near `exp` and `Eventually` on the account status for 4.3 (Principle XIII)
- [X] T026 [P] Write the four `It` blocks for Scenarios 5.1–5.4 in `tests/e2e/agent_subject_exchange_isolation_test.go`, with a configured `agent_subject_expression` for 5.2 and 5.3 and a same-text human for 5.4 (Principle XIII)
- [X] T027 [P] Write the seven `It` blocks for Scenarios 3.1–3.7 in `tests/e2e/extproc/agent_subject_gateway_test.go` with a policy bundle that reads `input.context.subject_category`, reusing the bootstrap and fixtures of `tests/e2e/extproc/` (Principle XIII)
- [X] T028 Verify that the 29 `It` blocks map 1:1 to the scenarios, use `Describe` → `Context` → `It`, take their data from fixtures, and contain no `XIt`, `PIt`, `Skip()` or red-phase comment (Principle XIII)
- [X] T029 Review the four journeys of spec.md against the scenarios they name, the configuration excerpt, the HTTP exchanges and decoded JWTs, and the OpenAPI documents written in T014 and T015; correct the spec where an example disagrees with the contract (Principle XIV)

**Checkpoint**: E2E specs written before implementation. The broker specs fail on real expectations once Phase 2.7 lets them compile; the Docker-backed gateway specs may run first in CI.

### Phase 2g: Observability Design [MANDATORY IF TELEMETRY]

- [X] T030 Read `coding-standards/LOGGING.md` and `coding-standards/OPENTELEMETRY.md` and check contracts/observability.md against them: events, keys, spans, span attributes and the instrument `oauth2session.sweep.service_account_sessions_removed` with name, kind, unit, scope, attribute set and when it changes (Principle XV; FR-029)
- [X] T031 [P] Amend `coding-standards/LOGGING.md` § 8 with the rule of contracts/observability.md § 6 and state the amendment and its rationale in the PR description (D3; Principle XV)
- [X] T032 [P] Add the failure details and the recovery targets `agent_delegation` and `service_account` of contracts/observability.md § 3 to `docs/reference/token-exchange.md`, and the new span descriptions to `docs/reference/telemetry-descriptions.yaml` (FR-014, FR-015)
- [X] T033 List in the PR description each credential-handling path (stored-JWT decryption, session encryption) and each record of an agent-subject request that needs a safety test, as contracts/observability.md § 7 requires (SR-003, SR-008)

**Checkpoint**: Observability design checked against the standards

---

## Phase 2.7: Scaffold

**Purpose**: Compiling structure without rules, in its own commit(s), so that the E2E specs compile and fail on their assertions. No new typed ID, handler or route.

- [X] T034 Add `ServiceAccountID`, `ServiceAccountVersion` and `RequestedScopes` to `storage.UserSession` in `internal/domain/storage/user_session.go` (data-model.md `Service Account Session.ServiceAccountID`, `Service Account Session.ServiceAccountVersion`, `Service Account Session.RequestedScopes`)
- [X] T035 Make `SeedAgentKindSession` in `tests/e2e/fixtures/sessions.go` write `service_account_id`, `service_account_version` and `requested_scopes` from the session and `NULL` for the refresh token, and repair its callers: `tests/e2e/principal_kind_isolation_test.go` creates the service account before it seeds the session and seeds no refresh token; `tests/e2e/fixtures/agent_self_grant_test.go` asserts the new columns (DB-002; contracts/migration-064.md, Up)
- [X] T036 Define `ServiceAccountSessionRepository` and `ServiceAccountSessionSweepRepository` with `//repolint:drivenport` in `internal/ports/storage.go` as data-model.md, Ports, states (DB-003; Principle IX)
- [X] T037 [P] Add both repositories to the PostgreSQL adapter in `internal/adapters/storage/postgres/service_account_session_repository.go` with methods that return an unimplemented `StorageError`, and expose accessors in `internal/adapters/storage/postgres/adapter.go` and `internal/adapters/storage/factory.go` (Principle IX)
- [X] T038 [P] Define `TokenSource`, `ServiceAccountToken` and the empty `StoredJWTSource` in `internal/domain/oauth2session/token_source.go` and `internal/domain/oauth2session/stored_jwt_source.go` (FR-017; R8)
- [X] T039 [P] Define `ServiceAccountSessionService` with its constructor and a method that returns a not-implemented error in `internal/domain/oauth2session/service_account_session.go` (FR-015, FR-016; R7)
- [X] T040 Add `SubjectCategory` and `Account *model.ServiceAccount` to `ResolvedGrant`, `SubjectCategory`, `GrantVersion` and `ServiceAccountID` to `AuthorizationRef`, `SubjectCategory` to `TokenExchangeResponse` and `GrantContext`, `Version` to `GrantDetails`, and the consumer interfaces `AgentGrantReader` and `ServiceAccountTokenProvider` in `internal/domain/tokenexchange/` (`grant_resolver.go`, `agent_subject_grant.go`, `errors.go`, `response.go`, `evaluation.go`, `service.go`) (data-model.md, Value objects)
- [X] T041 [P] Add `SubjectCategory` to `authorization.ContextInput` in `internal/extproc/authorization/input.go` and the members `SubjectCategory`, `GrantID`, `GrantVersion` to `ExchangeResultBinding` in `internal/extproc/server/exchange_result_binding.go`, without using them (contracts/gateway.md §§ 1, 4)
- [X] T042 Add `ServiceAccountSessionsRemoved` to `SweepResult` in `internal/domain/oauth2session/sweep.go` (API-007)
- [X] T043 Wire the new repositories, `StoredJWTSource` for `jwt_bearer`, `ServiceAccountSessionService` and the resolver's readers in `internal/app/builder.go` (Principle XII)
- [X] T044 Run `just build` and compile the E2E packages (`go vet ./tests/e2e/...`); commit the scaffold separately from business logic

**Checkpoint**: Everything compiles; no rule is implemented

---

## Phase 2.5: Foundational Infrastructure

**⚠️ CRITICAL**: No user story starts before this phase is complete.

- [X] T045 [P] Write table tests for `UserSession.Validate` and `UserSession.Reusable` in `internal/domain/storage/user_session_test.go`: presence of the three fields per kind, an empty non-nil `RequestedScopes` valid on an agent row and a nil one not, no refresh token on an agent row, each reuse condition (data-model.md `Service Account Session.ServiceAccountID`, `Service Account Session.ServiceAccountVersion`, `Service Account Session.RequestedScopes`, `Service Account Session.EncryptedRefreshToken`, `Service Account Session.AccessTokenExpiresAt`; FR-016, FR-026)
- [X] T046 Implement the validation rule and `Reusable` in `internal/domain/storage/user_session.go` until T045 passes (FR-016, FR-026; data-model.md `Service Account Session.PrincipalKind`, `Service Account Session.EncryptedRefreshToken`, `Service Account Session.AccessTokenExpiresAt`)
- [X] T047 [P] Write table tests for `capability.AgentGrantStale` in `internal/domain/capability/rules_test.go`: the four conditions, a missing set or capability definition, an omitted agent capability list, a matching grant (FR-007; R4)
- [X] T048 Implement `AgentGrantStale` in `internal/domain/capability/rules.go`, reusing `EffectiveForAgent` (FR-007)
- [X] T049 [P] Write integration tests for `ServiceAccountSessionRepository` in `internal/adapters/storage/postgres/service_account_session_repository_test.go`: find, locked replace with insert and with update keeping the ID, two concurrent replacements run one after the other, a scope-less session round-trips with an empty, non-nil `RequestedScopes`, constraint violations as `StorageError` (FR-026, FR-027, DB-004; data-model.md `Service Account Session.ID`, `Service Account Session.Principal`, `Service Account Session.ServiceID`)
- [X] T050 [P] Write integration tests for `ServiceAccountSessionSweepRepository` in `internal/adapters/storage/postgres/service_account_session_sweep_repository_test.go`: order and paging, no token column selected, conditional delete won and lost (FR-028, DB-004)
- [X] T051 Implement both repositories in `internal/adapters/storage/postgres/service_account_session_repository.go` with sqlx, explicit columns, its own column list and row scanner, so that `user_session.go` and `userSessionColumns` stay unchanged, the advisory lock over kind, agent and service, and storage spans named as the neighbouring repository spans (R10; contracts/migration-064.md, Queries; contracts/observability.md § 5; data-model.md `Service Account Session.ID`, `Service Account Session.Principal`, `Service Account Session.ServiceID`)
- [X] T052 Repair the agent-kind seed in `internal/adapters/storage/postgres/principal_kind_test.go` (a service account of the session's service, the three new columns, no refresh token), then extend the reflection inventory and the same-text matrix in `internal/adapters/storage/postgres/principal_kind_test.go` to every method of the two new ports, and confirm that every human session method still ignores agent rows that carry the new columns (DB-003, FR-005, SR-007; R16)
- [X] T053 [P] Add the failure details, the two recovery targets and the category-dependent classification of contracts/observability.md § 3 to `internal/domain/tokenexchange/diagnostic.go`, with table tests in `internal/domain/tokenexchange/diagnostic_test.go` (FR-014, FR-015; R19)
- [X] T054 Run `just test-integration-postgres` and confirm that the migration tests of T018 and the repository tests pass (DB-004)

**Checkpoint**: Session record, repositories, staleness rule and diagnostics are ready

---

## Phase 3: User Story 1 - An agent reaches a company-built MCP as itself (Priority: P1) 🎯 MVP

**Goal**: An agent with a grant, a link and a ready stored-JWT account exchanges its self token for the account's stored JWT, and the delegation check permits it.

**Independent Test**: Scenarios 1.1–1.6 in `tests/e2e/agent_subject_exchange_test.go` pass.

### Tests for User Story 1 ⚠️

- [X] T055 [P] [US1] Write resolver tests with local port doubles in `internal/domain/tokenexchange/agent_subject_grant_test.go`: the permitted path through Rules 5–9, the owner is the loaded agent when `sub` differs from the agent ID, the principal text is never a lookup key, a read failure at each step is a server error, a human subject calls none of the new dependencies (FR-003 to FR-010, SR-001, SC-009)
- [X] T056 [P] [US1] Write permit tests in `internal/domain/tokenexchange/evaluation_test.go`: agent permit without `subject` and with the agent as `agent.id`, `subject_category: agent`, `grant.version`, freshness bounded by the grant's expiry; human permit changed only by `subject_category: human` (FR-013)
- [X] T057 [P] [US1] Write `StoredJWTSource` tests in `internal/domain/oauth2session/stored_jwt_source_test.go` with `testutil.NewTestEncryptionAdapter`: byte-for-byte JWT, expiry from the account, ceiling as scopes carried, wrong context fails, unsupported format or use fails (FR-018, SR-003, SR-009)
- [X] T058 [P] [US1] Write `ServiceAccountSessionService` tests in `internal/domain/oauth2session/service_account_session_test.go`: first token stored as a session, reuse when reusable, another account, another account version, other requested scopes and an expired token each replace the session in place and keep its ID, excess scopes computed, concurrent requests obtain one token, the flight key starts with the kind and holds the account, its version and the effective scopes; a request that read another link or a later account version while a flight is open does not receive that flight's token (FR-016, FR-020, FR-026, FR-027, SR-005; data-model.md `Service Account Session.Scope`, `Service Account Session.TokenType`, `Service Account Session.EncryptionContext`, `Service Account Session.PrincipalKind`, `Service Account Session.ServiceAccountVersion`, `Service Account Session.AccessTokenExpiresAt`)
- [X] T059 [P] [US1] Write exchange tests in `internal/domain/tokenexchange/service_test.go`: agent-subject response members, no `principal`, no `scope`, `expires_in` present and omitted, fail closed without a token provider; human response changed only by `subject_category: human` (FR-019; R13)
- [X] T060 [P] [US1] Write handler tests in `internal/adapters/http/enduser/oauth2_token_test.go` and `internal/adapters/http/enduser/authzen_evaluation_test.go`: rendered members, and the exact audit key sets of contracts/observability.md § 1 with no `principal`, an anonymous `actor` and no stored JWT, and the level of the exchange record (FR-029, SR-003, SR-008)

### Implementation for User Story 1

- [X] T061 [US1] Implement the branch in `GrantResolver.Resolve` in `internal/domain/tokenexchange/grant_resolver.go`: classify with `ResolveSubject`, finalize the security context with the anonymous actor and the calling peer for an agent subject, keep the human path byte for byte (FR-003, FR-004, FR-005; R1, R2, R15)
- [X] T062 [US1] Implement Rules 5–9 in `internal/domain/tokenexchange/agent_subject_grant.go` under the span `tokenexchange.resolve_agent_grant`: grant read and expiry, `AgentGrantStale`, coverage through the existing `resolveGrantCoverage`, link load, credential-free ceiling read and `CeilingContains` (FR-006 to FR-010, SR-004; R3, R5)
- [X] T063 [US1] Project the agent permit in `internal/domain/tokenexchange/evaluation.go` (no subject, category, grant version, freshness) and add `subject_category: human` to the human permit (FR-013; API-002)
- [X] T064 [P] [US1] Implement `StoredJWTSource` in `internal/domain/oauth2session/stored_jwt_source.go` and export the credential-document decoding it needs from `internal/domain/model/service_account_credential.go` (FR-018, SR-003, SR-009)
- [X] T065 [US1] Implement `ServiceAccountSessionService` in `internal/domain/oauth2session/service_account_session.go` for the permitted path: full account read, reuse or replacement in place, source call under `singleflight` with the key of R10 and `WithLockedServiceAccountSession`, encryption under the service context, the span `oauth2session.service_account_token` and the record `session.service_account.obtained` (FR-016, FR-026, FR-027; R7, R9, R10; data-model.md `Service Account Session.Scope`, `Service Account Session.EncryptedAccessToken`, `Service Account Session.TokenType`, `Service Account Session.EncryptionContext`)
- [X] T066 [US1] Route an agent-subject decision to the token provider and build the response in `internal/domain/tokenexchange/service.go` and `response.go`; add `subject_category: human` to the human response (FR-019; API-004)
- [X] T067 [US1] Render `subject_category` and `grant.version` and add the audit keys and span attributes of contracts/observability.md §§ 1 and 5, including `excess_scopes` and the level rule of § 1, in `internal/adapters/http/enduser/oauth2_token.go` and `internal/adapters/http/enduser/authzen_evaluation.go` (FR-020, FR-029)
- [X] T068 [US1] Run Scenarios 1.1–1.6 in `tests/e2e/agent_subject_exchange_test.go` and correct the implementation until they pass without a change to test logic (Principle XIII)

**Checkpoint**: An agent with valid delegation receives its account's stored JWT

---

## Phase 4: User Story 2 - An agent without valid delegation is refused, with nobody asked to consent (Priority: P1)

**Goal**: Every refusal of the agent-subject branch has one reason and no consent link, on the exchange and on the delegation check.

**Independent Test**: Scenarios 2.1–2.8 in `tests/e2e/agent_subject_exchange_denial_test.go` pass.

### Tests for User Story 2 ⚠️

- [X] T069 [P] [US2] Write one resolver test per denial of Rules 5–9 in `internal/domain/tokenexchange/agent_subject_grant_test.go`: the detail, no `error_uri`, no `scope`, the dependencies after the failing rule not called, every stale case reported as `grant_stale`, a set that becomes undeclared or missing between the staleness rule and coverage reported as `grant_stale` with no `error_uri` and no `scope`, a scope-less service passing the ceiling but still needing a link (FR-006 to FR-011)
- [X] T070 [P] [US2] Write classification tests in `internal/domain/tokenexchange/evaluation_test.go`: an agent-subject denial is a decision with an empty consent URL, a human denial keeps its URL, no status `400` for an agent subject, a dependency failure stays an error (FR-014)
- [X] T071 [P] [US2] Write exchange-time tests in `internal/domain/oauth2session/service_account_session_test.go`: account gone, ceiling repeated on the full account, unknown kind, account not ready; each without a source call and without a session read; a session's expired token is never returned for an account that is not ready (FR-010, FR-015, SR-002, SR-005; R12)
- [X] T072 [P] [US2] Write handler tests in `internal/adapters/http/enduser/oauth2_token_test.go` and `internal/adapters/http/enduser/authzen_evaluation_test.go`: each constant description of contracts/enduser-api.md § 2.2, `subject_category: agent` on the error body, no `error_uri` and `scope`, `reason_user` omitted, denial audit record with its reason, its level and no `principal` (FR-011, FR-014, FR-029)

### Implementation for User Story 2

- [X] T073 [US2] Build every denial of Rules 5–9 without `WithErrorURI` and with its detail in `internal/domain/tokenexchange/agent_subject_grant.go`, rebuild an `access_denied` error from `resolveGrantCoverage` as `grant_stale`, and keep the resolver's scope hint limited to errors that have an `error_uri` (FR-011; R6)
- [X] T074 [US2] Add the closed set of agent-subject denial details and the category-aware `classify` in `internal/domain/tokenexchange/evaluation.go`; remove the `400` mapping for `subject_category_unsupported` from the evaluation path (FR-014; API-001)
- [X] T075 [US2] Map the exchange-time conditions of T071, including the not-ready refusal before any session is considered, to their details in `internal/domain/oauth2session/service_account_session.go` and translate them to `access_denied` in `internal/domain/tokenexchange/service.go` (FR-010, FR-015; R12)
- [X] T076 [US2] Render the descriptions and the error-body member in `internal/adapters/http/enduser/oauth2_token.go`, and omit `reason_user` and add `subject_category` in `internal/adapters/http/enduser/authzen_evaluation.go` (API-003, API-004; A2)
- [X] T077 [US2] Run Scenarios 2.1–2.8 in `tests/e2e/agent_subject_exchange_denial_test.go` and correct the implementation until they pass without a change to test logic (Principle XIII)

**Checkpoint**: The exchange and the delegation check refuse alike, and no response contains a consent link

---

## Phase 5: User Story 5 - The protections around agent tokens stay in place (Priority: P1)

**Goal**: Evidence that the feature removed one rejection and nothing else.

**Independent Test**: Scenarios 5.1–5.4 in `tests/e2e/agent_subject_exchange_isolation_test.go` pass.

### Tests for User Story 5 ⚠️

- [X] T078 [P] [US5] Write the dependency allow-list test in `internal/domain/oauth2session/service_account_session_dependencies_test.go` for `ServiceAccountSessionService` and in `internal/domain/tokenexchange/agent_subject_dependencies_test.go` for the resolver's new dependencies: it fails on a human revoker, refresh-token, authorization-code, approval or ledger dependency, and for the resolver also on an encryption port or a service-account reader that returns credential columns (FR-002, FR-012, SR-004, SR-007; R16)
- [X] T079 [P] [US5] Write resolver tests in `internal/domain/tokenexchange/agent_subject_grant_test.go`: a detection failure reads no grant, link, account or session and is a server error; a detector that does not match sends a self token down the human path with human-kind reads only (FR-003, FR-005, SR-001)
- [X] T080 [P] [US5] Confirm with a test in `internal/adapters/http/middleware/approval_auth_test.go` that an agent-subject token still receives `403` before an approval is read or written and `503` on a detection failure after T002 (SR-006)

### Implementation for User Story 5

- [X] T081 [US5] Correct any dependency or call that T078–T080 show to be outside the boundary, in `internal/domain/tokenexchange/` and `internal/domain/oauth2session/` (FR-002, FR-005)
- [X] T082 [US5] Run Scenarios 5.1–5.4 in `tests/e2e/agent_subject_exchange_isolation_test.go` and correct the implementation until they pass without a change to test logic (Principle XIII)

**Checkpoint**: Approvals, detection and same-text identities behave as the spec states

---

## Phase 6: User Story 3 - The gateway decides for agents as it does for users (Priority: P1)

**Goal**: One policy bundle serves humans and agents in both gateway modes, and the gateway refuses, binds and forwards as contracts/gateway.md states.

**Independent Test**: Scenarios 3.1–3.7 in `tests/e2e/extproc/agent_subject_gateway_test.go` pass (Docker; first run may be in CI).

### Tests for User Story 3 ⚠️

- [X] T083 [P] [US3] Write parsing tests in `internal/extproc/grantcontext/client_test.go`: optional `subject_category`, an invalid value rejected, `grant.version` required for an agent, a permit without `subject` accepted only for an agent, a denial without `reason_user` accepted only for an agent, the four new allow-listed codes (contracts/gateway.md § 2; FR-021, FR-022)
- [X] T084 [P] [US3] Write policy-input tests in `internal/extproc/authorization/input_builder_shape_test.go` and `internal/extproc/server/grant_context_test.go`: the member from the permit when enabled, from the exchange response and from a cached exchange result when disabled, absent on a header-only request when disabled and with an older broker; no `principal` for an agent in both modes; every existing member unchanged (FR-021, FR-024)
- [X] T085 [P] [US3] Write response tests in `internal/extproc/server/server_test.go` for each row of contracts/gateway.md § 3: `403 access_denied` without `error_uri` and `WWW-Authenticate` for both agent-subject denials, `500` kept for other denials, nothing forwarded, no success-cache entry, approval denied by the gate for an agent, with no approval created, an exchange response with a `subject_category` other than `human` or `agent` answered with `503` and nothing forwarded (FR-021, FR-022, FR-025)
- [X] T086 [P] [US3] Write binding tests in `internal/extproc/server/exchange_result_binding_test.go`: agent binding by category, agent, scopes, grant ID and version, with an empty principal; a higher version and a new grant ID are not reused; human binding unchanged; a category mismatch between permit and exchange response fails closed (FR-023)

### Implementation for User Story 3

- [X] T087 [US3] Parse `subject_category` and `grant.version` and the agent denial, accept a permit without `subject` only for an agent, in `internal/extproc/grantcontext/context.go` and `internal/extproc/grantcontext/client.go`, and extend the allow-listed codes (FR-021, FR-022)
- [X] T088 [US3] Carry `subject_category` on `ExchangeResult` and on the cache entry in `internal/extproc/server/exchanger.go`, and parse the member from the broker's response and error body (FR-021; A2)
- [X] T089 [US3] Set `ContextInput.SubjectCategory` from the permit in `internal/extproc/server/grant_context.go` and from the exchange result in `internal/extproc/server/server.go`, never defaulting it (FR-021)
- [X] T090 [US3] Answer the two agent-subject denials with `403 access_denied` in `internal/extproc/server/server.go` and `internal/extproc/server/grant_context.go`, with the records of contracts/observability.md § 4 (FR-022)
- [X] T091 [US3] Build the agent binding from the permit and compare the new members and the category in `internal/extproc/server/grant_context.go` and `internal/extproc/server/exchange_result_binding.go` (FR-023)
- [X] T092 [US3] Confirm that an agent-subject request reaches the approval gate with an invalid identity and is denied there; correct `internal/extproc/server/server.go` only if T085 shows otherwise (FR-025; ADR `036-extproc-approval-cache-and-gate`)
- [X] T093 [US3] Run `just test-e2e-extproc` for Scenarios 3.1–3.7, or push for their first run in CI when no Docker is available, and correct the implementation until they pass (Principle XIII)

**Checkpoint**: The gateway passes the category, refuses agents without delegation and never reuses a result across grant revisions

---

## Phase 7: User Story 4 - Rotation, relinking and expiry take effect without leaving old tokens in use (Priority: P2)

**Goal**: A rotated credential, a changed link and an expired stored JWT show in the next exchange, and the sweep removes sessions whose grant or link is gone.

The reuse, replacement and not-ready rules are implemented in Phases 3 and 4. This phase adds the sweep and runs Scenarios 4.1–4.4 as their end-to-end evidence.

**Independent Test**: Scenarios 4.1–4.4 in `tests/e2e/service_account_session_lifecycle_test.go` pass.

### Tests for User Story 4 ⚠️

- [X] T094 [P] [US4] Write sweep tests in `internal/domain/oauth2session/sweep_test.go`: removal for a missing grant, an expired grant and a changed link; a stale grant keeps the session; a dry run counts only; a conditional delete lost to a concurrent replacement is not counted; the human pass and its counters unchanged (FR-028)
- [X] T095 [P] [US4] Write a handler test in `internal/adapters/http/handlers/admin/session_sweep_handler_test.go` for `service_account_sessions_removed`, and a metric test for the attribute set of `oauth2session.sweep.service_account_sessions_removed` in `internal/domain/oauth2session/sweep_test.go` (API-007; contracts/observability.md § 5)

### Implementation for User Story 4

- [X] T096 [US4] Implement the service-account pass in `internal/domain/oauth2session/sweep.go`: paging, the three removal reasons, conditional delete, the counter and the record `session.service_account.removed`, and render the count as `service_account_sessions_removed` in `internal/adapters/http/handlers/admin/session_sweep_handler.go` (FR-028, API-007; R11)
- [X] T097 [US4] Wire the sweep's new dependencies in `internal/app/builder.go` (Principle XII)
- [X] T098 [US4] Run Scenarios 4.1–4.4 in `tests/e2e/service_account_session_lifecycle_test.go` and correct the implementation until they pass without a change to test logic (Principle XIII)

**Checkpoint**: All five user stories work

---

## Phase 8: Documentation

- [X] T099 [P] Explain to MCP authors in `docs/guides/token-exchange-gateway.md` and `docs/concepts/token-exchange.md` what token arrives, that validation does not change, when the MCP can tell agents apart, that the broker adds no permission sets or workload attribution, and when a rotation reaches the MCP (FR-030)
- [X] T100 [P] Describe `subject_category`, the agent-subject denials with their reasons, the difference between the delegation check and the exchange for an account that is not ready, and that agents never obtain human approval, in `docs/guides/token-exchange-gateway.md`, `docs/guides/agentgateway-token-exchange.md`, `docs/concepts/delegation-and-consent.md` and `docs/reference/extproc-token-cache.md` (FR-031)
- [X] T101 [P] Replace the statements that issue #473 must add request-time enforcement in `docs/guides/manage-agents-and-services.md` with a description of that enforcement and of `service_account_sessions_removed` (FR-031)
- [X] T102 [P] Add the new terms to `docs/concepts/glossary.md` (Principle V)
- [X] T103 Replace the "#473 must" and "future #473" obligations in `ARCHITECTURE.md`, in the Domain Glossary of `AGENTS.md` and in the ADR Decision Index rows of `048-authzen-delegation-pip` and `20261211-130600-agent-self-grants-and-service-account-links` with the implemented behaviour (Principle II)
- [X] T104 Run `just telemetry-doc` and commit `docs/reference/telemetry.md` (root `AGENTS.md`, Development Workflow)

---

## 🔒 Phase N: Constitution Compliance Verification [MANDATORY COMPLIANCE SECTION]

### Design Phase Verification [MANDATORY]

- [X] T105 Verify that every task traces to a requirement, a scenario or a binding constraint (Feature Scope & Deferred Findings)
- [X] T106 Verify that the glossary in `ARCHITECTURE.md` and `AGENTS.md` holds the three new and twelve revised terms (Principle V)
- [X] T107 Verify that no configuration key was added and that `docs/configuration.md` and `examples/config/` carry the changed descriptions (Principle VII)
- [X] T108 Verify that `examples/config/README.md` needs no new reference, because no example file was added (Principle VII)
- [X] T109 Verify that both OpenAPI documents hold the design at `3.1.0` and `4.3.0` (Principles IV, X)
- [X] T110 Verify that the PR description references the maintainer's confirmation of A1–A3 (Principle X)
- [X] T111 Verify that migration `064` is the only schema change and is documented (Principle IX)
- [X] T112 Verify that spec.md's journeys link to their scenarios and agree with the OpenAPI documents, including decoded JWT claims (Principle XIV)
- [X] T113 Verify that all 29 scenarios have an E2E spec with realistic expectations and no `XIt`, `PIt`, `Skip()` or red-phase comment (Principle XIII)
- [X] T114 Verify that every new log event, span, span attribute and the new instrument is in contracts/observability.md (Principle XV)

### Implementation Phase Verification [MANDATORY]

**Feature Scope**:
- [X] T115 Verify that no unrelated remediation was added and that approved issue URLs appear only under Future Work (Feature Scope & Deferred Findings)

**API & Documentation** (Principles IV, X):
- [X] T116 [P] Verify that the handlers match the OpenAPI documents exactly, including the examples; run `just openapi-validate` and `just openapi-routes`
- [X] T117 [P] Verify that the rendered API reference under `docs/reference/api.md` and `docs/api/` matches the documents

**Architecture & Documentation** (Principle II):
- [X] T118 Verify that `ARCHITECTURE.md` describes the branch, the inventory, the storage change and the sweep
- [X] T119 [P] Verify that the ADR in `adrs/` has status Accepted and agrees with the implementation; revise it in this PR where they differ

**Configuration** (Principle VII):
- [X] T120 [P] Verify that the broker and ExtProc read no new setting outside their configuration systems
- [X] T121 Verify that the Helm chart is unchanged and that this is correct

**Database & Persistence** (Principle IX):
- [X] T122 [P] Verify the migration's number, naming, atomicity and explicit columns
- [X] T123 [P] Verify that apply, rollback and re-apply are tested on PostgreSQL
- [X] T124 [P] Verify that both new repositories are tested on PostgreSQL with the production migrations, and that the isolation inventory covers every new method
- [X] T125 Verify that domain services use the focused ports and that domain and HTTP unit tests use focused port doubles
- [X] T126 Verify that the adapter follows `docs/STORAGE_EXTENSION_GUIDE.md`

**Security** (Principles I, III):
- [X] T127 Verify that every step of the agent-subject branch fails closed and that no setting weakens a check (SR-001, SR-002)
- [X] T128 [P] Verify that no cryptography was added outside `ports.EncryptionPort` (SR-009)
- [X] T129 [P] Verify that every permit, exchange and denial for an agent subject is logged as contracts/observability.md states (SR-008)

**Coding Standards** (Principle XV):
- [X] T130 Verify the new and changed log calls, spans and the instrument against the review checklists of `coding-standards/LOGGING.md` and `coding-standards/OPENTELEMETRY.md`
- [X] T131 Verify that the required tests exist: stored JWT absent from logs and spans, exact key sets, no `principal` and no agent UUID under `actor` for agent subjects, the metric's attribute set
- [X] T132 Verify that no lint or standard check was disabled and that the only deviation is covered by the LOGGING.md § 8 amendment

**Architecture Patterns** (Principle VI):
- [X] T133 Verify that handlers contain no decision logic and reach storage only through domain services

**Testing** (Principle VIII):
- [X] T134 Verify that tests were written before the code they drive and changed minimally afterwards
- [X] T135 Verify that unit and integration tests cover every decision rule, reuse condition and repository method
- [X] T136 Verify that no Bash script validates code correctness

**E2E Acceptance Testing** (Principle XIII):
- [X] T137 Verify that each `It` maps to exactly one scenario and names it in a comment
- [X] T138 Verify that the E2E specs changed only in fixtures during implementation
- [X] T139 Verify the structure `Describe` → `Context` → `It` and the patterns of `tests/e2e/README.md`
- [X] T140 Run `just test-e2e-backend` and `just test-e2e-extproc`; all specs pass
- [ ] T141 Run `just verify` as the full gate of `CONTRIBUTING.md`

---

## Dependencies & Execution Order

### Phase Dependencies

- **Phase 0** → **Phase 1** → **Phase 2** (2a, 2b, 2c, 2d, 2g in parallel; 2f after 2c; T020 after 2c, 2d and T031) → **Phase 2.7** → **Phase 2.5** → story phases → **Phase 8** → **Phase N**.
- T020 blocks Phase 2.7 and everything after it.

### User Story Dependencies

- **US1 (Phase 3)**: after Phase 2.5. No dependency on another story.
- **US2 (Phase 4)**: after US1. Its denials are the failing side of the rules US1 implements, and it shares their files.
- **US5 (Phase 5)**: after US1 and US2; it needs the path to exist to show what the path does not touch.
- **US3 (Phase 6)**: after US1 and US2 for the broker contract. Its unit tests and implementation touch only `internal/extproc/` and can proceed in parallel with US5 and US4.
- **US4 (Phase 7)**: after US1. Independent of US3 and US5.

### Within Each User Story

- Tests before the implementation they drive.
- Domain before handlers; handlers before the story's E2E run.

### Parallel Opportunities

- Phase 2: T007, T011, T012, T015, T017, T031, T032 with each other; T023–T027 with each other after T021–T022.
- Phase 2.7: T037, T038, T039, T041.
- Phase 2.5: T045, T047, T049, T050, T053.
- Each story's test tasks marked [P].
- After US2: US5, US3 and US4 by different people.

---

## Parallel Example: User Story 1

```bash
# Tests first, together:
Task: "Resolver tests in internal/domain/tokenexchange/agent_subject_grant_test.go"                  # T055
Task: "Permit tests in internal/domain/tokenexchange/evaluation_test.go"                             # T056
Task: "StoredJWTSource tests in internal/domain/oauth2session/stored_jwt_source_test.go"             # T057
Task: "Session service tests in internal/domain/oauth2session/service_account_session_test.go"       # T058

# Then, in parallel with the resolver work (T061–T063):
Task: "Implement StoredJWTSource in internal/domain/oauth2session/stored_jwt_source.go"              # T064
```

---

## Implementation Strategy

### MVP First

1. Phases 0, 1, 2 (with the approvals of T020), 2.7 and 2.5.
2. Phase 3 (US1) and Phase 4 (US2) together. US1 alone hands out tokens; US2 is the control that makes that safe, so the two are one deliverable.
3. **Stop and validate**: Scenarios 1.1–1.6 and 2.1–2.8.

### Incremental Delivery

4. Phase 5 (US5): the evidence a security reviewer needs before the path is used.
5. Phase 6 (US3): the gateway.
6. Phase 7 (US4): rotation, relink, expiry and sweep.
7. Phase 8 and Phase N.

The feature merges as one PR: Phase 0 and Phase 2.7 are separate commits inside it.

---

## Notes

- [P] tasks touch different files and do not depend on an incomplete task.
- Commit after each task or logical group, with a DCO sign-off.
- After a Go change under `internal/` or `cmd/`, run `just check` and the smallest matching test command.
- The Docker-backed gateway specs may have their first run in CI.

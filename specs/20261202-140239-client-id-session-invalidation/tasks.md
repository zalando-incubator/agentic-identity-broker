---

description: "Task list for Invalidate Sessions After a Service Client-ID Change"
---

# Tasks: Invalidate Sessions After a Service Client-ID Change

**Input**: Design documents from `specs/20261202-140239-client-id-session-invalidation/`

**Prerequisites**: [plan.md](plan.md), [spec.md](spec.md), [research.md](research.md),
[data-model.md](data-model.md), [contracts/](contracts/), [quickstart.md](quickstart.md)

**Tests**: Per Constitution Principle VIII, automated tests are mandatory. In each phase, the test
tasks come before the implementation tasks that make them pass.

**Organization**: Tasks are grouped by user story. US1 and US2 are both P1. US3 (P2) depends on the
invalidation that US1 or US2 produces.

## Format: `[ID] [P?] [Story] Description`

- **[P]**: Can run in parallel (different files, no dependency on an incomplete task)
- **[Story]**: User story of the task (US1, US2, US3)
- Field citations such as `data-model.md` `UserSession.ClientIDInvalidatedAt` point to the canonical
  definition. Tasks do not repeat those constraints.
- Task IDs are stable references from `plan.md` and review threads. Gaps (T002, T006, T008, T032,
  T043, T046, T052, T054, T061, T104) are removed tasks, and suffixed IDs (for example T035a) are
  inserted tasks. Do not renumber.
- PostgreSQL-backed runs (integration and E2E) use embedded PostgreSQL without Docker
  (`adrs/20261210-160625-embedded-postgres-test-servers.md`). Run `just postgres-prefetch` once with
  network access. When the caller is `root`, set `TEST_POSTGRES_RUN_AS` to a non-root account
  (`tests/integration/storage/README.md`). A PostgreSQL start failure is a test failure: never skip
  a PostgreSQL-backed run or defer it to CI.

## 🔒 Feature Scope [MANDATORY]

- Every task cites an approved requirement (FR, API, DB, SR), an acceptance scenario (USx.y), or a
  binding constraint (constitution principle, accepted ADR, coding standard).
- If a finding blocks safe or compliant delivery, include only the minimum necessary correction. For
  unrelated findings, ask the user before filing an issue. Record only user-approved issue URLs in a
  non-checkbox `Future Work` note, never as feature tasks.
- Expanding feature scope requires explicit user approval and updates to `spec.md` and `tasks.md`
  before implementation.

---

## Phase 0: Pre-implementation Refactoring

**Purpose**: Let the new provider method share the existing update transaction (plan, Phase 0;
`contracts/ports.md` §1). No behavior change.

**📝 REVIEW DISCIPLINE**: Commit this phase separately, ahead of the feature commits.

- [X] T001 Extract the body of `PostgresThirdpartyOAuth2ProviderRepository.Update` into one private implementation that `Update` calls, with no behavior change, in `internal/adapters/storage/postgres/thirdparty_provider.go` (Principle IX; `contracts/ports.md` §1)
- [X] T003 Run `just check`, `just postgres-prefetch`, and `go test -count=1 -tags=integration ./internal/adapters/storage/postgres/... ./tests/integration/storage/infra/...` on embedded PostgreSQL (see Format: PostgreSQL-backed runs). All existing tests pass unchanged. Commit as a refactoring commit (Principle IX; `adrs/20261210-160625-embedded-postgres-test-servers.md`)

**Checkpoint**: Refactoring committed, existing tests green, no behavior change

---

## Phase 1: Setup

**Purpose**: Load the binding context and confirm the identifiers the design depends on

- [X] T004 Read `internal/AGENTS.md`, `internal/domain/AGENTS.md`, `internal/ports/AGENTS.md`, `internal/adapters/AGENTS.md`, `tests/e2e/AGENTS.md`, `tests/e2e/frontend/AGENTS.md`, `tests/integration/AGENTS.md`, `coding-standards/LOGGING.md`, `coding-standards/OPENTELEMETRY.md`, and accepted ADRs `041-oauth2-client-secret-file-overrides`, `044-service-specific-session-recovery-url`, `20261106-141214-service-session-recovery-return`, `046-observed-refresh-token-rejection`, `038-proactive-token-refresh`, and `20261204-150000-postgres-only-storage` (plan, Phase 1; Principles II, XV)
- [X] T005 Confirm that migration numbers `062` and `063` are still unused in `migrations/` on `main` and in open pull requests (`054` is retired by `adrs/20261127-190555-capability-model.md`; `055`–`057` are the capability migrations, `058` is the capability metadata migration of `adrs/20261211-142229-capability-object-metadata.md`, and `059`–`061` are the migrations of `adrs/20261211-130600-agent-self-grants-and-service-account-links.md`). If either is taken, update the numbers in `data-model.md` §5, `plan.md`, `research.md`, `contracts/session-invalidation.md`, `quickstart.md`, this `tasks.md`, and the new ADR (once T007 writes it) before T017 (DB-001)

---

## 🔒 Phase 2: Design Preconditions (Blocking Prerequisites) [MANDATORY]

**Purpose**: Complete domain, configuration, API, database, spec-journey, E2E, and observability
design before implementation

**⚠️ CRITICAL**: No production code change (Phase 2.5 onward) starts until this phase is complete.
T013 (API confirmation) is the one open blocking item.

### Phase 2a: Domain Model & Glossary [MANDATORY]

**Constitution Reference**: Principles II, V

- [X] T007 Write `adrs/<UTC creation stamp>-client-id-session-invalidation.md` with status Accepted (same-PR acceptance, Principle II). Cover the content listed in `research.md` §11: client-ID recording for every supported kind/source pair (the full client ID alone sealed in authorization state for the kinds sealed today, a fixed-size SHA-256 digest for the others, and the client ID of the successful exchange recorded), the Client Identity Epoch, the change history, rules (a)–(b) of `data-model.md` §3, the check before release, the persisted invalidation at use, the `client_id_invalidated` detail and `usabilityFromError` mapping, the deployment consequence (including `062` `NOWAIT` schema migration and `063` UP durable marking, taking full effect once every pod runs the new release), the rolling-upgrade operator constraint and the reconnect-through-an-old-pod consequence, the quiesced rollback order with image-only rollback unsupported (`research.md` §6), the per-replica file cutover and the service-binding guard on persisted writes (`research.md` §5), the flight-result binding (`research.md` §8), the `062` DOWN deletion of invalidated sessions (noting that after DOWN the previous binary shows those services as not connected), the End-User API 3.0.0 breaking-change rationale and Admin API 4.2.1 patch rationale (`research.md` §12), and the rejected bulk-update design (`research.md` §13). Mark it as superseding the affected parts of `041-oauth2-client-secret-file-overrides` and `046-observed-refresh-token-rejection` (`RequiresReauthentication` and `CanRefresh` definitions) without amending either ADR in place (FR-001–FR-010; spec Assumptions, ADR dependency)
- [X] T009 Add the new ADR, by full file stem, to the ADR table in `ARCHITECTURE.md` §10 and to the ADR Decision Index in the root `AGENTS.md` (Principle II; AGENTS.md ADR naming rule)
- [X] T010 Add **Established Client ID**, **Client Identity Epoch**, and **Client-ID Invalidation** from `data-model.md` §4 to `ARCHITECTURE.md` §12 and to the root `AGENTS.md` Domain Glossary, rewrite the existing **Client-identity association** glossary entry in `ARCHITECTURE.md` §12 and its §3 concept table row in terms of **Established Client ID**, every service kind, and the release check, and add Client-ID Invalidation as a cause in the existing **Session Usability** entry where that entry lists unusable states (Principle V)
- [X] T011 Update `ARCHITECTURE.md` §3 (the **Refresh rejection and reauthentication** bullet under §3.1 **Service Integration**, to include client-ID invalidation; and the **Implemented credential sources and operation boundaries** block, including "The three operation boundaries" table and its identity paragraphs: every kind records identity, token release is a fourth check point, and missing identity is invalidated on change), §4 Data Stores (`thirdparty_oauth2_services.client_identity_epoch`, the append-only `service_client_identity_changes` table, and the two new `user_sessions` columns, with the rule that session reads derive the invalidation and no Admin write touches session rows), and §5 External Integrations / APIs (add the **End-User API 3.0.0** breaking-change entry following the **End-User API 2.0.0** precedent) (`data-model.md` §5; Principles II, X)

**Checkpoint**: ADR accepted in the branch, glossary and architecture updated

### Phase 2b: Configuration Design [MANDATORY]

**Constitution Reference**: Principle VII

- [X] T012 Confirm that the feature adds no configuration parameter: `internal/ports/config.go`, `examples/config/`, `examples/config/README.md`, Helm values and templates under `charts/agentic-identity-broker/`, and ExtProc configuration stay unchanged, and `third_party_oauth2.credential_files` keeps its schema. Record the confirmation in the PR description (spec, Configuration Requirements; SR-001)

**Checkpoint**: No configuration change; the `docs/configuration.md` statement is T083

### Phase 2c: API Design [MANDATORY]

**Constitution Reference**: Principles IV, X

- [X] T013 Confirm `contracts/openapi-descriptions.md` (wording, End-User `2.5.0 → 3.0.0` major bump covering both changed released behaviors, and Admin `4.2.0 → 4.2.1` patch bump, which must weigh the sweep selection and count changes in the version note of `contracts/openapi-descriptions.md` §2) with the PR maintainer and record who confirmed and where in the `plan.md` Precondition status table. **Blocking for T014, T015, and Phase 2.5 onward** (API-001, API-002; Principle X)
- [X] T014 [P] Append the 3.0.0 breaking-change note to `info.description`, replace `components.schemas.UserSessionSummary.properties.requires_reauthentication.description`, replace `paths./api/third-party/{serviceId}/session/refresh.post.responses.409.description` (preserving `refresh_rejected` alongside the updated `refresh_unavailable` text), and raise `info.version` to `3.0.0` in `api/enduser/openapi.yaml`, exactly as confirmed in T013 (API-001)
- [X] T015 [P] Append the "Effect on user sessions" paragraph to `PUT /api/services/{service-id}`, update the `POST /api/sessions/sweep` **Selection**, **Processing**, and **Dry run** paragraphs and the response `skipped` and `failed` field descriptions for client-ID invalidation (`contracts/openapi-descriptions.md` §2), and raise `info.version` to `4.2.1` in `api/admin/openapi.yaml`, exactly as confirmed in T013 (API-002)

**Checkpoint**: API versions and descriptions confirmed and published (End-User 3.0.0, Admin 4.2.1); no response shape change (API-001–API-003)

### Phase 2d: Database Design [MANDATORY]

**Constitution Reference**: Principle IX

- [X] T016 Write `tests/integration/migrations/client_identity_epoch_migration_test.go` with the `integration` build tag, using the production migration chain in `tests/integration/migrations/framework.go`. Cover `062` and `063` UP, DOWN, UP. Assert the column and table definitions of `data-model.md` `ThirdpartyOAuth2ProviderEntity.ClientIdentityEpoch`, `ClientIdentityChange.Epoch`, `ClientIdentityChange.ClientID`, `ClientIdentityChange.ChangedAt`, `UserSession.ClientIdentityEpoch`, and `UserSession.ClientIDInvalidatedAt`, including the history primary key and `ON DELETE CASCADE`. Assert that UP infers no client ID for existing sessions (DB-002), that `063` UP sets `client_id_invalidated_at` on pre-existing stored-service sessions whose `upstream_client_id` already differs from `svc.client_id` (FR-010) and is idempotent on re-run, that `063` DOWN leaves `client_id_invalidated_at` intact, that `062` DOWN deletes sessions with a persisted invalidation or a derived (superseded) invalidation, and that `062` DOWN keeps an existing refresh rejection on a remaining session unchanged. Cover the lock retry: `062` UP succeeds when another transaction holds a `user_sessions` row lock for less than the retry budget and then commits, and fails with `lock_not_available`, leaving the `058` schema unchanged, when the lock outlasts the budget. Cover the quiesced rollback: after `063` DOWN and `062` DOWN, a history-only invalidation and a file marker, each on a session with an unexpired access token, are deleted, so the previous release cannot release either token, and no remaining session gains a `refresh_token_expires_at` (DB-001, FR-010; `research.md` §6; `data-model.md` §5)
- [X] T017 Create `migrations/062_client_identity_epoch.{up,down}.sql` (schema DDL after the bounded `LOCK TABLE thirdparty_oauth2_services, user_sessions IN ACCESS EXCLUSIVE MODE NOWAIT` retry loop under `SET LOCAL statement_timeout = '15s'`, exactly as in `data-model.md` §5, plus the `062` DOWN deletion using the superseded expression from `data-model.md` §3 with explicit columns only) and `migrations/063_mark_mismatched_stored_sessions.{up,down}.sql` (the UP `UPDATE` marking pre-existing mismatched stored-service sessions and intentional no-op DOWN) from `data-model.md` §5. Each direction of both migrations is atomic (no `-- migrate:no-transaction`) (DB-001, DB-002; Principle IX; AGENTS.md Explicit SQL columns)

**Checkpoint**: Migration and its test exist; the test fails before T017 and passes after it on embedded PostgreSQL (`just test-integration-postgres`)

### Phase 2e: Frontend/Design System Review [MANDATORY IF FRONTEND]

**Constitution Reference**: Principle XI

- [X] T018 Confirm that `web/` needs no change: the existing "Login required" badge, "Log in to reconnect" hint, Login, and Terminate actions in `web/src/components/sessions/SessionCard.tsx` render from `requires_reauthentication`. `tests/e2e/pages/sessions_page.go` already exposes Login actions and lacks a card-scoped status-badge accessor, which T024 adds (spec, Frontend/Design System Requirements; FR-011; US3.3)

**Checkpoint**: No UI change; page-object needs known

### Phase 2f: E2E Acceptance Test Design [MANDATORY]

**Constitution Reference**: Principles XIII, XIV

- [X] T019 Review Journey 1 and Journey 2 in `spec.md` against `contracts/session-invalidation.md` §1–§4: the Admin `PUT`, the `400 invalid_grant` body and `error_uri`, the session-list fields, the authorize redirect, the credential-file configuration excerpt, and the links to US1.1, US2.1, US2.2, US3.1, and US3.3. Confirm that both Wireloom sources have rendered SVGs in `wireframes/` (`just render-wireframes specs/20261202-140239-client-id-session-invalidation/spec.md`). No JWT claims apply. Fix any mismatch in `spec.md` (Principle XIV)
- [X] T020 Add E2E helpers in `tests/e2e/client_id_session_invalidation_helpers_test.go` that seed, through the production repositories of the bootstrapped server, (1) a session with no Established Client ID on a stored or filesystem service (US1.4, US2.5) and (2) the reachable US1.7 setup (two sessions established with A and one session established with B under a `filesystem` credential source before an Admin `filesystem` → `stored` update to B). Reuse the credential-file helpers of `tests/e2e/oauth2_secret_file_rotation_test.go`, the CIMD fixtures of the `cimd_*` suites, the mock OAuth2 provider request counter, the buffered JSON logger, the span recorder, and the metric reader. No test-only production API (AGENTS.md Code Style; plan, Test data)
- [X] T021 Write the US1 `It()` blocks US1.1–US1.8 in `tests/e2e/client_id_session_invalidation_test.go` with label `client-id-session-invalidation` and the story label `US1` on its `Context`, the canonical `It()` names from the `plan.md` E2E table, and a `// Scenario USx.y from specs/20261202-140239-client-id-session-invalidation/spec.md` comment on each. Assert the status, `error`, service-page `error_uri` and `scope` (`adrs/20261106-141214-service-session-recovery-return.md`), and diagnostic values of `contracts/session-invalidation.md` §3; the absence of the stored access token; zero provider refresh requests and `409 refresh_unavailable` from `POST /api/third-party/{serviceId}/session/refresh` on an invalidated session (US1.2); every row of contract §1 that a scenario names (US1.3, US1.5, US1.6); and `requires_reauthentication: true` after the revert (US1.8). US1.1 also asserts that no access token, refresh token, or client secret appears in any signal, and no Established Client ID appears in token-request logs, span attributes, metric attributes, or signals added by this feature (the existing Admin `oauth2 service updated` log is allowed) (SR-003; `contracts/observability.md` §4)
- [X] T022 Write the US2 `It()` blocks US2.1–US2.5 in `tests/e2e/client_id_session_invalidation_test.go` under the same rules as T021, with the story label `US2`. US2.1 and US2.3 assert the `session.oauth2.credential_source_failed` record with `operation=token_release` and its `reason`, and the absence of tokens, secrets, file paths, file contents, Established Client IDs, Client Identity Epochs, and `client_id_invalidated_at` in every signal and token-request response. US2.2 asserts that the session-list entry carries no `client_identity_epoch`, `client_id_invalidated_at`, or Established Client ID. US2.3 asserts `500 server_error` without `error_uri` and an unchanged session. US2.4 asserts token release, then a refresh that uses the new secret (FR-005–FR-007, SR-003, SC-002; `contracts/observability.md` §2, §4; `contracts/session-invalidation.md` §6)
- [X] T023 Write the US3 `It()` blocks US3.1, US3.2, US3.4, and US3.5 in `tests/e2e/client_id_session_invalidation_test.go` under the same rules as T021, with the story label `US3`. US3.1 follows the recovery `error_uri`, completes the mock-provider authorization with client ID B, and asserts a successful next exchange. US3.2 asserts the second service's exchange and an unchanged grant. US3.4 asserts the `consent_included_session_unusable` or `consent_mandatory_session_unusable` denial with the agent consent URL and the consent listing that shows the service as not connected. US3.5 asserts deletion (FR-012–FR-014, SC-003, SC-004)
- [X] T024 [P] Write the US3.3 Playwright test `should show Login required for an invalidated session and start provider authorization on Login` in `tests/e2e/frontend/client_id_invalidation_test.go`, adding a card-scoped status-badge method in `tests/e2e/pages/sessions_page.go` alongside its existing Login actions. Capture `sessions_client_id_invalidated_login_required.png` via the existing screenshot helper (written to `tests/e2e/frontend/coverage/screenshots/` when `E2E_CAPTURE_SCREENSHOTS=true`) (US3.3; FR-011, SC-003; Principle XIII)
- [X] T025 Run `just web-build` (so `web/dist` exists for server bootstrap per `tests/e2e/AGENTS.md`) and `just postgres-prefetch`, then `ginkgo -v --label-filter="client-id-session-invalidation && !docker" ./tests/e2e/` and the US3.3 frontend spec on embedded PostgreSQL (see Format: PostgreSQL-backed runs). Confirm that every `It()` compiles and fails on a concrete expectation, with no `XIt`, `PIt`, `Skip()`, placeholder assertion, or red-phase comment (Principle XIII; `adrs/20261210-160625-embedded-postgres-test-servers.md`)

**Checkpoint**: Journeys reviewed; 17 backend and 1 browser scenario written and failing semantically

### Phase 2g: Observability Design [MANDATORY IF TELEMETRY]

**Constitution Reference**: Principle XV

- [X] T026 Check `contracts/observability.md` against `coding-standards/LOGGING.md` and `coding-standards/OPENTELEMETRY.md`: no new event, span, metric instrument, attribute key, or attribute namespace (so `OPENTELEMETRY.md` §4.1 does not change); two new values of existing closed sets (`failure_detail=client_id_invalidated`, `operation=token_release`). Confirm that the credential-handling paths needing absence assertions are the ones in T021 and T022 (FR-015, SR-003; `LOGGING.md` §9, `OPENTELEMETRY.md` §7)

**Checkpoint**: Observability design checked; no new instrument, so no new contract entry

---

## Phase 2.5: Foundational Infrastructure

**Purpose**: The service epoch and history, the session fields, the derived rule, its SQL
projection, the new error detail, and the release check before decryption. US1 and US2 both depend
on them.

**⚠️ CRITICAL**: No user-story work starts until this phase is complete.

### Tests for the foundation (write first) ⚠️

> **Red-phase compile note (Principle VIII)**: Add minimal compiling signatures/stubs for new symbols referenced by T027–T036 (`EffectiveClientIDChange`, `ClientIdentitySuperseded`, `DetailClientIDInvalidated`, `GetValidAccessTokenForService`, `GetWithoutSecret`) so every test compiles and fails semantically before full implementation in T037–T049.

- [X] T027 [P] Add the `EffectiveClientIDChange` table test for every row of `data-model.md` §1 and `contracts/session-invalidation.md` §1 (stored A→B, repeated A, `static`↔`cimd` with differing derived CIMD client IDs, `static`→`cimd` where the static `client_id` already equals the derived CIMD URL returning `false`, filesystem→stored, stored→filesystem, filesystem→filesystem, and secret, icon, scope, metadata, protected-resource, and discovery-status changes) in `internal/domain/model/thirdparty_oauth2_provider_test.go` (FR-002–FR-004)
- [X] T028 [P] Add the `ClientIdentitySuperseded` table test for rules (a)–(b) and worked cases S1–S5 of `data-model.md` §3, including legacy sessions on unmarked and previously transitioned stored services (not superseded at release until a client-ID change writes a history row), in a new `internal/domain/storage/client_identity_test.go` (FR-002, FR-003, FR-010; US1.4, US1.7, US1.8)
- [X] T029 [P] Extend `internal/domain/storage/user_session_usability_test.go` with `ClientIDInvalidated()`, `RequiresReauthentication()`, `CanRefresh()`, the package `storage.RequiresReauthentication` with its new `clientIDInvalidated` parameter, and `NewUserSessionSummary` (`requires_reauthentication: true`, `is_expired: true`, unchanged `access_token_expired`) for superseded, persisted-invalidated, and combined states. Also assert that `json.Marshal` of a `UserSession` with every new field and `UpstreamClientID` set emits none of them (FR-008, FR-011, SR-003; `data-model.md` §2)
- [X] T030 [P] Add tests that `oauth2session.DetailClientIDInvalidated` has kind `session` and that its error joins `ErrClientIDInvalidated`, `ErrReauthenticationRequired`, and `ErrRefreshNotAvailable` in `internal/domain/oauth2session/errors_test.go` (FR-009; `contracts/ports.md` §4)
- [X] T031 [P] Add tests that `client_id_invalidated` maps to `credential_identity_changed`, outcome `reauth_required`, recovery `reauthenticate` targeting `provider_session`, with the `044-service-specific-session-recovery-url` / `20261106-141214-service-session-recovery-return` service-page `error_uri` and `scope`, in `internal/domain/tokenexchange/service_diagnostic_test.go` (FR-009; `contracts/session-invalidation.md` §3)
- [X] T033 [P] Add the parity test in a new `tests/integration/storage/infra/client_identity_parity_test.go`: one case table (rules (a)–(b), worked cases S1–S5, legacy sessions, filesystem services) runs through `storage.ClientIdentitySuperseded` and through the PostgreSQL superseded expression, and both match the expected value (plan, Security Design "Go rule and SQL projection diverge"; FR-002, FR-010)
- [X] T034 [P] Add PostgreSQL projection and lock tests in a new `tests/integration/storage/infra/client_identity_session_test.go`: `FindByPrincipalAndService`, `ListSummariesByPrincipal`, `ListActiveServiceIDsByPrincipal`, `ListActiveByPrincipal`, `ListExpiringSessions`, and `CountSessionsByExpiry` (`refresh_usable=false`) with superseded and persisted-invalidated rows; a locked session read (`WithLockedSession`) does not lock the service row and fills `LockedService` from its post-lock statement; a `WithLockedSession` call that waits behind another transaction holding the session row `FOR UPDATE`, while another transaction commits a client-ID change (service epoch increment and history row written with plain SQL, as elsewhere in this task), receives `ClientIdentitySuperseded == true` in its callback, and its refresh callback sends no provider request (SC-005); insert, upsert, and `CreateIfAbsent` store the epoch and a `NULL` invalidation; the locked write follows invariant 2. Seed history rows with plain SQL in the test (FR-008, FR-011, FR-012; `data-model.md` §3 invariants 2, 4, 5)
- [X] T035 [P] Add release-check tests in `internal/domain/oauth2session/service_usability_test.go` and `GetWithoutSecret` guard tests in `internal/domain/thirdparty/service_test.go`: `GetWithoutSecret` returns the entity without calling `decryptSecret` and returns `ErrProviderConfiguration` on nil entity or ID mismatch; `GetValidAccessTokenForService` returns `client_id_invalidated` for a superseded, persisted-invalidated, or combined `RefreshRejected` + `ClientIDInvalidated` session (checking invalidation before `RefreshRejected`) without calling `DecryptAccessToken` and without a provider request; `GetValidAccessToken(ctx, principal, serviceID)` reads the session first (returning `session_missing` when the principal has no session even if the service entity cannot be read), then reads the service via `GetWithoutSecret` without client-secret decryption, so when a stored service's client secret cannot be decrypted, a missing session stays missing, an invalidated session stays `client_id_invalidated`, and a valid unexpired access token still releases (FR-008, FR-009, SR-004; `contracts/session-invalidation.md` §2 steps 1–2; `contracts/ports.md` §3, §4)
- [X] T035a Add tests that `usabilityFromError` maps `DetailClientIDInvalidated` to `UsabilityUnusableDefinitive` and that `ServiceSessionSnapshot` maps a filesystem `ReadClientID` failure to `UsabilityUnverifiableTransient` in `internal/domain/oauth2session/service_usability_test.go`, and add unit cases for a selected Virtual Service Scope with an invalidated session (definitive denial) and an unreadable client-ID file (transient failure: `temporarily_unavailable` in browser authorization, `server_error` in impersonation, and `500 server_error` in server-mode refresh) in `internal/domain/oauth2/`, `internal/domain/impersonation/`, and `internal/domain/oauth2server/` (serialize with T035 on `service_usability_test.go`) (FR-006, FR-008, FR-012; US2.3, US3.4)
- [X] T036 [P] Add a test that `tokenexchange.Service.Exchange` calls `GetValidAccessTokenForService` with the entity that grant resolution resolved and reads no second service entity, in `internal/domain/tokenexchange/service_test.go` (`contracts/ports.md` §6; plan, Performance Goals)
- [X] T036a Update existing tests whose expectation the foundation predictably changes, so they start red with the other foundation tests: tests that seed a session whose `upstream_client_id` differs from the stored client ID of a `stored` service (rule (a)), and that today expect a released token or a usable session, now expect `client_id_invalidated` or an unusable session. Find candidates with `grep -rln "UpstreamClientID\|upstream_client_id" --include=*_test.go internal tests`. Change only the expectation that rule (a) or invariant 6 changes; record each changed test in the commit message (FR-008, FR-010; Principle VIII; plan, Existing tests to re-check)

### Implementation for the foundation

- [X] T037 Add `ClientIdentityEpoch` (`data-model.md` `ThirdpartyOAuth2ProviderEntity.ClientIdentityEpoch`), the `ClientIdentityChange` value object (`data-model.md` `ClientIdentityChange.Epoch`, `ClientIdentityChange.ClientID`, `ClientIdentityChange.ChangedAt`), and `EffectiveClientIDChange` to `internal/domain/model/thirdparty_oauth2_provider.go`. Make the Admin response mapping and request decoding ignore the epoch (FR-002–FR-004; API-002)
- [X] T038 Add `ClientIdentityEpoch` (`data-model.md` `UserSession.ClientIdentityEpoch`), `ClientIDInvalidatedAt` (`data-model.md` `UserSession.ClientIDInvalidatedAt`), the read-only `ClientIdentitySuperseded` (`data-model.md` `UserSession.ClientIdentitySuperseded`), the read-only `LockedService` (`data-model.md` `UserSession.LockedService`), `ServiceClientIdentity`, `ClientIdentitySuperseded(...)`, `ClientIDInvalidated()`, and the extended `RequiresReauthentication()`, `CanRefresh()`, package `RequiresReauthentication`, and `NewUserSessionSummary` to `internal/domain/storage/user_session.go`. Tag every new field `json:"-"`, as `UpstreamClientID` is. Depends on T037 (FR-008, FR-010, FR-011, SR-003)
- [X] T039 Update every caller of the package function `storage.RequiresReauthentication` for the new parameter (find them with `grep -rn "storage.RequiresReauthentication(" internal/`) (FR-011)
- [X] T040 [P] Add `ErrClientIDInvalidated` and `DetailClientIDInvalidated` with the doc comments of `contracts/ports.md` §4 to `internal/domain/oauth2session/errors.go` (FR-009; `contracts/observability.md` §1)
- [X] T041 Map `oauth2session.DetailClientIDInvalidated` to `DetailCredentialIdentityChanged` in `internal/domain/tokenexchange/session_diagnostic.go`, and add the client-ID invalidation as a cause in the `credential_identity_changed` doc comment in `internal/domain/tokenexchange/diagnostic.go`. Depends on T040 (FR-009; API-003)
- [X] T042 [P] Read `client_identity_epoch` into `ThirdpartyOAuth2ProviderEntity.ClientIdentityEpoch` in `providerColumns`, the provider record, and the scan in `internal/adapters/storage/postgres/thirdparty_provider.go` and `internal/adapters/storage/postgres/thirdparty_provider_record.go`. `Update` never writes it (`data-model.md` `ThirdpartyOAuth2ProviderEntity.ClientIdentityEpoch`; §5 Adapter changes)
- [X] T044 Add `client_identity_epoch`, `client_id_invalidated_at`, and the computed `ClientIdentitySuperseded` expression of `data-model.md` §3 to `userSessionColumns`, the session record, and `recordToSession`. Add `client_id_invalidated_at IS NULL AND NOT (<superseded expression>)` to `usableSessionPredicate`, both `listExpiringSessions*Query` queries, the `refresh_usable` expression of `countSessionsByExpiryQuery`, and the summary projection. In `internal/adapters/storage/postgres/user_session.go` (`data-model.md` `UserSession.ClientIdentitySuperseded`; FR-008, FR-011; invariant 4)
- [X] T045 Write `client_identity_epoch` and `client_id_invalidated_at` in insert, upsert, and `CreateIfAbsent`; change the locked read to two statements in the default `READ COMMITTED` transaction: first lock the row with `FOR UPDATE OF user_sessions`, then read the session columns with the superseded projection and the service's `version`, `credential_source`, and `canonical_id` into `LockedService` (`data-model.md` `UserSession.LockedService`), so a read that waited for the lock sees changes committed during the wait (`data-model.md` §3 invariant 5; `research.md` §4); persist both columns in `WithLockedSession` under invariant 2 of `data-model.md` §3. In `internal/adapters/storage/postgres/user_session.go`. Depends on T044 (`data-model.md` `UserSession.ClientIdentityEpoch`, `UserSession.ClientIDInvalidatedAt`; FR-010; invariant 5)
- [X] T047 [P] Add the session-read, `WithLockedSession`, `Create`, and `CreateIfAbsent` contract text of `contracts/ports.md` §2 to `ports.UserSessionRepository`, `ports.UserSessionRefreshRepository`, `ports.UserSessionExpiryRepository`, and `ports.UserSessionHealthRepository` in `internal/ports/storage.go` (Principle IX)
- [X] T048 Add `GetValidAccessTokenForService(ctx, principal, service)` with steps 1–2 of `contracts/session-invalidation.md` §2 before the existing `RefreshRejected` check and before any decryption, add `GetWithoutSecret(ctx, serviceID)` on `thirdparty.ThirdpartyOAuth2ProviderService` (`contracts/ports.md` §3: backed by `repo.Get` with the `entity == nil || entity.ID != serviceID` → `ErrProviderConfiguration` guard and no `decryptSecret` call), and make `GetValidAccessToken(ctx, principal, serviceID)` read the session first (returning `session_missing` when the principal has no session even if the service entity cannot be read) and then call `GetWithoutSecret` to run steps 2–5 (keeping `GetForTokenAcquisition` in the refresh path), in `internal/domain/thirdparty/service.go` and `internal/domain/oauth2session/service.go`. Depends on T038, T040 (FR-008, FR-009, SR-004; invariant 6; `contracts/ports.md` §3, §4)
- [X] T048a Map `DetailClientIDInvalidated` to `UsabilityUnusableDefinitive` in `usabilityFromError` and update the `ServiceSessionSnapshot` doc comment (line 2125, which says only a provider `invalid_grant` persists unusability) in `internal/domain/oauth2session/service.go`. Depends on T040, T048 (FR-008, FR-012; US3.4; `contracts/ports.md` §4)
- [X] T049 Make `Service.Exchange` call `GetValidAccessTokenForService` with its resolved entity in `internal/domain/tokenexchange/service.go`, and update the session-provider interface and test doubles that it uses. Depends on T048 (`contracts/ports.md` §6)
- [X] T050 Run `go test -count=1 -race ./internal/...`, `just test-integration`, and `just test-integration-postgres` (the last on embedded PostgreSQL; see Format: PostgreSQL-backed runs). T027–T031, T033–T035, T035a, T036, and T036a pass. If an existing test fails for a reason that T036a did not predict, change only the expectation that rule (a) or invariant 6 changes and record it in the commit message (plan, Existing tests to re-check; Principle VIII)

**Checkpoint**: Superseded and persisted invalidations block release in PostgreSQL and classify as definitively unusable; user stories can start

---

## Phase 2.7: Entity Boilerplate

Skipped: the feature adds no aggregate, typed ID, repository, or handler (plan, Phase 2.7). The
history table is written by the provider repository and read by session queries.

---

## Phase 3: User Story 1 — Operator Changes a Service's Client ID Through the Admin API (Priority: P1) 🎯 MVP

**Goal**: From the commit of an Admin update that changes the effective client ID, no session
established with another client ID releases or refreshes a token, for every service kind.

**Independent Test**: Establish two sessions on one service and one on an unrelated service, change
the first service's client ID through the Admin API, and run token exchanges for all three
(US1.1–US1.8 in `tests/e2e/client_id_session_invalidation_test.go`).

### Tests for User Story 1 ⚠️

> **Red-phase compile note (Principle VIII)**: Add the minimal compiling port/stub declaration for `UpdateWithClientIdentityChange` (T059/T060/T062 stub signatures) before compiling and running red-phase tests T051 and T053.

- [X] T051 [P] [US1] Add tests in `internal/domain/thirdparty/service_test.go`: `Update` calls `UpdateWithClientIdentityChange` with the new stored client ID exactly for the changing rows of `contracts/session-invalidation.md` §1 and `Update` otherwise; a PUT without `If-Match` runs the existing `expectedVersion == nil` fallback before steps 1–4; a discovered update uses `persistedDiscovery` as the basis; `expectedVersion != basis.Version` returns the existing storage Conflict before any repository call; and a validation failure calls neither method (FR-002–FR-004, SR-004; US1.5, US1.6; `contracts/ports.md` §3)
- [X] T053 [P] [US1] Add `UpdateWithClientIdentityChange` tests to `tests/integration/storage/infra/thirdparty_service_test.go`: one epoch increment and one history row on success; nothing on version conflict, issuer-guard conflict, or validation failure; `Update` never changes the epoch; the update commits without waiting while another transaction holds a session row `FOR UPDATE` (the first read after the commit is T058a) (FR-002, FR-004; US1.6; `research.md` §13)
- [X] T055 [P] [US1] Add tests that `initiateOAuth2Flow` binds the initiating client ID for every supported kind and credential-source pair (shared-secret, static public, CIMD, and Google-flavor in `stored`; `filesystem` where `validateCredentialSource` permits it): the kinds that `credentialSourceEligible` seals today carry only the full `upstream_client_id` and no digest claim (so their state tokens do not grow, a near-limit existing redirect or consent continuation that fits today still fits, and a previous-release pod serving the callback still finds the identity), and the other kinds carry only the fixed-size SHA-256 `upstream_client_id_hash` (a ~4 KB long public/DCR client ID stays below the 6,000-byte state cap); that `selectCredentials` compares the full sealed ID or the digest at code exchange for every kind (including state tokens minted by a previous release) and compares full IDs at refresh while keeping the `041-oauth2-client-secret-file-overrides` legacy rule, that the established session stores the full `UpstreamClientID`, and that an in-flight rolling-upgrade callback whose state token lacks both digest and `UpstreamClientID` creates a legacy session without an Established Client ID that the next client-ID change invalidates, in `internal/domain/oauth2session/credential_identity_test.go` (FR-001; US1.3)
- [X] T056 [P] [US1] Add tests that a new session records as `UpstreamClientID` the client ID that the successful code exchange used (returned by `selectCredentials`) and the `ClientIdentityEpoch` of the entity used for the code exchange, that refresh changes neither, that with a real file binding on a `filesystem` service (whose entity has no `ClientID`) first connect and reconnect store the file client ID and the next release succeeds without another login, and that the `041-oauth2-client-secret-file-overrides` legacy exception for callbacks without a sealed identity still holds, in `internal/domain/oauth2session/service_test.go` (FR-001; invariant 1)
- [X] T057 [P] [US1] Add refresh tests in `internal/domain/oauth2session/service_refresh_classification_test.go`: `refreshLockedSession` sends no provider request for an invalidated session and returns `nil` for background and sweep triggers and `client_id_invalidated` otherwise; `ForceRefreshSession` returns `ErrClientIDInvalidated` joined with `ErrRefreshNotAvailable` (and `ErrReauthenticationRequired`) with zero provider requests even when a refresh token is stored; add a handler test next to the existing `refresh_unavailable` case in `tests/integration/oauth2_sessions_api_test.go` asserting `POST /api/third-party/{serviceId}/session/refresh` returns `409 refresh_unavailable` for an invalidated session holding a refresh token; in `internal/domain/oauth2session/sweep_test.go`, `checkUnrefreshableSweepCandidate` skips an invalidated session and counts no failure (FR-008; US1.2; SC-005)
- [X] T058 [P] [US1] Add flight-recipient tests in `internal/domain/oauth2session/service_refresh_concurrency_test.go`: a request joining a background flight whose returned row already has persisted `ClientIDInvalidatedAt` with nil error rejects it as `client_id_invalidated` before decryption; and, deterministically, an A refresh held after its commit, a reconnect on B, a request on the already-due B session that joins the flight, then the release of A: the B request discards the A result without decrypting (session ID or callback generation differs) and re-evaluates the current B session, through both `GetValidAccessTokenForService` and `GetValidAccessToken` (FR-002, FR-008, FR-013, SR-004; spec Edge Case "Refresh in flight"; `contracts/session-invalidation.md` §2; `research.md` §8)
- [X] T058a [P] [US1] Add a PostgreSQL post-commit rejection test in `tests/integration/storage/infra/client_identity_concurrency_test.go`: while a concurrent transaction holds a session row `FOR UPDATE`, commit an Admin client-ID change via `UpdateWithClientIdentityChange`, then read the session from a new transaction starting after the commit and assert `ClientIdentitySuperseded == true` (`ClientIDInvalidated() == true`) on that first read without waiting for the locked transaction (FR-002, SR-004; plan, Security Design "A refresh in progress hands its token to a request that started after the change")
- [X] T068 [P] [US1] Update the existing state-token and callback tests for public, CIMD, and Google-flavor services to expect the sealed `upstream_client_id_hash` digest (the kinds sealed today keep only the unchanged full `upstream_client_id`) before T064 implements the sealing, so they start red (`internal/domain/oauth2session/state_token_test.go`, `internal/domain/oauth2session/state_token_security_test.go`, `internal/adapters/storage/postgres/user_session_callback_test.go`, and each E2E callback assertion that expects no identity for these kinds; find them with `grep -rln "UpstreamClientID\|upstream_client_id" --include=*_test.go internal tests`). Change only the expectation that FR-001 changes (FR-001; Principle VIII)

### Implementation for User Story 1

- [X] T059 [US1] Add `UpdateWithClientIdentityChange` with the doc comment of `contracts/ports.md` §1 to `ports.ThirdpartyOAuth2ProviderRepository` in `internal/ports/thirdparty_provider.go` (FR-002; Principle IX)
- [X] T060 [US1] Implement `UpdateWithClientIdentityChange` on the shared private update from T001, adding `client_identity_epoch = client_identity_epoch + 1` to the same `UPDATE`, one history `INSERT` with the returned epoch before commit, and setting `entity.ClientIdentityEpoch`, in `internal/adapters/storage/postgres/thirdparty_provider.go`. Depends on T059 (`data-model.md` `ThirdpartyOAuth2ProviderEntity.ClientIdentityEpoch`, `ClientIdentityChange.Epoch`, `ClientIdentityChange.ClientID`, `ClientIdentityChange.ChangedAt`; FR-002)
- [X] T062 [US1] Add the method to every test double of the port: `internal/domain/tokenexchange/service_test.go`, `internal/domain/thirdparty/credential_source_test.go`, `internal/domain/thirdparty/service_test.go`, `internal/domain/consent/service_test.go`, `internal/adapters/http/enduser/oauth2_token_test.go`, `internal/adapters/http/handlers/admin/services_handler_test.go`, `tests/storagefake/storagefake.go`, `internal/domain/oauth2session/fake_repos_test.go`, and `internal/adapters/http/handlers/admin/repositories_test.go`. Forward it in the observing repository in `tests/e2e/bootstrap/test_server.go`. Depends on T059 (`contracts/ports.md` §1)
- [X] T063 [US1] Implement steps 1–5 of `contracts/ports.md` §3 in `ThirdpartyOAuth2ProviderService.Update` in `internal/domain/thirdparty/service.go`, after every existing validation, CIMD derivation, key-readiness check, secret encryption, and the existing `expectedVersion == nil` fallback. Keep error handling and audit records unchanged. Depends on T037, T059 (FR-002–FR-004, FR-015; Principle VI)
- [X] T064 [US1] Add the fixed-size SHA-256 `UpstreamClientIDHash` claim to `internal/domain/oauth2session/state_token.go`, seal it in `initiateOAuth2Flow` in `internal/domain/oauth2session/service.go` only for the kinds that do not seal the full `UpstreamClientID` today, keep sealing only the full claim for the kinds sealed today (`research.md` §1, §6), return the selected client ID from `selectCredentials`, and compare the full sealed ID or the digest at callback and full IDs at refresh for every kind in `selectCredentials` in `internal/domain/oauth2session/credentials.go`, keeping the `041-oauth2-client-secret-file-overrides` legacy rule. Depends on T055, T068 (`data-model.md` `UserSession.UpstreamClientID`; FR-001)
- [X] T065 [US1] Record as `UpstreamClientID` the client ID that the successful code exchange used (returned by `selectCredentials` through `exchangeCodeWithRetry`; never the entity's `ClientID`, which a filesystem entity lacks) and the `ClientIdentityEpoch` of the entity used for the code exchange in `HandleCallback` / `createSession` in `internal/domain/oauth2session/service.go`. Depends on T038, T064 (`data-model.md` `UserSession.ClientIdentityEpoch`, `UserSession.UpstreamClientID`; FR-001; invariant 1)
- [X] T066 [US1] Return early for an invalidated session in `refreshLockedSession` and `ForceRefreshSession` (joining `ErrClientIDInvalidated` with `ErrRefreshNotAvailable` and `ErrReauthenticationRequired` so the forced-refresh handler returns `409 refresh_unavailable`) in `internal/domain/oauth2session/service.go`, and in `checkUnrefreshableSweepCandidate` in `internal/domain/oauth2session/service.go`, in the background refresh in `internal/domain/oauth2session/background_refresh.go`, and in `Sweep` (`DryRun` skips `ClientIDInvalidated()`) in `internal/domain/oauth2session/sweep.go`, with the results of T057 (FR-008; SC-005)
- [X] T067 [US1] Add the flight-recipient checks before decryption (the returned session's ID and callback generation match the session that the request read, and `ClientIDInvalidated()` is false; otherwise discard the result and re-evaluate the current session) to `GetValidAccessTokenForService` and `GetValidAccessToken` in `internal/domain/oauth2session/service.go`. Depends on T048 (FR-002, FR-008, SR-004; `contracts/session-invalidation.md` §2 last paragraph)
- [X] T069 [US1] Run `go test -count=1 -race ./internal/...`, `just test-integration` (for the T057 handler test), `just test-integration-postgres`, `just web-build`, and `ginkgo -v --label-filter="client-id-session-invalidation && US1 && !docker" ./tests/e2e/` on embedded PostgreSQL (see Format: PostgreSQL-backed runs). US1.1–US1.8, T068, and T058a pass. The story filter selects 8 backend cases.

**Checkpoint**: An Admin client-ID change invalidates exactly the superseded sessions for every service kind; MVP complete

---

## Phase 4: User Story 2 — Client ID Changes in a Mounted Credential File (Priority: P1)

**Goal**: The first use of a filesystem-service session after a client-ID file change invalidates
the session instead of releasing or refreshing its token.

**Independent Test**: Establish a session on a filesystem-sourced service, publish a new client-ID
and secret pair, and run a token exchange while the stored access token is valid (US2.1–US2.5).

### Tests for User Story 2 ⚠️

- [X] T070 [P] [US2] Add release and pre-refresh tests for a filesystem service in `internal/domain/oauth2session/credential_rotation_test.go`: a `ReadClientID` failure for each reason of `contracts/session-invalidation.md` §2 step 3 returns `credential_source_unavailable` with no write and no token (including for a legacy session with no Established Client ID); a different file value, or no Established Client ID after a successful read, persists `ClientIDInvalidatedAt` and returns `client_id_invalidated` (including on refresh when the secret file is missing or when no refresh token is stored); a matching value releases the token; the secret file is not read at release; a reconnect between the read and the write leaves the new session unchanged and returns `client_id_invalidated` without retrying; pausing after service resolution, an Admin switch from filesystem A to stored B and a reconnect on B that both complete before the first session read leave the B session usable (the post-lock `LockedService` differs, so nothing is written and the request re-evaluates) (FR-005–FR-007, FR-013, FR-014, SR-002; US2.1, US2.3–US2.5)
- [X] T071 [P] [US2] Add refresh and sweep first-detection tests in `internal/domain/oauth2session/credential_source_errors_test.go` and `internal/domain/oauth2session/sweep_test.go`: for a `filesystem` service, `refreshLockedSession` runs steps 3 and 4 (`ReadClientID` + comparison) before `CanRefresh` and before `ReadPair` so a changed client-ID file persists `ClientIDInvalidatedAt` even when the secret file is missing or no refresh token is stored; on a filesystem `identity_mismatch` or `identity_missing` result, the locked callback sets `ClientIDInvalidatedAt` and returns `(true, nil)` (so `WithLockedSession` commits the write — assert the stored row after the call) when the comparison used a post-lock provider read or the locked row's callback generation matches the refresh start, and `refreshLockedSession` returns a `DetailClientIDInvalidated` error (joining `ErrClientIDInvalidated`, `ErrReauthenticationRequired`, and `ErrRefreshNotAvailable`, so `ForceRefreshSession` returns `409 refresh_unavailable` on first detection) after commit; on a previously transitioned `stored` service, a legacy session without a recorded client ID is refused at refresh without persisting `ClientIDInvalidatedAt` (keeping its valid access token releasable until a client-ID change); a reconnect between the pre-lock provider read and the session lock does not invalidate the newly reconnected session; an Admin switch from filesystem A to stored B with a reconnect on B before the first session read leaves the B session usable; a background refresh counts `failure_detail="client_id_invalidated"`; a real `SessionSweepService.Sweep` on a due filesystem session with a changed client-ID file (with or without a refresh token) persists `ClientIDInvalidatedAt`, counts the candidate as `failed` with `failure_detail="client_id_invalidated"`, and excludes it from the next sweep (the candidate without a refresh token reaches `checkUnrefreshableSweepCandidate`, not `refreshLockedSession`); a dry run reads no file and writes nothing; `TestSessionSweepReportsUnrefreshableSessionOnEveryInvocationWithoutProviderLookup` still passes for stored services; sweep counts match `contracts/openapi-descriptions.md` §2 for a previously invalidated row (no count), a row invalidated after paging (`skipped`), and an unseen file change (`failed` on a real run, classified by recorded state on a dry run); the `session.oauth2.credential_source_failed` record carries `operation=token_release` at release and `refresh` at refresh, and no path, file content, secret, token, or Established Client ID (FR-005, FR-014, FR-015, API-001, API-002, SR-003; `contracts/observability.md` §1, §2; `contracts/session-invalidation.md` §2)
- [X] T071a [P] [US2] Add a two-reader test in `tests/integration/storage/infra/client_identity_two_readers_test.go`: two `OAuth2SessionService` instances share one PostgreSQL database and read divergent client-ID files (A and B) for one `filesystem` service. Assert the per-replica outcomes of FR-005 and SC-002: the B reader invalidates an A session and releases a B session; the A reader releases an unmarked A session and invalidates a B session, which then needs a reconnect; neither reader releases a token of an already invalidated session (FR-005, FR-010, SC-002; `research.md` §5)

### Implementation for User Story 2

- [X] T072 [US2] Add `credentialOperationTokenRelease = "token_release"` with a doc comment for the telemetry reference in `internal/domain/oauth2session/credentials.go` (FR-015; `contracts/observability.md` §1)
- [X] T073 [US2] Add steps 3 and 4 of `contracts/session-invalidation.md` §2 to `GetValidAccessTokenForService` in `internal/domain/oauth2session/service.go`: one `ReadClientID` call for a filesystem service (using the service source resolved at request start); on a difference or a missing Established Client ID after a successful read, persist `ClientIDInvalidatedAt` through `WithLockedSession` only when the post-lock callback generation and `LockedService` match the compared ones; return `client_id_invalidated` without retrying if a newer callback generation committed before the lock, and write nothing and re-evaluate once if the `LockedService` changed (a second stale service state returns `credential_source_unavailable`). Depends on T048, T072 (`data-model.md` `UserSession.ClientIDInvalidatedAt`, `UserSession.UpstreamClientID`; FR-005–FR-007, SR-004)
- [X] T074 [US2] In `refreshLockedSession` in `internal/domain/oauth2session/service.go`, for a `filesystem` service run steps 3 and 4 (`ReadClientID` + comparison) before the `CanRefresh` check and before `ReadPair`; on a filesystem `identity_mismatch` or `identity_missing` result, set `ClientIDInvalidatedAt` inside the locked callback and return `(true, nil)` (so `WithLockedSession` commits the write, matching the refresh-rejection pattern) only when the comparison used a provider read taken after the session lock or the locked row's callback generation and `LockedService` match the refresh start, keep the `session.oauth2.credential_source_failed` (`operation=refresh`) log, and return a `DetailClientIDInvalidated` error (joining `ErrClientIDInvalidated`, `ErrReauthenticationRequired`, and `ErrRefreshNotAvailable`) after the commit so `ForceRefreshSession` returns `409 refresh_unavailable` and `internal/domain/oauth2session/background_refresh.go` and `internal/domain/oauth2session/sweep.go` record `failure_detail="client_id_invalidated"` and count first-detection sweep candidates as `failed`. Add the same steps 3 and 4 to the locked, still-due branch of `checkUnrefreshableSweepCandidate` in `internal/domain/oauth2session/service.go`, before it returns unavailable, using `LockedService` and `ReadClientID` without a provider lookup or secret read; dry runs read no file and write nothing. Keep legacy missing-identity refresh refusals on previously transitioned `stored` services non-persistent (`data-model.md` `UserSession.ClientIDInvalidatedAt`; FR-005, FR-010, FR-014, API-001, API-002)
- [X] T075 [US2] Re-run `tests/e2e/oauth2_secret_file_rotation_test.go` and the other `oauth2_secret_file_*_test.go` suites; update US2-S5 of `specs/051-oauth2-secret-file-overrides/spec.md` from `500 internal_error` and an unchanged session row to `409 refresh_unavailable` and a persisted invalidation (End-User API 3.0.0; FR-005). Change an expectation only where FR-005 changes the observable result (Principle XIII)
- [X] T076 [US2] Run `go test -count=1 -race ./internal/domain/oauth2session/... ./internal/domain/tokenexchange/...`, `just web-build`, and, on embedded PostgreSQL (see Format: PostgreSQL-backed runs), `ginkgo -v --label-filter="client-id-session-invalidation && US2 && !docker" ./tests/e2e/`. US2.1–US2.5 and T071a pass, and the story filter selects 5 backend cases (SC-002)

**Checkpoint**: File rotations are detected at use, fail closed when unreadable, and persist the invalidation

---

## Phase 5: User Story 3 — User Reconnects in One Step (Priority: P2)

**Goal**: An invalidated session shows as needing login, is denied in consent and impersonation, and
returns to use after one reconnection.

**Independent Test**: Invalidate a session through either path, follow the `error_uri`, complete the
provider login, and repeat the agent's request (US3.1–US3.5).

### Tests for User Story 3 ⚠️

- [X] T077 [P] [US3] Add reconnect tests in `internal/domain/oauth2session/service_reconnect_regression_test.go`: a new callback generation writes the new `UpstreamClientID`, the current epoch, `ClientIDInvalidatedAt = nil`, and `RefreshRejectedAt = nil` together, and the next release succeeds (FR-013; invariant 3)
- [X] T078 [P] [US3] Add invariant 3 cases to `internal/adapters/storage/postgres/user_session_callback_test.go` (FR-013; Principle IX)
- [X] T079 [P] [US3] Add tests that a superseded or persisted-invalidated session is unusable for the consent check and the consent listing in `internal/domain/consent/check_test.go` (FR-012; US3.4)

### Implementation for User Story 3

- [X] T080 [US3] Ensure a new callback generation clears `ClientIDInvalidatedAt` (setting `nil`) in `HandleCallback` / `createSession` in `internal/domain/oauth2session/service.go` alongside the epoch write from T065 and the PostgreSQL upsert writes from T045 (`data-model.md` `UserSession.ClientIDInvalidatedAt`; FR-013; invariant 3)
- [X] T081 [US3] Trace the consent check, consent listing, consent submission, impersonation, and `ServiceSessionSnapshot` / `usabilityFromError` paths in `internal/domain/consent/`, `internal/domain/oauth2/`, `internal/domain/oauth2session/`, and `internal/domain/impersonation/` and confirm that each classifies invalidated sessions as definitively unusable. Correct only a path that bypasses them. AuthZEN evaluation (`internal/domain/tokenexchange/evaluation.go`) decides on the grant only and reads no session per `adrs/048-authzen-delegation-pip.md`, so it is out of scope (`contracts/session-invalidation.md` §4) (FR-012; US3.4)
- [X] T082 [US3] Run `go test -count=1 -race ./internal/domain/...`, `just test-integration-postgres`, `just web-build`, `ginkgo -v --label-filter="client-id-session-invalidation && US3 && !docker" ./tests/e2e/`, and `just test-e2e-frontend` (plus a single-worker `E2E_CAPTURE_SCREENSHOTS=true` capture run per `tests/e2e/frontend/AGENTS.md`). US3.1–US3.5 pass, and `tests/e2e/frontend/coverage/screenshots/sessions_client_id_invalidated_login_required.png` exists, and the backend story filter selects 4 cases (SC-003, SC-004)

**Checkpoint**: All user stories work and are testable independently

---

## 🔒 Phase N: Constitution Compliance Verification [MANDATORY]

**Purpose**: User documentation, generated references, the full gate, and constitution checks

### Documentation and generated references

- [X] T083 [P] State in `docs/configuration.md`, at `third_party_oauth2.credential_files`, that the broker reads the client-ID file before each token release from a filesystem-sourced service and treats a different or missing established client ID as a reason to reconnect (FR-005; Principle VII)
- [X] T084 [P] Describe which service updates require users to reconnect, that a revert does not restore sessions, and how users reconnect in `docs/guides/manage-agents-and-services.md`, and update `docs/operations/session-sweep.md` so it documents that first detection of a changed client-ID file on a due filesystem session counts as `failed` without a provider call, later sweeps exclude the session, and the user must reconnect; document the new selection, `skipped` and `failed` counts, the candidates without a refresh token, and that a dry run reads no client-ID file (FR-002–FR-005, FR-010, FR-013; API-002)
- [X] T085 [P] Add client-ID invalidation as a cause of `credential_identity_changed` with `invalid_grant` and the recovery `error_uri` in `docs/reference/token-exchange.md`, and add a short End-User API 3.0.0 client-ID invalidation & breaking-change note to `docs/api/enduser-api.md` (FR-009; API-001; Principle IV)
- [X] T086 [P] Add the paragraph of `research.md` §10 to `docs/reference/extproc-token-cache.md`: after a service client-ID change, a cached provider token stays in use until its fresh expiry (`expiresAt`, capped by `cache.max_ttl`), ended by the first non-transient `400 invalid_grant` recovery error with `error_uri` (`staleUntil` applies only to transient broker failures such as an unreadable client-ID file) (FR-016)
- [X] T086a [P] Add the rolling-upgrade rollout note from `research.md` §6 to `charts/agentic-identity-broker/README.md`: after migrations `062` (metadata-only DDL after a bounded `NOWAIT` lock retry of about 10 seconds; advise running the upgrade outside a session sweep, and add a `062 UP: contention or timeout` row to the existing migration recovery table: intact `058` schema, `migrate force 61`, then retry outside a sweep) and `063` (marking `UPDATE` after exclusive locks release, with expected lock/runtime notes) run, operators must not change service client IDs until every pod runs the new release. Add that a user who reconnects through an old pod during the rollout keeps a recorded client-ID invalidation and must reconnect once more after the rollout, so the rollout should finish promptly (`research.md` §6). Add the supported rollback order: scale every broker replica to zero, run `063` DOWN and `062` DOWN, then start the previous image; a Helm rollback or image-only rollback that keeps the new schema is not supported, because the migration job runs only on install and upgrade. Add the client-ID file publication guidance: publish the pair with a rolling restart, keep the session sweep off until every replica shows the new pair, and expect users who reconnect while mounts disagree to reconnect once more (`research.md` §5, §6) (FR-002, FR-013; SC-001, SC-003)
- [X] T087 Run `just telemetry-doc` and commit `docs/reference/telemetry.md` if it changed. Confirm that it lists `client_id_invalidated` and `token_release` (Principle XV; AGENTS.md Development Workflow)

#### Design Phase Verification [MANDATORY]

- [X] T088 Verify that every task traces to an approved requirement, acceptance scenario, or applicable binding constraint (Feature Scope)
- [X] T089 Verify the three glossary terms in `ARCHITECTURE.md` §12 and the root `AGENTS.md` (Principle V)
- [X] T090 Verify that no configuration parameter, example, or Helm value changed, as recorded in T012 (Principle VII)
- [X] T091 Verify that `api/enduser/openapi.yaml` and `api/admin/openapi.yaml` match the confirmed descriptions and versions, and that the PR description references the T013 confirmation (Principles IV, X)
- [X] T092 Verify that migrations `062` and `063` and their test match `data-model.md` §5 (Principle IX)
- [X] T093 Verify the design-system review of T018 and that no `web/` file changed (Principle XI)
- [X] T094 Verify that Journeys 1 and 2 in `spec.md` link their scenarios and match the contracts, and that both rendered SVGs exist (Principle XIV)
- [X] T095 Verify the 17 backend and 1 browser E2E scenarios: one `It()` per scenario, spec comments, `Describe` → `Context` → `It`, realistic expectations, no `XIt`, `PIt`, `Skip()`, placeholders, or red-phase comments (Principle XIII)
- [X] T096 Verify that `contracts/observability.md` lists every new value and that no new instrument exists (Principle XV)

#### Implementation Phase Verification [MANDATORY]

**Feature Scope**:
- [X] T097 Verify that unrelated remediation is excluded and that user-approved issue URLs appear only under a non-checkbox Future Work note

**API & Documentation** (Principles IV, X):
- [X] T098 Verify that response shapes are unchanged across End-User and Admin APIs, that Admin API statuses and error codes are unchanged (`4.2.1`), and that the two confirmed End-User `3.0.0` behavioral transitions (unexpired session after Admin client-ID change → `400 invalid_grant`; forced refresh on filesystem client-ID mismatch → `409 refresh_unavailable`) match `api/enduser/openapi.yaml` and `docs/api/enduser-api.md` (API-001–API-003)

**Architecture & Documentation** (Principle II):
- [X] T099 Verify that the new ADR is Accepted and agrees with the final code, that neither `041-oauth2-client-secret-file-overrides` nor `046-observed-refresh-token-rejection` was amended in place, and that `ARCHITECTURE.md` §3, §4, §5, §10, and §12 and the root `AGENTS.md` are current
- [X] T100 Write the deployment consequence (`research.md` §6: migration `062` runs metadata-only DDL after a bounded `NOWAIT` lock retry; run the upgrade outside a session sweep; migration `063` UP marks pre-existing mismatched stored-service sessions so they stop releasing tokens once every pod runs the new release; operators must not change service client IDs during a rolling upgrade until every pod runs the new release; a reconnect served by an old pod during the rollout keeps a recorded invalidation, so the user reconnects once more afterwards; `062` DOWN is a bulk write for a maintenance window; rollback is quiesced and image-only rollback is unsupported; client-ID file publication takes effect per replica) into the PR description

**Configuration** (Principle VII):
- [X] T101 Verify that the feature reads credential files only through the existing `third_party_oauth2.credential_files` binding and adds no ExtProc or Helm values/templates change (FR-016)

**Database & Persistence** (Principle IX):
- [X] T102 [P] Verify that migrations `062` and `063` are the next sequential numbers and atomic in both directions
- [X] T103 [P] Run `just test-integration-postgres` on embedded PostgreSQL (see Format: PostgreSQL-backed runs; `adrs/20261210-160625-embedded-postgres-test-servers.md`). A PostgreSQL start failure is a failure of this task. Migration, parity, projection, recording, lock, and post-commit rejection (T058a) tests pass

**Security** (Principles I, III):
- [X] T105 Verify that invalidation has no switch (SR-001), every uncertain state releases no token (SR-002), the check precedes decryption (SR-004), and no cryptography changed
- [X] T106 [P] Verify the absence assertions of T021, T022, and T071 for tokens, secrets, file paths, and file contents in every signal, and for Established Client IDs in token-request paths and signals added by this feature (the existing Admin `oauth2 service updated` log is allowed) (SR-003)

**Coding Standards** (Principle XV):
- [X] T107 Verify every changed log call and span against the `LOGGING.md` and `OPENTELEMETRY.md` review checklists, and that no lint check is disabled or suppressed without a same-line `//nolint:<linter> // <reason>` that the code cannot avoid

**Architecture Patterns** (Principles VI, XII):
- [X] T108 Verify that the change decision lives in `internal/domain/thirdparty` and `internal/domain/model`, the derived rule in `internal/domain/storage`, the use checks in `internal/domain/oauth2session`, that no handler and no builder changed, and that adapters only record and project

**Testing** (Principle VIII):
- [X] T109 Verify that tests drove the implementation, changed minimally during implementation, and that no Bash script checks correctness
- [X] T110 Run `just check` and `just test`

**E2E Acceptance Testing** (Principle XIII):
- [X] T111 Run `just test-e2e-backend` (web build, PostgreSQL prefetch, and `ginkgo --label-filter="!performance && !docker" ./tests/e2e/`) and `just test-e2e-frontend` (with a single-worker `E2E_CAPTURE_SCREENSHOTS=true` capture run per `tests/e2e/frontend/AGENTS.md`); all suites pass, and `tests/e2e/frontend/coverage/screenshots/sessions_client_id_invalidated_login_required.png` exists (`.github/workflows/screenshots.yml` publishes to `tests/e2e/screenshots/`)
- [X] T112 Run the full gate in `CONTRIBUTING.md` (`just verify`) and record the result, including any stage the environment cannot run

**Frontend** (Principle XI):
- [X] T113 Verify that the reused "Login required" state needs no new component, token, or CSS, and that the screenshot shows the badge and Login action

---

## Dependencies & Execution Order

### Phase Dependencies

- **Phase 0**: Starts immediately. Must be committed, with all existing tests green, before Phase 2.5.
- **Phase 1**: Starts immediately.
- **Phase 2**: Depends on Phase 1. Sub-phases 2a–2g can run in parallel (serialize T009–T011 because they edit shared documentation files). **T013 blocks T014, T015, and Phase 2.5 onward** (the behavior-neutral Phase 0 refactor is exempt). T016 precedes T017. T020 precedes T021–T023.
- **Phase 2.5**: Depends on all of Phase 2 and on Phase 0. Blocks every user story.
- **US1 (Phase 3)** and **US2 (Phase 4)**: Depend on Phase 2.5. They can run in parallel: US1 changes
  the Admin path, sealing, and refresh skips; US2 changes the filesystem release and refresh paths.
  Both edit `internal/domain/oauth2session/service.go`, so serialize T064–T067 with T073–T074 and T080.
- **US3 (Phase 5)**: Depends on Phase 2.5. Its E2E scenarios invalidate a session through US1 or US2,
  so they pass after either story. Serialize T080 with T064–T067 and T073–T074 on `service.go`.
- **Phase N**: Depends on all stories.

### Within Each Story

- Tests first (with minimal compiling signatures/stubs for new symbols per Principle VIII), then the port, then adapters, then the domain service, then the run task.
- T059 precedes T060, T062, and T063 (minimal compiling stubs precede compiling red-phase tests T051 and T053). T048 precedes T067 and T073. T064 precedes T065. T072 precedes T073.
- Updates to existing tests whose expectation the feature predictably changes are red-phase tasks: T036a precedes T044 and T048, and T068 precedes T064.

### Parallel Opportunities

- Phase 2: T014 ∥ T015; T024 alongside T021–T023.
- Phase 2.5 tests: T027–T031, T033–T035, and T036 in parallel (serialize T035 → T035a on `service_usability_test.go`; run T036a after the new tests, because it can touch the same files). Implementation: T040 ∥ T042 ∥ T047.
- US1 tests: T051, T053, T055–T058, T058a, and T068 in parallel.
- US2 tests: T070 ∥ T071 ∥ T071a.
- US3 tests: T077 ∥ T078 ∥ T079.
- Phase N documentation: T083–T086a in parallel.

---

## Parallel Example: User Story 1

```bash
# Tests for User Story 1, together:
Task: "T051 Update method choice and version check tests in internal/domain/thirdparty/service_test.go"
Task: "T053 UpdateWithClientIdentityChange PostgreSQL tests in tests/integration/storage/infra/thirdparty_service_test.go"
Task: "T055 Identity sealing tests in internal/domain/oauth2session/credential_identity_test.go"
Task: "T057 Refresh skip and ForceRefreshSession 409 tests in internal/domain/oauth2session/service_refresh_classification_test.go"

# After T059 adds the port method:
Task: "T060 PostgreSQL UpdateWithClientIdentityChange in internal/adapters/storage/postgres/thirdparty_provider.go"
```

## Parallel Example: Foundation

```bash
Task: "T027 EffectiveClientIDChange table in internal/domain/model/thirdparty_oauth2_provider_test.go"
Task: "T028 ClientIdentitySuperseded table in internal/domain/storage/client_identity_test.go"
Task: "T033 Go–SQL parity test in tests/integration/storage/infra/client_identity_parity_test.go"
Task: "T034 PostgreSQL projection and lock tests in tests/integration/storage/infra/client_identity_session_test.go"
```

---

## Implementation Strategy

### MVP First (User Story 1)

1. Phase 0: refactoring commit.
2. Phase 1: setup.
3. Phase 2: ADR, glossary, API confirmation (blocking), migration, all 18 E2E scenarios red.
4. Phase 2.5: foundation.
5. Phase 3: US1. **Stop and validate** US1.1–US1.8. This closes the Admin path of issue #388.

### Incremental Delivery

1. Foundation → US1 (Admin path, every service kind) → validate.
2. US2 (credential-file path) → validate US2.1–US2.5.
3. US3 (reconnect, consent, sessions page) → validate US3.1–US3.5 and the Playwright scenario.
4. Phase N: documentation, telemetry reference, full gate.

The feature ships in one PR. Do not merge with US2 missing: the issue names the credential file as a
change path.

---

## Notes

- [P] tasks touch different files and have no dependency on an incomplete task.
- Commit after each task or logical group. Keep Phase 0 in its own commit.
- `just telemetry-doc` runs after the Go changes (T087).
- Do not change `web/`, ExtProc, configuration, or Helm values/templates (`charts/agentic-identity-broker/README.md` gets only the rolling-upgrade rollout note in T086a).

---

## Phase 6: Convergence

- [X] T114 CRITICAL: Suppress the duplicate `session.oauth2.refresh_failed` log in `backgroundRefresher.refresh` (`internal/domain/oauth2session/background_refresh.go`) when `errors.Is(err, errClientIDInvalidationAudited)` (while still recording `oauth2.refresh.outcome="failed"` and incrementing `oauth2session.proactive_refresh.failed` with `failure_detail="client_id_invalidated"`), and add unit tests in `internal/domain/oauth2session/background_refresh_test.go` covering background skip on already-invalidated sessions and single-log (`session.oauth2.credential_source_failed` only) plus `failure_detail="client_id_invalidated"` metric counting on first file-detected invalidation per Constitution XV (`contracts/observability.md` §2, `coding-standards/LOGGING.md` §3, FR-015, T071) (contradicts)
- [X] T115 CRITICAL: Update the stale migration `062` recovery command in `adrs/20261212-221836-client-id-session-invalidation.md` (`force 58` → `force 61`, matching `migrations/061_agent_service_account_links`, `data-model.md` §5, and `charts/agentic-identity-broker/README.md`; revise in place if the ADR has not merged to `main`, or record a superseding ADR if already merged) per Constitution II (`data-model.md` §5, T005, T099) (contradicts)
- [X] T116 Add unit test cases in `internal/domain/oauth2session/client_identity_callback_test.go` verifying state-token identity sealing (`upstream_client_id` for `filesystem` shared-secret; SHA-256 `upstream_client_id_hash` with nil `upstream_client_id` for CIMD public, CIMD confidential, and Google-flavor services) and callback digest verification per FR-001 (`US1/AC3`, T055, T068) (partial)
- [X] T117 Add service-level `ThirdpartyOAuth2ProviderService.Update` unit tests in `internal/domain/thirdparty/client_identity_update_test.go` covering `static` ↔ `cimd` client-registration switches (recording a change only when the derived client ID differs) and a discovered update using `persistedDiscovery` as the version and client-ID basis per FR-003 (`contracts/ports.md` §3, T051) (partial)

---

## Phase 7: Convergence

- [X] T118 Strengthen E2E observability and SR-003 absence assertions in `tests/e2e/client_id_session_invalidation_helpers_test.go` and `tests/e2e/client_id_session_invalidation_test.go`: assert `level` (`WARN` for `identity_mismatch` in US2.1, `ERROR` for `not_found` in US2.3) plus `session_id` and `principal` on the US2.1 `session.oauth2.credential_source_failed` record, and assert that `credentialSentinels()` and `identitySentinels(fixtures.CredentialClientID, fixtures.AlternateCredentialClientID)` are absent from the US1.1 token-exchange response body per SR-003 (`contracts/observability.md` §2, §4, T021, T022) (partial)
- [X] T119 Add unit tests in `internal/domain/oauth2session/client_identity_file_test.go` (or `client_identity_refresh_test.go`) covering (1) a due sweep candidate (with and without a stored refresh token) that becomes client-ID invalidated after `ListExpiringSessions` selected it counting as `skipped` with zero provider calls, (2) a filesystem `identity_missing` detection at `ForceRefreshSession` persisting `ClientIDInvalidatedAt` and returning `DetailClientIDInvalidated` (`ErrRefreshNotAvailable`), and (3) `assertNoFileIdentityLeak` on `TestClientIdentitySweep_FirstDetectionPersistsAndCountsFailed` per API-002 (`FR-005`, `SR-003`, `contracts/openapi-descriptions.md` §2, T071, T106) (partial)
- [X] T120 Update the session-usability summary paragraph in `docs/reference/token-exchange.md:491` to include Client-ID Invalidation alongside refresh rejection and access-token expiry without a refresh token, and state that a Client-ID Invalidation also stops token exchange immediately even while the stored access token is still valid per FR-008 (`FR-011`, `FR-012`, `contracts/session-invalidation.md` §4, T085) (contradicts)
- [X] T121 Add unit test cases in `internal/domain/consent/service_test.go` (or `check_test.go`) verifying that consent listing (`GetAgentConsentDetail`) marks a service whose session is superseded or persisted-invalidated as `IsConnected: false` per FR-012 (`US3/AC4`, T079) (partial)
- [X] T122 Review and reconcile the second US3.1 `It()` block (`should replace a file-invalidated session through the recovery link with the file's new client ID`) in `tests/e2e/client_id_session_invalidation_test.go:485-512` — either fold its Journey 2 filesystem reconnection check into the canonical US3.1 `It()` so the `US3` backend filter selects 4 cases (17 backend story scenarios, matching the 1:1 `plan.md` table, T082, and T095; the feature filter in `quickstart.md` step 3 selects 18 specs because it also includes the `edge-cases` sweep spec) or explicitly document keeping the extra Journey 2 scenario per Constitution XIII (`T082`, `T095`) (unrequested)

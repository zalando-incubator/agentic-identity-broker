# Tasks: Broker-signed assertions for `jwt_bearer` and the `client_credentials` service-account kind

**Input**: Design documents from `specs/20261223-194058-signed-assertions-client-credentials/`

**Prerequisites**: [plan.md](plan.md), [spec.md](spec.md), [research.md](research.md), [data-model.md](data-model.md), [contracts/](contracts/), [quickstart.md](quickstart.md)

**Tests**: Per Constitution Principle VIII, automated tests are mandatory. Each test task comes before the implementation task it drives. Every test must have a reachable failure call (`tests/AGENTS.md`, Every Test Can Fail).

**Organization**: Tasks are grouped by user story. Story phases follow the delivery order of plan.md: User Story 4 (validation), 2 (`private_key`), 1 (Google), 3 (`client_credentials`), 5 (renewal, failures, status).

## Format: `[ID] [P?] [Story] Description`

- **[P]**: Can run in parallel (different files, no dependency on an incomplete task)
- **[Story]**: The user story of spec.md the task belongs to
- Paths are relative to the repository root. "R*n*" refers to research.md. "Step 3" means ADR `20261218-132438-agent-subject-token-exchange`.

## 🔒 Feature Scope [MANDATORY]

- Every task below cites a requirement, an acceptance scenario or a binding constraint. No task adds remediation or an improvement that the feature does not need.
- A finding outside this scope is described to the user, who decides whether to file an issue. An approved issue URL is recorded under a `Future Work` note, never as a task.
- Expanding the scope needs the user's approval and an update of spec.md and this file first.

**Approval gate**: T022 records the maintainer's decision on approval items A1, A2, D1–D7, S1 and ADR1 of plan.md. The maintainer approved all of them in the planning session on 2026-12-23. D2, D6, SR-002 and SR-003 were revised after that date, and the maintainer confirmed the revisions on 2026-12-24. D8 to D10 and the extended ADR1 come from the architecture review of 2026-12-24, and the maintainer confirmed them on the same day. No task after Phase 2 starts before T022 is recorded.

**Future Work**: research R23 (a service of flavor `google` accepts an `http://` `token_uri` on a non-loopback host) is outside this feature, except that a `client_credentials` account never sends to such an endpoint (T079). The redirects that the human code exchange and refresh follow (research R23) are outside it too. The maintainer approved an issue for each on 2026-12-24: [#779](https://github.com/zalando-incubator/agentic-identity-broker/issues/779) (`token_uri`) and [#778](https://github.com/zalando-incubator/agentic-identity-broker/issues/778) (redirects).

---

## Phase 0: Pre-implementation Refactoring

**Purpose**: Four signature changes and two extractions without behaviour change, each in its own commit ahead of the feature commits (plan.md, Design and Implementation Approach step 2). The existing tests stay unchanged except for the changed call signatures and the summary format that T003 adds to test accounts.

- [ ] T001 Give `ValidateServiceAccountCredential` in `internal/domain/model/service_account_credential.go` the kind and an options value (request time, whether insecure token endpoints are allowed), and pass both from `internal/domain/thirdparty/service_account_service.go`; behaviour for `jwt_bearer` and `signed_jwt` stays as it is (R2, R6; FR-003)
- [ ] T002 [P] Give `UserSession.Reusable` in `internal/domain/storage/user_session.go` a reuse rule value (margin, reusable without stated expiry) and pass today's rule (zero margin, reusable) from both reuse checks in `internal/domain/oauth2session/service_account_session.go` (R13; FR-025)
- [ ] T003 [P] Make `ServiceAccount.Narrowing()` in `internal/domain/model/service_account.go` read `Summary.Format`, returning `none` for `signed_jwt` and, until T052b, for every other value; set `Summary.Format` to `signed_jwt` on the accounts of `internal/domain/oauth2session/service_account_session_test.go` and `internal/domain/oauth2session/stored_jwt_source_test.go`, as every stored account has it (R7; FR-013)
- [ ] T004 Add `JWTBearerSource` in `internal/domain/oauth2session/jwt_bearer_source.go` that decrypts and decodes the credential document and dispatches on its format, with `signed_jwt` handled by the unchanged logic of `internal/domain/oauth2session/stored_jwt_source.go`; register it for `jwt_bearer` in `internal/app/builder.go` (R11; FR-016)
- [ ] T004a Extract in `internal/domain/oauth2session/service.go` one function that maps an HTTP status and an OAuth error code to a detail, called by `safeTokenExchangeError` and `thirdpartyRefreshError`, and one that reads an error body within its bound, called by `thirdpartyRefreshError`; refresh keeps its `invalid_grant` rule (R9; FR-027)
- [ ] T004b Extract from `tokenHTTPClient` in `internal/domain/oauth2session/service.go` one function that checks the `resource` and the public endpoint of a discovery-backed service and chooses the HTTP client, and call it there; the check of the service's own DCR client stays in `tokenHTTPClient` (R11; FR-019, SR-007)
- [ ] T005 Run `just check` and `just test` and confirm that no existing test assertion changed and all pass; commit T001 to T004b as six separate commits (Constitution, Task List Requirements, Phase 0)

**Checkpoint**: Refactoring complete, all existing tests pass

---

## Phase 1: Setup

- [ ] T006 Move `specs/20261223-194058-signed-assertions-client-credentials/adrs/20261223-223056-broker-signed-assertions-and-client-credentials.md` to `adrs/`, and fix the links to it in `specs/20261223-194058-signed-assertions-client-credentials/plan.md` (FR-001; Principle II)
- [ ] T007 Add the ADR's row to the ADR Decision Index in `AGENTS.md` and to the ADR table in `ARCHITECTURE.md`, and mark `20261218-132438-agent-subject-token-exchange` (decisions 5, 6, 7, 9 and 11) and `20261125-154231-service-accounts-stored-jwt` (decisions 5 and 6) as partly superseded there (FR-001)

---

## 🔒 Phase 2: Design Preconditions (Blocking Prerequisites) [MANDATORY]

**⚠️ CRITICAL**: No implementation begins until this phase is complete and T022 records the approvals.

### Phase 2a: Domain Model & Glossary [MANDATORY]

- [ ] T008 Review data-model.md against the spec's Domain Model: the kind and format matrix, the credential documents and summaries, the last-token-request facts and the reuse rule (FR-002 to FR-015, FR-024, FR-025; Principle V)
- [ ] T009 [P] Add Signed Assertion, Assertion Grant, Key Fingerprint, Token Request Failure Class and Last Token Request to the glossary in `ARCHITECTURE.md` and to the Domain Glossary in `AGENTS.md` (spec Domain Model; data-model.md, Glossary changes)
- [ ] T010 Revise Kind, Credential Format, Narrowing, Credential Summary, Token Source, Excess Access, Service Account Session, Service Account, Client assertion and GoogleServiceAccountKey in `ARCHITECTURE.md` and `AGENTS.md` as data-model.md, Glossary changes, lists (spec Domain Model)
- [ ] T011 Document in `ARCHITECTURE.md` the token request in the agent-subject exchange flow, the invariants "the broker signs only for a provider's token endpoint" and "never more than the effective scopes", and renewal on demand (FR-001, SR-005; Principle II)

**Checkpoint**: Domain model and glossary documented

### Phase 2b: Configuration Design [MANDATORY]

- [ ] T012 Confirm that no configuration key is added and record it in the PR description (CFG-001; R9)
- [ ] T013 [P] State in `docs/configuration.md` and in the comments of the files under `examples/config/` that set them that `oauth2_authorization_server.proxy.upstream_timeout` also bounds service-account token requests and that `security.skip_thirdparty_https_validation` also applies to token endpoints stored with a service-account credential (CFG-001; FR-033; R6, R9)
- [ ] T014 Verify that `charts/agentic-identity-broker/` needs no change, because no parameter of a chart-managed workload changes (Principle VII)

**Checkpoint**: Configuration descriptions updated; deployment contract verified unchanged

### Phase 2c: API Design [MANDATORY]

- [ ] T015 Write contracts/admin-api.md into `api/admin/openapi.yaml` at version `4.5.0`: the kind enum, the four credential schemas and the discriminator mapping, the four summary schemas, `narrowing: scope`, `last_token_request` on `ServiceAccountStatus`, one validation example per rule of § 5, and the descriptions of § 6 (API-001 to API-009)
- [ ] T016 [P] Write contracts/enduser-api.md into `api/enduser/openapi.yaml` at version `3.3.2`: the three description changes, the delegation-check sentence and the example of Journey 1, step 8 (API-008)
- [ ] T017 Run `just openapi-validate` and `just openapi-routes` and correct the documents until both pass (Principle IV)
- [ ] T018 [P] Update the API version statements in `ARCHITECTURE.md` and the service-account rows of `docs/reference/api.md` (API-009; Principle IV)

**Checkpoint**: Both OpenAPI documents hold the design

### Phase 2d: PostgreSQL Schema Design [MANDATORY]

- [ ] T019 Write the migration tests of contracts/migration-066.md § Tests in `tests/integration/migrations/service_account_last_token_request_migration_test.go` (DB-004)
- [ ] T020 Create `migrations/066_service_account_last_token_request.up.sql` and `migrations/066_service_account_last_token_request.down.sql` exactly as contracts/migration-066.md states, for the field data-model.md `Service Account.LastTokenRequest`, and document the `service_accounts` change in the storage section of `ARCHITECTURE.md` (DB-002; Principle IX)

**Checkpoint**: Migration and its tests exist

### Phase 2g: Observability Design [MANDATORY IF TELEMETRY]

- [ ] T021 Read `coding-standards/LOGGING.md` and `coding-standards/OPENTELEMETRY.md` and check contracts/observability.md against them: the rendering of each summary member, the one new event, the two new spans, and the statement that no metric instrument is added (Principle XV; FR-031, FR-032)

### Approval gate

- [ ] T022 Record the maintainer's approval of A1, A2, D1 to D7, S1 and ADR1 of plan.md § Approval Items (given on 2026-12-23) and the confirmation of the later revisions of D2, D6, SR-002 and SR-003 (given on 2026-12-24) and of D8 to D10 and the extended ADR1 (given on 2026-12-24) in the PR description, and revise the affected contract, ADR and tasks if an item is decided differently later (Principles IV, X)

### Phase 2g, continued

- [ ] T023 [P] Amend `coding-standards/LOGGING.md` § 6.2 with the row of contracts/observability.md § 6 and state the amendment and its rationale in the PR description (D5; Principle XV)
- [ ] T024 [P] Add to `docs/reference/token-exchange.md` the widened description of stage `refresh`, the operation value `service_account_token`, the agent-subject recovery target and the table of failure classes and exchange details of contracts/observability.md § 4, and add the descriptions of the two new spans and the changed descriptions of `oauth2session.service_account_token` and `oauth2session.service_account_acquire` to `docs/reference/telemetry-descriptions.yaml` (FR-027, FR-032)
- [ ] T025 List in the PR description each credential-handling path (key and secret decryption, assertion signing, the token request, session encryption) and each record that needs a safety test, as contracts/observability.md § 7 requires (SR-002, SR-003)

**Checkpoint**: Observability design checked against the standards

### Phase 2e: Frontend/Design System Review

Not applicable: the feature changes no UI (spec, Assumptions: the admin UI is out of scope).

### Phase 2f: E2E Acceptance Test Design [MANDATORY]

- [ ] T026 Create `tests/e2e/helpers/mock_token_endpoint.go`: a loopback `httptest` token endpoint that records each request (form and `Authorization` header), verifies an assertion or client assertion against registered public keys with jwx, and answers from a script: success with chosen `scope`, `expires_in` and `token_type`, an OAuth error with status and code, `429` and `5xx`, a malformed or oversized body, a redirect, and a closed and restarted listener (R22; contracts/token-request.md)
- [ ] T027 [P] Add the new summary members and `last_token_request` to the strictly decoded response types, and request builders for the four new formats, in `tests/e2e/helpers/service_account.go` (contracts/admin-api.md §§ 2–4)
- [ ] T028 Create the fixture `tests/e2e/fixtures/service_account_token_request.go` with the objects that Morgan creates in the spec's Journeys 1 to 3 (three services, four agents, four permission sets, grants and links), seeded through the same Admin API calls on top of `tests/e2e/fixtures/agent_subject_exchange.go`; it generates RSA 2048 and P-256 keys per run and builds synthetic Google key files whose `token_uri` names the mock (plan.md, Test data)
- [ ] T029 [P] Write the five `It` blocks for Scenarios 1.1–1.5 in `tests/e2e/service_account_google_assertion_test.go` with the descriptions of plan.md's mapping table and a `// Scenario X.Y from specs/20261223-194058-signed-assertions-client-credentials/spec.md` comment each (Principle XIII)
- [ ] T030 [P] Write the three `It` blocks for Scenarios 2.1–2.3 in `tests/e2e/service_account_private_key_assertion_test.go` (Principle XIII)
- [ ] T031 [P] Write the four `It` blocks for Scenarios 3.1–3.4 in `tests/e2e/service_account_client_credentials_test.go` (Principle XIII)
- [ ] T032 [P] Write the six `It` blocks for Scenarios 4.1–4.6 in `tests/e2e/service_account_credential_validation_test.go`, generating the invalid keys at run time (RSA 1024, P-384, an encrypted PEM, a certificate) (Principle XIII)
- [ ] T033 [P] Write the nine `It` blocks for Scenarios 5.1–5.9 in `tests/e2e/service_account_token_request_failures_test.go`, with `expires_in: 30` for the renewal and the mock's recorded request count for the absence of a call (Principle XIII)
- [ ] T034 [P] Change the assertions on the messages for an unknown kind and format in `tests/e2e/service_accounts_register_test.go` to the texts of contracts/admin-api.md § 5 (API-006)
- [ ] T035 Extend `ExpectNoCredentialInLogs` in `tests/e2e/agent_subject_exchange_support_test.go` to scan for the test keys, secrets, key files, assertions and provider tokens, add a counterpart that scans the attributes, events and statuses of every recorded span and the attributes of every metric for the same values, run the feature's brokers with an in-memory span recorder and a manual metric reader, and call both at the end of each new spec file (SC-007; OPENTELEMETRY.md § 7)
- [ ] T036 Verify that the 27 `It` blocks map 1:1 to the scenarios, use `Describe` → `Context` → `It` under the top-level `Describe` "Service-account token requests", take their data from fixtures, and contain no `XIt`, `PIt`, `Skip()` or red-phase comment (Principle XIII)
- [ ] T037 Review the five journeys of spec.md against the scenarios they name, the HTTP exchanges and decoded assertions, and the OpenAPI documents written in T015 and T016; correct the spec where an example disagrees with the contract (Principle XIV)

**Checkpoint**: E2E specs written before implementation. They fail on real expectations once Phase 2.7 lets them compile.

---

## Phase 2.7: Scaffold

**Purpose**: Compiling structure without rules, in its own commit(s), so that the E2E specs compile and fail on their assertions. No new typed ID, handler or route.

- [ ] T038 Add the kind `client_credentials`, the four format constants, `NarrowingScope`, `TokenRequestFailureClass` with its seven values and `ServiceAccountLastTokenRequest` on `ServiceAccount` in `internal/domain/model/service_account.go` and `internal/domain/model/service_account_credential.go`, without changing any rule; declare the credential input members, `ServiceAccountKind.AcceptsFormat` and `DecodeServiceAccountCredential` there and `ParseServiceAccountPrivateKey` and `KeyFingerprint` in `internal/domain/model/service_account_key.go` as stubs that return zero values, so that the tests of T045, T056 and T057 compile and fail on their assertions (Principle VIII; data-model.md `Service Account.Kind`, `Service Account.LastTokenRequest`)
- [ ] T039 Define `ServiceAccountLastTokenRequestRepository` with `//repolint:drivenport` in `internal/ports/storage.go` as data-model.md, Ports, states (DB-002; Principle IX)
- [ ] T040 [P] Add the repository to the PostgreSQL adapter in `internal/adapters/storage/postgres/service_account_last_token_request_repository.go` with methods that return an unimplemented `StorageError`, expose an accessor in `internal/adapters/storage/factory.go`, and add a fake to `tests/storagefake/storagefake.go` (Principle IX)
- [ ] T041 [P] Define `ClientCredentialsSource` with its constructor and a `Token` method that returns a not-implemented error in `internal/domain/oauth2session/client_credentials_source.go`, add `OperationServiceAccountToken` to `internal/domain/oauth2session/errors.go`, and declare the token-request type in `internal/domain/oauth2session/token_request.go` and the signing function in `internal/domain/oauth2session/assertion.go` as stubs that return zero values, so that the tests of T047 and T049 compile and fail on their assertions (FR-016; R11, R15; Principle VIII)
- [ ] T042 [P] Add the credential members of the four new formats to the request DTO and `last_token_request` to the status response in `internal/adapters/http/handlers/admin/service_accounts_handler.go`, passing them to the domain input without rules (contracts/admin-api.md §§ 2, 4)
- [ ] T043 Wire in `internal/app/builder.go`: a client derived from the shared upstream client that does not follow redirects, both sources by kind, the existing guarded discovery client on `ClientCredentialsSource`, the last-token-request repository on `ServiceAccountSessionService`, and `security.skip_thirdparty_https_validation` on `ServiceAccountService` and `ClientCredentialsSource`; admit `ports.ServiceAccountLastTokenRequestRepository` with its two methods in `internal/domain/oauth2session/service_account_session_dependencies_test.go` (Principle XII; R6, R9)
- [ ] T044 Run `just build` and compile the E2E packages (`go vet ./tests/e2e/...`); commit the scaffold separately from business logic

**Checkpoint**: Everything compiles; no rule is implemented

---

## Phase 2.5: Foundational Infrastructure

**⚠️ CRITICAL**: No user story starts before this phase is complete.

- [ ] T045 [P] Write key tests in `internal/domain/model/service_account_key_test.go`: PKCS#8, PKCS#1 and SEC1 accepted; every refusal of R3 with its constant reason; the fingerprint equal across PEM forms, different across keys and of the pattern of contracts/admin-api.md § 3; a fuzz test for the PEM input (FR-005, FR-012)
- [ ] T046 Implement `ParseServiceAccountPrivateKey` and `KeyFingerprint` in `internal/domain/model/service_account_key.go` with Go `crypto/x509`, discarding library errors (R3, R4; SR-004)
- [ ] T047 [P] Write token-request tests in `internal/domain/oauth2session/token_request_test.go` against `httptest`: every row of contracts/token-request.md § 3; no redirect followed; one attempt; refresh token dropped; allowlisted error code or `unknown`; no description or body in the error; scopes sorted and unique; no `scope` when empty; with an in-memory span recorder, the span `oauth2session.service_account_token_request` has its constant name and kind and no attribute other than `error.type`, and no span attribute, event or status holds the assertion, the client assertion, the secret, the key or the provider token (OPENTELEMETRY.md § 7; contracts/observability.md § 7; FR-020 to FR-022, FR-027, FR-029, FR-032)
- [ ] T048 Implement the token request in `internal/domain/oauth2session/token_request.go` with the shared functions of T004a, returning `*OperationError` of operation `service_account_token` with the details and dependencies of R15, and a span `oauth2session.service_account_token_request` with `error.type` for data-model.md `Service Account Session.Scope`, `Service Account Session.AccessTokenExpiresAt`, `Service Account Session.TokenType` and `Service Account Session.EncryptedRefreshToken` (R9, R14, R15; contracts/observability.md § 5)
- [ ] T049 [P] Write assertion tests in `internal/domain/oauth2session/assertion_test.go`: each assertion verified with the public key; RS256 and ES256; `kid`, `iat`, `exp = iat + 300`, distinct `jti`; `aud` as one string or as a one-element array as requested (FR-018, FR-019)
- [ ] T050 Implement signing in `internal/domain/oauth2session/assertion.go` with `jwt.Sign` of `lestrrat-go/jwx/v4` and `jwt.FlattenAudience` for the single-string audience; a signing failure is `provider_unavailable` with dependency `signing` (R10, R15; SR-004)
- [ ] T051 [P] Write repository tests in `internal/adapters/storage/postgres/service_account_last_token_request_repository_test.go` and extend `tests/integration/storage/contract/service_account_repository.go`: a success clears the failure, a failure keeps the success time, a stale version or a missing account writes nothing without error, an outcome determined earlier but written later changes nothing in either direction, an equal time keeps the recorded outcome, `version` and `updated_at` unchanged, reads return the facts, `Update` clears them only when the credential changes, `GetCeilings` selects none of the new columns, and the span `storage.record_last_token_request.service_account` has its constant name and kind and no attribute other than `error.type` (DB-002, DB-004)
- [ ] T052 Implement `RecordTokenSuccess` and `RecordTokenFailure` in `internal/adapters/storage/postgres/service_account_last_token_request_repository.go` with the span `storage.record_last_token_request.service_account`, and add the three columns to the reads and the clearing `CASE` to `Update` in `internal/adapters/storage/postgres/service_account_repository.go`, for data-model.md `Service Account.LastTokenRequest` with the version condition and the no-later-fact condition (contracts/migration-066.md, Statements; R16; FR-015)
- [ ] T052a Write a table test in `internal/domain/model/service_account_test.go` for `Narrowing()`: `none` for `signed_jwt`, `scope` for the four new formats and for an empty and an unknown format (R7; FR-013)
- [ ] T052b Derive `Narrowing()` in `internal/domain/model/service_account.go` as `scope` for every format other than `signed_jwt`; T053 and T054 depend on it (data-model.md `Service Account.Narrowing`; R7; FR-013)
- [ ] T053 [P] Write tests in `internal/domain/tokenexchange/session_diagnostic_test.go` and `internal/domain/tokenexchange/diagnostic_test.go`: operation `service_account_token` maps to stage `refresh`; for an agent subject the recovery of `provider_client_rejected`, `provider_rejected` and `session_configuration` is `fix_configuration` with target `service_account`, for a human it is unchanged. In `internal/domain/tokenexchange/service_test.go` and `internal/domain/oauth2session/service_account_session_test.go`: at each of the three expiry checks of R13 a provider token that expired before release is a `server_error` with `refreshed_token_expired`, and an expired stored JWT stays `account_not_ready` (R13, R15; D6; FR-027, SC-006)
- [ ] T054 Implement the mapping in `internal/domain/tokenexchange/session_diagnostic.go` and the agent-subject retargeting in `NewDiagnosticFor` in `internal/domain/tokenexchange/diagnostic.go`, and make `serviceAccountTokenError` in `internal/domain/tokenexchange/service.go` build its diagnostic for the agent category and keep the service-account ID on the authorization reference; carry the account's narrowing on `ServiceAccountTokenResult` and report `refreshed_token_expired` at the three expiry checks of R13 in `internal/domain/oauth2session/service_account_session.go` and `internal/domain/tokenexchange/service.go`; widen the doc comments of `StageRefresh`, `DetailProviderClientRejected`, `DetailProviderRejected`, `DetailProviderUnavailable`, `DetailProviderResponseInvalid`, `DetailSessionConfiguration` and `DetailRefreshedTokenExpired` in `internal/domain/tokenexchange/diagnostic.go`, and of their counterparts in `internal/domain/oauth2session/errors.go`, to service-account token requests, where `invalid_grant` is `provider_rejected`, because `docs/reference/telemetry.md` is generated from them (R13; FR-027, FR-032)
- [ ] T055 Run `just check`, `just test` and `just test-integration-postgres`

**Checkpoint**: Foundation ready

---

## Phase 3: User Story 4 - Unusable or unsafe credentials are refused when they are written (Priority: P1)

**Goal**: Every credential of the new formats is validated on the write, stored as its document with its summary, and refused with a constant message when a rule fails.

**Independent Test**: Submit each valid and invalid credential to create and update and check the answer, the stored state and the logs (Scenarios 4.1–4.5; 4.6 completes in Phase 4).

### Tests for User Story 4

- [ ] T056 [P] [US4] Write table tests in `internal/domain/model/service_account_credential_test.go`: one case per rule of contracts/admin-api.md § 5 for each format; the kind and format matrix; a member of another format; documents round-trip through encode and decode; the summary per format; no message, `String`, `GoString` or `LogValue` output holds a submitted value; a fuzz test for the Google input (FR-002 to FR-008, FR-011, FR-013)
- [ ] T057 [P] [US4] Write tests in `internal/domain/model/service_account_test.go` for `ValidateServiceAccountKind` and for `StatusAt` of a credential without expiry (FR-002, FR-014)
- [ ] T058 [P] [US4] Write tests in `internal/domain/thirdparty/service_account_service_test.go`: create and rotate per format; a format change within the kind; a kind change refused; a client-secret rotation detected and a repeated write changing nothing; the insecure flag reaching the URL rule; the audit key sets of contracts/observability.md § 1 with `subject` and `client_email` rendered by the principal policy and no secret in any record (FR-009, FR-031; R8, R18)
- [ ] T059 [P] [US4] Write handler tests in `internal/adapters/http/handlers/admin/service_accounts_handler_test.go`: strict decoding of the new members, the body error for an unknown member, each `400` message, no secret in any response (FR-008, FR-011)
- [ ] T060 [P] [US4] Extend `tests/integration/service_account_encryption_test.go`: each new document round-trips under the service context and fails under another (SR-002)

### Implementation for User Story 4

- [ ] T061 [US4] Add `PrivateKeyID` to the result of `ParseGoogleServiceAccountKey` in `internal/domain/model/google_service_account.go` (R5; FR-006)
- [ ] T062 [US4] Implement in `internal/domain/model/service_account_credential.go`: the input members with redacted `LogValue`, `String` and `GoString`; `ServiceAccountKind.AcceptsFormat`; the token endpoint URL rule of R6; validation per format with the constant messages; the credential documents and `DecodeServiceAccountCredential`; the summary per format; citing data-model.md `Service Account.Credential`, `Service Account.Summary`, `Service Account.CredentialExpiresAt` and, in § Credential input and validation, `private_key.issuer`, `private_key.subject`, `private_key.audience`, `private_key.key_id`, `private_key.token_endpoint`, `private_key.algorithm`, `private_key.private_key_pem`, `google_service_account_json.service_account_json`, `client_secret.client_id`, `client_secret.client_secret`, `client_secret.token_endpoint_auth_method`, `private_key_jwt.client_id`, `private_key_jwt.key_id`, `private_key_jwt.private_key_pem`, `signed_jwt.use` and `signed_jwt.jwt` (FR-002 to FR-008, FR-011, FR-012)
- [ ] T063 [US4] Accept both kinds in `ValidateServiceAccountKind` in `internal/domain/model/service_account.go` (data-model.md `Service Account.Kind`; FR-002)
- [ ] T064 [US4] Add the new secret-bearing types to `credential-types` in `.golangci.yml` (LOGGING.md § 6.4; R18)
- [ ] T065 [US4] Implement in `internal/domain/thirdparty/service_account_service.go`: the rotation rule of R8 with `crypto/subtle`, the new `credential_rejected` reasons, and `CredentialSummary.LogValue` in `internal/domain/model/service_account_credential.go` as contracts/observability.md § 1 states, for data-model.md `Service Account.Version` and `Service Account.Summary` (FR-009, FR-031; SR-002)
- [ ] T066 [US4] Complete input parsing and rendering in `internal/adapters/http/handlers/admin/service_accounts_handler.go` to match `api/admin/openapi.yaml` (API-002, API-003, API-006)
- [ ] T067 [US4] Run `just check`, `just test` and the specs of Scenarios 4.1–4.5 in `tests/e2e/service_account_credential_validation_test.go`

**Checkpoint**: Credentials of every format can be stored and are refused when invalid

---

## Phase 4: User Story 2 - An agent obtains a token from a provider that accepts signed assertions (Priority: P1)

**Goal**: A `private_key` account signs an assertion per request and exchanges it for a token with the effective scopes.

**Independent Test**: Register a `private_key` account with an EC key and one with an RSA key, exchange a linked agent's self token and inspect the request at the mock (Scenarios 2.1–2.3, 4.6).

### Tests for User Story 2

- [ ] T068 [P] [US2] Write tests in `internal/domain/oauth2session/jwt_bearer_source_test.go`: dispatch by format with the assertions of the Step 3 `signed_jwt` tests unchanged; an account without a summary format refused; the `private_key` request of contracts/token-request.md § 2 (grant type, assertion claims, `scope` as parameter, no `scope` claim); an undecodable document, a wrong encryption context, a document whose format differs from the summary's and one of the other kind as `ErrServiceAccountDecryption`, with nothing sent; document bytes cleared (FR-016, FR-018, FR-023)
- [ ] T069 [P] [US2] Extend the dependency allow-list test of the service-account session types in `internal/domain/oauth2session/` to allow the two HTTP clients and the service reader and to keep refusing human dependencies (R11)

### Implementation for User Story 2

- [ ] T070 [US2] Implement the `private_key` path in `internal/domain/oauth2session/jwt_bearer_source.go`: the JWT-bearer request takes an assertion string from a function value, which today signs with the account's key; refuse a document whose format differs from the summary's or does not belong to the kind (R10, R11; FR-018, FR-023)
- [ ] T071 [US2] Run `just check`, `just test` and the specs of Scenarios 2.1–2.3 and 4.6

**Checkpoint**: The generic signing path works end to end

---

## Phase 5: User Story 1 - Two agents share one Google service account and each receives its own narrowed token (Priority: P1) 🎯 MVP

**Goal**: A Google key file serves several agents; each receives a provider token for exactly its scopes, cached per agent and reused inside its lifetime.

**Independent Test**: Register one Google-format account, grant two agents different permission sets, exchange each agent's self token and inspect the mock's requests and the tokens returned (Scenarios 1.1–1.5).

### Tests for User Story 1

- [ ] T072 [P] [US1] Extend `internal/domain/oauth2session/jwt_bearer_source_test.go` with the Google request of contracts/token-request.md § 2: RS256, `kid` = `private_key_id`, `iss` = `client_email`, `aud` = `token_uri` as one string, `scope` claim, no `sub`, no `scope` parameter, request sent to `token_uri` (FR-018)
- [ ] T073 [P] [US1] Write tests in `internal/domain/storage/user_session_test.go` and `internal/domain/oauth2session/service_account_session_test.go` for the reuse rule of data-model.md `Service Account Session`, Reuse rule: per narrowing, the 60 s margin, a token without a stated lifetime handed out and not stored with an existing row left as it is, concurrent requests sharing one token request, two agents on one account never sharing a session; over three simulated hours with one-hour tokens, no expired token and one token request per renewal (FR-024, FR-025; SR-006; SC-003, SC-004)

### Implementation for User Story 1

- [ ] T074 [US1] Implement the Google path in `internal/domain/oauth2session/jwt_bearer_source.go`, parsing the stored JSON with `ParseGoogleServiceAccountKey` for each request (R5, R10)
- [ ] T075 [US1] Select the reuse rule from the account's narrowing, and hand out a token without a stated lifetime without storing a session, in `internal/domain/oauth2session/service_account_session.go`, for data-model.md `Service Account Session.RequestedScopes` and `Service Account Session.AccessTokenExpiresAt` (R13; FR-025)
- [ ] T076 [US1] Run `just check`, `just test` and the specs of `tests/e2e/service_account_google_assertion_test.go`

**Checkpoint**: Journey 1, steps 2 to 11, works

---

## Phase 6: User Story 3 - An agent obtains a token through the client-credentials grant (Priority: P1)

**Goal**: A `client_credentials` account requests a token at its service's token endpoint with a secret or a `private_key_jwt` client assertion, and grant writes accept the kind.

**Independent Test**: Register one account per authentication variant, exchange a linked agent's self token and inspect the request at the mock (Scenarios 3.1–3.4).

### Tests for User Story 3

- [ ] T077 [P] [US3] Write tests in `internal/domain/oauth2session/client_credentials_source_test.go`: the three requests of contracts/token-request.md § 2 (basic, post, `private_key_jwt` with a one-element `aud` array and no secret); a discovery-backed service uses the guarded client; the service's authorization parameters are sent, without a reserved name, `client_assertion` or `client_assertion_type`; a discovery-backed service sends exactly one `resource`; a missing token endpoint, a non-loopback `http://` endpoint of a service of flavor `google`, and a missing or duplicated `resource` are `configuration` and send nothing; a document whose format differs from the summary's is `ErrServiceAccountDecryption` and sends nothing; a failed service read is `repository_unavailable` (FR-019, FR-027)
- [ ] T078 [P] [US3] Write tests in `internal/domain/model/service_account_test.go` and `internal/domain/consent/agent_grant_test.go`: `CeilingContains` compares literally for `client_credentials`; a linked `client_credentials` account passes the kind check at the grant write; an unknown kind stays refused in both. In `internal/domain/tokenexchange/agent_subject_grant_test.go`, change the case "kind without grammar" from `client_credentials` to a kind no release offers, add a case that a `client_credentials` account within its ceiling is permitted, and assert that the set of agent-subject denial codes is the one of Step 3 (FR-010, FR-028, FR-030)

### Implementation for User Story 3

- [ ] T079 [US3] Implement `ClientCredentialsSource` in `internal/domain/oauth2session/client_credentials_source.go` with a one-method service reader, the form-encoded Basic credentials of RFC 6749 §2.3.1, the client assertion of R10, the URL rule of R6 before every request, the service parameters of R11, the client choice of T004b and the format check of R11 (R6, R11; D8; FR-019, SR-003, SR-007)
- [ ] T080 [US3] Apply the literal comparison to `client_credentials` in `ServiceAccount.CeilingContains` in `internal/domain/model/service_account.go`, for data-model.md `Service Account.Scopes` (R17; FR-030)
- [ ] T081 [US3] Run `just check`, `just test` and the specs of `tests/e2e/service_account_client_credentials_test.go`

**Checkpoint**: Both kinds and all five formats work

---

## Phase 7: User Story 5 - Expiry, provider behaviour and provider failures are handled without handing out a wrong token (Priority: P2)

**Goal**: Renewal, excess scopes and every failure class behave as specified, and the status resource shows the last token request.

**Independent Test**: Let the mock issue short-lived tokens, broader scopes, error responses and malformed responses in turn, and check each exchange result, the audit record and the account's status (Scenarios 5.1–5.9).

### Tests for User Story 5

- [ ] T082 [P] [US5] Extend `internal/domain/oauth2session/service_account_session_test.go`: a failed source leaves the session and caches nothing; a success and a failure are each recorded once per acquisition with the account version and the class of R16; a failed recording writes the `Warn` record of contracts/observability.md § 3 and does not change the result; nothing is recorded for `signed_jwt`; excess scopes from a provider's `scope`; the exact key set of `session.service_account.obtained` for a stored token and, without `session_id`, for a token without a stated lifetime; nothing recorded for a token that could not be stored or expired before release; the source is not called when the ceiling, link or status check refuses or a reusable session exists (FR-015, FR-017, FR-022, FR-026, FR-032)
- [ ] T083 [P] [US5] Write tests in `internal/adapters/http/enduser/oauth2_token_test.go` for each failure class: the exact key set of the exchange record of contracts/observability.md § 2, level `Error`, the constant error body, and the absence of the assertion, the client assertion and the provider's description and body; no failure class yields a denial code, an `error_uri` or a `subject_category` (FR-028, FR-029, FR-032; SR-008)
- [ ] T084 [P] [US5] Write tests in `internal/domain/thirdparty/service_account_service_test.go` and `internal/adapters/http/handlers/admin/service_accounts_handler_test.go`: `last_token_request` rendered for each state of data-model.md `Last Token Request`, omitted without facts, and the derived status unchanged by a failure (FR-014, FR-015; API-005)

### Implementation for User Story 5

- [ ] T085 [US5] Record the last-token-request fact in `acquire` of `internal/domain/oauth2session/service_account_session.go`, after `obtain` returns and outside the session transaction, with the time taken when `obtain` returns, best effort with the `Warn` record; map the error to the class with one function that follows the table of contracts/observability.md § 4 (R16; D2)
- [ ] T086 [US5] Carry `LastTokenRequest` through `ServiceAccountView` in `internal/domain/thirdparty/service_account_service.go` and render `last_token_request` in `internal/adapters/http/handlers/admin/service_accounts_handler.go` (API-005)
- [ ] T087 [US5] Run `just check`, `just test` and the specs of `tests/e2e/service_account_token_request_failures_test.go`

**Checkpoint**: All 27 scenarios pass

---

## Phase 8: Documentation

- [ ] T088 [P] Describe in `docs/guides/manage-agents-and-services.md` the two kinds and five formats, what each summary shows, narrowing by requested scope and `excess_scopes`, renewal, the failure classes with what an administrator does for each with the matching exchange-record name, `last_token_request`, how to end the use of a cached token after a service's token endpoint changed, and that the broker signs assertions for the provider's token endpoint only (FR-033)
- [ ] T089 [P] Write `docs/guides/google-docs-service-account.md` following Journey 1, with the provider facts of FR-034, and link it from the documentation navigation under `assets/docusaurus/` (FR-034; SC-008)
- [ ] T090 [P] Update `docs/concepts/token-exchange.md` (what an MCP receives for an agent), `docs/concepts/glossary.md` and `docs/api/enduser-api.md` for a provider-issued token and the server error of a failed token request (FR-033)
- [ ] T091 Run `just telemetry-doc` and commit `docs/reference/telemetry.md` (AGENTS.md, Development Workflow)

---

## 🔒 Phase N: Constitution Compliance [MANDATORY]

### Design Preconditions Verification [MANDATORY]

- [ ] T092 Verify that every task traces to a requirement, a scenario or a binding constraint (Feature Scope & Deferred Findings)
- [ ] T093 Verify that the glossaries of `ARCHITECTURE.md` and `AGENTS.md` hold the five new and ten revised terms (Principle V)
- [ ] T094 Verify that no configuration key was added and that `examples/config/README.md` needs no new reference (Principle VII)
- [ ] T095 Verify that both OpenAPI documents hold the design at `4.5.0` and `3.3.2` (Principles IV, X)
- [ ] T096 Verify that the PR description references the maintainer's approval of the items of T022 (Principle X)
- [ ] T097 Verify that migration `066` is the only schema change and is documented (Principle IX)
- [ ] T098 Verify that spec.md's journeys link to their scenarios and agree with the OpenAPI documents, including decoded assertions (Principle XIV)
- [ ] T099 Verify that all 27 scenarios have an E2E spec with realistic expectations and no `XIt`, `PIt`, `Skip()` or red-phase comment (Principle XIII)
- [ ] T100 Verify that every new log event and span is in contracts/observability.md and that no metric instrument was added (Principle XV)

### Implementation Phase Verification [MANDATORY]

**Feature Scope**:
- [ ] T101 Verify that no unrelated remediation was added and that approved issue URLs appear only under Future Work (Feature Scope & Deferred Findings)

**API & Documentation** (Principles IV, X):
- [ ] T102 [P] Verify that the handlers match the OpenAPI documents exactly, including every validation message and example; run `just openapi-validate` and `just openapi-routes`
- [ ] T103 [P] Verify that `docs/reference/api.md` and `docs/api/enduser-api.md` match the documents

**Architecture & Documentation** (Principle II):
- [ ] T104 Verify that `ARCHITECTURE.md` describes the token request, the kinds and formats, renewal and the storage change
- [ ] T105 [P] Verify that the ADR in `adrs/` has status Accepted and agrees with the implementation; revise it in this PR where they differ

**Configuration** (Principle VII):
- [ ] T106 [P] Verify that the broker reads no new setting and that the Helm chart is unchanged and that this is correct

**Database & Persistence** (Principle IX):
- [ ] T107 [P] Verify the migration's number, naming, atomicity and explicit columns, and that apply, rollback and re-apply are tested on PostgreSQL
- [ ] T108 [P] Verify that the new repository and the changed statements are tested on PostgreSQL with the production migrations and follow `docs/STORAGE_EXTENSION_GUIDE.md`
- [ ] T109 Verify that domain services use the focused ports and that domain and HTTP unit tests use focused port doubles

**Security** (Principles I, III):
- [ ] T110 Verify that every step from decryption to session storage fails closed, with no fallback to another account, credential or earlier token, that this feature adds no setting that weakens a check, that the existing `security.skip_thirdparty_https_validation` stays off by default and permits only an HTTP token endpoint, and that certificate verification cannot be switched off for token requests (SR-001, SR-003)
- [ ] T111 [P] Verify that parsing, signing and fingerprinting use only Go `crypto/*` and `lestrrat-go/jwx/v4`, and that only RS256 and ES256 are offered (SR-004)
- [ ] T112 [P] Verify that the delegation check decrypts nothing, signs nothing and calls no provider (SR-009), and that the requested scopes are always exactly the effective scopes (SR-005)
- [ ] T113 [P] Verify that token requests follow no redirect, are bounded in time and size, and go only to the stored endpoint (SR-007)

**Coding Standards** (Principle XV):
- [ ] T114 Verify the new and changed log calls and spans against the review checklists of `coding-standards/LOGGING.md` and `coding-standards/OPENTELEMETRY.md`
- [ ] T115 Verify that the required tests exist: keys, secrets, key files, assertions and provider tokens absent from logs and spans; exact key sets; the token-request span with no attribute other than `error.type`
- [ ] T116 Verify that no lint or standard check was disabled and that the only deviation is covered by the LOGGING.md § 6.2 amendment

**Architecture Patterns** (Principles VI, XII):
- [ ] T117 Verify that handlers contain no decision logic, reach storage only through domain services, and that all wiring is in `internal/app/builder.go`

**Testing** (Principle VIII):
- [ ] T118 Verify that tests were written before the code they drive and changed minimally afterwards, and that no Bash script validates code correctness
- [ ] T119 Verify that unit and integration tests cover every validation rule, answer class, reuse condition and repository statement

**E2E Acceptance Testing** (Principle XIII):
- [ ] T120 Verify that each `It` maps to exactly one scenario and names it in a comment, with the structure `Describe` → `Context` → `It`
- [ ] T121 Verify that the E2E specs changed only in fixtures during implementation
- [ ] T122 Run `just test-e2e-backend`; all specs pass
- [ ] T123 Run `just verify` as the full gate of `CONTRIBUTING.md`

---

## Dependencies & Execution Order

### Phase Dependencies

- **Phase 0** → **Phase 1** → **Phase 2** (2a, 2b, 2c, 2d, 2g in parallel; 2f after 2c) → **Phase 2.7** → **Phase 2.5** → story phases → **Phase 8** → **Phase N**.
- T022 blocks Phase 2.7 and everything after it.

### User Story Dependencies

- **US4 (Phase 3)**: after Phase 2.5. No dependency on another story. Scenario 4.6 needs US2.
- **US2 (Phase 4)**: after US4, which stores the credential it signs with.
- **US1 (Phase 5)**: after US2; the Google format builds on the generic signing path.
- **US3 (Phase 6)**: after US4. Independent of US1 and US2.
- **US5 (Phase 7)**: after US1 and US2. Its scenarios use the Google and `private_key` formats, and renewal needs the reuse rule of T075.

### Within Each User Story

- Tests before the implementation they drive.
- Domain before handlers; handlers before the story's E2E run.

### Parallel Opportunities

- Phase 0: T002 and T003 with T001. T004a and T004b change the same file and run one after the other.
- Phase 2: T009, T013, T016, T018, T023, T024 with each other; T029 to T034 with each other after T026 to T028.
- Phase 2.7: T040, T041, T042.
- Phase 2.5: T045, T047, T049, T051, T053.
- Each story's test tasks marked [P].
- After US4: US2 and US3 by different people.

---

## Parallel Example: User Story 4

```bash
# Tests first, together:
Task: "Credential table tests in internal/domain/model/service_account_credential_test.go"          # T056
Task: "Service tests in internal/domain/thirdparty/service_account_service_test.go"                 # T058
Task: "Handler tests in internal/adapters/http/handlers/admin/service_accounts_handler_test.go"     # T059
Task: "Encryption round trips in tests/integration/service_account_encryption_test.go"              # T060
```

---

## Implementation Strategy

### MVP First

1. Phases 0, 1, 2 (with the approvals of T022), 2.7 and 2.5.
2. Phase 3 (US4), Phase 4 (US2) and Phase 5 (US1): a Google key file serves two agents with narrowed tokens.
3. **Stop and validate**: Scenarios 1.1–1.5, 2.1–2.3 and 4.1–4.6.

### Incremental Delivery

4. Phase 6 (US3): the `client_credentials` kind.
5. Phase 7 (US5): renewal evidence, failure classes and the status.
6. Phase 8 and Phase N.

The feature merges as one PR: Phase 0 and Phase 2.7 are separate commits inside it.

---

## Notes

- [P] tasks touch different files and do not depend on an incomplete task.
- Commit after each task or logical group, with a DCO sign-off.
- After a Go change under `internal/` or `cmd/`, run `just check` and the smallest matching test command.
- Test keys are generated at run time. No key material is committed.

---

description: "Task list for separate credential writes of services and service accounts (Admin API 5.0.0)"
---

# Tasks: Decouple the Credential Lifecycle of Services and Service Accounts from Entity Updates

**Input**: Design documents from `specs/20261213-205021-decouple-credential-lifecycle/`

**Prerequisites**: `plan.md`, `spec.md`, `research.md`, `data-model.md`,
`contracts/admin-credential-openapi.yaml`, `contracts/observability.md`, `quickstart.md`

**Tests**: Mandatory red-green-refactor under Constitution Principles VIII and XIII. Write each
test first, see it fail on a concrete assertion where it runs locally, then implement. Red-run
evidence is not required. The Docker-backed suite (`just test-integration-infra`) may first run in
CI on the pushed commit.

**Organization**: A refactoring phase, shared design and a foundation precede one phase per user
story in spec priority order. Paths are relative to the repository root. `[P]` means a different
file and no dependency on an unfinished task in the same batch.

**References**: `R<n>` is a section of `research.md`. "Check `<n>`" is a row of the named
write-outcome table in `data-model.md`. `US<n>.<m>` is Scenario `m` of User Story `n` in `spec.md`.
`contracts/...` and the other design documents are in the feature directory. Operation and
function names from `data-model.md` §Domain service operations are working names.

## 🔒 Feature Scope [MANDATORY]

- Every task cites a requirement, an acceptance scenario, a success criterion or a binding
  constraint of this feature.
- No task changes a configuration key, a Helm value or template, a CDK resource, ExtProc code, the
  End-User API or a React component (R21). No task adds a compatibility mode for Admin API 4.x
  (FR-030), a delete on a credential resource (FR-016), a check of a credential against its
  provider (#695), or ETag support for agents, capability groups or permission sets (spec, Out of
  Scope).
- No task adds a conversion of a manual service to a discovery-backed client. The configuration
  write gets only the `409` of FR-010 (a) in front of the present rule (FR-010; R7; spec,
  Clarifications, Session 2026-12-14, analysis remediation).
- The maintainer confirms the contract and the Review Items of `plan.md` in writing before
  Phase 2f and Phase 2.5 start (T011; spec API-005; Principle X).
- Existing E2E and integration suites change request bodies and response assertions only. Their
  scenarios and their 1:1 mapping to their own specifications stay (R20).
- Findings outside this scope are described to the user, not corrected here. Only user-approved
  issue URLs are recorded, under the `Future Work` note in this file.

---

## Phase 0: Pre-implementation Refactoring [OPTIONAL]

**Purpose**: Split configuration validation from credential-state validation without a change of
behaviour, so that Phases 3 to 5 can change the rules in reviewable steps (R2; plan §Implementation
Phase Overview).

**📝 REVIEW DISCIPLINE**: Commit this phase separately, ahead of the feature commits in the same PR.

- [X] T001 Read `internal/AGENTS.md`, `internal/domain/AGENTS.md`, `internal/ports/AGENTS.md`, `internal/adapters/AGENTS.md`, `tests/AGENTS.md`, `tests/e2e/AGENTS.md` and `tests/integration/AGENTS.md`. Then list every rule that `ValidateForCreate` and `ValidateForUpdate` in `internal/domain/model/thirdparty_oauth2_provider.go` apply, in call order, and classify each as configuration or credential state by the field groups of `data-model.md` §ThirdpartyOAuth2Service. Write the list to the `## Design notes` section of `specs/20261213-205021-decouple-credential-lifecycle/tasks.md` (R2; FR-006).
- [X] T002 Add characterisation tests to `internal/domain/model/thirdparty_oauth2_provider_test.go`: one table over the seven modes of `data-model.md` §Credential modes, for create and for update, that asserts the present result of `ValidateForCreate` and `ValidateForUpdate` (no error, or the exact error) for a valid case and for each credential rule of the list of T001. The tests pass before T003 (R2; plan §Unit & Integration Tests; Principle VIII).
- [X] T003 In `internal/domain/model/thirdparty_oauth2_provider.go`, split the validation into one function for configuration and one for credential state. `ValidateForCreate` and `ValidateForUpdate` call both in the present order. Change no exported identifier, no error text and no call site (R2).
- [X] T004 Run `just check` and `just test`. Confirm that no existing test changed except the additions of T002 in `internal/domain/model/thirdparty_oauth2_provider_test.go`, and commit Phase 0 on its own (R2; constitution, Task List Requirements).

**Checkpoint**: Validation is split, all existing tests pass, no behaviour changed.

---

## Phase 1: Setup

- [X] T005 Confirm that `066` is the next free number in `migrations/`, that `.specify/feature.json` selects `specs/20261213-205021-decouple-credential-lifecycle`, and that the feature needs no new module in `go.mod` (DB-002; plan §Technical Context).

---

## 🔒 Phase 2: Design Preconditions (Blocking Prerequisites) [MANDATORY]

**Purpose**: Domain, configuration, API, database, journey, E2E and observability design before
feature code.

**⚠️ CRITICAL**: No feature code before this phase completes. Phase 0 is not feature code.

### Phase 2a: Domain Model & Glossary [MANDATORY]

**Constitution Reference**: Principles II, V

- [X] T006 Verify `specs/20261213-205021-decouple-credential-lifecycle/data-model.md` against `spec.md` §Domain Model and FR-001 to FR-037: the field groups and the new field of the service aggregate, the five invariants, the filesystem binding key, `ServiceCredentialMetadata`, the derived predicates (with "holds an operator secret"), the seven credential modes, and each write-outcome table. Correct `data-model.md` only where it contradicts the spec (Principle V).
- [X] T007 Add Configuration Write, Credential Write, Service Credential, Credential Metadata and Token Destination to the glossary of `ARCHITECTURE.md` §12 and to the Domain Glossary table of `AGENTS.md`, with the definitions of `data-model.md` §Glossary entries (spec §Domain Model; API-007; Principle V).

**Checkpoint**: Domain model verified, glossary updated.

### Phase 2b: Configuration Design [MANDATORY]

**Constitution Reference**: Principle VII

- [X] T008 Confirm that no configuration parameter changes: no change to `internal/ports/config.go`, to a key in `docs/configuration.md`, to a file in `examples/config/` other than the sentence of T104, or to values and templates in `charts/agentic-identity-broker/`. The chart's existing migration Job applies `066`. Record the result in the `## Design notes` section of `specs/20261213-205021-decouple-credential-lifecycle/tasks.md` (R21; spec, Out of Scope; Principle VII).

**Checkpoint**: No configuration or Helm change, confirmed.

### Phase 2c: API Design [MANDATORY]

**Constitution Reference**: Principles II, IV, X

- [X] T009 Merge `specs/20261213-205021-decouple-credential-lifecycle/contracts/admin-credential-openapi.yaml` into `api/admin/openapi.yaml`: `info.version` `5.0.0`; the description section "Credential resources (Admin API 5.0.0)" with its migration table; the two `credential` path items with their examples; `CredentialIfMatch`, `ServiceETag`, and the UUID-only path parameters `ServiceUuid` and `ServiceAccountUuid` of the two credential writes; `ServiceCredentialMetadata` (the read-only block; no schema is named `ServiceCredential`), `ServiceCredentialEcho` (the echoed block of `ServiceUpdateRequest`, every member optional, no secret), `ServiceCredentialCreateRequest` and the closed `ServiceCredentialWriteRequest`; the changed `Service`, `ServiceCreateRequest`, `ServiceUpdateRequest` and `ServiceAccountUpdateRequest`; and the new `400` and `409` examples on the four changed operations, with one `409` example for each of the six fixed messages of the service configuration write and the `400` example of a credential write addressed by canonical ID (R17; FR-037). Remove `StoredServiceCredentialsRequest`, `ManualStoredServiceCredentialsRequest`, `ManualStoredServiceSecretRetentionRequest` and the section "Stored Client Secret Retention (Admin API 3.2.0)"; fold `ServiceCredentialMetadataBoundary` and `FilesystemServiceFields` into the new schemas. Keep the enums and nullability of `data-model.md` `ServiceCredentialMetadata.credential_source`, `ServiceCredentialMetadata.client_registration`, `ServiceCredentialMetadata.token_endpoint_auth_method`, `ServiceCredentialMetadata.client_id`, `ServiceCredentialMetadata.secret_stored`, `ServiceCredentialMetadata.managed_by` and `ServiceCredentialMetadata.changed_at`. Leave every other operation unchanged (API-001 to API-004; FR-030; R20; Principles IV, X).
- [X] T010 Verify the merged `api/admin/openapi.yaml` against Journeys 1 to 5 of `spec.md` and the fixed messages of R17: status codes, `ETag` and `If-Match`, bodies and message text. Run `just openapi-validate`, which validates the document and its examples, and parse each example Google JSON key with `model.ParseGoogleServiceAccountKey` in a throwaway test that is not committed: each key passes, and each has `client_email`, `private_key`, `token_uri` and `client_id`. Confirm by search that the text `REDACTED` occurs only in sentences that say it is refused, and in no example or enum, and that `api/enduser/openapi.yaml` is unchanged (API-001, API-004, API-008; FR-012; quickstart §6).
- [X] T011 Present the merged contract and the Review Items of `specs/20261213-205021-decouple-credential-lifecycle/plan.md` to the maintainer and get a written answer for each of the fourteen open items (API-CONTRACT, API-OPERATOR, API-ECHO, DEC-LEVEL, DEC-DCR-TIME, DEC-AUDIT, DB-059, ADR-NEW, TEST-RETENTION, FS-BINDING, DEC-DCR-REREG, CRED-WRITE-UUID, GOOGLE-LEAVE, FLAVOR-OMIT). Stop until the answer is given. SPEC-DISCOVERY and DEC-LEAVE-DISCOVERY were answered on 2026-12-14 and are in `spec.md` FR-010; give them to T012 with that date. For a corrected item, change the design documents, `api/admin/openapi.yaml` and this file before any later task starts. When every item is answered, replace `Draft` in the `**Status**` line of `spec.md` with the approval and its date (API-005; Principle X; constitution, Feature Scope).
- [X] T012 Write `adrs/<UTC creation time>-separate-credential-writes.md` with status "Accepted" (Context, Decision, Consequences): the rule of FR-001 to FR-004 for every Admin API entity that holds secret material, the two credential resources, the destination rule, the conversion rule, Google-flavor handling, the filesystem binding key (FR-035), the DCR re-registration exception (FR-036), credential writes by UUID (FR-037), required `If-Match` on credential writes, the read shape without a placeholder, and the maintainer's answer to each of the sixteen Review Items with its date (fourteen from T011, two from 2026-12-14). Add the supersession note that names the new ADR to `adrs/20261202-083036-service-put-keeps-stored-client-secret.md` (superseded) and to `adrs/041-oauth2-client-secret-file-overrides.md`, `adrs/044-client-registration-independent-of-authentication.md`, `adrs/040-protected-resource-discovery-and-dcr.md` and `adrs/20261125-154231-service-accounts-stored-jwt.md` (partly superseded, with the part that R19 names). Add the ADR to `ARCHITECTURE.md` §10 and to the ADR Decision Index of `AGENTS.md`, and correct the index rows of the five ADRs (FR-004; API-006; R19; Principle II).
- [X] T013 After T012, add the Admin API `5.0.0` paragraph to the API versioning text of `ARCHITECTURE.md` §5: a breaking change on the existing routes, no compatibility endpoint, the removed and added members, and the link to the new ADR (API-007; FR-030).

**Checkpoint**: Contract merged and confirmed in writing; ADR accepted with the confirmation.

### Phase 2d: PostgreSQL Schema Design [MANDATORY]

**Constitution Reference**: Principle IX

Read `adrs/20261204-150000-postgres-only-storage.md` and `tests/integration/AGENTS.md` first.

- [X] T014 Verify the schema of `data-model.md` §PostgreSQL schema against DB-001 to DB-003: one nullable column as `data-model.md` `ThirdpartyOAuth2Service.CredentialChangedAt` defines it, no default, no backfill, no index, one atomic pair `migrations/066_add_service_credential_changed_at.{up,down}.sql` without `-- migrate:no-transaction`, and the bounded lock retry of `migrations/062_client_identity_epoch.up.sql`. Confirm that `service_accounts` needs no change (R13, R16; Principle IX).
- [X] T015 [P] Write `tests/integration/migrations/service_credential_changed_at_migration_test.go` (build tag `integration`): apply through `065` and insert a stored confidential service with ciphertext, a set transition marker, a session with `upstream_client_id`, and a service account with encrypted JWT and summary; apply `066`, roll it back and apply it again. Assert that the column exists only after the up migration, that every existing service row has `credential_changed_at IS NULL`, and that `client_secret_encrypted`, `credential_source_transitioned`, the session's `upstream_client_id`, and the service account's `credential_encrypted`, summary and derived status are byte-identical before and after each step. Use explicit column lists (DB-001 to DB-003; FR-032; SC-008; the upstream authentication leg on a pre-upgrade service runs in T023 US4.6 on the E2E production bootstrap).
- [X] T016 After T011 confirms DB-059, create `migrations/066_add_service_credential_changed_at.up.sql` and `migrations/066_add_service_credential_changed_at.down.sql` as `data-model.md` §PostgreSQL schema states, and run `go test -count=1 -tags=integration ./tests/integration/migrations/...` until T015 passes (DB-002; R16).

**Checkpoint**: Migration `066` exists and is tested in both directions.

### Phase 2e: Frontend/Design System Review [MANDATORY IF FRONTEND]

Not applicable. The feature changes no React component, so no design-system review, Wireloom
sequence, Playwright test or screenshot applies (spec, Out of Scope; R21; Principle XI).
`tests/e2e/frontend/service_icons_test.go` changes only the Admin API request bodies that seed its
services (T098).

### Phase 2f: E2E Acceptance Test Design [MANDATORY]

**Constitution Reference**: Principles XIII, XIV

Start after T011. Each `It()` is preceded by
`// Scenario N from specs/20261213-205021-decouple-credential-lifecycle/spec.md (User Story M)` and
uses the description of `plan.md` §Scenario Mapping. Each scenario registers its service through
the Admin API and, where it states an effect at the provider, connects a user through the mock
provider and reads the client ID and secret from `Upstream.GetTokenRequests`.

Create bodies come from `fixtures.CredentialServiceRequest`, `fixtures.ValidGoogleServiceRequest`
and `fixtures.ValidGitHubServiceRequest` only, so that T043 changes their shape in one
place. US2.9 and US3.13 build their create body in the test, because the body shape is their
subject.

- [X] T017 Review Journeys 1 to 5 in `specs/20261213-205021-decouple-credential-lifecycle/spec.md` against their linked scenarios and `api/admin/openapi.yaml`: each HTTP exchange, the ETag sequence, the error messages, the decoded header and claims of token T2, and the statement that no configuration block applies. Record findings in the `## Design notes` section of this file; change `spec.md` only with the user's approval (Principle XIV).
- [X] T018 [P] Add to `tests/e2e/fixtures/services.go` the builder `ServiceCredentialWrite(mode, ...)` with one body for each operator mode of `data-model.md` §Credential modes, with synthetic secrets that are distinct strings. Add to `tests/e2e/fixtures/service_account.go` a builder of the credential document for the account's credential resource. (plan §Test Data Strategy; FR-011, FR-020).
- [X] T019 [P] Add to `tests/e2e/helpers/oauth2_credential_journey.go` the calls that read and write `/api/services/{service-id}/credential` with an optional `If-Match` and return the response with its `ETag`, and an upgrade-seed helper built on `bootstrap.NewPostgresFixtureAtVersion(ctx, 65)` that inserts a pre-migration stored confidential service row at schema `065` (encrypted with the test server's encryption setup) and upgrades the database via `fixture.MigrateTo(66)` before starting the broker (plan §Helper Utilities; US4.6; FR-024, FR-032; SC-008).
- [X] T020 [P] [US1] Write the seven `It()` blocks of User Story 1 in `tests/e2e/service_configuration_write_test.go` under `Describe("Service configuration write")`, one `Context` per credential mode. US1.1 sends the read response back with a new `icon_svg`, passing the read `ETag` in `If-Match` because the shared create fixture includes `protected_resources` (and verifies that a service without `protected_resources` succeeds without `If-Match`). US1.3 changes `display_name` after removing the mounted credential file before the write. US1.2 also sends the write without `oauth2_flavor` and asserts that the flavor stays `google`. US1.5 and US1.7 use the protected-resource mock documents of `tests/e2e/fixtures/protected_resource.go` (omitting read-only `endpoints` and `discovery.client_method`); US1.7 changes the issuer of a DCR service without sessions and asserts the new client ID, a new `changed_at`, an `ETag` that advanced by one, and the new client in the next token request. Assert status, `ETag`, the `credential` block with `changed_at`, and the credentials that the provider received (US1.1 to US1.7; FR-005, FR-006, FR-036; SC-001, SC-002).
- [X] T021 [P] [US2] Write the twelve `It()` blocks of User Story 2 in `tests/e2e/service_configuration_write_refusal_test.go` under `Describe("Service configuration write refusals")`. Scenarios with variants (US2.3, US2.4, US2.8, US2.9, US2.10) check each variant inside their one `It()`. US2.11 registers a discovery-backed service with the protected-resource mock documents of `tests/e2e/fixtures/protected_resource.go` and sends a configuration write without `discovery.resource_url`. US2.12 configures the two `credential_files` bindings `files-a` and `files-b` and checks the rename to `files-b`, the rename to an unbound ID and a token-endpoint change, each `409`, and a `display_name` change, `200`. Assert the status, the exact message of R17, the unchanged `ETag` and service, the absence of the submitted value in the body, for US2.7 that the discovery mock received no request, and for US2.11 that the discovery-selected client is unchanged. For every refusal, a user connection after it sends the client ID and secret of before the refusal to the mock provider (US2.1 to US2.12; FR-007 to FR-010, FR-034, FR-035; SC-006).
- [X] T022 [P] [US3] Write the fifteen `It()` blocks of User Story 3 in `tests/e2e/service_credential_write_test.go` under `Describe("Service credential write")`. Assert the `200` body without a secret, the new `ETag` and `changed_at`, the unchanged configuration members, and the credentials that the provider received; for refusals the unchanged credential, `changed_at` and `ETag`. Every write addresses the service by UUID. US3.1 also refreshes a session created before the rotation and asserts that the refresh request carries the new secret. US3.2 sends a Google key whose `token_uri` is another token path on the same host and asserts that the service read reports that endpoint while preserving an explicit valid path-bearing issuer. US3.7 also covers a service with stored `discovery.enable_discovery` and custom `metadata_url` (verifying discovered endpoints take precedence over conflicting explicit `endpoints`). US3.14 converts a Google-flavor service to `standard` with a new issuer and endpoints, and sends the same conversion without `endpoints` first, which answers `400`. US3.15 rebinds a filesystem service from `files-a` to `files-b` (and verifies an unbound valid `canonical_id` is stored without file reads) and asserts the secret of `files-b` at the provider. US3.8 uses the DCR mock; US3.6 uses the CIMD mock. US3.12 uses an unknown UUID on PUT with a well-formed `If-Match` (and unknown UUID/canonical ID on GET) and asserts the API `{"error","message"}` envelope as well as `404` (`data-model.md` §Service credential write, checks 2 and 5) (US3.1 to US3.15; FR-011 to FR-017, FR-033, FR-035, FR-037; SC-004).
- [X] T023 [P] [US4] Write the six `It()` blocks of User Story 4 in `tests/e2e/service_credential_read_test.go` under `Describe("Service credential read")`. Assert every member of the `credential` block per mode, the absence of a `client_secret` member and of the text `REDACTED` in each raw body, and for US4.6: use the T019 `bootstrap.NewPostgresFixtureAtVersion(ctx, 65)` helper to seed a stored confidential service at schema `065`, run `fixture.MigrateTo(66)`, boot the broker against that upgraded database, assert `changed_at` is `null`, connect a user through the mock provider without any operator action to verify the provider receives the original client ID and secret (`SC-008`), and then assert a non-null `changed_at` after the next credential write (US4.1 to US4.6; FR-003, FR-018, FR-032; SC-003, SC-008).
- [X] T024 [P] [US5] Write the eight `It()` blocks of User Story 5 in `tests/e2e/service_account_credential_test.go` under `Describe("Service account credential")`, with the tokens of `tests/e2e/fixtures/service_account.go` and `helpers.ContainJWTMaterial` on every response. US5.5 verifies that repeating a valid stored JWT answers `200` with the same `ETag`, and that repeating an expired stored JWT fails validation with `400`. US5.7 registers a token that expires a few seconds ahead and waits for `failed` with `Eventually`; no fixed sleep. US5.8 uses unknown UUIDs on PUT with a well-formed `If-Match` (and unknown UUID/canonical ID on GET) and asserts the API `{"error","message"}` envelope as well as `404` (`data-model.md` §Service-account credential write, checks 2 and 4) (US5.1 to US5.8; FR-019 to FR-023).
- [X] T025 [P] [US6] Write the seven `It()` blocks of User Story 6 in `tests/e2e/credential_write_concurrency_test.go` under `Describe("Credential write concurrency")`. Each test performs the stated order of reads and writes with the ETags of the earlier reads and asserts `400`, `412`, `428`, `409` or `200`, and the state after it. US6.2 sends the earlier body without `If-Match` and without `protected_resources`, expects `200` and the rotated secret in the next token request, then sends it with `protected_resources` and the earlier `If-Match` and expects `412`, and also verifies that a `canonical_id` rename without `protected_resources` enforces a supplied `If-Match` (`412` when stale, `200` when current). US6.7 renames an account, creates a new one with the old canonical ID, and sends the stale write first to the canonical path (`400`) and then to the UUID path (`412`); the new account keeps its credential (US6.1 to US6.7; FR-024 to FR-027, FR-037; SC-007).
- [X] T026 [P] [US7] Write the three `It()` blocks of User Story 7 in `tests/e2e/service_credential_audit_test.go` under `Describe("Service credential audit")`. Build the server with `DomainEvents.Enabled`, read rows with `helpers.CommittedDomainEvents` as `tests/e2e/domain_event_ledger_test.go` does, and capture the JSON log. Assert the event identifier (`service.thirdparty.credential_changed`, `service.thirdparty.credential_rejected`), the keys of `contracts/observability.md` §1 (including the closed-set `reason` on US7.2, with no record for early HTTP refusals such as missing `If-Match` or stale version), the count of rows, and that no row and no log line contains a submitted or stored secret. US7.3 exercises one service as the representative of SC-005; T089 proves the count of 50 services (US7.1 to US7.3; FR-028, FR-029; SR-004; SC-005).
- [X] T027 Check the seven files in `tests/e2e/`: `Describe` → `Context` → exactly one `It()` per scenario (58 in total), scenario comments, a fresh server per test, a reachable failure call in each `It()`, no `XIt`, `PIt`, `XDescribe`, `PDescribe`, `XContext`, `PContext`, `Skip()` or red-phase comment. Run the command of `quickstart.md` §3 and confirm that each test except US1.5 and US5.1 fails on a concrete assertion; those two state present behaviour and pass (plan §Scenario Mapping). Add `file:line` to each row of `plan.md` §Scenario Mapping (Principle XIII; plan §Red Phase Requirements).

**Checkpoint**: Journeys reviewed; 58 E2E scenarios written; 56 fail semantically, and US1.5 and US5.1 pass.

### Phase 2g: Observability Design [MANDATORY IF TELEMETRY]

**Constitution Reference**: Principle XV

- [X] T028 Read `coding-standards/LOGGING.md` and `coding-standards/OPENTELEMETRY.md`, then verify `specs/20261213-205021-decouple-credential-lifecycle/contracts/observability.md` against them: the two event identifiers and levels, each key of §1.1 and §1.2 with the closed sets of `changes` and `reason`, the credential metadata group of §3, the two constant span names of §4, and §6. Confirm that the feature adds no metric instrument and no span attribute namespace, so that neither standard needs an amendment (FR-028, FR-029; SR-004, SR-005; R14, R18; Principle XV).
- [X] T029 Map each row of `contracts/observability.md` §7 to the test task that covers it (T030, T032, T033, T047, T048, T089, T090, and T093 for the row "Existing guards") and record the map, with each credential-handling path and each logged principal, in the `## Design notes` section of `specs/20261213-205021-decouple-credential-lifecycle/tasks.md` (LOGGING.md section 9; OPENTELEMETRY.md section 7).

**Checkpoint**: Observability design checked against the binding standards; every required test has
a task.

---

## Phase 2.7: Entity Boilerplate (New Entities) [SKIPPED]

Skipped. The feature adds no entity, repository or typed ID. The four new routes belong to two
existing handlers, and the E2E tests fail in the red phase against the present router without stub
handlers (plan §Implementation Phase Overview).

---

## Phase 2.5: Foundational Infrastructure

**Purpose**: The read view, the stored time, the column-scoped storage port, reads without
decryption, the new response shape and create with a nested `credential`. Every story needs them.

**⚠️ CRITICAL**: No user story work before this phase completes.

### Tests (write first)

- [X] T030 [P] Write `internal/domain/model/service_credential_metadata_test.go`: the derivation of each member for each of the seven modes of `data-model.md` §Credential modes and for a credential with no stored time; the three predicates of `data-model.md` §Derived predicates, including omitted block members and an explicit `null` method against a stored absent method (R5); and `LogValue` with exactly the group of `contracts/observability.md` §3, a CIMD client ID through `security.RedactURL`, and omitted `client_id`, method and `changed_at` where none is stored (FR-018; SR-005; `contracts/observability.md` §7).
- [X] T031 [P] Write `tests/integration/storage/infra/thirdparty_service_scoped_writer_test.go` (build tag `integration`, migrated database). Assert: `UpdateConfiguration` writes the configuration columns of R3 and leaves the seven credential columns byte-identical; `ReplaceCredential` writes the credential columns, `credential_changed_at` and only the destination, flavor and discovery columns that the entity changed, and leaves every other configuration column unchanged; both write `version + 1` only at the expected version and leave the row byte-identical on a version conflict; both keep `ErrIssuerChangeHasSessions` and `ErrResourceChangeHasSessions`; both answer `not_found`; `ReplaceCredential` stores the key-defined token endpoint and validated issuer (retained when nonempty, derived when empty) of a Google key and the new `canonical_id` of a filesystem rebind; `Create` and the read methods carry `credential_changed_at`. For a discovery-backed service through the full-row `Update`: an unchanged issuer leaves the client ID, the ciphertext and `credential_changed_at` byte-identical; a re-registration commits the new client ID, ciphertext and `credential_changed_at` in one statement at `version + 1`; a version conflict leaves the previous row and version, and a failed registration records only the `040-protected-resource-discovery-and-dcr` failure status columns while leaving active configuration, client ID, ciphertext, `credential_changed_at` and version unchanged (FR-001, FR-017, FR-025, FR-026, FR-035, FR-036; DB-004; R3, R9).
- [X] T032 [P] Add `storage.update_configuration.thirdparty_provider` and `storage.replace_credential.thirdparty_provider` to the span table of `internal/adapters/storage/postgres/span_test.go` (constant names, no attribute beyond `startStorageSpan`), and to `internal/adapters/storage/postgres/span_integration_test.go` the status cases for a version conflict and a missing service, equal to those of `storage.update.thirdparty_provider` (R18; `contracts/observability.md` §4, §7).
- [X] T033 [P] Add to `internal/domain/thirdparty/service_test.go`: `Describe` and `DescribeAll` return the entity with its secret still encrypted, call `Decrypt` zero times and write no `service.thirdparty.secret_decrypted` record; `Create` sets `CredentialChangedAt` to the request time, refuses the exact text `REDACTED` with `client_secret must not be a redaction placeholder` and stores nothing, and accepts `redacted`; a discovery create sets `CredentialChangedAt` when discovery stores a client (FR-003, FR-015, FR-018; SR-001; R11, R16; `contracts/observability.md` §7).
- [X] T034 [P] Add to `internal/adapters/http/handlers/admin/services_handler_test.go`: `GET`, list and create responses carry the `credential` block and no `client_secret`, top-level `client_id`, `credential_source`, `client_registration` or `token_endpoint_auth_method`, and the raw bodies do not contain `REDACTED`; a filesystem service has no `credential.client_id`; `POST` takes the first credential from `credential` with the creation defaults; `POST` with each of the five top-level members answers `400` with `<member> is not accepted here; use the credential member` and calls no domain operation; a protected-resource discovery create with `credential` answers `400` (FR-003, FR-018, FR-033, FR-034; R4, R17).

### Implementation

- [X] T035 Create `internal/domain/model/service_credential_metadata.go` with `ServiceCredentialMetadata`, its derivation from the entity, the three predicates and `slog.LogValuer`, and add `CredentialChangedAt` to the entity in `internal/domain/model/thirdparty_oauth2_provider.go`. Each member follows its definition in `data-model.md`: `ServiceCredentialMetadata.credential_source`, `ServiceCredentialMetadata.client_registration`, `ServiceCredentialMetadata.token_endpoint_auth_method`, `ServiceCredentialMetadata.client_id`, `ServiceCredentialMetadata.secret_stored`, `ServiceCredentialMetadata.managed_by`, `ServiceCredentialMetadata.changed_at` and `ThirdpartyOAuth2Service.CredentialChangedAt`. The value has no field for a secret, a digest or a file path (FR-018; SR-005; R1).
- [X] T036 Add `ThirdpartyOAuth2ProviderScopedWriter` with `UpdateConfiguration(ctx, entity, expectedVersion)` and `ReplaceCredential(ctx, entity, expectedVersion, identityChange)` to `internal/ports/thirdparty_provider.go`, with the contract of `data-model.md` §Ports and the `//repolint:drivenport` mark, and add it to the port catalogue of `internal/ports/AGENTS.md` (FR-001, FR-026; R3; Principle IX).
- [X] T037 Implement both methods in `internal/adapters/storage/postgres/thirdparty_provider.go` from two shared column lists, with a row lock, the version condition, the present session-count rules, `StorageError` wrapping and the two spans; add `credential_changed_at` to the explicit column lists of `Create`, of the full-row `Update` and of every read and to `internal/adapters/storage/postgres/thirdparty_provider_record.go`, with its mapping case in `internal/adapters/storage/postgres/thirdparty_provider_record_test.go`. The configuration statement names no column of the Service Credential group (`data-model.md` `ThirdpartyOAuth2Service.CredentialSource`, `ThirdpartyOAuth2Service.ClientRegistration`, `ThirdpartyOAuth2Service.TokenEndpointAuthMethod`, `ThirdpartyOAuth2Service.ClientID`, `ThirdpartyOAuth2Service.Secret`, `ThirdpartyOAuth2Service.CredentialSourceTransitioned`, `ThirdpartyOAuth2Service.CredentialChangedAt`); both statements write the Bookkeeping fields `ThirdpartyOAuth2Service.Version` and `ThirdpartyOAuth2Service.UpdatedAt`. Run T031 and T032 until they pass (FR-001, FR-017, FR-036; DB-004; R3, R18).
- [X] T038 Add the accessor for the new port to `internal/adapters/storage/factory.go`, to the `Storage` interface in `internal/app/builder.go` and to `tests/storagefake/storagefake.go` (repository field, accessor and the two methods on its provider fake), and name the port in the storage section of `internal/adapters/AGENTS.md` (R3; Principles IX, XII).
- [X] T039 Add a description for each of the two new spans to `docs/reference/telemetry-descriptions.yaml`, run `just telemetry-doc` and commit `docs/reference/telemetry.md` (R18; `contracts/observability.md` §4; quickstart §6).
- [X] T040 In `internal/domain/thirdparty/service.go`, add `Describe` and `DescribeAll` without decryption, add the scoped writer as a dependency of the provider service, set `CredentialChangedAt` in `Create` and in the discovery create path, and refuse the placeholder on create. Keep `Get`, `GetByIDs` and `GetForTokenAcquisition` for the token paths. Pass the port from `internal/app/builder.go` and fail the build of the app when the accessor returns nil, as for the discovery status writer (FR-003, FR-015; SR-001; R11, R16; Principle XII).
- [X] T041 In `internal/adapters/http/handlers/admin/services_handler.go`, render the `credential` block from `ServiceCredentialMetadata` in every service response, remove `client_secret` and the four top-level credential members from the response type, read with `Describe` and `DescribeAll`, take the first credential from the `credential` member on create, and refuse the five top-level members on create by presence, with the fixed message and without keeping the value. In the same step, update existing typed `ServiceResponse` assertions in `internal/adapters/http/handlers/admin/services_handler_test.go` (and sibling admin handler tests) that dereferenced the removed fields so `just test` in T045 compiles and passes (FR-003, FR-018, FR-033, FR-034; API-003, API-004; R4, R11).
- [X] T042 Remove `RedactedCopy` from `internal/domain/model/thirdparty_oauth2_provider.go` with its tests in `internal/domain/model/thirdparty_oauth2_provider_security_test.go` and its remaining callers. Keep `Secret.Redacted()` (FR-003; R11; `data-model.md` §ThirdpartyOAuth2Service, "Removed from the entity").
- [X] T043 Change `CredentialServiceRequest`, `ValidGoogleServiceRequest` and `ValidGitHubServiceRequest` in `tests/e2e/fixtures/services.go` to the nested `credential` member (FR-033; R20; plan §Test Data Strategy).
- [X] T044 [P] Change `scripts/setup-dev-data.sh` (create body, and the read of `client_id` from the list, now `credential.client_id`), `scripts/seed-sample-data.sh` and `scripts/register-mock-thirdparty-service.sh` to the `5.0.0` create body (FR-033, FR-034; R20).
- [X] T045 Run `just check`, `just test` and `go test -count=1 -tags=integration ./tests/integration/migrations/... ./tests/integration/storage/infra/... ./internal/adapters/storage/postgres/...`. These are the storage packages of `just test-integration-postgres`; its two process-level packages still send the old contract and change in T101. Run `ginkgo -v --label-filter="!performance && !docker" --focus "Service credential read|Service credential write|Service configuration write refusals" ./tests/e2e/` and confirm that US4.1 to US4.4, US3.13 and US2.9 pass (FR-003, FR-033, FR-034).

**Checkpoint**: Foundation ready. Reads show Credential Metadata and decrypt nothing; create takes a
nested credential; the two column-scoped statements exist and are tested. The suites of R20 that
write the old contract in their own request bodies fail until Phase 10, and so do the two
process-level tests of T101 in `just test-integration-postgres`.

---

## Phase 3: User Story 1 - Update a service's configuration without touching its credential (Priority: P1) 🎯 MVP

**Goal**: A configuration write of a service of any credential mode keeps the stored credential
and needs no credential input.

**Independent Test**: Read a stored confidential service, change its icon in the response body,
send the body back, and connect a user. The update answers `200` and the provider receives the
original client ID and secret.

### Tests for User Story 1 [MANDATORY - Principle VIII] ⚠️

- [X] T046 [P] [US1] Add to `internal/domain/model/thirdparty_oauth2_provider_test.go`: configuration validation of an update passes without a secret for each mode of `data-model.md` §Credential modes; for Google flavor it reads the client ID, token endpoint and issuer from the stored state and needs no JSON key; it keeps every present configuration rule (FR-005, FR-006; R2, R10).
- [X] T047 [P] [US1] Add to `internal/domain/thirdparty/service_test.go`, for `UpdateConfiguration`: for each operator mode the write goes to the scoped writer's `UpdateConfiguration` with the version that the write read, or the supplied one, and the repository's full-row `Update` is not called; for an operator-managed service `Encrypt` and `Decrypt` are called zero times; a body equal to the stored configuration is accepted and increments the version, because a service write is not compared with the stored state; the credential fields and `CredentialChangedAt` of the result equal the stored ones; a filesystem service reads no credential file; a CIMD public service that states no registration and no method keeps both and its client identifier URL; a discovery-backed service follows the present refresh rules through the full-row `Update`, calls `Decrypt` zero times, and calls `Encrypt` only for the secret of a client that a new dynamic registration returned; an issuer change that registers a new client passes the new client ID, its ciphertext and `CredentialChangedAt` to one full-row `Update` at the read version, and a failed registration calls only `RecordDiscoveryFailure` (preserving `040-protected-resource-discovery-and-dcr` failure status while leaving active fields, client, ciphertext, `CredentialChangedAt` and version unchanged); an omitted `oauth2_flavor` keeps the stored flavor, also when the token endpoint is Google's; the log buffer holds no `service.thirdparty.secret_decrypted`, `credential_changed` or `credential_rejected` record and keeps `service.thirdparty.provider_updated` (manual) and `service.thirdparty.discovered_service_updated` (discovery-backed) (US1.1 to US1.7; FR-001, FR-005, FR-006, FR-025, FR-029, FR-036; SR-001; R3, R7, R9; `contracts/observability.md` §7).
- [X] T048 [P] [US1] Add to `internal/adapters/http/handlers/admin/services_handler_test.go`: a `PUT` body built from a read response, with `id`, `created_at`, `updated_at` and the `credential` block (including extra ignored non-secret members inside `credential`), answers `200`; the handler applies no member of the block; `protected_resources` without `If-Match` answers `428` before service lookup (`404`) and configuration validation (`400`) under the v5 precedence; a supplied `If-Match` on any configuration write—including a `canonical_id` rename without `protected_resources`—is validated (`400` if weak/malformed) and forwarded as `expectedVersion` (`412` if stale); the response carries the new `ETag` and the unchanged `credential` block; a body without `oauth2_flavor` reaches the domain without a flavor, and the handler does not call `InferOAuth2Flavor`. Add the refusal table of check 1 of `data-model.md` §Service configuration write, so that no phase accepts and ignores a credential member: a top-level `client_secret` with a string, `"REDACTED"`, an empty string and `null`, each of the four other top-level members, and `credential.client_secret` with any JSON value answer `400` with `<member> is not accepted here; use PUT /api/services/{service-id}/credential`, before `If-Match` is examined and with zero domain calls; the response body and the JSON log buffer do not contain the submitted value; a label or annotation key named `client_secret` under `metadata` is accepted. Replace the tests of a full replacement with credential members (US1.1, US1.6, US2.1 to US2.5; FR-005, FR-007, FR-008, FR-027; SR-004; R4, R5, R17; `contracts/observability.md` §7).

### Implementation for User Story 1

- [X] T049 [US1] In `internal/domain/model/thirdparty_oauth2_provider.go`, make the configuration validation of an update run against the stored credential state without a secret, also for Google flavor. The configuration write owns the Configuration group of `data-model.md`: `ThirdpartyOAuth2Service.DisplayName`, `ThirdpartyOAuth2Service.CanonicalID`, `ThirdpartyOAuth2Service.IconSVG`, `ThirdpartyOAuth2Service.Flavor`, `ThirdpartyOAuth2Service.IssuerURI`, `ThirdpartyOAuth2Service.Endpoints`, `ThirdpartyOAuth2Service.Discovery`, `ThirdpartyOAuth2Service.Scopes`, `ThirdpartyOAuth2Service.ProtectedResources`, `ThirdpartyOAuth2Service.AuthorizationParams` and `ThirdpartyOAuth2Service.Metadata` (FR-005, FR-006; R2, R10).
- [X] T050 [US1] Add `UpdateConfiguration` to `internal/domain/thirdparty/service.go`: read the stored service, validate configuration against it, write through the scoped writer at the read or supplied version (including when `If-Match` is supplied without `protected_resources`, such as on a `canonical_id` rename), and map a version conflict as R12 states (`412` with `If-Match`, otherwise the present stale `409`). A discovery-backed service keeps the present rules and the full-row write; a re-registration stores the new client ID, its ciphertext and `CredentialChangedAt` in that one write and keeps `service.thirdparty.discovered_service_updated`, while a failed registration preserves the `040-protected-resource-discovery-and-dcr` `RecordDiscoveryFailure` status-only write without changing active fields, client, `CredentialChangedAt` or version (FR-029, FR-036). An omitted `oauth2_flavor` keeps the stored flavor. The operation never decrypts. For an operator-managed service it does not encrypt; on the discovery path it encrypts only the secret of a client that a new dynamic registration returned (US1.1 to US1.7; FR-001, FR-005, FR-006, FR-025, FR-026, FR-027, FR-029, FR-036; SR-001, SR-002; R1, R3, R7, R9, R12).
- [X] T051 [US1] In `internal/adapters/http/handlers/admin/services_handler.go`, make `UpdateService` decode the configuration members, record the presence of the refused members of R4 in the request decoder without keeping a value and answer `400` with the fixed message before any read of the service, enforce check 2 of `data-model.md` §Service configuration write immediately after check 1 (`428` when `protected_resources` is present without `If-Match` before lookup/validation under v5 precedence, and `400` if any supplied `If-Match` is weak/malformed, forwarding valid `If-Match` as `expectedVersion` even without `protected_resources`), accept the echoed `credential` block without applying it, pass an omitted `oauth2_flavor` as omitted instead of inferring it, call `UpdateConfiguration`, and answer with the new shape. The handler copies no credential member into the entity (US1.1 to US1.6, US2.1 to US2.5; FR-005, FR-007, FR-008, FR-027; SR-004; R4, R17; Principle VI).
- [X] T052 [US1] Run `just check` and `just test`, then `ginkgo -v --label-filter="!performance && !docker" --focus "Service configuration write" --skip "Service configuration write refusals" ./tests/e2e/`, and confirm that US1.1 to US1.7 in `tests/e2e/service_configuration_write_test.go` pass with fixture adjustments only (SC-001, SC-002; Principle XIII).

**Checkpoint**: A configuration write keeps the credential for every mode and refuses a
credential member with `400`. The `409` rules are User Story 2, and a secret cannot be rotated
before User Story 3. Do not release this phase alone.

---

## Phase 4: User Story 2 - A configuration write refuses credential material (Priority: P1)

**Goal**: A configuration write that carries credential material, or that would move a stored
secret to another destination or convert the client, is refused whole and says where credentials
belong.

**Independent Test**: Send configuration writes with `client_secret` as a real value, `"REDACTED"`,
`null` and an empty string. Each answers `400`, the ETag is unchanged, and the provider still
receives the original secret.

### Tests for User Story 2 [MANDATORY - Principle VIII] ⚠️

- [X] T053 [P] [US2] Add to `internal/adapters/http/handlers/admin/services_handler_test.go`: the stated members of an echoed `credential` block reach the domain, and an omitted member stays unstated; each of the six domain conflicts of T054 maps to `409` with `error` `conflict` and its fixed message of R17; the `400` refusals of T048 still come first, before any domain call (US2.6 to US2.8, US2.10 to US2.12; FR-008 to FR-010, FR-035; R5, R17; `data-model.md` §Service configuration write, checks 1 and 4 to 10).
- [X] T054 [P] [US2] Add to `internal/domain/thirdparty/service_test.go`, for `UpdateConfiguration`, one case for each of checks 4 to 10 of `data-model.md` §Service configuration write, and cases that prove the order of the checks. Cover: a block that differs in each of the four compared members, an omitted member, an explicit `null` method, and ignored `secret_stored`, `managed_by` and `changed_at`; a flavor change to and from `google`; `discovery.resource_url` added while a stored operator secret is held, and removed from a discovery-backed service; a changed `issuer_uri`, also for Google flavor and for a filesystem service; a changed `canonical_id` of a filesystem service, to a bound and to an unbound ID; an explicit and a discovery-resolved token endpoint that differ. "Holds an operator secret" is true for a stored secret and for source `filesystem`. Checks 6 and 8 make zero calls to the discovery client, and check 8 reads no credential file. Every refusal makes zero writer calls and writes no credential record. A service without a stored operator secret changes issuer and endpoints as before, and `discovery.resource_url` added to it reaches the present rule; the `canonical_id` of a service with source `stored` changes as before (US2.6 to US2.8, US2.10 to US2.12; FR-008 to FR-010, FR-035; SR-002, SR-003; R5, R6, R7, R9).

### Implementation for User Story 2

- [X] T055 [US2] In `UpdateConfiguration` in `internal/domain/thirdparty/service.go`, add the guards of checks 4 to 10 of `data-model.md` §Service configuration write in that order, with the predicates of T035 and one typed conflict error for each of the six fixed `409` messages of R17 (one of R5, two of R6, two of R7 and one of R9). The destination comparison uses the present endpoint resolution. The Token Destination is `data-model.md` `ThirdpartyOAuth2Service.IssuerURI` with `ThirdpartyOAuth2Service.Endpoints` (token endpoint), and the flavor boundary is `data-model.md` `ThirdpartyOAuth2Service.Flavor`. The binding key of a filesystem service is `ThirdpartyOAuth2Service.CanonicalID`, compared before any credential file is read (US2.6 to US2.8, US2.10 to US2.12; FR-008 to FR-010, FR-035; SR-002, SR-003).
- [X] T056 [US2] In `internal/adapters/http/handlers/admin/services_handler.go`, pass the stated members of the echoed `credential` block to `UpdateConfiguration`, and map the six typed conflict errors to `409` with their fixed messages. The `400` refusal of T051 stays in front (US2.6 to US2.8, US2.10 to US2.12; FR-008 to FR-010, FR-035; R5, R17; Principle VI).
- [X] T057 [US2] Run `just check` and `just test`, then `ginkgo -v --label-filter="!performance && !docker" --focus "Service configuration write refusals" ./tests/e2e/`, and confirm that US2.1 to US2.12 in `tests/e2e/service_configuration_write_refusal_test.go` pass; US2.1 to US2.5 already pass after Phase 3 (SC-006; Principle XIII).

**Checkpoint**: No configuration write can change, erase or move a stored secret.

---

## Phase 5: User Story 3 - Rotate or change a service credential through its own resource (Priority: P1)

**Goal**: One request to `/api/services/{service-id}/credential` states the complete credential
and replaces it in one atomic step, with the configuration unchanged.

**Independent Test**: Send a credential write with a new secret, then read the service. The
configuration is unchanged, `changed_at` and the ETag are new, and the provider receives the new
secret.

### Tests for User Story 3 [MANDATORY - Principle VIII] ⚠️

- [X] T058 [P] [US3] Add to `internal/domain/model/thirdparty_oauth2_provider_test.go` the validation of a stated credential against a stored configuration: `credential_source` required; a secret-only body refused; an omitted registration resolved to `cimd` for `private_key_jwt` and to `static` otherwise; each accepted mode of `data-model.md` §Credential modes; `static` with `private_key_jwt`, `filesystem` with an inline member and `filesystem` without a valid canonical ID refused; the exact text `REDACTED` refused and `redacted` accepted; `issuer_uri` or `endpoints` refused unless the source is `stored` with a non-empty secret, the source is `filesystem`, or the flavor changes away from `google`; `oauth2_flavor` refused unless it states a change to or from `google`; a change away from `google` without `issuer_uri` and `endpoints` refused with `destination_required`; `canonical_id` refused without source `filesystem` (`canonical_id_not_accepted`) and refused when it fails the canonical-ID rules (`canonical_id_invalid`); a Google key that fails validation or its issuer consistency check refused. The Google key example of `api/admin/openapi.yaml` (`client_email` `broker@synthetic-project.iam.gserviceaccount.com`) is accepted, and the same key without `client_email` is refused. Each refusal carries one `reason` of `contracts/observability.md` §1.2 (US3.4, US3.10, US3.11, US3.14; FR-011 to FR-015, FR-035; R8, R10).
- [X] T059 [P] [US3] Add to `internal/domain/thirdparty/service_test.go`, for `ReplaceCredential`: one case for each of checks 5 to 9 of `data-model.md` §Service credential write and for each row of its table "Accepted write, by what the request states". Assert: one `Encrypt` call under the service's `service_id` subject where the mode stores a secret, and zero `Decrypt` calls; the scoped writer's `ReplaceCredential` at the supplied version; `CredentialChangedAt` and `UpdatedAt` at the request time; `CredentialSourceTransitioned` as `stored OR source changed`; unchanged configuration fields; no call that touches a session; a repeated identical secret counted as a change; an invalid and stale request answered as invalid; a stale version and a lost race answered as a failed precondition; the session and audience preconditions and the missing CIMD key answered as conflicts (and CIMD transitions/rejections emit the `044-client-registration-independent-of-authentication` CIMD lifecycle records); an encryption failure that stores nothing and keeps `service.thirdparty.secret_encrypt_failed`; endpoint resolution uses stored `discovery.enable_discovery` and `discovery.metadata_url` (including a custom metadata URL and conflicting explicit `endpoints` where discovered endpoints take precedence, fallback to explicit `endpoints` on discovery failure, and `400` `destination_invalid` when `issuer_uri` is supplied without `endpoints` and discovery is disabled or fails); every write with a Google key stores the key-defined client ID and token endpoint (also on another same-host token path) and retains an existing valid path-bearing issuer (deriving only when empty); a filesystem write with `canonical_id` stores the new binding key without reading files (including an unbound key); a change away from `google` stores the stated flavor and destination; no submitted secret in the JSON log buffer (US3.1 to US3.11, US3.14, US3.15; FR-011 to FR-017, FR-035; SR-001 to SR-003, SR-006, SR-007; R8, R9, R10).
- [X] T060 [P] [US3] Add to `internal/adapters/http/handlers/admin/services_handler_test.go`, for `GET` and `PUT .../credential`: for `GET`, `200` with the same block as the service read and the service's strong `ETag` (UUID and canonical ID), `404` with the API error envelope for an unknown service, `400` for a malformed identifier, no operator principal needed, and no `client_secret` or `REDACTED` in the raw body; for `PUT`, checks 1 to 9 of `data-model.md` §Service credential write in order: `401` without an operator principal; `428` (`{"error":"precondition required","message":"If-Match is required"}`) without `If-Match`, with a request body that fails the test when read; `400` for a weak or malformed `If-Match`; `400` with `a credential write addresses the service by its UUID` for a canonical ID in the path, before the service is read; `400` for invalid JSON, a body over 512 KiB and an unknown member; `404` with the API error envelope; `400`, `409`, `412` and `500` from the domain; `200` with the `ServiceCredentialMetadata` body, the new `ETag` and no secret. The handler writes no second log record for a domain failure (US3.1, US3.10, US3.12, US4.5, US6.7; FR-003, FR-011, FR-018, FR-024, FR-037; R8, R11, R15, R17).
- [X] T061 [P] [US3] Add to `internal/adapters/http/routing/admin_test.go` that `GET` and `PUT /api/services/{service-id}/credential` reach their handlers under the admin request-security rules of the sibling service routes, and that `DELETE` on the same path reaches no handler and gets the router's answer for a method that is not registered (API-002; FR-016; Principle XII).

### Implementation for User Story 3

- [X] T062 [US3] In `internal/domain/model/thirdparty_oauth2_provider.go`, add the validation of a stated credential against the stored configuration from the credential-state part of T003, with the body rules of R8 and a typed reason for each refusal, including `destination_required`, `canonical_id_not_accepted` and `canonical_id_invalid`. It reuses the present mode, source, canonical-ID, CIMD and Google rules without a change (US3.10, US3.11, US3.14; FR-011 to FR-015, FR-035).
- [X] T063 [US3] Add `ReplaceCredential` to `internal/domain/thirdparty/service.go` with steps 4 to 9 of R8: read, validate, compare the version, encrypt through `ports.EncryptionPort` under `domainencryption.NewServiceBranchKeySubject`, write through the scoped writer, and return the new state. Resolve a named `issuer_uri` and `endpoints` using the service's stored `discovery.enable_discovery` and `discovery.metadata_url` settings (keeping stored `issuer_uri` when only `endpoints` is supplied; discovered endpoints take precedence over explicit `endpoints` on success, falling back to explicit `endpoints` on failure; explicit `endpoints` when `enable_discovery` is false or when leaving Google flavor or discovery management; `400` `destination_invalid` when `issuer_uri` is supplied without `endpoints` and discovery is disabled or fails). Apply `enrichForGoogleFlavor` on every write that carries a Google key (retaining an existing valid nonempty issuer), a change away from `google` with the stated destination, a filesystem `canonical_id` as the new binding key without reading credential files, the end of discovery management with the present session and audience preconditions, and the `044-client-registration-independent-of-authentication` CIMD lifecycle audit records (`auditCIMD`) for CIMD updates and rejections (US3.1 to US3.9, US3.14, US3.15; FR-011 to FR-017, FR-028, FR-035; SR-001 to SR-003, SR-006, SR-007; R8, R9, R10).
- [X] T064 [US3] Add the credential read (`GET`) and credential write (`PUT`) handlers to `internal/adapters/http/handlers/admin/services_handler.go`: for `GET`, call `Describe` and return the `credential` block with the strong `ETag`; for `PUT`, resolve the operator, check `If-Match` before the body is read (`428` with `"If-Match is required"`), answer `400` for a path identifier that is not a UUID, decode strictly with the 512 KiB limit, call `ReplaceCredential`, and answer `200` with the `ServiceCredentialMetadata` body and the new `ETag`, or the mapped error of R17 (US3.1 to US3.12, US4.5, US6.7; FR-011, FR-018, FR-024, FR-037; R8, R11, R15; Principle VI).
- [X] T065 [US3] Register `GET` and `PUT /api/services/{service-id}/credential` in `internal/adapters/http/routing/admin.go` and add both to the route list in the file's doc comment (API-002; Principle XII).
- [X] T066 [US3] Move the cases of `internal/domain/thirdparty/credential_source_test.go`, `credential_source_transitions_test.go`, `credential_source_exclusions_test.go` and `credential_source_canonical_id_test.go` that change a credential by full replacement to `ReplaceCredential`. Change every other Go caller of the domain operation `Update` to `UpdateConfiguration` or, where it changes a credential, to `ReplaceCredential`: `internal/domain/thirdparty/service_test.go`, `object_metadata_test.go`, `object_metadata_update_test.go` and `service_icons_test.go`; `internal/domain/oauth2session/service_test.go`; and `tests/integration/storage/infra/thirdparty_service_test.go` and `tests/integration/storage/infra/service_icons_test.go` (build tag `integration`). Calls of the repository's full-row `Update` stay. Then remove from `internal/domain/thirdparty/service.go` the `Update` operation, `requestsStoredSecretRetention`, `retainStoredClientSecret`, `prepareRetainedSecretUpdate` and `changedClientValidationError`, remove `internal/domain/thirdparty/client_secret_retention_test.go`, and remove `ClientSecretProvided` and `ClientSecretRetained` from the entity and from every remaining reader that `go build ./...` and `go vet -tags=integration ./...` name (FR-001, FR-002; R1; `data-model.md` §Domain service operations, "Removed", for the operation and its functions; `data-model.md` §ThirdpartyOAuth2Service, "Removed from the entity", for the two flags).
- [X] T067 [US3] Run `just check` and `just test`, then `ginkgo -v --label-filter="!performance && !docker" --focus "Service credential write" ./tests/e2e/`, and confirm that US3.1 to US3.15 in `tests/e2e/service_credential_write_test.go` pass (including both the GET and PUT legs of US3.12 with API error-envelope assertions) (SC-004; Principle XIII).

**Checkpoint**: Internal checkpoint only (not releasable): User Stories 1 to 3 work together and
`GET`/`PUT /api/services/{service-id}/credential` are live. Admin API `5.0.0` is one breaking
release and cannot ship until Phases 6–10 and Phase N (discovery `changed_at`, service-account
credential split, concurrency, audit, and all repository consumers) are complete.

---

## Phase 6: User Story 4 - Read credential state without a placeholder (Priority: P2)

**Goal**: `changed_at` states the last credential change for every way a credential changes
(including discovery DCR re-registration), and all six US4 credential-read scenarios pass. (`GET /api/services/{service-id}/credential` is already staged in Phase 5.)

**Independent Test**: Read one service of each credential mode, alone, in the list and through
its credential resource. No response contains `client_secret` or `REDACTED`; each contains the
`credential` block of its mode.

### Tests for User Story 4 [MANDATORY - Principle VIII] ⚠️

- [X] T068 [P] [US4] Confirm the `GET .../credential` handler tests added in T060 cover every credential mode and US4.5, and add any remaining mode-specific read assertions to `internal/adapters/http/handlers/admin/services_handler_test.go` (US4.1 to US4.6; FR-003, FR-018; R11, R15).
- [X] T069 [P] [US4] Add to `internal/domain/thirdparty/service_test.go`: a configuration write of a discovery-backed service that stores a new client (issuer change with a new registration) sets `CredentialChangedAt`; a refresh that keeps the client does not; `managed_by` is `discovery` exactly while a discovery resource is stored (US4.4, US4.6; FR-018, FR-036; R9, R16; plan Review Items, DEC-DCR-TIME and DEC-DCR-REREG).
- [X] T070 [P] [US4] Confirm `internal/adapters/http/routing/admin_test.go` (T061) covers `GET /api/services/{service-id}/credential` (API-002; Principle XII).

### Implementation for User Story 4

- [X] T071 [US4] In the discovery-backed path of `UpdateConfiguration` in `internal/domain/thirdparty/service.go`, set `CredentialChangedAt` when the path stores a new client, as `data-model.md` `ThirdpartyOAuth2Service.CredentialChangedAt` states (US4.4, US4.6; FR-018; R9, R16).
- [X] T072 [US4] Verify the credential read handler staged in T064 returns `changed_at` accurately across all modes including discovery DCR re-registration and `null` pre-upgrade rows (US4.1 to US4.6; FR-018; R11).
- [X] T073 [US4] Verify `GET /api/services/{service-id}/credential` registration from T065 matches the merged OpenAPI contract (API-002; Principle XII).
- [X] T074 [US4] Run `just check` and `just test`, then `ginkgo -v --label-filter="!performance && !docker" --focus "Service credential read" ./tests/e2e/`, and confirm that US4.1 to US4.6 in `tests/e2e/service_credential_read_test.go` pass (SC-003; Principle XIII).

**Checkpoint**: Every read of a service states its credential in non-secret terms.

---

## Phase 7: User Story 5 - Service accounts follow the same rule (Priority: P2)

**Goal**: A service account's ceiling, name and metadata change without its JWT, and its JWT
changes only through the account's credential resource.

**Independent Test**: Update an account's ceiling with a request that carries no credential; the
fingerprint is unchanged. Send a new JWT to the account's credential resource; the fingerprint
changes and the ceiling does not.

### Tests for User Story 5 [MANDATORY - Principle VIII] ⚠️

- [X] T075 [P] [US5] Add to `internal/domain/thirdparty/service_account_service_test.go`: `ReplaceCredential` requires an expected version; it applies `validateCredential` and answers an invalid and stale request (and an expired exact replay of the stored JWT) as invalid, with one `service.service_account.credential_rejected` record whose `operation` is `credential_write`; a valid credential with the same fingerprint, format and use writes nothing, keeps the version and writes no record; a new credential recomputes summary, fingerprint, expiry and status, keeps `ID`, `ServiceID`, `CanonicalID`, `Kind`, `Scopes` and `Metadata`, increments the version and writes one `credential_rotated` record with `operation` `credential_write`; a `failed` account becomes `ready`; a stale version is a failed precondition. `Update` has no credential input, and its `changes` never contain `credential`. No JWT and no JWT segment is in the JSON log buffer (US5.1, US5.3 to US5.5, US5.7; FR-019 to FR-021, FR-024, FR-028; SR-004; R13; `data-model.md` §Service-account credential write, checks 5 to 8).
- [X] T076 [P] [US5] Add to `internal/adapters/http/handlers/admin/service_accounts_handler_test.go`: a configuration write with a `credential` member of any JSON value answers `400` with `credential is not accepted here; use PUT /api/services/{service-id}/service-accounts/{service-account-id}/credential` and calls no domain operation, while another unknown member keeps `invalid request body`; `GET .../credential` answers `200` with the `CredentialSummary` and the account `ETag`, `401` and `404`; `PUT .../credential` with a canonical ID for the service or the account answers `400` with `a credential write addresses the service by its UUID` before any read; `PUT .../credential` answers by checks 1 to 8 of `data-model.md` §Service-account credential write (`401`, `428`, `400`, `404`, `400`, `412`, `200` with the same `ETag`, `200` with a new one). No response contains a JWT (US5.2, US5.6, US5.8, US6.7; FR-019, FR-020, FR-022, FR-024, FR-037; R13, R15, R17).
- [X] T077 [P] [US5] Add to `tests/integration/storage/infra/service_account_test.go` (build tag `integration`, migrated PostgreSQL database) a test that builds `ServiceAccountService` on the PostgreSQL repository with the test encryption of that package, as `thirdparty_service_test.go` does for services, and reads `service_accounts.credential_encrypted` with an explicit column list: a configuration write and a refused credential write leave the bytes identical; an accepted credential write replaces them. Add to `tests/integration/service_account_encryption_test.go`, which uses a fake repository and no PostgreSQL, only the case that an accepted `ReplaceCredential` encrypts under the owning service's `service_id` context (DB-004; SR-001).
- [X] T078 [P] [US5] Add to `internal/adapters/http/routing/admin_test.go` that `GET` and `PUT /api/services/{service-id}/service-accounts/{service-account-id}/credential` reach their handlers, and that `DELETE` on the same path reaches no handler and gets the router's answer for a method that is not registered (API-002; FR-016; Principle XII).

### Implementation for User Story 5

- [X] T079 [US5] In `internal/domain/thirdparty/service_account_service.go`, remove `Credential` from `ServiceAccountUpdate` and the credential branch from `Update`, and add `ReplaceCredential` with the present validation, encryption and no-change detection and a required expected version. The configuration write owns `data-model.md` `ServiceAccount.CanonicalID`, `ServiceAccount.Scopes` and `ServiceAccount.Metadata`; `ServiceAccount.ID`, `ServiceAccount.ServiceID` and `ServiceAccount.Kind` stay fixed. `ServiceAccountRepository` does not change. Move the `ServiceAccountUpdate` literals with a `Credential` in `internal/domain/thirdparty/service_account_service_test.go` and `internal/domain/thirdparty/service_account_metadata_test.go` to `ReplaceCredential`, and confirm with `go vet ./...` and `go vet -tags=integration ./...` that no other caller remains (US5.1, US5.3 to US5.5, US5.7; FR-019 to FR-021, FR-023, FR-028; R12, R13).
- [X] T080 [US5] In `internal/adapters/http/handlers/admin/service_accounts_handler.go`, keep the `credential` key in the update decoder only to answer the fixed `400`, and add the credential read and the credential write: operator, required `If-Match`, UUID path identifiers for service and account, the credential document of create, and the summary with the account `ETag` (US5.2, US5.3, US5.6, US5.8; FR-019, FR-020, FR-022, FR-024; R13, R15).
- [X] T081 [US5] Register the two account credential routes in `internal/adapters/http/routing/admin.go` and add them to the route list in the doc comment (API-002; Principle XII).
- [X] T082 [US5] Remove the credential from `ServiceAccountUpdateBody` in `tests/e2e/fixtures/service_account.go`, and change its callers in `tests/e2e/service_accounts_lifecycle_test.go` and `tests/e2e/service_accounts_register_test.go` in the same commit, because `tests/e2e` is one Go package and must compile: a rotation goes to the account's credential resource with `If-Match`, and an update carries no credential. Change request bodies and response assertions only (FR-019, FR-020, FR-030; R13, R20; plan §Test Data Strategy).
- [X] T083 [US5] Run `just check`, `just test`, `go test -count=1 ./tests/integration/ -run ServiceAccount` and `go test -count=1 -tags=integration ./tests/integration/storage/infra/... -run ServiceAccount`, then `ginkgo -v --label-filter="!performance && !docker" --focus "Service account credential" ./tests/e2e/`, and confirm that US5.1 to US5.8 in `tests/e2e/service_account_credential_test.go` pass (Principle XIII).

**Checkpoint**: Services and service accounts follow one rule.

---

## Phase 8: User Story 6 - Concurrent configuration and credential changes do not overwrite each other (Priority: P2)

**Goal**: In every interleaving of a configuration write and a credential write on one entity,
both changes survive or one request is refused whole.

**Independent Test**: Read a service, rotate its secret, then send a configuration write built
from the earlier read. The rotation is still in effect.

Phases 3, 5 and 7 implement the version conditions and the `If-Match` checks. This phase proves
the interleavings and corrects only what its tests show.

### Tests for User Story 6 [MANDATORY - Principle VIII] ⚠️

- [X] T084 [P] [US6] Write `tests/integration/storage/infra/thirdparty_service_write_race_test.go` (build tag `integration`): start `UpdateConfiguration` and `ReplaceCredential` on one row at the same version from two goroutines, many times. Assert for each run that exactly one write is accepted and the other answers a version conflict, that the row holds the accepted write's columns and the earlier values of the other group, and that the version increased by one. Then repeat the refused write at the new version and assert that both groups hold their new values (FR-025, FR-026; SC-007; R3, R12).
- [X] T085 [P] [US6] Add to `internal/domain/thirdparty/service_test.go`: a configuration write built before a rotation of the same client and sent after it without an expected version succeeds and leaves the rotated credential fields and `CredentialChangedAt`; the same write with `protected_resources` and the version of before the rotation is a failed precondition; the same write built before a change from confidential to public is a conflict by the echo rule; a credential write at the version from before a configuration write is a failed precondition and, at the current version, keeps the changed scopes; any refused credential write leaves credential, configuration and version equal to the state before it (US6.2, US6.3, US6.5, US6.6; FR-026; R5, R12).
- [X] T086 [P] [US6] Add to `internal/adapters/http/handlers/admin/services_handler_test.go` and `internal/adapters/http/handlers/admin/service_accounts_handler_test.go` the table of R12: for each of the four writes the `If-Match` rule and the answer to a lost race (`412` with `If-Match`; the present stale `409` for a service configuration write without it), including v5 `428` precedence before lookup/validation when `protected_resources` omits `If-Match` and enforcement of a supplied `If-Match` on a service rename without `protected_resources` (US6.1, US6.4; FR-024, FR-027).

### Implementation for User Story 6

- [X] T087 [US6] Correct in `internal/domain/thirdparty/service.go`, `internal/domain/thirdparty/service_account_service.go` and the two handlers only the version handling that T084, T085 and T086 show to differ from R12. When no test fails, record that in the `## Design notes` section of this file and change no code (FR-024 to FR-027).
- [X] T088 [US6] Run `just check`, `just test` and the storage packages of T045 (`go test -count=1 -tags=integration ./tests/integration/migrations/... ./tests/integration/storage/infra/... ./internal/adapters/storage/postgres/...`), then `ginkgo -v --label-filter="!performance && !docker" --focus "Credential write concurrency" ./tests/e2e/`, and confirm that US6.1 to US6.7 in `tests/e2e/credential_write_concurrency_test.go` pass (SC-007; Principle XIII).

**Checkpoint**: No interleaving restores an earlier credential or earlier configuration.

---

## Phase 9: User Story 7 - Credential changes leave a credential-free audit trail (Priority: P3)

**Goal**: Each accepted and each refused service credential write leaves one typed, credential-free
record that enters the domain event ledger; a configuration write leaves none.

**Independent Test**: Rotate a secret, send a refused credential write and send a configuration
write. The ledger shows one change, one rejection and no credential record for the configuration
write, and no record contains a secret.

### Tests for User Story 7 [MANDATORY - Principle VIII] ⚠️

- [X] T089 [P] [US7] Add to `internal/domain/thirdparty/service_test.go`, with a `slog.NewJSONHandler` logger injected through the production constructor: for an accepted `ReplaceCredential` of each operator mode exactly one `service.thirdparty.credential_changed` record at `Info`, written after the write returned, with the keys of `contracts/observability.md` §1.1 and a `changes` list from its closed set (with `secret` whenever the request carried secret material); for each `reason` of §1.2 exactly one `service.thirdparty.credential_rejected` record at `Warn` with that reason and no `credential` group; no record for a missing service, a stale version, a lost race or a path identifier that is not a UUID; for CIMD transitions and CIMD credential rejections, the `044-client-registration-independent-of-authentication` CIMD lifecycle records (`service.thirdparty.cimd_confidential_service_updated`, `cimd_confidential_service_update_rejected`, `cimd_public_service_updated`, `cimd_public_service_update_rejected`) are also emitted alongside the credential events; no credential record for a DCR re-registration, which keeps `service.thirdparty.discovered_service_updated`; no credential record for `UpdateConfiguration`, also after one configuration write on each of 50 services, where every stored credential field and `CredentialChangedAt` are unchanged (SC-005). The buffer contains neither a submitted secret, nor the previous one, nor a refused value. Assert `event` and keys, not message text (US7.1 to US7.3; FR-028, FR-029, FR-036, FR-037; SR-004, SR-005; SC-005; R14; `contracts/observability.md` §7).
- [X] T090 [P] [US7] Add to `internal/adapters/telemetry/ledger_handler_test.go`: with the ledger enabled, each of the two records becomes one row with its event identifier, `operator_principal` rendered by the principal policy, and the attributes of `contracts/observability.md` §1; neither definition is owner-visible (US7.1, US7.2; FR-028; R14).

### Implementation for User Story 7

- [X] T091 [US7] Create `internal/domain/thirdparty/events.go` with the package-level definitions `ServiceCredentialChanged` (`service.thirdparty.credential_changed`) and `ServiceCredentialRejected` (`service.thirdparty.credential_rejected`) through `domainevent.MustDefine`, without `OwnerVisible` (FR-028; R14; LOGGING.md section 2.2).
- [X] T092 [US7] In `ReplaceCredential` in `internal/domain/thirdparty/service.go`, log the changed record after the commit with `operator_principal`, `service_id`, `operation`, `changes`, `credential` and `previous_observed_credential`, and the rejected record for each refusal of checks 6 and 7 of `data-model.md` §Service credential write with its `reason`, while keeping the `044-client-registration-independent-of-authentication` CIMD lifecycle records (`auditCIMD`) for CIMD updates and rejections. Use the definitions only under `event`, the principal only as `id.Principal`, and `ServiceCredentialMetadata` as the only way a credential enters a record (US7.1, US7.2; FR-028; SR-004, SR-005; R14, R15; Principles I, XV).
- [X] T093 [US7] Run `just check` (with `TestLoggedPrincipalsAreTyped` and the domain-event logging guard, without an exemption) and `just test`, then `ginkgo -v --label-filter="!performance && !docker" --focus "Service credential audit" ./tests/e2e/`, and confirm that US7.1 to US7.3 in `tests/e2e/service_credential_audit_test.go` pass (SC-005; Principle XIII).

**Checkpoint**: All seven user stories work; all 58 scenarios pass in their focused runs.

---

## Phase 10: Consumers and Documentation

**Purpose**: The consumers in the repository follow Admin API `5.0.0` (FR-030, spec Assumptions,
R20), and the guides describe it (FR-031).

In each existing suite, change request bodies and response assertions only. A test of a transition
by full replacement (source, registration, public client, discovery to manual) sends the transition
to the credential resource with `If-Match`. The two service-account suites of R20 already changed in T082.

- [X] T094 [P] Change `tests/e2e/oauth2_secret_file_boundaries_test.go`, `oauth2_secret_file_configuration_test.go`, `oauth2_secret_file_deployment_test.go`, `oauth2_secret_file_failures_test.go`, `oauth2_secret_file_rotation_test.go` and `oauth2_secret_file_selection_test.go` to the `5.0.0` contract (FR-030; R20).
- [X] T095 [P] Change `tests/e2e/thirdparty_cimd_service_test.go`, `thirdparty_cimd_public_service_test.go`, `thirdparty_client_registration_test.go` and `thirdparty_public_client_test.go` to the `5.0.0` contract (FR-030; R20).
- [X] T096 [P] Change `tests/e2e/thirdparty_protected_resource_dcr_test.go`, `thirdparty_protected_resource_discovery_test.go`, `thirdparty_protected_resource_performance_test.go`, `thirdparty_protected_resource_rejection_test.go` and `thirdparty_protected_resource_status_test.go` to the `5.0.0` contract (FR-030; R9, R20).
- [X] T097 [P] Change `tests/e2e/oauth2_provider_flavor_test.go`, `oauth2_provider_github_flavor_test.go` and `provider_authorization_params_test.go` to the `5.0.0` contract (FR-030; R10, R20).
- [X] T098 [P] Change `tests/e2e/service_protected_resources_test.go`, `service_icons_test.go`, `object_metadata_test.go`, `canonical_resource_ids_test.go`, `token_exchange_test.go` and `tests/e2e/frontend/service_icons_test.go` to the `5.0.0` contract (FR-030; R20).
- [X] T099 [P] Migrate `tests/e2e/service_client_secret_retention_test.go` to Admin API `5.0.0` requests and retain it as a separate check so the end-to-end conflicting manual vs discovered token-endpoint precedence and refresh journey stays covered (API-006; plan Review Items, TEST-RETENTION).
- [X] T100 [P] Change `tests/integration/infra/service_credential_source_api_test.go` and `tests/integration/infra/credential_source_metadata_test.go` (Docker-backed; they may first run in CI) to the `5.0.0` contract, with their requests and responses validated against the `5.0.0` schemas of `api/admin/openapi.yaml` (FR-030; SR-001; R20).
- [X] T101 [P] Change `internal/config/credential_files_runtime_test.go` and `cmd/agentic-identity-broker/credential_files_integration_test.go` (build tag `integration`; both run in `just test-integration-postgres`) to the `5.0.0` contract: the create body with the nested `credential` member; in each response assertion `credential.credential_source`, `credential.client_id` and `credential.secret_stored` in place of the top-level members, no top-level `client_id`, `client_secret`, `credential_source`, `client_registration` or `token_endpoint_auth_method`, and no text `REDACTED`; a filesystem service's `credential` block without `client_id`. Then run `just test-integration-postgres` (FR-018, FR-030; R20).
- [X] T102 [P] Rewrite the service and service-account credential sections of `docs/guides/manage-agents-and-services.md` for the two writes, the read shape and required `If-Match`, and add the migration from Admin API 4.x: for each removed request or response member, the member or resource that replaces it, as the table in the contract's description. Explain use only; add no operational procedure and no implementation description (FR-031; `AGENTS.md`, Documentation Scope).
- [X] T103 [P] Correct every statement and example of the old contract in `docs/reference/api.md`, `docs/api/enduser-api.md`, `docs/api/protected-resource-subresources.md`, `docs/reference/token-exchange.md`, `docs/concepts/encryption.md`, `docs/resources/security.md` and the credential-files section text of `docs/configuration.md` (FR-031; SC-003; R20).
- [X] T104 [P] Correct the sentences that describe Admin API service requests in `charts/agentic-identity-broker/README.md`, `examples/config/README.md` and `mocks/third-party-service/README.md` (FR-031; R20).
- [X] T105 Rewrite the credential paragraphs of `ARCHITECTURE.md` sections "3.1.5. Encryption Vault for OAuth Tokens" (stored secret retention and source-aware updates; the second of two headings numbered 3.1.5, not "3.1.5. Tool Approval Domain"), 3.1.z and 3.1.z.1 for the two writes, and name the two new stored events in section 4.3 (API-007; R14, R19; Principle II).
- [X] T106 [P] Correct `tests/e2e/AGENTS.md` where it names a suite, fixture or helper that this feature changed or removed, and confirm that the entries of T036 and T038 in `internal/ports/AGENTS.md` and `internal/adapters/AGENTS.md` match the final code (plan §Project Structure).
- [X] T107 Run `just telemetry-doc` and commit `docs/reference/telemetry.md` if it changed (`AGENTS.md`, Development Workflow; quickstart §6).
- [X] T108 Run `just test-e2e-backend`, `just test-e2e-frontend` (at minimum the migrated `tests/e2e/frontend/service_icons_test.go` suite), and `just test-integration-all`. Correct, as request and response shape only, each suite or test file in `tests/e2e/`, `tests/integration/`, `internal/` or `cmd/` that still fails because of the contract and is not named above; record its name in the `## Design notes` section of this file (FR-030, FR-032; SC-008; R20).

**Checkpoint**: Every consumer in the repository uses Admin API `5.0.0`; the whole backend suite
passes.

---

## 🔒 Phase N: Constitution Compliance Verification [MANDATORY COMPLIANCE SECTION]

**Purpose**: Verify constitution requirements and feature-scope compliance.

### 🔒 Constitution Compliance Verification [MANDATORY]

#### Design Phase Verification [MANDATORY]

**Constitution Reference**: PRECONDITIONS checklist

- [X] T109 Verify that every task in `specs/20261213-205021-decouple-credential-lifecycle/tasks.md` traces to a requirement, scenario, success criterion or binding constraint of this feature (Feature Scope & Deferred Findings).
- [X] T110 Verify that the five terms are in the glossary of `ARCHITECTURE.md` §12 and of `AGENTS.md`, and that code, contract and guides use them (Principle V).
- [X] T111 Verify that `examples/config/` and `charts/agentic-identity-broker/` hold no new key, value or template for this feature, as T008 recorded (Principle VII).
- [X] T112 Verify that `api/admin/openapi.yaml` states `5.0.0` and the contract that the maintainer confirmed, and that `api/enduser/openapi.yaml` is unchanged (Principles IV, X).
- [X] T113 Verify that the new ADR in `adrs/` records the maintainer's written confirmation of the contract and of each Review Item, and reference it in the PR description (Principle X; API-005).
- [X] T114 Verify that `migrations/066_add_service_credential_changed_at.{up,down}.sql` is the only schema change and matches `data-model.md` (Principle IX).
- [X] T115 Verify that no file under `web/` changed, so that the frontend tasks of the template do not apply (Principle XI; R21).
- [X] T116 Verify that `spec.md` links Journeys 1 to 5 to their scenarios and that their HTTP exchanges and decoded claims match `api/admin/openapi.yaml` (Principle XIV).
- [X] T117 Verify that `tests/e2e/` holds one `It()` for each of the 58 scenarios, with realistic expectations, no always-fail placeholder, no `XIt`, `PIt` or `Skip()` and no red-phase comment (Principle XIII).
- [X] T118 Verify that every log event and span of the feature is in `specs/20261213-205021-decouple-credential-lifecycle/contracts/observability.md`, and that the feature added no metric instrument (Principle XV).

#### Implementation Phase Verification [MANDATORY]

**Constitution Reference**: Implementation Phase checklist

**Feature Scope** (Development Requirements):

- [X] T119 Verify that the two findings of `research.md` §Findings outside the scope were reported to the user and not corrected, and that only user-approved issue URLs are under `Future Work` in `specs/20261213-205021-decouple-credential-lifecycle/tasks.md` (Feature Scope & Deferred Findings).

**API & Documentation** (Principles IV, X):

- [X] T120 [P] Verify that the handlers match `api/admin/openapi.yaml` exactly: paths, members, status codes, headers and the fixed messages of R17, and that no response, example or enum contains `REDACTED` (API-002 to API-004; SC-003).
- [X] T121 [P] Verify that `docs/guides/manage-agents-and-services.md` holds the 4.x migration for every removed member, that no page under `docs/` still shows `client_secret` in a service response or a credential in a configuration write, and run `just docs-lint` on the changed pages (FR-031; `AGENTS.md`, Documentation Scope).

**Architecture & Documentation** (Principle II):

- [X] T122 Verify that `ARCHITECTURE.md` sections "3.1.5. Encryption Vault for OAuth Tokens", 3.1.z, 3.1.z.1, 4.3, 5, 10 and 12 describe the final code, and that the ADR and the code agree (API-006, API-007).
- [X] T123 [P] Verify that the new ADR in `adrs/` has status "Accepted", a UTC timestamp file stem and the five supersession notes, and that every changed text names an ADR by its full file stem (Principle II).

**Configuration** (Principle VII):

- [X] T124 [P] Verify that `internal/ports/config.go` is unchanged and that the feature reads no new configuration value (R21).

**Database & Persistence** (Principle IX):

- [X] T125 [P] Verify that `migrations/` has exactly one new pair with the number `066`, that it is atomic and that it reads no row (DB-002, DB-003).
- [X] T126 [P] Verify that `tests/integration/migrations/service_credential_changed_at_migration_test.go` covers apply, rollback, reapply and data integrity against PostgreSQL (DB-002, DB-003).
- [X] T127 [P] Verify that `tests/integration/storage/infra/` covers both new statements and the changed `Create` and read methods against PostgreSQL with the production migrations, and that DB-004 holds for a service (`thirdparty_service_scoped_writer_test.go`, T031) and for a service account (`service_account_test.go`, T077) (DB-004).
- [X] T128 Verify that `internal/domain/thirdparty/` depends on the focused ports only, and that the domain and handler unit tests use focused port fakes. No entity is added, so `docs/STORAGE_EXTENSION_GUIDE.md` does not apply (Principles VI, IX).
- [X] T129 Verify that every new or changed SQL statement in `internal/adapters/storage/postgres/thirdparty_provider.go`, `migrations/` and the tests lists its columns, with no `SELECT *`, `table.*` or `RETURNING *` (`AGENTS.md`, Code Style).

**Security** (Principles I, III):

- [X] T130 Verify in `internal/domain/thirdparty/service.go` and `service_account_service.go` that every refusal changes nothing, that `If-Match` is mandatory on both credential writes, that both credential writes accept only UUID path identifiers, that a configuration write reads no credential file and cannot change a filesystem binding key, that the service credential write needs an operator principal, and that no option bypasses a check (SR-002, SR-003; FR-024, FR-035, FR-037).
- [X] T131 [P] Verify that encryption goes only through `ports.EncryptionPort` under the `service_id` context, that `internal/` holds no new cryptographic code and no digest of a service secret, and that a configuration write and an Admin API read decrypt nothing (SR-001, SR-005, SR-007; Principle III).
- [X] T132 [P] Verify that the two audit records in `internal/domain/thirdparty/service.go` follow `coding-standards/LOGGING.md`: typed definitions under `event`, `operator_principal` as `id.Principal`, closed value sets, and no credential in any record (FR-028; SR-004; Principles I, XV).

**Coding Standards** (Principle XV):

- [X] T133 Verify the added and changed code in `internal/` against the review checklists of `coding-standards/LOGGING.md` and `coding-standards/OPENTELEMETRY.md`.
- [X] T134 Verify that every test of `specs/20261213-205021-decouple-credential-lifecycle/contracts/observability.md` §7 exists and passes, and that both span descriptions are in `docs/reference/telemetry-descriptions.yaml`.
- [X] T135 Verify that no check is disabled: no new `//nolint` without a reason, no new exclusion in `.golangci.yml`, and no exemption in the principal or domain-event guard tests.

**Architecture Patterns** (Principles VI, XII):

- [X] T136 Verify that rules, guards, comparison and audit are in `internal/domain/`, that the handlers in `internal/adapters/http/handlers/admin/` only parse input, detect member presence and map errors, and that `just check` passes `portbypass` and `routingwiring` (Principle VI).
- [X] T137 Verify that the new port is wired only in `internal/app/builder.go` and that the four routes are registered only in `internal/adapters/http/routing/admin.go` (Principle XII).

**Testing** (Principle VIII):

- [X] T138 Verify from the commit history of `internal/` and `tests/` that tests preceded or accompanied each implementation task, and that unit tests changed minimally after they were written.
- [X] T139 Verify that unit, integration and E2E tests cover the feature, that each test can fail (`testcanfail` in `just check`), and that no script in `scripts/` validates code correctness.

**E2E Acceptance Testing** (Principle XIII):

- [X] T140 Verify that each `It()` in the seven new files in `tests/e2e/` maps to exactly one scenario of `spec.md`, carries its scenario comment, follows the Ginkgo and Gomega rules of `tests/e2e/AGENTS.md`, and sits in a `Describe` → `Context` → `It` hierarchy; update the `file:line` column of `plan.md` §Scenario Mapping.
- [X] T141 Verify from the history of the seven new files in `tests/e2e/` that only fixtures changed after Phase 2f, not test logic.
- [X] T142 Run `ginkgo -v --label-filter="!performance && !docker" ./tests/e2e/` and confirm that all tests pass, with the 58 scenarios of this feature among them.

**Full gate**:

- [X] T143 Follow sections 1 to 6 of `specs/20261213-205021-decouple-credential-lifecycle/quickstart.md` and confirm each expected result.
- [X] T144 Run `just verify` and record the result, with any stage that could not run in this environment, in a `## Validation results` section of `specs/20261213-205021-decouple-credential-lifecycle/tasks.md` (`CONTRIBUTING.md`; quickstart §7).

---

## Phase R: Review follow-up of 2026-12-30

The review of pull request #737 changed FR-013 and FR-017 and added User Story 3 Scenarios 16 and 17, so the feature has 60 scenarios. Where they differ, these tasks replace the destination rules of T022, T059 and T063.

- [X] T145 [US3] Write the `It()` blocks of Scenarios 16 and 17 in `tests/e2e/service_credential_write_test.go`, and the unit cases for stated endpoints, a stored metadata document and missing endpoints in `internal/domain/thirdparty/service_credential_write_test.go`. Make each fail before T146.
- [X] T146 [US3] In `internal/domain/thirdparty/service_credential_write.go`, make stated endpoints win over discovery, refuse a new issuer without endpoints when a `discovery.metadata_url` is stored, and fill missing endpoints by discovery.
- [X] T147 [US3] Align `api/admin/openapi.yaml`, `docs/guides/manage-agents-and-services.md`, `adrs/20261223-153900-separate-credential-writes.md` and the design documents of this feature.

---

## Dependencies & Execution Order

### Phase Dependencies

- **Refactoring (Phase 0)**: none. Committed on its own before feature code.
- **Setup (Phase 1)**: none; parallel with Phase 0.
- **Design Preconditions (Phase 2)**: after Phases 0 and 1. 2b, 2g, T014 and T015 can proceed in
  parallel with 2a and 2c; T016 waits for the answer to DB-059 in T011. T007, T012 and T013 run in that order: all three edit
  `ARCHITECTURE.md`, and T007 and T012 also edit `AGENTS.md`. Phase 2f starts after T011 and
  after T016, because the helper of T019 needs the column.
- **Foundational (Phase 2.5)**: after all of Phase 2. Blocks every user story.
- **User Stories (Phases 3 to 9)**: after Phase 2.5, in the order below.
- **Consumers and Documentation (Phase 10)**: after Phases 3 to 7. T102, T103 and
  T104 can start after Phase 5.
- **Compliance (Phase N)**: last.

The suites of R20 that send the old contract in their own request bodies fail between Phase 2.5
and Phase 10. So do the two process-level tests of T101, which `just test-integration-postgres`
runs; the phase gates before Phase 10 therefore run its storage packages by name (T045). The
focused run of each story is the gate of its phase; `just test-e2e-backend` and
`just test-integration-all` are the gates of Phase 10. `just check` and `just test` pass at every
checkpoint.

### User Story Dependencies

- **US1 (P1)**: after Phase 2.5.
- **US2 (P1)**: after US1. Its guards are part of `UpdateConfiguration`. The `400` refusal of
  US2.1 to US2.5 is built in US1 (T048, T051), so that no phase accepts and ignores a credential
  member.
- **US3 (P1)**: after US2. It removes the old `Update` and the retention code, and US2.9 and US3.13
  share the create path of Phase 2.5. US1 to US3 are one deliverable (plan §Implementation Phase
  Overview).
- **US4 (P2)**: after US3. US4.6 needs a credential write; US4.1 to US4.4 already pass after
  Phase 2.5.
- **US5 (P2)**: after Phase 2.5. Independent of US1 to US4; it touches the service-account files
  only, with the two existing service-account E2E suites (T082).
- **US6 (P2)**: after US3 and US5. It adds tests and corrections, not a new operation.
- **US7 (P3)**: after US3.

### Within Each User Story

Tests before implementation; model before domain service; domain service before handler; handler
before route; the story's focused E2E run last.

### Parallel Opportunities

- Phase 2: T015 beside the tasks of 2a to 2c; then T018 and T019; then
  T020 to T026, one file each.
- Phase 2.5: T030, T031, T032, T033 and T034
  together; T044 beside T043.
- Each story: its `[P]` test tasks together (different files).
- US5 beside US1 to US4, by a second author. US7 beside US4 after US3; both add cases to
  `internal/domain/thirdparty/service_test.go`, so merge with care.
- Phase 10: T094 to T104 together.

---

## Parallel Example: Phase 2f

```bash
# After the fixtures and helpers exist, one author per file:
Task: "User Story 1 scenarios in tests/e2e/service_configuration_write_test.go"
Task: "User Story 2 scenarios in tests/e2e/service_configuration_write_refusal_test.go"
Task: "User Story 3 scenarios in tests/e2e/service_credential_write_test.go"
Task: "User Story 4 scenarios in tests/e2e/service_credential_read_test.go"
Task: "User Story 5 scenarios in tests/e2e/service_account_credential_test.go"
Task: "User Story 6 scenarios in tests/e2e/credential_write_concurrency_test.go"
Task: "User Story 7 scenarios in tests/e2e/service_credential_audit_test.go"
```

## Parallel Example: User Story 1

```bash
# Tests for User Story 1, written together:
Task: "Configuration validation without a secret in internal/domain/model/thirdparty_oauth2_provider_test.go"
Task: "UpdateConfiguration cases in internal/domain/thirdparty/service_test.go"
Task: "Read-modify-write and refused-member PUT cases in internal/adapters/http/handlers/admin/services_handler_test.go"

# Then, in order:
Task: "Configuration validation in internal/domain/model/thirdparty_oauth2_provider.go"
Task: "UpdateConfiguration in internal/domain/thirdparty/service.go"
Task: "UpdateService in internal/adapters/http/handlers/admin/services_handler.go"
Task: "Focused E2E run of tests/e2e/service_configuration_write_test.go"
```

## Parallel Example: User Story 3

```bash
# Tests for User Story 3, written together:
Task: "Stated-credential validation in internal/domain/model/thirdparty_oauth2_provider_test.go"
Task: "ReplaceCredential cases in internal/domain/thirdparty/service_test.go"
Task: "PUT credential cases in internal/adapters/http/handlers/admin/services_handler_test.go"
Task: "Route case in internal/adapters/http/routing/admin_test.go"
```

## Parallel Example: User Story 5

```bash
# Tests for User Story 5, written together:
Task: "ReplaceCredential and Update cases in internal/domain/thirdparty/service_account_service_test.go"
Task: "Credential GET and PUT cases in internal/adapters/http/handlers/admin/service_accounts_handler_test.go"
Task: "Ciphertext cases in tests/integration/storage/infra/service_account_test.go and tests/integration/service_account_encryption_test.go"
Task: "Route cases in internal/adapters/http/routing/admin_test.go"
```

---

## Implementation Strategy

### MVP First (User Stories 1 to 3)

User Story 1 alone must not be released: it removes the old way to rotate a secret before User
Story 3 adds the new one, and the `409` rules of User Story 2 are missing. A credential member in
a configuration write is refused with `400` from Phase 3 on. The smallest releasable state is
User Stories 1 to 3 together.

1. Phase 0: split the validation; commit on its own.
2. Phase 1 and Phase 2: contract merged and confirmed in writing, ADR, glossary, migration `066`
   with its tests, 58 E2E tests written, observability design checked.
3. Phase 2.5: read view, scoped storage port, reads without decryption, create with a nested
   credential.
4. Phases 3, 4 and 5: configuration write, refusals, credential write.
5. **Stop and validate**: run the focused suites of the three stories and Journeys 1, 2, 3 and 5
   of `quickstart.md` §5.

### Incremental Delivery

1. After the MVP: User Story 4 (credential read and `changed_at`), then User Story 5 (service
   accounts). Admin API `5.0.0` is one breaking change (spec, Clarifications), so User Story 5
   belongs to the same release as the MVP.
2. User Story 6 (interleavings proved on PostgreSQL), then User Story 7 (audit records).
3. Phase 10 and Phase N before the pull request.

### Parallel Team Strategy

1. One author takes Phase 0 while a second prepares Phase 2a to 2d.
2. After T011, the seven E2E files of Phase 2f have one author each.
3. After Phase 2.5, one author takes US1 → US2 → US3 → US4 → US7 (the service path); a second
   takes US5 (the service-account path), then the race test of US6.
4. Phase 10 tasks are independent by file family.

---

## Design notes

Tasks T001, T008, T017, T029, T087 and T108 write
their results here.

### Validation rules in call order (T001)

`ValidateForCreate` and `ValidateForUpdate` apply these rules in this order. "Configuration" and
"credential state" follow the field groups of `data-model.md` §ThirdpartyOAuth2Service.

| # | Rule | Class | Difference between create and update |
|---|---|---|---|
| 1 | `metadata` is valid | configuration | none |
| 2 | `icon_svg` is valid | configuration | none |
| 3 | `discovery.resource_url` source, and for a discovery-backed service the client method with its identity, issuer, endpoints and `resource` parameter | configuration, except the client-method identity (credential state set by discovery) | none |
| 4 | `canonical_id` syntax | configuration | none |
| 5 | the service ID is set | configuration | update only |
| 6 | `display_name` is present, at most 255 characters | configuration | none |
| 7 | `client_registration` agrees with method, flavor, source and discovery | credential state | none |
| 8 | `credential_source` is known; `filesystem` needs a `canonical_id` and no inline credential | credential state | none |
| 9 | `token_endpoint_auth_method` is known; the DCR methods need protected-resource DCR | credential state | none |
| 10 | a CIMD client has no secret and no `client_id`; a public client has no secret and a `client_id`; another client has a secret | credential state | none |
| 11 | `oauth2_flavor` is known | configuration | none |
| 12 | a confidential client has a plaintext secret | credential state | update also accepts ciphertext of a DCR client or of a retained secret |
| 13 | `google`: the key parses; `client_id`, endpoints and an empty issuer come from it; a given issuer has the host of `token_uri` | credential state | none |
| 14 | `standard`, `github`: `client_id` is present, except for CIMD and `filesystem` | credential state | none |
| 15 | `standard`, `github`: issuer and endpoints are present and use HTTPS | configuration | none |
| 16 | `metadata_url`, scopes, `protected_resources` and `authorization_params` are valid | configuration | none |
| 17 | a client without a secret has no client credential in `authorization_params` or in the token endpoint | credential state over configuration values | none |

The split keeps this order, because the order decides which error a request with several faults
gets. The configuration rules are therefore two functions, `validateIdentityConfiguration` (1 to 6)
and `validateProviderConfiguration` (15 and 16), around `validateCredentialState` (7 to 14).

### Configuration (T008)

No configuration parameter changes. `internal/ports/config.go`, the keys of `docs/configuration.md`,
the files of `examples/config/` (other than the sentence of T104) and the chart's values and
templates stay as they are. The chart's migration Job applies every pair in `migrations/`, so it
applies `066` without a change.

### Approval (T011)

The maintainer answered with one approval of the design, "Design LGTM!" (pull request #737,
2026-12-23), not item by item. The new ADR quotes it and records each Review Item as proposed.

### Review of the journeys (T017)

Journeys 1 to 5 agree with their linked scenarios and with `api/admin/openapi.yaml`; no finding
needs a change of `spec.md`.

- Each exchange uses a path, method and body member of the contract, and each error message is a
  fixed text of R17.
- The ETag sequences are continuous: `"7"`, `"8"`, `"9"`, then `"4"`, `"5"`, then `"2"`, `"3"`, `"4"`.
- Token T2: `iat` 1797120000 is 2026-12-13T00:00:00Z and `exp` 1801353600 is 2027-01-31T00:00:00Z.
  `exp` 1798675200 of T1 is 2026-12-31T00:00:00Z. Both fingerprints have the form `SHA256:` and 43
  Base64 characters; their values are synthetic.
- No configuration block applies, which agrees with "Configuration (T008)".

### Observability check (T028)

`contracts/observability.md` agrees with both standards. Neither needs an amendment.

- The two identifiers follow `<bounded_context>.<subject>.<past_tense_verb>`. The levels are those of
  LOGGING.md section 3: `Info` for a committed change, `Warn` for a refused input.
- `operator_principal`, `service_id`, `operation` and `reason` are canonical keys. `changes`,
  `operation` and `reason` have closed value sets. `previous_observed_credential` uses the required
  prefix, and `changed_at` the `<name>_at` form.
- `client_id` is permitted (section 6.3); a CIMD client ID is a URL and passes through
  `security.RedactURL` (section 6.2).
- The two span names are constant and use the existing `storage` scope. `startStorageSpan` sets the
  kind, the status and `storage.outcome`. The feature adds no metric and no attribute namespace.

### Observability test map (T029)

| Row of `contracts/observability.md` §7 | Task |
|---|---|
| Domain service, accepted credential write | T089 |
| Domain service, each `reason` | T089 |
| Domain service, configuration write | T047, T089 |
| Domain service, Admin API read operations | T033 |
| Handler, refused configuration write | T048 |
| `ServiceCredentialMetadata.LogValue` | T030 |
| Ledger handler | T090 |
| PostgreSQL adapter spans | T032 |
| Existing guards | T093 |

| Path that handles a credential | Absence of the credential in logs |
|---|---|
| Service create with a nested credential | T033, T034 |
| Service configuration write that carries a secret | T048, US2.5 |
| Service credential write, accepted and refused | T089, US7.1, US7.2 |
| Service-account configuration write that carries a `credential` | US5.2 (response), handler tests of User Story 5 |
| Service-account credential write | tests of User Story 5 |

The only logged principal is `operator_principal` of the acting operator, an `id.Principal` in
`credential_changed`, `credential_rejected` and the present service-account records.

### Location of the implementation and its tests

`service.go`, `services_handler.go` and their test files were already large. The new code has its
own files in the same packages. A task that names the earlier file is complete with these:

| Named in the tasks | File |
|---|---|
| credential validation in `thirdparty_oauth2_provider.go` (T058, T062) | `internal/domain/model/service_credential_write.go` and its test |
| `UpdateConfiguration` in `service.go` (T047, T050, T054, T055, T085) | `internal/domain/thirdparty/service_configuration_write.go` and its test |
| `ReplaceCredential` in `service.go` (T059, T063, T085, T089, T092) | `internal/domain/thirdparty/service_credential_write.go` and its test |
| credential handlers and refused members in `services_handler.go` (T053, T060, T064) | `internal/adapters/http/handlers/admin/service_credential.go` and its test |
| configuration-write handler tests in `services_handler_test.go` (T034, T048, T053, T086) | `internal/adapters/http/handlers/admin/services_configuration_write_test.go` |

`credential_source_transitions_test.go` was removed after its cases moved to
`service_credential_write_test.go` and `credential_source_test.go` (T066).

### Version handling (T087)

The tests of T084 to T086 show no difference from R12. No code changed for T087.

### Further suites changed for the contract (T108)

These files are not named in a task. Only request bodies, response members, or the write that
reaches a precondition changed.

- `tests/e2e/`: `agent_external_id_upsert_test.go` (also applies the down migration `066` before
  `065`), `agent_self_grant_validation_test.go`, `agent_subject_exchange_denial_test.go`,
  `agent_subject_exchange_support_test.go`, `agent_subject_exchange_test.go`,
  `capability_model_upgrade_test.go`, `client_id_session_invalidation_helpers_test.go`,
  `client_id_session_invalidation_test.go`, `principal_kind_isolation_test.go`,
  `service_account_session_lifecycle_test.go`, `frontend/client_id_invalidation_test.go`, and the
  support files `bootstrap/credential_server.go`, `fixtures/agent_self_grant.go`,
  `fixtures/agent_subject_exchange.go`
- `tests/integration/`: `migrations/agent_grants_migration_test.go`,
  `storage/infra/client_identity_fixture_test.go`
- `internal/`: `adapters/http/handlers/admin/object_metadata_harness_test.go`,
  `object_metadata_write_paths_test.go`, `repositories_test.go`,
  `service_accounts_metadata_test.go`, `services_metadata_test.go`,
  `domain/oauth2session/client_identity_callback_test.go`, `credential_identity_test.go`,
  `fake_repos_test.go`, `domain/thirdparty/client_identity_update_test.go`

## Validation results

Runs of 2026-12-23. "Local" is the container of the implementation session, which has no Docker
daemon and no IPv6. "CI" is the run on pull request #737 for commit `fd0ba18`.

| Stage | Local | CI |
|---|---|---|
| `just check` | pass | pass (job "Unit tests") |
| `just test` | pass, except `TestNewGuardedTransport_BlocksPrivateDialsAndBypassesProxy` and `TestFetcher_SSRF_BlocksLoopbackIPv6`: the container has no IPv6 address family | pass |
| `just test-integration` | pass | pass |
| `just test-integration-postgres` | pass | pass |
| `just test-integration-infra` | only `TestServiceCredentialSourceAPI*` and `TestCredentialSourceMetadata*`, without the AWS emulator: pass | pass |
| `just test-e2e-backend` | 1364 passed, 0 failed, 5 skipped | pass |
| `just test-e2e-frontend` | 86 of 87 passed; the failed scenario still sent a top-level `client_secret`. It was corrected, and the 11 scenarios of the changed suites then passed | pass |
| `just test-e2e-extproc` | 111 passed; the agentgateway scenarios need Docker | pass |
| `just test-e2e-docker` | not run | pass |
| `just lint-plugin-test`, `web-test`, `cdk-test`, `mock-sample-agent-test`, `mock-upstream-oauth2-test` | pass | pass |
| `just security` | `gosec` and `govulncheck` pass; `osv-scanner` fails | scheduled on `main` only |

`osv-scanner` reports 16 advisories in `web/package-lock.json` and
`assets/docusaurus/package-lock.json`. The feature changes no dependency manifest, and the
scheduled scan of `main` has failed since 2026-12-22 (issue #772).

`gosec` first reported ten G101 findings on names and messages that contain "credential". Each
line has a `#nosec G101` with its reason, as the existing identifiers have.

**Red phase (T027)**: 56 of the 58 new scenarios failed on an assertion before the implementation.
US1.5 and US5.1 passed, as planned.

**Race test (T084)**: of 50 races, the configuration write won 12 and the credential write 38.
No run restored an earlier value.

**Manual journey (quickstart §5)**: with the seeded *Weather API* service, each request gave the
documented status and message. The log held two `credential_changed` records, one
`credential_rejected` record and no submitted secret. A second run of
`scripts/setup-dev-data.sh` found the existing services.

## Future Work

No issue URL is approved. `research.md` §Findings outside the scope of this feature describes two
findings that no task corrects:

1. A write that repeats the read-only `endpoints` or `discovery.client_method` of a
   discovery-backed service is refused, so the read-modify-write of User Story 1 requires the
   operator to omit both members for such a service.
2. **Recorded follow-up issue (not filed externally here)**: the present service audit records
   (`service.thirdparty.provider_created`, `provider_updated`, `provider_deleted`) carry no
   `operator_principal`. File a separate tracking issue to add operator attribution outside this
   feature and record its URL here once opened.

## Notes

- `[P]` tasks touch different files and have no unfinished dependency in their batch.
- `[US<n>]` maps a task to its user story.
- Tests fail on a concrete assertion before their implementation.
- Commit after each task or logical group; Phase 0 has its own commit.
- Stop at any checkpoint to validate the story.

# Implementation Plan: Decouple the Credential Lifecycle of Services and Service Accounts from Entity Updates

**Branch**: `jb/serene-sagan-jafjhx` | **Date**: 2026-12-14 | **Spec**: [spec.md](./spec.md)

**Input**: Feature specification from `specs/20261213-205021-decouple-credential-lifecycle/spec.md` (issue #694)

**Status**: Planned. The maintainer confirms the API contract (Constitution Principle X, spec
API-005) and the decisions in [Review Items](#review-items) before implementation starts.

## Summary

Today one `PUT` replaces a service's configuration and its credential together, so routine
configuration work can overwrite or erase a production secret. This feature gives each entity
that holds secret material two writes: a configuration write that cannot touch a secret, and a
credential write on a `credential` resource. Reads show non-secret credential metadata and no
placeholder. The Admin API moves from `4.4.0` to `5.0.0`.

- **Two operations in the existing domain service.** `ThirdpartyOAuth2ProviderService` gets a
  configuration write and a credential write in place of `Update`. The entity keeps its flat
  fields; `model.ServiceCredentialMetadata` is the new read view
  ([research R1](./research.md#r1--two-writes-in-the-existing-domain-service),
  [data model](./data-model.md)).
- **Validation split first.** A refactoring phase separates configuration validation from
  credential validation without a change of behaviour, so that a configuration write needs no
  secret, also for Google flavor
  ([R2](./research.md#r2--split-of-the-validation-pre-implementation-refactoring),
  [R10](./research.md#r10--google-flavor)).
- **The guarantee is in the SQL.** A new focused port has `UpdateConfiguration` and
  `ReplaceCredential`. Each statement names only its own columns and is conditional on the
  version ([R3](./research.md#r3--storage-each-write-names-only-its-own-columns),
  [R12](./research.md#r12--concurrency)).
- **A configuration write refuses credential material and unsafe changes.** `400` for a secret
  or a top-level credential member; `409` for a differing echoed `credential` block, a changed
  token destination of a stored secret, and a conversion that needs secret material
  ([R4](./research.md#r4--members-that-the-service-configuration-write-refuses) to
  [R7](./research.md#r7--conversions-on-the-configuration-write-and-a-difference-between-the-spec-and-the-code)).
- **A credential write states the complete credential.** `If-Match` is required and checked
  before the body. The write can name a new issuer and endpoints, change to or from Google flavor,
  and end discovery management
  ([R8](./research.md#r8--the-service-credential-write),
  [R9](./research.md#r9--discovery-backed-services)).
- **Reads without decryption.** Admin API reads no longer decrypt secrets and no longer return
  `client_secret` ([R11](./research.md#r11--reads-without-decryption-and-without-a-placeholder)).
- **Service accounts follow the rule.** The update loses `credential`; a credential-only
  operation reuses the present validation, encryption and no-change detection. No schema change
  ([R13](./research.md#r13--service-accounts)).
- **One new column.** Migration `066` adds the nullable `credential_changed_at`
  ([R16](./research.md#r16--stored-time-of-the-last-credential-change)).
- **Two typed audit records.** `service.thirdparty.credential_changed` and
  `service.thirdparty.credential_rejected` enter the domain event ledger when it is enabled; two
  storage spans; no metric ([observability contract](./contracts/observability.md)).
- **One ADR.** It records the rule, supersedes
  `20261202-083036-service-put-keeps-stored-client-secret` and partly supersedes four others
  ([R19](./research.md#r19--decision-record-and-architecture-documents)).

## Technical Context

**Language/Version**: Go 1.27.5

**Primary Dependencies**: chi v5 (routing), sqlx and pgx v5 (PostgreSQL adapter), golang-migrate
(migrations), `log/slog`, OpenTelemetry API, the existing `ports.EncryptionPort` adapters, the
existing `internal/domain/domainevent` package. No new dependency.

**Storage**: PostgreSQL. One new nullable column, `thirdparty_oauth2_services.credential_changed_at`,
in migration `066_add_service_credential_changed_at.{up,down}.sql`. `service_accounts` is
unchanged.

**Testing**: Go unit tests with testify (model, domain service, handlers); PostgreSQL integration
tests on embedded PostgreSQL through `tests/postgrestest` (migration, column-scoped statements,
ciphertext bytes, races); Ginkgo/Gomega E2E through the production bootstrap with a mock provider
that records the client ID and secret it receives.

**Target Platform**: Linux broker container; Darwin for development.

**Project Type**: Backend Admin API feature in the Go monorepo. No React UI, ExtProc, End-User
API, configuration, Helm or CDK change.

**Performance Goals**: A configuration write and an Admin API read perform no decryption (one
KMS-backed operation fewer per service than today). A credential write adds one `Encrypt` call
where the mode stores a secret. With the ledger enabled, a credential write adds one ledger row.

**Constraints**: No secret, part of a secret or digest of a service secret in any response, log
record, ledger row, span or metric (SR-004, SR-005). Fail closed; no plaintext fallback (SR-002,
SR-007). A stored operator secret never reaches a destination for which it was not supplied
(SR-003). Existing credentials stay usable without operator action (FR-032). The migration is
atomic and reads no row (DB-002, DB-003).

**Scale/Scope**: An administrative registry of tens to hundreds of services. 60 acceptance
scenarios. The contract change reaches about 30 E2E suites, 4 integration tests, 3 scripts and 11
documentation pages in the repository ([R20](./research.md#r20--admin-api-500-and-the-consumers-in-the-repository)).

## Constitution Check

*GATE: Must pass before Phase 0 research. Re-check after Phase 1 design.*

Verified against [.specify/memory/constitution.md](../../.specify/memory/constitution.md) (v5.3.0):

**Design Preconditions (BLOCKING)**:

- [x] **Domain Model**: [data-model.md](./data-model.md) documents the two aggregates, the field
  groups, the `ServiceCredentialMetadata` value object, the derived predicates, the credential
  modes and the outcome of every write.
- [x] **Domain Concepts**: Configuration Write, Credential Write, Service Credential, Credential
  Metadata and Token Destination are added to the `ARCHITECTURE.md` glossary and the root
  `AGENTS.md` glossary table ([definitions](./data-model.md#glossary-entries-architecturemd-and-the-root-agentsmd)).
- [x] **Entity IDs**: Not applicable; no new entity. The credential is addressed through its
  owning `ServiceID` or `ServiceAccountID`.
- [x] **Configuration Design**: No configuration parameter changes
  ([R21](./research.md#r21--what-does-not-change)).
- [x] **Config Examples**: No new keys. `examples/config/README.md` changes only the sentence that
  describes the registration request.
- [x] **Helm Deployment Contract**: No values or template change. The existing migration Job
  applies `066`. `charts/agentic-identity-broker/README.md` changes two sentences that describe
  Admin API requests.
- [x] **API Design First**:
  [contracts/admin-credential-openapi.yaml](./contracts/admin-credential-openapi.yaml) defines
  the change. It is merged into `api/admin/openapi.yaml` before any handler changes.
- [x] **API Documentation**: Admin API only (`api/admin/openapi.yaml`, `info.version` `5.0.0`).
- [ ] **API Changes**: Open until the maintainer confirms the contract and the
  [Review Items](#review-items) in writing (spec API-005). This is required before
  implementation, not before planning; the new ADR records the confirmation.
- [x] **Database Design**: `066_add_service_credential_changed_at.{up,down}.sql`, go-migrate
  naming, atomic ([schema](./data-model.md#postgresql-schema--migration-066_add_service_credential_changed_at)).
- [x] **E2E Acceptance Tests**: Planned for all 60 scenarios before implementation
  ([Testing Strategy](#testing-strategy)).
- [x] **E2E Test Mapping**: One `It()` per scenario ([Scenario Mapping](#scenario-mapping)).
- [x] **E2E Red Phase**: Tests assert concrete status codes, headers, bodies and the credentials
  that the mock provider receives. They fail against the present handlers (`404` on the new
  routes, old response shape) without placeholder assertions.
- [x] **Frontend Playwright E2E**: Not applicable; no UI change. `tests/e2e/frontend/service_icons_test.go`
  changes only the Admin API request bodies that seed its services.
- [x] **Frontend Screenshots**: Not applicable.

**Implementation Considerations**:

- [x] **Security-First**: The feature removes a way to damage a credential and adds none to
  bypass a control. Every refusal changes nothing (SR-002). `If-Match` is mandatory on credential
  writes. A credential write needs an operator principal. No signature rule, trust anchor or
  verification step changes.
- [x] **Architecture Docs**: `ARCHITECTURE.md` sections "3.1.5. Encryption Vault for OAuth
  Tokens" (the second of two headings numbered 3.1.5; not "3.1.5. Tool Approval Domain"), 3.1.z,
  3.1.z.1, 4.3 (the two new stored events), 5 (Admin API `5.0.0`), 10 (the new ADR) and 12
  (glossary), and the ADR index of the root `AGENTS.md`.
- [x] **ADRs**: One new ADR with status "Accepted", file stem `<UTC creation time>-separate-credential-writes`
  (the timestamp is assigned when the file is created). It supersedes one ADR and partly
  supersedes four ([R19](./research.md#r19--decision-record-and-architecture-documents)).
- [x] **Library-First Security**: Encryption only through `ports.EncryptionPort`. No new
  cryptographic code, no digest of a service secret.
- [x] **Zalando Guidelines**: Kebab-case path segments, snake_case members, singular sub-resource
  for a one-to-one relation, `PUT` for full replacement, `412`/`428` with strong ETags, the
  existing `{"error", "message"}` envelope (API-008).
- [x] **End-User Docs**: Admin-only change; no new `docs/api/` page. `docs/guides/manage-agents-and-services.md`
  describes the new contract and the migration from 4.x (FR-031); the pages listed in
  [R20](./research.md#r20--admin-api-500-and-the-consumers-in-the-repository) are corrected.
  `docs/` gets no operational or implementation content.
- [x] **Migration Testing**: Integration tests cover apply, rollback and reapply of `066`, and
  that it changes no secret, marker or session column.
- [x] **Hexagonal Architecture**: Rules, guards, comparison and audit are in `internal/domain`.
  Handlers parse input, detect member presence and map errors. The new port is implemented by the
  PostgreSQL adapter. Routes are added in `internal/adapters/http/routing/admin.go`; wiring is in
  `internal/app/builder.go`. No handler-to-port shortcut.
- [x] **Persistence Patterns**: A focused two-method port in `internal/ports/thirdparty_provider.go`,
  `sqlx`, explicit column lists, `StorageError` wrapping, a storage-adapter accessor
  (`004-storage-layer-architecture`, `20261204-150000-postgres-only-storage`).
- [x] **Coding Standards (Principle XV)**: New records and spans are in
  [contracts/observability.md](./contracts/observability.md) with their required tests. No
  amendment to `LOGGING.md` or `OPENTELEMETRY.md` is needed.

*No BLOCKING check fails. The open API-changes item is the stakeholder confirmation that Principle
X places before implementation.*

**Re-check after Phase 1 design**: unchanged. The design adds no entity, no configuration, no
dependency and no exception to a principle. Complexity Tracking is empty.

## Review Items

The maintainer confirms or corrects each item with the contract. The new ADR records the result.
SPEC-DISCOVERY and DEC-LEAVE-DISCOVERY were answered on 2026-12-14 (spec, Clarifications, analysis
remediation) and are now part of FR-010. The other fourteen items are open. FS-BINDING to
FLAVOR-OMIT come from the reviews of pull request #737 (spec, Clarifications, Session
2026-12-16).

| ID | Item | Proposal | Source |
|---|---|---|---|
| API-CONTRACT | Paths, member names and status codes of Admin API `5.0.0` | As in [the contract delta](./contracts/admin-credential-openapi.yaml) | spec API-005 |
| API-OPERATOR | Operator identity on the service credential write | `401` without an operator principal, as for service accounts and keys; the read needs none | [R15](./research.md#r15--operator-identity-on-credential-writes) |
| API-ECHO | Members that the echoed `credential` block omits | Not compared; only stated members are compared | [R5](./research.md#r5--the-echoed-credential-block) |
| DEC-LEVEL | Scope of `client_secret` refusal in FR-007 | Top level and inside `credential`; `metadata` keys keep normal validation and are not refused | [R4](./research.md#r4--members-that-the-service-configuration-write-refuses) |
| SPEC-DISCOVERY | Conversion of a manual service without a stored operator secret to a discovery-backed client | **Answered 2026-12-14**: keep the present behaviour (`client_method_changed`); add only the `409` for a service with a stored operator secret (FR-010). | [R7](./research.md#r7--conversions-on-the-configuration-write-and-a-difference-between-the-spec-and-the-code) |
| DEC-LEAVE-DISCOVERY | A configuration write that removes `discovery.resource_url` from a discovery-backed service | **Answered 2026-12-14**: `409`; the conversion is a credential write (FR-014). Recorded as FR-010 (c) and User Story 2 Scenario 11. | [R9](./research.md#r9--discovery-backed-services) |
| DEC-DCR-TIME | `changed_at` of a discovery-backed client | Set when discovery stores a new client | [R16](./research.md#r16--stored-time-of-the-last-credential-change) |
| DEC-AUDIT | Names, typing and scope of the two records | Typed ledger events `service.thirdparty.credential_changed` and `credential_rejected`; rejection record only for `400` credential rules and `409` stored-state rules; no `references` | [R14](./research.md#r14--audit-records) |
| DB-059 | Schema change | One nullable column, no backfill | [R16](./research.md#r16--stored-time-of-the-last-credential-change) |
| ADR-NEW | Slug and supersessions of the new ADR | `separate-credential-writes`; one superseded, four partly superseded | [R19](./research.md#r19--decision-record-and-architecture-documents) |
| TEST-RETENTION | `tests/e2e/service_client_secret_retention_test.go` | Migrated to Admin API `5.0.0` requests and retained as a separate check so the conflicting manual vs discovered endpoint precedence and token-refresh journey stays covered end to end | [R20](./research.md#r20--admin-api-500-and-the-consumers-in-the-repository) |
| FS-BINDING | A rename or destination change of a filesystem service on the configuration write | `409`; the credential write with source `filesystem` states the new `canonical_id` and destination (FR-035, FR-009, FR-013). Alternative: allow the rename and write a credential record | [R6](./research.md#r6--destination-rule-on-the-configuration-write) |
| DEC-DCR-REREG | DCR re-registration on a configuration write of a discovery-backed service | Keep it as the one stated exception to FR-006; client, ciphertext and `credential_changed_at` in one statement; no `credential_changed` record (FR-036). Alternative: route it through `ReplaceCredential` and write a record | [R9](./research.md#r9--discovery-backed-services) |
| CRED-WRITE-UUID | A canonical name given to a new entity at the same version as a stale `If-Match` | Credential writes address both entities by UUID; a canonical ID answers `400` (FR-037). Alternative: an opaque ETag that binds UUID and version on every write | [R8](./research.md#r8--the-service-credential-write) |
| GOOGLE-LEAVE | Leaving Google flavor in one write | The credential write states the target flavor, the complete credential and the destination, for every target mode (FR-013, FR-014) | [R10](./research.md#r10--google-flavor) |
| FLAVOR-OMIT | An omitted `oauth2_flavor` on a configuration write | Keeps the stored flavor; no inference from the token endpoint (FR-005) | [R7](./research.md#r7--conversions-on-the-configuration-write-and-a-difference-between-the-spec-and-the-code) |

## Project Structure

### Documentation (this feature)

```text
specs/20261213-205021-decouple-credential-lifecycle/
├── plan.md              # This file
├── research.md          # Phase 0 output
├── data-model.md        # Phase 1 output
├── quickstart.md        # Phase 1 output
├── contracts/
│   ├── admin-credential-openapi.yaml   # Admin API 5.0.0 delta
│   └── observability.md                # Audit records, spans, required tests
├── checklists/requirements.md
└── tasks.md             # Phase 2 output (/speckit-tasks; not created by /speckit-plan)
```

### Source Code (repository root)

```text
api/admin/openapi.yaml                           # 5.0.0: credential resources, changed Service schemas

adrs/<UTC creation time>-separate-credential-writes.md   # new, Accepted
adrs/20261202-083036-service-put-keeps-stored-client-secret.md   # superseded note
adrs/041-oauth2-client-secret-file-overrides.md                  # partly superseded note
adrs/044-client-registration-independent-of-authentication.md    # partly superseded note
adrs/040-protected-resource-discovery-and-dcr.md                 # partly superseded note
adrs/20261125-154231-service-accounts-stored-jwt.md              # partly superseded note

migrations/
├── 066_add_service_credential_changed_at.up.sql
└── 066_add_service_credential_changed_at.down.sql

internal/
├── domain/
│   ├── model/
│   │   ├── thirdparty_oauth2_provider.go        # CredentialChangedAt; validation split; RedactedCopy removed
│   │   └── service_credential_metadata.go       # new value object, LogValuer, predicates
│   └── thirdparty/
│       ├── service.go                           # UpdateConfiguration, ReplaceCredential, Describe; retention code removed
│       ├── events.go                            # new: two domainevent definitions
│       └── service_account_service.go           # ReplaceCredential; Update without Credential
├── ports/
│   └── thirdparty_provider.go                   # ThirdpartyOAuth2ProviderScopedWriter
├── adapters/
│   ├── storage/
│   │   ├── factory.go                           # accessor for the new port
│   │   ├── postgres/thirdparty_provider.go      # two column-scoped statements; credential_changed_at in reads and create
│   │   └── postgres/thirdparty_provider_record.go   # credential_changed_at in the row mapping
│   └── http/
│       ├── handlers/admin/services_handler.go          # request/response shapes; credential GET and PUT
│       ├── handlers/admin/service_accounts_handler.go  # credential GET and PUT; update refuses credential
│       └── routing/admin.go                            # four routes
├── app/builder.go                               # pass the new port to the provider service
└── config/credential_files_runtime_test.go      # test only: new create body and credential block

cmd/agentic-identity-broker/credential_files_integration_test.go   # test only: same change

tests/
├── storagefake/storagefake.go                         # accessor and fake methods for the new port
├── e2e/
│   ├── service_configuration_write_test.go            # new, User Story 1
│   ├── service_configuration_write_refusal_test.go    # new, User Story 2
│   ├── service_credential_write_test.go               # new, User Story 3
│   ├── service_credential_read_test.go                # new, User Story 4
│   ├── service_account_credential_test.go             # new, User Story 5
│   ├── credential_write_concurrency_test.go           # new, User Story 6
│   ├── service_credential_audit_test.go               # new, User Story 7
│   ├── service_client_secret_retention_test.go        # migrated to v5 and retained
│   ├── fixtures/services.go, fixtures/service_account.go   # builders for the new contract
│   ├── helpers/oauth2_credential_journey.go           # credential-resource calls with If-Match
│   └── (existing suites of research R20)              # request and response shape only
└── integration/
    ├── migrations/service_credential_changed_at_migration_test.go   # new
    ├── storage/infra/                                 # column-scoped statements, ciphertext bytes (services and service accounts), races
    ├── service_account_encryption_test.go             # credential write under the service_id context
    └── infra/service_credential_source_api_test.go, credential_source_metadata_test.go   # new contract

scripts/setup-dev-data.sh, seed-sample-data.sh, register-mock-thirdparty-service.sh

docs/guides/manage-agents-and-services.md        # new contract, 4.x migration table (FR-031)
docs/reference/api.md, docs/reference/telemetry-descriptions.yaml, docs/reference/telemetry.md
docs/api/enduser-api.md, docs/api/protected-resource-subresources.md, docs/reference/token-exchange.md
docs/concepts/encryption.md, docs/resources/security.md, docs/configuration.md
charts/agentic-identity-broker/README.md, examples/config/README.md, mocks/third-party-service/README.md

ARCHITECTURE.md, AGENTS.md, internal/ports/AGENTS.md, internal/adapters/AGENTS.md, tests/e2e/AGENTS.md
```

**Structure Decision**: The feature stays inside the existing `thirdparty` bounded context and the
existing hexagonal layers. It adds one model file, one events file, one port interface, two
storage statements, four handler methods and four routes. It adds no package, no entity and no
adapter. `web/`, `infra/`, `internal/extproc/` and `configs/` are not touched. Under `cmd/` only
one test file changes; no production code there changes.

## Implementation Phase Overview

*Detailed task breakdown is in `tasks.md` (generated by `/speckit-tasks`).*

| Phase | Purpose | For this feature |
|-------|---------|------------------|
| **Phase 0** | Pre-implementation refactoring | Split configuration validation from credential validation; no behaviour change |
| **Phase 1** | Setup | None beyond the branch; no dependency |
| **Phase 2** | Design Preconditions | Stakeholder confirmation; new ADR and supersession notes; glossary; `api/admin/openapi.yaml` `5.0.0`; migration `066` with its tests; the 60 E2E tests in the red phase |
| **Phase 2.5** | Foundational infrastructure | `CredentialChangedAt` and `ServiceCredentialMetadata`; the scoped-writer port and its two statements; non-decrypting reads; the new response shape and create with nested `credential`; fixtures and scripts on the new contract |
| **Phase 3** | User Story 1 (P1) | Configuration write keeps the credential for every mode and refuses a credential member with `400`, so that no phase accepts and ignores one |
| **Phase 4** | User Story 2 (P1) | Echo rule, destination rule and conversion rules (`409`); the refused members are complete from Phase 3 |
| **Phase 5** | User Story 3 (P1) | Service credential write, including destination, flavor and discovery conversions |
| **Phase 6** | User Story 4 (P2) | Credential resource read; `changed_at` |
| **Phase 7** | User Story 5 (P2) | Service-account configuration and credential writes; the two existing service-account E2E suites, because the fixture signature changes and `tests/e2e` is one Go package |
| **Phase 8** | User Story 6 (P2) | `If-Match` rules; race tests on PostgreSQL |
| **Phase 9** | User Story 7 (P3) | Typed audit records; ledger tests |
| **Phase 10** | Consumers and documentation | Rework of the other existing suites, integration tests, guides, reference pages, `just telemetry-doc` |
| **Phase N** | Constitution Compliance verification | `just verify`; checklist of the constitution |

User Stories 1 to 3 are one deliverable in practice: Stories 1 and 2 remove the old way to rotate
a secret, and Story 3 adds the new one. They are implemented in this order and merged together.

- [x] Phase 0 (refactoring): **include** — the present validation interleaves configuration and
  credential rules and demands the plaintext Google key on every update. Splitting it first, with
  all existing tests green, keeps the behaviour change of Phases 3 to 5 reviewable
  ([R2](./research.md#r2--split-of-the-validation-pre-implementation-refactoring)).
- [x] Phase 2.7 (entity boilerplate): **skip** — no new entity, repository or typed ID. The four
  new routes belong to two existing handlers, and the E2E tests fail in the red phase against the
  present router without stub handlers.

## Testing Strategy

### End-to-End (E2E) Acceptance Tests

**Test Location**: seven new files in `tests/e2e/` (see the mapping).

**Framework**: Ginkgo/Gomega, following [tests/e2e/AGENTS.md](../../tests/e2e/AGENTS.md).

**Test Organization**:

- **Top-level Describe**: one per file, named for `--focus`: "Service configuration write",
  "Service configuration write refusals", "Service credential write", "Service credential read",
  "Service account credential", "Credential write concurrency", "Service credential audit".
- **Nested Context**: the credential mode or precondition of the scenario.
- **It blocks**: one per acceptance scenario. A scenario with variants (for example `null` and
  the empty string) checks each variant inside its one `It()`.

Each scenario is a complete journey: it registers a service through the Admin API, performs the
write under test, and proves the effect where the scenario states one, by connecting a user
through the mock provider and reading the client ID and secret that the provider received.

#### Scenario Mapping

| Spec Scenario | E2E Test Location | Test Description |
|---------------|-------------------|------------------|
| US1.1 | `tests/e2e/service_configuration_write_test.go:29` | `It("keeps the stored client secret when a read response with a new icon is sent back")` |
| US1.2 | `tests/e2e/service_configuration_write_test.go:64` | `It("adds a scope to a Google-flavor service without its JSON key")` |
| US1.3 | `tests/e2e/service_configuration_write_test.go:92` | `It("changes the display name of a filesystem service without reading a credential file")` |
| US1.4 | `tests/e2e/service_configuration_write_test.go:112` | `It("keeps a CIMD public service public when no registration or method is stated")` |
| US1.5 | `tests/e2e/service_configuration_write_test.go:133` | `It("keeps the discovery-selected client on a protected-resource refresh")` |
| US1.6 | `tests/e2e/service_configuration_write_test.go:45` | `It("changes the ETag and not changed_at when only labels are replaced")` |
| US1.7 | `tests/e2e/service_configuration_write_test.go:145` | `It("registers a new DCR client on an issuer change and reports its changed_at")` |
| US2.1 | `tests/e2e/service_configuration_write_refusal_test.go:38` | `It("refuses a client_secret and names the credential resource")` |
| US2.2 | `tests/e2e/service_configuration_write_refusal_test.go:45` | `It("refuses the placeholder REDACTED as a client_secret")` |
| US2.3 | `tests/e2e/service_configuration_write_refusal_test.go:52` | `It("refuses a null or empty client_secret")` |
| US2.4 | `tests/e2e/service_configuration_write_refusal_test.go:62` | `It("refuses each top-level credential member")` |
| US2.5 | `tests/e2e/service_configuration_write_refusal_test.go:77` | `It("names the refused member without the submitted value")` |
| US2.6 | `tests/e2e/service_configuration_write_refusal_test.go:94` | `It("refuses a changed issuer or token endpoint of a service with a stored secret")` |
| US2.7 | `tests/e2e/service_configuration_write_refusal_test.go:139` | `It("refuses conversion to a discovery-backed client before any discovery request")` |
| US2.8 | `tests/e2e/service_configuration_write_refusal_test.go:159` | `It("refuses a change of oauth2_flavor to or from google")` |
| US2.9 | `tests/e2e/service_configuration_write_refusal_test.go:184` | `It("refuses top-level credential members on create and creates no service")` |
| US2.10 | `tests/e2e/service_configuration_write_refusal_test.go:111` | `It("refuses an echoed credential block that differs from the stored credential")` |
| US2.11 | `tests/e2e/service_configuration_write_refusal_test.go:219` | `It("refuses to leave discovery management without a credential write")` |
| US2.12 | `tests/e2e/service_configuration_write_refusal_test.go:251` | `It("refuses a rename or destination change of a filesystem service")` |
| US3.1 | `tests/e2e/service_credential_write_test.go:69` | `It("rotates the client secret, leaves the configuration unchanged and refreshes with the new secret")` |
| US3.2 | `tests/e2e/service_credential_write_test.go:248` | `It("replaces the JSON key of a Google-flavor service and stores its token endpoint")` |
| US3.3 | `tests/e2e/service_credential_write_test.go:88` | `It("moves a stored service to filesystem credentials and removes the stored secret")` |
| US3.4 | `tests/e2e/service_credential_write_test.go:314` | `It("moves a filesystem service to a stored credential and requires both members")` |
| US3.5 | `tests/e2e/service_credential_write_test.go:103` | `It("makes a confidential client public and erases the stored secret")` |
| US3.6 | `tests/e2e/service_credential_write_test.go:345` | `It("changes a static service to CIMD registration and back")` |
| US3.7 | `tests/e2e/service_credential_write_test.go:117` | `It("binds a supplied secret to a new issuer and token endpoint in one write")` |
| US3.8 | `tests/e2e/service_credential_write_test.go:377` | `It("replaces a discovery-backed client with an operator client")` |
| US3.9 | `tests/e2e/service_credential_write_test.go:189` | `It("converts a standard-flavor service to Google flavor with a JSON key")` |
| US3.10 | `tests/e2e/service_credential_write_test.go:213` | `It("refuses the placeholder, a missing secret and a secret-only body")` |
| US3.11 | `tests/e2e/service_credential_write_test.go:224` | `It("refuses a combination that the registration and source rules do not allow")` |
| US3.12 | `tests/e2e/service_credential_write_test.go:236` | `It("answers 404 for the credential resource of an unknown service")` |
| US3.13 | `tests/e2e/service_credential_write_test.go:402` | `It("creates a service with a nested credential and uses it at the provider")` |
| US3.14 | `tests/e2e/service_credential_write_test.go:274` | `It("converts a Google-flavor service to a standard client with a new destination")` |
| US3.15 | `tests/e2e/service_credential_write_test.go:329` | `It("rebinds a filesystem service to another canonical ID")` |
| US3.16 | `tests/e2e/service_credential_write_test.go:133` | `It("sends a new secret to the stated endpoints of a service with a stored metadata document")` |
| US3.17 | `tests/e2e/service_credential_write_test.go:158` | `It("fills the endpoints of a service that was created while its issuer was unavailable")` |
| US4.1 | `tests/e2e/service_credential_read_test.go:30` | `It("reads a stored confidential service without client_secret or a placeholder")` |
| US4.2 | `tests/e2e/service_credential_read_test.go:85` | `It("lists services of every credential mode with the credential block of the single read")` |
| US4.3 | `tests/e2e/service_credential_read_test.go:46` | `It("shows no client ID, path or value for a filesystem service")` |
| US4.4 | `tests/e2e/service_credential_read_test.go:124` | `It("reports a DCR client as managed by discovery")` |
| US4.5 | `tests/e2e/service_credential_read_test.go:61` | `It("returns the credential block and the service ETag from the credential resource")` |
| US4.6 | `tests/e2e/service_credential_read_test.go:153` | `It("reports changed_at null until the first credential write")` |
| US5.1 | `tests/e2e/service_account_credential_test.go:82` | `It("changes scopes, name and metadata without changing the credential summary")` |
| US5.2 | `tests/e2e/service_account_credential_test.go:104` | `It("refuses a credential member in a configuration write")` |
| US5.3 | `tests/e2e/service_account_credential_test.go:118` | `It("replaces the JWT and keeps ID, name, ceiling and metadata")` |
| US5.4 | `tests/e2e/service_account_credential_test.go:140` | `It("refuses a JWT that breaks a stored-JWT rule")` |
| US5.5 | `tests/e2e/service_account_credential_test.go:156` | `It("keeps the ETag when the stored JWT is sent again")` |
| US5.6 | `tests/e2e/service_account_credential_test.go:175` | `It("returns the credential summary and the account ETag from the credential resource")` |
| US5.7 | `tests/e2e/service_account_credential_test.go:215` | `It("makes a failed account ready with a valid new JWT")` |
| US5.8 | `tests/e2e/service_account_credential_test.go:191` | `It("answers 404 for the credential resource of an unknown account")` |
| US6.1 | `tests/e2e/credential_write_concurrency_test.go:42` | `It("requires a current If-Match on a service credential write")` |
| US6.2 | `tests/e2e/credential_write_concurrency_test.go:58` | `It("keeps a rotation when a configuration write from an earlier read follows without If-Match")` |
| US6.3 | `tests/e2e/credential_write_concurrency_test.go:84` | `It("refuses a credential write with the ETag from before a configuration write")` |
| US6.4 | `tests/e2e/credential_write_concurrency_test.go:140` | `It("requires a current If-Match on a service-account credential write")` |
| US6.5 | `tests/e2e/credential_write_concurrency_test.go:153` | `It("leaves credential, configuration and ETag unchanged after a refused credential write")` |
| US6.6 | `tests/e2e/credential_write_concurrency_test.go:99` | `It("refuses a configuration write built before the client became public")` |
| US6.7 | `tests/e2e/credential_write_concurrency_test.go:175` | `It("does not let a reused canonical ID receive a credential write meant for the earlier entity")` |
| US7.1 | `tests/e2e/service_credential_audit_test.go:69` | `It("records one credential change with operator, service and metadata and no secret")` |
| US7.2 | `tests/e2e/service_credential_audit_test.go:97` | `It("records one rejection with the failed rule and no submitted value")` |
| US7.3 | `tests/e2e/service_credential_audit_test.go:137` | `It("records no credential change for a configuration write")` |

*Line numbers are added to this table when the tests are written in Phase 2.*

US1.5 states the present behaviour of a discovery refresh, and US5.1 the present behaviour of a
service-account update without a credential; both pass before the feature and are the baseline
that later phases must not break. Every other scenario fails first, on an assertion tied to
missing behaviour. US2.7 tests only the `409` for a service with a stored secret
(SPEC-DISCOVERY). US3.12 and US5.8 send their `404` write to unknown UUIDs with a well-formed `If-Match` (without
it the answer is `428`, and a canonical ID on PUT answers `400` per FR-037) and assert the API
error envelope so an unmatched route cannot pass. US7.3 exercises one service; the count of SC-005 is proved by a domain
unit test.

**Red Phase Requirements**:

- The tests compile and assert status codes, `ETag` values, exact error messages, the members of
  the `credential` block and the credentials that the mock provider received.
- No `XIt`, `PIt`, `XDescribe`, `PDescribe`, `XContext`, `PContext` or `Skip()`; no always-fail
  placeholder; no comment that marks a red phase.
- Each `It()` has a reachable failure call (`testcanfail`).

**Test Data Strategy**:

- Existing fixtures, changed to the new contract: `fixtures.CredentialServiceRequest`,
  `fixtures.ValidGoogleServiceRequest`, `fixtures.ValidGitHubServiceRequest` (nested
  `credential`), `fixtures.ServiceAccountUpdateBody` (no credential).
- New fixtures: `fixtures.ServiceCredentialWrite(mode, ...)` for each credential mode, and a
  service-account credential document builder. A service "set before this feature" (US4.6 / SC-008)
  is seeded at schema `065` through `bootstrap.NewPostgresFixtureAtVersion(ctx, 65)` and upgraded
  with `fixture.MigrateTo(66)` before booting the E2E server.
- Synthetic values only; the secrets under test are distinct strings so that the absence checks
  are exact.

**Test Execution Flow**:

1. Phase 2: write the E2E tests for all scenarios.
2. Verify the red phase with the command in [quickstart.md](./quickstart.md#3-acceptance-tests).
3. Implement by phase; tests turn green by story.
4. Only fixture adjustments during implementation, not test logic.

**Bootstrap Strategy**:

- Production bootstrap through `tests/e2e/bootstrap/` with embedded PostgreSQL and a fresh server
  per test.
- `service_credential_audit_test.go` builds the server with `DomainEvents.Enabled` and reads rows
  with `helpers.CommittedDomainEvents`, as `domain_event_ledger_test.go` does. It also captures
  the JSON log to prove that no record contains a secret.
- Discovery scenarios (US1.5, US1.7, US2.7, US2.11, US3.8, US4.4) use the protected-resource mock
  documents of `fixtures/protected_resource.go`; US2.7 asserts that the mock received no request.
- Filesystem scenarios (US1.3, US2.12, US3.15) configure two `credential_files` bindings with
  distinct client pairs, as the `oauth2_secret_file_*` suites do.
- Provider-level checks: US2.1 to US2.12 and US6.2 also read the client ID and secret that the
  mock provider receives on the next token request, as their Independent Tests state.

**Helper Utilities**:

- Custom matchers: none new. `helpers.ContainJWTMaterial` stays for service accounts.
- HTTP helpers: `OAuth2CredentialJourney` gets credential-resource calls that send `If-Match` and
  return the `ETag`; `helpers.ServiceAccountRequest` already sends `If-Match`.
- Mock services: the existing mock provider of `OAuth2CredentialJourney` (`Upstream.GetTokenRequests`)
  and the existing DCR and CIMD mocks.

**Existing suites**: the suites listed in
[R20](./research.md#r20--admin-api-500-and-the-consumers-in-the-repository) change request bodies
and response assertions to the new contract. Their scenarios and their 1:1 mapping to their own
specifications stay. Tests of a transition by full replacement (source, registration, public
client, discovery to manual) send the transition to the credential resource.

### Unit & Integration Tests

**Unit Tests** (written first, per Principle VIII):

| Location | Coverage |
|---|---|
| `internal/domain/model/thirdparty_oauth2_provider_test.go` and siblings | Phase 0: the split validation equals the present result for every mode; afterwards: configuration validation without a secret, including Google flavor |
| `internal/domain/model/service_credential_metadata_test.go` | Derivation of every member per mode; predicates; log group; CIMD client ID redaction |
| `internal/domain/thirdparty/service_test.go` | Every row of the service write-outcome tables, including the filesystem binding key, the omitted flavor, leaving Google flavor and a Google key on another token path; guard order; no `Decrypt` call on a configuration write or a read, and no `Encrypt` call on a configuration write of an operator-managed service; `CredentialChangedAt`; transition marker; audit records and their absence, also over 50 services (SC-005); secret absent from the log buffer |
| `internal/domain/thirdparty/service_account_service_test.go` | Credential-only operation; no-change detection; required version; update without credential |
| `internal/adapters/http/handlers/admin/services_handler_test.go` | Refused members and fixed messages; `428` before the body is read; `400` for invalid and stale; `401`; response without `client_secret`; echo block passed to the domain |
| `internal/adapters/http/handlers/admin/service_accounts_handler_test.go` | `credential` refused on update; credential GET and PUT status codes and headers |
| `internal/adapters/http/routing` | The four routes reach their handlers (`routingwiring`); `DELETE` on either credential resource reaches none (FR-016) |

**Integration Tests** (embedded PostgreSQL, production migrations):

| Location | Coverage |
|---|---|
| `tests/integration/migrations/service_credential_changed_at_migration_test.go` | Up, down, up; existing rows keep `NULL`; ciphertext, marker and session columns byte-identical (DB-002, DB-003) |
| `tests/integration/storage/infra/thirdparty_service_scoped_writer_test.go` | `UpdateConfiguration` leaves all credential columns byte-identical; `ReplaceCredential` leaves the other configuration columns unchanged; version conflicts; session-count conflicts (DB-004). The span cases are in `internal/adapters/storage/postgres/` |
| `tests/integration/storage/infra/thirdparty_service_scoped_writer_test.go` (discovery cases) | The retained full-row `Update` of a discovery-backed service: an unchanged issuer keeps client ID, ciphertext and `credential_changed_at` byte-identical; an accepted re-registration commits the new client ID, ciphertext and `credential_changed_at` together; a refused or failed registration keeps the row and version; a reload reports the stored time (DB-001, DB-004, FR-018, FR-036). `ReplaceCredential` of a Google key on another token path stores the new endpoint and client ID with the key |
| `tests/integration/storage/infra/thirdparty_service_write_race_test.go` | Concurrent configuration and credential writes on one row, repeated: no run restores earlier state (SC-007) |
| `tests/integration/storage/infra/service_account_test.go` | The service-account domain service on the PostgreSQL repository: a configuration write and a refused credential write leave `service_accounts.credential_encrypted` byte-identical (DB-004) |
| `tests/integration/service_account_encryption_test.go` (fake repository, no PostgreSQL) | An accepted service-account credential write encrypts under the owning service's `service_id` context (SR-001) |
| `internal/config/credential_files_runtime_test.go`, `cmd/agentic-identity-broker/credential_files_integration_test.go` | Process-level tests on embedded PostgreSQL: the `5.0.0` create body and the `credential` block |
| `tests/integration/infra/service_credential_source_api_test.go`, `credential_source_metadata_test.go` | The new contract against real encryption; requests validated against the `5.0.0` schemas |

**Test Coverage Goals**:

- Unit: every rule and every outcome row of [data-model.md](./data-model.md); every `reason` of
  the rejection record; every credential-absence assertion of
  [contracts/observability.md](./contracts/observability.md#7-required-tests).
- Integration: both new statements, the migration in both directions, and DB-004.
- E2E: 100% of the 60 acceptance scenarios (Principle XIII).
- Frontend E2E: not applicable.

## Complexity Tracking

No Constitution Check violation needs a justification.

## Findings Outside the Scope

Two findings are described in
[research.md](./research.md#findings-outside-the-scope-of-this-feature) and are not planned:

1. A discovery-backed write that repeats the read-only `endpoints` or `discovery.client_method`
   members is refused with `400` (operators omit both on discovery-backed configuration writes).
2. **Follow-up issue (recorded, not filed here)**: the existing service audit records
   (`service.thirdparty.provider_created`, `provider_updated`, `provider_deleted`) omit
   `operator_principal` (`internal/domain/thirdparty/service.go:1023`). File a separate tracking
   issue to add operator attribution to those pre-existing records outside this feature.

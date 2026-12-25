# Implementation Plan: Broker-signed assertions for `jwt_bearer` and the `client_credentials` service-account kind

**Branch**: `feat/475-signed-assertions-client-credentials` | **Date**: 2026-12-23 | **Spec**: [spec.md](spec.md)

**Input**: Feature specification from `specs/20261223-194058-signed-assertions-client-credentials/spec.md` (issue #475, step 5 of #478)

## Summary

An agent that reaches a service as itself can now receive a token the provider issued for exactly the scopes its grant covers. The broker signs an assertion with a stored key, or presents a machine client, at the provider's token endpoint.

- **Kinds and formats**: `jwt_bearer` gains the formats `private_key` and `google_service_account_json`. A second kind, `client_credentials`, has the formats `client_secret` and `private_key_jwt`. `format` discriminates; `kind` selects the accepted formats. All of it is validated in `internal/domain/model` on the write.
- **Token request**: one request type in `internal/domain/oauth2session` sends a form `POST` once, follows no redirect, bounds time and size, and classifies the answer into the existing failure details. Two Token Sources build on it: `JWTBearerSource` (stored JWT unchanged, plus the two signing formats) and `ClientCredentialsSource`.
- **Signing**: `jwt.Sign` of `lestrrat-go/jwx/v4` with RS256 or ES256, five-minute lifetime, `kid` and `jti`. Keys are parsed with Go `crypto/x509`.
- **Unchanged before the source**: every request-time check, the delegation check, the session lock and the re-check after the token (Step 3) stay as merged. The response shape does not change.
- **Renewal**: on demand. A session of a narrowing account is reused only while its token has more than 60 seconds left.
- **Status**: the status resource shows the time of the last successful token request and the time and class of a failed one, from three new columns (migration `066`).
- **Contracts**: Admin API `4.5.0`, End-User API `3.3.2` (descriptions only), no configuration key, one new ADR that supersedes parts of decisions 5, 6, 7, 9 and 11 of ADR `20261218-132438-agent-subject-token-exchange` and decisions 5 and 6 of ADR `20261125-154231-service-accounts-stored-jwt` in part.

## Technical Context

- **Language/Version**: Go (version from `go.mod`).
- **Primary Dependencies**: chi v5, sqlx and pgx v5, `golang.org/x/sync/singleflight`, `lestrrat-go/jwx/v4`, `golang.org/x/oauth2/google` (the existing spec 018 parser), Go `crypto/x509`, `crypto/rsa`, `crypto/ecdsa`, `log/slog`, OpenTelemetry. No new dependency.
- **Storage**: PostgreSQL. Migration `066_service_account_last_token_request` adds three nullable columns and one check constraint to `service_accounts`. No new table. Kinds and formats need no migration.
- **Testing**: Go `testing` with testify; `httptest` servers for the token request; repository and migration tests on embedded PostgreSQL (`tests/postgrestest`); the Ginkgo backend E2E suite (`tests/e2e/`) with a mock token endpoint.
- **Target Platform**: Linux containers: broker and migration image. The standalone ExtProc binary does not change; the ADR (decision 16) states what that means for tokens that differ per scope set.
- **Project Type**: Go monorepo service. The React SPA is unchanged.
- **Performance Goals**: At most one token request per agent, service, account version and scope set per renewal (SC-004). An exchange with a reusable session makes no outbound call. A human exchange gains no lookup.
- **Constraints**: Fail closed at every step (SR-001). Secrets decrypted only inside an exchange that passed every check and never in any signal (SR-002, SR-003). No custom cryptography (SR-004). Never more than the effective scopes (SR-005). No redirect, bounded time and size (SR-007). The delegation check touches no credential (SR-009). Atomic migration, explicit SQL columns, constant validation messages.
- **Scale/Scope**: One session per agent and service. One token request holds one of the 20 locked-session slots for at most the upstream timeout ([research.md](research.md) R12).

[research.md](research.md) records the design choices. Nothing is left as NEEDS CLARIFICATION.

## Constitution Check

*GATE: Must pass before Phase 0 research. Re-checked after Phase 1 design (below).*

**Design Preconditions (BLOCKING)**:

- [x] **Domain Model**: The spec's Domain Model and [data-model.md](data-model.md) document the kind and format matrix, the credential documents and summaries, the last-token-request facts, the reuse rule and the ports.
- [x] **Domain Concepts**: `ARCHITECTURE.md` and the root `AGENTS.md` gain five terms and revise ten (data-model.md, Glossary changes), in Phase 2a.
- [x] **Entity IDs**: No new UUID-keyed entity (ADR `013-strongly-typed-entity-ids`).
- [x] **Configuration Design**: No key is added (CFG-001, research R9). `docs/configuration.md` states that `oauth2_authorization_server.proxy.upstream_timeout` and `security.skip_thirdparty_https_validation` also apply to service-account token requests and token endpoints.
- [x] **Config Examples**: The comments of those two keys in `examples/config/` gain the same sentence. No new snippet.
- [x] **Helm Deployment Contract**: No parameter of a chart-managed workload changes.
- [x] **API Design First**: [contracts/admin-api.md](contracts/admin-api.md) and [contracts/enduser-api.md](contracts/enduser-api.md) go into the OpenAPI documents in Phase 2c, before handlers. [contracts/token-request.md](contracts/token-request.md) is the contract toward providers.
- [x] **API Documentation**: `api/admin/openapi.yaml` (`4.5.0`) and `api/enduser/openapi.yaml` (`3.3.2`).
- [x] **API Changes**: The maintainer approved A1 and A2 (§ Approval Items) on 2026-12-23.
- [x] **Database Design**: [contracts/migration-066.md](contracts/migration-066.md), go-migrate naming, atomic. Needs approval item D1.
- [x] **E2E Acceptance Tests**: Every scenario 1.1–5.9 is written in Phase 2f, before implementation.
- [x] **E2E Test Mapping**: The table in § Testing Strategy maps one `It()` to each of the 27 scenarios.
- [x] **E2E Red Phase**: Assertions target real status codes, bodies, recorded provider requests, verified assertions and status members. No `Skip`, `XIt` or `PIt`, and no red-phase comments.
- [x] **Frontend Playwright E2E**: Not applicable; no UI change (the admin UI is out of scope).
- [x] **Frontend Screenshots**: Not applicable.

**Implementation Considerations**:

- [x] **Security-First**: No new switch weakens a check. The existing development setting `security.skip_thirdparty_https_validation`, off by default, also permits an HTTP token endpoint stored with a credential (D4); certificate verification stays on. A weak or unusable key is refused on the write. Every token-request failure is a server error with no fallback. The delegation check stays credential-free. Signature verification rules are untouched (SR-010).
- [x] **Architecture Docs**: `ARCHITECTURE.md` updates the service-account section, the Token Source and session description, the agent-subject exchange flow, the storage section for `service_accounts`, the ADR table, the glossary and both API versions.
- [x] **ADRs**: New ADR `20261223-223056-broker-signed-assertions-and-client-credentials`, status Accepted, drafted in [adrs/](adrs/20261223-223056-broker-signed-assertions-and-client-credentials.md) of the feature directory and moved to the repository's `adrs/` by the Setup phase (FR-001). Needs approval item ADR1.
- [x] **Library-First Security**: Go `crypto/x509`, `crypto/rsa`, `crypto/ecdsa`, `crypto/sha256`, `crypto/subtle` and `lestrrat-go/jwx/v4`. No hand-written parser, signer or JOSE code (SR-004).
- [x] **Zalando Guidelines**: snake_case members, additive changes, minor and patch version increments, existing error envelope.
- [x] **End-User Docs**: `docs/guides/manage-agents-and-services.md`, a new `docs/guides/google-docs-service-account.md` (FR-034), `docs/concepts/token-exchange.md`, `docs/concepts/glossary.md`, `docs/reference/token-exchange.md`, `docs/reference/api.md`, `docs/api/enduser-api.md`, `docs/configuration.md` (FR-033). They describe use, not procedures or internals. The Admin API reference is rendered from the OpenAPI document.
- [x] **Migration Testing**: Up, down, re-up and the constraint cases of the migration contract.
- [x] **Hexagonal Architecture**: Validation and summaries in `model`; the token request and the sources in `oauth2session`; the workflow in `thirdparty`; storage behind one new two-method port. Handlers parse input and render. Wiring is in `internal/app/builder.go`. The outbound HTTP call stays in `oauth2session`, beside the broker's existing token-endpoint calls (research R1).
- [x] **Persistence Patterns**: `ServiceAccountLastTokenRequestRepository` in `internal/ports/storage.go`, PostgreSQL adapter with sqlx, `StorageError` wrapping, integration tests on embedded PostgreSQL.

**Gate result**: The design passes. The maintainer approved every item of § Approval Items on 2026-12-23 (Principles IV and X). The maintainer confirmed the later revisions on 2026-12-24: D2 (order of recorded outcomes), D6 (recovery of `provider_rejected`, `refreshed_token_expired`), and the wording of SR-002 and SR-003. The architecture review of 2026-12-24 added D8 to D10 and extended ADR1; the maintainer confirmed these on the same day.

### Post-design re-check

- [x] Phase 1 added no configuration key, chart value or UI change.
- [x] Every API change adds a member or an enum value. Two validation messages change their text (API-006).
- [x] The migration is atomic and adds nullable columns only; ADR `039-concurrent-session-expiry-index` is not extended.
- [x] One coding-standard amendment is needed and planned in the same PR: LOGGING.md § 6.2 for the key fingerprint ([contracts/observability.md](contracts/observability.md) § 6).
- [x] The observability contract lists the one new log event, the two new spans and states that no metric instrument is added.
- [x] The token request under the session lock follows Step 3 decision 6; its cost is recorded in the ADR (decision 7). No violation needs justification; Complexity Tracking is empty.

## Approval Items

| ID | Type | Decision | Details |
|---|---|---|---|
| A1 | API | Admin API `4.5.0`: kind `client_credentials`; credential schemas `private_key`, `google_service_account_json`, `client_secret`, `private_key_jwt` with their members and limits; four summary schemas; `narrowing: scope`; `last_token_request` with `succeeded_at`, `failed_at`, `failure_class` and its seven values; the validation messages, including the two changed ones | [contracts/admin-api.md](contracts/admin-api.md) |
| A2 | API | End-User API `3.3.2`: descriptions and one example, no member | [contracts/enduser-api.md](contracts/enduser-api.md) |
| D1 | Schema | Migration `066`: three nullable columns and one check constraint on `service_accounts` | [contracts/migration-066.md](contracts/migration-066.md) |
| D2 | Decision | The last-token-request facts are recorded best effort, outside the session transaction and conditional on the account version and on no later recorded outcome. A failed write is logged and does not change the exchange result | [research.md](research.md) R16 |
| D3 | Decision | The token request runs under the session lock, as Step 3 decision 6 orders the steps. It holds one locked-session slot and one connection for at most the upstream timeout | [research.md](research.md) R12 |
| D4 | Decision | A token endpoint stored with a credential gets the URL rule of a service's token endpoint plus host, no user information and no fragment. No address filter is applied, as for manually configured services | [research.md](research.md) R6 |
| D5 | Standard | LOGGING.md § 6.2 permits a key fingerprint in `service.service_account.*` records. `subject` and `client_email` of a summary are logged through the principal policy | [contracts/observability.md](contracts/observability.md) § 1, § 6 |
| D6 | Decision | Diagnostics reuse stage `refresh` and the existing details. New operation value `service_account_token`. For an agent subject the recovery target of `provider_client_rejected`, `provider_rejected` and `session_configuration` becomes `service_account`, with the action `fix_configuration`. A provider token that expires before release is `refreshed_token_expired`, not `account_not_ready` | [research.md](research.md) R15 |
| D7 | Decision | A client-secret rotation is detected by decrypting the stored secret and comparing in constant time, so that a repeated write changes nothing. SR-002 names this as its one exception | [research.md](research.md) R8 |
| D8 | Decision | A `client_credentials` request checks the service's token endpoint against the URL rule before sending, and carries the service's authorization parameters with exactly one `resource` for a discovery-backed service | [research.md](research.md) R6, R11 |
| D9 | Decision | A token without a stated lifetime is handed out and not stored | [research.md](research.md) R13 |
| D10 | Decision | Accepted limits: a token cached before a change of the service's endpoint is served until the renewal margin, and the gateway can claim a token of the previous Grant Revision within its cache bound | ADR decisions 16 and 17 |
| S1 | Spec | Journey 4 of the spec showed `error_description: failed to obtain the service-account token`. The merged token endpoint answers every `server_error` with `internal server error during token exchange`. The spec example is corrected to the merged text | [research.md](research.md) R15 |
| ADR1 | ADR | New ADR `20261223-223056-broker-signed-assertions-and-client-credentials` (Status: Accepted; merging the PR accepts it) | [adrs/20261223-223056-broker-signed-assertions-and-client-credentials.md](adrs/20261223-223056-broker-signed-assertions-and-client-credentials.md) |

The member names that the spec marks as proposals (API-002 to API-005, API-007, API-008) are covered by A1, A2 and D1.

**Finding outside the feature** (research R23): the write of a service of flavor `google` accepts an `http://` `token_uri` on a non-loopback host. This plan does not change that write; D8 keeps a `client_credentials` account from sending anything to such an endpoint. A second finding: the human code exchange and refresh follow redirects with credentials. Both are filed as future work: [#779](https://github.com/zalando-incubator/agentic-identity-broker/issues/779) and [#778](https://github.com/zalando-incubator/agentic-identity-broker/issues/778).

## Project Structure

### Documentation (this feature)

```text
specs/20261223-194058-signed-assertions-client-credentials/
├── spec.md
├── plan.md              # this file
├── research.md          # Phase 0
├── data-model.md        # Phase 1
├── quickstart.md        # Phase 1
├── contracts/
│   ├── admin-api.md
│   ├── enduser-api.md
│   ├── token-request.md
│   ├── migration-066.md
│   └── observability.md
├── adrs/                # ADR draft, moved to the repository's adrs/ in Setup
├── checklists/
└── tasks.md             # created by /speckit-tasks
```

### Source code and documentation affected

```text
adrs/20261223-223056-broker-signed-assertions-and-client-credentials.md   # moved from the feature directory
ARCHITECTURE.md, AGENTS.md                                 # flow, glossary, ADR index, API versions
coding-standards/LOGGING.md                                # § 6.2 amendment
.golangci.yml                                              # credential-types: new secret-bearing types
api/admin/openapi.yaml                                     # 4.5.0
api/enduser/openapi.yaml                                   # 3.3.2
migrations/066_service_account_last_token_request.{up,down}.sql

internal/domain/model/
  service_account.go                                       # kind, Narrowing from format, CeilingContains, LastTokenRequest
  service_account_credential.go                            # formats, input, validation per kind, documents, summary
  service_account_key.go (new)                             # ParseServiceAccountPrivateKey, KeyFingerprint
  google_service_account.go                                # PrivateKeyID on the parse result
internal/domain/thirdparty/service_account_service.go      # kind passed to validation, URL flag, rotation rule
internal/domain/oauth2session/
  token_request.go (new)                                   # one request, bounds, classification, scope rule
  assertion.go (new)                                       # signing, claims per format
  jwt_bearer_source.go (new)                               # dispatch by format; stored JWT unchanged
  client_credentials_source.go (new)
  service.go                                               # shared error mapping, error-body read and client choice extracted
  service_account_session.go                               # reuse rule by narrowing, status recording
  errors.go                                                # OperationServiceAccountToken
internal/domain/storage/user_session.go                    # Reusable with the reuse rule
internal/domain/tokenexchange/
  session_diagnostic.go, diagnostic.go                     # operation → stage, agent recovery target
  service.go                                               # expired provider token, service-account reference on failures
internal/ports/storage.go                                  # ServiceAccountLastTokenRequestRepository
internal/adapters/storage/postgres/
  service_account_repository.go                            # new columns on reads, clearing on Update
  service_account_last_token_request_repository.go (new)
internal/adapters/storage/factory.go                       # accessor
internal/adapters/http/handlers/admin/service_accounts_handler.go   # credential members, last_token_request
internal/app/builder.go                                    # no-redirect client, sources, flag, recorder
tests/storagefake/storagefake.go                           # fake for the new port

docs/guides/manage-agents-and-services.md, google-docs-service-account.md (new)
docs/concepts/token-exchange.md, glossary.md
docs/reference/token-exchange.md, api.md, telemetry-descriptions.yaml, telemetry.md
docs/api/enduser-api.md, docs/configuration.md, examples/config/

tests/integration/migrations/service_account_last_token_request_migration_test.go (new)
tests/integration/storage/contract/service_account_repository.go
internal/adapters/storage/postgres/*_test.go
tests/e2e/service_account_google_assertion_test.go (new)             # User Story 1
tests/e2e/service_account_private_key_assertion_test.go (new)        # User Story 2
tests/e2e/service_account_client_credentials_test.go (new)           # User Story 3
tests/e2e/service_account_credential_validation_test.go (new)        # User Story 4
tests/e2e/service_account_token_request_failures_test.go (new)       # User Story 5
tests/e2e/service_accounts_register_test.go                          # changed messages (API-006)
tests/e2e/helpers/mock_token_endpoint.go (new), service_account.go
tests/e2e/fixtures/service_account_token_request.go (new), service_account.go
```

**Structure Decision**: The existing hexagonal monorepo layout. No new `domain/X/` package and no new adapter package.

## Design and Implementation Approach

1. **Decision record first**: move the ADR into `adrs/`, add its index row, mark the partly superseded decisions, add the glossary changes (Phase 1 and 2a).
2. **Refactoring without behaviour change (Phase 0)**, each in its own commit with the existing tests unchanged:
   - `ValidateServiceAccountCredential` receives the kind and an options value; `ServiceAccountService` passes them.
   - `UserSession.Reusable` receives a reuse rule; the session service passes the rule of today's behaviour.
   - `Narrowing()` reads the summary's format.
   - The status and code mapping and the bounded error-body read of the code exchange and the refresh become two shared functions (R9).
   - The endpoint checks and client choice of `tokenHTTPClient` become one function (R11).
   - `StoredJWTSource` is called through a `JWTBearerSource` that dispatches on the one existing format.
3. **Contracts (Phase 2)**: OpenAPI `4.5.0` and `3.3.2`, the migration with its tests, the LOGGING.md amendment and telemetry descriptions, the mock token endpoint, then the E2E specs for all 27 scenarios.
4. **Scaffold (Phase 2.7)**: the new port with an adapter method that returns an unimplemented storage error, the source types, the handler members. The E2E specs compile and fail on their assertions.
5. **Foundation (Phase 2.5)**: key parsing and fingerprint, credential validation per format with documents and summaries, the token request with classification, assertion signing, the last-token-request repository, the narrowing per format.
6. **User Story 4 (validation)** is delivered with the foundation's validation: handler members, messages, rotation rule.
7. **User Story 2 (`private_key`)**: the generic signing path in `JWTBearerSource`.
8. **User Story 1 (Google)**: the Google format on top of step 7, the reuse rule with the margin.
9. **User Story 3 (`client_credentials`)**: the kind, its source, the ceiling grammar for grant writes.
10. **User Story 5 (failures, renewal, status)**: status recording, diagnostics, the remaining answer classes.
11. **Documentation**: guides, references, the Google Docs example, `just telemetry-doc`.

Order of delivery follows the dependencies: User Story 1 is the headline but builds on the generic signing path of User Story 2.

## Implementation Phase Overview

| Phase | Purpose | Applies |
|-------|---------|---------|
| **Phase 0** | Pre-implementation refactoring | **Include**: the four signature changes and two extractions of step 2 above, each a separate behaviour-preserving commit |
| **Phase 1** | Setup | Move the ADR; no dependency or tool change |
| **Phase 2** | Design preconditions | **MANDATORY**: 2a glossary, 2b configuration descriptions (no key, no Helm change), 2c OpenAPI, 2d migration and its tests, 2f E2E specs and mock token endpoint, 2g observability contract and LOGGING.md amendment. 2e skipped: no UI |
| **Phase 2.7** | Entity boilerplate | **Include**, in its own commits: the port, the adapter stub, the source types, new handler members. No new handler or route |
| **Phase 2.5** | Foundational infrastructure | Keys, validation, token request, signing, last-token-request repository, narrowing |
| **Phase 3** | User Story 4: refused credentials (P1) | |
| **Phase 4** | User Story 2: `private_key` (P1) | |
| **Phase 5** | User Story 1: Google (P1) | |
| **Phase 6** | User Story 3: `client_credentials` (P1) | |
| **Phase 7** | User Story 5: renewal, provider behaviour, failures, status (P2) | |
| **Phase 8** | Documentation | |
| **Phase N** | Constitution compliance verification | **MANDATORY** |

- [x] Phase 0 (refactoring): include — four merged functions change their signature and two rules are extracted for reuse; separating that keeps the Step 1 and Step 3 tests as proof that `signed_jwt` behaves exactly as before (FR-003, FR-016).
- [x] Phase 2.7 (entity boilerplate): include — one new port with its adapter and two new source types let the E2E specs compile before any rule exists.

## Testing Strategy

### End-to-End (E2E) Acceptance Tests

- **Framework**: Ginkgo v2 and Gomega, following `tests/e2e/AGENTS.md`.
- **Suite**: `tests/e2e/`, production `app.Builder` through the agent-subject harness of Step 3 (`newAgentSubjectBroker`) in local OAuth2 mode on a cloned, migrated PostgreSQL database. No Docker.
- **Provider**: `helpers.MockTokenEndpoint` on `http://127.0.0.1` ([research.md](research.md) R22). It records every request and verifies assertions with the public key of the test key pair.
- **Spec references**: each file names its scenarios with `// Scenario X.Y from specs/20261223-194058-signed-assertions-client-credentials/spec.md`.
- **Top-level `Describe`**: "Service-account token requests", one nested `Describe` per user story.

| Spec Scenario | E2E Test Location | Test Description |
|---|---|---|
| 1.1 | `tests/e2e/service_account_google_assertion_test.go` | `It("creates a Google-format account with its summary, narrowing by scope and no key in any response")` |
| 1.2 | `tests/e2e/service_account_google_assertion_test.go` | `It("sends one RS256 assertion without sub for exactly the read-only scope and returns the provider's token")` |
| 1.3 | `tests/e2e/service_account_google_assertion_test.go` | `It("gives each of two agents on one account its own token for its own scopes")` |
| 1.4 | `tests/e2e/service_account_google_assertion_test.go` | `It("returns the cached token and sends no second request inside the lifetime")` |
| 1.5 | `tests/e2e/service_account_google_assertion_test.go` | `It("denies a grant beyond the ceiling and sends nothing to the token endpoint")` |
| 2.1 | `tests/e2e/service_account_private_key_assertion_test.go` | `It("sends an ES256 assertion with the stated issuer, subject and audience and the scopes as parameter")` |
| 2.2 | `tests/e2e/service_account_private_key_assertion_test.go` | `It("signs RS256 with an RSA key of 2048 bits")` |
| 2.3 | `tests/e2e/service_account_private_key_assertion_test.go` | `It("replaces a stored JWT with a private key, keeps ID and kind and never returns the stored JWT again")` |
| 3.1 | `tests/e2e/service_account_client_credentials_test.go` | `It("requests a token with the client-credentials grant, the secret as configured and the effective scopes")` |
| 3.2 | `tests/e2e/service_account_client_credentials_test.go` | `It("authenticates with a private_key_jwt client assertion and sends no secret")` |
| 3.3 | `tests/e2e/service_account_client_credentials_test.go` | `It("refuses a grant beyond the ceiling of a client_credentials account and accepts one within it")` |
| 3.4 | `tests/e2e/service_account_client_credentials_test.go` | `It("shows the summary of each authentication variant and no secret or key")` |
| 4.1 | `tests/e2e/service_account_credential_validation_test.go` | `It("refuses weak, foreign-curve, encrypted and malformed keys without storing or logging them")` |
| 4.2 | `tests/e2e/service_account_credential_validation_test.go` | `It("refuses an algorithm that does not fit the key, a missing member and an unacceptable token endpoint")` |
| 4.3 | `tests/e2e/service_account_credential_validation_test.go` | `It("refuses a Google key file that fails a spec 018 check, lacks private_key_id or holds a weak key")` |
| 4.4 | `tests/e2e/service_account_credential_validation_test.go` | `It("refuses a client_credentials credential without format, without its secret or key, or with a foreign member")` |
| 4.5 | `tests/e2e/service_account_credential_validation_test.go` | `It("refuses a credential of the other kind, a changed kind and a stored JWT with use assertion")` |
| 4.6 | `tests/e2e/service_account_credential_validation_test.go` | `It("signs with the new key after a rotation and never returns the token of the earlier key")` |
| 5.1 | `tests/e2e/service_account_token_request_failures_test.go` | `It("obtains a new token when the cached one is within the renewal margin")` |
| 5.2 | `tests/e2e/service_account_token_request_failures_test.go` | `It("returns a broader token and audits the additional scopes as excess_scopes")` |
| 5.3 | `tests/e2e/service_account_token_request_failures_test.go` | `It("answers server_error for an unreachable or overloaded endpoint, caches nothing and succeeds after recovery")` |
| 5.4 | `tests/e2e/service_account_token_request_failures_test.go` | `It("reports a rejected client with the account and no credential in the audit record")` |
| 5.5 | `tests/e2e/service_account_token_request_failures_test.go` | `It("reports a rejected request with the provider's error code and without its description")` |
| 5.6 | `tests/e2e/service_account_token_request_failures_test.go` | `It("refuses a malformed, oversized, tokenless or non-Bearer success and caches nothing")` |
| 5.7 | `tests/e2e/service_account_token_request_failures_test.go` | `It("refuses a token whose stated scope lacks a requested scope")` |
| 5.8 | `tests/e2e/service_account_token_request_failures_test.go` | `It("permits the delegation check without an outbound call while the exchange fails")` |
| 5.9 | `tests/e2e/service_account_token_request_failures_test.go` | `It("shows the last failed request on a ready account and clears it after the next success")` |

**Red phase**: The specs are written in Phase 2f against the contracts. Phase 2.7 adds only compiling structure. The specs then fail on real expectations: today's `400` for the new kind and formats, no request recorded at the mock, a missing `narrowing: scope`, a missing `last_token_request`. No recorded red-run evidence is required.

**Test data**:

- **New fixture** `tests/e2e/fixtures/service_account_token_request.go`: the objects that Morgan creates in the spec's Journeys 1 to 3 (three services, four agents, four permission sets with their capabilities, grants and links), seeded through the same Admin API calls on top of the Step 3 fixture. It generates RSA 2048 and P-256 test keys per run and builds synthetic Google key files whose `token_uri` names the mock.
- **Invalid credentials (User Story 4)**: generated at run time (RSA 1024, P-384, an encrypted PEM, a certificate), never committed key material.
- **Changed helper** `helpers/service_account.go`: the strictly decoded response types gain the new summary members and `last_token_request`. `fixtures/service_account.go` keeps its `signed_jwt` bodies.
- **Renewal (5.1)**: the mock issues `expires_in: 30`, which is inside the margin. **Reuse (1.4)**: `expires_in: 3599`. No test clock enters production code.
- **Unreachable endpoint (5.3)**: the mock closes its listener and is started again on the same address for the recovery.

**Bootstrap**: no feature-specific bootstrap. The harness of Step 3 starts the broker; the mock's loopback URL passes the URL rule without the insecure flag.

**Observing the absence of a call**: scenarios 1.4, 1.5 and 5.8 assert the number of requests the mock recorded. Scenario 5.8 also asserts the permit body.

**Secret scan (SC-007)**: each spec file ends with a check that no captured log record holds a test key, secret, key file, assertion or provider token, with an extended form of the Step 3 helper `ExpectNoCredentialInLogs`.

**Helpers**: the mock token endpoint and one assertion-verification helper. The existing exchange, delegation-check and audit-capture helpers are reused.

### Unit & Integration Tests

**Unit tests** (written first; each must be able to fail):

- **`model` keys**: PKCS#8, PKCS#1 and SEC1 accepted; every refusal of [research.md](research.md) R3 with its reason; fingerprint equal across PEM forms, different across keys, of the fixed text form.
- **`model` credentials**: one table per format for every rule of [contracts/admin-api.md](contracts/admin-api.md) § 5; the kind and format matrix; a member of another format; documents round-trip through encode and decode; summaries per format; `Narrowing` per format; no message, `String`, `GoString` or `LogValue` output holds a submitted value; fuzz tests for the PEM and Google inputs, as the existing Google parser has.
- **`model` account**: `CeilingContains` for both kinds and an unknown kind; `ValidateServiceAccountKind`.
- **`thirdparty.ServiceAccountService`**: create and rotate per format; format change within the kind; kind change refused; client-secret rotation detected, repeated write changes nothing; the insecure flag reaches the URL rule; audit key sets per format.
- **`oauth2session` assertion**: each assertion verified with the public key; header and claims per format; `aud` as one string for the JWT-bearer formats and as a one-element array for the client assertion; lifetime of 300 seconds; distinct `jti` per call; no `scope` claim without scopes.
- **`oauth2session` token request**: every row of [contracts/token-request.md](contracts/token-request.md) § 3 against `httptest`; no redirect followed; one attempt; refresh token dropped; allowlisted error code and `unknown`; no description or body in the error; scopes sorted and unique; no `scope` when empty.
- **`oauth2session` sources**: `JWTBearerSource` dispatch, with the Step 3 `signed_jwt` tests unchanged; Google and generic requests; `ClientCredentialsSource` for basic, post and `private_key_jwt`; discovery-backed service uses the guarded client; missing token endpoint and one that fails the URL rule; authorization parameters and `resource`; undecodable document; wrong encryption context.
- **`oauth2session` session service**: reuse rule per narrowing, including no stated expiry and the 60 s margin; a failed source leaves the session; concurrent requests share one token request; success and failure recorded once per acquisition with the account version; a failed recording does not change the result; no recording for `signed_jwt`.
- **`storage.UserSession`**: `Reusable` for both rules.
- **`tokenexchange`**: the new operation maps to stage `refresh`; recovery target `service_account` for an agent subject and unchanged for a human; a provider token that expires before release is a server error, an expired stored JWT stays `account_not_ready`; the service-account ID on the failure's authorization reference.
- **`consent` agent grants**: a linked `client_credentials` account passes the kind check and gets the literal ceiling comparison; an unknown kind stays refused.
- **Dependency allow-list**: the service-account session types with the two HTTP clients and the service reader (research R11).
- **Handler**: credential members decoded strictly; unknown member is the body error; `last_token_request` rendered and omitted; no secret in any response.

**Integration tests**:

- Migration `066` per its contract, in `tests/integration/migrations/`.
- `ServiceAccountLastTokenRequestRepository` on embedded PostgreSQL: both statements, the version condition, an earlier outcome written late, unchanged `version` and `updated_at`, a missing account.
- `ServiceAccountRepository`: reads return the facts; `Update` clears them on a credential change and keeps them otherwise; `GetCeilings` still selects no credential column. The shared contract test gains these cases.
- `tests/integration/service_account_encryption_test.go`: each new document round-trips under the service context and fails under another.

**Coverage goals**: 100% of the 27 acceptance scenarios; every validation rule, every answer class and every reuse condition by a unit test; every new repository statement by an integration test; every changed log record by a key-set test.

**Every test can fail**: each new Go test and Ginkgo `It` has a reachable failure call (`tests/AGENTS.md`, Every Test Can Fail; `testcanfail` in `just check`). Interface conformance is a package-level `var _ Interface = Type{}` declaration.

## Complexity Tracking

| Violation | Why Needed | Simpler Alternative Rejected Because |
|---|---|---|
| None | | |

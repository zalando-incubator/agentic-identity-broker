# Implementation Plan: Invalidate Sessions After a Service Client-ID Change

**Branch**: `jb/confident-pasteur-d7zqb3` | **Date**: 2026-12-08 | **Spec**: [spec.md](spec.md)

**Input**: Feature specification from `specs/20261202-140239-client-id-session-invalidation/spec.md`
([issue #388](https://github.com/zalando-incubator/agentic-identity-broker/issues/388))

## Summary

A user session stops working when the client ID that established it is superseded. The broker
records that client ID for every service kind and adds one durable session state,
**Client-ID Invalidation**. Two paths set the state:

- **Admin API**: the domain service compares the persisted and proposed effective client IDs. When
  they differ, a new repository method commits the service update and the invalidation of every
  non-matching session of that service in one transaction.
- **Credential file**: before a token release or refresh on a filesystem-sourced service, the broker
  reads the client-ID file. On a difference, or when the session has no recorded client ID, it
  persists the invalidation under the session lock.

An invalidated session releases no token, is never refreshed, counts as unusable for consent and
impersonation, and lists as `requires_reauthentication: true`. Token exchange answers with the
existing `invalid_grant`, ADR 044 `error_uri`, and `credential_identity_changed` diagnostic. Only a
new authorization callback clears the state. API shapes, ExtProc, configuration, and the UI do not
change.

[research.md](research.md) records the source evidence and the alternatives.
[data-model.md](data-model.md) defines the field, the rules, and migration `054`. The
[contracts](contracts/) define the behavior matrix, the port changes, the telemetry values, and
the OpenAPI description draft.

## Technical Context

**Language/Version**: Go 1.27.4 (repository toolchain). There is no TypeScript change.
**Primary Dependencies**: The existing chi, sqlx/pgx v5, `golang.org/x/oauth2`, slog, and
OpenTelemetry stack. No new module.
**Storage**: One nullable `TIMESTAMPTZ` column on `user_sessions`, added by atomic migration `054`.
The existing `upstream_client_id` column holds the Established Client ID. The in-memory adapter
gets the same field, predicates, and merge rule.
**Testing**: Table-driven Go unit tests (testify). PostgreSQL integration, concurrency, and migration
tests on the production chain. Ginkgo E2E with the mock OAuth2 provider, credential-file fixtures, the
buffered JSON logger, the span recorder, and the metric reader. One Playwright scenario.
**Target Platform**: The broker. Admin server `:14000` (service update) and End-User server `:8000`
(token exchange, sessions, consent). ExtProc does not change.
**Project Type**: Backend in the existing Go monorepo, plus documentation.
**Performance Goals**: Token release from a stored service adds no I/O. Token exchange reuses the
service entity that grant resolution already loaded. Release from a filesystem service adds one
read of the small client-ID file. An Admin update that changes the client ID adds one indexed
`UPDATE` on `user_sessions` by `service_id`.
**Constraints**: Fail closed (SR-002). Check before decryption (SR-004). No secret, token, path, or
file content in any signal (SR-003). The lock order is the service row, then the session rows. An
Admin update can wait for in-flight refreshes of affected sessions. The existing refresh timeout
bounds that wait.
**Scale/Scope**: 18 acceptance scenarios (17 backend, 1 browser), 1 migration, 1 new port method,
2 OpenAPI description changes, 1 ADR.

## Constitution Check

*GATE: Must pass before Phase 0 research. Re-checked after Phase 1 design.*

| Principles | Decision and remaining gate |
|---|---|
| I, III | Invalidation is always on (SR-001). Every uncertain state fails closed: an unreadable file releases nothing (FR-006), and a missing identity on a filesystem service invalidates (FR-005). Rollback stays fail-closed through the DOWN fold-in (research §6). No cryptography change. The check precedes decryption. |
| II, V | New ADR `adrs/<UTC creation stamp>-client-id-session-invalidation.md`, accepted in this PR. It amends `adrs/041-oauth2-client-secret-file-overrides.md` (inline amendment notes there) and extends `adrs/046-observed-refresh-token-rejection.md` (research §10). Add **Established Client ID** and **Client-ID Invalidation** to the `ARCHITECTURE.md` glossary and the root `AGENTS.md` Domain Glossary. Add the ADR to both ADR indexes. Update the `ARCHITECTURE.md` user-session data-store description. |
| IV, X | [contracts/openapi-descriptions.md](contracts/openapi-descriptions.md) is the API draft: description-only changes, End-User 2.0.1 and Admin 3.1.1. Maintainer confirmation is a blocking Phase 2 precondition. After confirmation, publish both documents. |
| VI, XII | The domain owns the decision (`model.EffectiveClientIDChange`, `thirdparty` service) and the use checks (`oauth2session`). Adapters execute one transactional statement and the merge rule. No handler change. No builder change: the new method belongs to the injected provider repository. |
| VII | No configuration parameter. `third_party_oauth2.credential_files` is unchanged. `internal/ports/config.go`, `examples/config/`, Helm, and ExtProc configuration do not change. `docs/configuration.md` states that the broker compares the client-ID file with each session at use. |
| VIII, XIII | Unit tables and 18 compiling, semantically failing `It()` blocks (one per scenario) come before behavior. No pending or skipped tests and no red-phase comments. |
| IX | Atomic migration `054` with UP and DOWN. Both adapters change together. PostgreSQL integration tests run UP, DOWN, and UP on the production chain and check the DOWN fold-in. |
| XI, XIV | No UI change. The existing "Login required" state is reused, and the spec already contains the Wireloom states. US3.3 adds a Playwright scenario and a screenshot. The spec journeys agree with the contracts. |
| XV | No new event, span, metric, or attribute key. Two new values of existing attributes ([contracts/observability.md](contracts/observability.md)). Credential-absence assertions on every changed path. `just telemetry-doc` runs after the Go changes. |

**Precondition status**:

| Precondition | Status |
|---|---|
| Domain model (field, state, pure function; no new entity or typed ID) | Done: [data-model.md](data-model.md) |
| Glossary terms | Designed (data-model §3). Phase 2 adds them to `ARCHITECTURE.md` and the root `AGENTS.md`. |
| Configuration design | Not applicable: no parameter (spec, Configuration Requirements) |
| API design | **Pending maintainer confirmation** of [contracts/openapi-descriptions.md](contracts/openapi-descriptions.md), including both patch versions. Blocking. |
| Database design | Done: data-model §4, migration `054` (re-check the number at implementation) |
| E2E design (1:1 mapping) | Done: table below |
| Frontend Playwright and screenshots | Designed: US3.3 row below. No `web/` change. |
| ADR | Designed: research §10. Written and accepted in Phase 2. |

**Gate outcome**: No violation, and no complexity exception is needed. The only open blocking item is
the maintainer's API confirmation, which the Phase 2 tasks record before implementation.

**Post-design re-check (Phase 1)**: The contracts keep the response shapes, the hexagonal boundaries,
the existing recovery link, and the existing audit records. The new port method makes every
invalidating write explicit. The result is unchanged.

## Project Structure

### Documentation (this feature)

```text
specs/20261202-140239-client-id-session-invalidation/
├── spec.md
├── plan.md                              # This file
├── research.md                          # Phase 0
├── data-model.md                        # Phase 1
├── quickstart.md                        # Phase 1
├── contracts/
│   ├── session-invalidation.md          # Behavior matrix, responses, views
│   ├── ports.md                         # Port and domain-service changes
│   ├── observability.md                 # Logs, spans, metrics
│   └── openapi-descriptions.md          # API draft (descriptions, patch versions)
├── wireframes/                          # From the spec
├── checklists/requirements.md
└── tasks.md                             # Phase 2 (/speckit-tasks)
```

### Source Code (repository root)

```text
internal/domain/storage/user_session.go          # ClientIDInvalidatedAt, ClientIDInvalidated, RequiresReauthentication, CanRefresh
internal/domain/model/thirdparty_oauth2_provider.go  # EffectiveClientIDChange
internal/domain/thirdparty/service.go            # Update: basis-version check, invalidating repository call
internal/domain/oauth2session/
├── credentials.go                               # identity comparison for every kind; token_release operation
├── errors.go                                    # ErrClientIDInvalidated, DetailClientIDInvalidated (kind session)
└── service.go                                   # seal identity for every kind; GetValidAccessTokenForService; refresh, sweep, reconnect rules
internal/domain/tokenexchange/
├── service.go                                   # pass the resolved service entity
├── session_diagnostic.go                        # client_id_invalidated → credential_identity_changed
└── diagnostic.go                                # credential_identity_changed doc comment
internal/ports/
├── thirdparty_provider.go                       # UpdateAndInvalidateSessions
└── storage.go                                   # WithLockedSession and Create contract text
internal/adapters/storage/postgres/
├── thirdparty_provider.go                       # shared update implementation plus session UPDATE
└── user_session.go                              # column, predicates, projections, locked write
internal/adapters/storage/memory/
├── thirdparty_provider.go                       # UpdateAndInvalidateSessions
└── user_session.go                              # field, predicates, merge rule
migrations/054_user_session_client_id_invalidation.{up,down}.sql
api/enduser/openapi.yaml, api/admin/openapi.yaml # descriptions and patch versions after confirmation
tests/e2e/client_id_session_invalidation_test.go # new: 17 backend It() blocks
tests/e2e/frontend/client_id_invalidation_test.go  # new: US3.3
tests/e2e/bootstrap/test_server.go               # observing repository forwards the new method
tests/integration/migrations/user_session_client_id_invalidation_migration_test.go  # new
tests/integration/storage/                       # invalidation, rollback, and concurrency cases
adrs/<UTC creation stamp>-client-id-session-invalidation.md, adrs/041-oauth2-client-secret-file-overrides.md
ARCHITECTURE.md, AGENTS.md
docs/guides/manage-agents-and-services.md, docs/configuration.md
docs/reference/token-exchange.md, docs/reference/extproc-token-cache.md
docs/reference/telemetry.md                      # regenerate only; commit if changed
```

**Structure Decision**: Backend only, in the existing hexagonal layout. The session state lives on
the existing aggregate. The change decision lives in the service model and the `thirdparty` domain
service. Use-time detection lives in `oauth2session`, which already owns credential selection and
the session lock. No new package is needed.

## Implementation Phase Overview

| Phase | Purpose |
|---|---|
| Phase 1, Setup | Read `internal/AGENTS.md`, `internal/domain/AGENTS.md`, `internal/ports/AGENTS.md`, `internal/adapters/AGENTS.md`, `tests/e2e/AGENTS.md`, `tests/e2e/frontend/AGENTS.md`, `tests/integration/AGENTS.md`, `LOGGING.md`, and `OPENTELEMETRY.md`. Re-check the next migration number. |
| Phase 2, Design preconditions | Record the maintainer's API confirmation. Write and accept the ADR, amend ADR 041, and update the glossary, the architecture, and both ADR indexes. Publish the OpenAPI descriptions. Write the migration test, then migration `054`. Write the 18 E2E `It()` blocks and the unit tables before behavior. |
| Phase 2.5, Foundation | `UserSession` field and rules, both adapters' column, predicates and merge rule, `EffectiveClientIDChange`, the new error detail and its diagnostic mapping. Shared by every story. |
| US1 (P1) | Identity sealing for every kind. `UpdateAndInvalidateSessions` in both adapters. The domain service decision and the version check. Release and refresh checks on the recorded state. In-flight refresh coverage. |
| US2 (P1) | The filesystem release check with `ReadClientID`. Persisted invalidation at release and refresh. The fail-closed read failure. The `token_release` operation value. |
| US3 (P2) | Reconnect clears the state. Consent, impersonation, and sessions-page journeys. Terminate. |
| Phase N, Compliance | `just check`, `just telemetry-doc`, PostgreSQL suites, credential-absence checks, user documentation (including the ExtProc cache window of FR-016), and the full `CONTRIBUTING.md` gate. |

- [x] Phase 0 (refactoring): include one small step. Extract the shared private implementation of
  the provider `Update` in both adapters with no behavior change, so that the new method adds only
  the session statement.
- [x] Phase 2.7 (entity boilerplate): skip. There is no new entity, handler, or repository.

## Security Design

| Risk | Control | Verification |
|---|---|---|
| An old-client token is released after an Admin change | Same-transaction invalidation. Check before decryption on every release path. | US1.1, US1.3, US1.4. PostgreSQL test: a request that starts after the commit gets no token. |
| A refresh in flight restores a usable session | Lock order service → session. Re-evaluated predicate after the refresh commits. Check under the lock before the provider call. Memory merge rule. | PostgreSQL concurrency test. Memory race test with `-race`. US1.2 counts zero provider refresh requests. |
| A revert silently re-enables sessions | Invalidation is sticky. Only a new callback generation clears it. | US1.8 |
| A file rotation leaks old-client tokens | `ReadClientID` before each filesystem release | US2.1, US2.5 |
| An unreadable file falls back to a stored or cached identity | Read failure → `credential_source_unavailable`, no token, no write | US2.3 |
| A stale service entity invalidates a freshly reconnected session | Stored services are not compared at release. Every write checks the callback generation under the lock. | Unit test with a reconnect between the read and the write |
| A rejected update invalidates sessions | The invalidation is the last statement in the version-checked transaction. Memory validates before it writes. | US1.6. PostgreSQL rollback test. |
| A domain read older than the `If-Match` version drives the decision | `expectedVersion` must equal the basis version | Unit test in `thirdparty` |
| Rollback re-enables invalidated sessions | DOWN copies the state into the refresh-rejection column | Migration test |
| Secrets or identifiers leak into signals | No new attribute carries a value. Existing records only. | Absence assertions in US1.1, US2.1, and US2.3 |
| Background refresh or sweep reaches the provider | `CanRefresh` is false. Locked-callback skip. Query filters. | Unit tests. US1.2. Sweep test. |

## Testing Strategy

### End-to-End (E2E) Acceptance Tests

**Test Location**: `tests/e2e/client_id_session_invalidation_test.go`, label
`client-id-session-invalidation`. Each `It()` carries the comment
`// Scenario USx.y from specs/20261202-140239-client-id-session-invalidation/spec.md`.

**Framework**: Ginkgo/Gomega under `tests/e2e/README.md`. Production bootstrap through
`tests/e2e/bootstrap/`, with a fresh server and storage for each test.

| Spec Scenario | Suite | Canonical `It()` |
|---|---|---|
| US1.1 | Backend | `should refuse an unexpired access token after an Admin client-ID change and return the recovery error_uri` |
| US1.2 | Backend | `should send no refresh request for an expired session after an Admin client-ID change` |
| US1.3 | Backend | `should invalidate sessions of public, Google-flavor, and static-to-CIMD services on an effective client-ID change` |
| US1.4 | Backend | `should invalidate a session without a recorded client ID when the client ID changes` |
| US1.5 | Backend | `should keep sessions usable after secret rotation, metadata changes, or a repeated client ID` |
| US1.6 | Backend | `should keep sessions usable when a client-ID update fails validation or loses a version conflict` |
| US1.7 | Backend | `should invalidate only sessions not established with the new client ID` |
| US1.8 | Backend | `should keep a session invalidated after the client ID changes back` |
| US2.1 | Backend | `should detect a changed client-ID file before releasing a stored token` |
| US2.2 | Backend | `should report a file-detected invalidation as requiring reauthentication` |
| US2.3 | Backend | `should release no token and keep the session when the client-ID file is unreadable` |
| US2.4 | Backend | `should release the stored token and refresh with the new secret after a same-identity rotation` |
| US2.5 | Backend | `should invalidate a filesystem session without a recorded client ID at first use` |
| US3.1 | Backend | `should replace an invalidated session through the recovery link with the new client ID` |
| US3.2 | Backend | `should keep other services' sessions and the user grant working` |
| US3.3 | Frontend (Playwright) | `should show Login required for an invalidated session and start provider authorization on Login` |
| US3.4 | Backend | `should deny impersonation with a session-unusable consent detail and list the service as not connected` |
| US3.5 | Backend | `should terminate an invalidated session` |

**Red-phase requirements**: Every `It()` compiles and asserts concrete status codes, `error` and
`error_uri` values, diagnostic details, session-list fields, mock-provider request counts, and the
absence of the stored token. `XIt`, `PIt`, `Skip()`, and red-phase comments are forbidden.

**Test data**: Use the existing agent, grant, principal, service, and session fixtures, and the mock
OAuth2 provider. Reuse the credential-file helpers of `tests/e2e/oauth2_secret_file_rotation_test.go`
for the client-ID and secret files. Reuse the CIMD fixtures of the `cimd_*` suites for US1.3. Add a
fixture that seeds a session without an Established Client ID (US1.4, US2.5) through the production
repository, not through a test-only production API.

**Existing tests to re-check**: `oauth2_secret_file_rotation_test.go` US2-S5 expects refusal at
refresh. It must still pass, now with a persisted invalidation. State-token and callback tests for
public, CIMD, and Google services must accept the sealed `upstream_client_id`.

### Frontend Playwright E2E Tests

**Test Location**: `tests/e2e/frontend/client_id_invalidation_test.go`, page objects from
`tests/e2e/pages/`.

| UI Scenario | Playwright Test | Screenshot |
|---|---|---|
| US3.3: invalidated Acme CRM session, Login starts authorization | `tests/e2e/frontend/client_id_invalidation_test.go` | `tests/e2e/screenshots/sessions_client_id_invalidated_login_required.png` |

### Unit and Integration Tests

**Unit tests** (test-first):

- `internal/domain/storage`: `RequiresReauthentication` and `CanRefresh` truth tables with the new state.
- `internal/domain/model`: the `EffectiveClientIDChange` matrix (contract §1), including source defaults and CIMD derivation.
- `internal/domain/thirdparty`: the method choice, the basis-version check, no invalidation on a rejected update, and that `ServiceAccountService` never invalidates.
- `internal/domain/oauth2session`: identity sealing for every kind, each use step (contract §2), persisted invalidation at release and refresh, the reconnect race, background and sweep skips, `ForceRefreshSession`, and the credential-absence log assertions.
- `internal/domain/tokenexchange`: the diagnostic mapping and the `error_uri`.
- `internal/domain/consent`: an invalidated session is unusable.
- `internal/adapters/storage/memory`: the merge rule, predicates, and `UpdateAndInvalidateSessions` atomicity under `-race`.

**Integration tests** (`integration` build tag, PostgreSQL):

- Migration `054`: UP, DOWN, and UP on the production chain. DOWN copies the state. DOWN does not overwrite an existing rejection.
- `UpdateAndInvalidateSessions`: the matching, `NULL`, and other-service cases, version-conflict rollback, and issuer-guard rollback.
- Concurrency: a session lock held by a refresh, then the update, then the expected final state. A refresh after the commit sends no provider request.
- Projections: `ListSummariesByPrincipal`, `ListActiveServiceIDsByPrincipal`, `ListActiveByPrincipal`, `ListExpiringSessions`, and `CountSessionsByExpiry` with invalidated rows.

**Coverage goals**: 100% of the acceptance scenarios (Principle XIII). Every row of contract §1 and §2
has a unit or integration case.

## Complexity Tracking

No constitution violation needs justification.

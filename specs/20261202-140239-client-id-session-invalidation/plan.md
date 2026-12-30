# Implementation Plan: Invalidate Sessions After a Service Client-ID Change

**Date**: 2026-12-08 | **Spec**: [spec.md](spec.md)

**Input**: Feature specification from `specs/20261202-140239-client-id-session-invalidation/spec.md`
([issue #388](https://github.com/zalando-incubator/agentic-identity-broker/issues/388))

## Summary

A user session stops working when the client ID that established it is superseded. The broker
records that client ID for every service kind and derives **Client-ID Invalidation** from durable,
append-only state. No Admin write touches session rows.

- **Admin API**: the domain service compares the persisted and proposed effective client IDs. When
  they differ, a new repository method commits the service update, an increment of the service's
  **Client Identity Epoch**, and one change-history row in one transaction. Each session records the
  epoch under which it was established. Every session read derives whether a later change departed
  from its client ID (data-model §3). The Admin write costs the same whatever the number of sessions,
  and it never waits for a session lock (research §13).
- **Credential file**: before a token release or refresh on a filesystem-sourced service, the broker
  reads the client-ID file. On a difference, or when the session has no recorded client ID, it
  persists the invalidation on that one session under the session lock.

An invalidated session releases no token, is never refreshed, counts as unusable for consent and
impersonation, and lists as `requires_reauthentication: true`. Token exchange answers with the
existing `invalid_grant`, service-page recovery `error_uri` and `scope` (`044-service-specific-session-recovery-url` and
`20261106-141214-service-session-recovery-return`), and `credential_identity_changed` diagnostic.
Only a new authorization callback makes the session usable again. API shapes, ExtProc,
configuration, and the UI do not change.

[research.md](research.md) records the source evidence and the alternatives, including the rejected
transactional bulk update. [data-model.md](data-model.md) defines the fields, the derived rule, and
migrations `062` and `063`. The [contracts](contracts/) define the behavior matrix, the port changes, the
telemetry values, and the OpenAPI version and description draft.

## Technical Context

**Language/Version**: Go 1.27.4 (repository toolchain). There is no TypeScript change.
**Primary Dependencies**: The existing chi, sqlx/pgx v5, `golang.org/x/oauth2`, slog, and
OpenTelemetry stack. No new module.
**Storage**: Two atomic migrations (`062` schema after a bounded `NOWAIT` lock retry under a `15s` `statement_timeout`, and
`063` marking `UPDATE` for pre-existing mismatched and transitioned legacy stored-service sessions): `client_identity_epoch`
on `thirdparty_oauth2_services`, the new append-only table `service_client_identity_changes`, and
`client_identity_epoch` and `client_id_invalidated_at` on `user_sessions`. The existing
`upstream_client_id` column holds the Established Client ID. PostgreSQL is the only storage adapter
(ADR `20261204-150000-postgres-only-storage`).
**Testing**: Table-driven Go unit tests (testify). A Go–SQL parity test for the derived rule.
PostgreSQL integration, concurrency, and migration tests on the production chain. Ginkgo E2E with the
mock OAuth2 provider, credential-file fixtures, the buffered JSON logger, the span recorder, and the
metric reader. One Playwright scenario.
**Target Platform**: The broker. Admin server `:14000` (service update) and End-User server `:8000`
(token exchange, sessions, consent). ExtProc does not change.
**Project Type**: Backend in the existing Go monorepo, plus documentation.
**Performance Goals**: An Admin client-ID change writes one service row and one history row,
independent of the session count, and takes no session lock. Each session read adds a primary-key
lookup on the service and a primary-key range probe on the small history table, in the same
statement. Token exchange reuses the service entity that grant resolution already loaded. Release
from a filesystem service adds one read of the small client-ID file.
**Constraints**: Fail closed (SR-002). Check before decryption (SR-004). No secret, token, path, or
file content in any signal (SR-003). No locked session read or refresh locks a service or history
row (`FOR UPDATE OF user_sessions`); session inserts keep `FOR SHARE OF service`. The Go rule and
the SQL projection must agree.
**Scale/Scope**: 18 acceptance scenarios (17 backend, 1 browser), 2 migrations (`062` schema + `063`
marking), 1 new port method, 1 new table, 2 OpenAPI updates (End-User `3.0.0`, Admin `4.2.1`), 1 ADR.

## Constitution Check

*GATE: Must pass before Phase 0 research. Re-checked after Phase 1 design.*

| Principles | Decision and remaining gate |
|---|---|
| I, III | Invalidation is always on (SR-001). Every uncertain state fails closed: an unreadable file releases nothing (FR-006) and a missing identity on a filesystem service invalidates (FR-005). Rollback stays fail-closed because the quiesced `062` DOWN deletes invalidated sessions; an image-only rollback is not supported (research §6). No cryptography change (standard `crypto/sha256` digest in JWE state). The check precedes decryption. |
| II, V | New ADR `adrs/<UTC creation stamp>-client-id-session-invalidation.md`, accepted in this PR. It supersedes the affected parts of `adrs/041-oauth2-client-secret-file-overrides.md` and `adrs/046-observed-refresh-token-rejection.md` (`RequiresReauthentication` and `CanRefresh` definitions; `062` DOWN deletes invalidated sessions and keeps the observed-only meaning of `refresh_token_expires_at`; without amending `041-oauth2-client-secret-file-overrides` or `046-observed-refresh-token-rejection` in place, research §11). It records the rejected bulk-update design, the `062`/`063` lock-isolation split, the rolling-upgrade constraint and reconnect-through-an-old-pod consequence, the quiesced rollback order, the per-replica file cutover, and the End-User API 3.0.0 breaking-change rationale and Admin API 4.2.1 patch rationale. Add **Established Client ID**, **Client Identity Epoch**, and **Client-ID Invalidation** to the `ARCHITECTURE.md` glossary and the root `AGENTS.md` Domain Glossary, and reconcile the existing `Client-identity association` entry. Add the ADR to both ADR indexes. Update `ARCHITECTURE.md` §3 (reauthentication paragraph and credential boundaries), §4 (data stores), and §5 (End-User API 3.0.0 breaking-change entry). |
| IV, X | [contracts/openapi-descriptions.md](contracts/openapi-descriptions.md) is the API draft: End-User `2.5.0 → 3.0.0` (breaking major bump on existing routes, matching the End-User 2.0.0 precedent in `ARCHITECTURE.md` §5, "End-User API 2.0.0", because unexpired unrejected sessions after an Admin client-ID change now return `400 invalid_grant` instead of releasing their token, and forced refresh on a filesystem client-ID mismatch changes from `500 internal_error` to `409 refresh_unavailable`) and Admin `4.2.0 → 4.2.1` (description-only patch). Maintainer confirmation is recorded below and verified before publishing both documents, and `docs/api/enduser-api.md` adds a 3.0.0 note. |
| VI, XII | The domain owns the change decision (`model.EffectiveClientIDChange`, `thirdparty` service), the derived rule (`storage.ClientIdentitySuperseded`), and the use checks (`oauth2session`, including `usabilityFromError`). The PostgreSQL adapter records the change and projects the rule into SQL, as `usableSessionPredicate` already projects `RequiresReauthentication`. No handler change (`ForceRefreshSession` joins `ErrClientIDInvalidated` with `ErrRefreshNotAvailable` to reuse the existing `409 refresh_unavailable` mapping). No builder change. |
| VII | No configuration parameter. `third_party_oauth2.credential_files` is unchanged. `internal/ports/config.go`, `examples/config/`, Helm values/templates, and ExtProc configuration do not change (`charts/agentic-identity-broker/README.md` adds the rolling-upgrade note). `docs/configuration.md` states that the broker compares the client-ID file with each session at use. |
| VIII, XIII | Unit tables, the parity table, and 18 compiling, semantically failing `It()` blocks (one per scenario) come before behavior. No pending or skipped tests and no red-phase comments. |
| IX | Atomic migrations `062` (schema after a bounded `NOWAIT` lock retry) and `063` (marking `UPDATE`) with UP and DOWN. PostgreSQL adapter changes with focused port fakes for domain unit tests. PostgreSQL integration tests run UP, DOWN, and UP on the production chain and check `063` UP deployment invalidation and the `062` DOWN deletion. |
| XI, XIV | No UI change. The existing "Login required" state is reused, and the spec already contains the Wireloom states. US3.3 adds a Playwright scenario and a screenshot. The spec journeys agree with the contracts. |
| XV | No new event, span, metric, or attribute key. Two new values of existing attributes ([contracts/observability.md](contracts/observability.md)). Credential-absence assertions on every changed path. `just telemetry-doc` runs after the Go changes. |

**Precondition status**:

| Precondition | Status |
|---|---|
| Domain model (fields, value object, derived rule; no new aggregate or typed ID) | Done: [data-model.md](data-model.md) |
| Glossary terms | Designed (data-model §4). Phase 2 adds them to `ARCHITECTURE.md` and the root `AGENTS.md`. |
| Configuration design | Not applicable: no parameter (spec, Configuration Requirements) |
| API design | Confirmed (T013): the PR maintainer and author of zalando-incubator/agentic-identity-broker#618 confirmed the End-User major bump (`2.5.0 → 3.0.0`), the Admin patch (`4.2.0 → 4.2.1`), and the wording of [contracts/openapi-descriptions.md](contracts/openapi-descriptions.md) on 2026-12-12, in the implementation session that answers the T013 question of the PR description. |
| Database design | Done: data-model §5, migrations `062` and `063` (re-check the numbers at implementation) |
| Persistence design choice | Done: epoch plus change history, not a transactional bulk session update and not epoch only (research §4, §13) |
| E2E design (1:1 mapping) | Done: table below |
| Frontend Playwright and screenshots | Designed: US3.3 row below. No `web/` change. |
| ADR | Designed: research §11. Written and accepted in Phase 2. |

**Gate outcome**: No violation, and no complexity exception is needed. The maintainer's API
confirmation, the only blocking item, is recorded above (T013).

**Post-design re-check (Phase 1)**: The contracts keep the response shapes, the hexagonal boundaries,
the existing recovery link, and the existing audit records. The new port method makes every recorded
client-ID change explicit. FR-003 holds: a stored-to-filesystem commit records nothing, and migration `063`
marks legacy sessions without a recorded client ID on previously transitioned stored services.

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
│   └── openapi-descriptions.md          # API draft (End-User 3.0.0, Admin 4.2.1)
├── wireframes/                          # From the spec
├── checklists/requirements.md
└── tasks.md                             # Phase 2 (/speckit-tasks)
```

### Source Code (repository root)

```text
internal/domain/model/thirdparty_oauth2_provider.go  # ClientIdentityEpoch, ClientIdentityChange, EffectiveClientIDChange
internal/domain/storage/user_session.go          # ClientIdentityEpoch, ClientIDInvalidatedAt, computed fields, ClientIdentitySuperseded, RequiresReauthentication, CanRefresh
internal/domain/thirdparty/service.go            # Update: basis-version check, recording repository call; GetWithoutSecret: non-secret read
internal/domain/oauth2session/
├── background_refresh.go                        # skip invalidated sessions; failure_detail="client_id_invalidated"
├── credentials.go                               # identity/digest comparison for every kind; token_release operation
├── errors.go                                    # ErrClientIDInvalidated, DetailClientIDInvalidated (kind session)
├── service.go                                   # digest sealing and epoch at callback; GetValidAccessTokenForService; session-first GetValidAccessToken; usabilityFromError; flight-recipient invalidation check; refresh, ForceRefreshSession, reconnect rules
├── state_token.go                               # full UpstreamClientID for the kinds sealed today; UpstreamClientIDHash SHA-256 digest only for the others
└── sweep.go                                     # skip invalidated sessions without counting a failure
internal/domain/tokenexchange/
├── service.go                                   # pass the resolved service entity
├── session_diagnostic.go                        # client_id_invalidated → credential_identity_changed
└── diagnostic.go                                # credential_identity_changed doc comment
internal/ports/
├── thirdparty_provider.go                       # UpdateWithClientIdentityChange
└── storage.go                                   # session read, WithLockedSession, and Create contract text
internal/adapters/storage/postgres/
├── thirdparty_provider.go                       # epoch column; shared update implementation plus epoch increment and history insert
├── thirdparty_provider_record.go                # client_identity_epoch scan field
└── user_session.go                              # columns, computed ClientIdentitySuperseded, superseded expression, predicates, FOR UPDATE OF, locked write
migrations/062_client_identity_epoch.{up,down}.sql
migrations/063_mark_mismatched_stored_sessions.{up,down}.sql
api/enduser/openapi.yaml, api/admin/openapi.yaml # End-User 3.0.0 and Admin 4.2.1 after confirmation
tests/e2e/client_id_session_invalidation_test.go # new: 17 backend scenario It() blocks and 1 edge-case sweep It()
tests/e2e/frontend/client_id_invalidation_test.go  # new: US3.3
tests/e2e/bootstrap/test_server.go               # observing repository forwards the new method
tests/integration/migrations/client_identity_epoch_migration_test.go  # new
tests/integration/storage/                       # recording, derived rule, parity, rollback, and concurrency cases
adrs/<UTC creation stamp>-client-id-session-invalidation.md, charts/agentic-identity-broker/README.md
ARCHITECTURE.md, AGENTS.md
docs/api/enduser-api.md, docs/operations/session-sweep.md
docs/guides/manage-agents-and-services.md, docs/configuration.md
docs/reference/token-exchange.md, docs/reference/extproc-token-cache.md
docs/reference/telemetry.md                      # regenerate only; commit if changed
```

**Structure Decision**: Backend only, in the existing hexagonal layout. The epoch and history belong
to the service. The Established Client ID, its epoch, and the persisted invalidation belong to the
session. The derived rule lives in the domain `storage` package next to `RequiresReauthentication`.
Use-time detection lives in `oauth2session`, which already owns credential selection and the session
lock. No new package is needed.

## Implementation Phase Overview

| Phase | Purpose |
|---|---|
| Phase 1, Setup | Read `internal/AGENTS.md`, `internal/domain/AGENTS.md`, `internal/ports/AGENTS.md`, `internal/adapters/AGENTS.md`, `tests/e2e/AGENTS.md`, `tests/e2e/frontend/AGENTS.md`, `tests/integration/AGENTS.md`, `LOGGING.md`, and `OPENTELEMETRY.md`. Re-check the next migration number. |
| Phase 2, Design preconditions | Record maintainer API confirmation in this PR. Write and accept the ADR (superseding the named parts of `041-oauth2-client-secret-file-overrides` and `046-observed-refresh-token-rejection` without editing either ADR in place), and update the glossary, `ARCHITECTURE.md` §3/§4/§5/§10/§12, and both ADR indexes. Publish the OpenAPI updates (End-User 3.0.0, Admin 4.2.1). Write the migration test, then migrations `062` and `063`. Write the 18 E2E `It()` blocks, the unit tables, and the parity table before behavior. |
| Phase 2.5, Foundation | Service epoch and history in the PostgreSQL adapter. Session fields, computed `ClientIdentitySuperseded`, the derived rule, the SQL projection, and the usability predicates in PostgreSQL. `EffectiveClientIDChange`. The new error detail, its `usabilityFromError` mapping, and its diagnostic mapping. Shared by every story. |
| US1 (P1) | Identity sealing for every kind (the full ID alone for the kinds sealed today, a fixed-size SHA-256 digest for the others), and the client ID of the successful exchange and the epoch at callback. `UpdateWithClientIdentityChange` in PostgreSQL. The domain service decision and the version check. Release and refresh checks on the derived state, `ForceRefreshSession` (`409 refresh_unavailable`), and the flight-recipient `ClientIDInvalidated()` check. |
| US2 (P1) | The filesystem release check with `ReadClientID` and pre-`CanRefresh` / pre-`ReadPair` check in `refreshLockedSession`. Persisted invalidation at release and filesystem refresh (guarded against stale provider reads). The fail-closed read failure. The `token_release` operation value. |
| US3 (P2) | Reconnect clears the state and records the current epoch. Consent, impersonation, and sessions-page journeys. Terminate. |
| Phase N, Compliance | `just check`, `just telemetry-doc`, PostgreSQL suites, credential-absence checks, user documentation (including `docs/api/enduser-api.md`, `docs/operations/session-sweep.md`, the ExtProc `expiresAt` window of FR-016, the rolling-upgrade operator rule in the chart README, and the deployment consequence), and the full `CONTRIBUTING.md` gate. |

- [x] Phase 0 (refactoring): include one small step. Extract the shared private implementation of
  the provider `Update` in the PostgreSQL adapter with no behavior change, so that the new method adds only
  the epoch increment and the history insert.
- [x] Phase 2.7 (entity boilerplate): skip. There is no new aggregate, handler, or repository. The
  history table has no repository of its own: the provider repository writes it, and the session
  queries read it.

## Security Design

| Risk | Control | Verification |
|---|---|---|
| An old-client token is released after an Admin change | Epoch and history commit with the update. Every session read derives the invalidation. Check before decryption on every release path. | US1.1, US1.3, US1.4. PostgreSQL test: a request that starts after the commit gets no token. |
| A refresh in progress hands its token to a request that started after the change, after a same-epoch file invalidation, or after a reconnect | Requests starting after the Admin commit reject at step 2 on their first session read without joining any flight. The flight key is principal and service, so a recipient consumes a shared result only when its session ID and callback generation match the session that the recipient read; otherwise it discards the result without decrypting and re-evaluates the current session. Recipients also check `ClientIDInvalidated()` before decryption. Both release entry points apply this. | Unit tests with a controlled same-epoch persisted-invalidation flight and with an A flight held after commit and consumed by a B request after a reconnect, on both release entry points (T058). PostgreSQL post-commit first-read rejection test (T058a). |
| A refresh starts after the change, or waits for the session lock while the change commits | The locked read takes the row lock, then computes the superseded value in a second `READ COMMITTED` statement, and the callback stops before the provider call | US1.2 counts zero provider refresh requests. PostgreSQL test (T034): a locked read queued behind another lock holder while the change commits sees the session as superseded |
| The rotation fails or stalls under refresh load | The Admin path takes no session lock. Locked session reads and refreshes never lock the service or history rows (`FOR UPDATE OF user_sessions`); session inserts keep `FOR SHARE OF service`. | PostgreSQL test: an update succeeds while a refresh holds a session lock. The update latency does not depend on the session count. |
| A revert silently re-enables sessions | Append-only history. Rule (b). Deployment-time mismatched sessions are marked in migration `063` UP. | US1.8. Parity table. Migration test. |
| Sessions already on the new client are invalidated | Rule (b) compares each later change with the Established Client ID | US1.7. Parity table. |
| The Go rule and the SQL projection diverge | One shared case table runs against both | Parity test in `tests/integration/storage/` |
| A file rotation leaks old-client tokens | `ReadClientID` before each filesystem release | US2.1, US2.5 |
| Replicas read different client-ID files during a publication | Detection is per replica and documented (FR-005, SC-002). The persisted write is bound to the callback generation and the locked service state. Operators publish the pair with a rolling restart and keep the session sweep off until every replica shows the new pair. | Two-reader PostgreSQL test with divergent file values (T071a). Chart note (T086a). |
| An unreadable file falls back to a stored or cached identity | Read failure → `credential_source_unavailable`, no token, no write | US2.3 |
| A stale service entity invalidates a freshly reconnected session | On both release and refresh, the persisted write runs under the session lock only when the post-lock read shows the compared callback generation and the compared locked service state (version, credential source, canonical ID), or the comparison used a provider read taken after the session lock. A newer callback generation leaves the new session untouched; release re-evaluates the new session once and returns the transient `session_changed` detail after a second reconnect, and refresh returns `session_changed` through the flight-result binding. A changed locked service state writes nothing and re-evaluates once from a fresh session and service read; a second stale service state returns the transient `credential_source_unavailable` failure without writing. Stored services are judged by the read's derivation, not by the request's entity. | Unit tests with a reconnect between read and lock, and with an Admin switch from filesystem A to stored B plus a reconnect on B before the first session read, on both release and refresh (T070, T071) |
| Old pods during a rolling upgrade omit epoch/history updates | Documented rollout constraint: operators must not change service client IDs until every pod runs the new release. | ADR, PR description, and `charts/agentic-identity-broker/README.md` |
| A reconnect served by an old pod during the rollout does not clear a recorded invalidation | Fails closed: the old upsert does not know `client_id_invalidated_at`, so the session stays invalidated and the user reconnects once more through a new pod. Documented, with the advice to finish the rollout promptly (research §6). | ADR, PR description, and `charts/agentic-identity-broker/README.md` |
| A rejected update records a change | The epoch increment and the history insert run in the version-checked transaction | US1.6. PostgreSQL rollback test. |
| A domain read older than the `If-Match` version drives the decision | `expectedVersion` must equal the basis version | Unit test in `thirdparty` |
| Rollback re-enables invalidated sessions | The previous release ignores the history and the marker, and the chart runs migrations only on install and upgrade, so an image-only rollback would release their tokens. The supported rollback is quiesced: scale every broker replica to zero, run `063` DOWN and `062` DOWN (which deletes every persisted or derived invalidation), then start the previous image. | Migration test: after DOWN, every persisted and derived invalidation is deleted, a current session gets no refresh rejection, and an observed rejection stays unchanged (T016). ADR, PR description, and chart note (T086a, T100). |
| Secrets or identifiers leak into signals | No new attribute carries a value. Existing records only. | Absence assertions in US1.1, US2.1, and US2.3 |
| Background refresh or sweep reaches the provider | `CanRefresh` is false. Locked-callback skip. Query filters. | Unit tests. US1.2. Sweep test. |

## Testing Strategy

### End-to-End (E2E) Acceptance Tests

**Test Location**: `tests/e2e/client_id_session_invalidation_test.go`, label
`client-id-session-invalidation`; each story's `Context` also carries a story label (`US1`, `US2`, or `US3`), so each story checkpoint runs alone. Each `It()` carries the comment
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
fixture that seeds a session without an Established Client ID (US1.4, US2.5) and the reachable US1.7
setup (two sessions on A and one session on B established under a `filesystem` credential source
before an Admin `filesystem` → `stored` update to B) through the production repository, not through
a test-only production API.

**Existing tests to re-check**: `oauth2_secret_file_rotation_test.go` US2-S5 asserts `500
internal_error` and an unchanged session row today; T075 updates those assertions to `409
refresh_unavailable` and persisted invalidation (End-User API 3.0.0). Expectations that the feature
predictably changes are updated in the red phase, before the implementation that changes them
(Principle VIII): state-token and callback tests for public, CIMD, and Google services expect the
sealed `upstream_client_id_hash` digest (T068, before T064), and tests that seed a session whose
`upstream_client_id` differs from the stored client ID expect an unusable session (T036a, before
T044 and T048). The run tasks change an expectation only for a failure that these updates did not
predict.

### Frontend Playwright E2E Tests

**Test Location**: `tests/e2e/frontend/client_id_invalidation_test.go`, page objects from
`tests/e2e/pages/`.

| UI Scenario | Playwright Test | Screenshot |
|---|---|---|
| US3.3: invalidated Acme CRM session, Login starts authorization | `tests/e2e/frontend/client_id_invalidation_test.go` | `tests/e2e/frontend/coverage/screenshots/sessions_client_id_invalidated_login_required.png` (captured under `E2E_CAPTURE_SCREENSHOTS=true`; published to `tests/e2e/screenshots/` by CI) |

### Unit and Integration Tests

**Unit tests** (test-first):

- `internal/domain/storage`: the `ClientIdentitySuperseded` case table (shared with the parity test), and the `RequiresReauthentication` and `CanRefresh` truth tables with the new states.
- `internal/domain/model`: the `EffectiveClientIDChange` matrix (contract §1), including source defaults and CIMD derivation.
- `internal/domain/thirdparty`: the method choice, the basis-version check (including PUT without `If-Match`), and no recording on a rejected update.
- `internal/domain/oauth2session`: identity sealing for every supported kind/source pair (the full `UpstreamClientID` alone for the kinds sealed today, with a near-limit existing flow; a fixed-size SHA-256 digest for the others, with a long ~4 KB public client ID staying below `maxProviderStateBytes`), rolling-upgrade callbacks with legacy `UpstreamClientID` or neither claim, the client ID of the successful exchange (including a real file binding on first connect and reconnect) and the epoch at callback, the locked-service guard on persisted writes, the sweep's unrefreshable-candidate branch, each use step (contract §2) with invalidation before refresh-rejection, session-first read order and non-secret service read (`GetWithoutSecret`) in `GetValidAccessToken` so missing sessions stay `session_missing` on service lookup failure and undecryptable stored secrets preserve missing/invalidated/valid-token classifications, `usabilityFromError` mapping `DetailClientIDInvalidated` to `UsabilityUnusableDefinitive` and `ServiceSessionSnapshot` mapping filesystem `ReadClientID` failures to `UsabilityUnverifiableTransient`, the flight-recipient `ClientIDInvalidated()` check (same-epoch persisted invalidation), pre-`CanRefresh` / pre-`ReadPair` `ReadClientID` checks in `refreshLockedSession` for filesystem services, filesystem-only persisted invalidation at release and refresh (keeping stored legacy refresh refusals non-persistent; locked callback returns `(true, nil)` and `refreshLockedSession` returns `DetailClientIDInvalidated` after commit), the reconnect race on both release and refresh, background and sweep skips plus sweep first-detection filesystem invalidation (`failed` + `failure_detail="client_id_invalidated"` + next-sweep exclusion), `ForceRefreshSession` (`ErrRefreshNotAvailable` → `409`, including with a stored refresh token, first-detection file change, and zero provider requests), and the credential-absence log assertions.
- `tests/integration/oauth2_sessions_api_test.go` (next to the existing `refresh_unavailable` handler case): `POST /api/third-party/{serviceId}/session/refresh` returns `409 refresh_unavailable` for an invalidated session.

- `internal/domain/tokenexchange`: the diagnostic mapping, `error_uri`, and `scope`.
- `internal/domain/consent` and `internal/domain/impersonation`: an invalidated session is definitively unusable, including for a selected Virtual Service Scope.

**Integration tests** (`integration` build tag, embedded PostgreSQL 17 without Docker through
`tests/postgrestest`, run with `just test-integration-postgres` under
`adrs/20261210-160625-embedded-postgres-test-servers.md`; a start failure fails the run):

- Migrations `062` and `063`: UP, DOWN, and UP on the production chain. `063` UP marks pre-existing mismatched stored-service sessions and sessions without a recorded client ID on previously transitioned stored services; `063` DOWN leaves them intact; `062` DOWN deletes sessions with persisted and derived invalidations, writes no `refresh_token_expires_at`, and keeps an observed rejection on a remaining session unchanged.
- Parity: the shared `ClientIdentitySuperseded` case table against the SQL expression.
- `UpdateWithClientIdentityChange`: epoch and history on success; nothing on version conflict, issuer-guard conflict, or validation failure; `Update` never changes the epoch.
- Locking & post-commit rejection: the update commits while another transaction holds a session row `FOR UPDATE`; a locked session read does not lock the service row; a request starting after `UpdateWithClientIdentityChange` commits is rejected at its first session read with `client_id_invalidated` and no token released (T058a).

- Two readers: two broker services share PostgreSQL and read divergent client-ID files; the outcomes match the per-replica guarantee (T071a).
- Projections: `FindByPrincipalAndService`, `ListSummariesByPrincipal`, `ListActiveServiceIDsByPrincipal`, `ListActiveByPrincipal`, `ListExpiringSessions`, and `CountSessionsByExpiry` with superseded and persisted-invalidated rows.

**Coverage goals**: 100% of the acceptance scenarios (Principle XIII). Every row of contract §1 and §2
and every worked case of data-model §3 has a unit or integration case.

## Complexity Tracking

No constitution violation needs justification.

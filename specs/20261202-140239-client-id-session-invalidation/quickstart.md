# Quickstart: Validate Client-ID Session Invalidation

**Feature**: [spec.md](spec.md) | **Contracts**: [contracts/session-invalidation.md](contracts/session-invalidation.md)

Run every command from the repository root. Each step names the scenarios it proves and the
expected result. Behavior details are in the contracts. This guide does not repeat them.

## Prerequisites

- Go toolchain from `go.mod`, `just`, and `ginkgo` (`just install-tools`).
- Embedded PostgreSQL 17 for steps 3, 4, 5, and 6, without Docker
  (`adrs/20261210-160625-embedded-postgres-test-servers.md`). Run `just postgres-prefetch` once with
  network access; the `just` recipes below also run it. When you run as `root`, set
  `TEST_POSTGRES_RUN_AS` to a non-root account (`tests/integration/storage/README.md`). A PostgreSQL
  start failure fails the step; it is never a skip.
- The pre-installed Playwright Chromium for step 5.

## 1. Static checks

```bash
just check
```

Expected: no format, vet, lint, or `telemetrylint` finding.

## 2. Domain and adapter unit tests

```bash
go test -count=1 ./internal/domain/storage/... ./internal/domain/model/... ./internal/domain/thirdparty/... ./internal/domain/oauth2session/... ./internal/domain/tokenexchange/... ./internal/domain/consent/...
```

Expected: pass. The tables cover `EffectiveClientIDChange` (contract §1), the use steps
(contract §2), the extended `RequiresReauthentication` and `CanRefresh`, and
the `client_id_invalidated` → `credential_identity_changed` mapping.

## 3. Backend E2E acceptance (US1.1–US1.8, US2.1–US2.5, US3.1, US3.2, US3.4, US3.5)

```bash
just web-build
```

```bash
just postgres-prefetch
```

```bash
ginkgo -v --label-filter="client-id-session-invalidation && !docker" ./tests/e2e/
```

Expected: 18 specs pass: the 17 backend story scenarios (8 US1, 5 US2, 4 US3) and one session-sweep
spec with the label `edge-cases`. US1.1 and US2.1 assert `400 invalid_grant` with the service-specific
`error_uri`, `credential_identity_changed`, and the absence of the stored token, secrets, and file
paths in the response, logs, spans, and metrics. US1.2 asserts zero refresh requests at the mock
provider. US2.3 asserts `500 server_error` without `error_uri` and an unchanged session.

## 4. PostgreSQL storage, concurrency, and migration

```bash
just test-integration-postgres
```

Expected: pass. Migrations `062` (schema after a bounded `NOWAIT` lock retry) and `063` (pre-existing
mismatched and transitioned legacy session marking) apply UP, DOWN, and UP on the production chain. `062` DOWN deletes each
session with a persisted or derived invalidation and writes no `refresh_token_expires_at`. The storage tests show that:

- `UpdateWithClientIdentityChange` writes one epoch increment and one history row, and a version
  conflict writes neither.
- The Go rule and the SQL projection agree on the shared case table, including the A→B→A revert
  and the session that was already on B.
- The update commits while another transaction holds a session row lock, and a locked session read
  does not lock the service row.
- A session read after the commit reports the session as unusable on its first read without waiting
  for a concurrent locked transaction.

## 5. Sessions page (US3.3)

```bash
just test-e2e-frontend
```

To capture the screenshot locally (see `tests/e2e/frontend/AGENTS.md`), run with
`E2E_CAPTURE_SCREENSHOTS=true` and one worker.

Expected: the client-ID invalidation spec passes. It shows the "Login required" badge and the Login
action, and Login starts provider authorization for the service. With screenshot capture enabled, it
writes `tests/e2e/frontend/coverage/screenshots/sessions_client_id_invalidated_login_required.png`
(published to `tests/e2e/screenshots/` by `.github/workflows/screenshots.yml`).

## 6. Full gate before the pull request

```bash
just telemetry-doc
```

```bash
just verify
```

Expected: `docs/reference/telemetry.md` lists `client_id_invalidated` and the `token_release`
operation. Commit the file if it changed. `just verify` passes.

## Manual check (optional)

Follow Journey 1 in [spec.md](spec.md) against a development broker with the mock OAuth2 provider
from `mocks/`. After the Admin `PUT` changes the client ID, the token exchange returns the response
in contract §3. `GET /api/third-party/sessions` reports `requires_reauthentication: true`. The
Login action restores the session, and the next exchange succeeds.

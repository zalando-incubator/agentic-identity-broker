# Tasks

## Phase 1: Setup

- [x] Read issue #606, affected source, original specs/plans/tasks, constitution and accepted ADRs; check for duplicate PRs.

## Phase 2: Design Preconditions [MANDATORY]

### Phase 2a: Domain Model & Glossary (Principles II, V)
- [x] Record Accepted superseding ADR `20261204-153127-agent-label-token-claims`, including freshness, scope, reserved keys, Admin trust and value-free audit limitations.
- [x] Amend Object Metadata and Label glossary definitions.

### Phase 2b: Configuration Design (Principle VII)
- [x] Specify guarded configuration and synthetic HTTP/JWT examples in spec.md.
- [x] Update existing example YAML and configuration guidance; verify no new Helm parameter.

### Phase 2c: API Design (Principles IV, X)
- [x] Confirm no API shape or route change; use existing metadata Admin PUT and local token endpoints authorized by #606.

### Phase 2d: Database Design (Principle IX)
- [x] Confirm no schema, entity, repository or adapter change.

### Phase 2e: Frontend/Design System Review (Principle XI)
- [x] Confirm no frontend change.

### Phase 2f: E2E Acceptance Test Design (Principles XIII, XIV)
- [x] Map six scenarios to HTTP journeys in plan.md with concrete configuration and decoded claims in spec.md.
- [x] Write six acceptance tests before implementation.

### Phase 2g: Observability Design (Principle XV)
- [x] Confirm no telemetry change or new instrument requiring a contract; keep metadata values out of mutation audits.

## Phase 3: Test-first implementation

- [x] Add evaluator unit tests for label projection, literal/empty/reserved values, absence, annotation exclusion, public clients and fail-closed missing labels (FR-001, FR-004).
- [x] Project labels in the existing local token-claims evaluator only (FR-001–FR-003).
- [x] Amend original CEL specs and narrow metadata spec statements to match the superseding ADR (FR-001–FR-005).

## Phase N: Constitution Compliance Verification [MANDATORY]

- [x] Verify implementation, architecture/glossary, ADR and configuration/examples agree (Principles II, V, VII).
- [x] Verify no API, persistence or frontend change and no new dependency (Principles III, IV, IX, X, XI).
- [x] Verify six 1:1 E2E scenarios, unit tests and no widened credential/authorization environment (Principles I, VI, VIII, XIII, XIV).
- [x] Run formatting, checks, focused tests, build, telemetry generation and full verification; disclose infrastructure limits (Principles VIII, XV).

## Validation results (2026-12-04)

- `just fmt`, `just check`, `just build`, `just test`: passed. Static checks include all 42 deliberate lint-rule violations rejected.
- `go test ./internal/domain/oauth2server ./internal/domain/impersonation`: passed; evaluator label tests first failed with missing `labels`, then passed after projection.
- Focused broker E2E: `go test ./tests/e2e -run TestE2E -ginkgo.focus="Agent label token claims|Agent-Subject Impersonation|OAuth2 User Impersonation" -ginkgo.label-filter="!performance && !docker" -ginkgo.no-color -ginkgo.succinct -count=1`: passed, including all six new acceptance journeys.
- `just telemetry-doc`: passed, generated reference unchanged.
- `just verify`: static checks passed, then security scanning failed on seven findings in unchanged files (service-account synthetic constants/validation messages, credential serialization and telemetrydoc file loading), plus telemetrylint fixture import errors. The full gate is not green; later stages were not reached. Docker-backed integration/E2E cannot run in this environment. No scan controls were changed.
- `just docs-lint`: repository-wide Markdown violations remain. A focused rerun on the two edited end-user documents reported no errors on added/changed lines.
- `git diff --check`: passed. No API, persistence, Helm parameter, frontend, dependency or telemetry changes.

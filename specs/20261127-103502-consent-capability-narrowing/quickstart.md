# Quickstart: Validate Read-Only Mode and Capability-Level Consent

**Feature**: `specs/20261127-103502-consent-capability-narrowing` | **Spec**: [spec.md](spec.md) | **Contracts**: [contracts/](contracts/)

This guide shows how to prove the feature works end to end. It refers to the contracts and does not repeat them.

## Prerequisites

- The toolchain from `CONTRIBUTING.md` (`just install-tools`), Ginkgo, and Node for `web/`.
- Docker or Podman for the infrastructure-backed migration tests.
- `.specify/feature.json` selecting this feature (git-ignored).

## 1. Static checks, unit tests and the design system

```bash
just check
just test
npm --prefix web run lint
npm --prefix web test -- --run
```

Expected:

- **Domain**: the `capability/rules.go` tests for `Offered`, `ReadOnly`, `ReadOnlyPreset`, `ValidateSelection`, `EqualsOffered`, `ResolveIntents` and `MissingMandatory` pass, and so do the `servicescope/resolved_grant.go` tests for `ResolveGrant` and `Validity`. So do the consent selection tests (every `400` row of [contracts/enduser-api.md](contracts/enduser-api.md) § 2), the `servicescope.Cover` tests with intent and missing-mandatory entries, and `CheckConsent` with `ConsentMandatoryCapabilityMissing`.
- **SPA**: the `capabilitySelection.ts` table tests (presets, Custom, Partly, Keeps write access, services to connect) and the `SegmentedControl` tests pass.
- **Storybook**: `npm --prefix web run storybook` shows `Design System/Inputs/SegmentedControl` with no a11y addon violations.

## 2. Migration `062` against PostgreSQL

```bash
go test -count=1 -tags=integration ./tests/integration/migrations/... -run 'TestMigration05[89]'
```

Expected: every test in [contracts/migration-062.md](contracts/migration-062.md) and [contracts/migration-063.md](contracts/migration-063.md) passes, including the `063` Go/SQL parity test and the refused `062` down migration.

## 3. Backend and ExtProc acceptance

```bash
ginkgo -v --label-filter='capability-selection' ./tests/e2e/
ginkgo -v --label-filter='capability-selection && grant-context' ./tests/e2e/
```

Expected, mapped to the spec:

- **US2.4**: a selection that adds a capability outside the agent's list or repeats one returns `400 invalid capability selection`; one that omits *View events* returns `409 capability selection conflict`. The previous grant is unchanged.
- **US2.5**: with a custom selection open, make *Delete events* mandatory and approve: the screen asks for a reload and stores no grant; after the reload, *Delete events* is locked and approving stores it.
- **US3.1–US3.3**: for the US2.2 grant, `calendar_create_event` is forwarded and `drive_share_file` is denied before the MCP target. The Google exchange requests `calendar.readonly calendar.events drive.readonly chat.messages.readonly`.
- **US5.1–US5.5**: after the Admin API changes of Journey 4, or a capability added to Ops Copilot's *Incident Timeline* set, the Full grant widens, the fixed grant does not, the missing-mandatory grant returns `403 access_denied` with the consent `error_uri`, and the Zoom exchange returns `400 invalid_grant` with the session-recovery `error_uri`.
- **US6.4–US6.5**: a per-service approval of every service for Docs Helper stores explicit IDs that do not widen, and switching Docs Helper to `capabilities` keeps the grant valid.

## 4. Consent screen in a browser

```bash
E2E_CAPTURE_SCREENSHOTS=true ginkgo -v ./tests/e2e/frontend/ --label-filter='capability-selection'
```

Expected: the Playwright tests for States A–E, US5.2 and US6.1–US6.3 pass, and the screenshots in `tests/e2e/frontend/coverage/screenshots/` match the wireframes:

| State | Screenshot |
|---|---|
| A, as loaded | `consent_capabilities_state_a_full.png` |
| B, Read-only mode on | `consent_capabilities_state_b_read_only.png` |
| C, Custom and Partly | `consent_capabilities_state_c_custom.png` |
| D, Keeps write access | `consent_capabilities_state_d_keeps_write.png` |
| E, delegation detail | `consent_capabilities_state_e_detail.png` |
| US5.2, fixed at approval | `consent_capabilities_fixed_full_note.png` |

On every state, no permission-set row shows a service name or scope (SC-002).

## 5. Manual walk-through (optional)

1. Start `just dev`, then create the Journey 1 cast (Google service, the three capability groups, the Google Workspace set and Workspace Assistant) through the Admin API 4.0.0, using the bodies in `specs/20261127-140720-capability-model/contracts/admin-api.md`.
2. Open `/agents/550e8400-e29b-41d4-a716-446655440000` as `alice@example.com`, switch Read-only mode on, connect Google and approve.
3. `GET /api/consent/agents/550e8400-e29b-41d4-a716-446655440000/grants`: `capability_selections` holds the three read-only IDs with `full: false`.
4. Open the agent from My Agent Delegations: `/delegations/550e8400-e29b-41d4-a716-446655440000` shows State E. Choose **Change permissions**: `/agents/550e8400-e29b-41d4-a716-446655440000` opens with the three capabilities checked and *View events* locked.

## 6. Full gate

```bash
just verify
```

# Quickstart: Validating Agent Icons

This guide shows how to check the feature after implementation. The contract is in [contracts/agent-icons.md](contracts/agent-icons.md), and the state transitions are in [data-model.md](data-model.md).

## Prerequisites

- Run `just install-tools` (Go, Node, Playwright Chromium, golangci-lint).
- PostgreSQL-backed suites use embedded PostgreSQL and need no Docker; their recipes run `just postgres-prefetch` first.

## Targeted checks

```bash
just check
go test ./internal/domain/model/... ./internal/domain/storage/... ./internal/domain/agents/... \
  ./internal/domain/consent/... ./internal/domain/approval/... \
  ./internal/adapters/http/handlers/admin/... ./internal/adapters/http/handlers/consent/... \
  ./internal/adapters/http/handlers/approval/...
(cd web && npm run test -- --run src/components/icons src/components/services src/components/consent/DelegationCard src/components/approvals src/pages/AgentGrantDetailPage)
just test-integration-postgres   # migration 065 up/down/up, repository round-trips
just test-e2e-backend test-e2e-frontend   # agent_icons_test.go suites, including the restart case
just telemetry-doc            # expect no telemetry change
```

## Manual journey (local broker)

1. Start the broker with the development configuration (`just run` or the Compose setup in `CONTRIBUTING.md`). Create a permission set (`PS_ID`) and an Agent (`AGENT_ID`) with External ID `registry:research-assistant`, the display name/description and mandatory Permission Set shown below, and no other optional fields, collections, or metadata. Retain its full effective definition for all writes. Grant it as a user and create a pending tool approval for that user.
2. Set the icon:

   ```bash
   curl -sS -X PUT "http://localhost:14000/api/agents/$AGENT_ID" -H 'Content-Type: application/json' \
     -d '{"external_id":"registry:research-assistant","display_name":"Research Assistant","description":"Helps with academic research","permission_sets":[{"permission_set_id":"'"$PS_ID"'","requirement_type":"mandatory"}],"icon_svg":"<svg xmlns=\"http://www.w3.org/2000/svg\" viewBox=\"0 0 24 24\"><path d=\"M4 4h16v16H4z\"/></svg>"}'
   ```

   Expected: `200` with the same `icon_svg`.
3. Repeat the full definition, retaining `external_id`, without `icon_svg`. Expected: the icon is still in the response and in `GET /api/agents/$AGENT_ID`, with UUID `AGENT_ID` and External ID `registry:research-assistant` unchanged.
4. Open `/delegations`, `/agents/$AGENT_ID`, and `/approvals/$APPROVAL_ID` in the browser. Expected: the square appears beside the unchanged name on all three surfaces. The `/approvals` list cards keep their initial.
5. Send `"icon_svg":"https://artwork.example.net/research.svg"`. Expected: `400` with `{"error":"validation failed","message":"icon_svg must be a well-formed SVG document"}`, and the stored Agent is unchanged.
6. Send `"icon_svg":null` and reload. Expected: the response has no `icon_svg`, and all three surfaces show the initial again.
7. Read and retain the original Agent's full effective definition and `updated_at` after removal. Reconcile through `PUT /api/agents?external_id=registry%3Aresearch-assistant` twice without intervening changes, using that identical definition with `icon_svg` omitted and the matching `external_id` retained (no optional field or collection may be dropped). Expected: both return `200`, UUID `AGENT_ID`, External ID `registry:research-assistant`, no icon, and the same `created_at`/`updated_at` as the stored baseline; neither call logs an `agents.agent.updated` mutation. Neither call may create a second Agent or return `201`.

## Contract regression expectations

- End-User API 3.2.0 has its own Agent icon changelog; retain the 2.3.0 capability entry. Both API documents use neutral `IconSvg`, preserve compatible service schemas/constraints, and the three end-user Agent members reference that base.
- Both unpopulated `logoUrl` members remain deprecated in 3.x, with removal targeted at 4.0.0, not this feature. With conflicting legacy/CIMD logo values, verify only operator SVG or an initial appears on the three identity blocks; the separate CIMD section retains its non-artwork information and makes no logo request.
- Agent PUT bodies decode at exactly 1 MiB and fail one byte above; Capability Group writes independently decode at 512 KiB and fail one byte above without a body-error contract change.

## Expected acceptance evidence

- All 13 scenarios in `spec.md` pass in their canonical `It` blocks (see the scenario map in [plan.md](plan.md)).
- The screenshots under `tests/e2e/screenshots/agent_icons_*.png` show the configured icon on the delegation overview, Agent detail, and tool-approval detail surfaces, and one representative capture each of the unset, failed-load, recovered, replaced, removed, and inert external-reference states.
- Chromium records no network request and no script execution caused by accepted artwork with external references.

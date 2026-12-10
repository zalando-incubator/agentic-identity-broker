# Quickstart: Validating Agent Icons

This guide shows how to check the feature after implementation. The contract is in [contracts/agent-icons.md](contracts/agent-icons.md), and the state transitions are in [data-model.md](data-model.md).

## Prerequisites

- Run `just install-tools` (Go, Node, Playwright Chromium, golangci-lint).
- Docker is needed for the PostgreSQL integration suites, the backend Docker restart case, and the browser E2E suite.

## Targeted checks

```bash
just check
go test ./internal/domain/model/... ./internal/domain/storage/... ./internal/domain/agents/... \
  ./internal/domain/consent/... ./internal/domain/approval/... \
  ./internal/adapters/http/handlers/admin/... ./internal/adapters/http/handlers/consent/... \
  ./internal/adapters/http/handlers/approval/...
(cd web && npm run test -- --run src/components/icons src/components/services src/components/consent/DelegationCard src/components/approvals src/pages/AgentGrantDetailPage)
just test-integration-infra   # migration 054 up/down/up, repository round-trips (Docker)
just test-e2e-backend test-e2e-docker test-e2e-frontend   # agent_icons_test.go suites (Docker)
just telemetry-doc            # expect no telemetry change
```

## Manual journey (local broker)

1. Start the broker with the development configuration (`just run` or the Compose setup in `CONTRIBUTING.md`). Create a permission set and an Agent, grant it as a user, and create a pending tool approval for that user.
2. Set the icon:

   ```bash
   curl -sS -X PUT "http://localhost:14000/api/agents/$AGENT_ID" -H 'Content-Type: application/json' \
     -d '{"display_name":"Research Assistant","description":"Helps with academic research","permission_sets":[{"permission_set_id":"'"$PS_ID"'","requirement_type":"mandatory"}],"icon_svg":"<svg xmlns=\"http://www.w3.org/2000/svg\" viewBox=\"0 0 24 24\"><path d=\"M4 4h16v16H4z\"/></svg>"}'
   ```

   Expected: `200` with the same `icon_svg`.
3. Repeat without `icon_svg`. Expected: the icon is still in the response and in `GET /api/agents/$AGENT_ID`.
4. Open `/delegations`, `/agents/$AGENT_ID`, and `/approvals/$APPROVAL_ID` in the browser. Expected: the square appears beside the unchanged name on all three surfaces. The `/approvals` list cards keep their initial.
5. Send `"icon_svg":"https://artwork.example.net/research.svg"`. Expected: `400` with `{"error":"validation failed","message":"icon_svg must be a well-formed SVG document"}`, and the stored Agent is unchanged.
6. Send `"icon_svg":null` and reload. Expected: the response has no `icon_svg`, and all three surfaces show the initial again.
7. Reconcile through `PUT /api/agents?external_id=…` with the same definition twice. Expected: both return `200` with the same `updated_at`, and the broker logs no `agents.agent.updated` record.

## Expected acceptance evidence

- All 13 scenarios in `spec.md` pass in their canonical `It` blocks (see the scenario map in [plan.md](plan.md)).
- The screenshots under `tests/e2e/screenshots/agent_icons_*.png` show the configured, fallback, failed-load, replaced, and removed states.
- Chromium records no network request and no script execution caused by accepted artwork with external references.

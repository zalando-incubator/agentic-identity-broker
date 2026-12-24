# Quickstart: Validate the per-agent service requirements sub-resource

**Feature**: `specs/20261222-090335-agent-service-requirements` | **Contracts**: [admin-api.md](contracts/admin-api.md), [observability.md](contracts/observability.md) | **Design**: [data-model.md](data-model.md)

All suites use embedded PostgreSQL and need no Docker. Run the commands from the repository root.

## Prerequisites

```bash
just install-tools
```

```bash
just postgres-prefetch
```

## 1. Contract

```bash
just openapi-validate
```

```bash
just openapi-routes
```

Expected: `api/admin/openapi.yaml` is valid with version `4.5.0`, and each of the five operations has a route.

## 2. Static checks and unit tests

```bash
just check
```

```bash
just test
```

Expected:

- `agents.Service` tests cover each cell of the state table in the data model, the check order, and the position of replaced requirements.
- The `thirdparty` tests show that the single and the list validator find the same undefined scope, and that only the list validator logs it.
- Handler tests cover the error table of the API contract and the closed set of log reasons.
- `docs/reference/telemetry.md` is current.

## 3. Storage and concurrency

```bash
just test-integration-postgres
```

Expected, with two adapters on one database:

- 50 parallel changes to different services are all present at the end (SC-002).
- Two parallel additions of one service give one success and one conflict.
- A targeted change and a full replacement are applied one after the other.
- A deletion that comes first makes the change report "agent not found". The agent is not created again.
- A targeted change and a permission-set update that together leave a requirement uncovered are not both accepted.
- Deleting the written service at the same time leaves no requirement for a missing service.
- Refresh-token rotation for the same agent does not wait for a targeted change.
- The update changes no column except `service_requirements` and `updated_at`.

## 4. Acceptance scenarios

```bash
just test-e2e-backend
```

Expected: the 24 scenarios in [plan.md](plan.md) pass, and the existing agent tests pass without a change (SC-007).

## 5. Manual check

Start the broker as described in `CONTRIBUTING.md`. Create the services, capabilities, permission sets, and the agent of the shared cast in [spec.md](spec.md) through the Admin API. Then follow Journey 1. For example:

```bash
curl -sS -i -X POST http://localhost:14000/api/agents/triage-bot/service-requirements \
  -H 'Content-Type: application/json' -H 'Prefer: reference-id=canonical' \
  -d '{"service_id":"jira-prod","requirement_type":"optional","required_scopes":["read:jira-work"]}'
```

Expected: `201 Created`, a `Location` with two UUIDs, and both requirements in the body. The broker log has one `agents.agent.updated` record. If the same command runs again, it returns `409 Conflict` and writes no such record.

Add the principal header of your configuration if administrator authentication is on.

## 6. Full gate

```bash
just verify
```

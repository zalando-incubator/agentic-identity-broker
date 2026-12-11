# Quickstart: Validate Agent Grants and Service-Account Links

**Feature**: `specs/20261211-122920-agent-grants-account-links` | **Spec**: [spec.md](spec.md) | **Contracts**: [contracts/admin-api.md](contracts/admin-api.md), [contracts/migrations-058-060.md](contracts/migrations-058-060.md), [contracts/observability.md](contracts/observability.md)

This guide describes how to validate the feature. Every suite below uses embedded PostgreSQL through `tests/postgrestest`, so it needs no Docker.

## Prerequisites

```bash
just install-tools
just postgres-prefetch
```

## 1. Static checks and unit tests

```bash
just check
just test
```

Expected:

- The table-driven tests of `capability.AgentGrantSelection`, `MandatoryServices` and `ScopesByService` pass. They cover the mandatory and optional combinations of FR-003–FR-006 and the edge cases in the spec.
- The `model.ServiceAccount.CeilingContains` tests pass: literal containment for `jwt_bearer`, `drive` not containing `drive.readonly`, colon scopes literal, and an unknown kind failing closed.
- The `consent.AgentGrantService`, `agents.Service` link, and service-account binding tests pass. They include the audit key-set assertions of contracts/observability.md.

## 2. Migrations and repositories

```bash
just test-integration-postgres
```

Expected:

- The tests in contracts/migrations-058-060.md § Tests pass.
- The PostgreSQL repository tests show that every human-kind method ignores agent-kind rows with the same principal text.
- The `AgentGrantRepository` version rules hold.
- A link foreign-key violation maps to `400` on agent writes and to `409` on account deletion.

## 3. Acceptance journeys

```bash
just test-e2e-backend
```

Expected: every `It` listed in plan.md § Testing Strategy passes. One `It` maps to each acceptance scenario 1.1–4.3.

## 4. Manual walkthrough (optional)

Start the broker as described in `CONTRIBUTING.md`. Then follow spec.md Journeys 1–3 against the admin server with the request bodies shown there:

1. Create the Platform service, the `platform-triage` account (ceiling `[read, write, drive]`), the Read and Write capabilities, the Reader and Operator sets, and the `triage-bot` agent.
2. Send `PUT /api/agents/{id}` with `service_account_links`. The response echoes the map.
3. Send `PUT /api/agents/{id}/self-grant` with the Operator/Write selection. The response is `201` with `ETag: "1"`, and the body includes Reader/Read.
4. Send the body back with `If-Match: "1"`. The response is `200` with the same ETag.
5. Send `DELETE` with a stale `If-Match`. The response is `412`.
6. Delete the account. The response is `409` until you remove the link from the agent.

Run `docs/guides/manage-agents-and-services.md` § "Grant an agent capabilities for its own use" as written. Each step must produce the documented result.

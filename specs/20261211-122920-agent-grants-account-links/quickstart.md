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

- Table-driven `capability.AgentGrantSelection` and selected-entry `ServiceView` composition tests pass. They cover `EffectiveForAgent` service exclusions, mandatory/optional combinations, raw-union deduplication and the deliberate difference from runtime `servicescope.Cover`. No duplicate MandatoryServices/ScopesByService rule is introduced.
- The `model.ServiceAccount.CeilingContains` tests pass: literal containment for `jwt_bearer`, `drive` not containing `drive.readonly`, colon scopes literal, and an unknown kind failing closed.
- The `consent.AgentGrantService`, `agents.Service` link, and service-account link-protection tests pass. They include the audit key-set assertions of contracts/observability.md.

## 2. Migrations and repositories

```bash
just test-integration-postgres
```

Expected:

- The tests in contracts/migrations-058-060.md § Tests pass.
- The PostgreSQL repository tests show that every human-kind method ignores agent-kind rows with the same principal text.
- `AgentGrantRepository` incarnation/version predicates hold: create/read/delete/recreate never reuses an ETag, and both old conditional PUT and DELETE fail. Unconditional Save retries use fresh validation and cannot silently update a recreated row.
- Two-instance cache-warm/scope-change/rewrite tests prove locked reads bypass stale caches. Batched ceiling reads validate one coherent snapshot, not an impossible combination of independently passing ceilings.
- Both rollback-guard insertion races serialize before either kind column is dropped. Generated session owner references reject invalid owners and cascade without altering same-text human state.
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
3. Send `PUT /api/agents/{id}/self-grant` with the Operator/Write selection. The response is `201` with an ETag such as `"aa0e8400-e29b-41d4-a716-446655440030:1"` (persisted grant UUID and version), and the body includes Reader/Read.
4. Send the body back with `If-Match` set to the returned full ETag. The response is `200` with the same ETag.
5. Send `DELETE` with a stale `If-Match`. The response is `412`. Delete with the current ETag, recreate with the same body, then verify both PUT and DELETE with the old incarnation's validator return `412` and preserve the recreated grant. Delete with its new ETag.
6. Delete the account. The response is `409` until you remove the link from the agent.

Run `docs/guides/manage-agents-and-services.md` § "Grant an agent capabilities for its own use" as written. Each step must produce the documented result.

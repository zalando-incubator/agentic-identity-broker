# Quickstart: Validate token exchange for agent-subject tokens

**Feature**: `specs/20261218-123735-agent-token-exchange` | **Spec**: [spec.md](spec.md) | **Contracts**: [enduser-api.md](contracts/enduser-api.md), [admin-api.md](contracts/admin-api.md), [gateway.md](contracts/gateway.md), [migration-064.md](contracts/migration-064.md), [observability.md](contracts/observability.md)

This guide says how to validate the feature. Sections 1–3 use embedded PostgreSQL and need no Docker. Section 4 needs Docker for the gateway container.

## Prerequisites

```bash
just install-tools
just postgres-prefetch
```

## 1. Static checks and unit tests

```bash
just check
just openapi-validate
just test
```

Expected:

- Both OpenAPI documents validate at End-User API `3.1.0` and Admin API `4.3.0`, including the new examples.
- `capability.AgentGrantStale` table tests pass for each of the four stale conditions, for a missing definition, and for a grant that matches the declaration.
- `tokenexchange` resolver tests pass: one test per decision rule 5–9 of [data-model.md](data-model.md), each asserting the failure detail, the absence of `error_uri` and `scope`, and that no later dependency was called. A detection failure reads no grant, link, account or session.
- Human resolver, exchange and evaluation tests pass without a changed assertion other than the added `subject_category: human`.
- `oauth2session.ServiceAccountSessionService` tests pass: reuse for each of the four reuse conditions, replacement, account not ready, expired session never returned, concurrent requests obtaining one token, excess scopes.
- `StoredJWTSource` tests pass with real AES-256-GCM round trips: the JWT is returned byte for byte, a wrong encryption context fails, an unsupported format or use fails.
- The dependency allow-list test rejects a human revoker, refresh-token, authorization-code, approval or ledger dependency on the service-account session types.
- ExtProc tests pass: policy input with and without `subject_category`, permit and denial parsing, the response table of [contracts/gateway.md](contracts/gateway.md) § 3, binding by Grant Revision, approval denied by the gate for an agent.
- Log tests assert the key sets of [contracts/observability.md](contracts/observability.md) and the absence of `principal`, of an agent UUID under `actor`, and of the stored JWT.

## 2. Migration and repositories

```bash
just test-integration-postgres
```

Expected:

- The tests of [contracts/migration-064.md](contracts/migration-064.md) § Tests pass in both directions.
- `ServiceAccountSessionRepository` and `ServiceAccountSessionSweepRepository` tests pass, including two concurrent `WithLockedServiceAccountSession` calls that run their callbacks one after the other.
- The reflection inventory in `principal_kind_test.go` lists every method of the two new ports, and each has an executed case in which a human session with the same principal text is neither returned nor changed.

## 3. Broker acceptance scenarios

```bash
just test-e2e-backend
```

To run only this feature's specs: `ginkgo -v --focus "Agent-subject token exchange" ./tests/e2e/`.

Expected, with the cast of the spec's "Shared cast and setup":

| Journey | Check |
|---|---|
| 1, 2 | The exchange returns the registered JWT unchanged with `subject_category: agent`; the permit matches the spec's example, including `grant.version` |
| 3 | Each administrative change produces the listed denial on the exchange and on the delegation check, with no `error_uri`, `scope` or `reason_user`; the repair in step 6 restores access |
| 4 | Rotation and relink show in the next exchange; after the stored JWT's `exp` the exchange answers `access_denied` and the delegation check still permits |
| Sweep (scenario 4.4) | `POST` session sweep answers `service_account_sessions_removed: 2` and refreshes the due human session |
| Story 5 | Approval endpoints answer `403`; a failing detector answers `server_error` and `500`; a same-text human and agent each receive their own token |

To follow Journey 1 by hand against a local broker in local OAuth2 mode, use the admin calls of the step-2 quickstart (`specs/20261211-122920-agent-grants-account-links/quickstart.md`) to create the agent, account, link and self-grant, obtain a self token with `client_credentials`, and send the two requests of Journey 1 step 2.

## 4. Gateway acceptance scenarios

```bash
just test-e2e-extproc
```

The gateway specs are in `tests/e2e/extproc/` and start agentgateway in a container. Without Docker they cannot run locally; their first run is then in CI.

Expected: scenarios 3.1–3.7 pass in the mode each names. In particular, the policy input holds `subject_category` in both modes for a request with a body and holds none for a header-only request with grant context disabled; an agent without a grant receives `403 access_denied` without a consent link in both modes; and a tool that requires approval is refused for an agent with no approval created.

## 5. Documentation and telemetry reference

```bash
just telemetry-doc
git diff --exit-code docs/reference/telemetry.md
```

Expected: no difference after the regenerated page is committed. `docs/reference/token-exchange.md` lists the new failure details and recovery targets, and the guides named in the plan describe `subject_category`, the agent-subject denials and what an MCP author receives.

## 6. Full gate

```bash
just verify
```

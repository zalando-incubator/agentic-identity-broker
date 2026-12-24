# Quickstart: validate OPA authorization for token exchange

**Feature**: `specs/20261211-123753-opa-token-exchange` | Contracts: [config](contracts/token-exchange-opa-config.yaml), [input and decision](contracts/policy-input-decision.md), [API delta](contracts/openapi-enduser-delta.yaml), [observability](contracts/observability.md)

## Prerequisites

- Go toolchain and tools from `just install-tools`; embedded PostgreSQL via `just postgres-prefetch`.
- No Docker is needed for the suites below. The E2E bundle server is an in-process `httptest` server.

## Automated validation

| Goal | Command | Expected |
| --- | --- | --- |
| Static checks and lint | `just check` | Passes; no new lint suppressions |
| Unit tests (domain, adapter, config) | `just test` | Passes |
| Revision-swap race tests | `go test -race ./internal/adapters/policy/opa/... ./internal/domain/tokenexchange/...` | Passes with concurrent admission and evaluation; no mixed snapshots |
| Backend E2E (Stories 1–4) | `just test-e2e-backend` | Every scenario in `tests/e2e/opa_token_exchange_authorization_test.go` passes; existing impersonation OPA, token exchange and AuthZEN suites unchanged |
| ExtProc policy-denial journeys (no containers) | `ginkgo -v --skip-file="agentgateway.*_e2e_test.go" ./tests/e2e/extproc/` | Exact policy denial returns 403 with no consent/challenge, caching or forwarding on both paths; existing consent denials and faults unchanged |
| Integration on PostgreSQL | `just test-integration-postgres` | Passes |
| Telemetry reference | `just telemetry-doc` | `docs/reference/telemetry.md` lists the new span, metrics and attributes |

`just check` checks Go formatting, vet and lint; it is not an OpenAPI validator. Review the
`3.3.0` schema delta against the HTTP contract tests and rendered `docs/api/` examples.

## Manual walkthrough (local broker)

1. Copy `examples/config/token-exchange-opa.yaml` and `examples/config/opa/token-exchange/`.
   Build a bundle from the example Rego and `data.json` with `cmdb.applications.inventory-api.status = approved`.
2. Start the broker. `/health` answers immediately; `/ready` reports starting until the bundle
   is admitted, then ready. The log shows `token_exchange.policy.revision_admitted`.
3. Register the service (labels `environment: production`) and agent (label
   `application: inventory-api`) through the Admin API; consent as Alice.
4. Send Journey 1 Step 2 (`POST /oauth2/token`): `200` with the provider token.
5. Publish data with `status: blocked`: the same request returns `403 access_denied` without
   `error_uri`; revoke Alice's grant and repeat: same response.
6. Publish `approved` again: `403 access_denied` with `error_uri` (missing grant).
7. Send Journey 2 (`POST /access/v1/evaluation`) in each state: permit, `client_policy_denied`
   denial, `grant_missing` denial.
8. Publish a bundle whose decision returns `{"action":"approval_required"}`: exchange `500
   server_error`, evaluation `503`.
9. Publish a bundle without `result`: the log shows `revision_rejected` with `decision_absent` and
   decisions do not change.
10. Restart with `token_exchange.authorization.opa.policy_url` set: startup fails naming the key.
11. With ExtProc grant context enabled, send header-only and body-bearing requests in the blocked
    governance state, with and without Alice's grant. Expect 403 `access_denied`, description
    `privileged client authorization failed`, `no-store`, no `error_uri` or `WWW-Authenticate`;
    no local OPA/approval/forwarding follows. A malformed no-consent denial still yields 503.
12. Check omitted and explicit `0s` timeouts via file, environment, CLI and programmatic config:
    each selects bounded `30s`/`100ms` defaults; an explicit zero overrides a lower-priority positive
    value. Positive range boundaries pass; negative/nonzero out-of-range values fail startup.
13. Follow Journey 2 Step 5: allow approval input, create with subject bearer plus X-Client-Assertion,
    sync with gateway bearer only, then long-poll with the returned ETag. Expect 201 (200 on replay),
    sync 200 and unchanged-state 304. Remove the approval allow branch: both create and sync return
    401, with no new prompt, state payload or ETag. Confirm consume remains subject-only/no-policy.
14. Exercise policies restricted to operation exchange and then operation evaluation. Each allow
    authorizes only its own operation; ExtProc must not forward when either operation denies/faults,
    except the existing bounded stale fallback after an exchange fault (never after a deny).
    Caller-supplied operation values must not override the broker-selected top-level member.
15. With controlled test lookup/admission barriers, verify current-request label copies and one pinned
    revision, without assuming atomicity across lookups. With a controlled clock, issue a permit,
    admit a denying revision or update labels, and verify any cached permit retains only its original
    lifetime (at most 60s); after expiry the next evaluation denies. Binding/cache keys stay unchanged.
16. Inspect logs, spans and metrics: no claim value, label value or token appears, including the
    approval create X-Client-Assertion marker. Verify it is also absent from the policy envelope.

# Quickstart: validate the `cel+opa` policy type

**Contracts**: [configuration](contracts/configuration.yaml), [outcomes](contracts/outcomes.md)

## Prerequisites

- Tools from `just install-tools` and embedded PostgreSQL from `just postgres-prefetch`. Docker is not needed.
- A branch that contains `speckit/issue-458`.

## Automated validation

| Goal | Command | Expected result |
| --- | --- | --- |
| Format, vet, lint | `just check` | Passes without new suppressions |
| Domain, configuration and wiring tests | `just test` | Passes |
| Backend E2E | `just test-e2e-backend` | All 23 scenarios pass; the CEL and OPA suites pass with unchanged expectations |
| Helm rendering and schema | `just test-integration` | Both policy points accept `cel+opa` |
| OpenAPI | `just openapi-validate` | Both documents are valid |
| Telemetry reference | `just telemetry-doc` | No new signal; commit the page if it changes |

## Manual walkthrough

Use the cast and requests of [Journey 1](spec.md#concrete-example-journeys-mandatory).

1. Start the broker with `type: cel`. The gateway exchange returns `200`; `test-client` gets `403`, "token exchange is not authorized".
2. Change the type to `cel+opa` and add an OPA policy that always allows. Both results stay the same.
3. Publish the governance policy with `inventory-api` set to `blocked`. The gateway gets `403`, "privileged client authorization failed". `test-client` still gets the CEL text.
4. Compare the audit records. `authorization_engine` is `cel` for `test-client` and `opa` for the gateway. Only the gateway record has a `policy_admission_id`.
5. Request the delegation check with both callers. `test-client` gets `403 forbidden`; the gateway gets `200` with `decision: false`.
6. Publish a policy without a default decision that matches no request. The exchange returns `500`, and the delegation check returns `503`.
7. Remove `cel.expression`, then `opa.policy`, then set the type to `opa+cel`. Each start fails and names the setting.
8. Set an impersonation rule to `cel+opa` with `verification: none` and a predicate without `subject_token`. The start fails and names the rule.

Older broker versions reject `cel+opa` at startup. Update the broker before you change the setting,
and change the setting back before a rollback.

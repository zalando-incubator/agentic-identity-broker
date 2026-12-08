# Plan

Use Accepted ADR `20261204-153127-agent-label-token-claims`. Extend the existing local token-claims Agent map with the immutable `ObjectMetadata.Labels()` defensive copy. Initialize an empty string map for clients without a broker Agent. Do not change impersonation authorization/extraction, repositories, signing or claim merging. The impersonation strategy already passes the resolved target into the same evaluator.

## Design preconditions

- Domain/glossary: extend Object Metadata and Label definitions, no new entity or port.
- Configuration: existing `local.token_claims_expression` only; update configuration docs and local/impersonation examples. No new parameter, so Helm has no deployment-contract change.
- API: unchanged routes and envelopes; Admin metadata writes already specified in `api/admin/openapi.yaml`. JWT custom claims are already supported by the End-User contract.
- Database: no migration; both adapters already load labels with Agent records.
- Frontend: no changes or wireframes.
- Telemetry: no new or changed log, span, metric, audit record or attribute. Preserve value-free mutation audits and existing issuance errors.

## Test-first implementation

Unit tests cover confidential/public clients, clients without Agents, empty maps and values, literal reserved keys, annotation exclusion, missing-label failure and optional guards. Use existing strategy tests for reserved-claim protection. Write HTTP acceptance tests before implementation:

| Scenario | Test |
|---|---|
| US1.1 | `tests/e2e/agent_label_claims_test.go`: Admin label update/clear and successive local client-credentials tokens |
| US1.2 | Same file: missing required label rejects issuance |
| US2.1–US2.4 | `tests/e2e/agent_subject_impersonation_test.go`: four explicit signed/unsigned human/agent target-label journeys |

Use production bootstrap, distinct Admin and End-User listeners, fixture factories, HTTP metadata writes and signature validation. Amend the original CEL specifications `025-oauth2-server`, `037-oauth2-user-impersonation` and `054-agent-subject-impersonation`, and narrow the metadata spec's no-runtime-effect statement by reference to the new ADR.

Run `just fmt`, `just check`, focused package tests, E2E journeys, `just telemetry-doc`, `just build` and `just verify`. Record missing tools or infrastructure honestly in the PR; Docker-in-Docker is unavailable.

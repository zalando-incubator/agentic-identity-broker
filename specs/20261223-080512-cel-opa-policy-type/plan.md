# Implementation Plan: Combined CEL and OPA policy type (`cel+opa`)

**Branch**: `claude/charming-turing-aiwsm1` (based on `speckit/issue-458`) | **Date**: 2026-12-23 | **Spec**: [spec.md](spec.md)

**Input**: Feature specification from `specs/20261223-080512-cel-opa-policy-type/spec.md`

**Sign-off**: The user confirmed the six [Approval Items](#approval-items) on 2026-12-23. A deviation needs a new confirmation.

## Summary

Add the value `cel+opa` to the token-exchange caller policy and to impersonation rules. CEL runs
first, OPA runs only if CEL allows, and both must allow.

- **Token exchange**: The caller policy becomes a value with two optional stages. The resolver runs each stage where its engine runs today: CEL before resource resolution, OPA after it. The approval endpoints run both in sequence ([research R1](research.md#r1--how-the-token-exchange-resolver-runs-two-stages)).
- **Impersonation**: A rule can hold a CEL predicate and an OPA decision. The predicate alone decides the subject bindings, so its startup checks stay active ([R3](research.md#r3--impersonation-authorization)).
- **Responses and audit**: Both follow the engine that ran last. No response, signal or attribute is added ([outcomes](contracts/outcomes.md)).
- **Configuration**: One value, no new key. The CEL expression must be explicit ([configuration](contracts/configuration.yaml)).

## Technical Context

**Language/Version**: Go, version in `go.mod`
**Primary Dependencies**: cel-go and the OPA SDK, both already used by the broker. No new module.
**Storage**: N/A. No schema or repository change.
**Testing**: Go `testing` with testify; Ginkgo/Gomega E2E with the in-process bundle server and embedded PostgreSQL
**Target Platform**: Linux container
**Project Type**: Backend service, with Helm chart and documentation
**Performance Goals**: Each stage finishes or fails within its own `evaluation_timeout` (default 100 ms)
**Constraints**: Fail closed; `cel` and `opa` behavior unchanged; no OPA evaluation after a CEL rejection
**Scale/Scope**: Two policy points, five operations, 23 acceptance scenarios

## Constitution Check

*GATE: Passed before Phase 0 and again after Phase 1. A checked item means that the design covers it, not that it is implemented.*

**Design Preconditions (BLOCKING)**:

- [x] **Domain Model**: Value objects in [data-model.md](data-model.md).
- [x] **Domain Concepts**: *Combined Policy*, *Policy Point* and *Policy Stage* are added to the `ARCHITECTURE.md` glossary; related terms are updated.
- [x] **Entity IDs**: N/A. No entity.
- [x] **Configuration Design**: [contracts/configuration.yaml](contracts/configuration.yaml).
- [x] **Config Examples**: `examples/config/token-exchange-cel-opa.yaml` and `examples/config/impersonation-cel-opa.yaml`, listed in the README.
- [x] **Helm Deployment Contract**: Schema, token-exchange template, `values.yaml` comments and chart README.
- [x] **API Design First**: [contracts/openapi-enduser-delta.yaml](contracts/openapi-enduser-delta.yaml), descriptions only.
- [x] **API Documentation**: `api/enduser/openapi.yaml` 3.3.1 and `docs/api/`.
- [x] **API Changes**: Confirmed as API-DOC on 2026-12-23.
- [x] **Database Design**: N/A.
- [x] **E2E Acceptance Tests**: All 23 scenarios, written before implementation.
- [x] **E2E Test Mapping**: One `It()` per scenario, see [Scenario Mapping](#end-to-end-e2e-acceptance-tests).
- [x] **E2E Red Phase**: The tests start a broker with `cel+opa`, which the current validation rejects. Scenario 5.2 and 5.5 protect existing behavior and can pass from the start; 5.3 fails on the listed values.
- [x] **Frontend Playwright E2E**: N/A. No UI change.
- [x] **Frontend Screenshots**: N/A.

**Implementation Considerations**:

- [x] **Security-First**: Conjunction only, no fallback, CEL binding controls stay active. No constitution change.
- [x] **Architecture Docs**: Glossary and the token-exchange and impersonation flows in `ARCHITECTURE.md`.
- [x] **ADRs**: [20261223-081718-cel-opa-policy-type](../../adrs/20261223-081718-cel-opa-policy-type.md).
- [x] **Library-First Security**: Existing cel-go and OPA evaluation. No custom cryptography.
- [x] **Zalando Guidelines**: No wire change.
- [x] **End-User Docs**: `docs/configuration.md`, `docs/reference/token-exchange.md`, `docs/api/`.
- [x] **Migration Testing**: N/A.
- [x] **Hexagonal Architecture**: Stage order and bindings are in the domain. The builder does the wiring. Handlers do not change.
- [x] **Persistence Patterns**: N/A.
- [x] **Coding Standards (XV)**: No new log event, attribute, span or metric. `just telemetry-doc` runs after the Go change.

## Project Structure

### Documentation (this feature)

```text
specs/20261223-080512-cel-opa-policy-type/
├── spec.md
├── plan.md
├── research.md
├── data-model.md
├── quickstart.md
├── contracts/
│   ├── configuration.yaml
│   ├── outcomes.md
│   ├── openapi-enduser-delta.yaml
│   └── internal-contracts.md
├── checklists/requirements.md
└── tasks.md                      # created by /speckit-tasks
adrs/20261223-081718-cel-opa-policy-type.md
```

### Source Code (repository root)

```text
internal/ports/config.go                                # type constants, UsesCEL/UsesOPA, struct tag
internal/domain/tokenexchange/
├── caller_policy.go                                    # two-stage CallerPolicy
├── grant_resolver.go                                   # runs each stage at its position
├── approval_authorizer.go                              # runs both stages
└── service.go                                          # ValidateAuthorization, unwired policy
internal/domain/impersonation/
├── authorizer.go                                       # celOPAAuthorization, decision result
├── cel.go                                              # evaluate returns the decision
├── rule.go                                             # validation and compilation
└── service.go                                          # records the engine after evaluation
internal/config/validator.go                            # uses the type helpers
internal/app/builder.go                                 # selects the stages
api/enduser/openapi.yaml                                # descriptions, 3.3.1
charts/agentic-identity-broker/                         # schema, template, values, README
examples/config/                                        # two examples and README
docs/configuration.md, docs/reference/token-exchange.md, docs/api/
ARCHITECTURE.md, AGENTS.md                              # glossary, ADR index
tests/e2e/cel_opa_policy_test.go                        # 23 scenarios
tests/e2e/fixtures/impersonation_rules.go               # CELOPA rule constructor
tests/integration/helm_chart_test.go                    # chart cases
```

**Structure Decision**: The change stays in the existing packages. No package, port or adapter is added. The OPA adapter and ExtProc do not change.

## Implementation Phase Overview

| Phase | Content |
|-------|---------|
| **Phase 1** | Bring the branch up to date with `speckit/issue-458`. This comes first, to avoid conflicts with the refactoring. |
| **Phase 0** | Refactoring without a behavior change: type helpers, two-stage `CallerPolicy`, decision result of `authorization.evaluate`. The existing suites must pass. |
| **Phase 2** | Glossary, configuration examples, OpenAPI descriptions and the E2E tests. |
| **Phase 2.5** | The type value in the helpers. Both policy points still reject it. |
| **Phase 3** | US1: token-exchange validation, stages and builder. |
| **Phase 4** | US2: delegation check and approvals. |
| **Phase 5** | US3: impersonation rule. |
| **Phase 6** | US4: fault and audit coverage. |
| **Phase 7** | US5: startup errors, configuration sources and Helm. |
| **Phase N** | User documentation, `just telemetry-doc`, full gate from `CONTRIBUTING.md`. |

- [x] Phase 0 (refactoring): include. It touches the authorization path of existing types, so a separate commit makes the unchanged behavior reviewable.
- [ ] Phase 2.7 (entity boilerplate): skip. No entity.

## Testing Strategy

### End-to-End (E2E) Acceptance Tests

**Location**: `tests/e2e/cel_opa_policy_test.go`, one `Describe` with one `Context` per user story. It
reuses `NewOPATokenExchangeHarness`, the impersonation harness and the bundle server. The spec has the
same cast as `tests/e2e/fixtures/opa_token_exchange.go`.

| Scenario | `It(...)` |
|----------|-----------|
| 1.1 | exchanges after both stages allow, with one OPA decision |
| 1.2 | returns the CEL denial without an OPA decision or lookups |
| 1.3 | returns the same OPA denial with and without a grant |
| 1.4 | returns the missing-grant error when both stages allow |
| 1.5 | keeps CEL access outcomes with an OPA policy that always allows |
| 2.1 | permits the delegation check when both stages allow |
| 2.2 | returns 403 forbidden for a CEL rejection of the delegation check |
| 2.3 | returns the policy denial decision for an OPA denial |
| 2.4 | applies both stages to approval create and sync |
| 3.1 | issues the impersonated token when both stages allow |
| 3.2 | tries the next rule without an OPA decision when CEL is false |
| 3.3 | tries the next rule when OPA denies |
| 3.4 | fails startup when the CEL predicate lacks a required token reference |
| 3.5 | omits an unverified email that CEL does not bind |
| 3.6 | applies cel, cel+opa and opa rules with one shared engine |
| 4.1 | fails without an OPA decision on a CEL fault |
| 4.2 | fails without fallback or fallthrough on an OPA fault |
| 4.3 | records the last evaluated engine and its revision |
| 5.1 | fails startup for each missing stage setting |
| 5.2 | rejects settings of the engine that is not selected |
| 5.3 | rejects unsupported type values and lists the supported ones |
| 5.4 | withholds readiness until admission and fails after the timeout |
| 5.5 | keeps existing cel and opa configurations unchanged |

"No OPA decision" is asserted through the evaluation count of the harness, not through a missing log line.
For Scenario 1.2, an unregistered resource must return the CEL denial and not `invalid_target`, which
proves that no resource lookup result was used.

### Unit & Integration Tests

- **`internal/domain/tokenexchange`**: The 3×3 matrix of stage results for exchange, delegation check, approval create and approval sync; stage order; decision record for `invalid_target`; agent-subject denials of each stage; unwired OPA with `cel+opa` fails closed; `ValidateAuthorization`.
- **`internal/domain/impersonation`**: The 3×3 matrix; `bindsSubjectField` for `sub` and `email` where only the Rego policy uses the value; startup checks for each role; unsigned agent `sub` without a CEL binding stays `human`; one revision for `opa` and `cel+opa` rules.
- **`internal/config` and `cmd`**: The type from file, environment and flag; every row of `startup_errors`.
- **`internal/app`**: `cel+opa` builds the engine, gates readiness and closes it at shutdown.
- **`internal/adapters/policy/opa`**: The new example policies compile and decide as documented (`examples_test.go`).
- **`tests/integration/helm_chart_test.go`**: Both blocks render; a missing expression or policy source fails the schema; `cel` and `opa` output is unchanged.

**Coverage goal**: All cells of both matrices and all acceptance scenarios.

## Complexity Tracking

| Violation | Why Needed | Simpler Alternative Rejected Because |
|-----------|------------|-------------------------------------|
| Partial supersession of four ADRs | Two allow only one engine per policy point; two describe the delegation-check denial for one engine only | A combined type contradicts them; accepted ADRs are not edited in place |

## Risks

| Risk | Mitigation |
| --- | --- |
| A comparison with `"opa"` is missed and the OPA stage is not wired | Type helpers, `NewCallerPolicy` rejects stages that do not match the type, and a builder test |
| The OPA part relaxes the subject binding | `bindsSubjectField` delegates to CEL only; dedicated unit tests and Scenarios 3.4 and 3.5 |
| `speckit/issue-458` changes before its merge | Phase 1 update, and a check of ADR and API version ([R9](research.md#r9--dependency-on-the-base-branch)) |

## Approval Items

| ID | Type | Decision | Details |
| --- | --- | --- | --- |
| ADR-CELOPA | ADR | New ADR; accepted by merging the PR | [ADR](../../adrs/20261223-081718-cel-opa-policy-type.md) |
| API-CFG | API | Value `cel+opa` at both policy points, with an explicit CEL expression | [configuration](contracts/configuration.yaml) |
| API-DOC | API | End-User API 3.3.1, descriptions only | [OpenAPI delta](contracts/openapi-enduser-delta.yaml) |
| D-BINDING | Decision | CEL binding controls apply to `cel+opa` rules | [outcomes](contracts/outcomes.md#binding-controls-of-impersonation-rules) |
| D-RESPONSE | Decision | Each stage keeps the response of its engine | [outcomes](contracts/outcomes.md#token-exchange-caller-policy) |
| D-AUDIT | Decision | `authorization_engine` names the last evaluated engine | [outcomes](contracts/outcomes.md#decision-table) |

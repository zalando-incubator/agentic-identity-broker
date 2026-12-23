# Tasks: Combined CEL and OPA policy type (`cel+opa`)

**Input**: Design documents from `specs/20261223-080512-cel-opa-policy-type/`

**Prerequisites**: [plan.md](plan.md), [spec.md](spec.md), [research.md](research.md), [data-model.md](data-model.md), [contracts/](contracts/), [quickstart.md](quickstart.md)

**Tests**: Mandatory (Constitution Principles VIII and XIII). Write each test before the code it covers and make it fail for the expected reason. Tests that protect existing behavior can pass from the start. Red-run evidence is not required.

**Sign-off**: The user confirmed the six [approval items](plan.md#approval-items) (ADR-CELOPA, API-CFG, API-DOC, D-BINDING, D-RESPONSE, D-AUDIT) on 2026-12-23. A deviation needs a new confirmation.

**Paths**: Document names are relative to this directory. Source and test paths are relative to the repository root. Read the nearest `AGENTS.md` before you change an area.

## Format: `[ID] [P?] [Story] Description`

- **[P]**: Can run in parallel (different files, no dependency on an incomplete task)
- **[Story]**: User story of the task

## 🔒 Feature Scope [MANDATORY]

- Every task cites a requirement, a scenario or a binding constraint. Do not add independent remediation or optional improvements.
- Out of scope: ExtProc, the OPA adapter's production code, approval consume, new telemetry, a report-only mode, an "either engine" mode, and any schema or UI change.
- If a finding blocks safe delivery, make only the minimum correction. Ask the user before you file an issue for another finding.
- A scope change needs user approval and an update of `spec.md` and this file first.

---

## Phase 0: Pre-implementation Refactoring

**Purpose**: Prepare the authorization path without a behavior change. Commit this phase separately, before all feature commits.

- [ ] T001 Add the constants `AuthorizationTypeCEL` and `AuthorizationTypeOPA` and the helpers `UsesCEL()` and `UsesOPA()` for both authorization configuration types in `internal/ports/config.go`, with tests in `internal/ports/config_test.go` (FR-001; internal-contracts.md section 1; data-model.md, Authorization Type). The empty type uses CEL only for token exchange. Do not add `cel+opa` yet.
- [ ] T002 Replace every comparison with a *configured* type by the helpers or constants in `internal/config/validator.go`, `internal/app/builder.go`, `internal/domain/tokenexchange/service.go`, `internal/domain/tokenexchange/caller_policy.go` and `internal/domain/impersonation/rule.go` (research.md R4). Do not change comparisons with a *recorded* engine, such as `PolicyDecision().Engine == "opa"`. Depends on T001.
- [ ] T003 Replace the `CallerPolicy` interface and `PostResolution()` in `internal/domain/tokenexchange/caller_policy.go` with the two-stage `CallerPolicy` value, `CallerPolicyStage` and `NewCallerPolicy` (research.md R1; internal-contracts.md section 2; data-model.md, Caller Policy). Update `grant_resolver.go`, `approval_authorizer.go`, `service.go` and `policy_input.go` in that directory, `internal/app/builder.go`, and the affected tests. `cel` sets only the first stage, `opa` only the second. Change only construction in existing tests, not expectations. Depends on T002.
- [ ] T004 Make `authorization.evaluate` return an `authorizationDecision` with result, engine and revision in `internal/domain/impersonation/authorizer.go` and `cel.go`, and record it after the call in `evaluateRule` of `service.go` (research.md R3; internal-contracts.md section 3). The decision is complete also with an error, so an OPA fault and a malformed query keep the engine and revision that they record today. Depends on T002.
- [ ] T005 Run `just check`, `just test` and `just test-e2e-backend`, run `just telemetry-doc`, and commit the refactoring on its own (SC-007). Existing outcomes, audit records and telemetry must not change. Depends on T003 and T004.

**Checkpoint**: No behavior change; one or more separate commits.

---

## Phase 1: Setup

- [ ] T006 Fetch `speckit/issue-458` and merge it into `claude/charming-turing-aiwsm1` if it has new commits. Then compare the superseded decisions in `adrs/20261223-081718-cel-opa-policy-type.md` and the version in `api/enduser/openapi.yaml` with the merged state (research.md R7 and R9; Principle II).

---

## 🔒 Phase 2: Design Preconditions (Blocking Prerequisites) [MANDATORY]

**Purpose**: Complete the design documents and the acceptance tests before feature code.

### Phase 2a: Domain Model & Glossary [MANDATORY]

- [ ] T007 [P] Add *Combined Policy* and *Policy Stage* to the glossary in `ARCHITECTURE.md`, and update the terms listed in data-model.md, Glossary changes. Update the token-exchange and impersonation flow text, including "Each rule selects exactly one engine" (Principles II and V).
- [ ] T008 [P] Update the same terms in the glossary table of `AGENTS.md`, and check that its ADR index entry agrees with `adrs/20261223-081718-cel-opa-policy-type.md` (Principles II and V).

### Phase 2b: Configuration Design [MANDATORY]

- [ ] T009 [P] Create `examples/config/token-exchange-cel-opa.yaml` and its policy files under `examples/config/opa/token-exchange-cel-opa/`, from Journey 1 (CFG-004; configuration.yaml). The Rego policy allows approvals and checks governance data, without a repeated gateway check.
- [ ] T010 [P] Create `examples/config/impersonation-cel-opa.yaml` and its policy files under `examples/config/opa/impersonation-cel-opa/`, from Journey 3 (CFG-004; configuration.yaml).
- [ ] T011 Reference both examples in `examples/config/README.md`, and state that the CEL expression must be explicit (CFG-004; FR-012). Depends on T009 and T010.
- [ ] T012 Check the `helm` section of `contracts/configuration.yaml` against `values.schema.json`, `values.yaml` and `templates/configmap.yaml` in `charts/agentic-identity-broker/` (CFG-003; Principle VII). T051 and T052 implement it.

### Phase 2c: API Design [MANDATORY]

- [ ] T013 Apply `contracts/openapi-enduser-delta.yaml` to `api/enduser/openapi.yaml`: version 3.2.1 and descriptions only (API-001, API-002; approval item API-DOC). Include the "`type: cel` only" text of the delegation-check 403. Run `just openapi-validate`. If the base branch uses 3.2.1, take the next patch version. The Admin API does not change. Depends on T006.

### Phase 2d: PostgreSQL Schema Design [MANDATORY]

- [ ] T014 Confirm that no file in `migrations/` and no repository in `internal/adapters/storage/postgres/` needs a change (Principle IX; data-model.md).

### Phase 2e: Frontend/Design System Review

Not applicable. The feature has no user interface.

### Phase 2f: E2E Acceptance Test Design [MANDATORY]

All scenarios go into `tests/e2e/cel_opa_policy_test.go`: one `Describe("Combined CEL and OPA policy")`, one `Context` for each user
story, one `It()` for each scenario with the text from the [scenario mapping](plan.md#end-to-end-e2e-acceptance-tests),
and a comment with the scenario number. The tasks T017 to T021 change the same file, so do them in order.

- [ ] T015 Review Journeys 1 to 4 in spec.md against `contracts/outcomes.md`, `contracts/configuration.yaml` and `api/enduser/openapi.yaml` (Principle XIV). Correct only a contradiction, and tell the user about it. Depends on T013.
- [ ] T016 Extend the test support: a `CELOPA` rule constructor in `tests/e2e/fixtures/impersonation_rules.go`, `cel+opa` authorization in `tests/e2e/opa_token_exchange_harness_test.go`, and an OPA evaluation count for both harnesses from the existing evaluation metric (SC-004). Do not add a production API for tests.
- [ ] T017 Write Scenarios 1.1 to 1.5 in `tests/e2e/cel_opa_policy_test.go` (User Story 1). In 1.2, also use an unregistered resource, which must return the CEL denial and not `invalid_target`. In 1.3, compare the full responses with and without a grant. Depends on T016.
- [ ] T018 Write Scenarios 2.1 to 2.4 in `tests/e2e/cel_opa_policy_test.go` (User Story 2). In 2.4, deny create and sync by each stage and assert that no approval exists. Depends on T017.
- [ ] T019 Write Scenarios 3.1 to 3.6 in `tests/e2e/cel_opa_policy_test.go` (User Story 3). In 3.4, cover the unsigned subject and each role without an audience. Depends on T018.
- [ ] T020 Write Scenarios 4.1 to 4.3 in `tests/e2e/cel_opa_policy_test.go` (User Story 4), at both policy points. In 4.3, include a request with two rules without a match: CEL rejects rule 1, OPA denies rule 2, and the record names rule 1 and `cel` without a policy revision. Depends on T019.
- [ ] T021 Write Scenarios 5.1 to 5.5 in `tests/e2e/cel_opa_policy_test.go` (User Story 5), at both policy points. In 5.3, assert that the message lists the three values. Depends on T020.
- [ ] T022 Run `ginkgo -v --label-filter="!performance && !docker" --focus="Combined CEL and OPA policy" ./tests/e2e/` after `just web-build` and `just postgres-prefetch`, and check that new behavior in `tests/e2e/cel_opa_policy_test.go` fails for the expected reason (Principle XIII). Scenarios 5.2 and 5.5 can pass. Do not use pending or skip markers. Depends on T021.

### Phase 2g: Observability Design

Not applicable. No log event, span, metric, attribute or value is added (research.md R8). T044 and
T045 cover the existing audit attributes.

**Checkpoint**: Glossary, examples, API text and all 23 acceptance tests exist. No feature code exists.

---

## Phase 2.5: Foundational Infrastructure

- [ ] T023 Add table tests for `cel+opa` in `internal/ports/config_test.go`, then add `AuthorizationTypeCELOPA` and include it in `UsesCEL()` and `UsesOPA()` in `internal/ports/config.go` (FR-001, FR-013; data-model.md, Authorization Type). Do not extend the `oneof` tag yet: each policy point keeps rejecting the value until its story is complete. Depends on T022.

**Checkpoint**: Both policy points still reject `cel+opa`, so no partial policy can run.

---

## Phase 3: User Story 1 - Add OPA to token exchange and keep the CEL rules (Priority: P1) 🎯 MVP

**Goal**: Token exchange runs CEL before resource resolution and OPA after it, and both must allow.

**Independent Test**: Change a CEL configuration to `cel+opa`, add an OPA policy, and send exchanges that each stage allows and denies (Scenarios 1.1 to 1.5).

### Tests for User Story 1

- [ ] T024 [P] [US1] Add `cel+opa` cases to `internal/domain/tokenexchange/authorization_config_test.go`: a missing, empty or whitespace-only expression, no or two policy sources, values outside the timeout ranges, and a valid configuration (FR-012, CFG-001). Assert the field name, and that the message contains no expression.
- [ ] T025 [P] [US1] Add stage tests to `internal/domain/tokenexchange/caller_policy_test.go`: `NewCallerPolicy` rejects a policy without a stage, the order is fixed, the first error stops, and the record of the last stage is returned (FR-002, FR-003; data-model.md, Policy decision record).
- [ ] T026 [P] [US1] Add the 3×3 matrix of allow, deny and fault for exchange to `internal/domain/tokenexchange/grant_resolver_opa_test.go` (SC-003, SC-004). Also cover: no lookup after a CEL rejection, `invalid_target` with engine `cel`, held failures, unchanged OPA input without a CEL result, and agent-subject denials of each stage (FR-004, FR-006, FR-008, FR-015).
- [ ] T027 [P] [US1] Add a test to `internal/domain/tokenexchange/caller_policy_fault_test.go` that a service with type `cel+opa` and no wired policy still applies CEL and then fails closed (FR-003; research.md R4).
- [ ] T028 [P] [US1] Add tests to `internal/app/opa_startup_test.go` that `cel+opa` at token exchange builds the OPA engine, gates readiness and closes the engine at shutdown (FR-014).

### Implementation for User Story 1

- [ ] T029 [US1] Accept `cel+opa` in `ValidateAuthorization` in `internal/domain/tokenexchange/service.go` with the required blocks of data-model.md, Authorization Type, and list the three values in the type error (FR-012, FR-013). Extend the `oneof` tag of `AuthorizationConfig.Type` in `internal/ports/config.go`. Depends on T024.
- [ ] T030 [US1] Run both stages for `cel+opa` in `internal/domain/tokenexchange/grant_resolver.go`, and select both stages for an unwired service in `service.go` (FR-002, FR-003, FR-006). The OPA stage overwrites the record of the CEL stage. Depends on T025, T026, T027 and T029.
- [ ] T031 [US1] Select both stages from the type in `internal/app/builder.go` (FR-014). Keep one lifecycle registration for the OPA engine. Depends on T028 and T030.
- [ ] T032 [US1] Make Scenarios 1.1 to 1.5 pass in `tests/e2e/cel_opa_policy_test.go`, and run the existing token-exchange suites without changed expectations (SC-002, SC-007). Depends on T031.

**Checkpoint**: The migration of token exchange works. Do not release before User Story 2 is verified, because one setting controls all four operations.

---

## Phase 4: User Story 2 - Apply both stages at every caller-policy endpoint (Priority: P1)

**Goal**: The delegation check, approval create and approval sync apply both stages with existing responses.

**Independent Test**: With one `cel+opa` configuration, call the three endpoints with callers that each stage allows and denies (Scenarios 2.1 to 2.4).

### Tests for User Story 2

- [ ] T033 [P] [US2] Add the 3×3 matrix for the delegation check to `internal/domain/tokenexchange/evaluation_opa_test.go`: a CEL rejection is `403 forbidden`, an OPA denial is the `client_policy_denied` decision, a CEL fault is `500` and an OPA fault is `503` (FR-007). Include agent subjects (FR-008).
- [ ] T034 [P] [US2] Add the 3×3 matrix for approval create and sync to `internal/domain/tokenexchange/approval_authorizer_test.go`: a denial is `401`, a fault is `503`, and the record names the last engine (FR-005, FR-007, FR-015). Assert that approval consume runs no stage.

### Implementation for User Story 2

- [ ] T035 [US2] Make T033 and T034 pass in `internal/domain/tokenexchange/evaluation.go` and `approval_authorizer.go` (FR-005, FR-007). The two-stage policy of T030 should be sufficient. Change these files only for a failing test, and add no comparison with the configured type. Depends on T030, T033 and T034.
- [ ] T036 [US2] Make Scenarios 2.1 to 2.4 pass in `tests/e2e/cel_opa_policy_test.go`. Depends on T031 and T035.

**Checkpoint**: All four caller-policy operations apply both stages.

---

## Phase 5: User Story 3 - Combine both engines in an impersonation rule (Priority: P1)

**Goal**: A rule matches only if its CEL predicate and its OPA decision allow. The CEL predicate keeps its startup checks and bindings.

**Independent Test**: Configure two ordered rules, the first with `cel+opa`, and send requests that each stage allows and denies (Scenarios 3.1 to 3.6).

### Tests for User Story 3

- [ ] T037 [P] [US3] Add `cel+opa` cases to `internal/domain/impersonation/rule_test.go`: a missing, empty or whitespace-only expression, a missing shared engine, values outside the ranges, and the startup checks for an unsigned subject and for each role without an audience (FR-010, FR-012; configuration.yaml, `startup_errors`). A reference that exists only in Rego must not satisfy a check.
- [ ] T038 [P] [US3] Add tests to `internal/domain/impersonation/opa_security_test.go` that `bindsSubjectField` for `sub` and `email` follows only the CEL predicate, that an unsigned agent `sub` without a CEL binding stays `human`, and that an unbound email is not issued (FR-010, SR-004).
- [ ] T039 [P] [US3] Add the 3×3 matrix and mixed `cel`, `cel+opa` and `opa` rules to `internal/domain/impersonation/opa_mixed_rules_test.go` (FR-009, FR-011, SC-003, SC-004). Assert that a rejection continues, a fault ends the request, no OPA decision follows a CEL rejection of the rule, all OPA stages use one revision, and a request without an admitted revision fails before the first rule.

### Implementation for User Story 3

- [ ] T040 [US3] Add `celOPAAuthorization` to `internal/domain/impersonation/authorizer.go` (internal-contracts.md section 3; data-model.md, Rule authorization). It runs CEL, then OPA, delegates `bindsSubjectField` only to CEL, and returns the last engine; it returns a revision only if the OPA stage ran (FR-002, FR-003, FR-010, FR-015). Depends on T038 and T039.
- [ ] T041 [US3] Accept `cel+opa` in `ValidateAuthorization`, and compile the predicate and the OPA reference independently in `compileRule`, in `internal/domain/impersonation/rule.go` (FR-010 to FR-013). The existing binding checks must run for the predicate. List the three values in the type error. Depends on T037 and T040.
- [ ] T042 [US3] Add cases to `internal/config/impersonation_validator_test.go`, then make `internal/config/validator.go` count `cel+opa` rules as OPA rules and require their expression (FR-011, FR-012). Depends on T041.
- [ ] T043 [US3] Make Scenarios 3.1 to 3.6 pass in `tests/e2e/cel_opa_policy_test.go`, and run the existing impersonation suites without changed expectations (SC-007). Depends on T042.

**Checkpoint**: Both policy points support `cel+opa`.

---

## Phase 6: User Story 4 - Fail closed and show which stage decided (Priority: P1)

**Goal**: A fault never grants access, and the audit record names the responsible engine.

**Independent Test**: Cause a fault in each stage and inspect the response and the audit record (Scenarios 4.1 to 4.3).

### Tests for User Story 4

- [ ] T044 [P] [US4] Add fault cases for `cel+opa` rules to `internal/domain/impersonation/opa_failure_test.go`: a CEL runtime error and timeout, an undefined, malformed, failing and slow OPA decision, and a malformed query (FR-003, FR-009; outcomes.md). For several rules without a match, assert that engine and revision belong to the first rule whose failure has the returned code (FR-015).
- [ ] T045 [P] [US4] Add cases to `internal/adapters/http/enduser/policy_audit_test.go` and `oauth2_token_test.go`: the engine and revision attributes for each row of the decision table in outcomes.md, and no claims, expression or policy content in the records (FR-015, SR-003, SC-005).

### Implementation for User Story 4

- [ ] T046 [US4] Make T044, T045 and Scenarios 4.1 to 4.3 pass (`tests/e2e/cel_opa_policy_test.go`). Correct only failures in `internal/domain/impersonation/service.go` and `internal/domain/tokenexchange/`. Do not change the selection of the recorded rule in `resultForCode` (Clarifications; FR-015). Depends on T036, T043, T044 and T045.

**Checkpoint**: Every combination of stage results has a verified response and audit record.

---

## Phase 7: User Story 5 - Reject incomplete configuration at startup (Priority: P2)

**Goal**: An incomplete combined policy never starts, from any configuration source or from Helm.

**Independent Test**: Start the broker with each invalid combination and inspect the error (Scenarios 5.1 to 5.5).

### Tests for User Story 5

- [ ] T047 [P] [US5] Add tests to `internal/config/token_exchange_opa_test.go` and `cmd/agentic-identity-broker/token_exchange_opa_test.go` that load `cel+opa` from file, environment and flag, and cover every token-exchange row of `startup_errors` in configuration.yaml (CFG-002, FR-012, FR-013).
- [ ] T048 [P] [US5] Add cases to `tests/integration/helm_chart_test.go`: both policy points render both blocks, a missing expression or policy source fails the schema, no default `"true"` appears for `cel+opa`, and `cel` and `opa` output is unchanged (CFG-003).
- [ ] T049 [P] [US5] Add cases to `internal/adapters/policy/opa/examples_test.go` that the policies of T009 and T010 compile and decide as documented (CFG-004).

### Implementation for User Story 5

- [ ] T050 [US5] Correct each gap that T047 finds in `internal/config/validator.go` and `internal/config/loader.go` (FR-012, FR-013, CFG-002). Depends on T047.
- [ ] T051 [US5] Extend `charts/agentic-identity-broker/values.schema.json` for both policy points: the token-exchange value with its required settings, and a third `oneOf` branch for rules (CFG-003). Depends on T048.
- [ ] T052 [US5] Render both blocks for `cel+opa` in `charts/agentic-identity-broker/templates/configmap.yaml`, without a default expression, and update the comments in `values.yaml` and the chart `README.md` (CFG-003). State that values carried over from an older chart version can contain an explicit `cel.expression: "true"`, which is then a valid CEL stage that allows every caller. Depends on T051.
- [ ] T053 [US5] Make Scenarios 5.1 to 5.5 pass in `tests/e2e/cel_opa_policy_test.go`, and run `just helm-lint` and `just test-integration`. Depends on T046, T049, T050 and T052.

**Checkpoint**: All 23 scenarios pass.

---

## 🔒 Phase N: Constitution Compliance Verification [MANDATORY COMPLIANCE SECTION]

### User Documentation

- [ ] T054 [P] Document the type, the order, the stage responses, the migration from `cel` through `cel+opa` to `opa`, permanent use, and the sum of both timeouts in `docs/configuration.md` (FR-016). State that a rule that changes from `opa` to `cel+opa` gets the CEL startup checks.
- [ ] T055 [P] Update `docs/reference/token-exchange.md` with both policy points and the audit attributes, including which rule the record describes when no impersonation rule matches (FR-015, FR-016).
- [ ] T056 [P] Update the text by policy type in `docs/api/authzen-evaluation.md`, `docs/api/approval-endpoints.md` and `docs/api/enduser-api.md` (API-002).

### Design Phase Verification [MANDATORY]

- [ ] T057 Verify that every task traces to a requirement, a scenario or a binding constraint, and that no unrelated change is in the branch diff against `speckit/issue-458` (Feature Scope).
- [ ] T058 Verify the glossary in `ARCHITECTURE.md`, both files in `examples/config/` and their README entries (Principles V and VII).
- [ ] T059 Verify that `api/enduser/openapi.yaml` agrees with the confirmed delta and the implementation, and run `just openapi-validate` and `just openapi-routes` (Principles IV and X). Name the confirmation of 2026-12-23 in the pull request, if one is requested.
- [ ] T060 Verify that no file in `migrations/` changed (Principle IX).
- [ ] T061 Verify that the journeys in spec.md still agree with the implementation (Principle XIV).

### Implementation Phase Verification [MANDATORY]

- [ ] T062 Verify that no comparison with a configured type string remains outside the helpers, with a search for `"cel"` and `"opa"` in `internal/` and `cmd/` (research.md R4).
- [ ] T063 Verify Principles I and III in `internal/domain/tokenexchange/` and `internal/domain/impersonation/`: no fallback, no optional bypass, no custom cryptography, and no wider unsigned-subject exception (SR-001 to SR-004).
- [ ] T064 Verify Principles VI and XII: the stage order and bindings are in the domain, and `internal/app/builder.go` does the wiring.
- [ ] T065 Verify the review checklists in `coding-standards/LOGGING.md` and `coding-standards/OPENTELEMETRY.md`, without new lint suppressions (Principle XV). Run `just telemetry-doc`, and commit `docs/reference/telemetry.md` if it changed.
- [ ] T066 Verify that `adrs/20261223-081718-cel-opa-policy-type.md` and `ARCHITECTURE.md` agree with the code (Principle II).
- [ ] T067 Verify that the Helm chart, `docs/configuration.md` and `contracts/configuration.yaml` agree (Principle VII).
- [ ] T068 Verify in `tests/e2e/cel_opa_policy_test.go` that each scenario has exactly one `It()` with a scenario comment, in `Describe`, `Context`, `It` structure, without pending or skip markers, and that expectations changed only minimally during implementation (Principles VIII and XIII).
- [ ] T069 Do the manual walkthrough in [quickstart.md](quickstart.md), and report each step that was not done.
- [ ] T070 Run the full gate `just verify` as `CONTRIBUTING.md` requires, and report each suite that could not run (SC-007). Depends on all other tasks.

Frontend verification is not applicable.

---

## Dependencies & Execution Order

```text
Phase 0 (T001-T005) → Phase 1 (T006) → Phase 2 (T007-T022) → Phase 2.5 (T023)
                                                                  ├→ US1 (T024-T032) → US2 (T033-T036) ─┐
                                                                  └→ US3 (T037-T043) ───────────────────┴→ US4 (T044-T046) → US5 (T047-T053) → Phase N
```

- **US1 and US3** are independent. They share only `internal/ports/config.go` and the E2E file.
- **US2** uses the two-stage resolver of US1.
- **US4** verifies faults and audit records at both policy points, so it needs US2 and US3.
- **US5** needs both policy points. Its Helm tasks (T048, T051, T052) can start after Phase 2.
- In each story, tests come before implementation.

## Parallel Examples

| Phase | Tasks that can run together |
| --- | --- |
| Phase 2 | T007, T008, T009, T010 |
| US1 | T024, T025, T026, T027, T028 |
| US2 | T033, T034 |
| US3 | T037, T038, T039 |
| US4 | T044, T045 |
| US5 | T047, T048, T049 |
| Phase N | T054, T055, T056 |

After T023, one developer can take US1 and US2 while another takes US3.

## Implementation Strategy

1. **Refactoring**: Complete Phase 0 in separate commits with green suites.
2. **Design**: Complete Phases 1, 2 and 2.5. Both policy points still reject `cel+opa`.
3. **MVP**: Complete US1 and validate it. Then complete US2 before any release, because the same setting also controls the delegation check and the approvals.
4. **Impersonation**: Complete US3.
5. **Hardening**: Complete US4 and US5, then Phase N.

## Notes

- Use one commit for each task or logical group, and follow the repository's sign-off rule.
- Regenerate `docs/reference/telemetry.md` with every Go change under `internal/` or `cmd/` that changes it.
- If T035, T046 or T050 needs no production change, record that in the task result. Do not invent a change.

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

## Phase 1: Setup

- [X] T001 Fetch `speckit/issue-458` and merge it into `claude/charming-turing-aiwsm1` if it has new commits. Then compare the superseded decisions in `adrs/20261223-081718-cel-opa-policy-type.md` and the version in `api/enduser/openapi.yaml` with the merged state (research.md R7 and R9; Principle II).

---

## Phase 0: Pre-implementation Refactoring

**Purpose**: Prepare the authorization path without a behavior change. Do it after Phase 1, and commit it separately, before all feature commits.

- [X] T002 Add the constants `AuthorizationTypeCEL` and `AuthorizationTypeOPA` and the helpers `UsesCEL()` and `UsesOPA()` for both authorization configuration types in `internal/ports/config.go`, with tests in `internal/ports/config_test.go` (FR-001; internal-contracts.md section 1; data-model.md `AuthorizationConfig.Type` and data-model.md `ImpersonationAuthorizationConfig.Type`). The empty type uses CEL only for token exchange. Do not add `cel+opa` yet. Depends on T001.
- [X] T003 Replace every comparison with a *configured* type by the helpers or constants in `internal/config/validator.go`, `internal/app/builder.go`, `internal/domain/tokenexchange/service.go`, `internal/domain/tokenexchange/caller_policy.go` and `internal/domain/impersonation/rule.go` (research.md R4). Do not change comparisons with a *recorded* engine, such as `PolicyDecision().Engine == "opa"`. Depends on T002.
- [X] T004 Replace the `CallerPolicy` interface and `PostResolution()` in `internal/domain/tokenexchange/caller_policy.go` with the two-stage `CallerPolicy` value, `CallerPolicyStage` and `NewCallerPolicy` (research.md R1; internal-contracts.md section 2; data-model.md `CallerPolicy.beforeResolution` and data-model.md `CallerPolicy.afterResolution`). Keep the record per data-model.md `PolicyDecisionRecord.Engine`, data-model.md `PolicyDecisionRecord.PolicyLabel` and data-model.md `PolicyDecisionRecord.PolicyAdmissionID`. Update `grant_resolver.go`, `approval_authorizer.go`, `service.go` and `policy_input.go` in that directory, `internal/app/builder.go`, and the affected tests. `NewCallerPolicy` takes the authorization configuration and both named stages, and rejects a missing or surplus stage; test this for `cel` and `opa` first. `cel` sets only the first stage, `opa` only the second. Change only construction in existing tests, not expectations. Depends on T003.
- [X] T005 Make `authorization.evaluate` return an `authorizationDecision` with result, engine and revision in `internal/domain/impersonation/authorizer.go` and `cel.go`, and record it after the call in `evaluateRule` of `service.go` (research.md R3; internal-contracts.md section 3). The decision is complete also with an error, so an OPA fault and a malformed query keep the engine and revision that they record today. Depends on T003.
- [X] T006 Run `just check`, `just test` and `just test-e2e-backend`, run `just telemetry-doc`, and commit the refactoring on its own (SC-007). Existing outcomes, audit records and telemetry must not change. Depends on T004 and T005.

**Checkpoint**: No behavior change; one or more separate commits.

---

## 🔒 Phase 2: Design Preconditions (Blocking Prerequisites) [MANDATORY]

**Purpose**: Complete domain, configuration, API, database, concrete spec-journey, and E2E
design before implementation

**⚠️ CRITICAL**: No code implementation can begin until this entire phase is complete

**🔒 CONSTITUTION REQUIREMENT**: This phase maps directly to the constitution PRECONDITIONS checklist. All sub-phases (2a-2f) MUST be included in every tasks.md, though specific task details should be adapted to the feature. Phase 2g MUST also be included when the feature adds or changes log events, spans, or metric instruments.

### Phase 2a: Domain Model & Glossary [MANDATORY]

**Constitution Reference**: Principles II (Architecture Documentation), V (Domain-Driven Design & Glossary Management)

**Required Tasks**:
- [X] T007 Identify all entities, aggregates, and value objects for this feature. Confirm that `data-model.md` lists them: two value objects, and no entity or aggregate.
- [X] T008 Document domain model (entities, aggregates, value objects, domain events). The model is in `data-model.md`; there is no domain event. Correct it if T001 changes the base.
- [X] T009 [P] Add *Combined Policy*, *Policy Point* and *Policy Stage* to the glossary in `ARCHITECTURE.md`, and update the terms listed in data-model.md, Glossary changes. Update the token-exchange and impersonation flow text, including "Each rule selects exactly one engine"; keep "OPA rule" for type `opa`. In section 10, add a row for `adrs/20261223-081718-cel-opa-policy-type.md`, mark the ADRs that it partly supersedes, and link it from the caller-policy and impersonation sections (Principles II and V).
- [X] T010 [P] Change and add the rows that data-model.md, Glossary changes, names for `AGENTS.md`, and check that its ADR index entry agrees with `adrs/20261223-081718-cel-opa-policy-type.md` (Principles II and V).
- [X] T011 Document invariants and consistency rules for key aggregates. The invariants are in `data-model.md`; check them against FR-002, FR-003 and FR-010.

**Checkpoint**: Domain model complete and documented

### Phase 2b: Configuration Design [MANDATORY]

**Constitution Reference**: Principle VII (Configuration-Driven Design)

**Required Tasks**:
- [X] T012 Identify all configuration parameters needed for this feature. Confirm that `contracts/configuration.yaml` covers both settings and that no key is added (CFG-001).
- [X] T013 Create example YAML showing all new config options with defaults. Take the `valid_example` blocks of `contracts/configuration.yaml` as the source for T014 and T015.
- [X] T014 [P] Create `examples/config/token-exchange-cel-opa.yaml` and its policy files under `examples/config/opa/token-exchange-cel-opa/`, from Journey 1 (CFG-004; configuration.yaml). The Rego policy allows approvals and checks governance data, without a repeated gateway check.
- [X] T015 [P] Create `examples/config/impersonation-cel-opa.yaml` and its policy files under `examples/config/opa/impersonation-cel-opa/`, from Journey 3 (CFG-004; configuration.yaml).
- [X] T016 Reference both examples in `examples/config/README.md`, and state that the CEL expression must be explicit (CFG-004; FR-012). Depends on T014 and T015.
- [X] T017 Check the `helm` section of `contracts/configuration.yaml` against `values.schema.json`, `values.yaml` and `templates/configmap.yaml` in `charts/agentic-identity-broker/` (CFG-003; Principle VII). T076 and T077 implement it.

**Checkpoint**: Configuration requirements designed with YAML examples and the applicable deployment contract documented

### Phase 2c: API Design [MANDATORY]

**Constitution Reference**: Principles IV (API Documentation & OpenAPI Transparency), X (API-First Development)

**Required Tasks**:
- [X] T018 Apply `contracts/openapi-enduser-delta.yaml` to `api/enduser/openapi.yaml`: version 3.3.1 and descriptions only (API-001, API-002; approval item API-DOC). Include the "`type: cel` only" text of the delegation-check 403. Run `just openapi-validate`. If the base branch uses 3.3.1, take the next patch version. Add an End-User API 3.3.1 paragraph to `ARCHITECTURE.md` after the 3.2.0 entry. It states that only descriptions changed, for the type `cel+opa` (Principle IV). The Admin API does not change. Depends on T001.
- [X] T019 [P] Get user/stakeholder confirmation for end-user API design. Confirmed by the user on 2026-12-23 (API-DOC, API-CFG). Get a new confirmation if T018 deviates.
- [X] T020 [P] Design admin API in `/api/admin/openapi.yaml` if applicable (per Constitution Principle IV). Not applicable: the Admin API does not change.
- [X] T021 [P] Get user/stakeholder confirmation for admin API design (if applicable). Not applicable: the Admin API does not change.

**Checkpoint**: APIs designed and confirmed by user/stakeholder

### Phase 2d: PostgreSQL Schema Design [MANDATORY]

**Constitution Reference**: Principle IX (Persistence Pattern Consistency & Database Migration Management)

Read `adrs/20261204-150000-postgres-only-storage.md` for the backend and test requirements.

**Required Tasks**:
- [X] T022 Confirm that no file in `migrations/` and no repository in `internal/adapters/storage/postgres/` needs a change (Principle IX; data-model.md).
- [X] T023 If the schema changes, create `[NNN]_[description].up.sql` and `.down.sql` files in `migrations/`. Not applicable: no schema, migration or repository changes.
- [X] T024 [P] Document all schema changes (tables, indexes, constraints). Not applicable: no schema, migration or repository changes.

**Checkpoint**: PostgreSQL schema and migration plan documented, or no schema change required

### Phase 2e: Frontend/Design System Review [MANDATORY IF FRONTEND]

**Constitution Reference**: Principle XI (Design System Compliance & Consistency)

**Required Tasks** (if feature includes frontend components):
- [X] T025 Review [web/src/design-system/docs/INDEX.md](../../web/src/design-system/docs/INDEX.md) for component selection. Not applicable: the feature has no user interface.
- [X] T026 [P] Identify which design system components to use (consult DECISION_TREES.md). Not applicable: the feature has no user interface.
- [X] T027 [P] Identify universal components that should be added to design system. Not applicable: the feature has no user interface.
- [X] T028 Document semantic token usage (trust-deep, success-primary, neutral-*). Not applicable: the feature has no user interface.

**Checkpoint**: Design system usage planned (if applicable)

### Phase 2f: E2E Acceptance Test Design [MANDATORY]

All scenarios go into `tests/e2e/cel_opa_policy_test.go`: one `Describe("Combined CEL and OPA policy")`, one `Context` for each user
story, one `It()` for each scenario with the text from the [scenario mapping](plan.md#end-to-end-e2e-acceptance-tests),
and a comment with the scenario number. The tasks T031 to T035 change the same file, so do them in order.

**Constitution Reference**: Principles XIII (End-to-End Acceptance Testing & Spec Traceability),
XIV (Specification by Example & Reviewable Journeys)

**Required Tasks**:
- [X] T029 Extend the test support: a `CELOPA` rule constructor in `tests/e2e/fixtures/impersonation_rules.go`, `cel+opa` authorization in `tests/e2e/opa_token_exchange_harness_test.go`, and an OPA evaluation count for both harnesses from the existing evaluation spans (SC-004). Use the literal value `"cel+opa"`, because the constant does not exist before T048. Do not add a production API for tests.
- [X] T030 Review Journeys 1 to 4 in spec.md against `contracts/outcomes.md`, `contracts/configuration.yaml` and `api/enduser/openapi.yaml` (Principle XIV). Correct only a contradiction, and tell the user about it. Depends on T018.
- [X] T031 Write Scenarios 1.1 to 1.5 in `tests/e2e/cel_opa_policy_test.go` (User Story 1). In 1.2, also use an unregistered resource, which must return the CEL denial and not `invalid_target` (SR-002). In 1.3, compare the full responses with and without a grant (SR-002). In 1.5, keep the CEL expression unchanged (SC-001). Depends on T029.
- [X] T032 Write Scenarios 2.1 to 2.4 in `tests/e2e/cel_opa_policy_test.go` (User Story 2). In 2.4, deny create and sync by each stage and assert that no approval exists. Depends on T031.
- [X] T033 Write Scenarios 3.1 to 3.6 in `tests/e2e/cel_opa_policy_test.go` (User Story 3). In 3.4, cover the unsigned subject and each role without an audience. Depends on T032.
- [X] T034 Write Scenarios 4.1 to 4.3 in `tests/e2e/cel_opa_policy_test.go` (User Story 4), at both policy points. In 4.3, include a request with two rules without a match: CEL rejects rule 1, OPA denies rule 2, and the record names rule 1 and `cel` without a policy revision. Depends on T033.
- [X] T035 Write Scenarios 5.1 to 5.5 in `tests/e2e/cel_opa_policy_test.go` (User Story 5), at both policy points. In 5.3, assert that the message lists the three values. In each failing case, assert that the broker serves no request (SC-006). Depends on T034.
- [X] T036 Map each acceptance scenario from spec.md to one `It()` block in E2E tests. Use the [scenario mapping](plan.md#end-to-end-e2e-acceptance-tests) for all 23 scenarios.
- [X] T037 Use Ginkgo/Gomega framework following patterns in `tests/e2e/README.md`. Applies to `tests/e2e/cel_opa_policy_test.go`.
- [X] T038 Organize tests hierarchically: `Describe` (feature) → `Context` (preconditions) → `It` (scenario). Applies to `tests/e2e/cel_opa_policy_test.go`.
- [X] T039 Add comment references to spec scenarios in E2E test files. Applies to `tests/e2e/cel_opa_policy_test.go`.
- [X] T040 Run `ginkgo -v --label-filter="!performance && !docker" --focus="Combined CEL and OPA policy" ./tests/e2e/` after `just web-build` and `just postgres-prefetch`, and check that new behavior in `tests/e2e/cel_opa_policy_test.go` fails for the expected reason (Principle XIII). Scenarios 5.2 and 5.5 can pass. Do not use pending or skip markers. Depends on T035.
- [X] T041 [IF FRONTEND] Add/amend Playwright E2E tests in `tests/e2e/frontend/` for all UI scenarios. Not applicable: the feature has no user interface.
- [X] T042 [IF FRONTEND] Use existing page objects in `tests/e2e/pages/` and Playwright harness. Not applicable: the feature has no user interface.
- [X] T043 [IF FRONTEND] Verify frontend Playwright tests capture screenshots to `tests/e2e/screenshots/` using descriptive filenames for each meaningful UI state. Not applicable: the feature has no user interface.

**Checkpoint**: Concrete spec journeys reviewed against scenarios and applicable configuration,
HTTP, Wireloom UI, and JWT examples; E2E tests written before implementation and, where they run
locally, seen failing semantically (container-backed suites without a local runtime first run in CI);
frontend Playwright tests added/amended and screenshots configured (if applicable)

### Phase 2g: Observability Design [MANDATORY IF TELEMETRY]

**Constitution Reference**: Principle XV (Binding Coding Standards)

**Required Tasks** (if the feature adds or changes log events, spans, or metric instruments):
- [X] T044 Read `coding-standards/LOGGING.md` and `coding-standards/OPENTELEMETRY.md`, then list the log events (`event` identifiers), spans, span attributes, and metric instruments the feature adds or changes. Document each span attribute family and its value set in the feature's reference document or observability contract (`OPENTELEMETRY.md` section 4.2). Not applicable: no log event, span, metric, attribute or value is added (research.md R8).
- [X] T045 [P] List each new metric instrument in `specs/[###-feature-name]/contracts/observability.md` with its name, kind, unit, scope, attribute value sets, and when it changes (`OPENTELEMETRY.md` section 5.4). Not applicable: no log event, span, metric, attribute or value is added (research.md R8).
- [X] T046 [P] Add each new span attribute namespace to the table in `OPENTELEMETRY.md` section 4.1, and state that change to the standard and its rationale in the PR description (Principle XV). Not applicable: no log event, span, metric, attribute or value is added (research.md R8).
- [X] T047 Identify each credential-handling path and each logged or span principal that needs a safety test (`LOGGING.md` section 9, `OPENTELEMETRY.md` section 7). Not applicable: no log event, span, metric, attribute or value is added (research.md R8).

**Checkpoint**: Observability design is listed against the binding coding standards, and each new
instrument has an observability contract entry (if applicable)

---

## Phase 2.5: Foundational Infrastructure

- [X] T048 Add table tests for `cel+opa` in `internal/ports/config_test.go`, then add `AuthorizationTypeCELOPA` and include it in `UsesCEL()` and `UsesOPA()` in `internal/ports/config.go` (FR-001, FR-013; data-model.md `AuthorizationConfig.Type` and data-model.md `ImpersonationAuthorizationConfig.Type`). Do not extend the `oneof` tag yet: each policy point keeps rejecting the value until its story is complete. Depends on T040.

**Checkpoint**: Both policy points still reject `cel+opa`, so no partial policy can run.

---

## Phase 3: User Story 1 - Add OPA to token exchange and keep the CEL rules (Priority: P1) 🎯 MVP

**Goal**: Token exchange runs CEL before resource resolution and OPA after it, and both must allow.

**Independent Test**: Change a CEL configuration to `cel+opa`, add an OPA policy, and send exchanges that each stage allows and denies (Scenarios 1.1 to 1.5).

### Tests for User Story 1

- [X] T049 [P] [US1] Add `cel+opa` cases to `internal/domain/tokenexchange/authorization_config_test.go`: a missing, empty or whitespace-only expression, no or two policy sources, values outside the timeout ranges, and a valid configuration (FR-012, CFG-001). Assert the field name, and that the message contains no expression. Assert that type `cel` still accepts the timeout values that it accepts today.
- [X] T050 [P] [US1] Add stage tests to `internal/domain/tokenexchange/caller_policy_test.go`: `NewCallerPolicy` rejects type `cel+opa` without the CEL stage or without the OPA stage, the order is fixed, the first error stops, and the record of the last stage is returned (FR-002, FR-003; data-model.md, Policy decision record).
- [X] T051 [P] [US1] Add the 3×3 matrix of allow, deny and fault for exchange to `internal/domain/tokenexchange/grant_resolver_opa_test.go` (SC-003, SC-004). Also cover: no lookup after a CEL rejection, `invalid_target` with engine `cel`, held failures, unchanged OPA input without a CEL result, and agent-subject denials of each stage (FR-004, FR-006, FR-008, FR-015).
- [X] T052 [P] [US1] Add a test to `internal/domain/tokenexchange/caller_policy_fault_test.go` that a service with type `cel+opa` and no wired policy still applies CEL and then fails closed (FR-003; research.md R4).
- [X] T053 [P] [US1] Add tests to `internal/app/opa_startup_test.go` that `cel+opa` at token exchange builds the OPA engine, gates readiness and closes the engine at shutdown (FR-014).

### Implementation for User Story 1

- [X] T054 [US1] Accept `cel+opa` in `ValidateAuthorization` in `internal/domain/tokenexchange/service.go` with the required blocks of data-model.md `AuthorizationConfig.Type`, and list the three values in the type error (FR-012, FR-013). Check the CEL timeout range in code for `cel+opa` only (CFG-001; configuration.yaml, `startup_errors`). Extend the `oneof` tag of `AuthorizationConfig.Type` in `internal/ports/config.go` as documentation; the `validate` struct tags are not executed. Depends on T049.
- [X] T055 [US1] Run both stages for `cel+opa` in `internal/domain/tokenexchange/grant_resolver.go`, and use `NewCallerPolicy` for an unwired service in `service.go` (FR-002, FR-003, FR-006). Set and run data-model.md `CallerPolicy.beforeResolution` and data-model.md `CallerPolicy.afterResolution`. The OPA stage overwrites the record of the CEL stage: data-model.md `PolicyDecisionRecord.Engine`, data-model.md `PolicyDecisionRecord.PolicyLabel` and data-model.md `PolicyDecisionRecord.PolicyAdmissionID`. Depends on T050, T051, T052 and T054. Result: no further production change; T003 and T004 already run the stages.
- [X] T056 [US1] Create the stages that the type uses in `internal/app/builder.go`, pass them to `NewCallerPolicy`, and stop the startup on its error (FR-014). Keep one lifecycle registration for the OPA engine. Depends on T053 and T055. Result: no further production change; T003 already creates the stages from `UsesCEL()` and `UsesOPA()`.
- [X] T057 [US1] Make Scenarios 1.1 to 1.5 pass in `tests/e2e/cel_opa_policy_test.go`, and run the existing token-exchange suites without changed expectations (SC-002, SC-007). Depends on T056.

**Checkpoint**: The migration of token exchange works. Do not release before User Story 2 is verified, because one setting controls all four operations.

---

## Phase 4: User Story 2 - Apply both stages at every caller-policy endpoint (Priority: P1)

**Goal**: The delegation check, approval create and approval sync apply both stages with existing responses.

**Independent Test**: With one `cel+opa` configuration, call the three endpoints with callers that each stage allows and denies (Scenarios 2.1 to 2.4).

### Tests for User Story 2

- [X] T058 [P] [US2] Add the 3×3 matrix for the delegation check to `internal/domain/tokenexchange/evaluation_opa_test.go`: a CEL rejection is `403 forbidden`, an OPA denial is the `client_policy_denied` decision, a CEL fault is `500` and an OPA fault is `503` (FR-007). Include agent subjects (FR-008).
- [X] T059 [P] [US2] Add the 3×3 matrix for approval create and sync to `internal/domain/tokenexchange/approval_authorizer_test.go`: a denial is `401`, a fault is `503`, and the record names the last engine (FR-005, FR-007, FR-015). Assert that approval consume runs no stage.

### Implementation for User Story 2

- [X] T060 [US2] Make T058 and T059 pass in `internal/domain/tokenexchange/evaluation.go` and `approval_authorizer.go` (FR-005, FR-007). The two-stage policy of T055 should be sufficient. Change these files only for a failing test, and add no comparison with the configured type. Depends on T055, T058 and T059. Result: no production change.
- [X] T061 [US2] Make Scenarios 2.1 to 2.4 pass in `tests/e2e/cel_opa_policy_test.go`. Depends on T056 and T060.

**Checkpoint**: All four caller-policy operations apply both stages.

---

## Phase 5: User Story 3 - Combine both engines in an impersonation rule (Priority: P1)

**Goal**: A rule matches only if its CEL predicate and its OPA decision allow. The CEL predicate keeps its startup checks and bindings.

**Independent Test**: Configure two ordered rules, the first with `cel+opa`, and send requests that each stage allows and denies (Scenarios 3.1 to 3.6).

### Tests for User Story 3

- [X] T062 [P] [US3] Add `cel+opa` cases to `internal/domain/impersonation/rule_test.go`: a missing, empty or whitespace-only expression, a missing shared engine, values outside the ranges, and the startup checks for an unsigned subject and for each role without an audience (FR-010, FR-012; configuration.yaml, `startup_errors`). A reference that exists only in Rego must not satisfy a check.
- [X] T063 [P] [US3] Add tests to `internal/domain/impersonation/opa_security_test.go` that `bindsSubjectField` for `sub` and `email` follows only the CEL predicate, that an unsigned agent `sub` without a CEL binding stays `human`, and that an unbound email is not issued (FR-010, SR-004). Assert that a rule with both parts and a false predicate makes no OPA decision (FR-003).
- [X] T064 [P] [US3] Add the 3×3 matrix and mixed `cel`, `cel+opa` and `opa` rules to `internal/domain/impersonation/opa_mixed_rules_test.go` (FR-009, FR-011, SC-003, SC-004). Assert that a rejection continues, a fault ends the request, no OPA decision follows a CEL rejection of the rule, all OPA stages use one revision, and a request without an admitted revision fails before the first rule.

### Implementation for User Story 3

- [X] T065 [US3] Add `celOPAAuthorization` to `internal/domain/impersonation/authorizer.go` (internal-contracts.md section 3; data-model.md `compiledRule.authz` and data-model.md `compiledRule.opa`). It runs CEL, then OPA, delegates `bindsSubjectField` only to CEL, and returns the last engine; it returns a revision only if the OPA stage was reached (FR-002, FR-003, FR-010, FR-015). Update `authorizationFor` in `rule.go`: a rule with both a predicate and an OPA reference returns `celOPAAuthorization`, never `opaAuthorization`. Complete this before T066 accepts the type. Depends on T063 and T064.
- [X] T066 [US3] Accept `cel+opa` in `ValidateAuthorization`, and compile the predicate and the OPA reference independently in `compileRule`, in `internal/domain/impersonation/rule.go` (FR-010 to FR-013; data-model.md `ImpersonationAuthorizationConfig.Type`, data-model.md `compiledRule.authz` and data-model.md `compiledRule.opa`). The existing binding checks must run for the predicate. The CEL timeout of a `cel+opa` rule also limits its claim extraction, as in a `cel` rule (research.md R3; FR-004); add a test for it to `rule_test.go` first. List the three values in the type error. `ValidateAuthorization` is the only owner of the rule that `cel+opa` needs an expression that is not empty or whitespace. Depends on T062 and T065.
- [X] T067 [US3] Add cases to `internal/config/impersonation_validator_test.go`, then make `internal/config/validator.go` count every rule with an OPA stage through `UsesOPA()` (FR-011, FR-012). Test that the domain error for a missing expression has the correct field prefix; do not extend the existing expression check there. Depends on T066.
- [X] T068 [US3] Make Scenarios 3.1 to 3.6 pass in `tests/e2e/cel_opa_policy_test.go`, and run the existing impersonation suites without changed expectations (SC-007). Depends on T067.

**Checkpoint**: Both policy points support `cel+opa`.

---

## Phase 6: User Story 4 - Fail closed and show which stage decided (Priority: P1)

**Goal**: A fault never grants access, and the audit record names the responsible engine.

**Independent Test**: Cause a fault in each stage and inspect the response and the audit record (Scenarios 4.1 to 4.3).

### Tests for User Story 4

- [X] T069 [P] [US4] Add the fault variants that the matrix of T064 does not distinguish, and their audit records, for `cel+opa` rules to `internal/domain/impersonation/opa_failure_test.go`: a CEL runtime error and timeout, an undefined, malformed, failing and slow OPA decision, and a malformed query (FR-003, FR-009; outcomes.md). For several rules without a match, assert that engine and revision belong to the first rule whose failure has the returned code (FR-015).
- [X] T070 [P] [US4] Add cases to `internal/adapters/http/enduser/policy_audit_test.go` and `oauth2_token_test.go`: the engine and revision attributes for each row of the decision table in outcomes.md, empty or absent revision attributes as outcomes.md states, and no claims, expression or policy content in the records (FR-015, SR-003, SC-005).

### Implementation for User Story 4

- [X] T071 [US4] Make T069, T070 and Scenarios 4.1 to 4.3 pass (`tests/e2e/cel_opa_policy_test.go`). Correct only failures in `internal/domain/impersonation/service.go` and `internal/domain/tokenexchange/`. Do not change the selection of the recorded rule in `resultForCode` (Clarifications; FR-015). Depends on T061, T068, T069 and T070. Result: no production change.

**Checkpoint**: Every combination of stage results has a verified response and audit record.

---

## Phase 7: User Story 5 - Reject incomplete configuration at startup (Priority: P2)

**Goal**: An incomplete combined policy never starts, from any configuration source or from Helm.

**Independent Test**: Start the broker with each invalid combination and inspect the error (Scenarios 5.1 to 5.5).

### Tests for User Story 5

- [X] T072 [P] [US5] Add tests to `internal/config/token_exchange_opa_test.go` and `cmd/agentic-identity-broker/token_exchange_opa_test.go` that load `cel+opa` from file, environment and flag, and cover every token-exchange row of `startup_errors` in configuration.yaml (CFG-002, FR-012, FR-013).
- [X] T073 [P] [US5] Add cases to `tests/integration/helm_chart_test.go`: both policy points render both blocks, a missing expression or policy source fails the schema, no default `"true"` appears for `cel+opa`, and `cel` and `opa` output is unchanged (CFG-003).
- [X] T074 [P] [US5] Add cases to `internal/adapters/policy/opa/examples_test.go` that the policies of T014 and T015 compile and decide as documented (CFG-004). Load both example files in `tests/integration/config_test.go`, each merged with a base configuration if it is an overlay, and assert that validation accepts them.

### Implementation for User Story 5

- [X] T075 [US5] Correct each gap that T072 finds in `internal/config/validator.go` and `internal/config/loader.go` (FR-012, FR-013, CFG-002). Depends on T072. Result: no production change.
- [X] T076 [US5] Extend `charts/agentic-identity-broker/values.schema.json` for both policy points: the token-exchange value with its required settings, and a third `oneOf` branch for rules (CFG-003). Depends on T073.
- [X] T077 [US5] Render both blocks for `cel+opa` in `charts/agentic-identity-broker/templates/configmap.yaml`, without a default expression, and update the comments in `values.yaml` and the chart `README.md` (CFG-003). State that values carried over from an older chart version can contain an explicit `cel.expression: "true"`, which is then a valid CEL stage that allows every caller. Depends on T076.
- [X] T078 [US5] Make Scenarios 5.1 to 5.5 pass in `tests/e2e/cel_opa_policy_test.go`, and run `just helm-lint` and `just test-integration` (SC-006). Depends on T071, T074, T075 and T077.

**Checkpoint**: All 23 scenarios pass.

---

## 🔒 Phase N: Constitution Compliance Verification [MANDATORY COMPLIANCE SECTION]

**Purpose**: Verify constitution requirements and feature-scope compliance

**🔒 CONSTITUTION REQUIREMENT**: This entire section MUST be included in every tasks.md file. The compliance tasks map directly to the constitution Implementation Phase checklist and MUST be completed before considering the feature done.

### User Documentation

- [X] T079 [P] Document the type, the order, the stage responses, the migration from `cel` through `cel+opa` to `opa`, permanent use, and the sum of both timeouts in `docs/configuration.md` (FR-016). State that a rule that changes from `opa` to `cel+opa` gets the CEL startup checks.
- [X] T080 [P] Update `docs/reference/token-exchange.md` with both policy points and the audit attributes, including which rule the record describes when no impersonation rule matches (FR-015, FR-016).
- [X] T081 [P] Update the text by policy type in `docs/api/authzen-evaluation.md`, `docs/api/approval-endpoints.md` and `docs/api/enduser-api.md` (API-002).

### 🔒 Constitution Compliance Verification [MANDATORY]

**These tasks MUST be included in every generated tasks.md file. They verify that all constitution principles have been followed.**

#### Design Phase Verification [MANDATORY]

**Constitution Reference**: PRECONDITIONS checklist - verify Phase 2 tasks were completed correctly

- [X] T082 Verify every task traces to an approved feature requirement, acceptance scenario, or applicable binding constraint (Feature Scope & Deferred Findings). Check the branch diff against `speckit/issue-458` for unrelated changes.
- [X] T083 Verify domain model design is documented in `ARCHITECTURE.md` Glossary (Principle V). Terms: Combined Policy, Policy Point and Policy Stage.
- [X] T084 Verify configuration design YAML examples exist in `examples/config/` (Principle VII). Files: `token-exchange-cel-opa.yaml` and `impersonation-cel-opa.yaml`.
- [X] T085 Verify configuration examples referenced in `examples/config/README.md` (Principle VII).
- [X] T086 Verify API designs documented in `/api/enduser/openapi.yaml` or `/api/admin/openapi.yaml` (Principles IV, X). Compare with `contracts/openapi-enduser-delta.yaml`.
- [X] T087 Verify user/stakeholder confirmed API designs (document reference in PR) (Principle X). The confirmation is from 2026-12-23.
- [X] T088 Verify the PostgreSQL schema design lists the migrations or states why no schema change is necessary (Principle IX). No file in `migrations/` changed.
- [X] T089 [IF FRONTEND] Verify design system review completed and universal components identified (Principle XI). Not applicable: the feature has no user interface.
- [X] T090 Verify spec.md contains linked concrete example journeys for every distinct user-facing flow, with applicable configuration, HTTP exchanges, Wireloom source and rendered SVGs, and visible decoded JWT claims matching requirements and contracts (Principle XIV). Check that Journeys 1 to 4 agree with the implementation. Wireframes do not apply.
- [X] T091 Verify E2E acceptance tests written in `tests/e2e/` for all spec scenarios (Principle XIII). File: `tests/e2e/cel_opa_policy_test.go`.
- [X] T092 Verify E2E tests have detailed realistic expectations; no placeholder always-fail assertions; no `XIt`/`PIt`/`Skip()` markers; no "red phase" comments in test files (Principle XIII).
- [X] T093 [IF FRONTEND] Verify Playwright E2E tests added/amended in `tests/e2e/frontend/` (Principle XIII). Not applicable: the feature has no user interface.
- [X] T094 [IF FRONTEND] Verify screenshots captured to `tests/e2e/screenshots/` (Principle XIII). Not applicable: the feature has no user interface.
- [X] T095 [IF TELEMETRY] Verify new log events, spans, and metric instruments are identified, and each new instrument is listed in the feature's `contracts/observability.md` (Principle XV). Not applicable: no log event, span, metric, attribute or value is added (research.md R8).

#### Implementation Phase Verification [MANDATORY]

**Constitution Reference**: Implementation Phase checklist - verify all principles followed during implementation

**Feature Scope** (Development Requirements):
- [X] T096 Verify unrelated remediation is excluded and user-approved issue URLs appear only under Future Work, not as feature tasks (Feature Scope & Deferred Findings).

**API & Documentation** (Principles IV, X):
- [X] T097 [P] Update `/api/enduser/openapi.yaml` or `/api/admin/openapi.yaml` with implemented APIs. End-User API only, descriptions only.
- [X] T098 [P] Verify API implementation matches confirmed OpenAPI specification exactly. Run `just openapi-validate` and `just openapi-routes`.
- [X] T099 Update `docs/api/` with end-user API documentation and integration examples (if applicable). T081 does this.

**Architecture & Documentation** (Principle II):
- [X] T100 Update `ARCHITECTURE.md` with architectural changes and new domain concepts. T009 and T018 do this. Check the text and the ADR index in section 10 against the code.
- [X] T101 Update `ARCHITECTURE.md` Glossary with new domain terms (if not done in design phase). T009 does this.
- [X] T102 [P] Create/update ADR in adrs/ for major architectural decisions. `adrs/20261223-081718-cel-opa-policy-type.md` exists. Check that it agrees with the code.

**Configuration** (Principle VII):
- [X] T103 [P] Verify configuration uses the configuration system owned by its deployable application; standalone binaries require an accepted ADR for a separate configuration path. File: `internal/ports/config.go`.
- [X] T104 [IF CONFIG CHANGED] Verify Helm values, templates, and README reflect all changed configuration for chart-managed workloads, or verify the accepted ADR and documented standalone deployment boundary (Principle VII). Compare the chart, `docs/configuration.md` and `contracts/configuration.yaml`.

**Database & Persistence** (Principle IX):
- [X] T105 [P] Use sequential numbering (NNN format) for PostgreSQL migrations in `migrations/`. Not applicable: no schema, migration or repository changes.
- [X] T106 [P] Cover migration apply, rollback, and data integrity against PostgreSQL. Not applicable: no schema, migration or repository changes.
- [X] T107 [P] Cover changed repositories against PostgreSQL with production migrations. Not applicable: no schema, migration or repository changes.
- [X] T108 Use focused repository ports in domain services and focused port fakes in domain and HTTP unit tests. No repository port is added.
- [X] T109 Follow the PostgreSQL persistence patterns in `docs/STORAGE_EXTENSION_GUIDE.md` when adding an entity. Not applicable: no schema, migration or repository changes.

**Security** (Principles I, III):
- [X] T110 Verify security features are enabled by default (no optional bypasses). No fallback and no wider unsigned-subject exception (SR-001 to SR-004).
- [X] T111 [P] Verify no custom cryptography (only vetted libraries used).
- [X] T112 [P] Add structured logging for security-critical operations, following `coding-standards/LOGGING.md` (Principles I, XV). The existing audit records cover both stages (FR-015); add no log event.

**Coding Standards** (Principle XV):
- [X] T113 Verify added or modified code follows each applicable standard in `coding-standards/` and satisfies its review checklist. Run `just telemetry-doc`, and commit `docs/reference/telemetry.md` if it changed.
- [X] T114 Verify the tests, contracts, and registry entries the applicable standards require are present (for example, credentials absent from logs and spans, metric attribute sets asserted). T070 adds the audit cases.
- [X] T115 Verify no automated standard check is disabled or suppressed, and each deviation is covered by a scoped rule or exception in an amendment to the standard, with rationale.

**Architecture Patterns** (Principle VI):
- [X] T116 Verify domain logic uses ports (interfaces) and adapters. The stage order and bindings are in the domain, and `internal/app/builder.go` does the wiring (Principle XII).

**Testing** (Principle VIII - Unit & Integration Tests):
- [X] T117 Verify tests drive design (implementation emerges from test requirements).
- [X] T118 Verify tests changed minimally during implementation.
- [X] T119 Verify automated tests included (unit, integration, or both).
- [X] T120 Verify no Bash scripts used for code correctness validation.

**E2E Acceptance Testing** (Principle XIII):
- [X] T121 Verify E2E tests exist in `tests/e2e/` for all acceptance scenarios from spec.md. All 23 scenarios.
- [X] T122 Verify each `It()` block in E2E tests maps to exactly ONE acceptance scenario from spec.md.
- [X] T123 Verify E2E tests changed minimally during implementation (fixture adjustments only).
- [X] T124 Verify E2E tests turned GREEN as implementation satisfied acceptance criteria.
- [X] T125 Verify E2E tests use Ginkgo/Gomega framework following `tests/e2e/README.md` patterns.
- [X] T126 Verify E2E test organization uses hierarchical structure (Describe → Context → It).
- [X] T127 Verify E2E tests include comment references to spec scenarios.
- [X] T128 Run full E2E test suite: `ginkgo -v ./tests/e2e/` (all tests must pass). Use `just test-e2e-backend`, which sets the label filter.
- [X] T129 [IF FRONTEND] Verify Playwright E2E tests in `tests/e2e/frontend/` pass. Not applicable: the feature has no user interface.
- [X] T130 [IF FRONTEND] Verify screenshots saved to `tests/e2e/screenshots/` with descriptive filenames. Not applicable: the feature has no user interface.
- [X] T131 [IF FRONTEND] Run frontend E2E suite: `ginkgo -v ./tests/e2e/frontend/` (all tests must pass). Not applicable: the feature has no user interface.

**Frontend** (Principle XI - if applicable):
- [X] T132 [IF FRONTEND] Verify frontend components use design system primitives and semantic tokens. Not applicable: the feature has no user interface.
- [X] T133 [IF FRONTEND] Verify universal components added to design system with Storybook stories. Not applicable: the feature has no user interface.
- [X] T134 [IF FRONTEND] Verify no custom CSS bypassing design tokens. Not applicable: the feature has no user interface.
- [X] T135 [IF FRONTEND] Verify WCAG 2.1 AA accessibility compliance (4.5:1 text, 3:1 UI contrast). Not applicable: the feature has no user interface.

### Feature-Specific Verification

- [X] T136 Verify that no comparison with a configured type string remains outside the helpers, with a search for `"cel"` and `"opa"` in `internal/` and `cmd/` (research.md R4).
- [X] T137 Do the manual walkthrough in [quickstart.md](quickstart.md), and report each step that was not done.
- [X] T138 Run the full gate `just verify` as `CONTRIBUTING.md` requires, and report each suite that could not run (SC-007). Depends on all other tasks. Result on 2026-12-23: each component of the gate ran separately. Static checks, all unit suites except three environment-dependent Go tests that also fail on the base branch, the integration suites and the backend E2E suite pass. Not run locally: the Docker-backed E2E specs (no Docker) and the frontend E2E suite (no Playwright driver); CI runs both. The security scan reports npm advisories in `web/package-lock.json` and `assets/docusaurus/package-lock.json`, which this feature does not change.

---

## Dependencies & Execution Order

```text
Phase 1 (T001) → Phase 0 (T002-T006) → Phase 2 (T007-T047) → Phase 2.5 (T048)
                                                                  ├→ US1 (T049-T057) → US2 (T058-T061) ─┐
                                                                  └→ US3 (T062-T068) ───────────────────┴→ US4 (T069-T071) → US5 (T072-T078) → Phase N
```

- **US1 and US3** are independent. They share only `internal/ports/config.go` and the E2E file.
- **US2** uses the two-stage resolver of US1.
- **US4** verifies faults and audit records at both policy points, so it needs US2 and US3.
- **US5** needs both policy points. Its Helm tasks (T073, T076, T077) can start after Phase 2.
- In each story, tests come before implementation.

## Parallel Examples

| Phase | Tasks that can run together |
| --- | --- |
| Phase 2 | T009, T010, T014, T015 |
| US1 | T049, T050, T051, T052, T053 |
| US2 | T058, T059 |
| US3 | T062, T063, T064 |
| US4 | T069, T070 |
| US5 | T072, T073, T074 |
| Phase N | T079, T080, T081 |

After T048, one developer can take US1 and US2 while another takes US3.

## Implementation Strategy

1. **Setup and refactoring**: Complete Phase 1, then Phase 0 in separate commits with green suites.
2. **Design**: Complete Phases 2 and 2.5. Both policy points still reject `cel+opa`.
3. **MVP**: Complete US1 and validate it. Then complete US2 before any release, because the same setting also controls the delegation check and the approvals.
4. **Impersonation**: Complete US3.
5. **Hardening**: Complete US4 and US5, then Phase N.

## Notes

- Use one commit for each task or logical group, and follow the repository's sign-off rule.
- Regenerate `docs/reference/telemetry.md` with every Go change under `internal/` or `cmd/` that changes it.
- If T060, T071 or T075 needs no production change, record that in the task result. Do not invent a change.

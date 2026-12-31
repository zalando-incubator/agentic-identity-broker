# Tasks: Policy-Driven Tool Approvals with Decision Models

**Input**: `specs/20261123-194542-decision-model-tool-approvals/` — `spec.md`, `plan.md`, `research.md`, `data-model.md`, `contracts/`, and `quickstart.md`. `decision-model-research.md` gives the guidance about decision models.

**Status**: No production code exists. The verification of D-02, D-03, D-07, D-14, and D-15 is complete (`research.md`, "Verification record"). The stakeholder approved the three contracts, re-confirmed the post-approval amendments, and explicitly approved the scoped Principle VII exception for YAML-only `questions` on 2026-12-12 (T020). The amendment of `contracts/policy-assessment.md` of 2026-12-22 (the policy function of D-01) was re-confirmed on 2026-12-23 (T132). The ADR is a part of the pull request and has the status Accepted (T014).

**Tests**: The spec and Constitution Principles VIII and XIII require tests. Write each test before its behavior. A test must compile and must fail on a realistic assertion. Do not use pending or skipped cases.

**Format**: `- [ ] [ID] [P?] [Story?] Description`. `[P]` shows a task that can run in parallel with its neighbors. Paths are relative to the repository root. A document name without a path is a file in the feature directory. An identifier can have a letter, for example `T056a`. Task identifiers are stable and gaps are not reused (T088, T093, and T096 keep their identifiers; T118–T131 were added across review passes; T132–T137 were added with the policy function of D-01; T127 is withdrawn).

## Feature Scope

A decision model answers fixed typed questions about one tool call. The policy alone decides.
The call proceeds without a person, waits for a person, or is denied. A call that waits for a
person gets the description and the risk level that the policy derived from the answers.

Each task refers to a requirement, a scenario, or a binding constraint. A larger scope needs
stakeholder approval and a change of `spec.md` first.

Do not add these items, because the plan excludes them:

- A behavior change of the broker, or a change to its API, its database, or the approval page
- A list of findings, a recommendation, or a notice for the approver
- A catalog file, a question set file, or a key for an individual server or tool
- A filter or a setting that withholds an argument from the model
- An evaluation run, an evaluation record, a case set, or a measurement of a model
- A fingerprint of the questions or of a tool definition
- A registry of servers or tools in the broker
- A cache of positive results
- A reload of configuration or question files while the service operates (ExtProc reads `credential_file` per request, D-03)
- A second gRPC protocol
- A new dependency.

**Future Work** (not part of this feature): These findings are about behavior from before the
feature. Ask the stakeholder before you open an issue for one of them.

- The approval key of the broker has no target server. Two servers on different routes that list one tool name share approvals.

---

## Phase 0: Refactoring Before the Feature

**Purpose**: Divide the approval gate into two steps without a behavior change (D-01). Commit this phase apart from the feature commits.

- [X] T001 Divide `Gate.Evaluate` in `internal/extproc/approval/gate.go` into two steps: find an existing decision, and create a pending approval. Keep `Evaluate` as a function that calls the two steps (D-01).
- [X] T002 Keep the caller in `internal/extproc/server/server.go` on `Evaluate`. Do not change a test in `internal/extproc/approval/gate_test.go`.
- [X] T002a Move the arguments hash from `internal/domain/storage/tool_approval.go` to the leaf package `internal/domain/approval/toolpattern`. `storage.ComputeArgumentsHash` calls the new function. Do not change a hash value or a test (`adrs/035-shared-tool-pattern-matching.md`, D-07).
- [X] T003 Run `just check`, `just test`, `just test-e2e-backend`, and `just test-e2e-extproc`. Make sure that `tests/e2e/extproc/approval_sync_test.go` and the D-07 case in `tests/e2e/approval_api_test.go` pass without a change. Run `just telemetry-doc`, and commit `docs/reference/telemetry.md` if it changed.

**Checkpoint**: The gate has two steps, and all existing tests pass without a change.

---

## Phase 1: Setup

**Purpose**: Prepare the environment, the gateway release, and the test doubles.

- [X] T004 Make sure that `.specify/feature.json` names this feature directory. Read `internal/extproc/AGENTS.md`, `internal/AGENTS.md`, and `tests/e2e/AGENTS.md`.
- [x] T005 Change the pinned agentgateway release to `v1.7.0` in `docker-compose.yml` (with the index digest of D-14), `tests/e2e/extproc/agentgateway_e2e_test.go`, `tests/e2e/agentgateway_token_exchange_e2e_test.go`, and `tests/e2e/extproc/agentgateway_image_test.go` (D-14). Done on `main` by #566 with the index digest of D-14.
- [x] T006 [P] Change the `docker pull` steps to agentgateway `v1.7.0` in `.github/workflows/ci.yml`, `.github/workflows/container-tests.yml`, and `.github/workflows/scheduled-coverage.yml` (D-14). Done on `main` by #566.
- [X] T007 Run `just test-e2e-backend`, `just test-e2e-docker`, and `just test-e2e-extproc`. Make sure that the existing agentgateway suites pass, and that `tests/e2e/approval_api_test.go` (D-07 case), `tests/e2e/extproc/assessment_gateway_verification_test.go`, and `tests/e2e/extproc/assessment_decision_endpoint_verification_test.go` pass.
- [X] T007a After T005, change the report entries of `tests/e2e/extproc/assessment_gateway_verification_test.go` and `tests/e2e/extproc/assessment_decision_endpoint_verification_test.go` into assertions, as `plan.md` ("Verification with agentgateway") lists them. Assert the cursor of the first listing page and a known tool of the second page. Assert the content type, the event framing, and the compression that the listing parser needs. Send the request with two `input_text` parts to the two upstream doubles, and compare the full translated body, the credential, and the returned `model` value with different request and response model names. Make the context constant and the question constant of the second file equal to `spec.md` Journey 1, step 6. Replace `Skip` with `Fail` for a missing container runtime (D-02, D-03, Principle XIII). Run T007 again.
- [X] T010 [P] Write a test double for the decision endpoint in `tests/e2e/extproc/bootstrap/decision_endpoint.go`. It records each request. It can return set answers, a delay, a refusal, an HTTP error, and a closed connection (`contracts/decision-request.md`).
- [X] T011 [P] Add a helper to `tests/e2e/extproc/helpers/grpc_helpers.go` that sends a `tools/list` exchange with response-phase messages. Use the observed form: `text/event-stream`, one `data:` line, and one empty end-of-stream chunk (D-02).
- [X] T012 [P] Add synthetic fixtures under `tests/e2e/extproc/fixtures/assessment/`: one tool listing with all its pages, and one configuration with an invalid question. Add the organization values of `spec.md` Journey 1, step 1, to the test configuration. Add the policy of `spec.md` Journey 1 as `tests/e2e/extproc/fixtures/policies/tool_assessment.rego`. The policy has the rules for the session setup and for `tools/list`, so that a listing passes it. Add rules for four synthetic tools to that fixture policy, because the journey policy has only one tool: a tool that the policy allows in a rule that does not read the assessment and a tool that only the default denies (US2.7), a second tool for which the policy reads the assessment (US2.8), and a tool for which the policy returns `allow` for each assessment status (US3.5). The tool listing has a definition for each tool that a case assesses (`plan.md`, "Canonical acceptance mapping").

---

## Phase 2: Design Preconditions (Blocking)

**Purpose**: Complete the design gates of the constitution. No production behavior changes before this phase is complete. The sub-phases can run in parallel.

Phase 2e (design system) of the task template has no task, because the feature changes no page (FR-038). Phases 2c and 2d confirm that the feature changes no API document and no schema. The contract approval of Principle X is T020.

### Phase 2a: Domain Model and Glossary (Principles II, V)

- [X] T013 Add the glossary terms of `spec.md` ("Domain Model") to the glossary in `ARCHITECTURE.md`. Add the invariant of FR-041. Update the Approval Gate glossary entry to include the automatic-approval path in the `auto_approve` mode. Correct the `OPADecision` entry, because this feature changes that type (D-05).
- [x] T014 Write `adrs/20261124-212043-decision-model-assessment.md` with the status Accepted. Keep it short: about one page. Record only the four architectural decisions that `spec.md` ("Assumptions") names: the assessment at ExtProc that the policy asks for with the function `aib.assessment()` (D-01, D-05), tool definitions from `tools/list` responses of servers (D-02), the outbound decision request (D-03, D-14), and the extended policy contract (D-05). Do not copy the alternatives, the other decisions, or the verification record: refer to `research.md` for them. Record that the structured key `questions` is a YAML value without a CLI flag, as the existing structured keys of ExtProc are (`contracts/assessment-configuration.md` section 1, Principle VII). State that the ADR supersedes in part the request flow and the policy contract of `adrs/028-opa-extproc-authorization.md` and the gate of `adrs/036-extproc-approval-cache-and-gate.md`, and name each superseded decision. Do not change those two files. State that the ADR follows `adrs/048-authzen-delegation-pip.md`, which already supersedes in part the ordering of `028-opa-extproc-authorization` (§§4–5): with the grant context enabled, ExtProc checks the permit deadline immediately before the second evaluation and before an automatic forward, and returns HTTP 503 after the deadline (§3, FR-046). Add the ADR to the ADR index in `ARCHITECTURE.md` and in `AGENTS.md`, and show the relation in the index rows of the two older ADRs (Principle II). Record that the leaf package `internal/domain/approval/toolpattern` also owns the arguments hash with its canonical form (T002a, T066), and that the import rule of `adrs/035-shared-tool-pattern-matching.md` stays.
- [X] T015 Add the new trust boundary to `ARCHITECTURE.md` after T013 and T014, because the three tasks change one file: the decision endpoint, and the tool definition as input that the server controls (SR-011, D-02).

### Phase 2b: Configuration Design (Principle VII)

- [X] T017 Review each default question of `spec.md` Journey 1, step 2, against the authoring rules of FR-027 and the findings R-04 to R-09 of `decision-model-research.md`. Make sure that no question asks for an approval decision and that no question has text for the approver. Correct each question that does not obey a rule in `spec.md`, before T016 and T038 copy the questions (FR-005, FR-024, FR-025, D-17).
- [X] T016 Write `examples/config/extproc-tool-assessment.yaml` after T017 with each key of `contracts/assessment-configuration.md` section 1 and its default, including the organization values and the default questions in full. Add it to `examples/config/README.md`.
- [X] T018 [P] Add the assessment keys to `configs/config.extproc.docker.yaml`. Add a decision model to the `llm` section of `mocks/agentgateway/config.yaml`. Make sure that the ExtProc policy does not apply to that route (`contracts/decision-request.md`, "Gateway requirements").
- [X] T019 [P] Add the new keys to the section "ExtProc approval configuration" in `docs/configuration.md`. State that each key apart from `questions` has a CLI flag and an environment variable, and that `questions` is a YAML value only. State the minimum agentgateway release `v1.7.0`, the timeout guidance of D-15, and the fact that `oauth2.tls.allow_http` permits a plaintext decision endpoint for each host. The Helm chart does not deploy ExtProc and does not change (`adrs/011-extproc-standalone-binary.md`).

### Phase 2c: API Design and Contract Approval (Principles IV, X)

- [X] T122 [P] Make sure that the contracts add no endpoint and no field to `api/enduser/openapi.yaml` and `api/admin/openapi.yaml`. Make sure that the pending lookup of D-07 uses only a field that the sync response has today (`arguments_hash`). If a contract needs an API change, stop and ask the stakeholder (API-001, API-005, Principles IV and X).
- [x] T020 Get stakeholder re-confirmation for the post-approval amendments to `contracts/policy-assessment.md`, `contracts/decision-request.md`, and `contracts/assessment-configuration.md` (initially approved 2026-12-12), and explicit maintainer approval for the scoped Principle VII exception keeping `authorization.assessment.questions` YAML-only. Record the confirmation in the "Approval status" line of each contract (API-006, Principles VII and X; confirmed and approved on 2026-12-12).
- [x] T132 Get stakeholder re-confirmation for the amendment of `contracts/policy-assessment.md` of 2026-12-22: the policy function `aib.assessment()` replaces the input key `assessment`, the statuses `not_required`, `not_applicable`, and `disabled` are new, an evaluation failure denies the call in each evaluation, and the condition on a policy or data change is removed (D-01, D-05). Record the confirmation in the "Approval status" line of the contract and in the PR description (API-006, Principle X; confirmed on 2026-12-23).

### Phase 2d: Database Design (Principle IX)

- [X] T123 [P] Make sure that the design needs no migration, table, or column. Each type of `data-model.md` exists in memory only, and a call that proceeds by automatic approval writes no record. If the design needs a schema change, stop and ask the stakeholder (DB-001, DB-004, Principle IX).

### Phase 2f: Acceptance Test Design (Principles XIII, XIV)

- [X] T025a Add the minimal structure that the cases of T025 and T026 need to compile: the assessment fields in `internal/extproc/config/config.go` without defaults or validation, and a constructor in `internal/extproc/assessment/` with the signature that T061 uses, which returns an assessor that does nothing. Use the constructor in `tests/e2e/extproc/bootstrap/`. Add no behavior (Principle XIII).
- [X] T025 Write one Ginkgo `It` for each of US1.1 to US1.4, US2.1 to US2.8, and US3.1 to US3.5 in `tests/e2e/extproc/tool_assessment_test.go`. Use the observable results of the mapping table in `plan.md`. Each case asserts each result of its row, so that each case has a minimum of one assertion that is false without the feature. Put the scenario identifier in a comment on each case.
- [X] T026 Write one Ginkgo `It` for each of US4.1 to US4.3 in `tests/e2e/extproc/tool_assessment_test.go`, after T025.
- [X] T131 Write the full-stack journey `tests/e2e/tool_assessment_journey_test.go` in the backend suite, after T025a. Start the real broker on PostgreSQL and the production ExtProc composition with `bootstrap.NewExtProcEnvironmentWithOptions` against it, as `tests/e2e/incremental_authorization_gateway_test.go` does, with the policy of Journey 1 and a decision endpoint double. One `It` follows Journey 1: the listing (step 4), the external editor share (step 5), one model request (step 6), a pending approval in the real broker with `risk_level: critical` and the description of the policy (step 8), the approval detail through the End-User API (step 9), and Alice's permanent denial (step 10). A retried call is then denied without a model request and without a second approval, and the tool double gets no call. A second `It` follows the same steps until step 9, then approves the request with the persistence `once` through the End-User API. The retried call is forwarded to the tool double, the broker records the approval as consumed, and a third call creates a new pending approval. Each case asserts a minimum of one result that is false without the feature: the description and the risk level of the policy in the stored approval (Principles XIII and XIV, US1.1, FR-042).
- [X] T029 Run `just test-e2e-extproc`. Make sure that the 20 cases of T025 and T026 compile and fail on their assertions. Run `just test-e2e-backend` and make sure that the two cases of T131 compile and fail on the description and the risk level of the stored approval. A case for a scenario without a visible change fails on the status, the request count, the startup event, or the control call of its row in `plan.md`. Make sure that no case in `tests/e2e/extproc/tool_assessment_test.go` uses `XIt`, `PIt`, or `Skip`. Without a local container runtime, the container-backed cases can run for the first time in CI (Principle XIII).
- [X] T030 Compare the three journeys of `spec.md` with the approved contracts. Correct each difference. Make sure that the create request of Journey 1, step 8, agrees with `api/enduser/openapi.yaml`, which the feature does not change (Principle XIV).

### Phase 2g: Observability Design (Principle XV)

- [X] T031 Read `coding-standards/LOGGING.md` and `coding-standards/OPENTELEMETRY.md`. Make sure that `contracts/observability.md` lists each event, span, attribute, and instrument of the feature. Add scoped exceptions for ExtProc's existing `opa authorization decision` record to `coding-standards/LOGGING.md` in this PR (required by Constitution Principle XV because T053 extends that statement): section 2.2 (omitted `event` attribute and retained `action` key, matching `.golangci.yml`) and section 6.2 (`tool_name` and `target_server_name`), and note this amendment in the PR description. Make sure that the three new attributes of the existing decision record obey section 6 of that standard (D-12, Principle XV).
- [X] T032 [P] Add the namespace `assessment` to the table in section 4.1 of `coding-standards/OPENTELEMETRY.md`, with this feature's `contracts/observability.md` in the reference column, and add a scoped exception to section 3.6 permitting the decision-endpoint client to inject only W3C `traceparent` with an empty `tracestate` instead of the global propagator (`contracts/decision-request.md`, "Trace headers"). State these changes in the description of the pull request (Principle XV).
- [X] T033 [P] List the signals that need a safety test in `contracts/observability.md`: the bearer credential of the model request in log records and spans, no tool name and no principal in a signal of the feature, and the attribute set of each instrument (`LOGGING.md` section 9, `OPENTELEMETRY.md` section 7). T056a and T056b write these tests.

**Checkpoint**: The contracts have approval, the ADR is in the pull request, and 20 acceptance cases fail on realistic assertions.

**Phase 2.7 (entity boilerplate)**: Not applicable. The feature adds no entity, no handler, and no repository (`plan.md`).

---

## Phase 2.5: Foundations in `internal/extproc/assessment/`

**Purpose**: Build the parts that each user story needs. Write the test task of each pair first.

- [X] T034 Write tests in `internal/extproc/config/validate_assessment_test.go` and `internal/extproc/config/loader_assessment_test.go` for each key, default, and validation rule of `contracts/assessment-configuration.md` section 1. Cover each rule of `data-model.md` `Organization Context.name`, `.description`, and `.internal_domains`. Cover the four values of `mode` and its default `disabled` (FR-009). Include a missing organization value. Make sure that the schema has no `enabled` key for the feature, no key for an individual server or tool, and no key that withholds argument values (FR-016). Include `credential_file` checks: a directory, a file larger than 4 KiB, an empty or whitespace-only file, a valid file with a trailing newline, and a file with an embedded CR or LF. Cover the source order for each key with a flag: the CLI flag, then the `EXTPROC_` environment variable, then the YAML file, then the default. Include the string-list flag of `organization.internal_domains`. Make sure that `questions` has no flag (Principle VII).
- [X] T035 Add the assessment keys to `internal/extproc/config/config.go`, `loader.go`, and `validate.go` until T034 passes. Add the CLI flag of each key to `RegisterFlags` and `bindFlags` in `loader.go`, as `contracts/assessment-configuration.md` section 1 lists them. They apply the rules of `data-model.md` `Organization Context.name`, `.description`, and `.internal_domains` (Principle VII, D-17).
- [X] T036 [P] Write tests in `internal/extproc/config/validate_assessment_questions_test.go` for each rejection of `contracts/assessment-configuration.md` section 2. Cover `data-model.md` `Question Set.questions`. The default value of `questions` equals the questions of `spec.md` Journey 1, step 2, and of `examples/config/extproc-tool-assessment.yaml`, and it obeys each rule. A list in the configuration replaces the full default list (FR-024, FR-028).
- [X] T037 Extend `internal/extproc/config/validate_assessment_questions_test.go` after T036. Cover each rule of `data-model.md` `Assessment Question.name`, `.type`, `.instructions`, `.yes_when`, `.no_when`, and `.levels`. Include the placeholder rule and the length limits of the criteria and the level texts (FR-025, FR-028).
- [X] T038 Add the key `questions` with its default to `internal/extproc/config/config.go` and `loader.go`, and its rules to `validate.go`, after T035 and until T036 and T037 pass. Apply the rules of `data-model.md` `Question Set.questions`, and of `Assessment Question.name`, `.type`, `.instructions`, `.yes_when`, `.no_when`, and `.levels`. The error names the question or the key (FR-024, FR-028, D-17).
- [X] T041 [P] Write tests and a fuzz test in `internal/extproc/assessment/listing_test.go` for the subjects that `plan.md` lists for the listing parser. Include a tool without an input schema. Cover `data-model.md` `Tool Definition.name`, `.description`, `.input_schema`, and `.annotations`.
- [X] T042 Write the listing parser in `internal/extproc/assessment/listing.go` until T041 passes. It applies the rules of `data-model.md` `Tool Definition.name`, `.description`, `.input_schema`, and `.annotations` (FR-013, D-02).
- [X] T043 [P] Write tests in `internal/extproc/assessment/store_test.go`. The latest definition applies in one definition partition, and the limit is 10,000 for all partitions. A valid complete listing (no request cursor and no `nextCursor`) replaces the stored definitions of its server in its partition, removing previously stored tools in that partition that the listing omits; a paginated listing (request cursor or `nextCursor` present) adds or replaces only the tools on that page in its partition. A listing that ExtProc cannot read removes the definitions of its server in its partition only. Two partitions that differ in the principal, the agent UUID, or the resource URI list the same tool name with different definitions: each call gets the definition of its own partition, and a call with a third partition or without a partition gets `definition_missing` (D-02). With the grant context, two grants with the same principal, agent, resource, permission set IDs, and service IDs but different capability IDs give two partitions, and so do two grants that differ only in the grant ID or the update time. Without the grant context, two exchange results with equal values give two partitions. A listing under the first only gives `definition_missing` for the second. The partition is not in the built context. A definition of more than 16 KiB of canonical JSON gives a marker, and a larger `max_context_bytes` value does not change this limit (`data-model.md`, "Tool Definition", FR-020). Cover `data-model.md` `Tool Definition.partition` and `Tool Definition.target_server_name`.
- [X] T044 Write the tool definition store in `internal/extproc/assessment/store.go` until T043 passes. It implements full replacement on valid complete listings and page merge on paginated listings per partition, sets `data-model.md` `Tool Definition.partition` from the permit or the exchange result of the stream, and sets `Tool Definition.target_server_name` (FR-013, D-02). It stores no listing without a partition.
- [X] T045 [P] Write tests in `internal/extproc/assessment/context_test.go` for the subjects that `plan.md` lists for the context builder. Include a call without arguments and an argument that the input schema does not list. Cover `data-model.md` `Assessment Context.organization`, `.server`, `.tool`, and `.call` with their rules.
- [X] T046 Write the context builder in `internal/extproc/assessment/context.go` until T045 passes. It builds `data-model.md` `Assessment Context.organization`, `.server`, `.tool`, and `.call` with their rules (FR-010 to FR-022, SR-004 to SR-006).
- [X] T047 [P] Write tests in `internal/extproc/assessment/answers_test.go` for each status of D-04 and each invalid answer. For `predicate.probability`, for each level `value`, and for each level `probability`, test an omitted field and `null` beside a valid explicit `0` (omitted/`null` gives `invalid` and `incomplete`; explicit `0` gives answered `0`). Also cover absent/`null` vs invalid `score` and `confidence` values and invalid `model` omission. Cover `data-model.md` `Assessment and Answer.status`, `.model`, `.answers.<name>.status`, `.answers.<name>.type`, `.answers.<name>.probability`, `.answers.<name>.probabilities`, `.answers.<name>.score`, and `.answers.<name>.confidence`.
- [X] T048 Write the answer validation in `internal/extproc/assessment/answers.go` until T047 passes. It sets `data-model.md` `Assessment and Answer.status`, `.model`, `.answers.<name>.status`, `.answers.<name>.type`, `.answers.<name>.probability`, `.answers.<name>.probabilities`, `.answers.<name>.score`, and `.answers.<name>.confidence` (FR-030 to FR-032).
- [X] T049 [P] Write tests in `internal/extproc/assessment/client_test.go` with `httptest`. Cover the request shape of `contracts/decision-request.md` and the composed question text. Cover the deadline, the single attempt, and per-request reading of `credential_file` (rotating the file without restarting, trimming leading/trailing ASCII whitespace such as a trailing newline, and returning `unavailable` with `endpoint` without sending an HTTP request if the file becomes missing, unreadable, larger than 4 KiB, empty after trim, or contains CR/LF). Cover the trace headers of `contracts/decision-request.md` section 1: with telemetry enabled, the default propagators of `internal/extproc/config/loader.go`, and a parent context with synthetic baggage and a synthetic `tracestate`, the `httptest` server gets `traceparent` and no other propagation header, and no synthetic value; with telemetry disabled, it gets no trace header (FR-019, SR-006). Cover the 256 KiB limit and the limit of 64 requests in progress, asserting that saturation yields policy status `unavailable` with observability reason `concurrency_limited` while endpoint failures yield `endpoint` (FR-007, `contracts/decision-request.md` section 4, `contracts/observability.md`).
- [X] T050 Write the model client in `internal/extproc/assessment/client.go` with `internal/extproc/httpclient` until T049 passes (FR-007, FR-019, FR-024 to FR-026, SR-006, D-03). The client writes its trace header with its own W3C `traceparent` propagator and an empty trace state, not with the global propagator (scoped exception to `coding-standards/OPENTELEMETRY.md` section 3.6, T032).
- [X] T052 Extend `internal/extproc/authorization/decision_test.go` for the `approval_context` on an `allow` result (`contracts/policy-assessment.md` section 3). Extend `internal/extproc/authorization/authorizer_test.go` for the evaluation outcome: a result, an undefined result, an error, a timeout, and "assessment requested", each with the prepared query and with the SDK (D-05). An evaluation that stops at the first call of the function has the outcome "assessment requested", writes no record "opa authorization decision", and is not an error. For an evaluation in which the function returned an assessment in an enabled mode, the record has `assessment_mode`, `assessment_status`, and `assessment_answers`, and no argument value. For each other evaluation, the record does not change (FR-060, D-12).
- [X] T053 Change `ParseDecision` in `internal/extproc/authorization/decision.go` and the audit switch in `internal/extproc/authorization/authorizer.go` until T052 passes. Add the evaluation outcome to the decision. The action of each outcome stays as today. Add the outcome "assessment requested" for an evaluation that the function stopped. Add the three attributes of `contracts/observability.md` to the record "opa authorization decision" for an evaluation in which the function returned an assessment in an enabled mode (FR-060, D-05, D-12). Run `just telemetry-doc` after the change.
- [X] T133 [P] Write `internal/extproc/assessment/policy_function_test.go` for the function `aib.assessment()` (`contracts/policy-assessment.md` section 1), each case with the prepared query and with the SDK. Without a state in the evaluation context, and in the `disabled` mode, the function returns the status `disabled` without a stop. For a request that is not a standalone MCP tool call, it returns `not_applicable`. In an enabled mode without an assessment in the state, the first call stops the evaluation, and the authorizer reports "assessment requested". With an assessment in the state, the function returns it, and three rules that read it cause one call. A policy that does not call the function gets its result without a stop. Two SDK decisions with different assessments each get their own value, and the decision log entry of each has the value in `nd_builtin_cache` (D-01, D-05). These cases replace `internal/extproc/authorization/policy_function_verification_test.go`: remove that file in this task.
- [X] T134 Register the function in `internal/extproc/assessment/policy_function.go` with the declaration of the contract (no argument, any result, non-deterministic, memoized). Give the state to an evaluation through its context. Give the decision log only the result of the function in `internal/extproc/authorization/authorizer.go`. Continue until T133 passes (FR-003, D-01, D-05).
- [X] T135 [P] Add the capabilities file `examples/config/assessment-capabilities.json`: the capabilities of the OPA release in `go.mod` with the declaration of `aib.assessment`. Write a test that compares the declaration in the file with the registered function and the other content with `ast.CapabilitiesForThisVersion()`, so that an OPA upgrade without a new file fails. Add the file to `examples/config/README.md` (Principle VII, `contracts/policy-assessment.md` section 5).
- [X] T093 [P] Write tests in `internal/extproc/assessment/conditions_test.go` for each condition of the table "Conditions for automatic approval" in `spec.md`. A permanent denial gives a denial, and each other false condition gives `approval_required` (FR-041 to FR-044).
- [X] T096 Write the conditions in `internal/extproc/assessment/conditions.go` until T093 passes. A policy cannot disable a condition (FR-040, FR-043).

**Checkpoint**: Each foundation part has passing tests. The service behavior does not change.

---

## Phase 3: User Story 2 — Give the Model Sufficient and Bounded Context (P1)

**Goal**: An assessed call causes exactly one model request with the bounded context. Other calls cause no model request.

**Independent Test**: Run the cases US2.1 to US2.8 and US1.3 in `tests/e2e/extproc/tool_assessment_test.go` with the decision endpoint double.

### Tests first

- [X] T054 [P] [US2] Write tests in `internal/extproc/assessment/assessor_test.go` for one assessment. The statuses `definition_missing` and `context_too_large` cause no model request. The assessment object agrees with `contracts/policy-assessment.md` section 2 and contains no approval record (FR-034). The statuses `not_required`, `not_applicable`, and `disabled` cause no model request. For each status, the keys agree with the table of that section: test an absent key and the `missing` entries.
- [X] T055 [P] [US2] Extend `internal/extproc/server/server_test.go`. A `tools/list` exchange stores its definitions. The server returns each response chunk without a change. Other responses keep the behavior of today. A batched MCP request and a request that is not MCP cause no assessment. Two streams with different token exchange results list the same tool name with different definitions, and a call on each stream gets the definition of its own partition. A `tools/list` stream without a successful token exchange stores nothing. With the grant context enabled, list under a first permit, then send a call under a second permit with the same principal, agent, resource, permission set IDs, and service IDs but a different capability: the status is `definition_missing`, the decision double gets no request, and the call waits for a person in the `auto_approve` mode until a listing under the second permit arrives (FR-001, FR-013, D-02).
- [X] T125 [P] [US2] Extend `cmd/extproc-token-exchange/root_test.go`. With assessment enabled, `max_listing_bytes` of 8 MiB, and the default `authorization.max_body_size`, run the production ExtProc processor behind `grpcServerOptions`. Send a `tools/list` stream whose response body is one `response_body` message of more than 4 MiB. The returned body equals the sent bytes, and the store has the definitions. Keep the request body limit of `authorization.max_body_size` for a request body (`contracts/assessment-configuration.md`, "gRPC receive limit").
- [X] T126 [US2] Change `grpcServerOptions` in `cmd/extproc-token-exchange/root.go` until T125 passes. The receive limit is the larger of `authorization.max_body_size` and, while assessment is enabled, `max_listing_bytes`, plus the framing overhead, and never below 4 MiB.
- [X] T056a [P] [US2] Write tests in `internal/extproc/assessment/telemetry_test.go` for each row of `contracts/observability.md`. Give the production constructors a JSON buffer logger, a span recorder, and a metric reader. Assert the `event` and the attributes of `assessment.question_set.loaded`. Assert the span name, lifecycle boundary (ending before `Gate.CreatePending` or upstream forward), attributes (including `assessment.unavailable_reason` and `error.type` on `timeout`/`unavailable`, and absence of `error.type` on non-error statuses), `assessment.outcome` mapping (including `shadow` mode as `human_review`, and permit expiry or permanent denial as `denied`; permit expiry before the gate match on the approval path is `denied` in each enabled mode, the `shadow` mode included), and span status, plus the attribute set of each instrument. Assert that the feature writes no separate record for one assessed call (FR-060, `LOGGING.md` section 9, `OPENTELEMETRY.md` section 7, Principles VIII and XV).
- [X] T056b [P] [US2] Write `tests/e2e/extproc/assessment_signals_test.go`. It is not an acceptance scenario. It runs the assessment cases of the fixtures and reads all log records, spans, and metric attributes. It makes sure that no signal contains an argument value, a definition text, a question text, or the credential of the fixtures (FR-061, SR-007).

### Implementation

- [X] T057 [US2] Write the assessor in `internal/extproc/assessment/assessor.go` until T054 passes. It joins the store, the context builder, the client, and the answer validation behind one interface (FR-001, FR-002, FR-033).
- [X] T058 [US2] Keep a small stream state for `tools/list` requests in `internal/extproc/server/server.go`. Copy the response chunks to the listing parser and the store until T055 passes (FR-013, `max_listing_bytes`).
- [X] T060 [US2] Add the assessment to the request-body phase in `internal/extproc/server/server.go` with the sequence of D-01. If the evaluation has the outcome "assessment requested", do the find step of the gate, assess the call or set the status `not_required`, and evaluate the policy again with the assessment in the state of the function. A result of an evaluation that did not call the function applies as today. For this story, each assessed call ends as a pending approval or a denial (FR-001 to FR-004).
- [X] T062 [US2] Write the startup event, the span (including `error.type` on `timeout`/`unavailable` and ending before `Gate.CreatePending` or upstream forward), and the instruments of `contracts/observability.md` in `internal/extproc/assessment/telemetry.go` until T056a passes. T062 owns the startup event, and T061 calls it. Record the counter `extproc.assessment.listings` and the gauge `extproc.assessment.tool_definitions` in the listing path of T058 (`internal/extproc/server/server.go`) and in the store of T044 (FR-060 to FR-062).
- [X] T061 [US2] Connect the configuration, the store, the client, and the assessor in `cmd/extproc-token-exchange/root.go` with one constructor, after T062. Use that constructor in `tests/e2e/extproc/bootstrap/`. Call the startup event of T062 in each mode, including `disabled` (`contracts/observability.md`).
- [X] T124 [US2] After T062, add a description of the span `extproc.assessment` and of the keys `assessment.status`, `assessment.outcome`, `assessment.unavailable_reason`, and `assessment.listing_result` to `docs/reference/telemetry-descriptions.yaml` (`error.type` is already described there). Give each value of the four keys and each `error.type` value of `extproc.assessment` a typed string constant with a doc comment. Run `just telemetry-doc` and commit `docs/reference/telemetry.md`. Make sure that `TestReferenceIsCurrent` passes (`coding-standards/OPENTELEMETRY.md` section 10, `contracts/observability.md` "Telemetry reference", Principle XV).
- [X] T063 [US2] Run `just test-e2e-extproc`. Make sure that US2.1 to US2.8 and US1.3 in `tests/e2e/extproc/tool_assessment_test.go` pass. Make sure that the signal test of T056b passes (FR-006, FR-061, SC-004, SC-008, SC-009).

**Checkpoint**: The model interface operates in the request path. Each assessed call still waits for a person.

---

## Phase 4: User Story 3 — Keep the Human Decision When the Assessment Fails (P1)

**Goal**: Each failure keeps the call for a person. A second identical call causes no second model request. The system rules limit each policy result.

**Independent Test**: Run the cases US3.1 to US3.5 in `tests/e2e/extproc/tool_assessment_test.go` with each failure of the double.

### Tests first

- [X] T064 [P] [US3] Extend `internal/extproc/approval/cache_test.go` and `gate_test.go` for the pending lookup by principal, agent, tool name, and `arguments_hash`. A call with an added argument does not match. On a match, the status is `not_required`, and the create request has the description and the risk level of the policy result for that status. Extend the tests of `internal/domain/approval/toolpattern` for the canonical form: `1`, `1.0`, `1e0`, and numbers in nested values give one hash through the decoder of ExtProc and through the decoder of the broker, and the hash of each existing broker value does not change (FR-008, D-07).
- [X] T065 [P] [US3] Write tests in `internal/extproc/assessment/rules_test.go` for each row of `contracts/policy-assessment.md` section 4. For an `allow` result, the rules call the conditions of T096. Do not test each condition again: use one true case and one false case. Cover the description of the downgrade with and without an `approval_context`. Cover a denial after an error, a timeout, and an undefined result of the evaluation with the assessment outside `shadow` mode, and no change of the outcome for each of them in `shadow` mode. Cover an `allow` result of an evaluation that did not call the function, which proceeds in each mode. Cover the `shadow` case with a used result that is not `approval_required` and a failed broker read: no assessment and no change of the outcome (FR-009, FR-037, FR-041). Cover the two permit deadline rows: with the grant context enabled, an expired permit before the evaluation with the assessment gives HTTP 503 without an evaluation and without a create request, also in the `shadow` mode, and an expired permit before an automatic forward gives HTTP 503 without a forward (FR-046, `adrs/048-authzen-delegation-pip.md` §3). The rules return the description and the risk level that apply. The server does not use these two values before T119.

### Implementation

- [X] T066 [US3] Add the canonical form to the arguments hash in `internal/domain/approval/toolpattern`. Add `ArgumentsHash` to `Record` and a separate lookup for pending records in `internal/extproc/approval/cache.go`. Use it in `internal/extproc/approval/gate.go` before an assessment until T064 passes. On a match, set the status `not_required` and send the create request with the policy result for that status. A pending record never lets a call proceed (FR-008, D-07).
- [X] T067 [US3] Write the system rules in `internal/extproc/assessment/rules.go` until T065 passes. For an `allow` result, call the conditions of `conditions.go` (T096). Do not write the conditions a second time (FR-036, FR-037, FR-042, D-05).
- [X] T068 [US3] Use the rules in the approval branch of `internal/extproc/server/server.go`. Use only the action of the rules in this task. The gate gets the fallback description of today, until T119. Outside `shadow` mode, a `deny` result, an undefined result, an error, and a timeout of the evaluation with the assessment deny the call; in `shadow` mode, use the result of the evaluation in which the function returned `disabled`, and only record the evaluation with the assessment (FR-009, FR-037). Keep the two existing permit deadline checks of the branch. With the grant context enabled, check the permit deadline immediately before the evaluation with the assessment, and return HTTP 503 if it passed (SR-002, D-01, D-05, FR-046).
- [X] T069 [US3] Run `just test-e2e-extproc`. Make sure that US3.1 to US3.5 in `tests/e2e/extproc/tool_assessment_test.go` pass (SR-002). T095b proves SC-002 after the automatic approval path exists.

**Checkpoint**: No failure of the model interaction lets a call proceed or removes the decision of a person.

---

## Phase 5: User Story 1 — See a Description and a Risk Level for the Specific Call (P1) 🎯 MVP

**Goal**: A call that waits for a person gets the description and the risk level that the policy derived from the answers. The approval request has no new field.

**Independent Test**: Run the cases US1.1 to US1.4 in `tests/e2e/extproc/tool_assessment_test.go`.

### Tests first

- [X] T118 [P] [US1] Extend `internal/extproc/server/server_test.go`. After a complete assessment, the create request has the description and the risk level of the evaluation with the assessment. The create request has no field that the request of today does not have. In the `shadow` mode, the system sends the model request and evaluates the policy with the assessment, and the create request has the description and the risk level of the evaluation in which the function returned `disabled`. In the mode `disabled`, the create request equals the request of today (FR-009, FR-035, FR-036, FR-038).
- [X] T088 [P] [US1] Write `internal/extproc/assessment/example_policy_test.go`. It loads `examples/config/assessment-policy.rego` with the OPA library and evaluates it against the inputs and the assessments of journeys 1 to 3, and against each status without answers (`disabled`, `not_required`, `timeout`). It asserts the action, the description, and the risk level of each journey, and that each description is a constant text of the policy (FR-039). With the answers of Journey 2 unchanged, it varies the arguments: `eng.example.com` and `Example.COM` proceed; `thirdparty.example.net`, `example.com.attacker.test`, `notexample.com`, an absent domain, a domain that is not a string, an absent `transfer_ownership`, and `transfer_ownership: true` each give `approval_required` and no low risk level or internal description (R-09).
- [X] T088b [US1] Write `examples/config/assessment-policy.rego` from `spec.md` Journey 1, step 3, until T088 passes. Add the file to `examples/config/README.md` (Principle VII).
- [X] T136 [US1] Write the Rego unit tests `examples/config/assessment-policy_test.rego` for the example policy. Each test replaces the rule `assessment` with a fixed object and does not replace the function. Write a Go test that runs them with the test runner of the OPA library and the capabilities file of T135, and that fails if the example policy has more than one call of the function (SC-010, `contracts/policy-assessment.md` section 5).

### Implementation

- [X] T119 [US1] Give the description and the risk level that the rules of T067 return to the gate in `internal/extproc/server/server.go` until T118 passes. Before this task, the gate gets its fallback description (T068). In the `shadow` mode, give the gate the result of the evaluation in which the function returned `disabled`. Use the existing fields of `approval.Invocation`. Do not change `internal/extproc/approval/client.go` (FR-035, FR-038, D-16).
- [X] T120 [US1] Write `docs/guides/assess-tool-calls.md`. Describe the organization values and the default question set. State that the system sends the tool name and the full arguments of each assessed call to the decision endpoint while assessment is enabled (SR-006). Give the authoring rules for questions in the configuration with one correct and one incorrect question for each rule, and an annotated organization description and question set. Give the rules for a policy description: constant texts, and no argument value or answer value. State the residual risks of SR-010. Describe the policy function: a policy asks for the assessment with `aib.assessment()`, reads it in one rule, needs no rule that starts an assessment, and decides for each status. Show the capabilities file with `opa check`, `opa test`, and Regal, and a unit test that replaces the rule `assessment` (`contracts/policy-assessment.md` sections 1 and 5). State that the decision record of the service has the answers of each assessed call. Show how to find the outcome of a call from the mode, the result code, the action, and the status of that record, with the table of `contracts/observability.md`, and state the limit for a permanent denial. State that the decision log of the policy engine also has the full policy input if an OPA configuration file enables it (FR-060). Give the mask of `contracts/observability.md` for the three places of the arguments (`/input/mcp/arguments`, `/input/parsed_body/params/arguments`, and the full string `/input/attributes/request/http/body`), and state that it applies to each evaluation, the stopped evaluation included (D-12). State that the log entry of an evaluation that called the function has the assessment in `nd_builtin_cache`. T128 verifies the mask. In the outcome table, state the three cases without a row, including a stale approval state whose broker read failed before the forward, and direct the operator to `assessment.outcome` for the selected path (FR-060).
- [X] T128 [P] [US1] Write `internal/extproc/authorization/decision_log_mask_test.go`. Load the OPA SDK with decision logs to a capturing plugin and the mask of `contracts/observability.md`. Evaluate a stopped evaluation and an evaluation with the assessment of one `tools/call` whose arguments contain a synthetic marker. Serialize each captured decision log event and make sure that the marker is in neither event, that the second event has the assessment in `nd_builtin_cache`, and that the event lists the three erased paths. The ExtProc logger test cannot check this, because OPA writes the decision log (D-12, FR-061). State that the default questions and the example thresholds have no measured results, and that the decision logs of the policy engine contain the call and the answers for an analysis outside the product (FR-027, FR-039, FR-061, SR-008, SR-010). Add `'guides/assess-tool-calls'` to the category "Guides" in `assets/docusaurus/sidebars.js`, after `'guides/agentgateway-token-exchange'`. The sidebar is not generated.
- [X] T121 [US1] Run `just test-e2e-extproc`. Make sure that US1.1, US1.2, and US1.4 in `tests/e2e/extproc/tool_assessment_test.go` pass (SC-001). Run `just test-e2e-backend` and make sure that the two journey cases of T131 pass.

**Checkpoint**: The modes `shadow` and `guidance` operate. Automatic approval is not possible at this point.

---

## Phase 6: User Story 4 — Let Harmless Calls Proceed Without a Person (P2)

**Goal**: A call proceeds without a person only if all conditions of FR-041 are true. The existing decision record has the answers.

**Independent Test**: Run the cases US4.1 to US4.3 in `tests/e2e/extproc/tool_assessment_test.go` with the example rule.

### Tests first

The tests and the code of the conditions are T093 and T096 in Phase 2.5.

- [X] T095 [P] [US4] Extend `internal/extproc/approval/cache_test.go` for a lookup of a permanent denial. The lookup only reads. It reserves no `once` approval (D-15). The lookup reports three results: a denial, no denial in fresh state, and unknown for state older than `tool_approvals.max_staleness` without a held denial. A held permanent denial is a denial also in stale state. Unknown is never a miss. For a pair without approval records, the lookup uses the time of the last accepted broker read of the principal: after a gate read that returns no records for the pair, the lookup reports no denial in fresh state while the long-poll sync lags, and unknown after `tool_approvals.max_staleness` (D-15). In `internal/extproc/approval/gate_test.go`, unknown state with a failed broker read does not forward the call automatically and sends it to the approval path, and a successful read that returns a permanent denial denies the call. For the failed read, assert that the second record "opa authorization decision" keeps the action `allow` and the status `complete`, that the span `extproc.assessment` and the counter have `assessment.outcome: human_review`, and that the upstream gets no call. Then cover the approval path after the failed read. It makes no further broker read. It matches the call again against the held cache: with no match, it creates one pending approval; with a permanent denial that the sync delivered during the assessment, it denies the call with no create request, no consume request, and no forward; with a matching approval that the sync delivered, it applies that approval as in `036-extproc-approval-cache-and-gate` and consumes a `once` approval. Age the cache past `tool_approvals.max_staleness` after the sync delivered the decision and before the match: a held permanent denial still denies the call with no create, consume, or forward; a held approval does not let the call proceed, and the gate creates a pending approval. Keep the case of a failed gate read before the assessment: the call is denied with no assessment and no approval (`036-extproc-approval-cache-and-gate`, "Broker authority and cache freshness"). A failure of the later create request stays a separate case, as `contracts/observability.md` states.
- [X] T095b [P] [US4] Write the table-driven test `internal/extproc/server/assessment_failure_test.go` for SC-002. Each row uses the `auto_approve` mode and a policy that allows the call. Use a minimum of 20 failure conditions: a timeout, a refusal, a missing answer, an empty answer list, a malformed body, an answer with a wrong type, a probability out of range, an omitted probability, a `null` probability, an omitted or `null` level probability, an omitted or `null` level value, a wrong level count, a wrong level label, a missing level value, a wrong total of a scale, an unknown answer name, a duplicate answer name, an HTTP error, a redirect, a closed connection, a response that is too large, the limit of requests in progress, an absent model value, a missing definition, an oversized context, an error in the second evaluation, a timeout in the second evaluation, and, with the grant context enabled, a permit that expires during the model request. No row lets the call proceed (SC-002, SR-002, FR-046).
- [X] T137 [P] [US4] Write `internal/extproc/server/assessment_revision_test.go` with the OPA SDK and a bundle server. Start an evaluation with a first bundle that reads the assessment. While the decision double holds its response, serve and activate a second bundle with different content, and wait for the activation. Release the response. The outcome of the call is the result of the second bundle with the assessment, and no value of the stopped evaluation has an effect. Add a case in which the second bundle does not call the function and returns `allow`: the call proceeds as before this feature, in the `guidance` mode also (FR-041, D-05).
- [X] T095c [US4] After T095b, add a delay case for SC-005 to `internal/extproc/server/assessment_failure_test.go`. Use the `auto_approve` mode. The decision double answers inside `request_timeout`, and the evaluation with the assessment returns `allow`. Measure the added delay of the call. It is at most `request_timeout` plus the policy evaluation timeout. With the defaults, that is 600 ms. Permit a tolerance of 200 ms for the scheduler of the test machine (SC-005). Add four cache cases with the decision double near the end of `request_timeout`: fresh cache state (no broker read; proceeds); stale state with a broker read that succeeds inside the rest of the budget (one read; proceeds); stale state with a broker read that is slower than the rest of the budget (one read, cancelled at the deadline; goes to the approval path); and stale state with a failed read (one read; goes to the approval path). For each case, assert one gate read before the assessment, the number of reads for stale state (zero or one), no further read on the approval path, and no upstream forward on the approval path. Measure the time until the forward or until the create request separately from the time of the whole call, and assert the bound of SC-005 for both (FR-042, D-15).
- [X] T130 [P] [US4] Extend the fake-clock tests in `internal/extproc/server/review_remediation_test.go` for the approval path after an assessment, with the grant context enabled and the `guidance` mode. The sync delivers a matching `once` approval during the model request, and the permit expires during the evaluation with the assessment. Expect HTTP 503 with no reservation, consume request, create request, or forward. Assert one span `extproc.assessment` and one counter increment with `assessment.outcome: denied`, no `human_review` increment, no span `extproc.approval.gate`, and the log event `extproc.grant_context.permit_expired`. Repeat the expiry case in the `shadow` mode with the same outcome. Keep a case in which the permit expires during a consume request that started before the deadline and succeeds: the call proceeds (`048-authzen-delegation-pip` §10, FR-046).

### Implementation

- [X] T098 [US4] Add the read-only denial lookup to `internal/extproc/approval/cache.go` until T095 passes. Record the time of each accepted broker read for each principal in `ReplaceForPrincipal`, and use it for the freshness of a pair without an entry (D-15).
- [X] T129 [US4] Add the match against the held cache before `Gate.CreatePending` to `internal/extproc/approval/gate.go` and use it on the approval path after an assessment in `internal/extproc/server/server.go`, in each mode, until the approval-path cases of T095 and T130 pass. Call `grantContextExpired` immediately before the match, before a reservation, consumption, or creation. Do not use `Cache.Match` alone, because it returns a miss for stale state before it looks at denials: use the denial lookup of T098 first, then the find step of T001 without a broker read only in fresh state (FR-042, FR-046, D-01, D-15).
- [X] T099 [US4] Add the automatic approval path to the approval branch in `internal/extproc/server/server.go` until T095b, T095c, and T137 pass (SC-002, SC-005). The conditions apply only to an `allow` result of an evaluation that called the function, and they include fresh approval state for the denial lookup (D-05). The sequence is the conditions, the denial lookup, the permit deadline check with the grant context enabled, and then the forward of the call. A matching permanent denial denies the call (FR-042). An expired permit gives HTTP 503 (FR-046). In the modes `shadow` and `guidance`, keep the call for a person. A call that proceeds creates no approval record (FR-041, FR-044, FR-045, DB-004).
- [X] T100a [US4] Update `docs/guides/token-exchange-gateway.md` (minimum agentgateway release `v1.7.0`, and that in `auto_approve` mode an `approval_required` call can proceed without a pending approval or elicitation), and qualify `docs/introduction/why.md` and `docs/reference/token-exchange.md` by mode so they no longer state that every `approval_required` call waits for a person (FR-041, D-14).
- [X] T101 [US4] Run `just test-e2e-extproc`. Make sure that US4.1 to US4.3 in `tests/e2e/extproc/tool_assessment_test.go` pass. Make sure that the signal test of T056b passes with the automatic approval cases (FR-061).

**Checkpoint**: All four user stories operate. Automatic approval stays disabled by default.

---

## Phase 7: Constitution Compliance and Completion

**Purpose**: Make sure that the feature obeys the constitution and that the documents agree with the code.

### Design phase verification

- [X] T102 Make sure that each task and each change refers to a requirement of `spec.md`. Make sure that no change is unrelated to the feature (Feature Scope).
- [X] T103 Make sure that `ARCHITECTURE.md` has the glossary terms and the trust boundary. Make sure that the ADR of T014 is Accepted, names the decisions that it supersedes, and agrees with the code. Make sure that `examples/config/README.md` refers to each new example. Make sure that the PR description records the stakeholder re-confirmation of the amended contracts and explicit maintainer approval of the scoped Principle VII exception for YAML-only `authorization.assessment.questions` (T020, T132). Make sure that the Helm chart has no key of the feature, because it does not deploy ExtProc (`adrs/011-extproc-standalone-binary.md`, Principles II, V, VII).
- [X] T104 Make sure that the feature diff has no change under `api/`, `docs/api/`, `migrations/`, `internal/adapters/`, `internal/domain/storage/` apart from T002a, and `web/` (API-001, API-005, DB-001, FR-038, D-16). The files of T137 are the only exception. Make sure that the approvals of T020 and T132 are in the pull request (Principles IV, IX, X).
- [X] T105 Make sure that `tests/e2e/extproc/tool_assessment_test.go` contains exactly 22 cases, one for each scenario. Each case has its scenario identifier, and no case is pending or skipped. The case of T056b is in its own file and is not a scenario case (Principle XIII).
- [X] T105a Make sure that each journey of `spec.md` refers to its scenarios. Make sure that the configuration, the HTTP exchanges, and the default question set agree with the requirements, the contracts, and the code (Principle XIV).

### Stored approvals and reviewed arguments (added 2026-12-27)

- [X] T137 Write failing tests, then make sure that a stored approval covers no call with an argument that the person did not review (FR-063, `adrs/20261227-072128-approval-covers-reviewed-arguments.md`). Add `reviewed_argument_names` to `ToolApprovalSummary` in `api/enduser/openapi.yaml` (3.4.0) and to `internal/adapters/http/handlers/approval/sync_handler.go`. Compare the names in `internal/extproc/approval/cache.go`. Correct the text of specs 024 and 026.
- [X] T138 Correct the sentence about `nd_builtin_cache` in `contracts/observability.md`. The stakeholder gave the approval on 2026-12-27.

### Review of 2026-12-29

- [X] T139 Write failing tests, then deny a `tools/call` request with arguments that are not an object, and a tool name or arguments with invalid UTF-8 or an unpaired surrogate, in each mode and before the policy evaluation (FR-016). Update `docs/guides/token-exchange-gateway.md`.
- [X] T140 Write failing tests, then give the status `timeout` to answers whose validation ends after the deadline (D-04).
- [X] T141 Write failing tests, then ignore an unfinished event and a server request with the same identifier in a `tools/list` response (FR-013).
- [X] T142 Write failing tests, then deny a batch if the policy asked for the assessment of a tool call in it and returned `allow` (FR-065, US4.5).
- [X] T143 Write failing tests, then send the identical call to a person after a denial that is not permanent (FR-064, US4.4).
- [X] T144 Write failing tests, then read the broker before the gate creates a pending approval if the gate has no confirmed miss (FR-042, D-15).
- [X] T145 Write failing tests, then record failed model requests and failed approval reads, and record a canceled call and an unreadable credential file with their own reasons (`contracts/observability.md`).
- [X] T146 Correct the text of `params_pattern` in `api/enduser/openapi.yaml`, the contracts, the ADRs, the guide, the assurance case, `ARCHITECTURE.md`, and `internal/extproc/AGENTS.md` (FR-041 to FR-044, FR-063).
- [X] T147 Add the journey of FR-063 with the real broker to `tests/e2e/extproc_approval_journey_test.go`. Run US3.3 in the `auto_approve` mode with the call of US3.1.

### Review of 2026-12-31

- [X] T148 Write failing tests, then ask the gateway for the response body of an observed listing, and verify each `responseBodyMode` of agentgateway in `tests/e2e/extproc/assessment_gateway_verification_test.go` (D-02).
- [X] T149 Write failing tests, then deny a tool call whose `name` or `arguments` member has a different case (FR-016).
- [X] T150 Correct the text about a server whose data must not go to the decision endpoint in `spec.md`.
- [X] T151 Write failing tests, then apply the case check of T149 to `tools/call` messages only, in each order of the members.

### Implementation phase verification

- [X] T106 Run the signal test of T056b and the telemetry tests of T056a on the complete feature. Make sure that no log record, span, or metric attribute contains an argument value, a definition text, a question text, or the credential of the fixtures (FR-061, SR-007).
- [X] T107 [P] Update `internal/extproc/AGENTS.md`: the new package, the configuration table, the response observation, the policy function `aib.assessment()` with the rule that a policy reads it in one rule, and a note at the fail-closed OPA rule that the stop of an evaluation at the function is not an error and that the rule itself does not change (FR-037, `adrs/20261124-212043-decision-model-assessment.md`). Update "What is Instrumented" in `docs/configuration.md` (Principle XV).
- [X] T108 [P] Update `docs/resources/assurance-case.md`. Add the trust boundary to the decision endpoint. Add the tool definition as input that the server controls. Add the controls of the security requirements of `spec.md` (SR-011). Add the residual risks of SR-010 and the rule for policy descriptions (SR-008).
- [X] T109 Review the feature code against `coding-standards/LOGGING.md` (including the scoped section 2.2 and section 6.2 exceptions for ExtProc's `opa authorization decision` record added in T031) and `coding-standards/OPENTELEMETRY.md` (including `error.type` on `extproc.assessment` error paths and the scoped section 3.6 exception for the decision-endpoint `traceparent`-only client added in T032) with their review checklists. Make sure that no automated check is disabled (Principle XV).
- [X] T109a Make sure that the tests, the contract entries, and the registry entry that the two standards require exist: the credential is absent from log records and spans, no signal of the feature contains a principal, a test asserts the attribute set of each instrument, `contracts/observability.md` lists each instrument, `coding-standards/OPENTELEMETRY.md` has the namespace `assessment`, and `docs/reference/telemetry.md` is current with a description of each new span and attribute key (T124, Principle XV).
- [X] T110 Make sure that the default mode is `disabled`. Make sure that each failure path keeps the call for a person or denies it. Make sure that `internal/extproc/assessment/` contains no cryptography (Principles I and III, SR-001 to SR-003). Make sure that no type of that package has a field that holds an Assessment Context or a response body of the model after the call, and that no cache or package variable keeps one (SR-007).
- [X] T111 Make sure that `internal/extproc/assessment/` imports no broker adapter (Principle VI).
- [X] T111a Make sure that `cmd/extproc-token-exchange/root.go` is the only place that connects the assessment parts. Make sure that the broker has no new wiring and no behavior change. The only changed broker file is `internal/domain/storage/tool_approval.go` of T002a, where `ComputeArgumentsHash` calls the leaf package (Principle XII, `adrs/011-extproc-standalone-binary.md`, D-07).
- [X] T112a Make sure that each behavior of the feature has a test that was written before it. Make sure that the tests changed only in small parts during implementation. Make sure that no Bash script validates code correctness. Evidence of a failed run is not necessary (Principle VIII).
- [X] T114 Do a security review of the feature diff in `internal/extproc/` and `internal/domain/approval/`. Correct each finding that blocks a safe release. Record the result in the pull request (Principle I).
- [ ] T115 Do the ten steps of `quickstart.md`. Record the real results and each prerequisite that was not available. Record the result for each success criterion of `spec.md`.
- [X] T116 Run `just verify`, as `CONTRIBUTING.md` requires. Run `just test-e2e`. Record the commands and their results in the pull request.
- [X] T117 Make sure that `spec.md`, `plan.md`, `research.md`, `data-model.md`, and the contracts agree with the final code. Keep the Simple English rules in each changed document.

---

## Dependencies and Execution Order

```mermaid
flowchart TD
  P0["Phase 0 refactoring T001-T003"] --> P2["Phase 2 design gates T013-T033, T025a, T122, T123, T132"]
  P1["Phase 1 setup T004-T012"] --> P2
  P2 --> F["Phase 2.5 foundations T034-T053, T093, T096, T133-T135"]
  F --> US2["US2 T054-T063, T124"]
  US2 --> US3["US3 T064-T069"]
  US3 --> US1["US1 T088, T088b, T118-T121, T136"]
  US1 --> US4["US4 T095-T101, T095c"]
  US4 --> N["Phase 7 compliance T102-T117"]
```

- **Phase 0 and Phase 1** have no dependency and can run at the same time. T005 comes before T007 and T007a. T002a comes before T066.
- **Phase 2** blocks all behavior. T013, T014, and T015 change `ARCHITECTURE.md` and run one after the other. T025a comes before T025. T025 comes before T026, because they change one file. T029 follows T026. T017 comes before T016 and T038.
- **Phase 2.5** follows Phase 2. Each implementation task follows its test task. T037 follows T036 in one file. T038 follows T035, because the two tasks change the same files. T096 follows T093. In US2, T062 comes before T061, because T061 calls the startup event of T062, and T124 follows T062.
- **US2 and US3** supply the request path. US2 builds it, and US3 makes it safe for failures.
- **US1** follows US3. It gives the approver the description and the risk level of the policy. T088, T088b, and T120 do not depend on US2 and US3 and can start after Phase 2.
- **US4** follows US1. T099 follows T095b, T095c, T098, and T137.
- **Phase 7** follows all stories.

Tasks that change `internal/extproc/server/server.go` must run one after the other: T002, T058, T060, T062, T068, T119, T099. The same applies to `tests/e2e/extproc/tool_assessment_test.go` (T025, T026) and to `internal/extproc/approval/cache.go` (T066, T098).

## Parallel Execution Examples

### Foundations

After T035, these test tasks use different files and can run at the same time: T036, T041, T043, T045, T047, T049. T093 can run at the same time as T052.

### User Story 2

T054, T055, T056a, and T056b use different test files and can run at the same time. T058 and T060 change one file and run in sequence. T125 can run at the same time as T055, and T126 follows T125.

### User Stories 1 and 4

T118 and T088 use different files and can run at the same time. T088b follows T088. T120 can run at the same time as T119. For US4, T095 and T095b can run at the same time. T095c follows T095b in one file. T137 and T128 use their own files. T133 and T135 can run at the same time; T134 follows T133. T136 follows T088b and T135. T129 follows T095, T098, and T130 and comes before T099.

## Implementation Strategy

One pull request delivers the full feature. Do the phases in this sequence:

1. Complete Phase 0, Phase 1, and Phase 2 (T020 contract re-confirmation and Principle VII exception approval, and the T132 re-confirmation are complete).
2. Complete the foundations.
3. Complete US2, then US3, then US1, then US4.
4. Complete Phase 7, and do the ten steps of `quickstart.md`.

The stakeholder approved the three contracts of API-006, re-confirmed their post-approval
amendments, and explicitly approved the scoped Principle VII exception on 2026-12-12 (T020).
The stakeholder re-confirmed the amendment of the policy contract of 2026-12-22 on 2026-12-23
(T132).
The ADR of T014 has the status Accepted.

Automatic approval is a part of the delivery. It stays disabled by default.

## Notes

- Commit after each task or each small group of tasks. Commit Phase 0 apart from the feature.
- If a test shows a defect in a completed task, add a test for the defect before you correct it.
- Do not make an assertion weaker to make a case pass.
- Stop at each checkpoint and validate the story on its own.

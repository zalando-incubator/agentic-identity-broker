# Tasks: OPA authorization for token exchange

**Input**: `specs/20261211-123753-opa-token-exchange/`.
**Prerequisites**: `spec.md`, `plan.md`, `research.md`, `data-model.md`, `contracts/`, and the maintainer approval supplied to the implementation session.
**References**: Feature-document references below are relative to this directory; source and test paths are relative to the repository root. Read only the cited feature sections for each task, plus the nearest applicable `AGENTS.md` and the source being changed.
**Tests**: Mandatory TDD (Principles VIII, XIII): write compiling tests, observe meaningful failures, implement, then refactor with minimal test changes. Red-run evidence is not required. Run evidence belongs only in the implementation session's result, never in feature files. Already-working compatibility/security regressions may stay green; do not manufacture red failures.
**Organization**: Shared design and acceptance tests precede implementation; each story then has its own unit/HTTP test-first increment and independent validation. All tasks start unchecked; nothing here records an approval or a passing test.

## 🔒 Feature Scope [MANDATORY]

Every task cites a requirement, scenario or binding constitutional constraint. Only third-party exchange, AuthZEN evaluation, approval caller authorization, narrow ExtProc caller-policy denial recognition, shared broker OPA infrastructure, configuration, deployment and associated documentation/tests are in scope. CEL identity extraction and agent-subject rejection remain mandatory. No ExtProc change beyond the approved denial consumer, workflow, constitution, new dependency, schema, UI or token-claim change is authorized by these tasks.

Before implementing a sign-off-dependent task, check the supplied approval against `plan.md:285-303`. Approval of the configuration item must cover its corrected file/environment/CLI/Helm contract. An uncovered item remains unchecked; continue independent covered work. Never infer approval from this task list or the ADR's Accepted status. Keep `spec.md` and `plan.md` unchanged during implementation.

## Phase 1: Setup (Shared Infrastructure)

- [ ] T001 Verify the supplied approval covers ADR-TXOPA, then move `adrs/20261211-131810-opa-token-exchange-authorization.md` from this feature into repository `adrs/20261211-131810-opa-token-exchange-authorization.md`, retaining Status Accepted and repairing its destination-relative links; record only the approval actually supplied by the workflow (Principle II; `plan.md:285-303`, ADR draft `adrs/20261211-131810-opa-token-exchange-authorization.md:1-190`). Do not alter already merged ADRs, including supersession back-references. Add the new decision to the root `AGENTS.md` ADR index and record all superseded clauses in the new ADR instead (F3). Before any feature code, merge the already-fetched `origin/main` into the branch with a merge commit (no rebase) so `20261211-142229-capability-object-metadata` and the `portbypass`, `routingwiring` and `testcanfail` analyzers apply (`plan.md:58`).

## Phase 0: Pre-implementation Refactoring

**Purpose**: After T001, isolate structural changes in a behavior-preserving commit before feature-code commits. This phase is intentionally executed after setup; numbering retains the template's refactoring phase name. No separate PR, new policy behavior, signal rename or test expectation change.

- [ ] T002 Generalize `internal/ports/impersonation_policy.go` to `internal/ports/policy.go`, rename engine/location types in `internal/ports/config.go` and the adapter constructor in `internal/adapters/policy/opa/source.go`, introduce the copied impersonation-only consumer descriptor without changing signals, and update existing impersonation, adapter, builder and test callers per `contracts/internal-contracts.md:8-32` (FR-004, Principle VI). Move `PolicySourceFactory` to `internal/ports/policy.go` and extract `ValidateOPAEngine` beside `OPAEngineConfig` in `internal/ports/config.go`; update both consumer validators to call the common validator, preserving impersonation error text through wrappers and consumer-neutral relative-field errors. Neither factory nor validator imports a consumer domain. Preserve redaction, typed errors and mapstructure tags; canonical constraints: `data-model.md:15-17,35-37` (`PolicyInput.type`, `PolicyInput.context`, `PolicyInput.version`, `PolicyInput.attributes`, `PolicyInput.parsed_path`, `PolicyInput.parsed_query`, `PolicyInput.parsed_body`, `PolicyInput.truncated_body`, `PolicyRevision.Label`, `PolicyRevision.AdmissionID`, `PolicyDecision.action`).
- [ ] T003 Extract `internal/domain/impersonation/policy_input.go` envelope and Agent projection into `internal/domain/policyenvelope/`, update impersonation callers and move/reuse the existing shared-vector tests without changing assertions (`research.md:119-133`, `contracts/internal-contracts.md:8-32`; FR-005). Apply `data-model.md:14,34` constraints for `RequestAttributes.Method`, `RequestAttributes.Path`, `RequestAttributes.RawQuery`, `RequestAttributes.Protocol`, `RequestAttributes.ContentType`, `RequestAttributes.Headers`, `RequestAttributes.Form`; preserve exclusions and no ExtProc import.
- [ ] T004 Extract the existing Grant Context projection from `internal/domain/tokenexchange/evaluation.go` into `internal/domain/tokenexchange/grant_context.go` as one `projectGrantContext` function used by both engines, without changing when existing CEL code calls it or its canonical-ID query count; keep all current evaluation tests unchanged (`research.md:101-117`; FR-008). Preserve `data-model.md:21,42` constraints for `GrantContext.Subject`, `GrantContext.Agent`, `GrantContext.Resource`, `GrantContext.Grant`, `GrantContext.PermissionSets`, `GrantContext.GrantedCapabilities`.
- [ ] T005 Run `just check`, `just test`, `just test-integration-postgres` and `just test-e2e-backend` against the refactor, keeping existing outcomes and impersonation telemetry expectations unchanged; regenerate `docs/reference/telemetry.md` with `just telemetry-doc` and commit the behavior-preserving changes separately before adding feature logic (`plan.md:18-21,247-269`; Principles II, VIII, XV). Only identifier/path adjustments are allowed in existing tests.

**Checkpoint**: Existing tests pass unchanged in meaning; refactor has its own commit.

## 🔒 Phase 2: Design Preconditions (Blocking Prerequisites) [MANDATORY]

**Purpose**: Complete domain, configuration, API, database, concrete spec-journey, and E2E design before implementation. This phase blocks foundational and story behavior changes; test-only setup and minimal compiling scaffolding are permitted for semantic red runs.

### Phase 2a: Domain Model & Glossary [MANDATORY]

- [ ] T006 Reconcile `ARCHITECTURE.md` glossary, policy-consumer table, token-exchange flow, AuthZEN boundary and API version description with `data-model.md:9-42,68-116`, `research.md:74-117` and the moved ADR (FR-002–FR-008; Principles II, V). Document the four new terms and changed existing terms, first-held-error invariant, per-engine immutable revisions, no new aggregate/event/entity ID, and no new constant-time guarantee.

### Phase 2b: Configuration Design [MANDATORY]

- [ ] T007 Create `examples/config/token-exchange-opa.yaml` and `examples/config/opa/token-exchange/` managed bootstrap, local/default-deny Rego and bundled governance data; reference them from `examples/config/README.md` (FR-013, CFG-001–CFG-004; `contracts/token-exchange-opa-config.yaml:9-131`, `contracts/policy-input-decision.md:110-139`). Show all defaults/ranges, both mutually exclusive sources and a separate approval branch; never include usable secrets.
- [ ] T008 Confirm the broker Helm design in `charts/agentic-identity-broker/values.yaml`, `values.schema.json`, `templates/configmap.yaml` and `README.md` against `contracts/token-exchange-opa-config.yaml:98-131` before implementing T026 (Principle VII, CFG-001). Use existing extra volumes/mounts, conditional engine-block rendering and unchanged impersonation ownership; no standalone ExtProc settings enter the broker ConfigMap.

### Phase 2c: API Design [MANDATORY]

- [ ] T009 Check supplied stakeholder approval for API-EVAL-DENY, API-EVAL-FAULT, API-TOKEN-DOC, D-APPROVAL, D-EXTPROC and API-EXTPROC, then apply `contracts/openapi-enduser-delta.yaml:9-110` to `api/enduser/openapi.yaml` and render corresponding `docs/api/` guidance before response implementation (API-001–API-005; Principles IV, X). Use End-User API 2.4.0, preserve existing denial/permit schemas and non-OPA statuses; Admin API and request shapes are unchanged. Document the ExtProc immediate response in end-user guidance, not as a broker route. Record the supplied approval reference without inventing sign-off.

### Phase 2d: PostgreSQL Schema Design [MANDATORY]

- [ ] T010 Verify no schema, repository storage shape or migration is needed in `migrations/` or `internal/adapters/storage/postgres/`; retain focused existing reader ports and production-migration-backed tests (`data-model.md:5-7`, `plan.md:51-56`; Principle IX, ADRs `20261204-150000-postgres-only-storage` and `20261210-160625-embedded-postgres-test-servers`). Do not add a persistence entity or boilerplate CRUD.

### Phase 2e: Frontend/Design System Review

Not applicable: `spec.md:115-117,511-519` excludes UI and newly minted JWT changes. No components, browser scenarios, screenshots or Wireloom edits are needed for this feature. Existing frontend regressions remain part of the final repository gate.

### Phase 2f: E2E Acceptance Test Design [MANDATORY]

- [ ] T011 Review `spec.md:113-424` Journeys 1–4 against `contracts/policy-input-decision.md:10-139` and `contracts/openapi-enduser-delta.yaml:9-110`, and carry their exact synthetic values and observable outcomes into `tests/e2e/fixtures/opa_token_exchange.go` (Principle XIV). Check real configuration keys, HTTP statuses/headers/bodies, opaque-token output and context parity; do not fabricate UI or JWT-minting requirements.
- [ ] T012 Build `tests/e2e/opa_token_exchange_harness_test.go` using production `tests/e2e/bootstrap/`, existing `opa_impersonation_harness_test.go` patterns and reusable bundle helpers under `tests/e2e/helpers/` (`plan.md:181-245`; Principles VIII, XIII). Supply in-process bundle server, deterministic governed Agent/Service/capability fixtures, trusted assertion issuer, isolated PostgreSQL clone, deferred cleanup, controlled admission/deadlines, and log/span/metric capture without test-only production APIs or direct service wiring. Name the outer Describe `OPA token-exchange authorization` and the story Contexts `Story 1` through `Story 4` so the focused validation commands below select exactly those journeys.
- [ ] T013 Write the six complete Story 1 `It` blocks in `tests/e2e/opa_token_exchange_authorization_test.go` for Scenarios 1.1–1.6 (`spec.md:31-46`, `plan.md:196-205`; FR-001, FR-003, FR-006–FR-010). Assert exactly one decision, opaque provider token only on allow, identical denial with/without grant, consent recovery on allowed missing grant, no decision for invalid target, and hidden/released post-Service failures.
- [ ] T014 Write the five complete Story 2 `It` blocks in `tests/e2e/opa_token_exchange_authorization_test.go` for Scenarios 2.1–2.5 (`spec.md:48-62`, `plan.md:206-210`; FR-008, FR-010, FR-014). Use fixture-built `data.expected.context` and a policy comparing it to input, verify permit freshness and existing shape, no consent or permit context on policy deny, allowed grant denial, actual-endpoint divergence, and approval create/sync allow followed by deny. Also write the complete container-free consumer Scenario 2.6 in `tests/e2e/extproc/opa_token_exchange_denial_test.go`, using real broker + gRPC ExtProc: header-only/body-bearing, present/missing grant and concurrent exchange success/error, terminal no-consent 403, no denial cache/local policy/approval/forwarding (FR-015, API-EXTPROC; `contracts/openapi-enduser-delta.yaml` x-extproc-policy-denial). Write exactly one consumer `It` with those table variants so all 24 scenarios map one-to-one; T054 implements the consumer.
- [ ] T015 Write the four complete Story 3 `It` blocks in `tests/e2e/opa_token_exchange_authorization_test.go` for Scenarios 3.1–3.4 (`spec.md:65-78`, `plan.md:212-215`; FR-009, FR-010, SR-004, SR-006). Keep each scenario's invalid/error variants inside its own `It`; assert 500/503 bodies and diagnostics, no consent/provider access/fallback, request-correlated cancellation, and ignored extra decision members.
- [ ] T016 Write the eight complete Story 4 `It` blocks in `tests/e2e/opa_token_exchange_authorization_test.go` for Scenarios 4.1–4.8 (`spec.md:80-99`, `plan.md:216-223`; FR-002, FR-004, FR-011–FR-013, CFG-001–CFG-004, SR-003–SR-006). Exercise independent engines, exact-rule admission and retention, liveness/startup/readiness, invalid config, restricted bootstrap/containment/built-ins, local read-once/restart, unchanged CEL and captured signal redaction.
- [ ] T017 Verify all 23 broker acceptance tests compile and execute, with semantic failures for new missing behavior after `just web-build` and `just postgres-prefetch`, using `ginkgo -v --label-filter="!performance && !docker" --focus="OPA token-exchange authorization" ./tests/e2e/`; add only minimal compiling scaffolding in the cited production files if necessary (Principles VIII, XIII; `plan.md:225-245`). Ensure `Describe → Context → It`, one explicit spec/scenario comment per `It`, fresh fixtures/servers, reachable failure assertions, no pending/skip markers, no fixed sleeps and no red-phase comments. Scenario 4.7 and already-working CEL/security regression variants may remain green; never manufacture a failure or break existing behavior to satisfy this checkpoint. Embedded PostgreSQL is not a container dependency. Also compile and execute Scenario 2.6 with `ginkgo -v --skip-file="agentgateway.*_e2e_test.go" --focus="OPA token-exchange authorization.*Story 2" ./tests/e2e/extproc/`, requiring semantic red for the missing consumer behavior; existing security regressions may stay green.

### Phase 2g: Observability Design [MANDATORY IF TELEMETRY]

- [ ] T018 Read `coding-standards/LOGGING.md` and `coding-standards/OPENTELEMETRY.md`, then reconcile `contracts/observability.md:12-103` with `docs/reference/telemetry-descriptions.yaml` and the existing `token_exchange` namespace registry before signal implementation (Principle XV, SR-004). List all new instruments and bounded action/input-type/reason sets, audit fields, credential boundaries and typed-principal safety tests; register a namespace only if actually new, documenting any standard amendment and rationale in the PR description, never suppressing enforcement.

**Checkpoint**: Approved contracts installed, glossary/examples/deployment design reconciled, no schema/UI changes, and all 24 acceptance tests written before feature logic. No approval is implied by reaching this checkpoint.

## Phase 2.5: Foundational Infrastructure

**Purpose**: Build shared configuration, engine lifecycle and caller-policy wiring; behavior for stories follows only after their local red tests. Entity boilerplate (Phase 2.7) is omitted because no new persisted entity is introduced.

- [ ] T019 [P] Add table-driven validation tests in `internal/domain/tokenexchange/authorization_config_test.go` for default CEL, OPA source exclusivity, inactive blocks, identifiers, absolute paths and inclusive duration boundaries plus immediately-outside values (`contracts/token-exchange-opa-config.yaml:9-73`, `research.md:29-72`; CFG-001–CFG-004). Include both loader and programmatic invalid-config paths, asserting key names without supplied values. For both timeouts cover omitted/programmatic zero and explicit zero selecting bounded 30s/100ms effective deadlines, negative values and zero never disabling cancellation; test the shared `ports.ValidateOPAEngine` source/path/startup checks for both consumers.
- [ ] T020 [P] Add loader/source-precedence tests in `internal/config/token_exchange_opa_test.go` and CLI tests in `cmd/agentic-identity-broker/token_exchange_opa_test.go` (`contracts/token-exchange-opa-config.yaml:55-73,106-125`; Principle VII). Cover every mapped flag/environment variable, explicit flag > environment > file > default, unchanged/unset source behavior, empty inactive blocks, both legacy placeholders even when empty, unknown nested keys, and value-free failures. In file, environment and CLI forms test each omitted versus explicit `0s` timeout; explicit zero overrides a lower-priority positive value then uses the default, with no inactive block materialization. Programmatic zero/default behavior is covered by T019.
- [ ] T021 Implement configuration types in `internal/ports/config.go` and `ValidateAuthorization` in `internal/domain/tokenexchange/service.go`, replacing `ValidateAuthorizationType` in callers while preserving CEL identity/extraction validation (`contracts/internal-contracts.md:122-135`; FR-001, CFG-001–CFG-004). Apply all canonical `data-model.md:13,33` constraints: `TokenExchangeOPAConfig.Policy`, `TokenExchangeOPAConfig.Policy.ConfigFile`, `TokenExchangeOPAConfig.Policy.Path`, `TokenExchangeOPAConfig.StartupTimeout`, `TokenExchangeOPAConfig.Package`, `TokenExchangeOPAConfig.Decision`, `TokenExchangeOPAConfig.EvaluationTimeout`; defaults only at use.
- [ ] T022 Implement closed OPA-key decoding, environment/flag bindings and validation in `internal/config/loader.go`, `internal/config/validator.go` and `cmd/agentic-identity-broker/root.go` to pass T020 (`research.md:29-72`, `contracts/token-exchange-opa-config.yaml:106-125`; CFG-002, Principle VII). OPA counts as configured for AuthZEN public-base validation; leave impersonation key/default behavior unchanged.
- [ ] T023 Add failing consumer-descriptor, lifecycle and telemetry-isolation tests in `internal/adapters/policy/opa/source_test.go`, `telemetry_test.go` and `tracing_test.go`, then parameterize `source.go`, `telemetry.go`, `tracing.go`, bootstrap/local/token-plugin error context using copied consumer descriptors (`contracts/internal-contracts.md:34-49`, `contracts/observability.md:12-76`; FR-002, FR-004, SR-004). Keep every impersonation signal identifier unchanged and add no ExtProc dependency.
- [ ] T024 Add failing CEL caller-policy compatibility tests in `internal/domain/tokenexchange/caller_policy_test.go`, then introduce `CallerPolicy`, CEL wrapper and request/decision DTOs in `internal/domain/tokenexchange/caller_policy.go` (`contracts/internal-contracts.md:51-96`; FR-001, FR-014). Apply `data-model.md:18-19,38-40` constraints for `CallerPolicyInput.Type`, `CallerPolicyInput.HTTP`, `CallerPolicyInput.ClientClaims`, `CallerPolicyInput.SubjectClaims`, `CallerPolicyInput.Request`, `CallerPolicyInput.Service`, `CallerPolicyInput.Agent`, `CallerPolicyInput.GrantContext`, `PolicyDecisionRecord.Engine`, `PolicyDecisionRecord.PolicyLabel`, `PolicyDecisionRecord.PolicyAdmissionID`; source factories remain injected ports, not adapter imports.
- [ ] T025 Add failing engine-coordination tests in `internal/app/builder_test.go`, then generalize existing engine lifecycle coordination in `internal/app/builder.go` for two independently supplied engine instances (`contracts/internal-contracts.md:122-135`, `research.md:180-190`; FR-002, FR-011). Test through existing injectable source/factory boundaries with focused doubles: await concurrently with independent timeouts, conjunct readiness, and close both on timeout/build failure/shutdown. Actual token-exchange source construction and selected caller-policy injection follow in T032, once its implementation exists; no test-only production API.
- [ ] T026 Add Helm rendering/schema assertions in `tests/integration/helm_chart_test.go` using its existing rendering helpers, then implement `values.yaml`, `values.schema.json`, `templates/configmap.yaml` and `README.md` (`contracts/token-exchange-opa-config.yaml:9-73,98-104`; Principle VII). Document camelCase OPA values/defaults, reject unknown/legacy keys, render only the selected block without conflicting default CEL fields, and retain mount support; run `just helm-lint` and inspect `helm template` for CEL, managed/local OPA and invalid values without starting a cluster.

**Checkpoint**: Configuration and generic two-engine lifecycle coordination work; caller-policy abstraction preserves CEL. Actual OPA token-exchange construction is installed by T032, not accepted as a stub in this phase.

## Phase 3: User Story 1 — Apply organizational policy to exchanges (Priority: P1) 🎯 MVP

**Goal**: Govern third-party exchange using resolved context, never disclose held delegation failures on deny, and preserve non-policy controls.
**Independent test**: Run Scenarios 1.1–1.6 with valid signed fixtures, delegated scopes and a usable provider session; allow succeeds, deny hides missing grants and allow releases their unchanged recovery errors.

### Tests for User Story 1 [MANDATORY - Principle VIII]

- [ ] T027 [P] [US1] Write `internal/domain/tokenexchange/policy_input_test.go` projection tests before implementation (`contracts/policy-input-decision.md:10-60`, `data-model.md:33-42`; FR-005–FR-008, SR-003–SR-005). Assert CEL-equivalent typed claims, closed keys, fresh nested maps, broker-derived metadata, absent unloaded Agent, `{}` labels, omitted optional IDs/expiry, arrays and sorted/deduplicated capability references, normalized authoritative `context.service.resource_uri`, raw request resource differing in spelling, equality with present `context.resource` service ID/URI, and all five delegation members omitted together on any resolution failure.
- [ ] T028 [P] [US1] Write `internal/domain/tokenexchange/grant_resolver_opa_test.go` held-failure matrix and credential/order tests before implementation (`research.md:74-117`, `contracts/policy-input-decision.md:75-92`; FR-003, FR-008, SR-001–SR-002). Cross each agent lookup/anchor/grant/expiry/coverage/capability/canonical-ID failure with allow, deny, invalid and error; assert one source snapshot/evaluation, no policy before validated human/service resolution, original error/scope hint on allow, no provider read on non-success and unchanged CEL ordering/query counts. Add CEL/OPA successful permit-projection parity tests against the one `projectGrantContext` implementation, including canonical-ID lookup success/failure, empty scopes and capability sorting; document intentional engine-specific failure/order differences.

### Implementation for User Story 1

- [ ] T029 [US1] Implement `internal/domain/tokenexchange/policy_input.go` using `policyenvelope.Build` and the shared Grant Context projection (`contracts/policy-input-decision.md:10-60`, `research.md:209-217`; FR-005–FR-008). Apply canonical `data-model.md:35,38-39,42` fields: `PolicyInput.type`, `PolicyInput.context`, `PolicyInput.version`, `PolicyInput.attributes`, `PolicyInput.parsed_path`, `PolicyInput.parsed_query`, `PolicyInput.parsed_body`, `PolicyInput.truncated_body`; `CallerPolicyInput.Type`, `CallerPolicyInput.HTTP`, `CallerPolicyInput.ClientClaims`, `CallerPolicyInput.SubjectClaims`, `CallerPolicyInput.Request`, `CallerPolicyInput.Service`, `CallerPolicyInput.Agent`, `CallerPolicyInput.GrantContext`; `GrantContext.Subject`, `GrantContext.Agent`, `GrantContext.Resource`, `GrantContext.Grant`, `GrantContext.PermissionSets`, `GrantContext.GrantedCapabilities`. No separate label read/cache or public permit-field extension.
- [ ] T030 [US1] Implement `opaCallerPolicy` and its factory/readiness facade in `internal/domain/tokenexchange/caller_policy.go` (`contracts/internal-contracts.md:51-96`, `contracts/policy-input-decision.md:62-92`; FR-001, FR-004, FR-009–FR-010). Pin `Current()` once, require the exact configured decision at admission, map deny/invalid/failure without CEL fallback, and copy revision metadata into the decision record. Canonical constraints: `data-model.md:36-37,40` (`PolicyRevision.Label`, `PolicyRevision.AdmissionID`, `PolicyDecision.action`, `PolicyDecisionRecord.Engine`, `PolicyDecisionRecord.PolicyLabel`, `PolicyDecisionRecord.PolicyAdmissionID`).
- [ ] T031 [US1] Rework only the OPA branch of `internal/domain/tokenexchange/grant_resolver.go` and integrate `grant_context.go` so resource resolves first, subsequent resolution retains the first failure, and projection runs before the one policy call (`research.md:74-117`, `data-model.md:68-84`; FR-003, FR-008). Apply `data-model.md:41` `HeldFailure.error` exactly; add `ResolvedGrant.GrantContext` and decision metadata per `contracts/internal-contracts.md:94-96`; CEL keeps its prior ordering and projection timing.
- [ ] T032 [US1] Add failing HTTP passthrough/status tests in `internal/adapters/http/enduser/oauth2_token_test.go`, then pass real HTTP facts through `oauth2_token.go` and `internal/domain/tokenexchange/service.go` to resolution, preserving downstream session refresh/scope checks (`contracts/internal-contracts.md:137-147`, `contracts/openapi-enduser-delta.yaml:63-72`; FR-003, FR-005, FR-010, SR-001). Apply `data-model.md:34` `RequestAttributes.Method`, `RequestAttributes.Path`, `RequestAttributes.RawQuery`, `RequestAttributes.Protocol`, `RequestAttributes.ContentType`, `RequestAttributes.Headers`, `RequestAttributes.Form`; deny never exposes `error_uri` or provider credentials. Finish selected-policy/source construction in `internal/app/builder.go`, configured-policy detection for token exchange/approvals and injection of the same caller policy into the service, resolver and domain approval authorizer (middleware receives its Authorize-only interface) (`contracts/internal-contracts.md:122-135`); validate real startup using T025's coordinator.
- [ ] T033 [US1] Run `just check`, `just test` and `ginkgo -v --label-filter="!performance && !docker" --focus="OPA token-exchange authorization.*Story 1" ./tests/e2e/`; resolve feature-caused failures in `internal/domain/tokenexchange/` and `tests/e2e/opa_token_exchange_authorization_test.go` without weakening acceptance assertions (SC-001; `spec.md:31-46`). Include real selected-policy startup/wiring assertions, not only coordinator doubles.

**Checkpoint**: Story 1 is independently testable. It is an MVP increment, not a release waiver for the remaining safety and compatibility stories.

## Phase 4: User Story 2 — Get consistent delegation and exchange decisions (Priority: P1)

**Goal**: Share policy context and Grant Context with AuthZEN while authorizing approval endpoints under the selected engine.
**Independent test**: Scenarios 2.1–2.5 compare both HTTP paths under a context-equality policy, then exercise actual-envelope divergence and approval allow/deny. Scenario 2.6 consumer integration follows in T054.

### Tests for User Story 2 [MANDATORY - Principle VIII]

- [ ] T034 [P] [US2] Write domain parity/response-classification tests in `internal/domain/tokenexchange/evaluation_opa_test.go` (`research.md:101-117,135-153,219-228`, `contracts/openapi-enduser-delta.yaml:11-61`; FR-008, FR-010, API-004). Check unchanged 60-second/expiry freshness and permit projection, policy-denial precedence and omission of permit/consent data, allowed grant denial, original non-OPA errors and zero provider session/decryption/refresh calls.
- [ ] T035 [P] [US2] Write HTTP contract tests in `internal/adapters/http/enduser/authzen_evaluation_test.go` and caller-auth tests in `internal/adapters/http/middleware/approval_auth_test.go` before implementation (`contracts/openapi-enduser-delta.yaml:11-61,74-110`, `contracts/policy-input-decision.md:94-108`; FR-010, FR-014). Assert policy-denial schema, `no-store`, fault 503 body, echoed request ID/no Retry-After, actual JSON envelope without JWT body, approval create/sync allowed once, deny 401 and faults 503, with unchanged CEL responses. Add domain `internal/domain/tokenexchange/approval_authorizer_test.go` tests for validate → finalize verified security identity → reject agent subjects/create → extract identities → selected policy ordering; every early credential/identity failure prevents policy, sync has empty subject claims, and neither engine reads Agent/Service/grant repositories. Adapter tests use only the Authorize-only interface.

### Implementation for User Story 2

- [ ] T036 [US2] Reuse `ResolvedGrant.GrantContext` and decision metadata in `internal/domain/tokenexchange/evaluation.go` and add a distinct policy-denial classification instead of fabricating a consent denial (`contracts/policy-input-decision.md:75-92`, `research.md:101-117,135-153`; FR-008, FR-010). Keep CEL projection timing and all existing permit/grant-denial semantics unchanged.
- [ ] T037 [US2] Implement actual-request envelope passthrough and the approved 200 policy-denial/503 fault mapping in `internal/adapters/http/enduser/authzen_evaluation.go`, matching `api/enduser/openapi.yaml` after T009 (`contracts/internal-contracts.md:137-147`, `contracts/openapi-enduser-delta.yaml:11-61`; API-002–API-004, FR-005). Never expose labels, decision extras, claims or held errors in the new response variant.
- [ ] T038 [US2] Implement `internal/domain/tokenexchange/approval_authorizer.go` as the domain validate/identity/authorize workflow behind `ApprovalAuthorizer.Authorize` only, and inject it from `internal/app/builder.go`. Replace direct CEL/workflow logic in `internal/adapters/http/middleware/approval_auth.go` with parsing transport facts, one authorizer call, installing returned identity and mapping typed errors; integrate the policy envelope/context branch in `internal/domain/tokenexchange/policy_input.go` (`research.md:155-178`, `contracts/policy-input-decision.md:94-108`; FR-014, D-APPROVAL). Apply `data-model.md:38-39` `CallerPolicyInput.Type`, `CallerPolicyInput.HTTP`, `CallerPolicyInput.ClientClaims`, `CallerPolicyInput.SubjectClaims`, `CallerPolicyInput.Request`, `CallerPolicyInput.Service`, `CallerPolicyInput.Agent`, `CallerPolicyInput.GrantContext`; retain signed authentication, no extra resolution and no fallback.
- [ ] T039 [US2] Run `just check`, `just test` and broker Scenarios 2.1–2.5 using `ginkgo -v --label-filter="!performance && !docker" --focus="OPA token-exchange authorization.*Story 2" ./tests/e2e/`, including assertion that policies restricted to `/oauth2/token` cannot let a gateway bypass denied evaluation (`spec.md:48-62`; SC-002). Keep full journeys in `tests/e2e/opa_token_exchange_authorization_test.go`.

## Phase 5: User Story 3 — Fail closed on policy faults (Priority: P1)

**Goal**: Every invalid decision, runtime error, timeout or cancellation is terminal, never a fallback or misleading consent response.
**Independent test**: Scenarios 3.1–3.4 run both request paths with otherwise valid credentials/delegation, and verify exact faults plus absence of side effects and sensitive extras.

### Tests for User Story 3 [MANDATORY - Principle VIII]

- [ ] T040 [P] [US3] Extend `internal/adapters/policy/opa/revision_test.go` with the full parser matrix and extra-member handling, then add deadline/cancellation/no-fallback tests in `internal/domain/tokenexchange/caller_policy_fault_test.go` (`contracts/policy-input-decision.md:62-92`, `contracts/observability.md:12-34`; FR-009–FR-010, SR-006). Cover undefined, non-object, missing/non-string/unknown action, `approval_required`, multiple results, strict builtin errors and allow/deny with private extras; no test-only production API.
- [ ] T041 [P] [US3] Add cross-path fault/held-error precedence tests in `internal/domain/tokenexchange/evaluation_opa_test.go` and `internal/adapters/http/middleware/approval_auth_test.go` for timeout, canceled requests and malformed decisions (`spec.md:65-78`, `contracts/policy-input-decision.md:75-108`; FR-010, FR-014). A disconnected caller has no HTTP response guarantee; assert request-correlated canceled signals and no provider access/permit/token/fallback instead.

### Implementation for User Story 3

- [ ] T042 [US3] Complete fault/deadline/cancellation handling in `internal/domain/tokenexchange/caller_policy.go`, `evaluation.go` and `internal/adapters/policy/opa/revision.go` only where T040–T041 expose gaps (`contracts/policy-input-decision.md:62-108`; FR-009–FR-010). Preserve canonical `data-model.md:37` `PolicyDecision.action`, apply context deadlines to the pinned revision, discard extras, distinguish invalid from evaluation failure, and retain the existing `caller_canceled` telemetry override.
- [ ] T043 [US3] Run `just check`, `just test` and Scenarios 3.1–3.4 using `ginkgo -v --label-filter="!performance && !docker" --focus="OPA token-exchange authorization.*Story 3" ./tests/e2e/`; verify exact 500/503 wire behavior in `tests/e2e/opa_token_exchange_authorization_test.go` and all existing parser/impersonation tests remain green (`spec.md:65-78`; SC-003).

## Phase 6: User Story 4 — Operate independent policy engines safely (Priority: P2)

**Goal**: Independent engines admit safely, remain observable and preserve CEL deployments and all existing file/builtin restrictions.
**Independent test**: Scenarios 4.1–4.8 run a real broker with independent managed engines and local bundles, testing replacement/restart/configuration failure and captured signal safety.

### Tests for User Story 4 [MANDATORY - Principle VIII]

- [ ] T044 [P] [US4] Add concurrent-admission/evaluation tests in `internal/adapters/policy/opa/source_test.go` and `revision_test.go`, plus restrictions regressions in `bootstrap_test.go`, `local_test.go`, `tokenplugin_test.go` and `capabilities_test.go` (`research.md:8-27`, `contracts/token-exchange-opa-config.yaml:19-73`; FR-002, FR-004, FR-012). Cover complete bundles, exact rule versus data/nested-only values, retained last revision on download/rejection, different engine admission IDs, no mixed policy/data, contained/size/type-limited files, rotating token files, disabled decision logs and prohibited built-ins with unchanged exceptions.
- [ ] T045 [P] [US4] Add lifecycle and CEL regression tests in `internal/app/opa_startup_test.go` and `internal/domain/tokenexchange/cel_compatibility_test.go` (`research.md:180-190`, `contracts/internal-contracts.md:122-135`; FR-001–FR-002, FR-011, CFG-004). Check each engine timing out independently without serial budgets, liveness while starting, conjunct readiness, local admission before bind/read-once/restart, cleanup after failure and unchanged CEL-only journeys with no token-exchange OPA engine.
- [ ] T046 [P] [US4] Add formatting and signal safety tests in `internal/ports/policy_test.go`, `internal/domain/policyenvelope/envelope_test.go` and `internal/adapters/policy/opa/telemetry_test.go` (`contracts/observability.md:94-103`, `contracts/policy-input-decision.md:6-26`; SR-003–SR-005). Check nil/empty/populated value/pointer formatting and slog JSON/text, full excluded header/form list, non-form body omission, malformed query, labels/claims/extra-member/credential markers absent from logs/spans/metrics/errors across allow/deny/fault/startup/rejection, and no metric principal/label attributes.

### Implementation for User Story 4

- [ ] T047 [US4] Close any lifecycle/admission/containment gaps exposed by T044–T045 in `internal/adapters/policy/opa/` and `internal/app/builder.go` without weakening existing controls (`data-model.md:36,86-91`, `contracts/token-exchange-opa-config.yaml:19-73`; FR-002, FR-004, FR-011–FR-012). Apply `PolicyRevision.Label` and `PolicyRevision.AdmissionID` snapshot constraints, retain fail-closed startup/rejected-candidate behavior and keep impersonation configuration independent.
- [ ] T048 [US4] Implement per-consumer lifecycle logs/metrics/spans in `internal/adapters/policy/opa/telemetry.go`, `tracing.go`, `source.go`, `local.go` and `tokenplugin.go`, and exchange/evaluation audit metadata in `internal/domain/tokenexchange/` using T018's contract (`contracts/observability.md:12-103`; SR-004, Principle XV). Apply `data-model.md:40` `PolicyDecisionRecord.Engine`, `PolicyDecisionRecord.PolicyLabel`, `PolicyDecisionRecord.PolicyAdmissionID`; preserve existing impersonation identifiers, bounded attribute sets, constant span names/status, typed principals and no sensitive payload logging.
- [ ] T049 [US4] Complete shared-input formatting/defensive-copy exclusions in `internal/ports/policy.go`, `internal/domain/policyenvelope/` and `internal/domain/tokenexchange/policy_input.go` only where T046 finds gaps (`data-model.md:34-35`, `contracts/policy-input-decision.md:6-60`; FR-005–FR-008, SR-003–SR-005). Preserve canonical constraints on all `RequestAttributes` fields and `PolicyInput` envelope/context fields cited in T003/T029; run shared Envoy vectors for both broker consumers without introducing binary coupling.
- [ ] T050 [US4] Update diagnostic value descriptions in `internal/domain/tokenexchange/diagnostic.go`, telemetry descriptions in `docs/reference/telemetry-descriptions.yaml` and regenerate `docs/reference/telemetry.md` with `just telemetry-doc` (`contracts/observability.md:12-45`; FR-010, Principle XV). Preserve value identities, document third-party and impersonation applicability and register new bounded attributes/instruments without signal renames.
- [ ] T051 [US4] Run `just check`, `just test`, `go test -race ./internal/adapters/policy/opa/... ./internal/domain/tokenexchange/...` and Scenarios 4.1–4.8 using `ginkgo -v --label-filter="!performance && !docker" --focus="OPA token-exchange authorization.*Story 4" ./tests/e2e/`; keep independence, restrictions and CEL regression expectations in `tests/e2e/opa_token_exchange_authorization_test.go` (`spec.md:80-111`; SC-004–SC-006).

## Phase 7: Consumer Integration, Polish & Cross-Cutting Concerns

- [ ] T052 Document all new source forms/defaults/ranges, legacy-key startup rejection and mutually exclusive engine blocks in `docs/configuration.md` and `examples/config/README.md`, matching the implementation and chart (`contracts/token-exchange-opa-config.yaml:9-131`; FR-013, Principle VII). Explain flag/environment/file precedence without creating inactive blocks or changing impersonation settings.
- [ ] T053 Document the complete closed input, default-deny bundled-governance policy with approval branch, held-error outcomes, label-write trust, no automatic token revocation, context-only parity guidance and actual-envelope divergence in `docs/reference/token-exchange.md` and end-user examples in `docs/api/` (`spec.md:113-424,430-444,510-543`, `contracts/policy-input-decision.md:10-139`; FR-013). Explain managed polling versus local restart, retained stale revision without new age cutoff, and coordinated ExtProc rollout and terminal no-consent policy-denial behavior; keep implementation procedures out of `docs/`.
- [ ] T054 After confirming D-EXTPROC/API-EXTPROC approval, write parser/resolver/server tests first in `internal/extproc/grantcontext/client_test.go`, `resolver_test.go` and `internal/extproc/server/grant_context_test.go`, and red-run T014’s complete Scenario 2.6 consumer variants in `tests/e2e/extproc/opa_token_exchange_denial_test.go`. Then implement distinct uncached `PolicyDeniedError` recognition in `internal/extproc/grantcontext/client.go` and handling in `internal/extproc/server/grant_context.go`, with existing bounded denial telemetry per `contracts/observability.md`; update ExtProc diagnostic descriptions and telemetry tests, then regenerate `docs/reference/telemetry.md` with `just telemetry-doc`. Assert exact no-consent variant versus malformed/unknown variants; header-only/body-bearing 403 body/headers without error_uri/challenge; precedence over concurrent exchange success/error; no denial cache, local OPA, approval access, header mutation or forwarding; unchanged ordinary consent denial/fault/disabled-mode/binding behavior (`research.md` R12, `contracts/openapi-enduser-delta.yaml` x-extproc-policy-denial; FR-015). Run `just check`, `just test` and `ginkgo -v --skip-file="agentgateway.*_e2e_test.go" ./tests/e2e/extproc/`, resolving feature-caused failures without weakening assertions. No follow-up issue defers this approved scope.

## 🔒 Phase N: Constitution Compliance Verification [MANDATORY COMPLIANCE SECTION]

**Purpose**: Verify constitution requirements and feature-scope compliance. All applicable verification tasks below must pass before declaring the feature complete. Checklists are not approvals. Evidence and remaining work go only in the implementation session's result.

### 🔒 Constitution Compliance Verification [MANDATORY]

#### Design Phase Verification [MANDATORY]

- [ ] T055 Verify every task traces to approved scope, `spec.md:430-444,480-543` or a binding constraint, and the supplied approval covers all implemented API/ADR/consequential items in `plan.md:285-303`; confirm unrelated findings are excluded and only approved issue links appear as Future Work (`research.md:230-253`; Feature Scope & Deferred Findings, Principles II, IV, X).
- [ ] T056 Verify `ARCHITECTURE.md` glossary/flow match `data-model.md:9-42,68-116` and the moved ADR; configuration examples/defaults/source mappings are present in `examples/config/` and its README; chart deployment design is implemented; `api/enduser/openapi.yaml` and `docs/api/` match approved contracts (`plan.md:63-99`; Principles II, IV, V, VII, X).
- [ ] T057 Verify no new schema/entity/migration or frontend change was introduced in `migrations/` or `web/`, and the broker plus `tests/e2e/extproc/opa_token_exchange_denial_test.go` still match every concrete journey and all 24 scenarios including FR-015 consumer Scenario 2.6 (`spec.md:31-111,113-424`, `plan.md:196-223`; Principles IX, XI, XIII, XIV). Verify the observability contract still lists every changed/new signal and required safety test (`contracts/observability.md:12-103`; Principle XV).

#### Implementation Phase Verification [MANDATORY]

**API & Documentation** (Principles IV, X):

- [ ] T058 Verify handlers in `internal/adapters/http/enduser/` and approval middleware match `api/enduser/openapi.yaml` and `contracts/openapi-enduser-delta.yaml:9-110`, including exact statuses, error bodies, omitted fields, cache headers, request ID, API version and unchanged Admin/permit/token shapes; include the approved ExtProc immediate response without adding a broker route; keep end-user `docs/api/` examples synchronized (API-001–API-005).

**Architecture & Documentation** (Principles II, V, VI, XII):

- [ ] T059 Verify the new ADR exists only at repository `adrs/20261211-131810-opa-token-exchange-authorization.md` after the move, Status remains Accepted, no main-merged ADR was edited (not even supersession back-references), the root `AGENTS.md` index lists the new ADR and all partial supersessions, and `ARCHITECTURE.md` links the decision by full stem; dependency wiring is solely in `internal/app/builder.go`, handlers pass transport facts, domain services enforce invariants through ports, independent adapters remain uncoupled and ExtProc imports no broker implementation (`contracts/internal-contracts.md:8-147`; FR-002–FR-005).

**Configuration** (Principle VII):

- [ ] T060 Verify `internal/ports/config.go`, `internal/config/`, CLI flags and `charts/agentic-identity-broker/` implement all approved forms, ranges/defaults, precedence, block exclusivity, unknown/legacy-key rejections omitted/explicit-zero bounded defaults in every source and programmatic construction, and correct workload ownership (`contracts/token-exchange-opa-config.yaml:9-131`; CFG-001–CFG-004). Run `just helm-lint` and managed/local/CEL `helm template` checks, without a cluster or workflow changes.

**Database & Persistence** (Principle IX):

- [ ] T061 Verify `internal/domain/tokenexchange/grant_resolver.go` and `grant_context.go` use focused existing repository readers, no ad-hoc SQL or custom persistence and no new migration; run `just test-integration-postgres` with production migrations and embedded PostgreSQL (`data-model.md:5-7`, `research.md:74-117`). Any SQL assertions must list explicit columns. If a schema change proves necessary, leave it unimplemented pending newly approved design; do not silently expand scope.

**Security** (Principles I, III):

- [ ] T062 Verify signed credential/issuer/audience/lifetime checks, security-context finalization and human-subject rejection precede policy; unknown resource precedes it; all held failures lose precedence to deny/fault; allow still requires covered delegation and usable provider session; no CEL fallback, custom cryptography, prohibited builtin, decision log or containment bypass exists (`spec.md:510-543`, `contracts/policy-input-decision.md:75-108`; SR-001–SR-006). Assert through production APIs and captured signals in `tests/e2e/opa_token_exchange_authorization_test.go`.

**Coding Standards** (Principle XV):

- [ ] T063 Review every changed log/span/metric in `internal/adapters/policy/opa/`, `internal/domain/tokenexchange/`, `internal/extproc/grantcontext/` and `internal/extproc/server/` against all checklists in `coding-standards/LOGGING.md` and `coding-standards/OPENTELEMETRY.md`; confirm required registry/contract/descriptions and marker-leakage tests, typed principals, exact metric attribute sets, constant span/error status and unchanged impersonation names (`contracts/observability.md:12-103`). No enforcement disablement or suppression; regenerate and include `docs/reference/telemetry.md` after the last Go change.

**Testing** (Principle VIII - Unit & Integration Tests):

- [ ] T064 Verify test-first sequencing, reachable test failures, meaningful boundary/error coverage, focused domain doubles and minimal assertion changes in `internal/domain/tokenexchange/`, `internal/domain/policyenvelope/` and `internal/adapters/policy/opa/`; no test-only production APIs or Bash correctness tests (`plan.md:247-269`; Principles VIII, XIII). Run `just check`, `just test`, the revision-swap race command from T051 and `just test-integration` before final acceptance suites.

**E2E Acceptance Testing** (Principle XIII):

- [ ] T065 Verify the 24-row mapping in `plan.md:196-223` corresponds one-to-one to passing `It` blocks in `tests/e2e/opa_token_exchange_authorization_test.go` (23 broker) and `tests/e2e/extproc/opa_token_exchange_denial_test.go` (2.6), with explicit scenario comments, hierarchical structure, detailed production-HTTP assertions, isolation/cleanup, fixture reuse and no pending/skipped tests or red-phase comments; run full `just test-e2e-backend` plus `ginkgo -v --skip-file="agentgateway.*_e2e_test.go" ./tests/e2e/extproc/`, including existing impersonation, AuthZEN, approvals and CEL regression journeys (SC-001–SC-006). Do not require red-run evidence in feature documents.

**Repository Gate** (Principles VIII, XIII, XV; `CONTRIBUTING.md`):

- [ ] T066 Execute every container-free recipe of `just verify` from `justfile`: `just check`, `just test`, `just lint-plugin-test`, `just web-test`, `just cdk-test`, `just mock-sample-agent-test`, `just mock-upstream-oauth2-test`, `just test-integration`, `just test-integration-postgres`, `just test-e2e-backend`, `just test-e2e-frontend`, and the container-free ExtProc cases using `ginkgo -v --skip-file="agentgateway.*_e2e_test.go" ./tests/e2e/extproc/` (the unfiltered `just test-e2e-extproc` also includes container cases). In this workflow use `bash "$SECURITY_SCAN_SCRIPT" .` instead of `just security`. Run from repository root; do not change tools or workflows to bypass failures. Defer only `just test-integration-infra`, `just test-e2e-docker` and agentgateway-backed ExtProc cases to container tests on the pushed commit, never mark them validated locally. This task covers only the container-free gate; deferred suites are owned by downstream container tests and must not keep this or another container-free task unchecked. Fix feature-caused failures without weakening tests; summarize commands, deferred validation and remaining tasks only in the session result.

## Dependencies & Execution Order

### Phase Dependencies

1. **Setup T001** is the first task and needs the supplied ADR approval; the draft's Accepted status is not approval.
2. **Refactor T002 → T003 → T004 → T005** follows setup; keep its structural commit isolated from subsequent feature-code changes.
3. **Design Preconditions T006–T018** follow the refactor; T009 needs API approval, T012 precedes T013–T016, and all acceptance tests precede T017. Their real backend suite needs embedded PostgreSQL, not Docker. T018 precedes new signals.
4. **Foundation T019–T026** follows design. T019/T020 may run concurrently; T021 follows T019, T022 follows T020/T021, T023 precedes engine wiring, and T024 precedes T025. T025 completes generic lifecycle coordination with focused doubles; T032 installs actual token-exchange construction after its domain policy exists. T026 can proceed independently after T008 and approved configuration.
5. **Stories 1 → 2 → 3 → 4** are implementation order. T027/T028 precede T029–T032; T030/T031 precede the real app wiring in T032. Shared-file dependencies prevent implementing the stories concurrently, but their tests define independently runnable journeys.
6. **Polish T052–T054** follows functional stories; documentation can proceed once the affected behavior is stable. T054 requires D-EXTPROC/API-EXTPROC sign-off and executes consumer variants; no deferred-recognition follow-up issue is required.
7. **Constitution Compliance T055–T066** verifies all preceding work. No check gets ticked for an unavailable required local check or an uncovered approval. Container-backed validation is reported as deferred to downstream container tests, not as locally passing and not as a dependency for completing container-free tasks.

### User Story Dependencies

```text
T001 → T002–T005 → T006–T018 → T019–T026
                                      ↓
                                US1 T027–T033
                                      ↓
                                US2 T034–T039
                                      ↓
                                US3 T040–T043
                                      ↓
                                US4 T044–T051
                                      ↓
                                T052–T054 → T055–T066
```

US1 owns common caller policy/projection/resolution. US2 consumes its resolved Grant Context and policy outcomes; approval has a distinct input branch. US3 hardens shared paths, not a new endpoint. US4 verifies the foundation's engine lifecycle, compatibility and telemetry. Missing approval or an external failure defers only dependent work; continue other covered tasks.

### Parallel Opportunities and Examples

`[P]` means distinct target files and no dependency on another unfinished task in the same group; it never waives TDD or phase prerequisites. Integration changes to shared files remain serial.

- **Foundation**: T019 validation cases in `authorization_config_test.go` and T020 loader/CLI tests can be written concurrently after design.
- **US1**: T027 projection tests in `policy_input_test.go` and T028 resolution matrix in `grant_resolver_opa_test.go` can be written concurrently; implement T029–T032 serially.
- **US2**: T034 domain evaluation tests and T035 HTTP/approval authentication tests can be written concurrently; serialize changes to evaluation/policy input with US1 complete.
- **US3**: T040 adapter/parser and new caller-fault tests are independent of T041 evaluation/approval tests; T042 waits for both red test sets.
- **US4**: T044 adapter lifecycle tests, T045 app/CEL tests and T046 formatting/envelope/telemetry tests may proceed concurrently (T044 does not edit `telemetry_test.go`); T047–T050 follow their tests in order.

## Implementation Strategy

### MVP First (User Story 1)

Complete approval/setup → separate no-behavior refactor → all design/acceptance tests → shared foundation → US1. Demonstrate governance allow/deny, absent-grant concealment and normal provider checks through real HTTP. This is the first working increment, not permission to ship with US2–US4 or compliance unfinished.

### Incremental Delivery

Add US2 parity and approval caller policy, then US3 exhaustive terminal faults and cancellation, then US4 lifecycle/isolation/compatibility and signal safety. Validate each story independently as it becomes green; preserve earlier assertions. Finish operator docs, downstream tracking and the complete compliance gate. Keep the PR draft; only the assigned implementation worker commits and requests a safe-output push, with the required co-author trailer.

## Notes

- Run evidence, status summaries, red/green output and remaining-work reports never belong in this file, `quickstart.md` or another feature document; only completion checkboxes and actual design/follow-up references are maintained here.
- Follow-up issue references are future work only, not permission to expand this feature. Do not duplicate open issues or invent issue numbers.
- Task completion requires real behavior and required passing checks, not just code presence. Never skip or weaken an acceptance test to check a task.

# Implementation Plan: OPA authorization for token exchange

**Branch**: `speckit/issue-458` | **Date**: 2026-12-11 | **Spec**: [spec.md](spec.md)

**Input**: Feature specification from `specs/20261211-123753-opa-token-exchange/spec.md`

**Sign-off**: Implementation needs the maintainer's 👍 on the pipeline approval comment for every
row in [Approval Items](#approval-items). No approval is recorded by this plan.

## Summary

Let operators select `token_exchange.authorization.type: opa` so that third-party token exchange,
AuthZEN Access Evaluation and approval-endpoint caller authorization use a Rego decision instead of
the CEL expression. The broker reuses the impersonation OPA adapter as a second, independent engine
configured under `token_exchange.authorization.opa` (restricted bootstrap or local bundle,
exact-rule admission, retained revisions, no policy-time networking).

- **Refactor first.** Rename the impersonation-specific policy ports, adapter constructor and envelope
  builder to consumer-neutral names; move source factory and common engine validator into ports,
  and the envelope into `internal/domain/policyenvelope`. No
  behavior or signal name changes ([internal contracts § 1](contracts/internal-contracts.md)).
- **Decision after resolution.** `GrantResolver` delegates caller authorization to a `CallerPolicy`.
  The CEL policy keeps today's position. The OPA policy runs once after the resource, agent and
  delegation are resolved; failures after service resolution are held back and released only on
  allow, so a denied caller learns nothing about grant state ([research R3](research.md#r3--decision-placement-and-held-back-failures)).
- **Closed input.** `type: token_exchange`, the shared envelope, CEL-equivalent claim maps, the
  resolved `service` and `agent` with labels, and the Grant Context members when delegation
  resolved, built by one shared projector (eager OPA, lazy CEL) that produces the AuthZEN permit;
  broker-set top-level `operation: exchange|evaluation` distinguishes the two operations;
  normalized `context.service.resource_uri` is always present and authoritative for the target
  ([contracts/policy-input-decision.md](contracts/policy-input-decision.md)).
- **Outcomes.** Exchange: deny `403 access_denied` without `error_uri`, faults `500 server_error`.
  AuthZEN: deny `200 decision:false` with `client_policy_denied`, faults `503`; End-User API `3.3.0`
  ([contracts/openapi-enduser-delta.yaml](contracts/openapi-enduser-delta.yaml)).
- **ExtProc consumer (Proposed D-EXTPROC/API-EXTPROC).** Recognize the exact no-consent policy
  denial as an uncached terminal 403 on both paths, before resolution/exchange errors, with no
  consent challenge, local policy, approvals or forwarding. Other malformed no-consent responses
  remain 503; disabled mode and permit binding/freshness stay unchanged ([research R12](research.md#r12--extproc-recognizes-caller-policy-denial-proposed-d-extproc-api-extproc)).
- **Approvals.** Under OPA the approval endpoints evaluate the same decision with
  `type: tool_approval` through a domain approval authorizer; middleware sees only an Authorize-only
  interface; the same authorizer handles consume's unchanged subject-only/no-policy authentication
  (Proposed D-APPROVAL, [research R7](research.md#r7--approval-endpoint-caller-authorization-proposed-d-approval)).
- **Operations.** Both engines gate `/ready` and are awaited concurrently with their own startup
  timeouts; token exchange gets its own span, metrics and log events
  ([contracts/observability.md](contracts/observability.md)).
- **Governance.** ADR draft [adrs/20261211-131810-opa-token-exchange-authorization.md](adrs/20261211-131810-opa-token-exchange-authorization.md)
  partly supersedes `009-cel-for-authorization-policies`, `20261121-061324-opa-impersonation-authorization`,
  `048-authzen-delegation-pip`, `20261127-130441-object-labels-annotations`,
  `20261204-153127-agent-label-token-claims` decision 3 and
  `20261208-173703-agent-label-opa-impersonation` for this consumer only.
- **Decision authority and freshness (Proposed D-AUTHORITY/D-FRESHNESS).** Evaluation authorizes
  its permit; exchange authorizes issuance. ExtProc needs both, never an allow overriding the
  other's deny/fault. Labels and admitted revisions are current-request snapshots at separate
  instants, not an atomic shared snapshot. Cached permits retain their original ≤60s expiry even
  after denying policy/label updates; no cache-key or binding change ([research R11](research.md#r11--parity-operation-authority-and-freshness)).

## Technical Context

**Language/Version**: Go (version in `go.mod`)
**Primary Dependencies**: `github.com/open-policy-agent/opa` (already linked into the broker by the impersonation engine); cel-go, chi, Viper, OpenTelemetry unchanged. No new module.
**Storage**: PostgreSQL unchanged; no migration. Policy state is in memory per engine.
**Testing**: Go `testing` + testify; Ginkgo/Gomega E2E with an in-process `httptest` bundle server and embedded PostgreSQL (`tests/postgrestest`); `go test -race` for revision swaps.
**Target Platform**: Linux container (broker) in local, proxy and hybrid OAuth2 modes (token exchange is mode-independent).
**Project Type**: Broker and narrow ExtProc consumer change (single Go module), Helm chart and documentation.
**Performance Goals**: Each decision completes or fails within `evaluation_timeout` (default 100 ms); no network on the request path; activation off the request path.
**Constraints**: Fail closed; no claims or labels in telemetry; one revision per decision; no `internal/extproc` import; CEL behavior unchanged. Base branch: `main` has since merged `20261211-142229-capability-object-metadata` (capability metadata, migration `058`) and the `portbypass`, `routingwiring` and `testcanfail` analyzers. Capability metadata stays out of policy input (§ 7 of that ADR); implementation merges `origin/main` before feature code so `just check` applies the analyzers.
**Scale/Scope**: One decision per request; governance data held twice per engine (OPA store and admitted snapshot).

No NEEDS CLARIFICATION remains; [research.md](research.md) resolves every design point.

## Constitution Check

*GATE: Passed before Phase 0 and re-checked after Phase 1 design.*

**Design Preconditions (BLOCKING)**:

Checked entries below describe design coverage and intended implementation targets, not existing
code, approval, completed tasks or validation results. `tasks.md` tracks implementation work.

- [x] **Domain Model**: Value objects and lifecycle in [data-model.md](data-model.md); no persisted entity.
- [x] **Domain Concepts**: Policy Consumer, Token-Exchange OPA Engine, Caller Policy, Held Failure, plus updated entries, go to the `ARCHITECTURE.md` glossary ([data-model.md](data-model.md#glossary-additions-architecturemd)).
- [x] **Entity IDs**: N/A. No new UUID entity.
- [x] **Configuration Design**: [contracts/token-exchange-opa-config.yaml](contracts/token-exchange-opa-config.yaml) with YAML examples, validation and file/environment/CLI precedence (Principle VII).
- [x] **Config Examples**: `examples/config/token-exchange-opa.yaml`, `examples/config/opa/token-exchange/` (bootstrap, Rego, data) and an entry in `examples/config/README.md`.
- [x] **Helm Deployment Contract**: The broker chart deploys token exchange: `values.yaml`, `values.schema.json`, `templates/configmap.yaml` (render `cel` only for `type: cel`, `opa` only for `type: opa`) and the chart README.
- [x] **API Design First**: [contracts/openapi-enduser-delta.yaml](contracts/openapi-enduser-delta.yaml) before implementation.
- [x] **API Documentation**: `api/enduser/openapi.yaml` (`3.3.0`) and `docs/api/` rendering.
- [x] **API Changes**: Registered as API-CFG, API-LEGACY, API-INPUT, API-EVAL-DENY, API-EVAL-FAULT, API-TOKEN-DOC, API-DIAG, API-EXTPROC; implementation waits for sign-off.
- [x] **Database Design**: N/A. No schema change.
- [x] **E2E Acceptance Tests**: Every spec scenario (24) has one `It()` in `tests/e2e/opa_token_exchange_authorization_test.go` (23 broker scenarios) or `tests/e2e/extproc/opa_token_exchange_denial_test.go` (Scenario 2.6), written before implementation.
- [x] **E2E Test Mapping**: [Scenario Mapping](#scenario-mapping).
- [x] **E2E Red Phase**: Tests assert real status codes, bodies, headers and captured signals.
- [x] **Frontend Playwright E2E**: N/A. No UI change.
- [x] **Frontend Screenshots**: N/A.

**Implementation Considerations**:

- [x] **Security-First**: CEL stays default; OPA faults fail closed; no fallback; held failures prevent disclosure; credential validation and agent-subject rejection precede policy; approval endpoints keep a caller policy.
- [x] **Architecture Docs**: `ARCHITECTURE.md` (glossary, token-exchange flow, policy consumers).
- [x] **ADRs**: Draft `20261211-131810-opa-token-exchange-authorization` (Accepted on merge, Approval Item ADR-TXOPA).
- [x] **Library-First Security**: OPA SDK and existing JWT/CEL libraries; no custom crypto.
- [x] **Zalando Guidelines**: New response variant is additive and opt-in; `3.3.0` minor version.
- [x] **End-User Docs**: `docs/configuration.md`, `docs/reference/token-exchange.md`, `docs/api/`.
- [x] **Migration Testing**: N/A.
- [x] **Hexagonal Architecture**: Domain `CallerPolicy` depends on `ports.PolicySource`; the OPA adapter implements it; handlers pass transport facts only; wiring in the builder (Principle XII). The `portbypass` and `routingwiring` analyzers merged on `main` (#728) enforce this: approval middleware and the token/evaluation handlers call only domain services, never a `//repolint:drivenport` repository, and routing constructs nothing.
- [x] **Persistence Patterns**: N/A.
- [x] **Coding Standards (XV)**: Observability contract per `OPENTELEMETRY.md` § 5.4; logs per `LOGGING.md`; `just telemetry-doc`.

## Project Structure

### Documentation (this feature)

```text
specs/20261211-123753-opa-token-exchange/
├── spec.md
├── plan.md
├── research.md
├── data-model.md
├── quickstart.md
├── adrs/20261211-131810-opa-token-exchange-authorization.md
├── contracts/
│   ├── token-exchange-opa-config.yaml
│   ├── openapi-enduser-delta.yaml
│   ├── policy-input-decision.md
│   ├── observability.md
│   └── internal-contracts.md
├── checklists/requirements.md
└── tasks.md            # /speckit-tasks
```

### Source Code (repository root)

```text
internal/ports/
├── policy.go                         # renamed from impersonation_policy.go (consumer-neutral)
└── config.go                         # TokenExchangeOPAConfig, OPAEngineConfig rename
internal/domain/policyenvelope/       # NEW: shared Envoy envelope, RequestAttributes, AgentContext
internal/domain/impersonation/        # uses policyenvelope and renamed ports
internal/domain/tokenexchange/
├── caller_policy.go                  # NEW: CallerPolicy, CEL and OPA implementations
├── policy_input.go                   # NEW: token_exchange / approval context projection
├── approval_authorizer.go             # NEW: domain validate/identity/authorize workflow
├── grant_context.go                   # one projector, eager OPA / lazy CEL
├── grant_resolver.go                 # OPA ordering, held failures, GrantContext projection
├── evaluation.go                     # policy denial variant, 503 mapping, reuse projection
├── service.go                        # ValidateAuthorization; HTTP attributes pass-through
└── diagnostic.go                     # descriptions cover both consumers
internal/adapters/policy/opa/         # consumer descriptor; NewPolicySource
internal/adapters/http/enduser/       # oauth2_token.go, authzen_evaluation.go
internal/adapters/http/middleware/approval_auth.go # transport and typed error mapping only
internal/extproc/grantcontext/        # distinct uncached PolicyDeniedError; permit behavior unchanged
internal/extproc/server/grant_context.go # terminal policy-denial response on both paths
internal/config/                      # loader decode hook, environment/flag bindings, validator
cmd/agentic-identity-broker/root.go    # dotted configuration flags
internal/app/builder.go               # wiring, AwaitStartup, EnduserReady, Shutdown
api/enduser/openapi.yaml
charts/agentic-identity-broker/       # values, schema, configmap, README
docs/configuration.md, docs/reference/token-exchange.md, docs/api/, docs/reference/telemetry.md
examples/config/token-exchange-opa.yaml, examples/config/opa/token-exchange/
ARCHITECTURE.md, AGENTS.md              # glossary/flow and new ADR index; merged ADRs untouched
tests/e2e/extproc/opa_token_exchange_denial_test.go # real broker + gRPC consumer, no containers
tests/e2e/opa_token_exchange_authorization_test.go, tests/e2e/opa_token_exchange_harness_test.go
tests/testdata/opa-envoy-input/       # shared vectors now also run against policyenvelope
```

**Structure Decision**: Single Go module following the existing hexagonal layout; the new
`policyenvelope` package is a shared domain value builder, like `servicescope`.

## Implementation Phase Overview

| Phase | Purpose | Required? |
|-------|---------|-----------|
| **Phase 1** | First task: ADR move to `adrs/` after sign-off; verify scope against supplied approval | Included |
| **Phase 0** | After setup, rename policy ports/adapter, extract `policyenvelope`, move Grant Context projection helper; separate behavior-preserving commit before feature code | Included |
| **Phase 2** | Design preconditions: OpenAPI, config contract, glossary, E2E scenarios (red) | **MANDATORY** |
| **Phase 2.7** | Entity boilerplate | Skipped: no new entity |
| **Phase 2.5** | Foundation: config types and validation, consumer descriptor, second engine wiring, readiness | Included |
| **Phase 3** | Story 1: OPA caller policy in `GrantResolver`, held failures, exchange outcomes | Included |
| **Phase 4** | Story 2: AuthZEN parity, policy denial variant, approvals and narrow ExtProc denial recognition | Included |
| **Phase 5** | Story 3: fault mapping, timeout, cancellation, extra members | Included |
| **Phase 6** | Story 4: independence, admission, startup, config rejection, CEL regression, redaction | Included |
| **Phase N** | Docs, Helm, examples, telemetry doc, compliance | **MANDATORY** |

- [x] Phase 0 (refactoring): include. The port and envelope renames touch many impersonation files and must be reviewable without feature logic; existing tests pass unchanged apart from identifiers.
- [x] Phase 2.7 (entity boilerplate): skip. No new entity or endpoint.

## Testing Strategy

### End-to-End (E2E) Acceptance Tests

**Test Location**: `tests/e2e/opa_token_exchange_authorization_test.go` (scenarios) and
`tests/e2e/opa_token_exchange_harness_test.go` (bundle server, fixtures, signal capture), reusing
the bundle-server pattern of `tests/e2e/opa_impersonation_harness_test.go`.

**Framework**: Ginkgo/Gomega following [tests/e2e/AGENTS.md](../../tests/e2e/AGENTS.md).

**Test Organization**: `Describe("OPA token-exchange authorization")` with one `Context` per user
story and one `It` per acceptance scenario. Scenario 2.6 uses the same feature/story hierarchy in
`tests/e2e/extproc/opa_token_exchange_denial_test.go`, with the real broker and gRPC consumer.
Parameterized variants (decision variants in 3.1,
configuration errors in 4.4, bootstrap/built-in violations in 4.5) are table entries inside their
named `It` with individual assertions.

#### Scenario Mapping

| Spec Scenario | Test Description |
|---------------|------------------|
| 1.1 | `It("exchanges after exactly one allowing decision for an approved application")` |
| 1.2 | `It("returns client_policy_denied without consent link when governance data denies")` |
| 1.3 | `It("returns the policy denial, not a consent error, when no grant exists and the policy denies")` |
| 1.4 | `It("returns the missing-grant error with consent link when the policy allows")` |
| 1.5 | `It("returns invalid_target before any policy decision for an unregistered resource")` |
| 1.6 | `It("hides agent and grant failures behind deny and releases them on allow")` |
| 2.1 | `It("evaluates equal context once per path and permits with the Grant Context")` |
| 2.2 | `It("returns client_policy_denied decisions without consent URL for present and missing grants")` |
| 2.3 | `It("returns the grant denial and consent URL when the policy allows without a grant")` |
| 2.4 | `It("denies evaluation for a policy keyed on the token endpoint path")` |
| 2.5 | `It("authorizes approval create and sync with the approval input type")` |
| 2.6 | `It("returns caller-policy denial without consent recovery through ExtProc on both request paths")` in `tests/e2e/extproc/opa_token_exchange_denial_test.go` |
| 3.1 | `It("fails with opa_decision_invalid and 503 for every invalid decision variant")` |
| 3.2 | `It("fails with opa_evaluation_failed and 503 for errors and timeouts without fallback")` |
| 3.3 | `It("ends a canceled evaluation without token, permit or fallback")` |
| 3.4 | `It("ignores extra decision members and never exports them")` |
| 4.1 | `It("keeps token-exchange and impersonation engines independent")` |
| 4.2 | `It("rejects a candidate without the exact decision rule and keeps the previous revision")` |
| 4.3 | `It("serves liveness and withholds readiness until admission, failing after startup_timeout")` |
| 4.4 | `It("fails startup naming the key for invalid engine configuration")` |
| 4.5 | `It("rejects restricted-bootstrap violations, escaping files and prohibited built-ins")` |
| 4.6 | `It("admits a local bundle at startup and ignores later edits until restart")` |
| 4.7 | `It("keeps CEL-only deployments unchanged with no OPA engine")` |
| 4.8 | `It("excludes credentials and labels from envelope and signals and redacts the input")` |

Line numbers are filled in when the tests are written (Phase 2).

**Red Phase Requirements**: Realistic assertions on statuses, bodies, headers, audit records and
spans; no `XIt`, `PIt`, `Skip()` or placeholder failures; no "red phase" comments.
All scenarios compile and execute. New behavior must fail semantically before implementation;
Scenario 4.7 and already-working security/CEL regression variants may stay green. Never break
existing behavior or manufacture a failure to satisfy the red checkpoint.

**Test Data Strategy**: Fixtures for the shared cast (agent with labels and External ID, service
with labels and resource, grant, permission set, capability), a trusted client-assertion issuer,
and Rego/data bundles served by the in-process bundle server; local-bundle tests use a temp dir.

**Test Execution Flow**: Write scenarios (red) in Phase 2 → implement per story → green with
`just test-e2e-backend` and the container-free ExtProc command in T039 for Scenario 2.6.

**Bootstrap Strategy**: Production `app.Builder` and dual servers via `tests/e2e/bootstrap/`; fresh
database clone per test. Scenario 4.3 drives the managed engine with a bundle server that delays
its first response; 4.1 runs both engines with different bundle services.

**Helper Utilities**: In-memory span exporter and log capture (existing helpers); a bundle builder
helper that packs Rego and data into a tarball.

### Unit & Integration Tests

- `internal/domain/policyenvelope`: shared Envoy vectors, header/form exclusions, malformed query.
- `internal/domain/tokenexchange`: `ValidateAuthorization` (types, block exclusivity, ranges,
  inclusive bounds and immediately-outside values, omitted/explicit-zero equivalence in every
  source and programmatic construction with bounded effective deadlines); context projection (omitted optionals, `{}`
  labels, arrays, all five delegation members absent together, fresh maps); held-failure matrix
  for every post-service failure × {allow, deny, invalid, error}; CEL path ordering unchanged;
  evaluation classification (policy denial, 503); one shared projector's successful CEL/OPA
  parity with preserved lazy CEL query counts; domain approval validate/identity/authorize order,
  consume subject-only/no-policy regressions and AuthZEN handler kind-only serialization. Controlled
  lookup/admission barriers verify current-request snapshots without claiming cross-object atomicity.
- `internal/extproc/grantcontext` and `internal/extproc/server`: exact policy-denial parsing,
  noncaching, 403 body/headers without consent/challenge, precedence over concurrent exchange,
  no local policy/approval/forwarding, malformed response and ordinary consent-denial regressions;
  both divergence directions and controlled-clock reuse of a pre-update permit only until original
  expiry (≤60s), then fresh evaluation denial with unchanged binding/cache keys.
  Scenario 2.6 has one container-free complete consumer `It` in
  `tests/e2e/extproc/opa_token_exchange_denial_test.go` with header-only and body-bearing variants,
  using the real broker and gRPC ExtProc harness. Together with the 23 broker `It` blocks it
  preserves the 24-row one-to-one scenario mapping.
- `internal/adapters/policy/opa`: consumer descriptor names, two concurrent engines, race test.
- `internal/config`: decode hook (legacy and unknown keys named), validator, environment/flag/file precedence and inactive blocks; `cmd/agentic-identity-broker`: dotted flags and help.
- `internal/app`: readiness conjunction, concurrent await, timeout of either engine.
- Integration on embedded PostgreSQL: existing suites unchanged (`just test-integration-postgres`).

**Coverage Goals**: All branches of the held-failure matrix and outcome mapping; 100% of spec scenarios in E2E, including Scenario 2.6's ExtProc consumer variants.

## Complexity Tracking

| Violation | Why Needed | Simpler Alternative Rejected Because |
|-----------|------------|-------------------------------------|
| Superseding ADR for parts of `009-cel-for-authorization-policies`, `20261121-061324-opa-impersonation-authorization`, `048-authzen-delegation-pip`, `20261127-130441-object-labels-annotations`, `20261204-153127-agent-label-token-claims`, `20261208-173703-agent-label-opa-impersonation` (ADR-TXOPA) | Issue #458 asks for OPA on token exchange with service/agent context, which these ADRs exclude | Amending accepted ADRs in place is forbidden (Principle II) |
| A second OPA engine instance with its own copy of bundle data | Independent policy ownership (FR-002, CFG-004) | A shared engine couples admission and revisions of two owners |
| Resolution before authorization on the OPA path | Policies need service, agent and delegation; denial must not disclose grant state | Pre-resolution OPA would have no governance context |

Supersession records live only in the new ADR and the root `AGENTS.md` index entry added during
implementation (T001/T059); never edit the six merged ADRs to add back-references. The new ADR
explicitly covers `048-authzen-delegation-pip` §§1–2 resolver steps, its prior “never more
permissive” invariant and §4 consumer denial behavior. No accepted pre-existing middleware debt
is carried forward: domain approval authorization is part of this design.

## Approval Items

Every row is Proposed except ADR-TXOPA, whose draft has status Accepted and is accepted by merging
the PR. No approval is recorded by this plan. Details point at the authoritative text.

| ID | Type | Decision | Details |
| --- | --- | --- | --- |
| ADR-TXOPA | ADR | ADR draft `20261211-131810-opa-token-exchange-authorization` (status Accepted; accepted by merge): OPA for third-party token exchange, AuthZEN and approval caller authorization; partly supersedes ADRs `009-cel-for-authorization-policies`, `20261121-061324-opa-impersonation-authorization`, `048-authzen-delegation-pip`, `20261127-130441-object-labels-annotations`, `20261204-153127-agent-label-token-claims` decision 3, `20261208-173703-agent-label-opa-impersonation` | specs/20261211-123753-opa-token-exchange/adrs/20261211-131810-opa-token-exchange-authorization.md:1-220 |
| API-CFG | API | Proposed: `token_exchange.authorization.type: opa` and the `opa.*` keys with omitted/explicit-zero use-time defaults and positive inclusive ranges; file, environment, CLI and Helm with explicit flag > environment > file > use-time default precedence | specs/20261211-123753-opa-token-exchange/contracts/token-exchange-opa-config.yaml:9-53; specs/20261211-123753-opa-token-exchange/contracts/token-exchange-opa-config.yaml:106-125 |
| API-LEGACY | Decision | Proposed: the ignored placeholders `opa.policy_url`/`opa.policy_path` and every unknown `opa` key now fail startup naming the key (backward-incompatible for configs that set them) | specs/20261211-123753-opa-token-exchange/contracts/token-exchange-opa-config.yaml:55-67 |
| API-INPUT | API | Proposed: closed policy input `type: token_exchange`, broker-set top-level `operation: exchange\|evaluation` (`create\|sync` for `type: tool_approval`; absent on impersonation), with claim maps, resolved `service`/`agent` with labels, always-present normalized service.resource_uri as target authority, and matching all-or-nothing Grant Context members | specs/20261211-123753-opa-token-exchange/contracts/policy-input-decision.md:10-78 |
| API-EVAL-DENY | API | Proposed: AuthZEN OPA deny is HTTP 200 `AccessEvaluationPolicyDenial` (`client_policy_denied`, no `reason_user`, `no-store`); End-User API 3.3.0 | specs/20261211-123753-opa-token-exchange/contracts/openapi-enduser-delta.yaml:9-45 |
| API-EVAL-FAULT | API | Proposed: AuthZEN OPA invalid decision or evaluation failure is HTTP 503 with the existing `ErrorResponse` body, `no-store`, echoed `X-Request-ID` | specs/20261211-123753-opa-token-exchange/contracts/openapi-enduser-delta.yaml:47-65 |
| API-TOKEN-DOC | API | Proposed: `/oauth2/token` under OPA returns `invalid_target` before policy, a deny as `403 access_denied` without `error_uri` hiding grant state, faults as `500 server_error`; no wire-format change | specs/20261211-123753-opa-token-exchange/contracts/openapi-enduser-delta.yaml:67-76 |
| API-DIAG | API | Proposed: token-exchange span, metrics, log events and audit attributes; impersonation names unchanged; `opa_*` diagnostics also for third-party exchange; ExtProc reuses bounded denial signals for the new outcome | specs/20261211-123753-opa-token-exchange/contracts/observability.md:12-103 |
| D-APPROVAL | Decision | Proposed: under OPA the approval endpoints authorize the gateway with the same decision and `input.type: tool_approval`; deny 401, faults 503 (scope added relative to the issue) | specs/20261211-123753-opa-token-exchange/contracts/policy-input-decision.md:114-135 |
| D-ORDER | Decision | Proposed: on the OPA path resolve resource before authorization, disclosing registration to credential-validated callers unlike CEL; accept registration as nonconfidential, keep authoritative Service input, hold post-Service agent/grant failures; unauthorized callers cause repository reads | specs/20261211-123753-opa-token-exchange/research.md:74-109 |
| D-FRESHNESS | Decision | Proposed: use current-request label lookup snapshots and one current admitted revision per decision, with no atomic cross-object/revision snapshot; retain original ExtProc permit expiry (≤60s) after denying policy or label updates, unchanged cache keys and ExchangeResultBinding, no immediate token revocation | specs/20261211-123753-opa-token-exchange/research.md:248-257 |
| D-AUTHORITY | Decision | Proposed: each decision authorizes only its own operation; ExtProc requires both an unexpired evaluation permit and a successful compatible exchange, neither allow overrides a deny/fault; explicit broker-set operation permits intentional divergence in either direction | specs/20261211-123753-opa-token-exchange/research.md:238-246 |
| D-EXTPROC | Decision | Proposed: add narrow ExtProc caller-policy denial recognition in this feature rather than defer it; distinct uncached denial with existing precedence, no new config/dependency and unchanged permit/disabled-mode controls (scope added relative to the issue) | specs/20261211-123753-opa-token-exchange/research.md:268-291 |
| API-EXTPROC | API | Proposed: ExtProc returns terminal 403 access_denied for the exact broker client_policy_denied variant, no consent recovery/challenge, no-store, before resolution/exchange errors on both request paths | specs/20261211-123753-opa-token-exchange/contracts/openapi-enduser-delta.yaml:132-158 |

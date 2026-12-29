# Implementation Plan: Policy-Driven Tool Approvals with Decision Models

**Branch**: `claude/zealous-shannon-sz2gm1` | **Date**: 2026-11-24 | **Spec**: [spec.md](spec.md)

**Input**: Feature specification from `specs/20261123-194542-decision-model-tool-approvals/spec.md`

## Summary

ExtProc assesses a tool call only if the policy asks for the assessment with the function
`aib.assessment()` and no human decision applies. It stops that policy evaluation, builds a small
context, sends one request with fixed typed questions to a decision endpoint, and evaluates the
policy again. The function then returns the answers. The call then proceeds
without a person, waits for a person, or is denied.

A call that waits for a person gets the description and the risk level that the policy derived
from the answers. ExtProc sends the two values in the existing fields of the approval request.
The broker, its API, its database, and the approval page do not change for the assessment (D-16).
FR-063 adds one response member to the approval sync and one condition to the approval match.

ExtProc learns tool definitions from the `tools/list` responses that pass through it. The
context has the tool definition as the server listed it and the call as the agent sent it. The
organization values and the questions are keys of the ExtProc configuration, with the existing
loader, defaults, and validation. The default value of the questions is the default question
set of the spec (D-17).

The feature does not record cases, measure a model, or tune questions and thresholds. It has no
evaluation run and no evaluation record (D-18).

[research.md](research.md) records the design decisions `D-01` to `D-19` with their alternatives
and the verification record of 2026-11-24.
The contracts are in [contracts/](contracts/).

## Technical Context

**Language/Version**: Go 1.27.4. The React application does not change.

**Primary Dependencies**: Existing OPA library, `net/http` through `internal/extproc/httpclient`, `encoding/json`, Cobra and Viper, OpenTelemetry. The plan adds no dependency. It adds no OpenAI SDK and no gRPC protocol.

**Storage**: None. ExtProc keeps tool definitions in memory only. The feature adds no migration (DB-001).

**Testing**: Go unit tests and the Ginkgo ExtProc suite with `httptest` doubles and agentgateway containers.

**Target Platform**: The standalone ExtProc service behind agentgateway `v1.7.0` or later (D-14). The Helm chart does not deploy ExtProc and does not change.

**Performance Goals**: A call that the policy allows or denies gets no delay and no model request. An assessed call gets a maximum added delay of `request_timeout` (500 ms by default) and one more policy evaluation (100 ms by default). This bound includes the broker read for stale approval state and holds both for a call that proceeds and for a call that goes to the approval path, which makes no further broker read (D-15). The ExtProc filter of agentgateway has no message timeout of its own, thus the deadlines of ExtProc limit the delay. A request timeout of a route or of the client can still end the call (D-15). The copy of a `tools/list` response does not delay the response. A warm local `winnow:e4b` model needed 762 to 1,247 ms, thus the documentation tells operators to measure the model latency before they set `request_timeout` (D-15).

**Constraints**: A context of a maximum of `max_context_bytes` (16 KiB by default, 256 KiB at most), and a tool definition of a maximum of 16 KiB. A listing of a maximum of 1 MiB. A maximum of 10,000 tool definitions for each instance. A maximum of 64 model requests in progress for each instance. No argument value in a log, span, or metric of the feature. Each failure keeps the call for a person or denies it.

**Scale/Scope**: 20 acceptance scenarios in four user stories. One new ExtProc package. No subcommand, no migration, one additive API response member (FR-063), and no change to the web application. Hundreds of target servers without configuration for each server.

## Constitution Check

The feature adds no domain entity and no typed identifier. The behavior of the broker does not
change.

| Principles | Decision and gate |
|---|---|
| I, III | The default mode is `disabled`, and automatic approval needs the mode `auto_approve` (D-19). Each failure keeps the call for a person or denies it (D-04). The system conditions of FR-041 are Go code that a policy cannot disable (D-05). The plan adds no cryptography. The assurance case gets the new trust boundary (SR-011). |
| II, V | Write `adrs/20261124-212043-decision-model-assessment.md`. The ADR is short, about one page. It records only the four architectural decisions that the spec names: the assessment at ExtProc that the policy asks for with the function `aib.assessment()` (D-01, D-05), tool definitions from servers (D-02), the outbound decision request (D-03, D-14), and the extended policy contract (D-05). It refers to [research.md](research.md) for the alternatives, the other decisions, and the verification record, and does not copy them. It records that the leaf package `internal/domain/approval/toolpattern` of `adrs/035-shared-tool-pattern-matching.md` also owns the arguments hash. The import rule of that ADR stays. It supersedes in part two Accepted ADRs: the request flow and the policy contract of `adrs/028-opa-extproc-authorization.md`, and the gate of `adrs/036-extproc-approval-cache-and-gate.md`. The new ADR names each superseded decision. The two older ADR files do not change (Principle II). `028-opa-extproc-authorization` is already superseded in part by `adrs/048-authzen-delegation-pip.md` §§4–5, which is Accepted and merged. The new ADR follows `048-authzen-delegation-pip` and does not supersede it: with the grant context enabled, ExtProc checks the permit deadline immediately before the evaluation with the assessment and before an automatic forward, and returns HTTP 503 after the deadline (`048-authzen-delegation-pip` §3, FR-046). The rule "no approval records in the policy input" of `adrs/036-extproc-approval-cache-and-gate.md` stays. Add the terms of the spec to the glossary in `ARCHITECTURE.md`. Correct the stale `OPADecision` entry there, because this feature changes that type. |
| IV, X | The assessment changes no OpenAPI document (API-001). FR-063 adds one response member, which the stakeholder asked for on 2026-12-27. The stakeholder approved the three contracts of API-006 and re-confirmed the post-approval amendments on 2026-12-12 (T020). |
| VI, XII | ExtProc has its own structure under `adrs/011-extproc-standalone-binary.md`: packages under `internal/extproc/` and wiring in `cmd/extproc-token-exchange/root.go`. The new package has no import from broker adapters. The broker gets no new wiring. Its only behavior change is the response member of FR-063. |
| VII | New keys are in the ExtProc configuration schema with defaults and validation ([contracts/assessment-configuration.md](contracts/assessment-configuration.md)). They include the organization values and the questions with their default. Each key with a single value and the list `internal_domains` get a CLI flag and an environment variable, with the source order of the existing loader: CLI flags, environment variables, YAML file, defaults. The structured key `questions` is a YAML value only, as the existing structured keys of ExtProc are (`telemetry.exporter.headers`, `telemetry.resource_attributes`). The ADR and Complexity Tracking record this boundary, and the scoped Principle VII exception was explicitly approved on 2026-12-12 (T020). The plan adds no file format for these values. Update `docs/configuration.md`, the examples, `configs/config.extproc.docker.yaml`, and `internal/extproc/AGENTS.md`. The documentation states the minimum agentgateway release `v1.7.0` and the gateway requirements of [contracts/decision-request.md](contracts/decision-request.md). The Helm chart does not deploy ExtProc, thus it does not change. |
| VIII, XIII | Write one Ginkgo case for each of the 20 scenarios before behavior, with realistic assertions and no pending or skipped case. Write unit tests first for the parser, the context builder, the validation, the automatic approval conditions, and the telemetry. |
| IX | The feature adds no migration, no column, and no repository change (DB-001). |
| XI, XIV | The feature changes no page and no component, thus the design system rules have no subject and the spec needs no wireframe. The spec has three journeys and a `shadow` variant with configuration, HTTP exchanges, and a table of the page values before and after. |
| XV | [contracts/observability.md](contracts/observability.md) defines the one event, the span (including `error.type` on error paths per section 3.4), the instruments, and the three new attributes of the existing decision record. Add the `assessment` namespace to `coding-standards/OPENTELEMETRY.md`. Because T053 extends the existing `opa authorization decision` log statement (D-12), add scoped exceptions for that record to `coding-standards/LOGGING.md` in this PR: section 2.2 (omitted `event` and retained `action` key) and section 6.2 (`tool_name` and `target_server_name`) (T031, T109). The model client writes only the W3C `traceparent` header with an empty `tracestate` (no `tracestate`, `baggage`, or other propagation headers) and adds a scoped exception to `OPENTELEMETRY.md` section 3.6 in T032. The tests that the two standards require come before the telemetry code: the credential in log records and spans, and the attribute set of each instrument. Section 10 of `coding-standards/OPENTELEMETRY.md` also requires a description of the new span and of each new attribute key in `docs/reference/telemetry-descriptions.yaml`, a doc comment on each typed value constant (including `error.type` values), and the page `docs/reference/telemetry.md` regenerated with `just telemetry-doc`. `TestReferenceIsCurrent` fails without them. |

**Gate outcome**: One scoped Principle VII exception is recorded under Complexity Tracking (the
YAML-only `questions` key, recorded in the ADR and explicitly approved on 2026-12-12 in T020).
The verification of D-02, D-03, D-07, D-14, and D-15 is complete, the contracts agree with the
results, and the stakeholder approved the three contracts of API-006 and re-confirmed their
post-approval amendments on 2026-12-12 (T020). The ADR is a part of the pull request and has the
status Accepted.

## Project Structure

### Documentation (this feature)

```text
specs/20261123-194542-decision-model-tool-approvals/
├── spec.md
├── decision-model-research.md       # Guidance about decision models (R-01 to R-20)
├── plan.md                          # This file
├── research.md                      # Design decisions (D-01 to D-19) and verification record
├── data-model.md
├── quickstart.md
├── contracts/
│   ├── policy-assessment.md         # Policy input and policy result
│   ├── decision-request.md          # Request to the decision endpoint
│   ├── assessment-configuration.md  # Configuration keys and the question set
│   └── observability.md             # Logs, spans, metrics
├── checklists/requirements.md
└── tasks.md                         # Output of /speckit-tasks
```

### Source areas

```text
internal/extproc/
├── assessment/                      # NEW: tool definition store, listing parser, context
│                                    #      builder, model client, answer validation,
│                                    #      assessor, system rules, automatic approval
│                                    #      conditions, telemetry
├── authorization/decision.go        # approval_context on an allow result (D-05)
├── authorization/authorizer.go      # Three attributes on the existing decision record (D-12),
│                                    #      the outcome "assessment requested" (D-05)
├── approval/gate.go                 # Gate in two steps (D-01)
├── approval/cache.go                # Lookup of a matching pending approval (D-07)
├── config/                          # New keys, defaults (with the default questions), validation
├── server/server.go                 # Assessment in the approval branch, response observation
└── httpclient/                      # Option for a client with its own trace propagator (D-03)
cmd/extproc-token-exchange/root.go   # Wiring
internal/telemetryhttp/transport.go  # Transport with a fixed propagator, for the decision endpoint

internal/domain/approval/toolpattern/              # Arguments hash with its canonical form (D-07)

tests/e2e/extproc/
docker-compose.yml, tests/e2e/**/agentgateway*_test.go, .github/workflows/   # agentgateway v1.7.0 at each pin site (D-14)
mocks/agentgateway/config.yaml       # decision endpoint example in the llm section
examples/config/, configs/, docs/configuration.md, docs/resources/assurance-case.md
examples/config/extproc-tool-assessment.yaml   # each key, with the default questions in full (FR-024)
examples/config/assessment-policy.rego      # example policy of the spec journeys
docs/guides/assess-tool-calls.md           # NEW: authoring rules with examples (FR-027, FR-039), SR-010 notice
docs/guides/token-exchange-gateway.md      # minimum agentgateway release, automatic approval (T100a)
docs/reference/telemetry-descriptions.yaml, docs/reference/telemetry.md   # span and attribute descriptions, generated reference
ARCHITECTURE.md, adrs/, coding-standards/OPENTELEMETRY.md, internal/extproc/AGENTS.md
```

Apart from FR-063, the plan changes no file under `internal/adapters/`, `migrations/`, `api/`, `docs/api/`, or
`web/`. Under `internal/domain/storage/`, only `tool_approval.go` changes: `ComputeArgumentsHash`
calls the function of the leaf package, and each hash value stays the same (D-07). The behavior
of the broker does not change. FR-063 changes `api/enduser/openapi.yaml`,
`docs/api/approval-endpoints.md`, and `sync_handler.go` in
`internal/adapters/http/handlers/approval/`.

**Structure Decision**: The feature uses the existing structure. ExtProc gets one new package,
because the assessment is one cohesive subject with no existing owner. The package receives its
dependencies through constructors, and `root.go` connects them. The server uses the assessor of
the package directly, and it gets the approval steps of an assessed call through one small
interface (`AssessmentGate`).

Five seams need care:

- **The approval branch** (`processRequestBody` in `internal/extproc/server/server.go`). The new sequence is in D-01. The branch already checks the permit deadline of `048-authzen-delegation-pip` via `grantContextExpired` before the policy evaluation and before the gate. The sequence keeps these checks and adds one before the evaluation with the assessment and one before an automatic forward (FR-046). The gate gets the description and the risk level of the evaluation with the assessment in the existing fields of `approval.Invocation`.
- **The policy function** (`aib.assessment()`, D-01). `internal/extproc/assessment/` registers the function one time for the process, and only the ExtProc binary imports that package. The server gives each evaluation its state in the context of the evaluation. The authorizer reports the stop as the outcome "assessment requested" and gives the decision log only the result of the function (D-05). The published capabilities file has the declaration.
- **The response phase** (`Process` in `internal/extproc/server/server.go`). Today, the server discards the stream state after the request body. For a `tools/list` request, it keeps a small state and copies the response chunks (D-02). The verification showed that the request and the response of one exchange use one gRPC stream. The bytes that the client receives do not change.
- **The pending lookup** (`Record.matchable` in `internal/extproc/approval/cache.go`). `Record.matchable` accepts only approved records. The lookup for a pending approval is a separate function, so that a pending record never lets a call proceed (D-07).
- **The decision parser** (`ParseDecision` in `internal/extproc/authorization/decision.go`). The `allow` case discards all other fields today. It must read the `approval_context`. The audit switch in `finalizeDecision` must also change.

## Implementation Phase Overview

| Phase | Purpose |
|---|---|
| Phase 0 | Refactoring without a behavior change: divide `Gate.Evaluate` into "find an existing decision" and "create a pending approval". Move the arguments hash to the leaf package `internal/domain/approval/toolpattern`, which ExtProc can import (D-07). |
| Phase 1 | Setup: read the scoped `AGENTS.md` files and prepare the test doubles. Confirm that agentgateway `v1.7.0` remains pinned at each pin site of D-14 (already updated on `main` in PR #566). Run `just test-e2e-backend` (D-07 real-broker verification), `just test-e2e-docker`, and `just test-e2e-extproc`. Change the report entries of the verification cases into assertions (see "Verification with agentgateway"). |
| Phase 2 | Design preconditions: the stakeholder approvals, the ADR, the glossary, the configuration examples, the review of the default question set, the observability contract, and the 20 acceptance cases. |
| Phase 2.5 | Foundations, each with tests first: configuration keys with the default questions, listing parser and store, context builder, model client, answer validation, decision parser, and the automatic approval conditions of FR-041. |
| US2 | The model interface in the request path: context, one request, no request for other calls. |
| US3 | Each failure status, the second identical call, and the system rules for the policy result. |
| US1 | The four modes. The policy function. The description and the risk level of the evaluation with the assessment in the approval request. The example policy. The authoring rules for questions and for policy descriptions. |
| US4 | Automatic approval with the conditions of FR-041. |
| Phase N | Constitution compliance: documentation, assurance case, security review, full gate. |

- [x] Phase 0 (refactoring): Include. The gate does two tasks in one function today. A separate change lets reviewers approve the structure before the feature.
- [x] Phase 2.7 (entity boilerplate): Skip. The feature adds no entity, no handler, and no repository.

The sequence of the user stories differs from their numbers for one reason. US2 and US3 supply
the request path that US1 uses for the approver.

One pull request delivers the full feature. The phases give the sequence of the work in that
pull request. Automatic approval is a part of the delivery and stays disabled by default.

**The default questions have no measurement.** A measurement of a model, of the questions, or of
a policy is out of scope (D-18). The wording of three default questions changed after a smoke
test, and no model measured the new wording (D-17). A design review compares each default
question with the authoring rules before the question gets into code. The documentation states
that the questions and the example thresholds have no measured results, and that the operator is
responsible for the thresholds of each automatic approval rule (SR-010).

## Testing Strategy

### Canonical acceptance mapping

Each row is one future Ginkgo `It` with its scenario identifier. The paths are design targets.
The tests do not exist at this time. The scenario cases use the ExtProc suite with the broker
double. One journey case, after the table, uses the real broker.

Some scenarios state that nothing changes or that no model request occurs. Such a result is also
true before the feature exists. Thus, each row has a minimum of one result that is false without
the feature: a status in the decision record of the evaluation with the assessment, an exact number of model
requests, the startup event, or a control call in the same case. A control call is an assessed
share that the case sends before the calls of the scenario. It proves that the double can show a
model request (Principle XIII).

| Scenario | Observable result |
|---|---|
| US1.1 | External editor share: the tool double gets no call. The create request at the broker double has `risk_level: critical` and the description "Share a Drive file with a party outside the organization". |
| US1.2 | Internal reader share in the `guidance` mode: the create request has `risk_level: low` and the description "Share a Drive file inside the organization". |
| US1.3 | The mode `disabled`: the startup event `assessment.question_set.loaded` has `mode: disabled`. The model double gets no request, and the create request equals the request of today byte for byte. |
| US1.4 | The `shadow` mode: one model request, the create request equals the request of today, and the decision record of the evaluation with the assessment has the answers. |
| US2.1 | One model request with the default questions, the organization values, the server name, the listed definition, and the tool name and the arguments as the agent sent them. |
| US2.2 | The request body has no principal, agent identifier, session identifier, credential, risk level, policy description, or other tool. With telemetry enabled and synthetic `baggage` and `tracestate` on the tool call, the headers that the endpoint double received have `traceparent` and no other propagation header, and no synthetic value. |
| US2.3 | Arguments that make the context larger than the limit: no model request, and the call waits in each mode. In each mode apart from `disabled`, the decision record of the evaluation with the assessment has `assessment_status: context_too_large`. |
| US2.4 | A server without a listing: no model request, and the decision record of the evaluation with the assessment has `assessment_status: definition_missing`. The create request equals the request of today. |
| US2.5 | Two requests with equal bytes for the questions and the first three sections. The injected text is only in `call`. |
| US2.6 | Startup fails for an invalid question in the configuration and for a missing organization value. The error names the question or the key. |
| US2.7 | A control call causes one model request. The calls that the policy allows or denies in rules that do not read the assessment then cause no model request: the double still has one request. |
| US2.8 | A control call causes one model request. The existing permanent denial then denies its call, and the existing session approval lets its call proceed. The double still has one request. |
| US3.1 | Timeout in the `auto_approve` mode: the double received one request, and the decision record of the evaluation with the assessment has `assessment_status: timeout`. The create request has the description and the risk level of the policy for the status `timeout`. |
| US3.2 | A refusal, a missing answer, and an invalid probability each give `assessment_status: incomplete` in the decision record of the evaluation with the assessment, and a create request. |
| US3.3 | Endpoint not available in the `auto_approve` mode: the decision record of the evaluation with the assessment has `assessment_status: unavailable`. The create request has the description and the risk level of the policy for that status. |
| US3.4 | Two identical calls cause exactly one model request, and the second create request at the broker double carries the first-evaluation description and the same arguments (`tests/e2e/approval_api_test.go` proves broker idempotency and URL reuse). |
| US3.5 | With `incomplete`, the decision record of the evaluation with the assessment has the action `allow`. The call ends as a pending approval. |
| US4.1 | The call gets to the tool double, the broker double gets no create request, and the decision record of the evaluation with the assessment has the action `allow`, the answers, and no argument value. |
| US4.2 | The external editor share waits for a person. The create request has `risk_level: critical`, as in US1.1. |
| US4.3 | The `guidance` mode with an `allow` result of the evaluation with the assessment: the decision record of the evaluation with the assessment has `assessment_mode: guidance` and the action `allow`. The call waits. |
| US4.4 | The broker double holds a denial of the identical call. The call waits for a person with the description of the assessment. The same share for another file gets to the tool. |
| US4.5 | A batch with one call whose policy ignores the status: HTTP 403, no model request, and no create request. |

The cases are in `tests/e2e/extproc/tool_assessment_test.go`. This file contains only the 22
scenario cases.

Journey 1 also has a full-stack case in the backend suite, `tests/e2e/tool_assessment_journey_test.go`
(T131). It starts the real broker on PostgreSQL and the production ExtProc composition against it,
as `tests/e2e/incremental_authorization_gateway_test.go` does, with a decision endpoint double. It
follows Journey 1 from the listing to the stored pending approval, the approval detail through the
End-User API, and Alice's denial; a retried call is then denied without a model request. A second
case approves the request once and asserts that the retried call is forwarded and the approval is
consumed. The scenario cases above stop at the broker double, because each of them asserts the
create request byte for byte; the journey case proves that the real broker stores and enforces the
result. The signal test is in `tests/e2e/extproc/assessment_signals_test.go`. It is not
an acceptance scenario. The cases use the existing bootstrap with the broker double
(`bootstrap/broker.go`) and a new decision endpoint double in the same directory. The test sends
response-phase messages with a `tools/list` result to supply definitions. The messages use the
observed gateway form: `text/event-stream`, one `data:` line, and one empty end-of-stream chunk
(D-02).

The feature changes no page, thus it adds no browser case. The existing approval API suite
`tests/e2e/approval_api_test.go` (US1 detail assertions) already proves that the broker stores
and returns the description and the risk level of a create request.

The ExtProc suite uses the constructor that `root.go` uses for the assessment parts, so that the
tests do not copy the wiring.

New fixtures: the organization values in the test configuration, the policy of the spec under
`tests/e2e/extproc/fixtures/policies/`, and one tool listing. The journey policy has only one
tool. Thus, the fixture policy adds rules for four synthetic tools: one that the policy allows
in a rule that does not read the assessment (US2.7), one that only the default denies (US2.7), a second one for which the
policy reads the assessment (US2.8), and one for which the policy returns `allow` for each
assessment status (US3.5). The tool listing has a definition for each tool that a case assesses.
The cases use the default question set. One fixture is a configuration with an invalid question for US2.6. All values are
synthetic.

### Verification with agentgateway

The verification cases of 2026-11-24 stay in the suites. They are not acceptance scenarios. The
results are in the verification record of [research.md](research.md).

Some results of that record are report entries that a person read. Phase 1 changes them into
assertions on the supported image, so that a passing run proves them:

- The first listing page has a `nextCursor` value. The case follows it and finds a known tool of the second page.
- The content type, the event framing, and the compression of a listing response have the values that the listing parser needs.
- The request with two `input_text` parts gets to the OpenAI-format double and to the System One-format double. The case compares the full translated body and the credential.
- The response `model` value arrives without a change. The request and the response use different model names.
- A missing container runtime makes the cases fail. It does not skip them.

| Decision | File | Proof |
|---|---|---|
| D-02, D-15 | `tests/e2e/extproc/assessment_gateway_verification_test.go` | ExtProc receives the body of a `tools/list` response on the stream of the request. The definition is intact, and the client receives the bytes that ExtProc returned. Compression, pages, two targets on one route, and a 6 s delay in the request-body phase. |
| D-03, D-14 | `tests/e2e/extproc/assessment_decision_endpoint_verification_test.go` | The text form gets to an OpenAI-format double and to a System One-format double behind agentgateway `v1.7.0`. An `input_json` part fails for System One. One instance serves `llm` and `binds`. |
| D-07 | `tests/e2e/approval_api_test.go` | The sync response of the real broker contains an unexpired pending approval with exact patterns. A duplicate create returns it without a change. |

### Unit proof

Unit tests come first for each of these subjects:

- The questions: the default value equals the questions of the spec and of the example file and obeys each rule, a list in the configuration replaces the full default list, and each invalid question stops the startup.
- The listing parser: event-stream bodies with one or more events, JSON bodies, pages, a result with unknown fields, an error result, a size at the limit and one byte more, and bodies that are not valid. A tool without an input schema.
- The store: the latest definition applies, the limit, full replacement of a server's stored definitions on a valid complete listing (no request cursor and no `nextCursor`) versus page merge on a paginated listing, the removal of all definitions of a server after a listing that ExtProc cannot read, and the marker for an oversized definition.
- The context builder: the tool definition and the arguments without a selection or a change, an argument that the input schema does not list, sorted map keys, a context at the size limit and one byte more, and a constant byte sequence for equal input. A call without arguments.
- The answer validation: each status of D-04, the tolerance of 0.01, level entries in a different sequence, a missing or duplicate level `value`, a wrong level `label`, and each invalid `model` value.
- The model client: request shape, per-request `credential_file` read with ASCII whitespace trimming and runtime failure handling (`unavailable`/`credential`), `traceparent`-only trace header injection with empty `tracestate` (no `tracestate`, `baggage`, or other propagation headers, and no trace header when telemetry is disabled), deadline, single attempt, 256 KiB limit, and the 64-request concurrency limit (`assessment.unavailable_reason=concurrency_limited`).
- The decision parser and the system rules of [contracts/policy-assessment.md](contracts/policy-assessment.md): the `approval_context` of an `allow` result after a downgrade, a denial after an error, a timeout, or an undefined result of each evaluation, an `allow` result of an evaluation that did not call the function, and HTTP 503 without the evaluation with the assessment after the permit deadline of `048-authzen-delegation-pip`, with the grant context enabled (FR-046).
- The gate: the pending lookup by principal, agent, tool name, and `arguments_hash` (a call with an added argument does not match), the read-only lookup for a permanent denial, and the create request of the reuse path with the policy result for the status `not_required`.
- The arguments hash in `internal/domain/approval/toolpattern`: `1`, `1.0`, `1e0`, and numbers in nested values give one hash through the decoder of ExtProc and through the decoder of the broker. The hash of each existing broker value does not change.
- The authorizer: each evaluation outcome (a result, an undefined result, an error, a timeout, "assessment requested") with the prepared query and with the SDK. The stopped evaluation has no decision record. The decision record of an evaluation in which the function returned an assessment has the three new attributes, and the record of each other evaluation does not change (D-12).
- The modes: each of the four modes, with the result that the system uses in the modes `shadow` and `guidance` (FR-009).
- The automatic approval conditions: each condition of FR-041. A permanent denial gives a denial (FR-042).
- The telemetry: the startup event, the span name, lifecycle boundary, attributes (including `assessment.unavailable_reason` and `error.type` on error paths), and status, the attribute set of each instrument, and no tool name in a signal of the feature.
- The server: a batched MCP request and a request that is not MCP cause no assessment. The create request has no field that the request of today does not have (FR-038).
- The failure conditions of SC-002: a minimum of 20 conditions in the `auto_approve` mode with a policy that allows the call. No condition lets the call proceed.
- The configuration: defaults, each validation rule, and a missing organization value. The source order for each key with a flag: CLI flag, environment variable, YAML file, default.
- The example policy: the OPA library evaluates it against the inputs of journeys 1 to 3, and each description is a constant text of the policy.

A fuzz test covers the listing parser, because it reads data from MCP servers.

One test reads all log records, spans, and metric attributes of the ExtProc cases. It makes sure
that no signal contains an argument value, a definition text, a question text, or the credential
of the fixtures (FR-061). The task list writes this test before the telemetry code.

**Coverage goals**: 100% of the acceptance scenarios. Each rule of the contracts has a minimum of
one unit test. Run the checks of [quickstart.md](quickstart.md).

## Complexity Tracking

One scoped exception to Constitution Principle VII and two complexity items require tracking:

| Item | Reason | Simpler alternative and its problem |
|---|---|---|
| Principle VII exception: `authorization.assessment.questions` is YAML-only (no CLI flag or `EXTPROC_` environment variable; recorded in `adrs/20261124-212043-decision-model-assessment.md`, explicitly approved on 2026-12-12 in T020) | The question set is a structured list of objects with nested criteria and scale levels, matching existing YAML-only structured ExtProc keys (`telemetry.exporter.headers`, `telemetry.resource_attributes`). | Passing the full question set as one JSON string in an environment variable or CLI flag; error-prone to escape and inconsistent with existing structured ExtProc keys. |
| Observation of response bodies in ExtProc | The model needs the tool definition, and the operator cannot describe hundreds of servers. | A catalog of tool descriptions. The stakeholder rejected it. |
| A policy function that stops the evaluation, and a second policy evaluation | The policy stays the only decision source, and it asks for the assessment where it needs it (D-01). | A decision in Go code from the answers: the operator cannot review or audit it as policy. An input key with a first result as the switch: the policy is harder to read and to maintain (D-01). |

The plan does not add these items:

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

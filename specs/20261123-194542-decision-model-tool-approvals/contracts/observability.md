# Contract: Observability (logs, metrics, traces)

**Feature**: [spec.md](../spec.md) FR-060 to FR-062, SR-007 | **Decisions**: [research.md](../research.md) D-12

Operators make alerts from these names. After release, a new name for an event, a span, an
instrument, or an attribute is a breaking change.

This contract obeys `coding-standards/LOGGING.md` and `coding-standards/OPENTELEMETRY.md`. The
implementation adds the namespace `assessment` to the namespace table in section 4.1 of
`coding-standards/OPENTELEMETRY.md`. It adds the instruments to "What is Instrumented" in
`docs/configuration.md`.

## The record of an assessed call

The feature writes no separate audit record (FR-060, D-12). It uses the existing decision record
of ExtProc.

### The existing decision record of ExtProc

ExtProc already writes the record "opa authorization decision" for each policy evaluation
(`internal/extproc/authorization/authorizer.go`). The evaluation that stops at the first call of
`aib.assessment()` is not a decision and gets no record (D-05). In the `guidance` and
`auto_approve` modes, an assessed call thus has one record. In the `shadow` mode, it has two: one
for the evaluation with the status `disabled`, and one for the evaluation with the assessment.

| Attribute | Value | Present |
|---|---|---|
| `action` | The action of the policy result | Each evaluation, as today |
| `reasons` | The reasons of a denial | Each evaluation, as today |
| `tool_name`, `method`, `protocol`, `target_server_name` | The dimensions of the request | Each evaluation, as today |
| `duration_ms`, `result_code` | The duration and the result of the evaluation | Each evaluation, as today |
| `assessment_mode` | `shadow`, `guidance`, or `auto_approve` | New. Only for an evaluation in which the function returned an assessment in an enabled mode |
| `assessment_status` | A status of D-04 | New. Only for an evaluation in which the function returned an assessment in an enabled mode |
| `assessment_answers` | A group with the question name as the key. The value is the probability, or the list of level probabilities, or the answer state if no value exists | New. Only for an evaluation in which the function returned an assessment in an enabled mode |

The record of each other evaluation does not change: an evaluation that did not call the function, each evaluation in the `disabled` mode, and the first evaluation in the `shadow` mode. The question names are
values of the configuration. The record does not have the answering model, because that value
comes from the response of the decision endpoint and no configuration bounds it
(`coding-standards/LOGGING.md`, section 6.2).

In the `shadow` mode, the `action` of the second record is the action that the policy returns
with the assessment. The system does not use it (FR-009).

The `action` of the record is the action of the policy result. It is not the outcome of the
call, because the system applies its rules after the authorizer writes the record
([policy-assessment.md](policy-assessment.md), section 4). The table shows how to find the
outcome from the record with the assessment attributes (FR-060).

| `assessment_mode` | `result_code` | `action` | `assessment_status` | Outcome of the call |
|---|---|---|---|---|
| `shadow` | each value | each value | each value | The outcome of the first record |
| `guidance` or `auto_approve` | each value apart from `ok` | `deny` | each value | Denied |
| `guidance` or `auto_approve` | `ok` | each action apart from `allow` and `approval_required` | each value | Denied |
| `guidance` or `auto_approve` | `ok` | `approval_required` | `not_required` | The existing decision of a person applies, or the call waits for the existing pending approval |
| `guidance` or `auto_approve` | `ok` | `approval_required` | each other value | Waits for a person |
| `guidance` or `auto_approve` | `ok` | `allow` | `not_applicable` | Denied for a tool call in a batch (FR-065). The result applies for each other request. |
| `guidance` or `auto_approve` | `ok` | `allow` | `not_required` | As for `approval_required` with this status: an approval lets the call proceed, a permanent denial denies it, and a pending approval keeps it waiting |
| `guidance` | `ok` | `allow` | each other value | Waits for a person |
| `auto_approve` | `ok` | `allow` | each other value apart from `complete` | Waits for a person |
| `auto_approve` | `ok` | `allow` | `complete` | Proceeds without a person |

A call that waits for a person is denied if the broker cannot create the pending approval, as
before this feature.

If the permit deadline of `adrs/048-authzen-delegation-pip.md` passes before the evaluation
with the assessment, no record with the assessment attributes exists, and the call gets HTTP 503 (FR-046). The `assessment.outcome`
of the span and the counter is then `denied`, because the call does not proceed.

Four cases have no row. In each of them, the record of the last row keeps the action `allow` and
the status `complete`, because the authorizer writes the record before the gate. Use
`assessment.outcome` of the span `extproc.assessment` or of the counter for the path that the
system selected. In the last row, if a permanent denial applied at that time, the system
denied the call, and the record does not show this. Also in the last row, if the approval state
was stale and the broker read before the forward failed, timed out, or had no budget left
(FR-042), or if the state held a denial of the identical call (FR-064), the call went to the
approval path, and `assessment.outcome` is `human_review`. That path made no further broker read,
because the gate read before the assessment confirmed a miss. In each `human_review` case, the permit was valid at the check before the gate
match (FR-046), and the gate matched the call again against the cache it held before it created a
pending approval: a held permanent denial denied the call, also in stale state, and a matching
approval in fresh state let it proceed as in `036-extproc-approval-cache-and-gate`. The existing
span `extproc.approval.gate` shows that result in `approval.outcome` (`deny`, `proceed`, or
`elicit`), and `assessment.outcome` stays `human_review`. If the permit deadline passed before the
gate match, the call got HTTP 503 with no gate action, and `assessment.outcome` is `denied` in each
enabled mode, the `shadow` mode included. The log event `extproc.grant_context.permit_expired`
shows the cause. Also in the last row, if the permit deadline
of `adrs/048-authzen-delegation-pip.md` passed before the forward, the call got HTTP 503 (FR-046). The span `extproc.assessment` and the counter
`extproc.assessment.requests` have the outcome of each assessed call in `assessment.outcome`.

The record already goes through OpenTelemetry. The logger of ExtProc has a bridge to the
OpenTelemetry log pipeline, which is active if `telemetry.enabled` and `telemetry.logs.enabled`
are true. Each evaluation also has the existing span `extproc.opa.evaluate`. The span gets no new
attribute. The span of the stopped evaluation has the value `assessment_requested` in the
existing attribute `authorization.result_code` and no `authorization.action`.

A policy must not write argument values or assessment data into its `reasons`.

### The decision log of OPA

- If the OPA configuration enables decision logs, OPA writes the full input and the result of each evaluation. The input contains `mcp.arguments`. In each mode apart from `disabled`, the entry of an evaluation that called the function has only the object that the function returned in `nd_builtin_cache` (D-05). ExtProc does not use the cache of OPA for non-deterministic functions. Thus, the log has no operand and no result of another function, for example a bearer token of `http.send`. In the `disabled` mode, ExtProc adds nothing to the entry. For the stopped evaluation, the log has one entry with an error and without a result. An operator can use the log for an analysis outside the product.
- OPA writes decision logs only if ExtProc uses an OPA configuration file. With a local policy path, no decision log exists. The decision record of ExtProc exists in each case.
- The operator decides who can read the log and whether to mask a part of it.
- The input has the arguments of a call in three places: `/input/mcp/arguments`, `/input/parsed_body/params/arguments`, and the raw request body in the string `/input/attributes/request/http/body`. The input builder of ExtProc writes the second and the third for each evaluation. A mask that removes only `/input/mcp/arguments` thus leaves the values in the log. This mask removes all three:

```rego
package system.log

mask contains "/input/mcp/arguments"

mask contains "/input/parsed_body/params/arguments"

mask contains "/input/attributes/request/http/body"
```

The mask applies to each evaluation, thus also to the stopped evaluation of a call. It removes the
full raw body, because a mask cannot remove a part of a string. A policy that reads the raw body
still gets it: the mask changes only the log event.

## Data that no signal contains

This contract applies to the signals that ExtProc writes for this feature and to the new
attributes of the existing decision record. None of them contains these items:

- An argument value or an argument name
- The assessment context or a part of it
- Text from a tool definition
- Question text or criteria
- The request body or the response body of the model request
- The credential for the decision endpoint
- A principal.

The feature adds no tool name to a signal. The existing decision record keeps its `tool_name`
attribute (D-12).

## Structured log events

| `event` | Level | Written by | Attributes |
|---|---|---|---|
| `assessment.question_set.loaded` | INFO | ExtProc at startup, in each mode | `question_count`, `mode` (one of the four modes, including `disabled`) |
| `assessment.model_request.failed` | WARN | ExtProc, one time for each assessed call with the status `timeout` or `unavailable`, apart from a call that the agent canceled | `error_kind`: `timeout`, `endpoint`, `credential`, or `concurrency_limited` |
| `extproc.approval.read_failed` | WARN | ExtProc, one time for each failed read of the approval state for a tool call, in each mode, apart from a call that the agent canceled | `error_kind`: `rate_limited`, `timeout`, `outdated_state`, or `unavailable` |

A call can continue after these failures, thus the caller gets no error, and the record is the only
log signal. The two failure records contain no error text, because the text can contain the URL of
the endpoint or the principal. The feature writes no other separate record for one call.

## Spans

| Span name | Kind | Parent | Attributes |
|---|---|---|---|
| `extproc.assessment` | Internal | The span of the request | `assessment.status`, `assessment.outcome`, `assessment.unavailable_reason` (only when `assessment.status` is `unavailable`), `error.type` (only when `assessment.status` is `timeout` or `unavailable`, apart from `canceled`) |

The span `extproc.assessment` starts when ExtProc begins an assessment attempt (after a policy
evaluation called the function and the gate finds no existing human decision or matching
pending approval). It ends after the system rules ([policy-assessment.md](policy-assessment.md),
section 4) select the call outcome, before `Gate.CreatePending` runs and before ExtProc forwards
the call to the target server.

The feature adds no client span. The outbound client of ExtProc (`internal/telemetryhttp`)
already starts the client span `http.request` for each request. For the model request, that span
is a child of `extproc.assessment`. It has the HTTP attributes, and it gets the error status for
a transport error and for an HTTP error status.

The span `extproc.assessment` sets `codes.Error` and `error.type` only for `timeout` and
`unavailable` (`coding-standards/OPENTELEMETRY.md`, section 3.4). `error.type` is `timeout` when
`assessment.status` is `timeout`, and equals `assessment.unavailable_reason` (`endpoint`,
`credential`, or `concurrency_limited`) when `assessment.status` is `unavailable`. The reason
`canceled` is not a failure, thus it does not set `codes.Error` or `error.type`. The same applies
to the other statuses.

## Metrics

All instruments use the existing meter `extproc`. ExtProc makes each instrument one time in a
constructor.

| Instrument | Kind | Unit | Attributes | Recorded |
|---|---|---|---|---|
| `extproc.assessment.requests` | Counter | `{assessment}` | `assessment.status`, `assessment.outcome`, `assessment.unavailable_reason` (only when `assessment.status` is `unavailable`) | One time for each assessed call |
| `extproc.assessment.model_request_duration` | Histogram | `s` | `assessment.status` | One time for each model request |
| `extproc.assessment.tool_definitions` | Gauge | `{definition}` | none | The number of definitions in the store |
| `extproc.assessment.listings` | Counter | `{listing}` | `assessment.listing_result` | One time for each observed `tools/list` response |

Attribute values:

| Attribute | Values |
|---|---|
| `assessment.status` | The six statuses of an assessment attempt (D-04): `complete`, `incomplete`, `timeout`, `unavailable`, `context_too_large`, `definition_missing`. The statuses `not_required`, `not_applicable`, and `disabled` are not attempts and have no span and no count. |
| `assessment.outcome` | `automatic_approval`, `human_review`, `denied`, `allowed` |
| `assessment.unavailable_reason` | `endpoint`, `credential`, `canceled`, `concurrency_limited` (present only when `assessment.status` is `unavailable`) |
| `assessment.listing_result` | `stored`, `too_large`, `not_parsed`, `ignored` |

`assessment.outcome` records the outcome that the system rules select, after the permit deadline
check that comes before the gate match or the upstream forward (FR-046), and before the gate or
the forward runs:

- `automatic_approval`: all conditions of FR-041 hold, no permanent denial and no denial of the identical call applies in fresh approval state or in the broker read for stale state, and (when grant context is enabled) the permit deadline has not passed before the forward.
- `human_review`: the permit is valid at the check before the gate match, and the call goes to the approval path, where the gate matches it again against its cache and calls `Gate.CreatePending` only for a miss (FR-042). This includes every `shadow`-mode call whose used result is `approval_required` and whose permit has not expired, every `guidance`-mode call with an `approval_required` result or with an `allow` result of an evaluation that called the function, and every downgraded `allow` result. It includes an `allow` with the status `complete` whose stale approval state could not be read from the broker before the forward (FR-042), or whose identical call a person denied one time (FR-064). If `Gate.CreatePending` then fails because the broker is unavailable, the broker-gate span records that failure and ExtProc denies the call; `extproc.assessment` keeps `human_review`.
- `denied`: outside `shadow` mode, the evaluation with the assessment returns `deny`, an undefined result, an error, a timeout, or an unsupported action; or, in `shadow` mode, the used result denies the call; or a local permanent denial blocks an automatic approval (FR-042); or an expired permit returns HTTP 503 before the evaluation with the assessment, before the gate match on the approval path, or before the forward (FR-046). The permit rows apply in each enabled mode, the `shadow` mode included. For the cause, use the log event `extproc.grant_context.permit_expired`.
- `allowed`: the call proceeds by an `allow` result that is not an automatic approval. In `shadow` mode, the used result is `allow`. In the other modes, the evaluation with the assessment did not call the function and returned `allow` ([policy-assessment.md](policy-assessment.md), section 4).

| Listing response | `assessment.listing_result` | Stored definitions |
|---|---|---|
| Usable | `stored` | A complete listing (no request cursor and no `nextCursor`) replaces the stored definitions of that server; a paginated listing adds or replaces only the tools on that page |
| Larger than `max_listing_bytes` | `too_large` | All definitions of the server are removed |
| Error status, content encoding, or a body that ExtProc cannot parse | `not_parsed` | All definitions of the server are removed |
| No target server name in the gateway metadata | `ignored` | No change |

The number of attribute combinations is constant. A target server name and a tool name are not
metric attributes.

## Telemetry reference

Section 10 of `coding-standards/OPENTELEMETRY.md` applies to the span `extproc.assessment` and
to the keys `assessment.status`, `assessment.outcome`, `assessment.unavailable_reason`, and
`assessment.listing_result`:

- Each of them has a description in `docs/reference/telemetry-descriptions.yaml` (`error.type` already has an entry there).
- Each value of the four keys and each `error.type` value of `extproc.assessment` is a typed string constant with a doc comment that says when ExtProc sets it.
- `docs/reference/telemetry.md` is regenerated with `just telemetry-doc`. `TestReferenceIsCurrent` fails while the page is out of date.

The namespace `assessment` in section 4.1 of that standard refers to this contract.

Useful signals for an operator:

- A high share of `timeout` or `unavailable` with `assessment.unavailable_reason=endpoint` shows a problem with the decision endpoint.
- The status `unavailable` with `assessment.unavailable_reason=credential` shows that ExtProc cannot read `credential_file`. It sends no request.
- A high share of `unavailable` with `assessment.unavailable_reason=concurrency_limited` shows saturation of the local limit of 64 parallel model requests.
- A high share of `definition_missing` after a start shows that agents do not list tools through this instance.

## Safety tests of the signals

These signals need a safety test (section 9 of `coding-standards/LOGGING.md` and section 7 of
`coding-standards/OPENTELEMETRY.md`):

| Rule | Signals | Test |
|---|---|---|
| The bearer credential of the model request is in no signal | Log records and spans | `TestAttempt_Telemetry` in `internal/extproc/assessment/` (spans) and `tests/e2e/extproc/assessment_signals_test.go` (log records, spans, and metrics) |
| No tool name, no principal, no argument, no definition text, no question text, and no response body is in a signal of the feature | The span `extproc.assessment`, the span of the model request, and each instrument | `TestAttempt_Telemetry` and `tests/e2e/extproc/assessment_signals_test.go` |
| Each instrument has only the attributes of this contract | `extproc.assessment.requests`, `extproc.assessment.model_request_duration`, `extproc.assessment.listings`, `extproc.assessment.tool_definitions` | `TestAttempt_Telemetry` and `TestListingTelemetry` |
| The decision record has only the answers and the names of this contract | `opa authorization decision` | `TestAssessment_LogValue` and `tests/e2e/extproc/assessment_signals_test.go` |
| The failure records contain no error text | `assessment.model_request.failed` and `extproc.approval.read_failed` | `TestAttempt_Telemetry` and `TestAssessment_LogsAFailureThatDoesNotStopTheCall` in `internal/extproc/server/` |
| The mask removes the arguments from each decision log entry of the policy engine | The decision log of the policy engine | `TestDecisionLogMask_RemovesTheArgumentsFromEachEvaluation` in `internal/extproc/authorization/` |

## Broker

The broker adds no event, no instrument, and no attribute. The record "approval created" does
not change.

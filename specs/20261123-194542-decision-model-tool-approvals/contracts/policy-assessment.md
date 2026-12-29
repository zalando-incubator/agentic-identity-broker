# Contract: Policy Function and Policy Result for an Assessment

**Feature**: [spec.md](../spec.md) | **Decisions**: [research.md](../research.md) D-01, D-04, D-05, D-16

**Approval status**: Approved by the stakeholder on 2026-12-12 (API-006, Principle X), including
re-confirmation of post-approval amendments (optional finite `score` and `confidence` with
`confidence` in 0 to 1) on 2026-12-12 (T020). On 2026-12-22, the stakeholder asked for the
amendment that replaces the input key `assessment` with the policy function `aib.assessment()`,
after a review of the pull request (D-01), and re-confirmed this text on 2026-12-23 (T132).
On 2026-12-29, the stakeholder asked for the corrections of the architecture review: the rules for
batches and for a denial that is not permanent, and the correct cause of `unavailable` (T142 to T146).

This contract extends `specs/020-extproc-opa-authorization/contracts/opa-input-schema.md` and
`specs/026-extproc-approval-sync/contracts/opa-input-approval.md`. All existing input keys and
result fields keep their meaning. The policy input gets no new key.

## 1. The function `aib.assessment()`

A policy asks for the assessment of the call with the function `aib.assessment()`. The function
has no argument. It returns one object (section 2). A policy reads the function through one rule:

```rego
assessment := aib.assessment()

assessed if assessment.status == "complete"
```

The rules of the function are:

| Rule | Detail |
|---|---|
| A call is assessed only if its evaluation calls the function. | An evaluation that returns a result without the rule `assessment` causes no model request and no delay (FR-002). |
| The function always returns an object with `status`. | If no model request occurred, the status gives the cause. A rule that reads the assessment is never undefined because the assessment is absent. |
| The policy needs no rule that starts an assessment. | The result that the policy returns without the answers does not select the calls. A policy that denies a call on an answer needs one rule. |
| The function returns the same object for each call in one evaluation. | The system sends a maximum of one model request for a tool call. |
| The system selects the content of the model request. | The function has no argument. A policy cannot give it a call, a definition, or a question (FR-013, FR-020). |

In the `guidance` and `auto_approve` modes, the system stops the evaluation at the first call of
the function, gets the assessment, and evaluates the policy again (D-01). The system does not use
the stopped evaluation. A policy author thus writes each rule for one state: the assessment is
present. A policy must give the same result for the same input and the same assessment.

The function returns at once, without a stop, in these cases:

| Case | `status` |
|---|---|
| The mode is `disabled`. | `disabled` |
| The mode is `shadow`, in the evaluation whose result the system uses (FR-009). | `disabled` |
| The request is not a standalone MCP tool call. | `not_applicable` |

The input never contains approval records, and the assessment contains none (FR-034).

## 2. The assessment object

```json
{
  "status": "complete",
  "model": "jev-1.14.0",
  "answers": {
    "leaves_organization": {"type": "predicate", "status": "answered", "probability": 0.99},
    "persistent_effect": {
      "type": "score",
      "status": "answered",
      "score": 1.2,
      "confidence": 0.6,
      "probabilities": [0.03, 0.74, 0.23]
    }
  }
}
```

| Field | Values | Rules |
|---|---|---|
| `status` | `complete`, `incomplete`, `timeout`, `unavailable`, `context_too_large`, `definition_missing`, `not_required`, `not_applicable`, `disabled` | Always present. |
| `model` | string | The model that the response names. Absent if no response arrived. A policy can require one model name. |
| `answers` | map with the question name as the key | Always present. After an assessment attempt and for the status `not_required`, it has one entry for each question of the question set. If no response arrived, each entry has the status `missing`. For the statuses `not_applicable` and `disabled`, the map is empty. |
| `answers.*.status` | `answered`, `refused`, `missing`, `invalid` | Always present in an entry. |
| `answers.*.type` | `predicate`, `score` | Always present in an entry. The value is the type of the question in the question set, not the type that the response names. |
| `answers.*.probability` | number from 0 to 1 | Only for an answered `predicate`. |
| `answers.*.probabilities` | list of numbers | Only for an answered `score`. ExtProc puts each probability at the position of its level `value`. Index 0 is the level with the least risk. |
| `answers.*.score`, `answers.*.confidence` | optional finite number | Only for an answered `score`, and only when present (non-null) in the response. `confidence`, when present, is from 0 to 1. Do not use them alone for automatic approval (R-17). |

A higher value always shows more risk (FR-027).

Keys for each status (FR-031, FR-033):

| Status | Cause | Model request | `model` | `answers` |
|---|---|---|---|---|
| `disabled` | The mode is `disabled`, or the evaluation is the one that the system uses in the `shadow` mode. | No | absent | empty |
| `not_applicable` | The request is not a standalone MCP tool call. | No | absent | empty |
| `not_required` | An approval, a permanent denial, or a pending approval of the same call applies (FR-002, FR-008). | No | absent | each entry `missing` |
| `definition_missing`, `context_too_large` | The system knows no definition of the tool, or the definition or the context is larger than its limit. | No | absent | each entry `missing` |
| `timeout` | The model request got no usable response before its deadline. | Yes | absent | each entry `missing` |
| `unavailable` | The exchange with the endpoint failed, or the agent canceled the call. | Yes | absent | each entry `missing` |
| `unavailable` | The credential file is not readable, or the instance has 64 model requests in progress. | No | absent | each entry `missing` |
| `incomplete` | The response is not valid, or an answer is refused, missing, or invalid. | Yes | present if the response has a valid `model` value | the validated state of each entry |
| `complete` | Each question has a valid answer. | Yes | present | each entry `answered` |

Each entry has `type` and `status` for each assessment status. An entry that is not `answered`
has no other key.

`status` is present for each status. A policy must read
`status` first. In Rego, a comparison with an absent key is undefined, and a comparison with `0`
or `[]` is not.

A policy needs one rule for all statuses apart from `complete`: it decides without the answers.
For the status `not_required`, a decision of a person or a pending approval exists. The policy
must return `approval_required` to let the approval gate apply that decision. The example policy
does this for each status apart from `complete`.

## 3. Result fields

An evaluation with the assessment can return each existing action. The result gets no new field.
An `allow` result of an evaluation that called the function lets the call proceed only if the
conditions of FR-041 are true. The system does not know which rule read the answers, thus these
conditions apply to each `allow` result of such an evaluation.

The system ignores each field that it does not know. Thus, a policy can add a field of its own
to the result, for example the name of the rule that applied. The decision log of the policy
engine then has that field.

`approval_context.description` and `approval_context.risk_level` keep their fields and their
rules. They are the only values of the result that the approver sees (D-16). A policy can derive
the two values from the answers. On an `allow` result, the system uses `approval_context` only if
the call waits for a person (D-05).

A policy author must use constant texts for `description`. A description must not contain an
argument value or an answer value (FR-039, SR-008). The system does not examine the text.

## 4. Rules that the system applies to the result

The system applies these rules in Go code. A policy cannot change them (FR-043). The rules are
for the result of the evaluation with the assessment in the modes `guidance` and `auto_approve`.
In the `shadow` mode, the system also makes that evaluation, records its result, and uses the
result of the evaluation with the status `disabled` for each call (FR-009).

| Result of the evaluation with the assessment | System behavior |
|---|---|
| `deny` | The system denies the call. |
| `approval_required` | The system creates a pending approval with the description and the risk level of this result, or it applies the existing decision of a person (status `not_required`). |
| `allow`, and all conditions of FR-041 are true | The call proceeds. |
| `allow`, and a permanent denial in the local cache applies to the call (FR-042) | The system denies the call (D-15). |
| `allow`, and one other condition of FR-041 is false, for example because a person denied the identical call one time (FR-064) | The system uses `approval_required`. The description and the risk level come from the `approval_context` of the `allow` result. Without an `approval_context`, the pending approval gets the existing fallback description of the approval gate. |
| A result of an evaluation that did not call the function | The result applies as before this feature. An `allow` result lets the call proceed, and the conditions of FR-041 do not apply. |
| `allow` for a tool call in a JSON-RPC batch, and the evaluation called the function | The system denies the batch. The reason tells the agent to send the call as a standalone request (FR-065). |
| `ciba_required` or an unknown action | The system denies the call, as before this feature. |
| An evaluation error, an evaluation timeout, or an undefined result | The system denies the call, as before this feature (D-05). |
| The grant context of `adrs/048-authzen-delegation-pip.md` is enabled, and the permit deadline passed before the evaluation with the assessment | The system returns HTTP 503 and does not make that evaluation. It creates no pending approval (`048-authzen-delegation-pip` §3, FR-046). |
| `allow`, all conditions of FR-041 are true, and the permit deadline passed before the forward | The system returns HTTP 503 and does not forward the call (FR-046). |
| The call goes to the approval path, and the permit deadline passed before the gate matches it again | The system returns HTTP 503. It reserves, consumes, and creates no approval, and it does not forward the call (`048-authzen-delegation-pip` §10, FR-046). |

The permit deadline rows apply in each mode apart from `disabled`, the `shadow` mode included, because each policy evaluation with delegation input needs a valid permit (`048-authzen-delegation-pip` §3).

The authorizer reports the outcome of an evaluation apart from the action: a result, an
undefined result, an error, a timeout, or "assessment requested". The last outcome is the stop at
the first call of the function. It is not a decision, and no result exists for it. Each other
outcome without a result denies the call, in each evaluation (D-05).

The permanent-denial lookup before a forward applies only to a result that lets the call proceed.
Each call that goes to the approval path after an assessment is matched again against the
approval state that ExtProc holds, after the permit check of FR-046: a held permanent denial
denies the call, also in stale state; a matching approval applies only in fresh state; and only
a miss, or stale state without a held permanent denial, creates a pending approval (FR-042). If
the gate found a decision in the held state before and did not read the broker, it reads the
broker one time before it creates the pending approval, and a failed read denies the call.

The system sends the description and the risk level to the broker in the existing fields of the
create request, with the existing rules. It adds no other value of the assessment to that request
(FR-038). After the system selects a pending approval, no field of the result changes or stops
the create request.

## 5. Policy tooling

The stock policy tooling does not know the function. The product publishes its declaration as a
capabilities file for the OPA release of the repository (D-05).

| Tool | Use |
|---|---|
| `opa check`, `opa test`, `opa eval` | The option `--capabilities` with the published file |
| Regal | The key `capabilities.from.file` of the Regal configuration |
| A unit test of a policy | The test replaces the rule that reads the function, for example `with data.aib.extproc.authz.assessment as {"status": "timeout", "answers": {}}`. A test cannot replace the function itself (D-01, "Evidence"). |
| The decision log of the policy engine | The entry of an evaluation has the function result in `nd_builtin_cache` (D-18). |

## 6. Example

The policy of [spec.md](../spec.md), Journey 1, step 3, is the reference example. The published
file `examples/config/assessment-policy.rego` contains it. These tests of
`internal/extproc/assessment/` prove this contract:

- `TestPolicyFunction` shows the stop and the evaluation with the assessment.
- `TestExamplePolicy_Journeys` evaluates the published policy against the inputs and the assessments of journeys 1 to 3.
- `TestExamplePolicy_UnitTestsPassWithTheCapabilitiesFile` runs the published unit tests with the published capabilities file.

# Contract: Policy Input and Policy Result for an Assessment

**Feature**: [spec.md](../spec.md) | **Decisions**: [research.md](../research.md) D-01, D-04, D-05, D-16

**Approval status**: Approved by the stakeholder on 2026-12-12 (API-006, Principle X), including
re-confirmation of post-approval amendments (optional finite `score` and `confidence` with
`confidence` in 0 to 1) on 2026-12-12 (T020).

This contract extends `specs/020-extproc-opa-authorization/contracts/opa-input-schema.md` and
`specs/026-extproc-approval-sync/contracts/opa-input-approval.md`. All existing input keys and
result fields keep their meaning.

## 1. Two evaluations

| Evaluation | Time | Input |
|---|---|---|
| First | For each request, as before this feature | The existing input. The key `assessment` is absent. |
| Second | Only after an assessment attempt (FR-001, FR-003) | The same input with the added key `assessment`. |

A policy author can use `not input.assessment` to find the first evaluation.

The second evaluation occurs for each status, including `definition_missing` and `context_too_large`. Thus,
a policy can deny a call or keep it for a person if no assessment is possible.

The input never contains approval records (FR-034).

## 2. Input key `assessment`

```json
{
  "assessment": {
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
}
```

| Field | Values | Rules |
|---|---|---|
| `status` | `complete`, `incomplete`, `timeout`, `unavailable`, `context_too_large`, `definition_missing` | Always present. |
| `model` | string | The model that the response names. Absent if no response arrived. A policy can require one model name. |
| `answers` | map with the question name as the key | Always present, with one entry for each question of the question set. If no response arrived, each entry has the status `missing`. |
| `answers.*.status` | `answered`, `refused`, `missing`, `invalid` | Always present in an entry. |
| `answers.*.type` | `predicate`, `score` | Always present in an entry. The value is the type of the question in the question set, not the type that the response names. |
| `answers.*.probability` | number from 0 to 1 | Only for an answered `predicate`. |
| `answers.*.probabilities` | list of numbers | Only for an answered `score`. ExtProc puts each probability at the position of its level `value`. Index 0 is the level with the least risk. |
| `answers.*.score`, `answers.*.confidence` | optional finite number | Only for an answered `score`, and only when present (non-null) in the response. `confidence`, when present, is from 0 to 1. Do not use them alone for automatic approval (R-17). |

A higher value always shows more risk (FR-027).

Keys for each status (FR-031, FR-033):

| Status | `model` | `answers` |
|---|---|---|
| `definition_missing`, `context_too_large` | absent | each entry `missing` |
| `timeout`, `unavailable` | absent | each entry `missing` |
| `incomplete` | present if the response has a valid `model` value | the validated state of each entry |
| `complete` | present | each entry `answered` |

Each entry has `type` and `status` for each assessment status. An entry that is not `answered`
has no other key.

`status` is present for each status. A policy must read
`status` first. In Rego, a comparison with an absent key is undefined, and a comparison with `0`
or `[]` is not.

## 3. Result fields

The second evaluation can return each existing action. The result gets no new field. An `allow`
result of the second evaluation lets the call proceed, if the conditions of FR-041 are true.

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
for the modes `guidance` and `auto_approve`. In the `shadow` mode, the system evaluates the
policy a second time and then uses the result of the first evaluation for each call (FR-009).

| Result of the second evaluation | System behavior |
|---|---|
| `deny` | The system denies the call. |
| `approval_required` | The system creates a pending approval with the description and the risk level of this result. |
| `allow`, and all conditions of FR-041 are true | The call proceeds. |
| `allow`, and a permanent denial in the local cache applies to the call (FR-042) | The system denies the call (D-15). |
| `allow`, and one condition of FR-041 is false | The system uses `approval_required`. The description and the risk level come from the `approval_context` of the `allow` result, or from the first evaluation if it has none. |
| `ciba_required` or an unknown action | The system denies the call, as before this feature. |
| An evaluation error or an evaluation timeout | The system uses the result of the first evaluation, with its description and its risk level. The call waits for a person (D-05). |
| The grant context of `adrs/048-authzen-delegation-pip.md` is enabled, and the permit deadline passed before the second evaluation | The system returns HTTP 503 and does not evaluate the policy a second time. It creates no pending approval (`048-authzen-delegation-pip` §3, FR-046). |
| `allow`, all conditions of FR-041 are true, and the permit deadline passed before the forward | The system returns HTTP 503 and does not forward the call (FR-046). |
| The call goes to the approval path, and the permit deadline passed before the gate matches it again | The system returns HTTP 503. It reserves, consumes, and creates no approval, and it does not forward the call (`048-authzen-delegation-pip` §10, FR-046). |
| An undefined result | The system denies the call, as before this feature. |

The permit deadline rows apply in each mode apart from `disabled`, the `shadow` mode included, because each policy evaluation with delegation input needs a valid permit (`048-authzen-delegation-pip` §3). The fallback after an evaluation error does not apply to an expired permit.

The authorizer reports the outcome of an evaluation apart from the action: a result, an
undefined result, an error, or a timeout. Before this feature, an error and a timeout have the
form of a `deny` action only. The first evaluation keeps that behavior: each of them denies the
call. The second evaluation reads the outcome, so that an error is not a policy denial and a
policy denial is not an error (D-05).

The permanent-denial lookup before a forward applies only to a result that lets the call proceed.
Each call that goes to the approval path after an assessment is matched again against the
approval state that ExtProc holds, after the permit check of FR-046: a held permanent denial
denies the call, also in stale state; a matching approval applies only in fresh state; and only
a miss, or stale state without a held permanent denial, creates a pending approval (FR-042).

The system sends the description and the risk level to the broker in the existing fields of the
create request, with the existing rules. It adds no other value of the assessment to that request
(FR-038). After the system selects a pending approval, no field of the result changes or stops
the create request.

In the first evaluation, an `allow` result lets the call proceed without an assessment, as
before this feature.

## 5. Example

The policy of [spec.md](../spec.md), Journey 1, step 3, is the reference example. On 2026-11-26,
the OPA library of the repository (`v1.21.4`) evaluated it against the first evaluation and
against the inputs of journeys 1 to 3. The results agree with the journeys.

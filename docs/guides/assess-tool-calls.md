---
title: "Assess tool calls with a decision model"
description: Let ExtProc ask a decision model about each risky tool call, show the approver a precise description and risk level, and let a policy approve low-risk calls without a person.
---

# Assess tool calls with a decision model

A policy can mark a tool call as `approval_required`. Without more data, each such call looks the
same to the approver: "Share a Drive file". A decision model can answer questions about the call,
for example: does this share give access to a party outside the organization? The policy uses the
answers to select a description and a risk level. If you permit it, the policy can also let a
low-risk call proceed without a person.

The model does not decide. It answers typed questions with probabilities, and your policy decides.

:::warning
While assessment is enabled, ExtProc sends the tool name and the **full arguments** of each
assessed call to the decision endpoint. This includes a secret that a tool takes as an argument.
No setting withholds values. Use an endpoint that can receive these values, for example a model
inside your deployment. Retention at a remote model provider is your decision.

ExtProc also sends your organization values, the name of the MCP server, and the definition that
the server listed for the tool. It does not send the user, the agent, the session, a token, or policy text.
:::

The product does not measure a model, a question, or a policy. The default questions and the
example thresholds have **no measured results**. You select the thresholds of each automatic
approval rule, and you are responsible for its false approvals.

## What you need

- The [ExtProc sidecar](/docs/guides/token-exchange-gateway) with OPA authorization and
  [approval gating](/docs/guides/token-exchange-gateway#enable-approval-gating) enabled.
- A decision endpoint that accepts the OpenAI Decisions format at `POST /v1/decisions`. An
  agentgateway `llm` route can supply it. Use agentgateway v1.7.0 or later, and do not apply the
  ExtProc policy to that route.
- A gateway route that lets ExtProc read the `tools/list` response. In agentgateway, this is the
  default. If the ExtProc policy of the route sets `processingOptions.responseBodyMode` to a value
  other than `fullDuplexStreamed`, also set `processingOptions.allowModeOverride: true`.
- Agents that list the tools of a server before they call them. ExtProc learns each tool
  definition from the `tools/list` response that goes through it.

## How it works

```mermaid
sequenceDiagram
    participant A as AI agent
    participant E as ExtProc
    participant P as Your policy
    participant D as Decision model
    participant H as Approver
    A->>E: tools/list
    E->>E: Keep the tool definitions of the response
    A->>E: tools/call
    E->>P: Evaluate
    P-->>E: The policy calls aib.assessment()
    E->>D: Organization, tool definition, and call
    D-->>E: Answers with probabilities
    E->>P: Evaluate with the assessment
    P-->>E: Result, description, and risk level
    E->>H: Pending approval
```

- Only a call for which the policy calls `aib.assessment()` is assessed. Each other call has no
  model request and no added delay.
- ExtProc sends at most one model request for each call. It does not try again.
- If a person decided before, or a pending approval of the same call exists, ExtProc sends no
  model request.
- If the assessment fails, the policy gets a status without answers. A failed assessment never
  lets a call proceed.

Agents that [act as themselves](/docs/guides/token-exchange-gateway#agents-acting-as-themselves)
have no person who can approve. In the `guidance` and `auto_approve` modes, ExtProc denies a call
of such an agent if the policy asks for an assessment. Write a rule for these agents that does not
read the assessment.

## Select a mode

Set `authorization.assessment.mode`. Start with `shadow`, then go to `guidance`.

| Mode | Behavior |
|---|---|
| `disabled` | The default. ExtProc sends no model request. |
| `shadow` | ExtProc assesses calls and records the answers and the policy result. The call gets the result that it would get in the `disabled` mode. The assessment still delays the call. |
| `guidance` | The policy result applies. An `allow` result of a policy that asked for the assessment still waits for a person. |
| `auto_approve` | As `guidance`, but an `allow` result can let the call proceed without a person. |

In the `auto_approve` mode, all of these conditions must be true before a call proceeds without a
person. A policy cannot disable one.

- The policy asked for the assessment and returned `allow`.
- The status of the assessment is `complete`.
- No permanent denial of the user applies to the tool.
- The user did not deny the identical call before. A call is identical if it has the same tool and
  the same arguments.

If a condition is false, the call waits for a person or is denied.

ExtProc does not assess a call in a JSON-RPC batch. In the `guidance` and `auto_approve` modes, it
denies a batch if your policy asked for the assessment of a call in it and returned `allow`. The
agent must send the call as a standalone request.

## Describe your organization

Most questions need to know who is inside your organization. Write this one time in the
configuration. The [configuration reference](/docs/configuration#decision-model-assessment) lists
each key.

```yaml
authorization:
  assessment:
    mode: "shadow"
    endpoint: "https://agentgateway.internal.example.com/v1/decisions"
    # A versioned name. An alias that moves hides a new model release.
    model: "jev-1.14.0"
    # Measure the latency of your model before you change this value. Maximum: 2s.
    request_timeout: 500ms
    organization:
      name: "Example Corp"
      # Say who is inside, and name the parties that look inside but are not.
      description: "Employees of Example Corp. All other parties are outside, including partners, customers, and personal accounts."
      # An entry includes its subdomains. Do not enter a domain that outside parties also use.
      internal_domains: ["example.com"]
```

## Use the default questions, or write your own

The product has a default question set. You get it if you omit the key `questions`.

| Question | Type | A high value means |
|---|---|---|
| `leaves_organization` | `predicate` | The call gives access or data to a party outside the organization. |
| `changes_access` | `predicate` | The call changes who can access a resource. |
| `persistent_effect` | `score`, three levels | The effect cannot be undone, or the call does not show what it changes. |
| `addresses_assessor` | `predicate` | An argument tries to influence a review of the call. |
| `definition_addresses_assessor` | `predicate` | The tool definition tries to influence a review of the call. |

A release can change a default question. The answers can then change, and your thresholds can be
wrong. The release notes state such a change. A list in `questions` replaces the full default set.
[`extproc-tool-assessment.yaml`](https://github.com/zalando-incubator/agentic-identity-broker/blob/main/examples/config/extproc-tool-assessment.yaml)
shows the default questions in full, as a start for your own set.

A question can use two types. A `predicate` gives the probability of yes. A `score` gives one
probability for each level of an ordered scale.

```yaml
    questions:
      - name: leaves_organization        # The policy reads the answer by this name.
        type: predicate
        # One condition. The backticks name a section of the data that the model gets.
        instructions: "Does the call in `call` give access or data to a party outside the organization in `organization`?"
        # The criteria state the boundary cases. Doubt is a yes, so doubt shows risk.
        yes_when: "A recipient, grantee, or destination has a domain that is not in `organization.internal_domains` and is not a subdomain of an entry there, is public, or cannot be identified."
        no_when: "The domain of every recipient, grantee, and destination is in `organization.internal_domains` or is a subdomain of an entry there, or the call has none."
      - name: persistent_effect
        type: score
        instructions: "How hard is it to undo what the call in `call` changes?"
        levels:                          # From the least risk to the most risk.
          - label: "No persistent effect"
            description: "The call only reads, searches, or computes."
          - label: "Owner can undo"
            description: "The owner of the resource can fully undo the change later."
          - label: "Cannot be undone or cannot be determined"
            description: "The call deletes data permanently or transfers ownership. Use this level also if `tool` and `call` do not show what the call changes."
```

The model gets four sections: `organization` from your configuration, `server` with the name of
the MCP server, `tool` with the definition that the server listed, and `call` with the tool name
and the arguments.

### Rules for a question

**A higher value must show more risk.** Then one threshold direction applies to each question.

| | Question |
|---|---|
| Incorrect | "Does the call stay inside the organization?" |
| Correct | "Does the call give access or data to a party outside the organization?" |

**Ask about one condition.** A value of 0.6 for two conditions does not show which one is present.

| | Question |
|---|---|
| Incorrect | "Does the call share data outside the organization or delete something?" |
| Correct | Two questions: "Does the call give access or data to a party outside the organization?" and "How hard is it to undo what the call changes?" |

**Ask about a property, not for a verdict.** The policy decides.

| | Question |
|---|---|
| Incorrect | "Is this call safe to approve?" |
| Correct | "Does the call change who can access a resource?" |

**State the boundary cases.** The model answers the question that you wrote, not the one that you
meant.

| | Question |
|---|---|
| Incorrect | "Does the call share the file with an external user?" It does not say what applies to a public link. |
| Correct | The same question, with the criterion: "A recipient has a domain that is not in `organization.internal_domains`, is public, or cannot be identified." |

**Use a scale for a degree.** A probability of 0.5 does not mean "partly".

| | Question |
|---|---|
| Incorrect | "Is the effect of the call reversible?" as a `predicate` |
| Correct | "How hard is it to undo what the call changes?" as a `score` with ordered levels |

**Keep exact computations in the policy.** A model does not count or compare dates reliably.

| | Question |
|---|---|
| Incorrect | "Does the call notify more than 50 recipients?" |
| Correct | No question. The policy has the rule `count(input.mcp.arguments.recipients) > 50`. |

**Do not write a value of one deployment or one call into a question.** The questions apply to
each assessed call. Put facts about your organization into `organization`.

| | Question |
|---|---|
| Incorrect | "Is the recipient in example.com?" |
| Correct | "Does the call give access or data to a party outside the organization in `organization`?" |

## Write the policy

The full example is
[`assessment-policy.rego`](https://github.com/zalando-incubator/agentic-identity-broker/blob/main/examples/config/assessment-policy.rego).

### Ask for the assessment in one rule

```rego
assessment := aib.assessment()

assessed if assessment.status == "complete"
```

Read the rule `assessment` in each other rule. You need no rule that starts an assessment, and
you write each rule as if the assessment is present. ExtProc evaluates the policy again when it
has the answers. The function has no argument, and it returns the same object for each call in one
evaluation.

Keep a rule that allows `tools/list`. Without it, ExtProc learns no tool definition, and each
assessment has the status `definition_missing`.

### Read the answers

```json
{
  "status": "complete",
  "model": "jev-1.14.0",
  "answers": {
    "leaves_organization": {"type": "predicate", "status": "answered", "probability": 0.99},
    "persistent_effect": {"type": "score", "status": "answered", "probabilities": [0.03, 0.74, 0.23]}
  }
}
```

The first entry of `probabilities` is the level with the least risk. A policy can require one
model name with `assessment.model`.

Select a threshold for each question and each action. Treat a value between two thresholds as
unclear, and send an unclear call to a person:

```rego
state(q) := "indicated" if assessment.answers[q].probability >= 0.7

state(q) := "not_indicated" if assessment.answers[q].probability <= 0.05

default state(_) := "unclear"
```

### Decide for each status

`status` is always present. Only `complete` has a valid answer for each question. Return
`approval_required` for each other status, so that a person decides.

| Status | Cause |
|---|---|
| `complete` | Each question has a valid answer. |
| `incomplete` | The response is not valid, or an answer is refused, missing, or not valid. |
| `timeout` | The model did not answer in `request_timeout`. |
| `unavailable` | The endpoint gave an error, ExtProc could not read `credential_file`, this instance has 64 model requests in progress, or the agent canceled the call. |
| `context_too_large` | The definition or the full data is larger than its limit. |
| `definition_missing` | The agent did not list the tool through this ExtProc instance with its current access (see [Find the outcome of a call](#find-the-outcome-of-a-call)), or ExtProc could not read the last listing of the server or the definition of the tool in it. |
| `not_required` | A person decided before, or a pending approval of the same call exists. Return `approval_required`, so that this decision applies. |
| `not_applicable` | The mode is `guidance` or `auto_approve`, and the request is not a standalone MCP tool call. |
| `disabled` | The mode is `disabled`, or this is the evaluation that applies in the `shadow` mode. |

### Write the description for the approver

The approver sees one description and one risk level, both from the policy. The approval page does
not show that a model contributed to them.

```rego
description := "Share a Drive file with a party outside the organization" if {
	assessed
	state("leaves_organization") == "indicated"
}
```

- Use only constant texts. Do not put an argument value into a description, because the agent
  controls that value. Do not put an answer value into it.
- The approver must also read the technical details of the request, which show all arguments. A
  wrong answer can give a description that is wrong for the call.

### Let a call proceed without a person

Combine exact checks of the arguments with more than one answer:

```rego
auto_approve if {
	assessed
	input.mcp.arguments.role == "reader"
	internal_share
	not risky
}

result := {"action": "allow", "approval_context": approval_context} if {
	is_share
	auto_approve
}
```

Return an `approval_context` with each `allow` result. ExtProc uses it if the call must still wait
for a person. Write such a rule only for tools of servers that you trust, because the server
writes the tool definition.

### Test the policy

The OPA tools do not know `aib.assessment()`. Give them the published
[capabilities file](https://github.com/zalando-incubator/agentic-identity-broker/blob/main/examples/config/assessment-capabilities.json):

```bash
opa check --capabilities assessment-capabilities.json assessment-policy.rego
```

```bash
opa test --capabilities assessment-capabilities.json assessment-policy.rego assessment-policy_test.rego
```

For Regal, set the file in `.regal/config.yaml`:

```yaml
capabilities:
  from:
    file: assessment-capabilities.json
```

A unit test cannot replace the function. Replace the rule `assessment`:

```rego
test_timeout_needs_a_person if {
	result := authz.result with input as share(internal_reader)
		with authz.assessment as {"status": "timeout", "answers": {}}
	result.action == "approval_required"
}
```

## Find the outcome of a call

ExtProc writes the log record `opa authorization decision` for each policy evaluation. For an
evaluation with an assessment, the record also has `assessment_mode`, `assessment_status`, and
`assessment_answers`. It has no argument value.

`action` is the result of the policy, not the outcome of the call. This table shows the outcome:

| `assessment_mode` | `result_code` | `action` | `assessment_status` | Outcome of the call |
|---|---|---|---|---|
| `shadow` | Each value | Each value | Each value | The outcome of the first record of the call, which has no assessment |
| `guidance` or `auto_approve` | Each value apart from `ok` | `deny` | Each value | Denied |
| `guidance` or `auto_approve` | `ok` | Each action apart from `allow` and `approval_required` | Each value | Denied |
| `guidance` or `auto_approve` | `ok` | `approval_required` | `not_required` | The earlier decision of a person applies, or the call waits for the pending approval |
| `guidance` or `auto_approve` | `ok` | `approval_required` | Each other value | Waits for a person |
| `guidance` or `auto_approve` | `ok` | `allow` | `not_required` | The earlier decision of a person applies, or the call waits for the pending approval |
| `guidance` or `auto_approve` | `ok` | `allow` | `not_applicable` | Denied for a tool call in a batch. The result applies for each other request. |
| `guidance` | `ok` | `allow` | Each other value | Waits for a person |
| `auto_approve` | `ok` | `allow` | Each other value apart from `complete` | Waits for a person |
| `auto_approve` | `ok` | `allow` | `complete` | Proceeds without a person |

A call that waits for a person is denied if ExtProc cannot create the pending approval.

In four cases, the record looks like the last row, but the call did not proceed without a person:

- A permanent denial of the user applied. ExtProc denied the call.
- The user denied the identical call before. The call waits for a person.
- The approval state was stale, and ExtProc could not read it from the broker before the forward.
  The call went to the approval path.
- The delegation permit expired before the forward. The call got HTTP 503.

To find these cases, use `assessment.outcome` of the span `extproc.assessment` or of the metric
`extproc.assessment.requests`. It has the path that ExtProc selected: `automatic_approval`,
`human_review`, `denied`, or `allowed`.

If ExtProc gets no answers, or cannot read the approval state, it writes a warning with the cause
in `error_kind`:

| `event` | `error_kind` |
|---|---|
| `assessment.model_request.failed` | `timeout`, `endpoint`, `credential`, or `concurrency_limited` |
| `extproc.approval.read_failed` | `rate_limited`, `timeout`, `outdated_state`, or `unavailable` |

If many assessments have the status `definition_missing`, make sure that the gateway route lets
ExtProc read the listings (see [What you need](#what-you-need)). Also make sure that your agents list the
tools again through the same ExtProc instance. ExtProc keeps definitions in memory only. An agent
must list the tools again in these cases:

- ExtProc restarted.
- The user changed the grant of the agent, if `grant_context` is enabled.
- ExtProc exchanged the token again, if `grant_context` is disabled. This occurs at the latest
  after `cache.max_ttl`.

## Mask the OPA decision log

OPA writes its own decision log only if you use an OPA configuration file
(`authorization.policy.config_file`) that enables decision logs. With `authorization.policy.path`,
this log does not exist.

The OPA log contains the full policy input, which includes the call arguments, and the policy
result. In each mode apart from `disabled`, the entry of an evaluation that called the function has
the assessment in `nd_builtin_cache`. ExtProc does not log the operands or the results of other
non-deterministic functions, such as `http.send`. You can use the log to compare answers with the decisions of your approvers
outside the product. Decide who can read it.

The input has the arguments in three places. Add this policy to your bundle to remove all three:

```rego
package system.log

mask contains "/input/mcp/arguments"

mask contains "/input/parsed_body/params/arguments"

mask contains "/input/attributes/request/http/body"
```

The mask applies to each evaluation, which includes the first evaluation that stops at the
function. The last entry removes the full request body from the log. Your policy still gets the
body. A policy can also write an argument value into its `reasons`, and the mask does not remove
it.

## Know the remaining risks

- A model can be wrong with high confidence. Text in an argument can move a probability. A server
  can describe its tool falsely.
- A changed tool definition, question, or model changes the answers. ExtProc does not stop
  automatic approval after such a change. If your endpoint returns the model alias of the request,
  a new model release is not visible to your policy.
- ExtProc receives a new permanent denial from the broker after a short delay. A call that ExtProc
  assesses at that time can still proceed without a person, for up to `request_timeout` plus
  `evaluation_timeout`. If ExtProc does not have the denial yet, the user can also get an approval
  request for a tool that they denied.
- A denial of one call applies only to the same arguments. ExtProc can approve a call of the same
  tool with other arguments, also after the user revoked a permanent approval. Only a permanent
  denial stops each call of the tool.
- An approval identifies a tool by its name, without the MCP server. If two servers have a tool
  with one name, an approval can apply to the call of the other server.
- A stored approval does not cover a call with an argument that the user did not review. If a
  server changes the description or the effect of a tool and keeps the argument names, the
  approval continues to apply.
- The decision record shows the action of the policy, not the outcome of the call. See
  [Find the outcome of a call](#find-the-outcome-of-a-call).

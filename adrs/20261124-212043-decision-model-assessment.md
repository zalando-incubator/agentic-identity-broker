# Decision Model Assessment in ExtProc

**Status**: Accepted
**Date**: 2026-11-24
**Feature**: `specs/20261123-194542-decision-model-tool-approvals`
**Supersedes in part**: `028-opa-extproc-authorization` and `036-extproc-approval-cache-and-gate`, only the decisions that the section "Superseded decisions" names.
**Follows**: `048-authzen-delegation-pip` §3 to §5. This ADR does not supersede that ADR.

## Context

A policy that returns `approval_required` sends each matching tool call to a person. The description and the risk level of the approval request are the same for each call of a tool. Issue #206 asks for fewer approval requests and for better information in the remaining requests.

A decision model can answer narrow, typed questions about one call with probabilities. The answers are evidence. They are not a decision.

The alternatives, the other design decisions, and the verification record are in `specs/20261123-194542-decision-model-tool-approvals/research.md` (D-01 to D-19). This ADR does not copy them.

## Decision

1. **ExtProc assesses a call and evaluates the policy a second time.** The assessment runs only for a standalone MCP tool call with the first result `approval_required` and without an existing human decision. ExtProc then evaluates the same policy again with the added input key `assessment`. The policy result is the only source of the action, the description, and the risk level. The key `authorization.assessment.mode` selects `disabled` (default), `shadow`, `guidance`, or `auto_approve`.
2. **ExtProc learns tool definitions from servers.** ExtProc reads the response body of each `tools/list` exchange and returns each chunk without a change. It keeps the latest definition for each definition scope, target server, and tool name, in memory only. The definition scope is a canonical local key of the authorization of the listing: the principal, the agent UUID, and the resource URI, with the grant ID, the grant update time, the granted capability IDs, and the effective scopes of the permit if the grant context is enabled, or else with the local identifier of the verified token exchange result. A call uses only a definition with the scope of its own token exchange. Without a matching scope, the status is `definition_missing`. The scope never goes to the decision model. A definition is a claim of the server. It goes only to the decision model, in its own section of the context. ExtProc accepts no definition from the agent, the policy, or the configuration.
3. **ExtProc sends one outbound decision request.** The request has the Decisions shape of agentgateway `v1.7.0` or later. It contains the organization values of the operator, the target server name, the tool definition, the tool name and the arguments of the call, and the fixed questions. It contains no identity, session identifier, or credential from the metadata of the call. The argument values go in full, thus a value can contain a secret if the tool takes one as an argument. ExtProc makes one attempt with a deadline and stores neither the context nor the response.
4. **The policy contract gets one input key and no result field.** An `allow` result can carry the existing `approval_context`. Go code applies the conditions for automatic approval after the policy returns: the mode is `auto_approve`, the result is `allow`, the assessment status is `complete`, no permanent denial applies in fresh approval state, and no policy or data change occurred between the two evaluations. "The same policy" means the same activated policy and data, not only the same entry point or the same manifest revision: with the OPA SDK, a bundle can be activated between the two evaluations, and a bundle server can serve new content under an unchanged revision. ExtProc gives the SDK its own in-memory store and counts each commit of that store in an `OnCommit` trigger. The store runs the trigger before a reader can see the commit, thus an equal count before the first and after the second evaluation proves that both evaluations used the same content. A different count, or a count that ExtProc cannot read, makes this condition false. The approval state is fresh if the cache synchronized it within `tool_approvals.max_staleness`. For stale state, ExtProc reads the broker once before the forward, with the rest of the assessment budget (the model request timeout plus one evaluation timeout) as its deadline; a read that fails, times out, or has no budget left makes the condition false, because an unknown state is not the absence of a denial. The call then does not proceed automatically and goes to the approval path. That read only stops an automatic forward; it is not the authoritative read of `036-extproc-approval-cache-and-gate`. The authoritative read is the read of the gate before the assessment: the gate reads the broker for each call that its cache does not match, denies the call if that read fails or is malformed, and starts an assessment only after a confirmed miss. The approval path makes no further broker read. Before it creates a pending approval, ExtProc checks the permit deadline of `048-authzen-delegation-pip` again, as that ADR requires before the approval gate, and then the gate matches the call again against the cache it holds, which the long-poll sync updated during the assessment. A permanent denial that the cache holds denies the call, also in stale state. A matching approval applies as in `036-extproc-approval-cache-and-gate` only in fresh state. Only a miss, or stale state without a held permanent denial, creates a pending approval. This applies to each call that goes to the approval path after an assessment, in each mode. A policy cannot disable a condition. These conditions apply only to an `allow` result. The outcomes of the second evaluation are:

   - An `allow` result with all conditions true: the call proceeds without a pending approval and creates no approval record. Before the forward, ExtProc checks the permit deadline (FR-046).
   - An `allow` result with a false condition: the call goes to the approval path. The exception is a permanent denial found by the read-only lookup before the forward: ExtProc denies the call and creates no pending approval.
   - A `deny` result or an undefined result: outside the `shadow` mode, ExtProc denies the call (see "Fail-closed behavior, for the second evaluation only").
   - An `approval_required` result, an error, a timeout, or any result in the `shadow` mode: the call goes to the approval path.
   - On the approval path: ExtProc checks the permit deadline, and an expired permit gives HTTP 503. Then a held permanent denial denies the call, a matching approval in fresh state lets it proceed as in `036-extproc-approval-cache-and-gate`, and only a miss, or stale state without a held permanent denial, creates a pending approval (FR-042).

Two boundary rules apply:

- The key `authorization.assessment.questions` is a YAML value without a CLI flag or an environment variable, as the existing structured ExtProc keys are (`telemetry.exporter.headers`, `telemetry.resource_attributes`).
- The leaf package `internal/domain/approval/toolpattern` also owns the arguments hash with its canonical form. The import rule of `035-shared-tool-pattern-matching` stays: ExtProc imports nothing else from `internal/domain`.

## Superseded decisions

`028-opa-extproc-authorization`:

- **Processing flow.** ExtProc also observes the response body of a `tools/list` exchange. A call with the result `approval_required` can cause a second policy evaluation in the request-body phase.
- **Input schema.** The second evaluation adds the key `assessment`.
- **Fail-closed behavior, for the second evaluation only.** An error or a timeout of the second evaluation gives the result of the first evaluation, thus the call waits for a person. It does not give `deny`. Outside the `shadow` mode, a `deny` result and an undefined result still deny the call. In the `shadow` mode, ExtProc does not use the result of the second evaluation, thus the call keeps the result of the first evaluation and waits for a person. The first evaluation does not change.

`036-extproc-approval-cache-and-gate`, section "Request gate and one-time approvals":

- The gate has two steps: find an existing decision, and create a pending approval. The assessment and the second evaluation run between them.
- The gate looks for a pending approval with the same principal, agent, tool name, and arguments hash. A match causes no second model request. A pending record never lets a call proceed.
- A call with the first result `approval_required` can proceed without an approval if all conditions of decision 4 are true. A read-only lookup of a permanent denial comes before the forward. Stale cache state is not a confirmed miss: the lookup reads the broker once for stale state, with the rest of the assessment budget. If that read fails, the call goes to the approval path. The rule of the section "Broker authority and cache freshness" does not change: the gate creates a pending approval only after its own broker read before the assessment confirmed a miss, and it denies the call if that read fails. Before creation, after a permit deadline check, the gate matches the call again against the cache it holds, without a broker read, thus a decision that the sync delivered during the assessment applies. A held permanent denial applies also in stale state; an approval applies only in fresh state.

These rules of the two ADRs stay: the policy input contains no approval records, the cache rules and the one-time consumption do not change, and the first evaluation fails closed.

With the grant context of `048-authzen-delegation-pip` enabled, ExtProc checks the permit deadline immediately before the second evaluation and before an automatic forward. After the deadline, it returns HTTP 503 without an evaluation, a pending approval, or a forward (§3).

## Consequences

- The broker, its API, its database, and the approval page do not change. The approver sees the existing description and risk level, which the policy can now derive from the answers.
- While assessment is enabled, the tool name and the full arguments of each assessed call go to the decision endpoint. The operator must use an endpoint that can receive these values.
- A model can be wrong with high confidence, and a server can describe a tool falsely. The product measures no model, question, or policy. The operator selects the thresholds of each automatic approval rule and writes such rules only for tools of trusted servers.
- Each failure of the assessment keeps the call for a person or denies it. An assessed call gets an added delay of a maximum of the request timeout plus one policy evaluation.
- Each instance learns definitions again after a start. Until a listing passes through it, the calls wait for a person.
- The existing record "opa authorization decision" occurs two times for an assessed call. The second record has the mode, the assessment status, and the answers.

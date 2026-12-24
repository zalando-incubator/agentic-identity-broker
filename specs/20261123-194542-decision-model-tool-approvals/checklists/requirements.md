# Specification Quality Checklist: Policy-Driven Tool Approvals with Decision Models

**Purpose**: Validate specification completeness and quality before proceeding to planning
**Created**: 2026-11-23
**Feature**: [spec.md](../spec.md)

## Content Quality

- [x] No implementation details (languages, frameworks, APIs)
- [x] Focused on user value and business needs
- [x] Written for non-technical stakeholders
- [x] All mandatory sections completed

## Requirement Completeness

- [x] No [NEEDS CLARIFICATION] markers remain
- [x] Requirements are testable and unambiguous
- [x] Success criteria are measurable
- [x] Success criteria are technology-agnostic (no implementation details)
- [x] All acceptance scenarios are defined
- [x] Edge cases are identified
- [x] Scope is clearly bounded
- [x] Dependencies and assumptions identified

## Feature Readiness

- [x] All functional requirements have clear acceptance criteria
- [x] User scenarios cover primary flows
- [x] Feature meets measurable outcomes defined in Success Criteria
- [x] No implementation details leak into specification

## Notes

- **Implementation details.** The functional requirements, user stories, and success criteria
  name no language, framework, or code structure. The example journeys contain configuration
  keys, HTTP exchanges, and a policy excerpt, because Constitution Principle XIV requires them.
  The spec identifies key names, wire encoding, and log field names as examples. The planning
  phase sets them (API-006).
- **Audience.** The users are the operator and the approver. The policy excerpt and the decision
  request are for reviewers of the security model. Each journey ends with an observable result
  in plain language.
- **Examples.** All YAML and JSON blocks parse. The OPA library of the repository evaluated the
  policy excerpt against the inputs of journeys 1 to 3. The results agree with the journeys. The
  spec has no wireframe, because the feature changes no page.
- **No clarification markers.** The assumptions record each decision that has more than one
  possible answer. The section "Decisions to review first" lists the most important decisions.
- **Scope boundaries.** The configuration has no entry for an individual server or tool and no
  catalog file: the organization values and the questions are keys of the service configuration,
  with a built-in default question set. The model receives the tool definition as the server
  listed it and the arguments as the agent sent them, with no filter or withholding setting. The
  approver sees only the existing description and risk level derived by the policy, so the
  broker, its API, its database, and the approval page do not change. Model measurement,
  evaluation runs, evaluation records, and fingerprints are out of scope.
- **Language.** The prose uses the structural rules of Simplified Technical English in the
  pragmatic mode. Each clause of a Given/When/Then scenario counts as one sentence. Code,
  identifiers, quoted source text, and interface text did not change.
- **Research.** [decision-model-research.md](../decision-model-research.md) records the sources
  for the requirements that refer to `R-01` to `R-20`.

## Decisions to review first

These decisions change the scope or the security model:

- The model gets the tool definition that the MCP server lists. A Docker test of agentgateway `v1.5.0` and `v1.7.0` showed that ExtProc gets the `tools/list` response (research.md D-02).
- While assessment is enabled, the system sends the tool name and the full arguments of each assessed call to the decision endpoint, as the agent sent them. No setting withholds or filters them. Issue #206 asks for an explicit decision about argument disclosure, and setting `authorization.assessment.mode` to a value other than `disabled` is that decision.
- The system does not send the static policy risk level to the model.
- An automatic approval creates no approval record and no separate audit record. The existing decision record of the service has the action and the answers. The decision log of the policy engine also has the full policy input and the object that the function returned, if the operator enables that log.
- The approver sees only the description and the risk level of the policy. The page does not show that a model contributed to them.
- The product has a default question set. No model measured the default questions. A release that changes a default question changes the answers, and the release notes must state it.
- One key selects one of four modes: `disabled` (default), `shadow`, `guidance`, and `auto_approve`.
- The feature measures no model, no question, and no policy. It has no evaluation run and no evaluation record. Automatic approval requires the four conditions of FR-041: the mode is `auto_approve`, the result of the evaluation with the assessment is `allow` and that evaluation called the function `aib.assessment()`, the assessment status is `complete`, and no permanent human denial applies in fresh approval state that ExtProc holds at forward time. The operator is responsible for the thresholds.

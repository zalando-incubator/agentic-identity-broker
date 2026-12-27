# Research: Combined CEL and OPA policy type

**Feature**: [spec.md](spec.md) | **Date**: 2026-12-23

The code references are to the branch base (`speckit/issue-458`). No NEEDS CLARIFICATION remains.

## R1 — How the token-exchange resolver runs two stages

**Finding**: `CallerPolicy` has one `Authorize` call and a `PostResolution()` flag.
`GrantResolver.Resolve` calls it either before resource resolution or in the deferred block after
it. `ApprovalAuthorizationService` calls it once. One policy value cannot run at both positions.

**Decision**: Replace the flag with a concrete `CallerPolicy` value that has two optional stages,
`beforeResolution` and `afterResolution`. The resolver calls each stage at its existing position. The
approval authorizer calls one method that runs both stages in order and stops at the first error.
`cel` sets only the first stage, `opa` only the second, `cel+opa` both.

**Rationale**: The type states the order once, so no caller can forget a stage. The resolver keeps its
two call sites and does not branch on the configured type.

**Alternatives considered**:
- *A combined implementation of the current interface that runs both engines after resolution*: smaller diff, but it moves CEL behind resource resolution. A CEL-rejected caller would then see `invalid_target` (violates FR-006 and SR-002).
- *An operation argument on `Authorize` that says which position is current*: every implementation would have to ignore one position correctly; an error there fails open.

## R2 — Which decision record survives

**Finding**: The resolver keeps one `PolicyDecisionRecord`. `AccessEvaluationService.classify` and the
token handler select the OPA response only if `Engine == "opa"`.

**Decision**: Keep the record and the engine values. The second stage overwrites the record of the
first. No comparison with the configured type is added to classification or handlers.

**Rationale**: The record already means "engine that ran", so CEL denials get CEL responses and OPA
denials get OPA responses (FR-007), including those for agent subjects (FR-008). A request that ends
between the stages keeps the `cel` record, which FR-015 requires.

**Alternatives considered**: An engine value `cel+opa` hides the responsible stage and breaks both
comparisons.

## R3 — Impersonation authorization

**Finding**: `compiledRule` has `authz` (compiled CEL) or `opa` (decision reference). The binding
checks in `compileRule` run if `authz != nil`. `ruleResult.recordAuthorization` records the engine
*before* `evaluate`, from the implementation type.

**Decision**:
- A `cel+opa` rule sets both fields. The existing `authz != nil` checks then apply without a change, and the rule's decision reference takes part in admission and the shared revision.
- A new `celOPAAuthorization` runs the CEL program and then the OPA decision. Its `bindsSubjectField` delegates to the CEL program only.
- `evaluate` returns the engine and revision that ran together with the result. This replaces recording before evaluation.
- The CEL timeout of the rule also bounds the credential extraction, as in a `cel` rule.

**Rationale**: Recording before evaluation cannot know where a combined decision stops. The binding
delegation is the security-critical line: a value of `true` from the OPA part would allow an unbound
caller-asserted email or agent `sub`.

**Alternatives considered**: Two consecutive rules cannot express a conjunction, because rules are
first-match alternatives.

## R4 — Where the type value is defined

**Finding**: The strings `"cel"` and `"opa"` are compared in `internal/config/validator.go`,
`internal/app/builder.go`, `internal/domain/tokenexchange/service.go` and
`internal/domain/impersonation/`. Several sites mean "uses OPA", not "is only OPA". A missed site
could leave the OPA engine unconstructed.

**Decision**: Add `AuthorizationType` helpers to `internal/ports/config.go`: constants for the three
values, `UsesCEL()` and `UsesOPA()`. Replace all comparisons with configured types. The empty type
means `cel` for token exchange only; for impersonation rules it stays invalid.

**Rationale**: One definition for both policy points. The configuration fields stay strings, so
decoding and flags do not change.

If the token-exchange service has no wired policy, it uses the CEL stage that applies and the
existing always-failing OPA stage. A missing engine then fails closed.

## R5 — Explicit CEL expression

**Finding**: For token exchange, an empty expression means `true` in `NewCELEvaluator`, and the Helm
chart renders `"true"` if the value is absent.

**Decision**: `tokenexchange.ValidateAuthorization` and `impersonation.ValidateAuthorization` reject
`cel+opa` with an expression that is empty or only whitespace. The Helm schema requires the value,
and the template passes it without a default.

**Rationale**: A missing expression under `cel+opa` is almost certainly an error, and it would disable
the first stage without a message (FR-012).

## R6 — Configuration sources and Helm

**Finding**: The type has file, environment and CLI bindings. The secure-pattern check does not reject
`+`. The struct tag is `oneof=cel opa`. The impersonation block in Helm is copied with `toYaml`, so
only its schema restricts it. The token-exchange block is rendered per engine.

**Decision**: Extend the struct tag, the schema enumerations and the token-exchange template. No new
key, flag or environment variable.

## R7 — API and documentation version

**Decision**: End-User API `3.3.1`. Only descriptions change, for example "`type: opa`" becomes "the
OPA stage (`opa` or `cel+opa`)". Schemas, statuses and examples do not change.

**Rationale**: `3.3.0` belongs to the base branch, which moved from `3.2.0` when `main` took that
version. If the base takes another version before the merge, this feature takes the next patch version.

## R8 — Telemetry

**Finding**: The OPA adapter creates one span per evaluation; its metrics cover revisions and downloads only. Audit attributes are
`authorization_engine`, `policy_label` and `policy_admission_id`.

**Decision**: No new signal, attribute or value. The absence of an OPA evaluation for CEL-stopped
requests is visible in the existing `opa_evaluate` spans, which the E2E tests count (SC-004).

## R9 — Dependency on the base branch

**Decision**: Implement on a branch that contains `speckit/issue-458`. Before the merge into `main`,
merge `main` after the base branch has landed. If the base ADR changes in review, compare the
partial supersession in `adrs/20261223-081718-cel-opa-policy-type.md` again.

# ADR: Target Agent labels in OPA impersonation authorization

**Status**: Accepted
**Date**: 2026-12-08
**Issue**: #685 (maintainer request to implement, 2026-12-08)
**Supersedes (in part)**:
- `20261204-153127-agent-label-token-claims`, decisions 2–3: the exclusion of Agent labels from OPA impersonation authorization.
- `20261127-130441-object-labels-annotations`, “No runtime effect and no telemetry”: for Agent labels in OPA impersonation authorization only.
- `20261121-061324-opa-impersonation-authorization`, decision 8: the exclusion of Agent labels from `context.agent`.

## Context

OPA impersonation policies can identify the audience-resolved Agent but cannot read its Admin-managed application attribution. Operators otherwise need to mirror those labels in bundle data keyed by External ID. The current request already loads the target Agent with immutable Object Metadata.

## Decision

1. Add `context.agent.labels` to every OPA impersonation input as an object of literal string keys and values, including empty values and any stored reserved prefix. It is `{}` when the target has no labels. Reserved keys remain forbidden on Admin writes and gain no built-in semantics. Annotations, other entities' labels, authorization/extraction CEL, AuthZEN, ExtProc, consent and approvals remain unchanged. The optional CEL extension raised in #685 is deferred; it is not needed to expose labels to OPA.
2. Copy labels through `ObjectMetadata.Labels()` from the same audience-resolved target snapshot the request uses for identity and issuance. Do not fetch them again, cache them separately, persist them in credentials, or accept them from caller claims, headers, forms, or bundles. Give each rule evaluation its own map so an evaluator cannot mutate later rules' snapshot. An Admin write completed before target lookup is visible; a write racing after it may affect only a subsequent request. No wall-clock freshness promise applies to an in-flight request.
3. Label use is opt-in through the configured Rego policy, with an explicit default-deny decision. Labels do not bypass signature verification, subject classification, cross-agent rejection, human delegation, scope checks, or fail-closed evaluation. All existing signed and explicitly unverified human/agent modes use the same target projection. Labels are not automatically minted as token claims, and changed labels do not revoke issued tokens.
4. Admin Agent writers become trusted inputs to any configured label-based authorization, as they already are for label-derived token claims. No stronger authentication, role, or label-specific permission is introduced. Deployments must treat Admin Agent write access as authorization-policy authority when enabling these checks.
5. Keep label keys and values out of logs, spans, metrics, errors and OPA decision logs. Retain the redacted policy-input type, closed telemetry attributes, disabled decision-log export, and value-free mutation audit records. Audits identify the writer, resource and operation but cannot reconstruct historical label-derived decisions; this limitation is accepted rather than exporting arbitrary metadata. Never store secrets in labels.

## Consequences

No new dependency, configuration key, HTTP API shape, migration, port, or wiring is required. Existing policies that ignore the added member behave as before; policies comparing the entire Agent object must account for the additive `labels` member. Missing Rego label lookups are undefined and should reach the policy's default deny. Operators may continue using External ID and bundled governance data independently of labels.

## References

- `specs/20261120-153502-opa-impersonation-authorization/`: Scenario 2.6, Journey 5, FR-006 and SR-003.
- `20261204-153127-agent-label-token-claims`
- `20261127-130441-object-labels-annotations`
- `20261121-061324-opa-impersonation-authorization`

# ADR 20261223-081718: Combined `cel+opa` Policy Type

**Status**: Accepted
**Date**: 2026-12-23
**Feature**: [`specs/20261223-080512-cel-opa-policy-type`](../specs/20261223-080512-cel-opa-policy-type/)
**Supersedes (in part)**:
- [`20261121-061324-opa-impersonation-authorization`](20261121-061324-opa-impersonation-authorization.md), decision 1: "Exactly one engine block is configured", for rules of type `cel+opa`. Decision 5 (no static binding checks) stays limited to rules of type `opa`.
- [`20261211-131810-opa-token-exchange-authorization`](20261211-131810-opa-token-exchange-authorization.md), decision 1: "Exactly one engine block is configured", and decisions 4 and 7: one policy decision per request, for type `cel+opa`. Decision 6 (outcomes) applies to the OPA stage only.
- [`048-authzen-delegation-pip`](048-authzen-delegation-pip.md), §§ 1–2: caller-policy failures "are never represented as decisions", and caller authorization uses CEL only, for type `cel+opa`. The CEL stage keeps the `403`; a denial of the OPA stage is a decision.
- [`20261218-132438-agent-subject-token-exchange`](20261218-132438-agent-subject-token-exchange.md), decision 10, for an agent subject that the OPA stage of type `cel+opa` denies. A rejection by the CEL stage follows decision 10 unchanged.

## Context

The broker accepts CEL or OPA at two policy points: the token-exchange caller policy and each
impersonation rule. The two engines exclude each other. A change from `cel` to `opa` therefore
replaces all rules in one step. In addition, simple claim checks that are short in CEL must be
rewritten in Rego as soon as one check needs governance data.

## Decision

1. **Third type.** Both policy points accept `cel+opa`. The CEL expression and an OPA policy source
   are then required, and the expression must be explicit and nonempty. The decision settings of a
   rule keep their defaults. `cel` and `opa` do not change. The value is
   exact; `opa+cel` is not an alias.
2. **Ordered conjunction.** The CEL stage runs first. The OPA stage runs only if CEL allows. The
   policy allows only if both allow. A CEL rejection or fault is final without an OPA decision. An
   OPA denial or fault is final without a CEL fallback.
3. **Each stage keeps its position.** At token exchange and in the delegation check, the CEL stage
   runs before resource resolution, and the OPA stage runs after resolution with held failures. The
   creation and synchronization of approvals run both stages in sequence; consumption of an approval
   has no caller policy. In an impersonation rule, both stages run at the existing authorization
   step.
4. **Each stage keeps its responses.** No response format is added. A CEL rejection is answered as
   under `cel` and an OPA denial as under `opa`, including the difference in the delegation check
   (`403` error or `200 decision: false`).
5. **CEL binding controls apply.** A `cel+opa` impersonation rule contains a CEL predicate, so
   Constitution Principle I and the controls of `031-unverified-subject-unsigned-jwt`,
   `034-audience-absent-impersonation-credentials` and `045-agent-subject-impersonation` apply to
   that predicate as in a `cel` rule. A reference in the Rego policy does not satisfy them. "OPA
   rule" keeps its meaning, a rule of type `opa`. Decisions 2 to 4 of
   `20261121-061324-opa-impersonation-authorization` apply to every rule with an OPA stage (`opa` or
   `cel+opa`); its decision 5 applies to `opa` only.
6. **OPA input does not change.** It contains no CEL result, because an OPA evaluation implies that
   CEL allowed.
7. **Audit names the last evaluated engine.** `authorization_engine` keeps the values `cel` and
   `opa`. It is `opa` if the OPA stage was reached, otherwise `cel`. The policy revision attributes
   identify a revision only if the OPA stage read one; otherwise they are absent or empty, as today.
   For impersonation, these values describe the rule that the record names. The selection of that
   rule does not change.

## Consequences

### Positive

- Operators migrate from `cel` through `cel+opa` to `opa`, and the CEL rules stay in force until the last step.
- Simple claim checks can stay in CEL permanently, which keeps Rego policies short.
- At token exchange, a caller that CEL rejects causes no resource, grant or session lookup and no
  OPA evaluation. Identity extraction can still look up the agent by its client ID, as with `cel`.
- No constitution change and no new exception for unsigned subjects.

### Negative

- Operators maintain two policy languages for one policy point while they use `cel+opa`.
- A caller can see from the existing responses which stage denied.
- With `cel+opa`, a gateway that uses the delegation check still treats a CEL rejection as a failed
  resolution (`503`), not as the terminal policy denial of `opa`.
- An impersonation rule that changes from `opa` to `cel+opa` can fail at startup until its CEL
  predicate meets the binding controls.
- The longest policy time is the sum of both evaluation timeouts.
- A token exchange that changes from `cel` to `cel+opa` also depends on the canonical-ID read for the
  OPA input, as with `opa`. If this read fails, the exchange fails closed even if OPA allows.

## Alternatives Considered

- **Either engine allows**: rejected, because OPA could then allow what the existing CEL rules reject.
- **Report-only OPA**: rejected for this type, because an operator can start with a policy that always allows. It can be a separate feature.
- **A configurable list of engines**: rejected, because no other engine or order is needed.
- **Both stages after resolution**: rejected, because a caller that CEL rejects would then cause resource lookups and see `invalid_target`, which changes existing CEL behavior.
- **Relaxed binding controls as for `opa`**: rejected, because adding OPA would then silently remove startup checks from an existing rule.

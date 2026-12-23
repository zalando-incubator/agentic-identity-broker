# Data Model: Combined CEL and OPA policy type

**Feature**: [spec.md](spec.md) | No entity, table, migration or typed ID is added.

## Authorization Type

Value of `authorization.type` at both policy points: `AuthorizationConfig.Type` for token exchange
and `ImpersonationAuthorizationConfig.Type` for an impersonation rule.

| Value | Uses CEL | Uses OPA | Required blocks | Forbidden blocks |
| --- | --- | --- | --- | --- |
| `cel` | yes | no | `cel` (expression optional at token exchange, required in rules) | nonempty `opa` |
| `opa` | no | yes | OPA settings of the policy point | nonempty `cel` |
| `cel+opa` | yes | yes | `cel.expression` nonempty, and OPA settings of the policy point | none |

An empty value means `cel` at token exchange and is invalid in an impersonation rule.

## Caller Policy (token exchange)

| Field | Meaning |
| --- | --- |
| `CallerPolicy.beforeResolution` | CEL; set for `cel` and `cel+opa` |
| `CallerPolicy.afterResolution` | OPA; set for `opa` and `cel+opa` |

**Invariants**: The set stages are exactly those that `AuthorizationConfig.Type` uses. The order is fixed. Every operation with a caller policy
runs each configured stage, unless an earlier step ends the request.

## Rule authorization (impersonation)

| Field | Meaning |
| --- | --- |
| `compiledRule.authz` | CEL predicate. Compiled at startup; set for `cel` and `cel+opa`; owns the binding controls if set |
| `compiledRule.opa` | OPA decision reference. Set for `opa` and `cel+opa`; takes part in revision admission |

**Invariant**: If a CEL predicate exists, only that predicate decides whether `subject_token.sub` and
`subject_token.email` are bound.

## Policy decision record

| Field | CEL stage was last | OPA stage was last |
| --- | --- | --- |
| `PolicyDecisionRecord.Engine` | `cel` | `opa` |
| `PolicyDecisionRecord.PolicyLabel` | empty | from the revision, if the stage read one |
| `PolicyDecisionRecord.PolicyAdmissionID` | empty | from the revision, if the stage read one |

## Stage results

```mermaid
stateDiagram-v2
    [*] --> CELStage
    CELStage --> Stopped: reject or fault
    CELStage --> OPAStage: allow
    OPAStage --> Stopped: deny or fault
    OPAStage --> Allowed: allow
    Stopped --> [*]
    Allowed --> [*]
```

At token exchange, resource and delegation resolution lies between the two stages. An unregistered
resource ends the request there.

## Glossary changes (`ARCHITECTURE.md`)

- **Combined Policy** (new): Authorization of type `cel+opa` at one policy point: one CEL stage, then one OPA stage. Both must allow.
- **Policy Point** (new): A place where `authorization.type` selects the authorization: the Caller Policy, or one Impersonation Rule. Not a Policy Consumer, which owns an OPA engine, and not the AuthZEN Policy Decision Point.
- **Policy Stage** (new): The evaluation of one engine at a policy point, with the result allow, deny or fault. A `cel` or `opa` policy has one stage; a Combined Policy has a CEL stage and then an OPA stage. Not the failure stage of a Diagnostic.
- **Rule Authorization Type**: add `cel+opa`.
- **Impersonation Rule**: exactly one authorization of type `cel`, `opa` or `cel+opa`.
- **Subject Category**: an unverified subject on a `cel+opa` rule needs the CEL binding.
- **Impersonation OPA Engine**, **Policy/Data Revision**: write "rule with an OPA stage (`opa` or `cel+opa`)". "OPA rule" keeps its meaning, a rule of type `opa` without binding controls.
- **Caller Policy**, **CEL Authorization**, **Token-Exchange OPA Engine**: name the combined type.
- **Held Failure**: released only when the OPA stage of the Caller Policy allows.

In the glossary table of `AGENTS.md`, change the rows Subject Category, Impersonation Rule, Rule
Authorization Type, Impersonation OPA Engine and Policy/Data Revision, and add the rows Combined
Policy, Policy Point and Policy Stage. The other terms have no row there.

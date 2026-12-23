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

**Invariants**: At least one stage is set. The order is fixed. Every operation with a caller policy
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
| `PolicyDecisionRecord.PolicyLabel` | empty | from the revision, if one was available |
| `PolicyDecisionRecord.PolicyAdmissionID` | empty | from the revision, if one was available |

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
- **Policy Stage** (new): One engine's part of a Combined Policy, with the result allow, deny or fault.
- **Rule Authorization Type**: add `cel+opa`.
- **Impersonation Rule**: exactly one authorization of type `cel`, `opa` or `cel+opa`.
- **Subject Category**: an unverified subject on a `cel+opa` rule needs the CEL binding.
- **Impersonation OPA Engine**, **Policy/Data Revision**: "OPA rule" includes `cel+opa` rules.
- **Caller Policy**, **CEL Authorization**, **Token-Exchange OPA Engine**: name the combined type.

Update the same terms in the glossary table of `AGENTS.md`.

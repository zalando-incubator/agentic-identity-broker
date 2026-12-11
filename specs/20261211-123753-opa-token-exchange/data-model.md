# Data model: OPA authorization for token exchange

**Feature**: `specs/20261211-123753-opa-token-exchange` | **Spec**: Domain Model section | **Research**: R1–R5, R10

No persisted entity, aggregate, table, migration or typed ID is added. Existing Agent,
ThirdpartyOAuth2Service, UserGrant, PermissionSet, Capability Group and Capability remain
authoritative and are only read.

## Value objects

| Name | Package | Fields | Rules |
| --- | --- | --- | --- |
| `TokenExchangeOPAConfig` | `ports` | `Policy OPAPolicyLocation{ConfigFile, Path}`, `StartupTimeout`, `Package`, `Decision`, `EvaluationTimeout` | Exactly one policy source; ranges and defaults in [contracts/token-exchange-opa-config.yaml](contracts/token-exchange-opa-config.yaml); empty when `type: cel` |
| `RequestAttributes` | `domain/policyenvelope` | `Method`, `Path`, `RawQuery`, `Protocol`, `ContentType`, `Headers`, `Form` | Transport facts only; credential headers and form fields are removed by the builder |
| `PolicyInput` | `ports` | Envelope map + `type` + `context` | Sensitive; redacted formatting; closed members ([contracts/policy-input-decision.md](contracts/policy-input-decision.md)) |
| `PolicyRevision` | `ports` / adapter | Immutable compiled modules + data copy, `Label`, `AdmissionID` | One per request; admitted only with the exact decision rule and every configured bundle |
| `PolicyDecision` | `ports.PolicyAction` | `allow` or `deny` | Anything else is an error, not a decision |
| `CallerPolicyInput` | `domain/tokenexchange` | Type, HTTP, claim maps, request, resolved Service, Agent, Grant Context | Service always present for `token_exchange` on OPA; Agent when loaded; Grant Context only when delegation resolved |
| `PolicyDecisionRecord` | `domain/tokenexchange` | `Engine`, `PolicyLabel`, `PolicyAdmissionID` | Credential-free; audit only |
| `HeldFailure` | `domain/tokenexchange` (unexported) | The first `*TokenExchangeError` after service resolution | Released unchanged only on allow |
| `GrantContext` | `domain/tokenexchange` (existing) | Unchanged | Built once by the resolver on the OPA path and reused for the permit |

## Relationships

```mermaid
classDiagram
    class GrantResolver
    class CallerPolicy {
        <<interface>>
        Engine()
        PostResolution()
        Authorize()
    }
    GrantResolver --> CallerPolicy
    CallerPolicy <|.. celCallerPolicy
    CallerPolicy <|.. opaCallerPolicy
    opaCallerPolicy --> PolicySource : token-exchange instance
    PolicySource --> PolicyRevision : active snapshot
    opaCallerPolicy --> PolicyInput : builds
    PolicyInput --> RequestAttributes : envelope
    PolicyInput --> GrantContext : delegation members
    ApprovalRequestAuthenticator --> CallerPolicy
    AccessEvaluationService --> GrantResolver
```

## State: one OPA-authorized resolution

```mermaid
stateDiagram-v2
    [*] --> Validated: credentials and human identity
    Validated --> [*]: failure (no policy)
    Validated --> ServiceResolved: resource lookup
    Validated --> [*]: invalid_target / repository failure (no policy)
    ServiceResolved --> Resolving
    Resolving --> Decided: delegation resolved
    Resolving --> Decided: failure held
    Decided --> [*]: deny -> client_policy_denied
    Decided --> [*]: invalid/failure -> server_error / 503
    Decided --> [*]: allow + held -> held error
    Decided --> Continue: allow, resolved
    Continue --> [*]: exchange session checks / permit
```

## Engine lifecycle (per consumer)

`configured → starting → ready (admitted revision) → ready (newer admitted revision) …`; a rejected
candidate keeps the current revision; a managed engine that is still `starting` after
`startup_timeout` stops the broker; a local engine is `ready` before the servers bind or startup
fails. The two engines move independently; `/ready` is the conjunction.

## Glossary additions (`ARCHITECTURE.md`)

| Term | Definition |
| --- | --- |
| **Policy Consumer** | A broker component that owns one OPA engine instance: impersonation or token exchange. Consumers share the adapter, never an engine, revision or configuration value. |
| **Token-Exchange OPA Engine** | The OPA runtime configured under `token_exchange.authorization.opa`, used for third-party exchange, AuthZEN evaluation and approval-endpoint caller authorization when `type: opa`. |
| **Caller Policy** | The token-exchange authorization of the calling client: the CEL expression or the token-exchange OPA decision. |
| **Held Failure** | A resolution failure after service resolution that is returned only when the OPA caller policy allows. |

Existing entries change: **Policy/Data Revision** (per consumer engine, not only impersonation),
**Impersonation OPA Engine** (one of two consumers), **Grant Context** (also the delegation members
of token-exchange OPA input), **Object Metadata** (Service and Agent labels readable by the
token-exchange OPA policy), **PermitResolver**/**Grant Decision** (policy denial without consent URL).

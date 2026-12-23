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
| `PolicyInput` | `ports` | Envelope map members, `type`, `context`, token-exchange-only `operation` | Sensitive; redacted formatting; closed members ([contracts/policy-input-decision.md](contracts/policy-input-decision.md)) |
| `PolicyRevision` | `ports` / adapter | Immutable compiled modules + data copy, `Label`, `AdmissionID` | One per request; admitted only with the exact decision rule and every configured bundle |
| `PolicyDecision` | `ports.PolicyAction` | `allow` or `deny` | Anything else is an error, not a decision |
| `CallerPolicyInput` | `domain/tokenexchange` | `Type`, `Operation`, `HTTP`, `ClientClaims`, `SubjectClaims`, `Request`, `Service`, `Agent`, `GrantContext` | Service always present for `token_exchange` on OPA; Agent when loaded; Grant Context only when delegation resolved |
| `PolicyDecisionRecord` | `domain/tokenexchange` | `Engine`, `PolicyLabel`, `PolicyAdmissionID` | Credential-free; audit only |
| `HeldFailure` | `domain/tokenexchange` (unexported) | The first `*TokenExchangeError` after service resolution | Released unchanged only on allow |
| `GrantContext` | `domain/tokenexchange` (existing) | Unchanged | One shared projector; eager before OPA, lazy after CEL resolution; reused for the OPA permit |
| `ApprovalAuthorizationRequest`, `ApprovalIdentity` | `domain/tokenexchange` | Operation, sensitive credential strings and HTTP facts / existing authenticated identities | Domain validates and resolves identity before authorizing create/sync; consume validates only the human subject and makes no policy call; middleware only parses/maps |
| `PolicyDeniedError` | `extproc/grantcontext` | Subject category only; no credential, consent URL or permit | Exact broker `client_policy_denied` with `subject_category` `human` or `agent`; terminal, not cached, distinct from consent `DeniedError` |

## Field constraint index

These are logical fields (including map keys), not a requirement to replace maps with structs.
The linked contracts supply their canonical nested shapes; existing Grant Context constraints are
reused, not changed.

| Field | Canonical constraint |
| --- | --- |
| `TokenExchangeOPAConfig.Policy`, `.Policy.ConfigFile`, `.Policy.Path`, `.StartupTimeout`, `.Package`, `.Decision`, `.EvaluationTimeout` | Configuration row above and `contracts/token-exchange-opa-config.yaml` (`keys`, `rejections`, `sources`); exactly one contained source, validated identifiers and inclusive bounds |
| `RequestAttributes.Method`, `.Path`, `.RawQuery`, `.Protocol`, `.ContentType`, `.Headers`, `.Form` | Transport-only facts; `contracts/policy-input-decision.md` § 1 defines actual endpoint, parsing and credential exclusions |
| `PolicyInput.type`, `PolicyInput.operation`, `PolicyInput.context`, `PolicyInput.version`, `PolicyInput.attributes`, `PolicyInput.parsed_path`, `PolicyInput.parsed_query`, `PolicyInput.parsed_body`, `PolicyInput.truncated_body` | Closed, sensitive input; `contracts/policy-input-decision.md` §§ 1–2 and 5, including redacted formatting and fresh nested maps |
| `PolicyRevision.Label`, `PolicyRevision.AdmissionID` | Immutable deciding revision metadata; Label is not identity; AdmissionID belongs to that engine's admitted snapshot; modules and data cannot change within a decision |
| `PolicyDecision.action` | Exactly one object with string `allow` or `deny`; all other forms fault, extra members ignored (`contracts/policy-input-decision.md` § 3) |
| `CallerPolicyInput.Type`, `.Operation`, `.HTTP`, `.ClientClaims`, `.SubjectClaims`, `.Request` | `contracts/internal-contracts.md` § 3 and `contracts/policy-input-decision.md` §§ 1–2, 5: claim types preserved; evaluation request scope empty; approval sync subject claims `{}`; broker-set Operation is exchange/evaluation only for token_exchange, never caller supplied |
| `CallerPolicyInput.Service`, `.Agent`, `.GrantContext` | Same contracts: required Service on OPA token exchange, optional loaded Agent, all-or-nothing resolved delegation; none resolved for approval; CEL ignores these fields |
| `PolicyDecisionRecord.Engine`, `.PolicyLabel`, `.PolicyAdmissionID` | `contracts/observability.md` Audit records: closed engine set, revision metadata only for OPA; credential-free audit, not public response |
| `HeldFailure.error` | Logical first post-Service `*TokenExchangeError`; original diagnostic, consent URL and scope hint preserved and released only on allow; deny/fault takes precedence |
| `GrantContext.Subject`, `.Agent`, `.Resource`, `.Grant`, `.PermissionSets`, `.GrantedCapabilities` | Existing permit vocabulary, `contracts/policy-input-decision.md` § 2: omit unset optional IDs/expiry; arrays even when empty; de-duplicate and sort capabilities; one projection reused by policy and permit |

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
    ApprovalRequestAuthenticator --> ApprovalAuthorizationService : Authorize only
    ApprovalAuthorizationService --> CallerPolicy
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

Current-request label snapshots and current admitted revision pinning have separate observation
instants; no atomic label/policy snapshot or wall-clock in-flight freshness is promised. ExtProc
retains permits until original expiry, at most 60 seconds, even after a denying revision/label write.
Cache keys and ExchangeResultBinding do not gain admission IDs (Proposed D-FRESHNESS).
Each decision is authoritative only for its operation; ExtProc requires both a valid permit and a
successful compatible exchange. Neither allow overrides a deny/fault (Proposed D-AUTHORITY).

## Glossary additions (`ARCHITECTURE.md`)

| Term | Definition |
| --- | --- |
| **Policy Consumer** | A broker component that owns one OPA engine instance: impersonation or token exchange. Consumers share the adapter, never an engine, revision or configuration value. |
| **Token-Exchange OPA Engine** | The OPA runtime configured under `token_exchange.authorization.opa`, used for third-party exchange, AuthZEN evaluation and approval-endpoint caller authorization when `type: opa`. |
| **Caller Policy** | Authorization of a Privileged Client for third-party exchange, AuthZEN evaluation and approval calls, selected as CEL Authorization or a dedicated token-exchange OPA decision. Distinct from an impersonation Rule Authorization Type; does not replace credential validation or delegation. |
| **Held Failure** | A resolution failure after service resolution that is returned only when the OPA caller policy allows. |

Existing entries change: **Policy/Data Revision** (per consumer engine, not only impersonation),
**Impersonation OPA Engine** (one of two consumers), **Grant Context** (also the delegation members
of token-exchange OPA input), **Object Metadata** (Service and Agent labels readable by the
token-exchange OPA policy; Capability Group and Capability metadata stay excluded), **PermitResolver** (also returns a distinct caller-policy denial; preserves consent-denial semantics),
**Privileged Client** (the same authenticated intermediary across exchange, evaluation and approval),
**CEL Authorization** (default implementation of Caller Policy, not the only selectable engine),
**Policy Bootstrap** (the contained restricted bootstrap of either consumer's dedicated OPA engine),
and **Rule Authorization Type** (still an impersonation-rule selector; distinct from the deployment-wide
token-exchange Caller Policy selector).

**Grant Decision** becomes the outcome of Access Evaluation: (1) permit with credential-free Grant
Context and bounded freshness; (2) consent denial with grant detail and consent URL; (3) caller-policy
denial with `client_policy_denied` and no consent/delegation information. Request failures, including
OPA fault 503, are never decisions. Only the exact third variant permits absent consent recovery;
other malformed no-consent responses remain errors in ExtProc.

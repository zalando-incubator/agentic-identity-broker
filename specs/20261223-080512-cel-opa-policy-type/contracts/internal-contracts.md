# Internal contracts

Signatures show the intended shape. Names can change if the behavior stays the same.

## 1. Authorization type (`internal/ports/config.go`)

```go
const (
    AuthorizationTypeCEL    = "cel"
    AuthorizationTypeOPA    = "opa"
    AuthorizationTypeCELOPA = "cel+opa"
)

func (c AuthorizationConfig) UsesOPA() bool              // opa, cel+opa
func (c AuthorizationConfig) UsesCEL() bool              // "", cel, cel+opa
func (c ImpersonationAuthorizationConfig) UsesOPA() bool // opa, cel+opa
func (c ImpersonationAuthorizationConfig) UsesCEL() bool // cel, cel+opa
```

All comparisons with a *configured* type use these definitions. Comparisons with a *recorded* engine
(`PolicyDecisionRecord.Engine`) do not change.

## 2. Caller policy (`internal/domain/tokenexchange/caller_policy.go`)

```go
type CallerPolicyStage interface {
    Authorize(context.Context, CallerPolicyInput) (PolicyDecisionRecord, error)
}

type CallerPolicy struct { /* beforeResolution, afterResolution CallerPolicyStage */ }

// NewCallerPolicy maps cfg.Type to the stages: cel runs before resolution, opa after it.
func NewCallerPolicy(cfg ports.AuthorizationConfig, cel, opa CallerPolicyStage) (*CallerPolicy, error)

// Authorize runs every configured stage in order and stops at the first error. It is for
// operations without resource resolution.
func (p *CallerPolicy) Authorize(context.Context, CallerPolicyInput) (PolicyDecisionRecord, error)
```

- `NewCallerPolicy` is the only owner of the mapping from type to stages. It returns an error if a stage that `UsesCEL` or `UsesOPA` requires is nil, or if a stage that the type does not use is set.
- `GrantResolver` runs the first stage where CEL runs today and the second stage in its existing deferred block.
- The second stage runs only if the service is resolved. The first stage returns before that, so a CEL rejection cannot reach it.
- The record of the last stage that ran is returned, also with an error.
- An unwired service that selects OPA calls the same constructor with the always-failing OPA stage, and with the CEL stage if the type uses it.
- `internal/app/builder.go` creates the stages that the type uses and passes them to the constructor. An error stops the startup. The OPA engine lifecycle registration does not change.

## 3. Rule authorization (`internal/domain/impersonation/authorizer.go`)

```go
type authorization interface {
    label() string
    bindsSubjectField(field string) bool
    evaluate(ctx context.Context, in policyInputs) (authorizationDecision, error)
}

type authorizationDecision struct {
    allowed bool
    engine  string               // cel or opa: the stage that ran last
    revision ports.PolicyRevision // nil unless the OPA stage was reached
}

type celOPAAuthorization struct {
    cel *authorizationProgram
    opa opaAuthorization
}
```

- `celOPAAuthorization.bindsSubjectField` returns the CEL result only.
- `evaluate` returns `engine` and `revision` also with an error. `evaluateRule` records them after the call.
- `compileRule` sets the CEL program and the OPA reference independently, from `UsesCEL` and `UsesOPA`.
- `label()` stays only if it has a caller after the change.

## 4. Validation

`tokenexchange.ValidateAuthorization` and `impersonation.ValidateAuthorization` own the rules of
[configuration.yaml](configuration.yaml). `internal/config` calls them and adds the field prefix. A
directly constructed service applies the same rules. `internal/config` does not repeat the rule that
`cel+opa` needs a nonempty expression.

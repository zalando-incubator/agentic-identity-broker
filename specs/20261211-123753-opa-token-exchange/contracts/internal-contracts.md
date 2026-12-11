# Internal contracts: consumer-neutral policy ports and token-exchange caller policy

**Feature**: `specs/20261211-123753-opa-token-exchange` | **Research**: R1, R3, R4, R5, R7, R8

These are Go-internal contracts within existing hexagonal boundaries. They need no sign-off beyond
the ADR draft; they are listed so tasks and review can check them.

## 1. Refactoring (behavior-preserving, Phase 0)

| Before (`internal/ports/impersonation_policy.go`) | After (`internal/ports/policy.go`) |
| --- | --- |
| `ImpersonationPolicyAction`, `ImpersonationPolicyAllow/Deny` | `PolicyAction`, `PolicyAllow`, `PolicyDeny` |
| `ImpersonationPolicyInput` | `PolicyInput` (same redaction methods) |
| `ImpersonationPolicyDecisionRef{Rule, Package, Decision, EvaluationTimeout}` | `PolicyDecisionRef{Name, Package, Decision, EvaluationTimeout}` |
| `ImpersonationPolicyRevision.Evaluate(ctx, rule, input)` | `PolicyRevision.Evaluate(ctx, name, input)` |
| `ImpersonationPolicySource` | `PolicySource` |
| `ImpersonationPolicyAdmission`, `ImpersonationPolicyAdmissionError{Rule}` | `PolicyAdmission`, `PolicyAdmissionError{Name}` |
| `ImpersonationPolicyNotReadyError{Reason, Rule}` | `PolicyNotReadyError{Reason, Name}` |
| `ErrPolicyDecisionInvalid`, `ErrPolicyEvaluationFailed` | Same names; messages without "impersonation" |
| `ImpersonationOPAEngineConfig`, `ImpersonationOPAPolicyLocation` | `OPAEngineConfig`, `OPAPolicyLocation` (mapstructure tags unchanged) |
| `policyopa.NewImpersonationPolicySource(cfg, decisions, admit, logger)` | `policyopa.NewPolicySource(cfg, decisions, admit, consumer, logger)` with `policyopa.ImpersonationConsumer` |
| `impersonation.RequestAttributes`, envelope helpers, `policyAgent` | `policyenvelope.RequestAttributes`, `policyenvelope.Build`, `policyenvelope.AgentContext` |

Impersonation keeps every name of its signals by using `ImpersonationConsumer`. Existing tests
pass unchanged apart from identifier renames.

## 2. Consumer descriptor (`internal/adapters/policy/opa`)

```go
type Consumer struct {
    ConfigField      string // "oauth2_authorization_server.impersonation.opa" | "token_exchange.authorization.opa"
    EvaluateSpan     string // "tokenexchange.impersonation.opa_evaluate" | "tokenexchange.token_exchange.opa_evaluate"
    ActionAttribute  string // "impersonation.authorization.action" | "token_exchange.authorization.action"
    NameAttribute    string // "impersonation.rule" | "" (omitted)
    MetricPrefix     string // "tokenexchange.impersonation_opa" | "tokenexchange.token_exchange_opa"
    LogSubject       string // "impersonation policy" | "token exchange policy"
    EventPrefix      string // "oauth2_server.impersonation_policy" | "token_exchange.policy"
}
```

`ImpersonationConsumer` and `TokenExchangeConsumer` are exported descriptor values, copied into
each source and never mutated; values come from [observability.md](observability.md).

## 3. Token-exchange domain (`internal/domain/tokenexchange`)

```go
// CallerPolicy authorizes the calling client. Exactly one implementation per deployment.
type CallerPolicy interface {
    Engine() string // "cel" | "opa"
    // PostResolution reports whether the decision runs after resource, agent and grant resolution.
    PostResolution() bool
    // Authorize evaluates once. A non-nil error is a *TokenExchangeError with stage
    // client_authorization: access_denied/client_policy_denied, or server_error with
    // cel_*, opa_decision_invalid or opa_evaluation_failed.
    Authorize(ctx context.Context, in CallerPolicyInput) (PolicyDecisionRecord, error)
}

type CallerPolicyInput struct {
    Type            string // "token_exchange" | "approval"
    HTTP            policyenvelope.RequestAttributes
    ClientClaims    map[string]any
    SubjectClaims   map[string]any
    Request         CELRequestContext
    Service         *model.ThirdpartyOAuth2ProviderEntity // token_exchange only, nil for CEL
    Agent           *storage.Agent                        // nil until loaded
    Delegation      *GrantContext                         // nil unless resolved
}

// PolicyDecisionRecord is the credential-free audit of one decision.
type PolicyDecisionRecord struct {
    Engine            string
    PolicyLabel       string
    PolicyAdmissionID string
}
```

- `celCallerPolicy` wraps `CELEvaluator.AuthorizePrivilegedClient`, ignores the resolved members
  and `HTTP`, and returns `PostResolution() == false`.
- `opaCallerPolicy` holds a `ports.PolicySource` and a `PolicyDecisionRef{Name: "token_exchange"}`;
  it builds the input with `policyenvelope.Build` plus the token-exchange `context`, reads
  `Current()` once per call, and maps `ErrPolicyDecisionInvalid`/`ErrPolicyEvaluationFailed` and
  context cancellation to diagnostics.
- `NewOPACallerPolicy(cfg ports.TokenExchangeOPAConfig, factory PolicySourceFactory, publicURL)`
  validates the config, applies defaults, creates the source with an admission that requires the
  single decision, and exposes `AwaitReady(ctx)`, `Ready()`, `Close(ctx)` for the app.

`GrantResolutionRequest` gains `HTTP policyenvelope.RequestAttributes`. `ResolvedGrant` gains
`GrantContext *GrantContext` (OPA path) and `PolicyDecision PolicyDecisionRecord`. Diagnostic
observations of every outcome after authorization carry the `PolicyDecisionRecord` for audit.

## 4. App wiring (`internal/app/builder.go`)

- `tokenexchange.ValidateAuthorization(cfg)` replaces `ValidateAuthorizationType` in the builder
  and `internal/config`. The loader binds the new scalar keys to environment variables and the
  dotted flags in `cmd/agentic-identity-broker/root.go` using the `sources` mapping and precedence in
  `token-exchange-opa-config.yaml`; unset sources leave inactive blocks empty.
- `tokenExchangeEnabled` and `approvalAuthRequested` treat `type: opa` with a configured engine as a
  configured caller policy (today: non-empty `cel.expression`). The AuthZEN public-base validation
  in `internal/config/validator.go` applies the same rule.
- The builder creates the caller policy once and passes it to the token-exchange service, the
  `GrantResolver` (with the `ServiceCanonicalIDReader`) and `ApprovalRequestAuthenticator`.
- `App.AwaitStartup` waits for both engines concurrently; `App.EnduserReady` requires both;
  `App.Shutdown` stops both.

## 5. HTTP adapters

- `oauth2_token.go` sets `TokenExchangeRequest.HTTP` from the request (method, path, raw query,
  protocol, content type, headers, raw form) as it does for impersonation.
- `authzen_evaluation.go` sets the same attributes (content type JSON, no form); writes
  `AccessEvaluationPolicyDenial` for a deny with detail `client_policy_denied`, and status 503 for
  `opa_decision_invalid`/`opa_evaluation_failed`.
- `middleware/approval_auth.go` calls `CallerPolicy.Authorize` with `Type: "approval"` and maps
  deny to 401 and failures to 503 (existing errors).

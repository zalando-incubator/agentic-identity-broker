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
| `ImpersonationOPAEngineConfig`, `ImpersonationOPAPolicyLocation` | `OPAEngineConfig`, `OPAPolicyLocation` in `internal/ports/config.go` (mapstructure tags unchanged) |
| `impersonation.PolicySourceFactory` | `ports.PolicySourceFactory` in `internal/ports/policy.go`, with consumer-neutral config, decisions, admission and source types |
| `impersonation.ValidateOPAEngine` | `ports.ValidateOPAEngine` beside `OPAEngineConfig`: common required/optional engine, source exclusivity, absolute path and startup-timeout checks |
| `policyopa.NewImpersonationPolicySource(cfg, decisions, admit, logger)` | `policyopa.NewPolicySource(cfg, decisions, admit, consumer, logger)` with `policyopa.ImpersonationConsumer` |
| `impersonation.RequestAttributes`, envelope helpers, `policyAgent` | `policyenvelope.RequestAttributes`, `policyenvelope.Build`, `policyenvelope.AgentContext` |

Impersonation keeps every name of its signals by using `ImpersonationConsumer`. Existing tests
pass unchanged apart from identifier renames. The factory has no domain or adapter imports;
app-supplied closures select the consumer descriptor. Both impersonation and token-exchange
validators call `ports.ValidateOPAEngine`; consumer wrappers retain existing error paths and
impersonation text while token-exchange errors stay value-free. The common validator returns
relative field errors using a consumer-neutral ports error type. Rule/decision checks remain in
their consumer, not a second copy of the engine validator.

Both `ports.PolicySource` and `ports.PolicyRevision` are driven ports. Put the literal
`//repolint:drivenport` directive on its own line in each package-level interface's doc comment
in `internal/ports/policy.go`; retain the marks through renames and verify `portbypass` recognizes
both. The source factory is not a driven-port interface.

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
    Type            string // "token_exchange" | "tool_approval"
    Operation       string // "exchange" | "evaluation" for token_exchange; "create" | "sync" for tool_approval
    HTTP            policyenvelope.RequestAttributes
    ClientClaims    map[string]any
    SubjectClaims   map[string]any
    Request         CELRequestContext
    Service         *model.ThirdpartyOAuth2ProviderEntity // token_exchange only, nil for CEL
    Agent           *storage.Agent                        // nil until loaded
    GrantContext    *GrantContext                         // nil unless resolved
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
- `NewOPACallerPolicy(cfg ports.TokenExchangeOPAConfig, factory ports.PolicySourceFactory, publicURL)`
  validates the config, applies defaults, creates the source with an admission that requires the
  single decision, and exposes `AwaitReady(ctx)`, `Ready()`, `Close(ctx)` for the app.

`GrantResolutionRequest` gains `HTTP policyenvelope.RequestAttributes` and `Operation`.
The domain exchange entry point sets `exchange`; AccessEvaluationService sets `evaluation` before
calling the shared resolver. The token-exchange projection carries it to CallerPolicyInput and
rejects missing/unknown operations for OPA rather than inferring them from untrusted HTTP fields;
CEL ignores this new member. `ResolvedGrant` gains
`GrantContext *GrantContext` (OPA path) and `PolicyDecision PolicyDecisionRecord`. Diagnostic
observations of every outcome after authorization carry the `PolicyDecisionRecord` for audit.

One `projectGrantContext` function in `grant_context.go` owns canonical-ID lookup and permit
projection for both engines. OPA calls it before authorization in the resolver; CEL calls it lazily
from the evaluation service after resolution (never ordinary CEL exchange). OPA evaluation reuses
the resolver's object; no duplicate projector or extra CEL repository read is permitted. Tests
compare successful CEL/OPA projections and cross held failures with all policy outcomes.

The domain `ApprovalAuthorizationService` exposes only:

```go
type ApprovalAuthorizer interface {
    Authorize(ctx context.Context, req ApprovalAuthorizationRequest) (ApprovalIdentity, error)
}
```

`ApprovalAuthorizationRequest` carries operation (`approval_create`/`approval_sync`/`approval_consume`), parsed raw
credential strings and HTTP facts; credentials remain sensitive and never enter telemetry or the
policy envelope. For approval create, the domain input projection also excludes `x-client-assertion`
case-insensitively before shared envelope construction; leave impersonation's behavior unchanged. `ApprovalIdentity` carries the existing authenticated principal/agent context.
The service depends on focused JWT validation/extraction ports and `CallerPolicy`; it owns
validate → finalize verified security identity → reject agent subject (create/consume) → extract human
principal/agent ID → authorize once for create/sync. Sync has no subject token. Consume validates
only its subject token using create's human-subject validation/extraction path, returns the existing
principal identity, and never requires a client assertion or calls CallerPolicy. Ownership checks
remain in the approval mutation service. All validation/identity failures precede policy. For
create/sync it builds `Type: "tool_approval"` with `Operation` `create` or `sync` itself. No operation performs a Service/Agent/grant lookup;
typed authentication, agent-subject denial and unavailability errors preserve existing 401/403/503
outcomes for both engines. Reject an unknown internal operation rather than defaulting to consume.
The HTTP-facing interface has no engine/lifecycle methods.

## 4. App wiring (`internal/app/builder.go`)

- `tokenexchange.ValidateAuthorization(cfg)` replaces `ValidateAuthorizationType` in the builder
  and `internal/config`. The loader binds the new scalar keys to environment variables and the
  dotted flags in `cmd/agentic-identity-broker/root.go` using the `sources` mapping and precedence in
  `token-exchange-opa-config.yaml`; unset sources leave inactive blocks empty.
- `tokenExchangeEnabled` and `approvalAuthRequested` treat `type: opa` with a configured engine as a
  configured caller policy (today: non-empty `cel.expression`). The AuthZEN public-base validation
  in `internal/config/validator.go` applies the same rule.
- The builder creates the caller policy once and passes it to the token-exchange service, the
  `GrantResolver` (with the `ServiceCanonicalIDReader`) and domain `ApprovalAuthorizationService`.
  The middleware `ApprovalRequestAuthenticator` receives only its `ApprovalAuthorizer` interface.
- `App.AwaitStartup` waits for both engines concurrently; `App.EnduserReady` requires both;
  `App.Shutdown` stops both.

## 5. HTTP adapters

- `oauth2_token.go` sets `TokenExchangeRequest.HTTP` from the request (method, path, raw query,
  protocol, content type, headers, raw form) as it does for impersonation.
- `AccessEvaluationService` classifies OPA caller denial as `DecisionPolicyDeny` and OPA invalid
  decision/evaluation failure as `DecisionRequestFailure` with `Status: 503`. It alone interprets
  the resolver's typed diagnostics; held failures retain their existing classification after allow.
- `authzen_evaluation.go` sets the same attributes (content type JSON, no form) and the domain
  evaluation request selects `Operation: "evaluation"`; ordinary exchange selects `"exchange"`.
  The HTTP handler switches only on `decision.Kind`: permit, consent denial, policy denial, or
  request failure. It writes `AccessEvaluationPolicyDenial` for `DecisionPolicyDeny` and uses the
  domain-supplied `decision.Status` for request failures, with the generic error body. It never
  branches on `Detail`, diagnostic codes, policy engine or error strings.
- For create, sync and consume, `middleware/approval_auth.go` parses credential headers and transport facts, calls only
  `ApprovalAuthorizer.Authorize`, installs the returned identity in request context, and maps
  typed authentication/caller denial to existing 401, agent-subject rejection to existing 403 and
  unavailability to existing 503. Consume uses `approval_consume`, subject token only, no policy. It contains no
  validation, extraction, subject classification, resolution or selected-policy workflow.

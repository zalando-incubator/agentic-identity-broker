package tokenexchange

import (
	"context"
	"errors"
	"fmt"
	"net/url"
	"sync"
	"time"

	"github.com/agentic-identity-broker/agentic-identity-broker/internal/domain/id"
	"github.com/agentic-identity-broker/agentic-identity-broker/internal/domain/model"
	"github.com/agentic-identity-broker/agentic-identity-broker/internal/domain/policyenvelope"
	"github.com/agentic-identity-broker/agentic-identity-broker/internal/domain/storage"
	"github.com/agentic-identity-broker/agentic-identity-broker/internal/ports"
)

// CallerPolicyStage is the evaluation of one engine of the caller policy.
type CallerPolicyStage interface {
	Authorize(context.Context, CallerPolicyInput) (PolicyDecisionRecord, error)
}

// CallerPolicy is the deployment's selected caller authorization policy. The CEL stage runs before
// resource resolution, the OPA stage after it, and every set stage must allow.
type CallerPolicy struct {
	beforeResolution CallerPolicyStage
	afterResolution  CallerPolicyStage
}

// NewCallerPolicy maps the configured type to its stages. It rejects a missing or surplus stage.
func NewCallerPolicy(cfg ports.AuthorizationConfig, cel, opa CallerPolicyStage) (*CallerPolicy, error) {
	if !cfg.UsesCEL() && !cfg.UsesOPA() {
		return nil, errors.New("caller policy type has no stage")
	}
	if (cel != nil) != cfg.UsesCEL() {
		return nil, errors.New("caller policy CEL stage does not match the configured type")
	}
	if (opa != nil) != cfg.UsesOPA() {
		return nil, errors.New("caller policy OPA stage does not match the configured type")
	}
	return &CallerPolicy{beforeResolution: cel, afterResolution: opa}, nil
}

// Authorize runs every set stage in order and stops at the first error. It is for operations
// without resource resolution.
func (p *CallerPolicy) Authorize(ctx context.Context, in CallerPolicyInput) (PolicyDecisionRecord, error) {
	record, err := p.authorizeBeforeResolution(ctx, in)
	if err != nil || p.afterResolution == nil {
		return record, err
	}
	return p.afterResolution.Authorize(ctx, in)
}

// authorizeBeforeResolution runs the first stage, if any. A policy without stages fails closed.
func (p *CallerPolicy) authorizeBeforeResolution(ctx context.Context, in CallerPolicyInput) (PolicyDecisionRecord, error) {
	if p.beforeResolution != nil {
		return p.beforeResolution.Authorize(ctx, in)
	}
	if p.afterResolution == nil {
		return PolicyDecisionRecord{}, callerPolicyUnavailable()
	}
	return PolicyDecisionRecord{}, nil
}

func callerPolicyUnavailable() *TokenExchangeError {
	return NewServerError("caller policy is unavailable").WithDiagnostic(NewDiagnostic(StageClientAuthorization, DetailOPAEvaluationFailed))
}

// CallerPolicyInput carries validated claims and domain-selected operation facts.
// Resolved objects are available only to the stage after resolution.
type CallerPolicyInput struct {
	Type      string
	Operation string
	// SubjectCategory is the resolved category of a token-exchange subject; unset for approvals.
	SubjectCategory id.SubjectCategory
	HTTP            policyenvelope.RequestAttributes
	ClientClaims    map[string]any
	SubjectClaims   map[string]any
	Request         CELRequestContext
	Service         *model.ThirdpartyOAuth2ProviderEntity
	Agent           *storage.Agent
	GrantContext    *GrantContext
}

// PolicyDecisionRecord contains credential-free audit metadata, never a public response.
type PolicyDecisionRecord struct {
	Engine            string
	PolicyLabel       string
	PolicyAdmissionID string
}

type opaCallerPolicy struct {
	source         ports.PolicySource
	publicURL      *url.URL
	startupTimeout time.Duration
	stop           sync.Once
}

// NewOPACallerPolicy creates the independent token-exchange caller policy engine.
func NewOPACallerPolicy(cfg ports.TokenExchangeOPAConfig, factory ports.PolicySourceFactory, publicURL string) (*opaCallerPolicy, error) {
	if err := ValidateAuthorization(ports.AuthorizationConfig{Type: ports.AuthorizationTypeOPA, OPA: cfg}); err != nil {
		return nil, err
	}
	if factory == nil {
		return nil, errors.New("token exchange policy factory is required")
	}
	base, err := url.Parse(publicURL)
	if err != nil || base.Host == "" || (base.Scheme != "https" && base.Scheme != "http") || base.User != nil {
		return nil, errors.New("token exchange policy public URL is invalid")
	}
	decision := ports.PolicyDecisionRef{Name: "token_exchange", Package: cfg.EffectivePackage(), Decision: cfg.EffectiveDecision(), EvaluationTimeout: cfg.EffectiveEvaluationTimeout()}
	source, err := factory(ports.OPAEngineConfig{Policy: cfg.Policy, StartupTimeout: cfg.EffectiveStartupTimeout()}, []ports.PolicyDecisionRef{decision}, func(present map[string]bool) error {
		if !present[decision.Name] {
			return &ports.PolicyAdmissionError{Name: decision.Name, Err: errors.New("decision rule is missing")}
		}
		return nil
	})
	if err != nil {
		return nil, fmt.Errorf("token exchange policy engine: %w", err)
	}
	if source == nil {
		return nil, errors.New("token exchange policy source is required")
	}
	return &opaCallerPolicy{source: source, publicURL: base, startupTimeout: cfg.EffectiveStartupTimeout()}, nil
}

func (p *opaCallerPolicy) AwaitReady(ctx context.Context) error {
	waitCtx, cancel := context.WithTimeout(ctx, p.startupTimeout)
	defer cancel()
	err := p.source.AwaitReady(waitCtx)
	if err == nil && p.source.Current() == nil {
		err = errors.New("no admitted token exchange policy revision")
	}
	if err != nil {
		_ = p.Close(context.Background())
		var notReady *ports.PolicyNotReadyError
		if errors.As(err, &notReady) {
			return fmt.Errorf("token_exchange.authorization.opa.startup_timeout: no admissible policy revision within %s: %w", p.startupTimeout, err)
		}
		return fmt.Errorf("token exchange policy readiness: %w", err)
	}
	return nil
}

func (p *opaCallerPolicy) Ready() bool { return p.source.Current() != nil }

func (p *opaCallerPolicy) Close(ctx context.Context) error {
	p.stop.Do(func() { p.source.Stop(ctx) })
	return nil
}

// unwiredOPACallerPolicy fails every decision, so selecting OPA without wiring its engine never
// falls back to CEL authorization.
type unwiredOPACallerPolicy struct{}

func (unwiredOPACallerPolicy) Authorize(context.Context, CallerPolicyInput) (PolicyDecisionRecord, error) {
	return PolicyDecisionRecord{Engine: "opa"}, callerPolicyUnavailable()
}

// unwiredCallerPolicy applies the configured type for a service without a wired policy.
func unwiredCallerPolicy(cfg ports.AuthorizationConfig, evaluator *CELEvaluator) *CallerPolicy {
	var cel, opa CallerPolicyStage
	if cfg.UsesCEL() {
		cel = NewCELCallerPolicy(evaluator)
	}
	if cfg.UsesOPA() {
		opa = unwiredOPACallerPolicy{}
	}
	policy, err := NewCallerPolicy(cfg, cel, opa)
	if err != nil {
		return &CallerPolicy{}
	}
	return policy
}

func (p *opaCallerPolicy) Authorize(ctx context.Context, in CallerPolicyInput) (PolicyDecisionRecord, error) {
	record := PolicyDecisionRecord{Engine: "opa"}
	input, err := buildPolicyInput(in, p.publicURL)
	if err != nil {
		return record, NewInvalidRequestError("invalid caller policy input").WithCause(err).WithDiagnostic(NewDiagnostic(StageRequestValidation, DetailRequestMalformed))
	}
	revision := p.source.Current()
	if revision == nil {
		return record, callerPolicyUnavailable()
	}
	record.PolicyLabel, record.PolicyAdmissionID = revision.Label(), revision.AdmissionID()
	action, err := revision.Evaluate(ctx, "token_exchange", input)
	if ctx.Err() != nil {
		err = ctx.Err()
	}
	if err != nil {
		detail := DetailOPAEvaluationFailed
		if errors.Is(err, ports.ErrPolicyDecisionInvalid) {
			detail = DetailOPADecisionInvalid
		}
		return record, NewServerErrorWithCause("caller policy evaluation failed", err).WithDiagnostic(NewDiagnostic(StageClientAuthorization, detail))
	}
	switch action {
	case ports.PolicyAllow:
		return record, nil
	case ports.PolicyDeny:
		return record, NewAccessDeniedError("privileged client authorization failed").WithDiagnostic(NewDiagnostic(StageClientAuthorization, DetailClientPolicyDenied))
	default:
		return record, NewServerError("caller policy decision is invalid").WithDiagnostic(NewDiagnostic(StageClientAuthorization, DetailOPADecisionInvalid))
	}
}

type celCallerPolicy struct{ evaluator *CELEvaluator }

// NewCELCallerPolicy wraps the existing pre-resolution CEL authorization.
func NewCELCallerPolicy(evaluator *CELEvaluator) CallerPolicyStage {
	return &celCallerPolicy{evaluator: evaluator}
}

func (p *celCallerPolicy) Authorize(_ context.Context, in CallerPolicyInput) (PolicyDecisionRecord, error) {
	_, err := p.evaluator.AuthorizePrivilegedClient(in.ClientClaims, in.SubjectClaims, in.Request)
	return PolicyDecisionRecord{Engine: "cel"}, err
}

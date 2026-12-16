package tokenexchange

import (
	"context"

	"github.com/agentic-identity-broker/agentic-identity-broker/internal/domain/model"
	"github.com/agentic-identity-broker/agentic-identity-broker/internal/domain/policyenvelope"
	"github.com/agentic-identity-broker/agentic-identity-broker/internal/domain/storage"
)

// CallerPolicy is the deployment's selected caller authorization policy.
type CallerPolicy interface {
	Engine() string
	PostResolution() bool
	Authorize(context.Context, CallerPolicyInput) (PolicyDecisionRecord, error)
}

// CallerPolicyInput carries validated claims and domain-selected operation facts.
// Resolved objects are available only to post-resolution policies.
type CallerPolicyInput struct {
	Type          string
	Operation     string
	HTTP          policyenvelope.RequestAttributes
	ClientClaims  map[string]any
	SubjectClaims map[string]any
	Request       CELRequestContext
	Service       *model.ThirdpartyOAuth2ProviderEntity
	Agent         *storage.Agent
	GrantContext  *GrantContext
}

// PolicyDecisionRecord contains credential-free audit metadata, never a public response.
type PolicyDecisionRecord struct {
	Engine            string
	PolicyLabel       string
	PolicyAdmissionID string
}

type celCallerPolicy struct{ evaluator *CELEvaluator }

// NewCELCallerPolicy wraps the existing pre-resolution CEL authorization.
func NewCELCallerPolicy(evaluator *CELEvaluator) CallerPolicy {
	return &celCallerPolicy{evaluator: evaluator}
}

func (*celCallerPolicy) Engine() string       { return "cel" }
func (*celCallerPolicy) PostResolution() bool { return false }
func (p *celCallerPolicy) Authorize(_ context.Context, in CallerPolicyInput) (PolicyDecisionRecord, error) {
	_, err := p.evaluator.AuthorizePrivilegedClient(in.ClientClaims, in.SubjectClaims, in.Request)
	return PolicyDecisionRecord{Engine: p.Engine()}, err
}

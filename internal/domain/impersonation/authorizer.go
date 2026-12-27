package impersonation

import (
	"context"
	"net/url"

	"github.com/agentic-identity-broker/agentic-identity-broker/internal/domain/policyenvelope"
	"github.com/agentic-identity-broker/agentic-identity-broker/internal/ports"
)

// authorization is one rule's authorization decision: one stage of the CEL or OPA engine, or both.
type authorization interface {
	// evaluate returns a complete decision record also with an error.
	evaluate(ctx context.Context, in policyInputs) (authorizationDecision, error)
	// bindsSubjectField reports whether the rule may use the unverified subject field ("sub" or
	// "email").
	bindsSubjectField(field string) bool
}

// authorizationDecision is one rule's result with the engine that ran last.
type authorizationDecision struct {
	allowed bool
	// engine is the audit authorization_engine value.
	engine string
	// revision is nil unless the OPA stage was reached.
	revision ports.PolicyRevision
}

// policyInputs carries the validated request facts an authorization decision may use.
type policyInputs struct {
	clientClaims, actorClaims, subjectClaims map[string]any
	subjectUnverified                        bool
	// subjectCategory is the final classification; only the OPA input carries it.
	subjectCategory SubjectCategory
	request         map[string]any
	http            policyenvelope.RequestAttributes
	agent           *policyenvelope.AgentContext
}

// Authorization engine values, recorded as the audit authorization_engine.
const (
	engineCEL = "cel"
	engineOPA = "opa"
)

// opaAuthorization is a rule's OPA decision on the revision the request read before its first
// rule. In a rule of type "opa", the operator's policy is the only control on caller-asserted
// subject values, so the rule may use the unverified subject's sub and email.
type opaAuthorization struct {
	rule      string
	revision  ports.PolicyRevision
	publicURL *url.URL
}

func (a opaAuthorization) bindsSubjectField(string) bool { return true }

func (a opaAuthorization) evaluate(ctx context.Context, in policyInputs) (authorizationDecision, error) {
	decision := authorizationDecision{engine: engineOPA, revision: a.revision}
	input, err := buildPolicyInput(in, a.publicURL)
	if err != nil {
		return decision, err
	}
	action, err := a.revision.Evaluate(ctx, a.rule, input)
	if err != nil {
		return decision, err
	}
	decision.allowed = action == ports.PolicyAllow
	return decision, nil
}

// celOPAAuthorization is the conjunction of a rule's CEL and OPA stages, in this order. Only the
// CEL predicate can bind the unverified subject.
type celOPAAuthorization struct {
	cel authorization
	opa opaAuthorization
}

func (a celOPAAuthorization) bindsSubjectField(field string) bool {
	return a.cel.bindsSubjectField(field)
}

func (a celOPAAuthorization) evaluate(ctx context.Context, in policyInputs) (authorizationDecision, error) {
	decision, err := a.cel.evaluate(ctx, in)
	if err != nil || !decision.allowed {
		return decision, err
	}
	return a.opa.evaluate(ctx, in)
}

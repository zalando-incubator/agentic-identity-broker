package tokenexchange

import (
	"errors"

	"github.com/agentic-identity-broker/agentic-identity-broker/internal/domain/id"
)

var (
	// ErrAgentSubjectToken marks the denial of a detected agent-subject token.
	ErrAgentSubjectToken = errors.New("agent-subject token")
	// ErrAgentSubjectDetection marks a failed agent_subject_expression evaluation.
	ErrAgentSubjectDetection = errors.New("agent-subject detection failed")
)

// ResolveSubject classifies a subject token with agent_subject_expression and extracts the
// principal and agent ID. The principal is returned whenever it was extracted and the
// category whenever detection succeeded, including when a later step fails, so callers can
// attribute the request and decide by category. A detection failure returns no category.
func (e *CELEvaluator) ResolveSubject(subjectTokenClaims map[string]interface{}) (category id.SubjectCategory, principal id.Principal, agentID string, err error) {
	principal, err = e.ExtractPrincipal(subjectTokenClaims)
	if err != nil {
		return "", "", "", err
	}
	isAgent, err := e.IsAgentSubject(subjectTokenClaims)
	if err != nil {
		var exchangeErr *TokenExchangeError
		if errors.As(err, &exchangeErr) {
			return "", principal, "", exchangeErr.WithCause(errors.Join(ErrAgentSubjectDetection, exchangeErr.Unwrap()))
		}
		return "", principal, "", errors.Join(ErrAgentSubjectDetection, err)
	}
	category = id.SubjectCategoryHuman
	if isAgent {
		category = id.SubjectCategoryAgent
	}
	agentID, err = e.ExtractAgentID(subjectTokenClaims)
	if err != nil {
		return category, principal, "", err
	}
	return category, principal, agentID, nil
}

// ResolveHumanSubject resolves the human principal and agent ID a subject token speaks for, for
// callers that accept human subjects only, such as approval authentication. Agent-subject tokens
// are denied, so no caller can treat one as a human principal. The principal is returned whenever it was extracted, including on
// failure, so callers can still attribute the request.
func (e *CELEvaluator) ResolveHumanSubject(subjectTokenClaims map[string]interface{}) (principal id.Principal, agentID string, err error) {
	category, principal, agentID, err := e.ResolveSubject(subjectTokenClaims)
	if category == id.SubjectCategoryAgent {
		return principal, "", NewAccessDeniedError("agent-subject tokens have no human principal").
			WithDiagnostic(NewDiagnostic(StageIdentityResolution, DetailSubjectCategoryUnsupported)).
			WithCause(ErrAgentSubjectToken)
	}
	if err != nil {
		return principal, "", err
	}
	return principal, agentID, nil
}

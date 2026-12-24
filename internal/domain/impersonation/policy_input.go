package impersonation

import (
	"net/url"

	"github.com/agentic-identity-broker/agentic-identity-broker/internal/domain/policyenvelope"
	"github.com/agentic-identity-broker/agentic-identity-broker/internal/ports"
)

const policyInputType = "impersonation"

func buildPolicyInput(in policyInputs, publicURL *url.URL) (ports.PolicyInput, error) {
	envelope, err := policyenvelope.Build(in.http, publicURL)
	if err != nil {
		return nil, err
	}
	context := map[string]any{
		celClientAssertion:   orEmptyMap(in.clientClaims),
		celActorToken:        orEmptyMap(in.actorClaims),
		celSubjectToken:      orEmptyMap(in.subjectClaims),
		celSubjectUnverified: in.subjectUnverified,
		celRequest:           in.request,
		"subject_category":   string(in.subjectCategory),
	}
	if in.agent != nil {
		context["agent"] = in.agent.Map()
	}
	envelope["type"] = policyInputType
	envelope["context"] = context
	return ports.PolicyInput(envelope), nil
}

package tokenexchange

import (
	"testing"

	"github.com/agentic-identity-broker/agentic-identity-broker/internal/domain/policyenvelope"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestCELDefaultResolverIgnoresOPAEnvelopeAndPreservesOutcomes(t *testing.T) {
	for _, tc := range []struct {
		name, expression string
		missingGrant     bool
		detail           FailureDetail
	}{
		{name: "permit", expression: "true"},
		{name: "consent denial", expression: "true", missingGrant: true, detail: DetailGrantMissing},
		{name: "caller denial before missing grant", expression: "false", missingGrant: true, detail: DetailClientPolicyDenied},
		{name: "caller fault before missing grant", expression: "client_assertion.absent == true", missingGrant: true, detail: DetailCELEvaluationFailed},
	} {
		t.Run(tc.name, func(t *testing.T) {
			f := newEvaluationFixture(t)
			f.celExpr = tc.expression
			if tc.missingGrant {
				f.grantRepo.grant = nil
			}
			svc := f.newService(t)
			assert.Nil(t, svc.resolver.callerPolicy, "the default journey needs no explicit OPA policy or source")
			req := resolverRequest(t, f)
			req.HTTP = policyenvelope.RequestAttributes{RawQuery: "secret=%invalid", ContentType: "application/json", Form: map[string][]string{"subject_token": {"excluded"}}}
			resolved, err := svc.resolver.Resolve(t.Context(), req)
			assert.Zero(t, f.canonical.calls, "ordinary CEL resolution does not eagerly project a Grant Context")
			if tc.detail == "" {
				require.NoError(t, err)
				require.NotNil(t, resolved)
				assert.Nil(t, resolved.GrantContext)
				assert.Equal(t, PolicyDecisionRecord{Engine: "cel"}, resolved.PolicyDecision)
				decision := svc.Evaluate(t.Context(), f.request(t), req.ClientAssertion)
				require.Equal(t, DecisionPermit, decision.Kind)
				assert.Equal(t, 1, f.canonical.calls, "CEL evaluation alone projects canonical IDs lazily")
				return
			}
			var exchangeErr *TokenExchangeError
			require.ErrorAs(t, err, &exchangeErr)
			assert.Equal(t, tc.detail, exchangeErr.Diagnostic().Detail())
			if tc.detail == DetailClientPolicyDenied || tc.detail == DetailCELEvaluationFailed {
				assert.Zero(t, f.grantRepo.findByPrincipalAndAgentCalls)
			}
		})
	}
}

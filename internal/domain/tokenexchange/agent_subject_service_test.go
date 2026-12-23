package tokenexchange

import (
	"context"
	"testing"
	"time"

	"github.com/stretchr/testify/require"

	"github.com/agentic-identity-broker/agentic-identity-broker/internal/domain/id"
	"github.com/agentic-identity-broker/agentic-identity-broker/internal/domain/security"
)

// TestExchangeAgentSubjectIsolation: a detected agent subject never reaches human state, also
// with same-text human state, and a detection failure stays a terminal server error.
func TestExchangeAgentSubjectIsolation(t *testing.T) {
	for _, tc := range []struct {
		name, issuer, expression string
		wantDetail               FailureDetail
		wantCode                 string
	}{
		{"broker agent", "https://broker.example.com", "", DetailCELEvaluationFailed, "server_error"},
		{"external equal-claim token", "https://issuer.example.com", "", DetailCELEvaluationFailed, "server_error"},
		{"compliant replacement", "https://issuer.example.com", "(has(subject_token.sub) && has(subject_token.agent_id) && subject_token.sub == subject_token.agent_id) || subject_token.kind == 'machine'", DetailCELEvaluationFailed, "server_error"},
		{"dynamic detector failure", "https://broker.example.com", "subject_token.sub", DetailCELConfiguration, "server_error"},
		{"evaluation failure", "https://broker.example.com", "subject_token.sub == subject_token.missing", DetailCELEvaluationFailed, "server_error"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			svc, req, grants, sessions := observationFixture(t)
			key, keyset := generateTestRSAKeySet(t)
			var err error
			svc.jwtValidator, err = NewJWTValidator(&MockJWKSProvider{keySet: keyset}, tc.issuer, "broker", 0)
			require.NoError(t, err)
			svc.celEvaluator, err = NewCELEvaluator(CELEvaluatorConfig{
				AgentSubjectExpression: tc.expression, AgentIDExpression: "subject_token.no_agent_id", AuthorizationExpression: "subject_token.no_policy == true",
			})
			require.NoError(t, err)
			principal := id.NewPrincipal(grants.grant.AgentID.String())
			grants.grant.Principal = principal
			sessions.session.Principal = principal
			humanGrant := grants.grant.Copy()
			humanSession := *sessions.session
			// These dependencies must remain unreachable even with same-text human state.
			svc.providerService, svc.agentRepository = nil, nil
			claims := map[string]interface{}{"iss": tc.issuer, "aud": "broker", "sub": principal.String(), "agent_id": principal.String(), "iat": time.Now().Unix(), "exp": time.Now().Add(time.Hour).Unix()}
			req.SubjectToken = signServiceTestJWT(t, key, claims)
			claims["sub"] = "gateway"
			req.ClientAssertion = signServiceTestJWT(t, key, claims)
			holder := security.NewCaptureHolder(security.TransportCapture{})
			response, err := svc.Exchange(security.WithCaptureHolder(context.Background(), holder), req)
			require.Nil(t, response)
			var exchangeErr *TokenExchangeError
			require.ErrorAs(t, err, &exchangeErr)
			require.Equal(t, tc.wantCode, exchangeErr.Code())
			require.Equal(t, tc.wantDetail, exchangeErr.Diagnostic().Detail())
			require.Empty(t, exchangeErr.ErrorURI())
			require.Zero(t, grants.findByPrincipalAndAgentCalls)
			require.Zero(t, sessions.findByPrincipalAndServiceCalls)
			capture, ok := holder.Finalized()
			require.True(t, ok)
			if tc.name == "evaluation failure" || tc.name == "dynamic detector failure" {
				require.Equal(t, principal, capture.Actor, "an unclassified subject keeps today's attribution")
			} else {
				require.Equal(t, id.NewPrincipal(security.AnonymousActor), capture.Actor, "an agent subject never becomes the actor")
			}
			require.Equal(t, humanGrant, grants.grant)
			require.Equal(t, humanSession, *sessions.session)
			require.Equal(t, "gateway", capture.CallingPeer)
		})
	}
}

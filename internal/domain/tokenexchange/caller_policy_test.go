package tokenexchange

import (
	"context"
	"testing"

	"github.com/agentic-identity-broker/agentic-identity-broker/internal/domain/model"
	"github.com/agentic-identity-broker/agentic-identity-broker/internal/domain/policyenvelope"
	"github.com/agentic-identity-broker/agentic-identity-broker/internal/domain/storage"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestCELCallerPolicyCompatibility(t *testing.T) {
	t.Parallel()
	for _, tc := range []struct {
		name, expression, code string
		detail                 FailureDetail
	}{
		{name: "allow", expression: "true"},
		{name: "deny", expression: "false", code: "access_denied", detail: DetailClientPolicyDenied},
		{name: "evaluation failure", expression: "client_assertion.missing == 'value'", code: "server_error", detail: DetailCELEvaluationFailed},
		{name: "claim types and request", expression: "client_assertion.level == 3 && subject_token.groups == ['staff'] && request.resource == 'https://api.example.com' && request.grant_type == 'urn:ietf:params:oauth:grant-type:token-exchange' && request.scope == 'read' && request.principal == 'human' && request.agent_id == 'agent'"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			cfg := validTokenExchangeConfig(t)
			cfg.AuthorizationExpression = tc.expression
			evaluator, err := NewCELEvaluator(cfg)
			require.NoError(t, err)
			policy := NewCELCallerPolicy(evaluator)
			assert.Equal(t, "cel", policy.Engine())
			assert.False(t, policy.PostResolution())
			for _, kind := range []struct{ typ, operation string }{
				{"token_exchange", "exchange"}, {"token_exchange", "evaluation"}, {"tool_approval", "create"}, {"tool_approval", "sync"},
			} {
				in := CallerPolicyInput{
					Type: kind.typ, Operation: kind.operation,
					ClientClaims: map[string]any{"level": int64(3)}, SubjectClaims: map[string]any{"groups": []string{"staff"}},
					Request: CELRequestContext{Resource: "https://api.example.com", GrantType: TokenExchangeGrantType, Scope: "read", Principal: "human", AgentID: "agent"},
					HTTP:    policyenvelope.RequestAttributes{RawQuery: "%invalid", Headers: map[string][]string{"Authorization": {"excluded"}}},
					Service: &model.ThirdpartyOAuth2ProviderEntity{}, Agent: &storage.Agent{}, GrantContext: &GrantContext{},
				}
				_, wantErr := evaluator.AuthorizePrivilegedClient(in.ClientClaims, in.SubjectClaims, in.Request)
				record, gotErr := policy.Authorize(context.Background(), in)
				assert.Equal(t, PolicyDecisionRecord{Engine: "cel"}, record)
				if tc.code == "" {
					require.NoError(t, wantErr)
					require.NoError(t, gotErr)
				} else {
					var got, want *TokenExchangeError
					require.ErrorAs(t, wantErr, &want)
					require.ErrorAs(t, gotErr, &got)
					assert.Equal(t, tc.code, got.Code())
					assert.Equal(t, StageClientAuthorization, got.Diagnostic().Stage())
					assert.Equal(t, tc.detail, got.Diagnostic().Detail())
					assert.Equal(t, want.Description(), got.Description())
					assert.Equal(t, want.HTTPStatus(), got.HTTPStatus())
				}
			}
		})
	}
}

package tokenexchange

import (
	"context"
	"errors"
	"testing"

	"github.com/agentic-identity-broker/agentic-identity-broker/internal/domain/model"
	"github.com/agentic-identity-broker/agentic-identity-broker/internal/domain/policyenvelope"
	"github.com/agentic-identity-broker/agentic-identity-broker/internal/domain/storage"
	"github.com/agentic-identity-broker/agentic-identity-broker/internal/ports"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// opaOnlyPolicy is the caller policy of type "opa" with the given stage.
func opaOnlyPolicy(t *testing.T, stage CallerPolicyStage) *CallerPolicy {
	t.Helper()
	policy, err := NewCallerPolicy(ports.AuthorizationConfig{Type: ports.AuthorizationTypeOPA}, nil, stage)
	require.NoError(t, err)
	return policy
}

func TestNewCallerPolicyMapsTypeToStages(t *testing.T) {
	cel, opa := NewCELCallerPolicy(nil), CallerPolicyStage(unwiredOPACallerPolicy{})
	for _, tc := range []struct {
		name     string
		typ      string
		cel, opa CallerPolicyStage
		valid    bool
	}{
		{"default", "", cel, nil, true},
		{"cel", "cel", cel, nil, true},
		{"opa", "opa", nil, opa, true},
		{"cel without its stage", "cel", nil, nil, false},
		{"cel with a surplus stage", "cel", cel, opa, false},
		{"opa without its stage", "opa", nil, nil, false},
		{"opa with a surplus stage", "opa", cel, opa, false},
		{"cel+opa", "cel+opa", cel, opa, true},
		{"cel+opa without the CEL stage", "cel+opa", nil, opa, false},
		{"cel+opa without the OPA stage", "cel+opa", cel, nil, false},
		{"cel+opa without stages", "cel+opa", nil, nil, false},
		{"unknown type", "opa+cel", nil, nil, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			policy, err := NewCallerPolicy(ports.AuthorizationConfig{Type: tc.typ}, tc.cel, tc.opa)
			if !tc.valid {
				require.Error(t, err)
				assert.Nil(t, policy)
				return
			}
			require.NoError(t, err)
			assert.Equal(t, tc.cel, policy.beforeResolution)
			assert.Equal(t, tc.opa, policy.afterResolution)
		})
	}
}

type stageDouble struct {
	record PolicyDecisionRecord
	err    error
	onRun  func()
}

func (s stageDouble) Authorize(context.Context, CallerPolicyInput) (PolicyDecisionRecord, error) {
	s.onRun()
	return s.record, s.err
}

func TestCombinedCallerPolicyStageOrder(t *testing.T) {
	celErr, opaErr := errors.New("cel stopped"), errors.New("opa stopped")
	celRecord := PolicyDecisionRecord{Engine: "cel"}
	opaRecord := PolicyDecisionRecord{Engine: "opa", PolicyLabel: "governance", PolicyAdmissionID: "one"}
	for _, tc := range []struct {
		name             string
		celErr, opaErr   error
		want             error
		record           PolicyDecisionRecord
		order            []string
		beforeResolution error
	}{
		{name: "both allow", record: opaRecord, order: []string{"cel", "opa"}},
		{name: "cel stops", celErr: celErr, want: celErr, beforeResolution: celErr, record: celRecord, order: []string{"cel"}},
		{name: "cel stops before an opa error", celErr: celErr, opaErr: opaErr, want: celErr, beforeResolution: celErr, record: celRecord, order: []string{"cel"}},
		{name: "opa stops", opaErr: opaErr, want: opaErr, record: opaRecord, order: []string{"cel", "opa"}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			var order []string
			policy, err := NewCallerPolicy(ports.AuthorizationConfig{Type: ports.AuthorizationTypeCELOPA},
				stageDouble{record: celRecord, err: tc.celErr, onRun: func() { order = append(order, "cel") }},
				stageDouble{record: opaRecord, err: tc.opaErr, onRun: func() { order = append(order, "opa") }})
			require.NoError(t, err)

			record, err := policy.Authorize(t.Context(), CallerPolicyInput{})
			require.ErrorIs(t, err, tc.want)
			assert.Equal(t, tc.record, record)
			assert.Equal(t, tc.order, order)

			order = nil
			record, err = policy.authorizeBeforeResolution(t.Context(), CallerPolicyInput{})
			require.ErrorIs(t, err, tc.beforeResolution)
			assert.Equal(t, celRecord, record)
			assert.Equal(t, []string{"cel"}, order, "only the CEL stage runs before resolution")
		})
	}
}

func TestCallerPolicyWithoutStagesFailsClosed(t *testing.T) {
	record, err := (&CallerPolicy{}).Authorize(t.Context(), CallerPolicyInput{})
	tokenErr := assertOriginDiagnostic(t, err, "server_error", OutcomeInfrastructureError, StageClientAuthorization, DetailOPAEvaluationFailed)
	assert.Equal(t, "caller policy is unavailable", tokenErr.Description())
	assert.Equal(t, PolicyDecisionRecord{}, record)
}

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

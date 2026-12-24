package tokenexchange

import (
	"context"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/agentic-identity-broker/agentic-identity-broker/internal/ports"
)

type faultRevision struct {
	callerRevision
	evaluate func(context.Context, string, ports.PolicyInput) (ports.PolicyAction, error)
}

func (r *faultRevision) Evaluate(ctx context.Context, name string, input ports.PolicyInput) (ports.PolicyAction, error) {
	r.calls++
	r.inputs = append(r.inputs, input)
	return r.evaluate(ctx, name, input)
}

func TestOPACallerPolicyPinnedRevisionFaults(t *testing.T) {
	for _, tc := range []struct {
		name   string
		action ports.PolicyAction
		fault  error
		detail FailureDetail
	}{
		{"undefined decision", "", ports.ErrPolicyDecisionInvalid, DetailOPADecisionInvalid},
		{"malformed action", "approval_required", nil, DetailOPADecisionInvalid},
		{"evaluation failure", "", ports.ErrPolicyEvaluationFailed, DetailOPAEvaluationFailed},
		{"strict builtin failure", ports.PolicyAllow, ports.ErrPolicyEvaluationFailed, DetailOPAEvaluationFailed},
		{"deadline", "", context.DeadlineExceeded, DetailOPAEvaluationFailed},
	} {
		t.Run(tc.name, func(t *testing.T) {
			replacement := &callerRevision{action: ports.PolicyAllow, label: "new", admission: "new-admission"}
			source := &callerSource{}
			rev := &faultRevision{callerRevision: callerRevision{label: "pinned", admission: "pinned-admission"}}
			rev.evaluate = func(_ context.Context, name string, _ ports.PolicyInput) (ports.PolicyAction, error) {
				assert.Equal(t, "token_exchange", name)
				source.replace(replacement)
				return tc.action, tc.fault
			}
			source.replace(rev)
			policy := &opaCallerPolicy{source: source}

			record, err := policy.Authorize(t.Context(), projectionInput())

			var exchangeErr *TokenExchangeError
			require.ErrorAs(t, err, &exchangeErr)
			assert.Equal(t, "server_error", exchangeErr.Code())
			assert.Equal(t, 500, exchangeErr.HTTPStatus())
			assert.Equal(t, StageClientAuthorization, exchangeErr.Diagnostic().Stage())
			assert.Equal(t, tc.detail, exchangeErr.Diagnostic().Detail())
			assert.Empty(t, exchangeErr.ErrorURI())
			assert.Empty(t, exchangeErr.Scope())
			assert.Equal(t, PolicyDecisionRecord{Engine: "opa", PolicyLabel: "pinned", PolicyAdmissionID: "pinned-admission"}, record)
			assert.Equal(t, 1, source.currents)
			assert.Equal(t, 1, rev.calls)
			assert.Zero(t, replacement.calls, "a fault must not retry against a newly allowing revision")
		})
	}
}

func TestOPACallerPolicyRequestDeadlineAndCancellation(t *testing.T) {
	for _, mode := range []string{"deadline", "canceled allow", "canceled deny", "canceled invalid"} {
		t.Run(mode, func(t *testing.T) {
			ctx, cancel := context.WithCancel(t.Context())
			defer cancel()
			if mode == "deadline" {
				var deadlineCancel context.CancelFunc
				ctx, deadlineCancel = context.WithTimeout(ctx, 20*time.Millisecond)
				defer deadlineCancel()
			}
			rev := &faultRevision{callerRevision: callerRevision{label: "pinned", admission: "one"}}
			rev.evaluate = func(evalCtx context.Context, _ string, _ ports.PolicyInput) (ports.PolicyAction, error) {
				assert.Same(t, ctx, evalCtx, "the pinned revision receives the caller's deadline and cancellation")
				if mode == "deadline" {
					_, hasDeadline := evalCtx.Deadline()
					require.True(t, hasDeadline)
					<-evalCtx.Done()
				} else {
					cancel()
				}
				switch mode {
				case "canceled deny":
					return ports.PolicyDeny, nil
				case "canceled invalid":
					return "", ports.ErrPolicyDecisionInvalid
				default:
					return ports.PolicyAllow, nil
				}
			}
			source := &callerSource{revision: rev}
			policy := &opaCallerPolicy{source: source}

			_, err := policy.Authorize(ctx, projectionInput())

			var exchangeErr *TokenExchangeError
			require.ErrorAs(t, err, &exchangeErr)
			require.ErrorIs(t, err, ctx.Err())
			assert.Equal(t, "server_error", exchangeErr.Code())
			assert.Equal(t, DetailOPAEvaluationFailed, exchangeErr.Diagnostic().Detail())
			assert.Empty(t, exchangeErr.ErrorURI())
			assert.Equal(t, 1, rev.calls)
			assert.Equal(t, 1, source.currents)
		})
	}
}

func TestUnwiredCombinedCallerPolicyFailsClosedAfterCEL(t *testing.T) {
	for _, tc := range []struct {
		name, expression, code string
		detail                 FailureDetail
		engine                 string
	}{
		{"CEL allows", "true", "server_error", DetailOPAEvaluationFailed, "opa"},
		{"CEL denies", "false", "access_denied", DetailClientPolicyDenied, "cel"},
		{"CEL fault", "client_assertion.missing == 'value'", "server_error", DetailCELEvaluationFailed, "cel"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			f := newExchangeFixture(t, exchangeFixtureConfig{sessionRepo: &MockSessionRepository{}, refreshRepo: &MockSessionRepository{}})
			cfg := validTokenExchangeConfig(t)
			cfg.AuthorizationExpression = tc.expression
			evaluator, err := NewCELEvaluator(cfg)
			require.NoError(t, err)
			f.svc.celEvaluator = evaluator
			f.svc.config = &ports.TokenExchangeConfig{Authorization: ports.AuthorizationConfig{
				Type: ports.AuthorizationTypeCELOPA,
				CEL:  ports.CELAuthorizationConfig{Expression: tc.expression},
				OPA:  ports.TokenExchangeOPAConfig{Policy: ports.OPAPolicyLocation{Path: "/policy/bundle"}},
			}}
			f.svc.callerPolicy = nil

			response, err := f.svc.Exchange(t.Context(), f.req)

			assert.Nil(t, response)
			var exchangeErr *TokenExchangeError
			require.ErrorAs(t, err, &exchangeErr)
			assert.Equal(t, tc.code, exchangeErr.Code())
			assert.Equal(t, StageClientAuthorization, exchangeErr.Diagnostic().Stage())
			assert.Equal(t, tc.detail, exchangeErr.Diagnostic().Detail())
			assert.Equal(t, PolicyDecisionRecord{Engine: tc.engine}, exchangeErr.PolicyDecision())
		})
	}
}

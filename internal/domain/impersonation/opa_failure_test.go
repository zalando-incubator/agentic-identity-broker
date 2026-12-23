package impersonation

import (
	"context"
	"fmt"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/agentic-identity-broker/agentic-identity-broker/internal/domain/tokenexchange"
	"github.com/agentic-identity-broker/agentic-identity-broker/internal/ports"
)

func TestOPAFailuresAreTerminalWithoutFallthrough(t *testing.T) {
	for name, tc := range map[string]struct {
		err    error
		detail tokenexchange.FailureDetail
	}{
		"invalid decision":  {fmt.Errorf("undefined: %w", ports.ErrPolicyDecisionInvalid), tokenexchange.DetailOPADecisionInvalid},
		"evaluation failed": {fmt.Errorf("timeout: %w", ports.ErrPolicyEvaluationFailed), tokenexchange.DetailOPAEvaluationFailed},
	} {
		t.Run(name, func(t *testing.T) {
			h := newOPAHarness(t)
			h.source.set(decidingRevision("bundle=r1", func(string) (ports.PolicyAction, error) { return "", tc.err }))
			svc := h.mustService(opaRule("governed"), celRule("permissive", "true"))
			outcome, err := svc.Impersonate(context.Background(), h.request(h.signed("alice@example.com", nil)), h.target)
			exchangeErr := exchangeError(t, err)
			assert.Equal(t, "server_error", exchangeErr.Code())
			assert.Equal(t, "authorization evaluation failed", exchangeErr.Description())
			assert.Equal(t, tc.detail, exchangeErr.Diagnostic().Detail())
			assert.Equal(t, tokenexchange.StageClientAuthorization, exchangeErr.Diagnostic().Stage())
			assert.Equal(t, "governed", outcome.Audit.SelectedRule)
			assert.False(t, h.issuer.called, "the permissive later rule never runs")
			assert.Zero(t, h.verifier.calls)
		})
	}
}

func TestOPACallerCancellationIsTerminal(t *testing.T) {
	h := newOPAHarness(t)
	ctx, cancel := context.WithCancel(context.Background())
	h.source.set(decidingRevision("bundle=r1", func(string) (ports.PolicyAction, error) {
		cancel()
		return "", fmt.Errorf("canceled: %w: %w", ports.ErrPolicyEvaluationFailed, context.Canceled)
	}))
	svc := h.mustService(opaRule("governed"), celRule("permissive", "true"))
	_, err := svc.Impersonate(ctx, h.request(h.signed("alice@example.com", nil)), h.target)
	exchangeErr := exchangeError(t, err)
	require.Equal(t, "server_error", exchangeErr.Code())
	assert.Equal(t, tokenexchange.DetailCallerCanceled, exchangeErr.Diagnostic().Detail())
	assert.False(t, h.issuer.called)
}

func TestOPAFailureCarriesNoPolicyOrClaimText(t *testing.T) {
	const marker = "SYNTHETIC-POLICY-TEXT"
	h := newOPAHarness(t)
	h.source.set(decidingRevision("bundle=r1", func(string) (ports.PolicyAction, error) {
		return "", fmt.Errorf("%s: %w", marker, ports.ErrPolicyDecisionInvalid)
	}))
	svc := h.mustService(opaRule("governed"))
	_, err := svc.Impersonate(context.Background(), h.request(h.signed("alice@example.com", map[string]any{"email": marker})), h.target)
	exchangeErr := exchangeError(t, err)
	assert.NotContains(t, exchangeErr.Description(), marker)
}

func TestOPAMalformedQueryIsInvalidRequestWithoutFallthrough(t *testing.T) {
	h := newOPAHarness(t)
	rev := decidingRevision("bundle=r1", func(string) (ports.PolicyAction, error) {
		return ports.PolicyAllow, nil
	})
	h.source.set(rev)
	svc := h.mustService(opaRule("governed"), celRule("permissive", "true"))
	req := h.request(h.signed("alice@example.com", nil))
	req.HTTP.RawQuery = "blocked=1&bad=%zz"
	outcome, err := svc.Impersonate(context.Background(), req, h.target)
	exchangeErr := exchangeError(t, err)
	assert.Equal(t, "invalid_request", exchangeErr.Code())
	assert.Equal(t, tokenexchange.DetailRequestMalformed, exchangeErr.Diagnostic().Detail())
	assert.Equal(t, "governed", outcome.Audit.SelectedRule)
	assert.Zero(t, rev.evaluations("governed"), "a policy never sees a query with values dropped")
	assert.False(t, h.issuer.called, "the permissive later rule never runs")
}

func TestCombinedRuleFaultsAreTerminalAndAudited(t *testing.T) {
	const slow = `[1,2,3,4,5,6,7,8,9,10,11,12,13,14,15,16,17,18,19,20].all(a, [1,2,3,4,5,6,7,8,9,10,11,12,13,14,15,16,17,18,19,20].all(b,
		[1,2,3,4,5,6,7,8,9,10,11,12,13,14,15,16,17,18,19,20].all(c, [1,2,3,4,5,6,7,8,9,10,11,12,13,14,15,16,17,18,19,20].all(d,
		[1,2,3,4,5,6,7,8,9,10,11,12,13,14,15,16,17,18,19,20].all(e, a + b + c + d + e > 0)))))`
	for name, tc := range map[string]struct {
		expression, query, code, engine string
		err                             error
		detail                          tokenexchange.FailureDetail
		evaluations                     int
	}{
		"CEL runtime error":     {expression: `client_assertion.missing == "value"`, code: "server_error", engine: "cel", detail: tokenexchange.DetailCELEvaluationFailed},
		"CEL timeout":           {expression: slow, code: "server_error", engine: "cel", detail: tokenexchange.DetailCELEvaluationFailed},
		"OPA undefined":         {expression: "true", err: fmt.Errorf("undefined: %w", ports.ErrPolicyDecisionInvalid), code: "server_error", engine: "opa", detail: tokenexchange.DetailOPADecisionInvalid, evaluations: 1},
		"OPA evaluation failed": {expression: "true", err: ports.ErrPolicyEvaluationFailed, code: "server_error", engine: "opa", detail: tokenexchange.DetailOPAEvaluationFailed, evaluations: 1},
		"OPA timeout":           {expression: "true", err: fmt.Errorf("%w: %w", ports.ErrPolicyEvaluationFailed, context.DeadlineExceeded), code: "server_error", engine: "opa", detail: tokenexchange.DetailOPAEvaluationFailed, evaluations: 1},
		"malformed query":       {expression: "true", query: "bad=%zz", code: "invalid_request", engine: "opa", detail: tokenexchange.DetailRequestMalformed},
	} {
		t.Run(name, func(t *testing.T) {
			h := newOPAHarness(t)
			rev := decidingRevision("bundle=r1", func(string) (ports.PolicyAction, error) { return "", tc.err })
			h.source.set(rev)
			rule := combinedRule("governed", tc.expression)
			if name == "CEL timeout" {
				rule.Authorization.CEL.EvaluationTimeout = 10 * time.Millisecond
			}
			svc := h.mustService(rule, celRule("permissive", "true"))
			req := h.request(h.signed("alice@example.com", nil))
			req.HTTP.RawQuery = tc.query
			outcome, err := svc.Impersonate(context.Background(), req, h.target)
			got := exchangeError(t, err)
			assert.Equal(t, tc.code, got.Code())
			assert.Equal(t, tc.detail, got.Diagnostic().Detail())
			assert.Equal(t, "governed", outcome.Audit.SelectedRule)
			assert.Equal(t, tc.engine, outcome.Audit.AuthorizationEngine)
			assert.Equal(t, tc.evaluations, rev.evaluations("governed"))
			if tc.engine == "opa" {
				assert.Equal(t, "bundle=r1", outcome.Audit.PolicyLabel)
				assert.Equal(t, "bundle=r1-id", outcome.Audit.PolicyAdmissionID)
			} else {
				assert.Empty(t, outcome.Audit.PolicyLabel)
				assert.Empty(t, outcome.Audit.PolicyAdmissionID)
			}
			assert.False(t, h.issuer.called, "the permissive later rule never runs")
		})
	}
}

func TestCombinedRulesWithoutMatchRecordTheFirstRuleWithTheReturnedCode(t *testing.T) {
	deny := func(string) (ports.PolicyAction, error) { return ports.PolicyDeny, nil }
	for name, tc := range map[string]struct {
		rules               []ports.ImpersonationRuleConfig
		rule, engine, label string
	}{
		"CEL rejection first": {[]ports.ImpersonationRuleConfig{combinedRule("first", "false"), combinedRule("second", "true")}, "first", "cel", ""},
		"OPA denial first":    {[]ports.ImpersonationRuleConfig{combinedRule("first", "true"), combinedRule("second", "false")}, "first", "opa", "bundle=r1"},
	} {
		t.Run(name, func(t *testing.T) {
			h := newOPAHarness(t)
			h.source.set(decidingRevision("bundle=r1", deny))
			outcome, err := h.mustService(tc.rules...).Impersonate(context.Background(), h.request(h.signed("alice@example.com", nil)), h.target)
			assert.Equal(t, "access_denied", exchangeError(t, err).Code())
			assert.Equal(t, tc.rule, outcome.Audit.SelectedRule)
			assert.Equal(t, tc.engine, outcome.Audit.AuthorizationEngine)
			assert.Equal(t, tc.label, outcome.Audit.PolicyLabel)
		})
	}
}

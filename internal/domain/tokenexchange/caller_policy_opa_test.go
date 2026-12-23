package tokenexchange

import (
	"context"
	"errors"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/agentic-identity-broker/agentic-identity-broker/internal/ports"
)

func TestOPACallerPolicyOutcomes(t *testing.T) {
	for _, tc := range []struct {
		name   string
		action ports.PolicyAction
		err    error
		code   string
		detail FailureDetail
	}{
		{name: "allow", action: ports.PolicyAllow},
		{name: "deny", action: ports.PolicyDeny, code: "access_denied", detail: DetailClientPolicyDenied},
		{name: "invalid", err: ports.ErrPolicyDecisionInvalid, code: "server_error", detail: DetailOPADecisionInvalid},
		{name: "failure", err: ports.ErrPolicyEvaluationFailed, code: "server_error", detail: DetailOPAEvaluationFailed},
		{name: "cancelled", err: context.Canceled, code: "server_error", detail: DetailOPAEvaluationFailed},
		{name: "deadline", err: context.DeadlineExceeded, code: "server_error", detail: DetailOPAEvaluationFailed},
		{name: "unknown action", action: "approval_required", code: "server_error", detail: DetailOPADecisionInvalid},
		{name: "unexpected error", err: errors.New("sensitive upstream material"), code: "server_error", detail: DetailOPAEvaluationFailed},
	} {
		t.Run(tc.name, func(t *testing.T) {
			rev := &callerRevision{label: "label", admission: "admitted", action: tc.action, err: tc.err}
			source := &callerSource{revision: rev}
			policy := &opaCallerPolicy{source: source}
			record, err := policy.Authorize(t.Context(), projectionInput())
			assert.Equal(t, PolicyDecisionRecord{Engine: "opa", PolicyLabel: "label", PolicyAdmissionID: "admitted"}, record)
			assert.Equal(t, 1, source.currents)
			assert.Equal(t, 1, rev.calls)
			if tc.code == "" {
				require.NoError(t, err)
				return
			}
			var te *TokenExchangeError
			require.ErrorAs(t, err, &te)
			assert.Equal(t, tc.code, te.Code())
			assert.Equal(t, tc.detail, te.Diagnostic().Detail())
			assert.Equal(t, StageClientAuthorization, te.Diagnostic().Stage())
			assert.Empty(t, te.ErrorURI())
			assert.Empty(t, te.Scope())
			assert.NotContains(t, te.Error(), "sensitive")
			if tc.err != nil {
				assert.ErrorIs(t, err, tc.err)
			}
		})
	}
	t.Run("no admitted revision", func(t *testing.T) {
		source := &callerSource{}
		p := &opaCallerPolicy{source: source}
		_, err := p.Authorize(t.Context(), projectionInput())
		var te *TokenExchangeError
		require.ErrorAs(t, err, &te)
		assert.Equal(t, DetailOPAEvaluationFailed, te.Diagnostic().Detail())
		assert.Equal(t, 1, source.currents)
	})
	t.Run("malformed query before snapshot", func(t *testing.T) {
		source := &callerSource{}
		p := &opaCallerPolicy{source: source}
		in := projectionInput()
		in.HTTP.RawQuery = "%invalid"
		_, err := p.Authorize(t.Context(), in)
		var te *TokenExchangeError
		require.ErrorAs(t, err, &te)
		assert.Equal(t, "invalid_request", te.Code())
		assert.Zero(t, source.currents)
	})
}

func TestOPACallerPolicyFactoryAndLifecycle(t *testing.T) {
	cfg := ports.TokenExchangeOPAConfig{Policy: ports.OPAPolicyLocation{Path: t.TempDir()}}
	source := &callerSource{}
	var engine ports.OPAEngineConfig
	var refs []ports.PolicyDecisionRef
	var admission ports.PolicyAdmission
	calls := 0
	policy, err := NewOPACallerPolicy(cfg, func(c ports.OPAEngineConfig, r []ports.PolicyDecisionRef, a ports.PolicyAdmission) (ports.PolicySource, error) {
		calls++
		engine = c
		refs = r
		admission = a
		return source, nil
	}, "https://broker.example.com")
	require.NoError(t, err)
	require.Equal(t, 1, calls)
	assert.Equal(t, "opa", policy.Engine())
	assert.True(t, policy.PostResolution())
	assert.Equal(t, cfg.Policy, engine.Policy)
	assert.Equal(t, 30*time.Second, engine.StartupTimeout)
	assert.Equal(t, []ports.PolicyDecisionRef{{Name: "token_exchange", Package: "aib.broker.token_exchange", Decision: "result", EvaluationTimeout: 100 * time.Millisecond}}, refs)
	require.NotNil(t, admission)
	require.Error(t, admission(nil))
	require.Error(t, admission(map[string]bool{"unrelated": true}))
	require.NoError(t, admission(map[string]bool{"token_exchange": true}))
	assert.False(t, policy.Ready())
	source.replace(&callerRevision{action: ports.PolicyAllow})
	require.NoError(t, policy.AwaitReady(t.Context()))
	assert.True(t, policy.Ready())
	require.NoError(t, policy.Close(t.Context()))
	require.NoError(t, policy.Close(t.Context()))
	assert.Equal(t, 1, source.stops)
}

func TestOPACallerPolicyFactoryFailures(t *testing.T) {
	for _, tc := range []struct {
		name   string
		mutate func(*ports.TokenExchangeOPAConfig)
		url    string
	}{
		{name: "no source", mutate: func(c *ports.TokenExchangeOPAConfig) { c.Policy = ports.OPAPolicyLocation{} }},
		{name: "invalid decision", mutate: func(c *ports.TokenExchangeOPAConfig) { c.Decision = "data.result" }},
		{name: "invalid timeout", mutate: func(c *ports.TokenExchangeOPAConfig) { c.EvaluationTimeout = -time.Second }},
		{name: "invalid URL", url: "://invalid"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			cfg := ports.TokenExchangeOPAConfig{Policy: ports.OPAPolicyLocation{Path: t.TempDir()}}
			if tc.mutate != nil {
				tc.mutate(&cfg)
			}
			publicURL := tc.url
			if publicURL == "" {
				publicURL = "https://broker.example.com"
			}
			calls := 0
			_, err := NewOPACallerPolicy(cfg, func(ports.OPAEngineConfig, []ports.PolicyDecisionRef, ports.PolicyAdmission) (ports.PolicySource, error) {
				calls++
				return &callerSource{}, nil
			}, publicURL)
			require.Error(t, err)
			assert.Zero(t, calls)
		})
	}
	cfg := ports.TokenExchangeOPAConfig{Policy: ports.OPAPolicyLocation{Path: t.TempDir()}}
	_, err := NewOPACallerPolicy(cfg, nil, "https://broker.example.com")
	require.Error(t, err)
	cause := errors.New("factory failed")
	_, err = NewOPACallerPolicy(cfg, func(ports.OPAEngineConfig, []ports.PolicyDecisionRef, ports.PolicyAdmission) (ports.PolicySource, error) {
		return nil, cause
	}, "https://broker.example.com")
	require.ErrorIs(t, err, cause)
}

func TestOPACallerPolicyReadinessFailures(t *testing.T) {
	for _, tc := range []struct {
		name  string
		await func(context.Context) error
		cause error
		want  string
	}{
		{name: "no revision"},
		{name: "startup failure", await: func(context.Context) error {
			return &ports.PolicyNotReadyError{Reason: "missing_decision", Name: "token_exchange"}
		}, want: "token_exchange.authorization.opa.startup_timeout: no admissible policy revision within 30s"},
		{name: "caller cancelled", await: func(context.Context) error { return context.Canceled }, cause: context.Canceled},
	} {
		t.Run(tc.name, func(t *testing.T) {
			src := &callerSource{await: tc.await}
			p, err := NewOPACallerPolicy(ports.TokenExchangeOPAConfig{Policy: ports.OPAPolicyLocation{Path: t.TempDir()}}, func(ports.OPAEngineConfig, []ports.PolicyDecisionRef, ports.PolicyAdmission) (ports.PolicySource, error) {
				return src, nil
			}, "https://broker.example.com")
			require.NoError(t, err)
			err = p.AwaitReady(t.Context())
			require.Error(t, err)
			if tc.want != "" {
				assert.Contains(t, err.Error(), tc.want)
				var notReady *ports.PolicyNotReadyError
				require.ErrorAs(t, err, &notReady)
				assert.Equal(t, "missing_decision", notReady.Reason)
				assert.Equal(t, "token_exchange", notReady.Name)
			}
			if tc.cause != nil {
				require.ErrorIs(t, err, tc.cause)
			}
			assert.False(t, p.Ready())
			require.NoError(t, p.Close(t.Context()))
			assert.Equal(t, 1, src.stops)
		})
	}
}

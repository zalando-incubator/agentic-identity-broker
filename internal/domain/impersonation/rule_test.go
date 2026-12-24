package impersonation

import (
	"fmt"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/agentic-identity-broker/agentic-identity-broker/internal/domain/tokenexchange"
	"github.com/agentic-identity-broker/agentic-identity-broker/internal/ports"
	"github.com/agentic-identity-broker/agentic-identity-broker/tools/livingdoc/evidence"
)

func TestRuleSubjectCategories(t *testing.T) {
	for _, tc := range []struct {
		categories []string
		valid      bool
	}{
		{nil, true}, {[]string{"human"}, true}, {[]string{"agent"}, true},
		{[]string{"human", "agent"}, true}, {[]string{"agent", "human"}, true},
		{[]string{}, false}, {[]string{"machine"}, false}, {[]string{"Human"}, false},
		{[]string{"human", "human"}, false}, {[]string{"human", "agent", "human"}, false},
	} {
		t.Run(fmt.Sprint(tc.categories), func(t *testing.T) {
			cfg := testImpersonationConfig("categories").Rules[0]
			cfg.AllowedSubjectCategories = tc.categories
			err := validateRuleInvariants(cfg)
			if tc.valid {
				require.NoError(t, err)
			} else {
				require.ErrorContains(t, err, "allowed_subject_categories")
			}
		})
	}
}

func TestValidateRuleInvariantsAcceptsExactlyOneEngine(t *testing.T) {
	base := func() ports.ImpersonationRuleConfig { return opaRule("governed") }
	require.NoError(t, validateRuleInvariants(base()))

	for name, tc := range map[string]struct {
		mutate func(*ports.ImpersonationRuleConfig)
		want   string
	}{
		"unknown engine":   {func(r *ports.ImpersonationRuleConfig) { r.Authorization.Type = "rego" }, `authorization.type: must be "cel", "opa" or "cel+opa"`},
		"no engine":        {func(r *ports.ImpersonationRuleConfig) { r.Authorization.Type = "" }, `authorization.type: must be "cel", "opa" or "cel+opa"`},
		"CEL block on OPA": {func(r *ports.ImpersonationRuleConfig) { r.Authorization.CEL.Expression = "true" }, `authorization.cel: must be empty when authorization.type is "opa"`},
		"OPA block on CEL": {func(r *ports.ImpersonationRuleConfig) {
			r.Authorization = celRule("x", "true").Authorization
			r.Authorization.OPA.Package = "p"
		}, `authorization.opa: must be empty when authorization.type is "cel"`},
		"invalid package":      {func(r *ports.ImpersonationRuleConfig) { r.Authorization.OPA.Package = "company..x" }, "authorization.opa.package"},
		"invalid decision":     {func(r *ports.ImpersonationRuleConfig) { r.Authorization.OPA.Decision = "1st" }, "authorization.opa.decision"},
		"timeout out of range": {func(r *ports.ImpersonationRuleConfig) { r.Authorization.OPA.EvaluationTimeout = 6 * time.Second }, "authorization.opa.evaluation_timeout"},
	} {
		t.Run(name, func(t *testing.T) {
			rule := base()
			tc.mutate(&rule)
			assert.ErrorContains(t, validateRuleInvariants(rule), tc.want)
		})
	}
}

func TestValidateRuleInvariantsForCombinedRules(t *testing.T) {
	const expression = `client_assertion.sub == "private-value"`
	for name, tc := range map[string]struct {
		mutate func(*ports.ImpersonationAuthorizationConfig)
		want   string
	}{
		"valid":                 {func(*ports.ImpersonationAuthorizationConfig) {}, ""},
		"valid with OPA block":  {func(a *ports.ImpersonationAuthorizationConfig) { a.OPA.Package = "company.impersonation" }, ""},
		"CEL timeout minimum":   {func(a *ports.ImpersonationAuthorizationConfig) { a.CEL.EvaluationTimeout = 10 * time.Millisecond }, ""},
		"CEL timeout maximum":   {func(a *ports.ImpersonationAuthorizationConfig) { a.CEL.EvaluationTimeout = 5 * time.Second }, ""},
		"no CEL block":          {func(a *ports.ImpersonationAuthorizationConfig) { a.CEL = ports.CELAuthorizationConfig{} }, "authorization.cel.expression:"},
		"empty expression":      {func(a *ports.ImpersonationAuthorizationConfig) { a.CEL.Expression = "" }, "authorization.cel.expression:"},
		"whitespace expression": {func(a *ports.ImpersonationAuthorizationConfig) { a.CEL.Expression = " \t\n" }, "authorization.cel.expression:"},
		"CEL timeout too short": {func(a *ports.ImpersonationAuthorizationConfig) { a.CEL.EvaluationTimeout = time.Millisecond }, "authorization.cel.evaluation_timeout:"},
		"CEL timeout too long":  {func(a *ports.ImpersonationAuthorizationConfig) { a.CEL.EvaluationTimeout = 6 * time.Second }, "authorization.cel.evaluation_timeout:"},
		"invalid package":       {func(a *ports.ImpersonationAuthorizationConfig) { a.OPA.Package = "company..x" }, "authorization.opa.package:"},
		"invalid decision":      {func(a *ports.ImpersonationAuthorizationConfig) { a.OPA.Decision = "1st" }, "authorization.opa.decision:"},
		"OPA timeout too long":  {func(a *ports.ImpersonationAuthorizationConfig) { a.OPA.EvaluationTimeout = 6 * time.Second }, "authorization.opa.evaluation_timeout:"},
		"reversed type":         {func(a *ports.ImpersonationAuthorizationConfig) { a.Type = "opa+cel" }, `authorization.type: must be "cel", "opa" or "cel+opa"`},
	} {
		t.Run(name, func(t *testing.T) {
			rule := combinedRule("governed", expression)
			tc.mutate(&rule.Authorization)
			err := validateRuleInvariants(rule)
			if tc.want == "" {
				require.NoError(t, err)
				return
			}
			require.ErrorContains(t, err, tc.want)
			assert.NotContains(t, err.Error(), "private-value")
		})
	}

	_, err := newTestServiceWithPolicies(t, &ports.ImpersonationConfig{
		AudiencePrefix: "https://broker/impersonation", Rules: []ports.ImpersonationRuleConfig{combinedRule("governed", expression)},
	}, sourceFactory(newFakePolicySource()))
	require.ErrorContains(t, err, "oauth2_authorization_server.impersonation.opa")
}

func TestCompileCombinedRuleHasBothStages(t *testing.T) {
	jwks := func(ports.TrustedTokenIssuerConfig) (tokenexchange.JWKSProvider, error) {
		return stubJWKSProvider{}, nil
	}
	cfg := combinedRule("governed", `client_assertion.sub == "gw"`)
	cfg.Authorization.CEL.EvaluationTimeout = 250 * time.Millisecond
	cfg.Authorization.OPA.EvaluationTimeout = time.Second
	compiled, err := compileRule(cfg, jwks, time.Minute)
	require.NoError(t, err)
	require.NotNil(t, compiled.opa)
	assert.Equal(t, time.Second, compiled.opa.EvaluationTimeout)
	require.IsType(t, celOPAAuthorization{}, compiled.authorizationFor(nil, nil))
	for role, compiledRole := range compiled.roles {
		assert.Equal(t, 250*time.Millisecond, compiledRole.principal.timeout, "the CEL timeout limits the extraction of %s", role)
	}
	assert.Equal(t, 250*time.Millisecond, compiled.roles[ports.CredentialRoleSubject].email.timeout)

	cfg.Authorization.CEL.Expression = "client_assertion.sub =="
	_, err = compileRule(cfg, jwks, time.Minute)
	require.ErrorContains(t, err, "authorization")
}

func TestOPADecisionDefaultsApplyAtUse(t *testing.T) {
	assert.Equal(t, ports.PolicyDecisionRef{
		Name: "governed", Package: "aib.broker.impersonation", Decision: "result", EvaluationTimeout: 100 * time.Millisecond,
	}, opaDecisionRef(opaRule("governed")))

	rule := opaRule("governed")
	rule.Authorization.OPA = ports.ImpersonationRuleOPADecision{Package: "company.impersonation", Decision: "allow", EvaluationTimeout: time.Second}
	assert.Equal(t, ports.PolicyDecisionRef{
		Name: "governed", Package: "company.impersonation", Decision: "allow", EvaluationTimeout: time.Second,
	}, opaDecisionRef(rule))
}

func TestCompileRuleSkipsCELBindingChecksForOPARules(t *testing.T) {
	evidence.ForTest(t, "impersonation.opa.no-static-binding-checks")
	jwks := func(ports.TrustedTokenIssuerConfig) (tokenexchange.JWKSProvider, error) {
		return stubJWKSProvider{}, nil
	}
	compiled, err := compileRule(audienceAbsent(unverified(opaRule("governed")), "actor"), jwks, time.Minute)
	require.NoError(t, err, "OPA rules have no static reference or binding check")
	require.NotNil(t, compiled.opa)
	assert.Nil(t, compiled.authz)
	assert.True(t, compiled.authorizationFor(nil, nil).bindsSubjectField("sub"))
	assert.IsType(t, opaAuthorization{}, compiled.authorizationFor(nil, nil))
}

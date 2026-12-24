package impersonation

import (
	"context"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/agentic-identity-broker/agentic-identity-broker/internal/ports"
)

func TestMixedRulesFallThroughExplicitOPADenies(t *testing.T) {
	h := newOPAHarness(t)
	rev := decidingRevision("bundle=r1", func(rule string) (ports.PolicyAction, error) {
		return ports.PolicyDeny, nil
	})
	h.source.set(rev)
	svc := h.mustService(opaRule("first"), opaRule("second"), celRule("third", `client_assertion.sub == "gw"`))
	outcome, err := svc.Impersonate(context.Background(), h.request(h.signed("alice@example.com", nil)), h.target)
	require.NoError(t, err)
	assert.Equal(t, "third", outcome.Audit.SelectedRule)
	assert.Equal(t, "cel", outcome.Audit.AuthorizationEngine)
	assert.Equal(t, 1, rev.evaluations("first"))
	assert.Equal(t, 1, rev.evaluations("second"))
}

func TestMixedRulesUseOneRevisionPerRequest(t *testing.T) {
	h := newOPAHarness(t)
	first := decidingRevision("bundle=r1", func(rule string) (ports.PolicyAction, error) {
		if rule == "first" {
			return ports.PolicyDeny, nil
		}
		return ports.PolicyAllow, nil
	})
	second := decidingRevision("bundle=r2", func(string) (ports.PolicyAction, error) {
		return ports.PolicyDeny, nil
	})
	h.source.set(first)
	svc := h.mustService(opaRule("first"), opaRule("second"))
	h.source.afterGet = func() { h.source.afterGet = nil; h.source.set(second) }

	outcome, err := svc.Impersonate(context.Background(), h.request(h.signed("alice@example.com", nil)), h.target)
	require.NoError(t, err, "a swap during the request does not change later rules' revision")
	assert.Equal(t, "second", outcome.Audit.SelectedRule)
	assert.Equal(t, "bundle=r1", outcome.Audit.PolicyLabel)
	assert.Zero(t, second.evaluations("second"))

	outcome, err = svc.Impersonate(context.Background(), h.request(h.signed("alice@example.com", nil)), h.target)
	assert.Equal(t, "access_denied", exchangeError(t, err).Code(), "the next request reads the new revision")
	assert.Equal(t, "bundle=r2", outcome.Audit.PolicyLabel)
}

func TestMixedRulesKeepDelegationTerminal(t *testing.T) {
	h := newOPAHarness(t)
	h.verifier.status = ports.ConsentGrantMissing
	svc := h.mustService(opaRule("governed"), celRule("permissive", "true", "human", "agent"))
	_, err := svc.Impersonate(context.Background(), h.request(h.signed("alice@example.com", nil)), h.target)
	assert.Contains(t, exchangeError(t, err).ErrorURI(), "/agents/")
	assert.Equal(t, 1, h.verifier.calls, "delegation denial is never retried by a later rule")
}

func TestMixedRulesMatchCELOutcomes(t *testing.T) {
	for _, allow := range []bool{true, false} {
		h := newOPAHarness(t)
		h.source.set(decidingRevision("r", func(string) (ports.PolicyAction, error) {
			if allow {
				return ports.PolicyAllow, nil
			}
			return ports.PolicyDeny, nil
		}))
		expression := "false"
		if allow {
			expression = "true"
		}
		opaSvc := h.mustService(opaRule("rule"))
		celSvc := h.mustService(celRule("rule", expression))
		_, opaErr := opaSvc.Impersonate(context.Background(), h.request(h.signed("alice@example.com", nil)), h.target)
		_, celErr := celSvc.Impersonate(context.Background(), h.request(h.signed("alice@example.com", nil)), h.target)
		if allow {
			assert.NoError(t, opaErr)
			assert.NoError(t, celErr)
			continue
		}
		assert.Equal(t, exchangeError(t, celErr).Code(), exchangeError(t, opaErr).Code())
		assert.Equal(t, exchangeError(t, celErr).Diagnostic().Detail(), exchangeError(t, opaErr).Diagnostic().Detail())
	}
}

type combinedStage struct {
	name, expression string
	action           ports.PolicyAction
	err              error
}

var combinedStages = []combinedStage{
	{name: "allow", expression: "true", action: ports.PolicyAllow},
	{name: "deny", expression: "false", action: ports.PolicyDeny},
	{name: "fault", expression: `client_assertion.missing == "value"`, err: ports.ErrPolicyEvaluationFailed},
}

func TestCombinedRuleMatrix(t *testing.T) {
	for _, cel := range combinedStages {
		for _, opa := range combinedStages {
			for _, fallback := range []bool{false, true} {
				name := "cel " + cel.name + "/opa " + opa.name
				if fallback {
					name += "/later rule"
				}
				t.Run(name, func(t *testing.T) {
					h := newOPAHarness(t)
					rev := decidingRevision("bundle=r1", func(string) (ports.PolicyAction, error) { return opa.action, opa.err })
					h.source.set(rev)
					rules := []ports.ImpersonationRuleConfig{combinedRule("governed", cel.expression)}
					if fallback {
						rules = append(rules, celRule("permissive", "true"))
					}
					outcome, err := h.mustService(rules...).Impersonate(context.Background(), h.request(h.signed("alice@example.com", nil)), h.target)

					decided, engine, evaluations, label := cel.name, "cel", 0, ""
					if cel.name == "allow" {
						decided, engine, evaluations, label = opa.name, "opa", 1, "bundle=r1"
					}
					assert.Equal(t, evaluations, rev.evaluations("governed"))
					rule := "governed"
					switch {
					case decided == "fault":
						assert.Equal(t, "server_error", exchangeError(t, err).Code(), "a fault ends the request")
						assert.False(t, h.issuer.called)
					case decided == "deny" && fallback:
						require.NoError(t, err)
						rule, engine, label = "permissive", "cel", ""
					case decided == "deny":
						assert.Equal(t, "access_denied", exchangeError(t, err).Code())
						assert.False(t, h.issuer.called)
					default:
						require.NoError(t, err)
						assert.Equal(t, 1, h.verifier.calls, "delegation checks continue after both stages allow")
					}
					assert.Equal(t, rule, outcome.Audit.SelectedRule)
					assert.Equal(t, engine, outcome.Audit.AuthorizationEngine)
					assert.Equal(t, label, outcome.Audit.PolicyLabel)
				})
			}
		}
	}
}

func TestMixedEngineRulesShareOneRevision(t *testing.T) {
	h := newOPAHarness(t)
	first := decidingRevision("bundle=r1", func(rule string) (ports.PolicyAction, error) {
		if rule == "opa" {
			return ports.PolicyAllow, nil
		}
		return ports.PolicyDeny, nil
	})
	replacement := decidingRevision("bundle=r2", func(string) (ports.PolicyAction, error) { return ports.PolicyDeny, nil })
	h.source.set(first)
	svc := h.mustService(celRule("cel", "false"), combinedRule("rejected by cel", "false"), combinedRule("rejected by opa", "true"), opaRule("opa"))
	h.source.afterGet = func() { h.source.afterGet = nil; h.source.set(replacement) }
	outcome, err := svc.Impersonate(context.Background(), h.request(h.signed("alice@example.com", nil)), h.target)
	require.NoError(t, err)
	assert.Equal(t, "opa", outcome.Audit.SelectedRule)
	assert.Equal(t, "bundle=r1", outcome.Audit.PolicyLabel)
	assert.Zero(t, first.evaluations("rejected by cel"))
	assert.Equal(t, 1, first.evaluations("rejected by opa"))
	assert.Equal(t, 1, first.evaluations("opa"))
	assert.Empty(t, replacement.inputs)
	assert.Len(t, h.decisions, 3, "every rule with an OPA stage registers its decision")
}

func TestCombinedRuleWithoutRevisionFailsBeforeTheFirstRule(t *testing.T) {
	h := newOPAHarness(t)
	svc := h.mustService(celRule("permissive", "true"), combinedRule("governed", "true"))
	h.source.current.Store(nil)
	outcome, err := svc.Impersonate(context.Background(), h.request(h.signed("alice@example.com", nil)), h.target)
	assert.Equal(t, "server_error", exchangeError(t, err).Code())
	assert.Empty(t, outcome.Audit.SelectedRule)
	assert.False(t, h.issuer.called)
}

func TestCombinedRuleOPAInputMatchesTypeOPA(t *testing.T) {
	h := newOPAHarness(t)
	rev := allowingRevision("bundle=r1", "instance-1")
	h.source.set(rev)
	req := h.request(h.signed("alice@example.com", nil))
	_, err := h.mustService(combinedRule("combined", "true")).Impersonate(context.Background(), req, h.target)
	require.NoError(t, err)
	_, err = h.mustService(opaRule("opa")).Impersonate(context.Background(), req, h.target)
	require.NoError(t, err)
	assert.Equal(t, rev.lastInput("opa"), rev.lastInput("combined"))
}

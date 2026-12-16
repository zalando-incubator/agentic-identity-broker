package opa

import (
	"context"
	"fmt"
	"testing"
	"time"

	"github.com/open-policy-agent/opa/v1/rego"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"go.opentelemetry.io/otel"
	"go.opentelemetry.io/otel/attribute"
	"go.opentelemetry.io/otel/codes"

	"github.com/agentic-identity-broker/agentic-identity-broker/internal/ports"
)

func localRevision(t *testing.T, modules map[string]string, data map[string]any, decisions ...ports.PolicyDecisionRef) ports.PolicyRevision {
	t.Helper()
	s := &source{decisions: decisions, admit: admitAll, telemetry: newConsumerTelemetry(ImpersonationConsumer, discardLogger()), instance: "test", admitted: make(chan struct{})}
	require.True(t, s.consider(context.Background(), candidateInput{
		modules: modules, data: data, label: "local=", configured: []string{"local"}, activated: []string{"local"},
	}), "rejected: %+v", s.lastRejection)
	return s.Current()
}

func TestRevisionDecisions(t *testing.T) {
	module := func(body string) map[string]string {
		return map[string]string{"/p.rego": "package company.impersonation\n\nimport rego.v1\n\n" + body + "\n"}
	}
	cases := map[string]struct {
		body   string
		want   ports.PolicyAction
		target error
	}{
		"allow with ignored members": {`result := {"action": "allow", "reasons": ["x"], "approval_context": {}}`, ports.PolicyAllow, nil},
		"deny":                       {`result := {"action": "deny", "reasons": ["governance"]}`, ports.PolicyDeny, nil},
		"undefined":                  {`result := {"action": "allow"} if input.never`, "", ports.ErrPolicyDecisionInvalid},
		"non-object":                 {`result := "allow"`, "", ports.ErrPolicyDecisionInvalid},
		"set of results":             {`result contains {"action": "allow"}`, "", ports.ErrPolicyDecisionInvalid},
		"missing action":             {`result := {"allow": true}`, "", ports.ErrPolicyDecisionInvalid},
		"non-string action":          {`result := {"action": true}`, "", ports.ErrPolicyDecisionInvalid},
		"approval required":          {`result := {"action": "approval_required"}`, "", ports.ErrPolicyDecisionInvalid},
		"ciba required":              {`result := {"action": "ciba_required"}`, "", ports.ErrPolicyDecisionInvalid},
		"strict built-in error":      {`result := {"action": "allow"} if to_number(input.text) > 0`, "", ports.ErrPolicyEvaluationFailed},
		"conflicting values":         {`result := {"action": "allow"} if true` + "\n\n" + `result := {"action": "deny"} if true`, "", ports.ErrPolicyEvaluationFailed},
	}
	for name, tc := range cases {
		t.Run(name, func(t *testing.T) {
			rev := localRevision(t, module(tc.body), nil, decision("rule", "company.impersonation", "result"))
			action, err := rev.Evaluate(context.Background(), "rule", ports.PolicyInput{"text": "not-a-number"})
			if tc.target != nil {
				require.ErrorIs(t, err, tc.target)
				assert.Empty(t, action)
				return
			}
			require.NoError(t, err)
			assert.Equal(t, tc.want, action)
		})
	}
}

func TestParseDecisionMatrix(t *testing.T) {
	result := func(value any) rego.Result {
		return rego.Result{Expressions: []*rego.ExpressionValue{{Value: value}}}
	}
	for _, tc := range []struct {
		name    string
		results rego.ResultSet
		want    ports.PolicyAction
	}{
		{"undefined", nil, ""},
		{"multiple results", rego.ResultSet{result(map[string]any{"action": "allow"}), result(map[string]any{"action": "deny"})}, ""},
		{"no expressions", rego.ResultSet{{}}, ""},
		{"multiple expressions", rego.ResultSet{{Expressions: []*rego.ExpressionValue{{Value: map[string]any{"action": "allow"}}, {Value: map[string]any{"action": "allow"}}}}}, ""},
		{"null", rego.ResultSet{result(nil)}, ""},
		{"string", rego.ResultSet{result("allow")}, ""},
		{"boolean", rego.ResultSet{result(true)}, ""},
		{"array", rego.ResultSet{result([]any{map[string]any{"action": "allow"}})}, ""},
		{"missing action", rego.ResultSet{result(map[string]any{})}, ""},
		{"null action", rego.ResultSet{result(map[string]any{"action": nil})}, ""},
		{"boolean action", rego.ResultSet{result(map[string]any{"action": true})}, ""},
		{"numeric action", rego.ResultSet{result(map[string]any{"action": 1})}, ""},
		{"object action", rego.ResultSet{result(map[string]any{"action": map[string]any{"allow": true}})}, ""},
		{"unknown action", rego.ResultSet{result(map[string]any{"action": "unknown"})}, ""},
		{"approval required", rego.ResultSet{result(map[string]any{"action": "approval_required"})}, ""},
		{"empty action", rego.ResultSet{result(map[string]any{"action": ""})}, ""},
		{"case sensitive", rego.ResultSet{result(map[string]any{"action": "ALLOW"})}, ""},
		{"no trimming", rego.ResultSet{result(map[string]any{"action": "allow "})}, ""},
		{"allow private extras", rego.ResultSet{result(map[string]any{"action": "allow", "reasons": []any{telemetryMarker}, "private": map[string]any{"action": "deny"}})}, ports.PolicyAllow},
		{"deny private extras", rego.ResultSet{result(map[string]any{"action": "deny", "reasons": []any{telemetryMarker}, "private": map[string]any{"action": "allow"}})}, ports.PolicyDeny},
	} {
		t.Run(tc.name, func(t *testing.T) {
			action, valid := parseDecision(tc.results)
			assert.Equal(t, tc.want != "", valid)
			assert.Equal(t, tc.want, action)
		})
	}
}

func TestRevisionPrivateExtrasNeverExported(t *testing.T) {
	for _, action := range []ports.PolicyAction{ports.PolicyAllow, ports.PolicyDeny} {
		t.Run(string(action), func(t *testing.T) {
			captured := captureTelemetry(t)
			s := &source{decisions: []ports.PolicyDecisionRef{decision("rule", "company.policy", "result")}, admit: admitAll,
				telemetry: newConsumerTelemetry(TokenExchangeConsumer, captured.logger()), instance: "test", admitted: make(chan struct{})}
			require.True(t, s.consider(t.Context(), candidateInput{
				modules: map[string]string{"/p.rego": `package company.policy
import rego.v1
result := {"action": "` + string(action) + `", "reasons": ["` + telemetryMarker + `"], "private": {"nested": "` + telemetryMarker + `"}}`},
				label: "local=", configured: []string{"local"}, activated: []string{"local"},
			}))
			ctx, parent := otel.Tracer("tokenexchange").Start(t.Context(), "tokenexchange.test")
			got, err := s.Current().Evaluate(ctx, "rule", nil)
			parent.End()
			require.NoError(t, err)
			assert.Equal(t, action, got)
			spans := captured.spans.Ended()
			require.Len(t, spans, 2)
			assert.Equal(t, parent.SpanContext().TraceID(), spans[0].SpanContext().TraceID())
			assert.Equal(t, map[string]string{"token_exchange.authorization.action": string(action)}, attributeMap(attribute.NewSet(spans[0].Attributes()...)))
			assert.Equal(t, codes.Unset, spans[0].Status().Code)
			assert.NotContains(t, captured.logs.String(), telemetryMarker)
			assert.NotContains(t, fmt.Sprintf("%+v", captured.metrics(t)), telemetryMarker)
			for _, span := range spans {
				assert.NotContains(t, fmt.Sprintf("%+v", span.Attributes()), telemetryMarker)
				assert.NotContains(t, fmt.Sprintf("%+v", span.Events()), telemetryMarker)
				assert.NotContains(t, span.Status().Description, telemetryMarker)
			}
		})
	}
}

func TestRevisionEvaluationReceivesTheTypedInput(t *testing.T) {
	rev := localRevision(t, map[string]string{"/p.rego": `package company.impersonation

import rego.v1

default result := {"action": "deny"}

result := {"action": "allow"} if {
	input.context.client_assertion.level == 3
	input.context.actor_token.groups == ["a", "b"]
	input.context.subject_token.profile.nested == {"k": true}
	data.governance.allowed
}
`}, governance(true), decision("rule", "company.impersonation", "result"))
	action, err := rev.Evaluate(context.Background(), "rule", ports.PolicyInput{"context": map[string]any{
		"client_assertion": map[string]any{"level": float64(3)},
		"actor_token":      map[string]any{"groups": []any{"a", "b"}},
		"subject_token":    map[string]any{"profile": map[string]any{"nested": map[string]any{"k": true}}},
	}})
	require.NoError(t, err)
	assert.Equal(t, ports.PolicyAllow, action)
}

func TestRevisionTimeoutAndCancellation(t *testing.T) {
	slow := map[string]string{"/p.rego": `package company.impersonation

import rego.v1

default result := {"action": "deny"}

result := {"action": "allow"} if {
	some i in numbers.range(1, 50000)
	some j in numbers.range(1, 50000)
	i + j < 0
}
`}
	ref := decision("rule", "company.impersonation", "result")
	ref.EvaluationTimeout = 20 * time.Millisecond
	rev := localRevision(t, slow, nil, ref)

	start := time.Now()
	_, err := rev.Evaluate(context.Background(), "rule", nil)
	require.ErrorIs(t, err, ports.ErrPolicyEvaluationFailed)
	assert.Less(t, time.Since(start), 2*time.Second, "the evaluation timeout bounds the decision")

	ctx, cancel := context.WithCancel(context.Background())
	go func() { time.Sleep(10 * time.Millisecond); cancel() }()
	_, err = localRevision(t, slow, nil, decision("rule", "company.impersonation", "result")).Evaluate(ctx, "rule", nil)
	require.ErrorIs(t, err, ports.ErrPolicyEvaluationFailed)
	assert.ErrorIs(t, err, context.Canceled)
}

func TestRevisionExpiredDeadlineNeverAllows(t *testing.T) {
	ref := decision("rule", "company.impersonation", "result")
	ref.EvaluationTimeout = time.Nanosecond
	rev := localRevision(t, map[string]string{"/p.rego": allowPolicy}, governance(true), ref)
	for range 200 {
		action, err := rev.Evaluate(context.Background(), "rule", ports.PolicyInput{"context": map[string]any{}})
		require.ErrorIs(t, err, ports.ErrPolicyEvaluationFailed)
		require.Empty(t, action)
	}
}

func TestRevisionOwnsNestedDataAndModuleSnapshot(t *testing.T) {
	modules := map[string]string{"/p.rego": `package company.impersonation
import rego.v1
default result := {"action": "deny"}
result := {"action": "allow"} if {
    data.governance.agents[0].enabled
    data.governance.roles == ["reader", "writer"]
}
`}
	agent := map[string]any{"enabled": true}
	roles := []any{"reader", "writer"}
	data := map[string]any{"governance": map[string]any{"agents": []any{agent}, "roles": roles}}
	rev := localRevision(t, modules, data, governedDecision)
	label, admission := rev.Label(), rev.AdmissionID()
	assert.Equal(t, ports.PolicyAllow, evaluate(t, rev))

	agent["enabled"] = false
	roles[0] = "revoked"
	modules["/p.rego"] = "package company.impersonation\nimport rego.v1\nresult := {\"action\": \"deny\"}\n"
	delete(data, "governance")
	for range 3 {
		assert.Equal(t, ports.PolicyAllow, evaluate(t, rev), "neither caller-owned nested data nor source maps can mutate an admission")
		assert.Equal(t, label, rev.Label())
		assert.Equal(t, admission, rev.AdmissionID())
	}
}

func TestRevisionUnknownRuleFailsClosed(t *testing.T) {
	rev := localRevision(t, map[string]string{"/p.rego": allowPolicy}, governance(true), decision("rule", "company.impersonation", "result"))
	_, err := rev.Evaluate(context.Background(), "other", nil)
	assert.ErrorIs(t, err, ports.ErrPolicyEvaluationFailed)
}

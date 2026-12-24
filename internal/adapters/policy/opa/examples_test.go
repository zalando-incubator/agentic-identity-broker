package opa

import (
	"context"
	"path/filepath"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/agentic-identity-broker/agentic-identity-broker/internal/ports"
)

const (
	listedAgent   = "550e8400-e29b-41d4-a716-446655440000"
	unlistedAgent = "7d444840-9dc0-11d1-b245-5ffdce74fad2"
)

// The exceptional-modes example is the reference policy for OPA rules on which the policy is the
// only control on a caller-asserted subject, so it must deny every subject the broker would issue
// for an agent the client may not represent.
func TestExceptionalModesExampleConstrainsUnsignedSubjects(t *testing.T) {
	dir, err := filepath.Abs(filepath.Join("..", "..", "..", "..", "examples", "config", "opa", "impersonation", "local"))
	require.NoError(t, err)

	// The decisions of the OPA rules in examples/config/impersonation-opa.yaml.
	decisions := []ports.PolicyDecisionRef{
		{Name: "governed-inventory", Package: "company.impersonation", Decision: "result", EvaluationTimeout: time.Second},
		{Name: "chat-bridge", Package: "company.impersonation.exceptional", Decision: "unsigned_subject", EvaluationTimeout: time.Second},
		{Name: "audienceless-gateway", Package: "company.impersonation.exceptional", Decision: "audienceless_client", EvaluationTimeout: time.Second},
	}
	src, err := NewPolicySource(
		ports.OPAEngineConfig{Policy: ports.OPAPolicyLocation{Path: dir}},
		decisions, requireDecisions("governed-inventory", "chat-bridge", "audienceless-gateway"), ImpersonationConsumer, discardLogger())
	require.NoError(t, err)
	t.Cleanup(func() { src.Stop(context.Background()) })
	require.NoError(t, awaitReady(t, src, time.Second))

	input := func(target, sub, email string) ports.PolicyInput {
		subject := map[string]any{"sub": sub}
		if email != "" {
			subject["email"] = email
		}
		return ports.PolicyInput{"context": map[string]any{
			"subject_unverified": true,
			"client_assertion":   map[string]any{"sub": "chat-bridge"},
			"subject_token":      subject,
			"agent":              map[string]any{"id": target},
		}}
	}

	cases := []struct {
		name  string
		input ports.PolicyInput
		want  ports.PolicyAction
	}{
		{"human with a governed email", input(unlistedAgent, "alice", "alice@example.com"), ports.PolicyAllow},
		{"human with a foreign email", input(unlistedAgent, "alice", "alice@attacker.example"), ports.PolicyDeny},
		{"human without an email", input(unlistedAgent, "alice", ""), ports.PolicyDeny},
		{"listed agent as itself", input(listedAgent, listedAgent, ""), ports.PolicyAllow},
		{"unlisted agent as itself with a governed email", input(unlistedAgent, unlistedAgent, "x@example.com"), ports.PolicyDeny},
		{"unlisted agent as itself", input(unlistedAgent, unlistedAgent, ""), ports.PolicyDeny},
		{"listed subject for another target without an email", input(unlistedAgent, listedAgent, ""), ports.PolicyDeny},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			action, err := src.Current().Evaluate(context.Background(), "chat-bridge", tc.input)
			require.NoError(t, err)
			assert.Equal(t, tc.want, action)
		})
	}
}

// The combined examples leave the caller checks to the CEL stage, so their policies decide only on
// the governance data.
func TestCombinedExamplesDecideOnGovernanceData(t *testing.T) {
	evaluate := func(t *testing.T, example, pkg string, consumer Consumer) func(ports.PolicyInput) ports.PolicyAction {
		t.Helper()
		dir, err := filepath.Abs(filepath.Join("..", "..", "..", "..", "examples", "config", "opa", example, "local"))
		require.NoError(t, err)
		src, err := NewPolicySource(ports.OPAEngineConfig{Policy: ports.OPAPolicyLocation{Path: dir}},
			[]ports.PolicyDecisionRef{{Name: "example", Package: pkg, Decision: "result", EvaluationTimeout: time.Second}},
			requireDecisions("example"), consumer, discardLogger())
		require.NoError(t, err)
		t.Cleanup(func() { src.Stop(context.Background()) })
		require.NoError(t, awaitReady(t, src, time.Second))
		return func(input ports.PolicyInput) ports.PolicyAction {
			action, err := src.Current().Evaluate(context.Background(), "example", input)
			require.NoError(t, err)
			return action
		}
	}

	t.Run("token exchange", func(t *testing.T) {
		decide := evaluate(t, "token-exchange-cel-opa", "aib.broker.token_exchange", TokenExchangeConsumer)
		exchange := func(labels map[string]any) ports.PolicyInput {
			return ports.PolicyInput{"type": "token_exchange", "context": map[string]any{"agent": map[string]any{"labels": labels}}}
		}
		assert.Equal(t, ports.PolicyAllow, decide(exchange(map[string]any{"application": "inventory-api"})))
		assert.Equal(t, ports.PolicyDeny, decide(exchange(map[string]any{"application": "reporting"})), "blocked in the CMDB data")
		assert.Equal(t, ports.PolicyDeny, decide(exchange(map[string]any{"application": "unknown"})))
		assert.Equal(t, ports.PolicyDeny, decide(exchange(map[string]any{})))
		assert.Equal(t, ports.PolicyDeny, decide(ports.PolicyInput{"type": "token_exchange", "context": map[string]any{}}), "a held failure without an agent")
		assert.Equal(t, ports.PolicyAllow, decide(ports.PolicyInput{"type": "tool_approval", "context": map[string]any{}}))
	})
	t.Run("impersonation", func(t *testing.T) {
		decide := evaluate(t, "impersonation-cel-opa", "company.impersonation", ImpersonationConsumer)
		target := func(externalID string) ports.PolicyInput {
			return ports.PolicyInput{"context": map[string]any{"agent": map[string]any{"external_id": externalID}}}
		}
		assert.Equal(t, ports.PolicyAllow, decide(target("inventory-agent")))
		assert.Equal(t, ports.PolicyDeny, decide(target("reporting-agent")))
		assert.Equal(t, ports.PolicyDeny, decide(target("unknown")))
	})
}

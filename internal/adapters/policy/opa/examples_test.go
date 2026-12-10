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
	decisions := []ports.ImpersonationPolicyDecisionRef{
		{Rule: "governed-inventory", Package: "company.impersonation", Decision: "result", EvaluationTimeout: time.Second},
		{Rule: "chat-bridge", Package: "company.impersonation.exceptional", Decision: "unsigned_subject", EvaluationTimeout: time.Second},
		{Rule: "audienceless-gateway", Package: "company.impersonation.exceptional", Decision: "audienceless_client", EvaluationTimeout: time.Second},
	}
	src, err := NewImpersonationPolicySource(
		ports.ImpersonationOPAEngineConfig{Policy: ports.ImpersonationOPAPolicyLocation{Path: dir}},
		decisions, requireDecisions("governed-inventory", "chat-bridge", "audienceless-gateway"), discardLogger())
	require.NoError(t, err)
	t.Cleanup(func() { src.Stop(context.Background()) })
	require.NoError(t, awaitReady(t, src, time.Second))

	input := func(target, sub, email string) ports.ImpersonationPolicyInput {
		subject := map[string]any{"sub": sub}
		if email != "" {
			subject["email"] = email
		}
		return ports.ImpersonationPolicyInput{"context": map[string]any{
			"subject_unverified": true,
			"client_assertion":   map[string]any{"sub": "chat-bridge"},
			"subject_token":      subject,
			"agent":              map[string]any{"id": target},
		}}
	}

	cases := []struct {
		name  string
		input ports.ImpersonationPolicyInput
		want  ports.ImpersonationPolicyAction
	}{
		{"human with a governed email", input(unlistedAgent, "alice", "alice@example.com"), ports.ImpersonationPolicyAllow},
		{"human with a foreign email", input(unlistedAgent, "alice", "alice@attacker.example"), ports.ImpersonationPolicyDeny},
		{"human without an email", input(unlistedAgent, "alice", ""), ports.ImpersonationPolicyDeny},
		{"listed agent as itself", input(listedAgent, listedAgent, ""), ports.ImpersonationPolicyAllow},
		{"unlisted agent as itself with a governed email", input(unlistedAgent, unlistedAgent, "x@example.com"), ports.ImpersonationPolicyDeny},
		{"unlisted agent as itself", input(unlistedAgent, unlistedAgent, ""), ports.ImpersonationPolicyDeny},
		{"listed subject for another target without an email", input(unlistedAgent, listedAgent, ""), ports.ImpersonationPolicyDeny},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			action, err := src.Current().Evaluate(context.Background(), "chat-bridge", tc.input)
			require.NoError(t, err)
			assert.Equal(t, tc.want, action)
		})
	}
}

package opa

import (
	"context"
	"os"
	"path/filepath"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/agentic-identity-broker/agentic-identity-broker/internal/ports"
)

// TestAgentLabelsAcceptancePolicy evaluates the Scenario 2.6 E2E fixture, so moving that fixture breaks this test.
func TestAgentLabelsAcceptancePolicy(t *testing.T) {
	module, err := os.ReadFile(filepath.Join("..", "..", "..", "..", "tests", "e2e", "fixtures", "opa", "impersonation", "agent_labels.rego"))
	require.NoError(t, err)
	revision := localRevision(t, map[string]string{"/labels.rego": string(module)}, nil, decision("labelled", "company.impersonation", "result"))
	for _, application := range []string{"", "wrong-app", "inventory-api"} {
		t.Run(application, func(t *testing.T) {
			labels := map[string]any{}
			if application != "" {
				labels["application"] = application
			}
			input := ports.ImpersonationPolicyInput{"context": map[string]any{
				"client_assertion": map[string]any{"sub": "gateway-1"},
				"actor_token":      map[string]any{"sub": "automation-worker"},
				"agent":            map[string]any{"labels": labels},
			}}
			action, err := revision.Evaluate(context.Background(), "labelled", input)
			require.NoError(t, err)
			want := ports.ImpersonationPolicyDeny
			if application == "inventory-api" {
				want = ports.ImpersonationPolicyAllow
			}
			assert.Equal(t, want, action)
		})
	}
}

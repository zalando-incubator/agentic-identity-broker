package impersonation

import (
	"context"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/agentic-identity-broker/agentic-identity-broker/internal/domain/id"
	"github.com/agentic-identity-broker/agentic-identity-broker/internal/domain/model"
	"github.com/agentic-identity-broker/agentic-identity-broker/internal/domain/policyenvelope"
	"github.com/agentic-identity-broker/agentic-identity-broker/internal/domain/storage"
	"github.com/agentic-identity-broker/agentic-identity-broker/internal/ports"
)

func TestAgentContextLabels(t *testing.T) {
	for _, labels := range []map[string]string{
		nil,
		{},
		{"application": "inventory-api", "example.com/Empty": "", "Application": "Other", "agenticidentitybroker.dev/restored": "literal"},
	} {
		agent := &storage.Agent{ID: id.NewAgentID(), ObjectMetadata: model.RestoreObjectMetadata(labels, map[string]string{"private-note": "not-for-policy"})}
		snapshot := policyenvelope.NewAgentContext(agent)
		want := map[string]any{}
		for key, value := range labels {
			want[key] = value
		}
		projection := snapshot.Map()
		require.Equal(t, want, projection["labels"])
		assert.NotContains(t, projection, "annotations")

		projectedLabels := projection["labels"].(map[string]any)
		projectedLabels["application"] = "mutated"
		assert.Equal(t, want, snapshot.Map()["labels"], "each evaluation receives a defensive copy")
		assert.Equal(t, labels["application"], agent.ObjectMetadata.Labels()["application"])

		agent.ObjectMetadata = model.RestoreObjectMetadata(map[string]string{"application": "updated"}, nil)
		assert.Equal(t, want, snapshot.Map()["labels"], "an in-flight request retains its loaded snapshot")
		assert.Equal(t, map[string]any{"application": "updated"}, policyenvelope.NewAgentContext(agent).Map()["labels"])
	}
}

func TestOPARulesShareTargetLabelSnapshot(t *testing.T) {
	for _, category := range []string{"human", "agent"} {
		for _, unsigned := range []bool{false, true} {
			name := category + "/signed"
			if unsigned {
				name = category + "/unverified"
			}
			t.Run(name, func(t *testing.T) {
				h := newOPAHarness(t)
				h.target.Agent.ObjectMetadata = model.RestoreObjectMetadata(map[string]string{"application": "inventory-api"}, map[string]string{"private-note": "not-for-policy"})
				rev := allowingRevision("r1", "instance-1")
				rev.evaluate = func(_ context.Context, rule string, input ports.PolicyInput) (ports.PolicyAction, error) {
					agent := input["context"].(map[string]any)["agent"].(map[string]any)
					require.Equal(t, map[string]any{"application": "inventory-api"}, agent["labels"])
					assert.NotContains(t, agent, "annotations")
					if rule == "first" {
						agent["labels"].(map[string]any)["application"] = "evaluator-mutation"
						h.target.Agent.ObjectMetadata = model.RestoreObjectMetadata(map[string]string{"application": "next-request"}, nil)
						return ports.PolicyDeny, nil
					}
					return ports.PolicyAllow, nil
				}
				h.source.set(rev)
				first, second := opaRule("first", category), opaRule("second", category)
				if unsigned {
					first, second = unverified(first), unverified(second)
				}
				svc := h.mustService(first, second)
				sub := "alice@example.com"
				if category == "agent" {
					sub = h.target.Agent.ID.String()
				}
				claims := map[string]any{"sub": sub, "agent": map[string]any{"labels": map[string]any{"application": "caller-spoof"}}}
				token := h.signed(sub, claims)
				if unsigned {
					token = unsignedSubjectJWT(t, claims)
				}
				outcome, err := svc.Impersonate(context.Background(), h.request(token), h.target)
				require.NoError(t, err)
				assert.Equal(t, "second", outcome.Audit.SelectedRule)
				assert.Equal(t, 1, rev.evaluations("second"))

				rev.evaluate = func(_ context.Context, _ string, input ports.PolicyInput) (ports.PolicyAction, error) {
					agent := input["context"].(map[string]any)["agent"].(map[string]any)
					assert.Equal(t, map[string]any{"application": "next-request"}, agent["labels"])
					return ports.PolicyDeny, nil
				}
				_, err = svc.Impersonate(context.Background(), h.request(token), h.target)
				assert.Equal(t, "access_denied", exchangeError(t, err).Code(), "the next request uses the newly loaded snapshot")
			})
		}
	}
}

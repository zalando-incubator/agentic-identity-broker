package consent

import (
	"context"
	"encoding/json"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/agentic-identity-broker/agentic-identity-broker/internal/domain/id"
	"github.com/agentic-identity-broker/agentic-identity-broker/internal/domain/storage"
)

type iconDelegationAgentRepo struct {
	*mockAgentRepo
	batches [][]id.AgentID
	gets    int
}

func (r *iconDelegationAgentRepo) Get(ctx context.Context, agentID id.AgentID) (*storage.Agent, error) {
	r.gets++
	return r.mockAgentRepo.Get(ctx, agentID)
}

func (r *iconDelegationAgentRepo) GetByIDs(ctx context.Context, ids []id.AgentID) ([]*storage.Agent, error) {
	r.batches = append(r.batches, append([]id.AgentID(nil), ids...))
	return r.mockAgentRepo.GetByIDs(ctx, ids)
}

func TestAgentIconDelegationCurrentBatchProjection(t *testing.T) {
	first := `<svg xmlns="http://www.w3.org/2000/svg"><text>星 &amp; Atlas</text></svg>`
	replacement := `<svg xmlns="http://www.w3.org/2000/svg"><circle r="8"/></svg>`
	peerSource := `<svg xmlns="http://www.w3.org/2000/svg"><path d="M0 0h4"/></svg>`
	owner := id.Principal("user@example.com")
	agentID, peerID := id.NewAgentID(), id.NewAgentID()
	agent := &storage.Agent{ID: agentID, DisplayName: "Atlas", IconSVG: &first}
	repo := &iconDelegationAgentRepo{mockAgentRepo: &mockAgentRepo{agents: map[id.AgentID]*storage.Agent{
		agentID: agent, peerID: {ID: peerID, DisplayName: "Peer", IconSVG: &peerSource},
	}}}
	modified := time.Date(2026, time.December, 8, 12, 0, 0, 0, time.UTC)
	grants := &mockGrantRepo{grants: map[id.GrantID]*storage.UserGrant{}}
	for _, grantedAgent := range []id.AgentID{agentID, agentID, peerID} {
		grantID := id.NewGrantID()
		grants.grants[grantID] = &storage.UserGrant{ID: grantID, Principal: owner, AgentID: grantedAgent, UpdatedAt: modified}
	}
	svc := &Service{agentRepo: repo, grantRepo: grants, grantQueries: grants}

	for _, tc := range []struct {
		name   string
		source *string
	}{
		{name: "present", source: &first},
		{name: "replaced", source: &replacement},
		{name: "absent"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			agent.IconSVG = tc.source
			repo.batches, repo.gets = nil, 0
			delegations, err := svc.GetAgentDelegations(context.Background(), owner)
			require.NoError(t, err)
			require.Len(t, delegations, 2)
			require.Len(t, repo.batches, 1, "reuse the existing batch instead of loading artwork separately")
			assert.ElementsMatch(t, []id.AgentID{agentID, agentID, peerID}, repo.batches[0])
			assert.Zero(t, repo.gets, "no per-Agent icon queries")

			for _, delegation := range delegations {
				wire, err := json.Marshal(delegation)
				require.NoError(t, err)
				var value map[string]any
				require.NoError(t, json.Unmarshal(wire, &value))
				expected := map[string]any{
					"agentId": agentID.String(), "displayName": "Atlas",
					"activeGrantCount": float64(2), "lastModifiedAt": modified.Format(time.RFC3339),
				}
				if delegation.AgentID == peerID {
					expected["agentId"], expected["displayName"], expected["activeGrantCount"] = peerID.String(), "Peer", float64(1)
					expected["iconSvg"] = peerSource
				} else if tc.source != nil {
					expected["iconSvg"] = *tc.source
				}
				assert.Equal(t, expected, value, "only the current Agent source is projected under iconSvg")
			}
		})
	}
}

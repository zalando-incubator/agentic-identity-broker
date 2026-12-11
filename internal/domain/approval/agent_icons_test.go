package approval

import (
	"context"
	"encoding/json"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/agentic-identity-broker/agentic-identity-broker/internal/domain/id"
	"github.com/agentic-identity-broker/agentic-identity-broker/internal/domain/storage"
	"github.com/agentic-identity-broker/agentic-identity-broker/internal/ports"
)

type iconApprovalAgentRepo struct {
	ports.AgentRepository
	agent *storage.Agent
	err   error
	gets  []id.AgentID
}

func (r *iconApprovalAgentRepo) Get(_ context.Context, agentID id.AgentID) (*storage.Agent, error) {
	r.gets = append(r.gets, agentID)
	if r.err != nil {
		return nil, r.err
	}
	return r.agent.Copy(), nil
}

func approvalIconWire(t *testing.T, detail *ApprovalDetail) map[string]any {
	t.Helper()
	wire, err := json.Marshal(detail)
	require.NoError(t, err)
	var value map[string]any
	require.NoError(t, json.Unmarshal(wire, &value))
	assert.NotContains(t, value, "iconSvg")
	assert.NotContains(t, value, "icon_svg")
	assert.NotContains(t, value, "agentIconSvg")
	assert.NotContains(t, value, "AgentIconSVG")
	return value
}

func TestAgentIconApprovalCurrentDetailProjection(t *testing.T) {
	first := `<svg xmlns="http://www.w3.org/2000/svg"><text>星 &amp; Atlas</text></svg>`
	replacement := `<svg xmlns="http://www.w3.org/2000/svg"><circle r="8"/></svg>`
	owner := id.Principal("user@example.com")
	agentID := id.NewAgentID()
	agents := &iconApprovalAgentRepo{agent: &storage.Agent{ID: agentID, DisplayName: "Atlas", IconSVG: &first}}
	repo := newMockApprovalRepo()
	pending := makePendingApproval(owner, agentID)
	repo.approvals[pending.ID] = pending
	svc := newTestService(repo)
	svc.agents = agents

	for _, tc := range []struct {
		name   string
		source *string
	}{
		{name: "present", source: &first},
		{name: "replaced", source: &replacement},
		{name: "absent"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			agents.agent.IconSVG = tc.source
			agents.gets = nil
			detail, err := svc.GetApproval(context.Background(), pending.ID, owner)
			require.NoError(t, err)
			require.NotNil(t, detail)
			assert.Equal(t, []id.AgentID{agentID}, agents.gets, "reuse the existing single Agent lookup")
			assert.Equal(t, pending.ID, detail.ID)
			assert.Equal(t, owner, detail.Principal)
			assert.Equal(t, "Atlas", detail.AgentDisplayName)
			value := approvalIconWire(t, detail)
			if tc.source == nil {
				assert.NotContains(t, value, "agent_icon_svg")
			} else {
				assert.Equal(t, *tc.source, value["agent_icon_svg"])
			}
		})
	}
}

func TestAgentIconApprovalListsOmitSource(t *testing.T) {
	source := `<svg xmlns="http://www.w3.org/2000/svg"><text>星</text></svg>`
	owner := id.Principal("user@example.com")
	agentID := id.NewAgentID()
	agents := &iconApprovalAgentRepo{agent: &storage.Agent{ID: agentID, DisplayName: "Atlas", IconSVG: &source}}
	repo := newMockApprovalRepo()
	pending := makePendingApproval(owner, agentID)
	repo.approvals[pending.ID] = pending
	permanent := storage.ApprovalPersistencePermanent
	for _, status := range []storage.ApprovalStatus{storage.ApprovalStatusApproved, storage.ApprovalStatusDenied} {
		entry := makePendingApproval(owner, agentID)
		entry.Status, entry.Persistence = status, &permanent
		repo.approvals[entry.ID] = entry
	}
	svc := newTestService(repo)
	svc.agents, svc.queries = agents, repo

	for _, tc := range []struct {
		name string
		list func(context.Context, id.Principal) ([]*ApprovalDetail, error)
		want int
	}{
		{name: "pending", list: svc.ListPendingApprovals, want: 1},
		{name: "permanent approvals and denials", list: svc.ListPermanentApprovals, want: 2},
	} {
		t.Run(tc.name, func(t *testing.T) {
			agents.gets = nil
			details, err := tc.list(context.Background(), owner)
			require.NoError(t, err)
			require.Len(t, details, tc.want)
			assert.Equal(t, []id.AgentID{agentID}, agents.gets)
			for _, detail := range details {
				assert.Equal(t, "Atlas", detail.AgentDisplayName)
				assert.NotContains(t, approvalIconWire(t, detail), "agent_icon_svg", "list enrichment must not copy artwork")
			}
		})
	}
}

func TestAgentIconApprovalLookupFailureFallback(t *testing.T) {
	source := `<svg xmlns="http://www.w3.org/2000/svg"><text>Atlas</text></svg>`
	owner := id.Principal("user@example.com")
	agentID := id.NewAgentID()
	agents := &iconApprovalAgentRepo{agent: &storage.Agent{ID: agentID, DisplayName: "Atlas", IconSVG: &source}}
	repo := newMockApprovalRepo()
	pending := makePendingApproval(owner, agentID)
	repo.approvals[pending.ID] = pending
	svc := newTestService(repo)
	svc.agents = agents
	_, err := svc.GetApproval(context.Background(), pending.ID, owner)
	require.NoError(t, err)

	for _, lookupErr := range []error{ports.ErrNotFound, assert.AnError} {
		agents.err, agents.gets = lookupErr, nil
		detail, err := svc.GetApproval(context.Background(), pending.ID, owner)
		require.NoError(t, err, "Agent lookup remains best-effort")
		require.NotNil(t, detail)
		assert.Equal(t, []id.AgentID{agentID}, agents.gets)
		assert.Equal(t, pending.ID, detail.ID)
		assert.Equal(t, agentID, detail.AgentID)
		assert.Equal(t, pending.ToolName, detail.ToolName)
		assert.Empty(t, detail.AgentDisplayName, "retain the existing UUID/name fallback")
		assert.NotContains(t, approvalIconWire(t, detail), "agent_icon_svg")
	}
}

func TestAgentIconApprovalOwnershipRefusalDoesNotLoadArtwork(t *testing.T) {
	source := `<svg xmlns="http://www.w3.org/2000/svg"><text>ICON_SENTINEL</text></svg>`
	owner := id.Principal("owner@example.com")
	agentID := id.NewAgentID()
	agents := &iconApprovalAgentRepo{agent: &storage.Agent{ID: agentID, DisplayName: "Atlas", IconSVG: &source}}
	for _, status := range []storage.ApprovalStatus{storage.ApprovalStatusPending, storage.ApprovalStatusApproved, storage.ApprovalStatusDenied} {
		t.Run(string(status), func(t *testing.T) {
			repo := newMockApprovalRepo()
			entry := makePendingApproval(owner, agentID)
			entry.Status = status
			repo.approvals[entry.ID] = entry
			svc := newTestService(repo)
			svc.agents = agents
			agents.gets = nil
			detail, err := svc.GetApproval(context.Background(), entry.ID, id.Principal("other@example.com"))
			require.ErrorIs(t, err, ErrApprovalForbidden)
			assert.Nil(t, detail)
			assert.NotContains(t, err.Error(), "ICON_SENTINEL")
			assert.Empty(t, agents.gets, "ownership refusal must precede Agent enrichment")
		})
	}
}

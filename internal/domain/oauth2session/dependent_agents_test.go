package oauth2session_test

import (
	"context"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/agentic-identity-broker/agentic-identity-broker/internal/domain/id"
	"github.com/agentic-identity-broker/agentic-identity-broker/internal/domain/oauth2session"
	"github.com/agentic-identity-broker/agentic-identity-broker/internal/domain/storage"
	"github.com/agentic-identity-broker/agentic-identity-broker/tests/testutil/capabilitytest"
)

// Dependent agents resolve grants as servicescope.ResolveGrant does, ADR
// 20261205-134251-consent-capability-selection § 4.
func TestDependentAgentsResolveGrants(t *testing.T) {
	ctx := context.Background()
	service, _, sessions, grants, agents, services := setupServiceWithConfig(t, nil)
	alice, bob := id.Principal("alice@example.com"), id.Principal("bob@example.com")
	google, zoom, slack := id.NewServiceID(), id.NewServiceID(), id.NewServiceID()
	for _, serviceID := range []id.ServiceID{google, zoom, slack} {
		require.NoError(t, services.Create(ctx, createTestService(serviceID)))
	}

	catalog := capabilitytest.New()
	workspace, chat := id.NewPermissionSetID(), id.NewPermissionSetID()
	catalog.Entries(workspace, capabilitytest.ServiceScope{ServiceID: google}, capabilitytest.ServiceScope{ServiceID: zoom})
	catalog.Entries(chat, capabilitytest.ServiceScope{ServiceID: slack})
	wireGrantCapabilities(t, service, catalog)

	agent := func(name string) *storage.Agent {
		created := &storage.Agent{
			ID: id.NewAgentID(), DisplayName: name, Description: name, ConsentGranularity: storage.ConsentGranularityCapabilities,
			PermissionSets: []storage.AgentPermissionSetEntry{
				{PermissionSetID: workspace, RequirementType: storage.RequirementTypeOptional},
				{PermissionSetID: chat, RequirementType: storage.RequirementTypeOptional},
			},
		}
		require.NoError(t, agents.Create(ctx, created))
		return created
	}
	grant := func(principal id.Principal, agent *storage.Agent, validUntil *time.Time, entries ...storage.GrantedPermissionSetEntry) {
		require.NoError(t, grants.Create(ctx, &storage.UserGrant{PrincipalKind: id.PrincipalKindHuman, Principal: principal, AgentID: agent.ID, ValidUntil: validUntil, GrantedPermissionSets: entries}))
	}
	full := agent("Full intent")
	explicit := agent("Explicit Google")
	expired := agent("Expired")
	chatOnly := agent("Chat only")
	foreign := agent("Bob's agent")
	past := time.Now().Add(-time.Hour)
	grant(alice, full, nil, storage.GrantedPermissionSetEntry{PermissionSetID: workspace, Intent: storage.GrantIntentFull})
	grant(alice, explicit, nil, catalog.Grant(workspace, google))
	grant(alice, expired, &past, catalog.Grant(workspace, google))
	grant(alice, chatOnly, nil, storage.GrantedPermissionSetEntry{PermissionSetID: chat, Intent: storage.GrantIntentFull})
	grant(bob, foreign, nil, catalog.Grant(workspace, google))

	ordered := func(agents ...*storage.Agent) []oauth2session.AgentInfo {
		infos := make([]oauth2session.AgentInfo, len(agents))
		for i, agent := range agents {
			infos[i] = oauth2session.AgentInfo{ID: agent.ID, DisplayName: agent.DisplayName}
		}
		slices.SortFunc(infos, func(a, b oauth2session.AgentInfo) int { return strings.Compare(a.ID.String(), b.ID.String()) })
		return infos
	}
	detail, err := service.GetServiceSessionDetail(ctx, alice, google.String())
	require.NoError(t, err)
	assert.Equal(t, ordered(full, explicit, expired), detail.DependentAgents,
		"Full intent resolves to the set's capabilities; expired grants count; another user's grant does not")
	detail, err = service.GetServiceSessionDetail(ctx, alice, zoom.String())
	require.NoError(t, err)
	assert.Equal(t, ordered(full), detail.DependentAgents, "an explicit grant counts only for its capabilities' services")

	now := time.Now()
	for _, serviceID := range []id.ServiceID{google, zoom, slack} {
		require.NoError(t, sessions.Create(ctx, &storage.UserSession{
			ID: id.NewSessionID(), PrincipalKind: id.PrincipalKindHuman, Principal: alice, ServiceID: serviceID, EncryptedAccessToken: []byte("sealed"), TokenType: "Bearer",
			EncryptionContext: storage.EncryptionContext{ServiceID: serviceID}, InitiatedAt: now, CreatedAt: now,
		}))
	}
	summaries, err := service.ListUserSessions(ctx, alice)
	require.NoError(t, err)
	counts := map[id.ServiceID]int{}
	for _, summary := range summaries {
		counts[summary.ServiceID] = summary.DependentAgentCount
	}
	assert.Equal(t, map[id.ServiceID]int{google: 3, zoom: 1, slack: 1}, counts)
}

func TestDependentAgentsFailWithoutGrantResolution(t *testing.T) {
	ctx := context.Background()
	service, _, _, _, _, services := setupServiceWithConfig(t, nil)
	serviceID := id.NewServiceID()
	require.NoError(t, services.Create(ctx, createTestService(serviceID)))

	_, err := service.GetServiceSessionDetail(ctx, id.Principal("alice@example.com"), serviceID.String())
	require.Error(t, err, "dependent agents are never reported from unresolved grants")
}

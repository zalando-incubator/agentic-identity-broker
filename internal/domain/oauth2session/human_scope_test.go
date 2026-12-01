package oauth2session_test

import (
	"context"
	"log/slog"
	"net/http"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	storageadapter "github.com/agentic-identity-broker/agentic-identity-broker/internal/adapters/storage"
	"github.com/agentic-identity-broker/agentic-identity-broker/internal/domain/id"
	"github.com/agentic-identity-broker/agentic-identity-broker/internal/domain/model"
	"github.com/agentic-identity-broker/agentic-identity-broker/internal/domain/oauth2session"
	"github.com/agentic-identity-broker/agentic-identity-broker/internal/domain/storage"
	"github.com/agentic-identity-broker/agentic-identity-broker/internal/domain/thirdparty"
	"github.com/agentic-identity-broker/agentic-identity-broker/internal/ports"
)

// TestSessionAgents_IgnoreAgentGrantForSameTextHuman covers US5.2 and US5.6 for sessions: the
// agents affected by ending a session never include an agent grant, also for a human principal
// whose text equals the agent's UUID, and ending that human's session leaves the agent grant.
func TestSessionAgents_IgnoreAgentGrantForSameTextHuman(t *testing.T) {
	ctx := context.Background()
	st, err := storageadapter.NewAdapter(&ports.StorageConfig{
		Backend:  "memory",
		Timeouts: ports.StorageTimeouts{Read: 5 * time.Second, Write: 5 * time.Second},
	}, slog.New(slog.DiscardHandler))
	require.NoError(t, err)
	t.Cleanup(func() { _ = st.Close(context.Background()) })

	now := time.Now().UTC().Truncate(time.Microsecond)
	provider := createTestService(id.NewServiceID())
	provider.Secret = model.NewAbsentSecret()
	provider.TokenEndpointAuthMethod = model.TokenEndpointAuthMethodNone
	require.NoError(t, st.Services().Create(ctx, provider))
	set := &storage.PermissionSet{
		ID:            id.NewPermissionSetID(),
		Name:          "Session reader",
		ServiceScopes: []storage.ServiceScope{{ServiceID: provider.ID, Scopes: []string{"repo"}, RequirementType: storage.RequirementTypeOptional}},
		CreatedAt:     now,
		UpdatedAt:     now,
	}
	require.NoError(t, st.PermissionSets().Create(ctx, set))
	newAgent := func(name string) *storage.Agent {
		agent := &storage.Agent{
			ID:             id.NewAgentID(),
			DisplayName:    name,
			Description:    name + " of the human-scope test",
			PermissionSets: []storage.AgentPermissionSetEntry{{PermissionSetID: set.ID, RequirementType: storage.RequirementTypeOptional}},
			RedirectURIs:   []string{},
			AllowedScopes:  []string{},
			CreatedAt:      now,
			UpdatedAt:      now,
		}
		require.NoError(t, st.Agents().Create(ctx, agent))
		return agent
	}
	agentA, agentB := newAgent("Agent A"), newAgent("Agent B")
	entries := []storage.GrantedPermissionSetEntry{{PermissionSetID: set.ID, IncludedServiceIDs: []id.ServiceID{provider.ID}}}
	agentGrant := &storage.AgentGrant{Grant: storage.UserGrant{AgentID: agentA.ID, GrantedPermissionSets: entries}}
	_, err = st.AgentGrants().Save(ctx, agentGrant, nil)
	require.NoError(t, err)

	principal := id.Principal(agentA.ID.String())
	require.NoError(t, st.UserSessions().Create(ctx, &storage.UserSession{
		ID: id.NewSessionID(), Principal: principal, ServiceID: provider.ID,
		EncryptedAccessToken: []byte("ciphertext"), EncryptedRefreshToken: []byte("refresh"),
		TokenType: "Bearer", Scope: []string{"repo"},
	}))

	providerService := thirdparty.NewThirdpartyOAuth2ProviderService(st.Services(), newTestEncryption(t), newNoopBranchKeyManager(), nil, false, slog.New(slog.DiscardHandler))
	svc := oauth2session.NewOAuth2SessionService(providerService, st.UserSessions(), st.SessionRefresh(), st.UserGrants(), st.Agents(),
		newTestEncryption(t), &http.Client{}, nil, oauth2session.DefaultConfig(), slog.New(slog.DiscardHandler))

	affected, err := svc.GetSessionWithAgents(ctx, principal, provider.ID)
	require.NoError(t, err)
	assert.Empty(t, affected.DependentAgents)
	summaries, err := svc.ListUserSessions(ctx, principal)
	require.NoError(t, err)
	require.Len(t, summaries, 1)
	assert.Zero(t, summaries[0].DependentAgentCount)

	require.NoError(t, st.UserGrants().Create(ctx, &storage.UserGrant{ID: id.NewGrantID(), Principal: principal, AgentID: agentB.ID, GrantedPermissionSets: entries}))
	affected, err = svc.GetSessionWithAgents(ctx, principal, provider.ID)
	require.NoError(t, err)
	assert.Equal(t, []oauth2session.AgentInfo{{ID: agentB.ID, DisplayName: agentB.DisplayName}}, affected.DependentAgents)
	summaries, err = svc.ListUserSessions(ctx, principal)
	require.NoError(t, err)
	require.Len(t, summaries, 1)
	assert.Equal(t, 1, summaries[0].DependentAgentCount)

	require.NoError(t, svc.TerminateSession(ctx, principal, provider.ID))
	_, err = svc.GetSessionWithAgents(ctx, principal, provider.ID)
	assert.ErrorIs(t, err, oauth2session.ErrSessionNotFound)
	stored, err := st.AgentGrants().Get(ctx, agentA.ID)
	require.NoError(t, err)
	assert.Equal(t, agentGrant.Grant.ID, stored.Grant.ID)
	assert.Equal(t, agentGrant.Version, stored.Version)
}

package consent_test

import (
	"context"
	"log/slog"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	storageadapter "github.com/agentic-identity-broker/agentic-identity-broker/internal/adapters/storage"
	"github.com/agentic-identity-broker/agentic-identity-broker/internal/domain/consent"
	"github.com/agentic-identity-broker/agentic-identity-broker/internal/domain/id"
	"github.com/agentic-identity-broker/agentic-identity-broker/internal/domain/model"
	"github.com/agentic-identity-broker/agentic-identity-broker/internal/domain/storage"
	"github.com/agentic-identity-broker/agentic-identity-broker/internal/ports"
)

// humanScopeWorld holds agent A with an agent grant on one service, and the principal whose
// text equals A's UUID. Every human read below must ignore the agent grant (FR-016–FR-018).
type humanScopeWorld struct {
	st        *storageadapter.Adapter
	svc       *consent.Service
	agent     *storage.Agent
	service   id.ServiceID
	set       id.PermissionSetID
	principal id.Principal
}

func newHumanScopeWorld(t *testing.T) *humanScopeWorld {
	t.Helper()
	ctx := context.Background()
	st, err := storageadapter.NewAdapter(&ports.StorageConfig{
		Backend:  "memory",
		Timeouts: ports.StorageTimeouts{Read: 5 * time.Second, Write: 5 * time.Second},
	}, slog.New(slog.DiscardHandler))
	require.NoError(t, err)
	t.Cleanup(func() { _ = st.Close(context.Background()) })

	now := time.Now().UTC().Truncate(time.Microsecond)
	service := &model.ThirdpartyOAuth2ProviderEntity{
		ID:          id.NewServiceID(),
		DisplayName: "Human scope service",
		ClientID:    id.ClientID("human-scope-client"),
		Secret:      model.NewEncryptedSecret([]byte("opaque service secret")),
		IssuerURI:   "https://issuer.example.test",
		Endpoints: model.OAuth2Endpoints{
			TokenEndpoint:     "https://issuer.example.test/token",
			AuthorizeEndpoint: "https://issuer.example.test/authorize",
		},
		Scopes:    []model.OAuthScope{{ScopeValue: "read", Description: "Read"}},
		CreatedAt: now,
		UpdatedAt: now,
	}
	require.NoError(t, st.Services().Create(ctx, service))
	set := &storage.PermissionSet{
		ID:            id.NewPermissionSetID(),
		Name:          "Human scope reader",
		ServiceScopes: []storage.ServiceScope{{ServiceID: service.ID, Scopes: []string{"read"}, RequirementType: storage.RequirementTypeOptional}},
		CreatedAt:     now,
		UpdatedAt:     now,
	}
	require.NoError(t, st.PermissionSets().Create(ctx, set))
	agent := &storage.Agent{
		ID:             id.NewAgentID(),
		DisplayName:    "Agent A",
		Description:    "Agent whose UUID a human principal mirrors",
		PermissionSets: []storage.AgentPermissionSetEntry{{PermissionSetID: set.ID, RequirementType: storage.RequirementTypeOptional}},
		RedirectURIs:   []string{},
		AllowedScopes:  []string{},
		CreatedAt:      now,
		UpdatedAt:      now,
	}
	require.NoError(t, st.Agents().Create(ctx, agent))

	svc := consent.NewService(st.Agents(), nil, st.UserGrants(), st.UserSessions(), st.RefreshTokenSessions(), nil, slog.New(slog.DiscardHandler))
	w := &humanScopeWorld{st: st, svc: svc, agent: agent, service: service.ID, set: set.ID, principal: id.Principal(agent.ID.String())}
	w.saveAgentGrant(t)
	return w
}

func (w *humanScopeWorld) entries() []storage.GrantedPermissionSetEntry {
	return []storage.GrantedPermissionSetEntry{{PermissionSetID: w.set, IncludedServiceIDs: []id.ServiceID{w.service}}}
}

func (w *humanScopeWorld) saveAgentGrant(t *testing.T) *storage.AgentGrant {
	t.Helper()
	grant := &storage.AgentGrant{Grant: storage.UserGrant{AgentID: w.agent.ID, GrantedPermissionSets: w.entries()}}
	_, err := w.st.AgentGrants().Save(context.Background(), grant, nil)
	require.NoError(t, err)
	return grant
}

func (w *humanScopeWorld) createHumanGrant(t *testing.T) *storage.UserGrant {
	t.Helper()
	grant := &storage.UserGrant{ID: id.NewGrantID(), Principal: w.principal, AgentID: w.agent.ID, GrantedPermissionSets: w.entries()}
	require.NoError(t, w.st.UserGrants().Create(context.Background(), grant))
	return grant
}

func (w *humanScopeWorld) requireAgentGrant(t *testing.T, want *storage.AgentGrant) {
	t.Helper()
	got, err := w.st.AgentGrants().Get(context.Background(), w.agent.ID)
	require.NoError(t, err)
	assert.Equal(t, want.Grant.ID, got.Grant.ID)
	assert.Equal(t, want.Version, got.Version)
	assert.Equal(t, storage.PrincipalKindAgent, got.Grant.PrincipalKind)
}

// TestCheckConsent_IgnoresAgentGrantForSameTextHuman covers US5.1: /oauth2/authorize and OAuth2
// user impersonation see no consent for a human principal equal to the agent's UUID.
func TestCheckConsent_IgnoresAgentGrantForSameTextHuman(t *testing.T) {
	ctx := context.Background()
	w := newHumanScopeWorld(t)

	status, err := consent.CheckConsent(ctx, w.st.UserGrants(), w.st.UserSessions(), w.principal, w.agent)
	require.NoError(t, err)
	assert.Equal(t, ports.ConsentStatus{Reason: ports.ConsentGrantMissing}, status)

	status, err = w.svc.CheckConsent(ctx, w.principal, w.agent)
	require.NoError(t, err)
	assert.Equal(t, ports.ConsentGrantMissing, status.Reason)

	_, err = w.svc.VerifyAgentAccess(ctx, w.principal, w.agent.ID)
	assert.ErrorIs(t, err, consent.ErrAgentAccessDenied)
}

// TestService_HumanListingsIgnoreAgentGrant covers US5.2: delegation listings and grants for an
// agent show nothing from an agent grant, and only the human grant once the same-text human
// consents.
func TestService_HumanListingsIgnoreAgentGrant(t *testing.T) {
	ctx := context.Background()
	w := newHumanScopeWorld(t)

	delegations, err := w.svc.GetAgentDelegations(ctx, w.principal)
	require.NoError(t, err)
	assert.Empty(t, delegations)
	grants, err := w.svc.GetUserGrants(ctx, w.principal, w.agent.ID)
	require.NoError(t, err)
	assert.Empty(t, grants)
	active, err := w.svc.GetActiveGrants(ctx, w.principal, w.agent.ID)
	require.NoError(t, err)
	assert.Empty(t, active)

	human := w.createHumanGrant(t)
	delegations, err = w.svc.GetAgentDelegations(ctx, w.principal)
	require.NoError(t, err)
	require.Len(t, delegations, 1)
	assert.Equal(t, w.agent.ID, delegations[0].AgentID)
	assert.Equal(t, 1, delegations[0].ActiveGrantCount)
	grants, err = w.svc.GetUserGrants(ctx, w.principal, w.agent.ID)
	require.NoError(t, err)
	require.Len(t, grants, 1)
	assert.Equal(t, human.ID, grants[0].ID)
	active, err = w.svc.GetActiveGrants(ctx, w.principal, w.agent.ID)
	require.NoError(t, err)
	require.Len(t, active, 1)
	assert.Equal(t, human.ID, active[0].ID)
}

// TestService_RevocationAndAgentGrantDeletionStayApart covers US5.6: consent revocation never
// reaches the agent grant, and deleting the agent grant never reaches the human consent.
func TestService_RevocationAndAgentGrantDeletionStayApart(t *testing.T) {
	ctx := context.Background()

	t.Run("revoking without human consent leaves the agent grant", func(t *testing.T) {
		w := newHumanScopeWorld(t)
		agentGrant, err := w.st.AgentGrants().Get(ctx, w.agent.ID)
		require.NoError(t, err)

		assert.ErrorIs(t, w.svc.RevokeConsentForPrincipal(ctx, w.principal, w.agent.ID), consent.ErrGrantNotFound)
		require.NoError(t, w.svc.RevokeConsent(ctx, w.principal, w.agent.ID))
		w.requireAgentGrant(t, agentGrant)
	})

	t.Run("revoking the same-text human consent leaves the agent grant", func(t *testing.T) {
		w := newHumanScopeWorld(t)
		agentGrant, err := w.st.AgentGrants().Get(ctx, w.agent.ID)
		require.NoError(t, err)
		w.createHumanGrant(t)

		require.NoError(t, w.svc.RevokeConsentForPrincipal(ctx, w.principal, w.agent.ID))
		_, err = w.st.UserGrants().FindByPrincipalAndAgent(ctx, w.principal, w.agent.ID)
		assert.ErrorIs(t, err, ports.ErrNotFound)
		w.requireAgentGrant(t, agentGrant)
		status, err := consent.CheckConsent(ctx, w.st.UserGrants(), w.st.UserSessions(), w.principal, w.agent)
		require.NoError(t, err)
		assert.Equal(t, ports.ConsentGrantMissing, status.Reason)
	})

	t.Run("deleting the agent grant leaves the same-text human consent", func(t *testing.T) {
		w := newHumanScopeWorld(t)
		human := w.createHumanGrant(t)

		_, err := w.st.AgentGrants().Delete(ctx, w.agent.ID, nil)
		require.NoError(t, err)
		_, err = w.st.AgentGrants().Get(ctx, w.agent.ID)
		assert.ErrorIs(t, err, ports.ErrNotFound)

		found, err := w.st.UserGrants().FindByPrincipalAndAgent(ctx, w.principal, w.agent.ID)
		require.NoError(t, err)
		assert.Equal(t, human.ID, found.ID)
		grants, err := w.svc.GetUserGrants(ctx, w.principal, w.agent.ID)
		require.NoError(t, err)
		require.Len(t, grants, 1)
		assert.Equal(t, human.ID, grants[0].ID)
		status, err := consent.CheckConsent(ctx, w.st.UserGrants(), w.st.UserSessions(), w.principal, w.agent)
		require.NoError(t, err)
		assert.Equal(t, ports.ConsentStatus{Reason: ports.ConsentIncludedSessionMissing, ServiceID: w.service}, status)
	})
}

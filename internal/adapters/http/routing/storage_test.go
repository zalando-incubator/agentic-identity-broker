package routing_test

import (
	"context"
	"testing"

	"github.com/agentic-identity-broker/agentic-identity-broker/internal/domain/id"
	"github.com/agentic-identity-broker/agentic-identity-broker/internal/domain/model"
	"github.com/agentic-identity-broker/agentic-identity-broker/internal/domain/storage"
	"github.com/agentic-identity-broker/agentic-identity-broker/internal/ports"
	"github.com/agentic-identity-broker/agentic-identity-broker/tests/e2e/fixtures"
	"github.com/agentic-identity-broker/agentic-identity-broker/tests/storagefake"
	"github.com/agentic-identity-broker/agentic-identity-broker/tests/testutil/capabilitytest"
	"github.com/stretchr/testify/require"
)

func routingTestConfig() *ports.Config {
	cfg := fixtures.DefaultOAuth2Config()
	cfg.Storage.Backend = "postgres"
	cfg.Storage.Postgres.ConnectionURL = "postgres://unused:unused@localhost:5432/routing_test?sslmode=disable"
	return cfg
}

// routingCapabilities defines the capabilities of the permission sets that routing tests seed.
var routingCapabilities = capabilitytest.New()

type routingStorageSeed struct {
	agent    *storage.Agent
	set      *storage.PermissionSet
	provider *model.ThirdpartyOAuth2ProviderEntity
	session  *storage.UserSession
}

func newRoutingStorage(t *testing.T, seed routingStorageSeed) *storagefake.Storage {
	t.Helper()
	store := storagefake.New()
	store.Repos.Agents = &routingAgentRepository{agent: seed.agent}
	store.Repos.PermissionSets = &routingPermissionSetRepository{set: seed.set}
	store.Repos.Capabilities = routingCapabilities
	grants := &routingGrantRepository{}
	sessions := &routingSessionRepository{session: seed.session}
	store.Repos.UserGrants = grants
	store.Repos.UserGrantQueries = grants
	store.Repos.UserSessions = sessions
	store.Repos.UserSessionQueries = sessions
	if seed.provider != nil {
		require.NoError(t, store.Repos.Services.Create(t.Context(), seed.provider.Copy()))
	}
	return store
}

type routingAgentRepository struct {
	ports.AgentRepository
	agent *storage.Agent
}

func (r *routingAgentRepository) Create(_ context.Context, agent *storage.Agent) error {
	r.agent = agent.Copy()
	return nil
}

func (r *routingAgentRepository) Get(_ context.Context, agentID id.AgentID) (*storage.Agent, error) {
	if r.agent != nil && r.agent.ID == agentID {
		return r.agent.Copy(), nil
	}
	return nil, ports.ErrNotFound
}

func (r *routingAgentRepository) GetByExternalID(_ context.Context, externalID id.ExternalID) (*storage.Agent, error) {
	if r.agent != nil && r.agent.ExternalID != nil && *r.agent.ExternalID == externalID {
		return r.agent.Copy(), nil
	}
	return nil, ports.ErrNotFound
}

func (r *routingAgentRepository) List(context.Context) ([]*storage.Agent, error) {
	if r.agent == nil {
		return nil, nil
	}
	return []*storage.Agent{r.agent.Copy()}, nil
}

func (r *routingAgentRepository) Delete(_ context.Context, agentID id.AgentID) (bool, error) {
	if r.agent == nil || r.agent.ID != agentID {
		return false, nil
	}
	r.agent = nil
	return true, nil
}

type routingPermissionSetRepository struct {
	ports.PermissionSetRepository
	set *storage.PermissionSet
}

func (r *routingPermissionSetRepository) GetByIDs(_ context.Context, ids []id.PermissionSetID) ([]*storage.PermissionSet, error) {
	for _, setID := range ids {
		if r.set != nil && r.set.ID == setID {
			return []*storage.PermissionSet{r.set.Copy()}, nil
		}
	}
	return nil, nil
}

type routingSessionRepository struct {
	ports.UserSessionRepository
	session *storage.UserSession
}

func (r routingSessionRepository) ListActiveByPrincipal(_ context.Context, principal id.Principal) ([]*storage.UserSession, error) {
	if r.session != nil && r.session.Principal == principal {
		session := *r.session
		return []*storage.UserSession{&session}, nil
	}
	return nil, nil
}

type routingGrantRepository struct {
	ports.UserGrantRepository
	grant *storage.UserGrant
}

func (r *routingGrantRepository) Create(_ context.Context, grant *storage.UserGrant) error {
	r.grant = grant.Copy()
	return nil
}

func (r *routingGrantRepository) FindByPrincipalAndAgent(_ context.Context, principal id.Principal, agentID id.AgentID) (*storage.UserGrant, error) {
	if r.grant != nil && r.grant.Principal == principal && r.grant.AgentID == agentID {
		return r.grant.Copy(), nil
	}
	return nil, nil
}

func (r *routingGrantRepository) ListByPrincipalAndAgent(ctx context.Context, principal id.Principal, agentID id.AgentID) ([]*storage.UserGrant, error) {
	panic("unexpected ListByPrincipalAndAgent")
}

func (r *routingGrantRepository) ListByPrincipal(ctx context.Context, principal id.Principal) ([]storage.UserGrant, error) {
	panic("unexpected ListByPrincipal")
}

func (r *routingGrantRepository) CountAgentsByPrincipalAndServiceID(ctx context.Context, principal id.Principal, serviceID id.ServiceID) (int, error) {
	panic("unexpected CountAgentsByPrincipalAndServiceID")
}

func (r *routingGrantRepository) ListByPrincipalAndServiceID(ctx context.Context, principal id.Principal, serviceID id.ServiceID) ([]id.AgentID, error) {
	panic("unexpected ListByPrincipalAndServiceID")
}

func (r *routingSessionRepository) ListByPrincipal(ctx context.Context, principal id.Principal) ([]*storage.UserSession, error) {
	panic("unexpected ListByPrincipal")
}

func (r *routingSessionRepository) ListSummariesByPrincipal(ctx context.Context, principal id.Principal) ([]*storage.UserSessionSummary, error) {
	panic("unexpected ListSummariesByPrincipal")
}

func (r *routingSessionRepository) ListActiveServiceIDsByPrincipal(ctx context.Context, principal id.Principal) ([]id.ServiceID, error) {
	panic("unexpected ListActiveServiceIDsByPrincipal")
}

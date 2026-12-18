package consent

import (
	"context"

	"github.com/agentic-identity-broker/agentic-identity-broker/internal/domain/id"
	"github.com/agentic-identity-broker/agentic-identity-broker/internal/domain/model"
	"github.com/agentic-identity-broker/agentic-identity-broker/internal/domain/storage"
	"github.com/agentic-identity-broker/agentic-identity-broker/internal/ports"
)

type consentAgentRepository struct {
	ports.AgentRepository
	agent *storage.Agent
}

func (r *consentAgentRepository) Create(_ context.Context, agent *storage.Agent) error {
	r.agent = agent.Copy()
	return nil
}

func (r *consentAgentRepository) Get(_ context.Context, agentID id.AgentID) (*storage.Agent, error) {
	if r.agent == nil || r.agent.ID != agentID {
		return nil, ports.ErrNotFound
	}
	return r.agent.Copy(), nil
}

type consentProviderRepository struct {
	ports.ThirdpartyOAuth2ProviderRepository
	services map[id.ServiceID]*model.ThirdpartyOAuth2ProviderEntity
}

func (r *consentProviderRepository) Create(_ context.Context, service *model.ThirdpartyOAuth2ProviderEntity) error {
	if r.services == nil {
		r.services = make(map[id.ServiceID]*model.ThirdpartyOAuth2ProviderEntity)
	}
	r.services[service.ID] = service.Copy()
	return nil
}

func (r *consentProviderRepository) GetByIDs(_ context.Context, serviceIDs []id.ServiceID) ([]*model.ThirdpartyOAuth2ProviderEntity, error) {
	var services []*model.ThirdpartyOAuth2ProviderEntity
	for _, serviceID := range serviceIDs {
		if service, ok := r.services[serviceID]; ok {
			services = append(services, service.Copy())
		}
	}
	return services, nil
}

type consentGrantRepository struct {
	ports.UserGrantRepository
	grant *storage.UserGrant
}

func (r *consentGrantRepository) Create(_ context.Context, grant *storage.UserGrant) error {
	r.grant = grant.Copy()
	return nil
}

func (r *consentGrantRepository) Update(ctx context.Context, grant *storage.UserGrant) error {
	if r.grant == nil || r.grant.ID != grant.ID {
		return ports.ErrNotFound
	}
	return r.Create(ctx, grant)
}

func (r *consentGrantRepository) FindByPrincipalAndAgent(_ context.Context, principal id.Principal, agentID id.AgentID) (*storage.UserGrant, error) {
	if r.grant != nil && r.grant.Principal == principal && r.grant.AgentID == agentID {
		return r.grant.Copy(), nil
	}
	return nil, nil
}

func (r *consentGrantRepository) ListByPrincipalAndAgent(ctx context.Context, principal id.Principal, agentID id.AgentID) ([]*storage.UserGrant, error) {
	grant, err := r.FindByPrincipalAndAgent(ctx, principal, agentID)
	if grant == nil || err != nil {
		return nil, err
	}
	return []*storage.UserGrant{grant}, nil
}

func (r *consentGrantRepository) DeleteByPrincipalAndAgentID(ctx context.Context, principal id.Principal, agentID id.AgentID) (*storage.UserGrant, error) {
	grant, err := r.FindByPrincipalAndAgent(ctx, principal, agentID)
	if err != nil {
		return nil, err
	}
	if grant == nil {
		return nil, ports.ErrNotFound
	}
	r.grant = nil
	return grant, nil
}

type consentSessionRepository struct {
	ports.UserSessionRepository
	active []*storage.UserSession
}

func (r *consentSessionRepository) Create(_ context.Context, session *storage.UserSession) error {
	r.active = append(r.active, session)
	return nil
}

func (r *consentSessionRepository) ListActiveByPrincipal(_ context.Context, principal id.Principal) ([]*storage.UserSession, error) {
	var sessions []*storage.UserSession
	for _, session := range r.active {
		if session.Principal == principal {
			sessions = append(sessions, session)
		}
	}
	return sessions, nil
}

func (r *consentSessionRepository) ListActiveServiceIDsByPrincipal(ctx context.Context, principal id.Principal) ([]id.ServiceID, error) {
	sessions, err := r.ListActiveByPrincipal(ctx, principal)
	serviceIDs := make([]id.ServiceID, 0, len(sessions))
	for _, session := range sessions {
		serviceIDs = append(serviceIDs, session.ServiceID)
	}
	return serviceIDs, err
}

type emptyConsentRefreshSessions struct {
	ports.RefreshTokenSessionRepository
}

func (emptyConsentRefreshSessions) RevokeByPrincipalAndAgent(context.Context, id.Principal, id.AgentID) (int, error) {
	return 0, nil
}

// Expose the same doubles to the external-package integration tests.
type (
	TestAgentRepository    = consentAgentRepository
	TestGrantRepository    = consentGrantRepository
	TestProviderRepository = consentProviderRepository
	TestSessionRepository  = consentSessionRepository
)

func (r *consentGrantRepository) ListByPrincipal(ctx context.Context, principal id.Principal) ([]storage.UserGrant, error) {
	panic("unexpected ListByPrincipal")
}

func (r *consentGrantRepository) CountAgentsByPrincipalAndServiceID(ctx context.Context, principal id.Principal, serviceID id.ServiceID) (int, error) {
	panic("unexpected CountAgentsByPrincipalAndServiceID")
}

func (r *consentGrantRepository) ListByPrincipalAndServiceID(ctx context.Context, principal id.Principal, serviceID id.ServiceID) ([]id.AgentID, error) {
	panic("unexpected ListByPrincipalAndServiceID")
}

func (r *consentSessionRepository) ListByPrincipal(ctx context.Context, principal id.Principal) ([]*storage.UserSession, error) {
	panic("unexpected ListByPrincipal")
}

func (r *consentSessionRepository) ListSummariesByPrincipal(ctx context.Context, principal id.Principal) ([]*storage.UserSessionSummary, error) {
	panic("unexpected ListSummariesByPrincipal")
}

package routing_test

import (
	"context"
	"sync"
	"time"

	"github.com/agentic-identity-broker/agentic-identity-broker/internal/app"
	"github.com/agentic-identity-broker/agentic-identity-broker/internal/domain/domainevent"
	"github.com/agentic-identity-broker/agentic-identity-broker/internal/domain/id"
	"github.com/agentic-identity-broker/agentic-identity-broker/internal/domain/model"
	"github.com/agentic-identity-broker/agentic-identity-broker/internal/domain/storage"
	"github.com/agentic-identity-broker/agentic-identity-broker/internal/ports"
	"github.com/agentic-identity-broker/agentic-identity-broker/tests/e2e/fixtures"
)

func routingTestConfig() *ports.Config {
	cfg := fixtures.DefaultOAuth2Config()
	cfg.Storage.Backend = "postgres"
	cfg.Storage.Postgres.ConnectionURL = "postgres://unused:unused@localhost:5432/routing_test?sslmode=disable"
	return cfg
}

type fakeAppStorage struct {
	app.Storage
	agents   routingAgentRepository
	sets     routingPermissionSetRepository
	keys     routingSigningKeyRepository
	grants   routingGrantRepository
	provider *model.ThirdpartyOAuth2ProviderEntity
	session  *storage.UserSession
}

func (s *fakeAppStorage) Agents() ports.AgentRepository                 { return &s.agents }
func (s *fakeAppStorage) PermissionSets() ports.PermissionSetRepository { return &s.sets }
func (s *fakeAppStorage) Services() ports.ThirdpartyOAuth2ProviderRepository {
	return routingProviderRepository{provider: s.provider}
}
func (*fakeAppStorage) DiscoveryStatusWriter() ports.ThirdpartyOAuth2ProviderDiscoveryStatusWriter {
	return struct {
		ports.ThirdpartyOAuth2ProviderDiscoveryStatusWriter
	}{}
}
func (*fakeAppStorage) ServiceAccounts() ports.ServiceAccountRepository { return nil }
func (s *fakeAppStorage) UserGrants() ports.UserGrantRepository         { return &s.grants }
func (s *fakeAppStorage) UserSessions() ports.UserSessionRepository {
	return routingSessionRepository{session: s.session}
}
func (*fakeAppStorage) SessionRefresh() ports.UserSessionRefreshRepository { return nil }
func (*fakeAppStorage) SessionExpiry() ports.UserSessionExpiryRepository {
	return emptyRoutingSessionExpiry{}
}
func (*fakeAppStorage) ToolApprovals() ports.ToolApprovalRepository { return nil }
func (*fakeAppStorage) ToolApprovalQueries() ports.ToolApprovalQueryRepository {
	return emptyRoutingApprovals{}
}
func (*fakeAppStorage) ToolApprovalMetrics() ports.ToolApprovalMetricsRepository {
	return emptyRoutingApprovals{}
}
func (*fakeAppStorage) ApprovalSyncState() ports.ApprovalSyncStateRepository      { return nil }
func (*fakeAppStorage) RefreshTokenSessions() ports.RefreshTokenSessionRepository { return nil }
func (s *fakeAppStorage) SigningKeys() ports.SigningKeyRepository                 { return &s.keys }
func (s *fakeAppStorage) SigningKeyBootstrapCoordinator() ports.SigningKeyBootstrapCoordinator {
	return &s.keys
}
func (*fakeAppStorage) DomainEventReferences() ports.DomainEventReferenceReader {
	return routingDomainEventReferenceReader{}
}

type routingDomainEventReferenceReader struct{}

func (routingDomainEventReferenceReader) GetReferences(context.Context, ports.DomainEventReferenceLookup) ([]domainevent.Reference, error) {
	return nil, nil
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

type routingProviderRepository struct {
	ports.ThirdpartyOAuth2ProviderRepository
	provider *model.ThirdpartyOAuth2ProviderEntity
}

func (r routingProviderRepository) List(context.Context) ([]*model.ThirdpartyOAuth2ProviderEntity, error) {
	if r.provider == nil {
		return nil, nil
	}
	return []*model.ThirdpartyOAuth2ProviderEntity{r.provider.Copy()}, nil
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

type emptyRoutingSessionExpiry struct{}

func (emptyRoutingSessionExpiry) ListExpiringSessions(context.Context, time.Time, storage.SessionExpiryCursor, int) ([]*storage.UserSession, error) {
	return nil, nil
}

type emptyRoutingApprovals struct {
	ports.ToolApprovalQueryRepository
	ports.ToolApprovalMetricsRepository
}

func (emptyRoutingApprovals) ListAllActive(context.Context, *id.Principal, []string) ([]*storage.ToolApproval, error) {
	return nil, nil
}

func (emptyRoutingApprovals) CountPendingByAgent(context.Context) (map[id.AgentID]int, error) {
	return nil, nil
}

type routingSigningKeyRepository struct {
	ports.SigningKeyRepository
	bootstrap sync.Mutex
	keys      []storage.SigningKey
}

func (r *routingSigningKeyRepository) WithBootstrapLock(ctx context.Context, fn func(context.Context) error) error {
	r.bootstrap.Lock()
	defer r.bootstrap.Unlock()
	return fn(ctx)
}

func (r *routingSigningKeyRepository) CountActiveInDomain(_ context.Context, domain storage.KeyDomain) (int, error) {
	count := 0
	for _, key := range r.keys {
		if key.KeyDomain == domain {
			count++
		}
	}
	return count, nil
}

func (r *routingSigningKeyRepository) ListActiveInDomain(_ context.Context, domain storage.KeyDomain) ([]*storage.SigningKey, error) {
	var keys []*storage.SigningKey
	for _, key := range r.keys {
		if key.KeyDomain == domain {
			keys = append(keys, &key)
		}
	}
	return keys, nil
}

func (r *routingSigningKeyRepository) CreateAndSetCurrent(_ context.Context, key *storage.SigningKey) error {
	r.demote(key.KeyDomain)
	key.IsCurrent = true
	r.keys = append(r.keys, *key)
	return nil
}

func (r *routingSigningKeyRepository) SetCurrentInDomain(_ context.Context, domain storage.KeyDomain, kid id.KeyID, activatesAt time.Time) (*storage.SigningKey, error) {
	for i, key := range r.keys {
		if key.KeyDomain == domain && key.KID == kid {
			r.demote(domain)
			key.IsCurrent, key.ActivatesAt = true, activatesAt
			r.keys[i] = key
			return &key, nil
		}
	}
	return nil, ports.ErrNotFound
}

func (r *routingSigningKeyRepository) demote(domain storage.KeyDomain) {
	for i := range r.keys {
		if r.keys[i].KeyDomain == domain {
			r.keys[i].IsCurrent = false
		}
	}
}

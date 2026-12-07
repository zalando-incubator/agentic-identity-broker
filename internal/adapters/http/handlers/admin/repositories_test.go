package admin

import (
	"context"
	"maps"
	"slices"
	"strings"

	"github.com/agentic-identity-broker/agentic-identity-broker/internal/domain/id"
	"github.com/agentic-identity-broker/agentic-identity-broker/internal/domain/model"
	"github.com/agentic-identity-broker/agentic-identity-broker/internal/domain/storage"
	"github.com/agentic-identity-broker/agentic-identity-broker/internal/ports"
)

type adminProviderRepository struct {
	ports.ThirdpartyOAuth2ProviderRepository
	services map[id.ServiceID]*model.ThirdpartyOAuth2ProviderEntity
}

func newAdminProviderRepository() *adminProviderRepository {
	return &adminProviderRepository{services: make(map[id.ServiceID]*model.ThirdpartyOAuth2ProviderEntity)}
}

func (r *adminProviderRepository) Create(_ context.Context, service *model.ThirdpartyOAuth2ProviderEntity) error {
	service.Version = 1
	r.services[service.ID] = service.Copy()
	return nil
}

func (r *adminProviderRepository) Get(_ context.Context, serviceID id.ServiceID) (*model.ThirdpartyOAuth2ProviderEntity, error) {
	if service := r.services[serviceID]; service != nil {
		return service.Copy(), nil
	}
	return nil, storage.NewStorageError("GetService", storage.ErrorKindNotFound, ports.ErrNotFound, "service not found")
}

func (r *adminProviderRepository) GetByCanonicalID(_ context.Context, canonicalID string) (*model.ThirdpartyOAuth2ProviderEntity, error) {
	for _, service := range r.services {
		if service.CanonicalID != nil && *service.CanonicalID == canonicalID {
			return service.Copy(), nil
		}
	}
	return nil, storage.NewStorageError("GetServiceByCanonicalID", storage.ErrorKindNotFound, ports.ErrNotFound, "service not found")
}

func (r *adminProviderRepository) GetCanonicalIDs(_ context.Context, serviceIDs []id.ServiceID) (map[id.ServiceID]string, error) {
	canonicalIDs := make(map[id.ServiceID]string, len(serviceIDs))
	for _, serviceID := range serviceIDs {
		if service := r.services[serviceID]; service != nil && service.CanonicalID != nil {
			canonicalIDs[serviceID] = *service.CanonicalID
		}
	}
	return canonicalIDs, nil
}

func (r *adminProviderRepository) List(context.Context) ([]*model.ThirdpartyOAuth2ProviderEntity, error) {
	services := make([]*model.ThirdpartyOAuth2ProviderEntity, 0, len(r.services))
	for _, service := range r.services {
		services = append(services, service.Copy())
	}
	return services, nil
}

func (r *adminProviderRepository) Update(_ context.Context, service *model.ThirdpartyOAuth2ProviderEntity, expectedVersion *int64) error {
	previous := r.services[service.ID]
	if previous == nil {
		return storage.NewStorageError("UpdateService", storage.ErrorKindNotFound, ports.ErrNotFound, "service not found")
	}
	if expectedVersion != nil && previous.Version != *expectedVersion {
		return storage.NewStorageError("UpdateService", storage.ErrorKindConflict, nil, "service version is stale")
	}
	service.Version = previous.Version + 1
	service.CreatedAt = previous.CreatedAt
	if service.AuthorizationParams == nil {
		service.AuthorizationParams = maps.Clone(previous.AuthorizationParams)
	}
	r.services[service.ID] = service.Copy()
	return nil
}

type metadataAgentRepository struct {
	ports.AgentRepository
	agents []*storage.Agent
}

func (r *metadataAgentRepository) Create(_ context.Context, agent *storage.Agent) error {
	r.agents = append(r.agents, agent.Copy())
	return nil
}

func (r *metadataAgentRepository) Get(_ context.Context, agentID id.AgentID) (*storage.Agent, error) {
	for _, agent := range r.agents {
		if agent.ID == agentID {
			return agent.Copy(), nil
		}
	}
	return nil, ports.ErrNotFound
}

func (r *metadataAgentRepository) GetByExternalID(_ context.Context, externalID id.ExternalID) (*storage.Agent, error) {
	for _, agent := range r.agents {
		if agent.ExternalID != nil && *agent.ExternalID == externalID {
			return agent.Copy(), nil
		}
	}
	return nil, ports.ErrNotFound
}

func (r *metadataAgentRepository) List(context.Context) ([]*storage.Agent, error) {
	agents := make([]*storage.Agent, 0, len(r.agents))
	for _, agent := range r.agents {
		agents = append(agents, agent.Copy())
	}
	return agents, nil
}

func (r *metadataAgentRepository) Update(_ context.Context, agent *storage.Agent) error {
	for i, existing := range r.agents {
		if existing.ID == agent.ID {
			r.agents[i] = agent.Copy()
			return nil
		}
	}
	return ports.ErrNotFound
}

type metadataPermissionSetRepository struct {
	ports.PermissionSetRepository
	sets []*storage.PermissionSet
}

func (r *metadataPermissionSetRepository) Create(_ context.Context, set *storage.PermissionSet) error {
	r.sets = append(r.sets, set.Copy())
	return nil
}

func (r *metadataPermissionSetRepository) Get(_ context.Context, setID id.PermissionSetID) (*storage.PermissionSet, error) {
	for _, set := range r.sets {
		if set.ID == setID {
			return set.Copy(), nil
		}
	}
	return nil, ports.ErrNotFound
}

func (r *metadataPermissionSetRepository) GetByIDs(ctx context.Context, setIDs []id.PermissionSetID) ([]*storage.PermissionSet, error) {
	var sets []*storage.PermissionSet
	for _, setID := range setIDs {
		if set, err := r.Get(ctx, setID); err == nil {
			sets = append(sets, set)
		}
	}
	return sets, nil
}

func (r *metadataPermissionSetRepository) Update(_ context.Context, set *storage.PermissionSet) error {
	for i, existing := range r.sets {
		if existing.ID == set.ID {
			r.sets[i] = set.Copy()
			return nil
		}
	}
	return ports.ErrNotFound
}

func (r *metadataPermissionSetRepository) List(_ context.Context, serviceID id.ServiceID) ([]*storage.PermissionSet, error) {
	var sets []*storage.PermissionSet
	for _, set := range r.sets {
		if serviceID.IsZero() || slices.ContainsFunc(set.ServiceScopes, func(scope storage.ServiceScope) bool { return scope.ServiceID == serviceID }) {
			sets = append(sets, set.Copy())
		}
	}
	return sets, nil
}

type adminServiceAccountRepository struct {
	ports.ServiceAccountRepository
	accounts map[id.ServiceAccountID]model.ServiceAccount
}

func (r *adminServiceAccountRepository) Create(ctx context.Context, account *model.ServiceAccount) error {
	if err := r.checkCanonicalID(ctx, account); err != nil {
		return err
	}
	account.Version = 1
	r.accounts[account.ID] = *account
	return nil
}

func (r *adminServiceAccountRepository) Get(_ context.Context, serviceID id.ServiceID, accountID id.ServiceAccountID) (*model.ServiceAccount, error) {
	if account, ok := r.accounts[accountID]; ok && account.ServiceID == serviceID {
		return &account, nil
	}
	return nil, storage.NewStorageError("GetServiceAccount", storage.ErrorKindNotFound, ports.ErrNotFound, "service account not found")
}

func (r *adminServiceAccountRepository) GetByCanonicalID(_ context.Context, serviceID id.ServiceID, canonicalID string) (*model.ServiceAccount, error) {
	for _, account := range r.accounts {
		if account.ServiceID == serviceID && account.CanonicalID == canonicalID {
			return &account, nil
		}
	}
	return nil, storage.NewStorageError("GetServiceAccountByCanonicalID", storage.ErrorKindNotFound, ports.ErrNotFound, "service account not found")
}

func (r *adminServiceAccountRepository) ListByService(_ context.Context, serviceID id.ServiceID) ([]*model.ServiceAccount, error) {
	var accounts []*model.ServiceAccount
	for _, account := range r.accounts {
		if account.ServiceID == serviceID {
			accounts = append(accounts, &account)
		}
	}
	slices.SortFunc(accounts, func(a, b *model.ServiceAccount) int { return strings.Compare(a.CanonicalID, b.CanonicalID) })
	return accounts, nil
}

func (r *adminServiceAccountRepository) Update(ctx context.Context, account *model.ServiceAccount, expectedVersion *int64) error {
	previous, err := r.getAtVersion(ctx, account.ServiceID, account.ID, expectedVersion)
	if err != nil {
		return err
	}
	if err := r.checkCanonicalID(ctx, account); err != nil {
		return err
	}
	account.Version = previous.Version + 1
	r.accounts[account.ID] = *account
	return nil
}

func (r *adminServiceAccountRepository) Delete(ctx context.Context, serviceID id.ServiceID, accountID id.ServiceAccountID, expectedVersion *int64) error {
	if _, err := r.getAtVersion(ctx, serviceID, accountID, expectedVersion); err != nil {
		return err
	}
	delete(r.accounts, accountID)
	return nil
}

func (r *adminServiceAccountRepository) getAtVersion(ctx context.Context, serviceID id.ServiceID, accountID id.ServiceAccountID, expectedVersion *int64) (*model.ServiceAccount, error) {
	account, err := r.Get(ctx, serviceID, accountID)
	if err == nil && expectedVersion != nil && *expectedVersion != account.Version {
		return nil, storage.NewStorageError("ServiceAccountVersion", storage.ErrorKindConflict, ports.ErrServiceAccountVersionMismatch, "service account version is stale")
	}
	return account, err
}

func (r *adminServiceAccountRepository) checkCanonicalID(ctx context.Context, account *model.ServiceAccount) error {
	previous, _ := r.GetByCanonicalID(ctx, account.ServiceID, account.CanonicalID)
	if previous != nil && previous.ID != account.ID {
		return storage.NewStorageError("ServiceAccountCanonicalID", storage.ErrorKindConflict, ports.ErrServiceAccountCanonicalIDConflict, "canonical_id already exists")
	}
	return nil
}

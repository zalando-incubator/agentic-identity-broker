package oauth2session_test

import (
	"context"
	"maps"
	"slices"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/agentic-identity-broker/agentic-identity-broker/internal/domain/capability"
	"github.com/agentic-identity-broker/agentic-identity-broker/internal/domain/id"
	"github.com/agentic-identity-broker/agentic-identity-broker/internal/domain/model"
	"github.com/agentic-identity-broker/agentic-identity-broker/internal/domain/storage"
	"github.com/agentic-identity-broker/agentic-identity-broker/internal/domain/thirdparty"
	"github.com/agentic-identity-broker/agentic-identity-broker/internal/ports"
	"github.com/agentic-identity-broker/agentic-identity-broker/tests/testutil/capabilitytest"
	"github.com/stretchr/testify/require"
)

// Embedded ports leave unrelated methods unavailable in these fixtures.
type testProviderRepository struct {
	ports.ThirdpartyOAuth2ProviderRepository
	ports.ThirdpartyOAuth2ProviderCanonicalIDRepository
	mu        sync.RWMutex
	providers map[id.ServiceID]*model.ThirdpartyOAuth2ProviderEntity
	history   map[id.ServiceID][]model.ClientIdentityChange
	// getErr, when set, fails each Get; gets counts the Get calls.
	getErr error
	gets   int
}

func (r *testProviderRepository) Create(_ context.Context, provider *model.ThirdpartyOAuth2ProviderEntity) error {
	r.mu.Lock()
	defer r.mu.Unlock()
	if r.providers[provider.ID] != nil {
		return storage.NewStorageError("Create", storage.ErrorKindConflict, nil, "provider already exists")
	}
	if err := provider.ValidateStoredClientAuthentication(); err != nil {
		return err
	}
	if r.providers == nil {
		r.providers = make(map[id.ServiceID]*model.ThirdpartyOAuth2ProviderEntity)
	}
	provider.Version = 1
	if provider.CredentialSource == "" {
		provider.CredentialSource = model.CredentialSourceStored
	}
	r.providers[provider.ID] = storedTestProvider(provider)
	return nil
}

func (r *testProviderRepository) Get(_ context.Context, serviceID id.ServiceID) (*model.ThirdpartyOAuth2ProviderEntity, error) {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.gets++
	if r.getErr != nil {
		return nil, r.getErr
	}
	if provider := r.providers[serviceID]; provider != nil {
		return provider.Copy(), nil
	}
	return nil, storage.NewStorageError("Get", storage.ErrorKindNotFound, ports.ErrNotFound, "provider not found")
}

func (r *testProviderRepository) GetByIDs(_ context.Context, ids []id.ServiceID) ([]*model.ThirdpartyOAuth2ProviderEntity, error) {
	r.mu.RLock()
	defer r.mu.RUnlock()
	seen := make(map[id.ServiceID]bool, len(ids))
	var providers []*model.ThirdpartyOAuth2ProviderEntity
	for _, serviceID := range ids {
		if provider := r.providers[serviceID]; provider != nil && !seen[serviceID] {
			providers = append(providers, provider.Copy())
			seen[serviceID] = true
		}
	}
	return providers, nil
}

func (r *testProviderRepository) GetByCanonicalID(_ context.Context, canonicalID string) (*model.ThirdpartyOAuth2ProviderEntity, error) {
	r.mu.RLock()
	defer r.mu.RUnlock()
	for _, provider := range r.providers {
		if provider != nil && provider.CanonicalID != nil && *provider.CanonicalID == canonicalID {
			return provider.Copy(), nil
		}
	}
	return nil, storage.NewStorageError("GetByCanonicalID", storage.ErrorKindNotFound, ports.ErrNotFound, "provider not found")
}

func (r *testProviderRepository) GetCanonicalIDs(_ context.Context, ids []id.ServiceID) (map[id.ServiceID]string, error) {
	r.mu.RLock()
	defer r.mu.RUnlock()
	canonicalIDs := make(map[id.ServiceID]string)
	for _, serviceID := range ids {
		if provider := r.providers[serviceID]; provider != nil && provider.CanonicalID != nil {
			canonicalIDs[serviceID] = *provider.CanonicalID
		}
	}
	return canonicalIDs, nil
}

func (r *testProviderRepository) Update(_ context.Context, provider *model.ThirdpartyOAuth2ProviderEntity, expectedVersion *int64) error {
	r.mu.Lock()
	defer r.mu.Unlock()
	current := r.providers[provider.ID]
	if current == nil {
		return storage.NewStorageError("Update", storage.ErrorKindNotFound, ports.ErrNotFound, "provider not found")
	}
	if expectedVersion != nil && current.Version != *expectedVersion {
		return storage.NewStorageError("Update", storage.ErrorKindConflict, nil, "provider version does not match")
	}
	if err := provider.ValidateStoredClientAuthentication(); err != nil {
		return err
	}
	if provider.CredentialSource == "" {
		provider.CredentialSource = current.CredentialSource
	}
	if provider.AuthorizationParams == nil {
		provider.AuthorizationParams = maps.Clone(current.AuthorizationParams)
	}
	provider.CredentialSourceTransitioned = current.CredentialSourceTransitioned || provider.CredentialSource != current.CredentialSource
	provider.CreatedAt = current.CreatedAt
	provider.Version = current.Version + 1
	r.providers[provider.ID] = storedTestProvider(provider)
	return nil
}

func (r *testProviderRepository) UpdateWithClientIdentityChange(ctx context.Context, provider *model.ThirdpartyOAuth2ProviderEntity, expectedVersion int64, current id.ClientID, changedAt time.Time) error {
	if err := r.Update(ctx, provider, &expectedVersion); err != nil {
		return err
	}
	r.mu.Lock()
	defer r.mu.Unlock()
	stored := r.providers[provider.ID]
	stored.ClientIdentityEpoch++
	provider.ClientIdentityEpoch = stored.ClientIdentityEpoch
	if r.history == nil {
		r.history = make(map[id.ServiceID][]model.ClientIdentityChange)
	}
	r.history[provider.ID] = append(r.history[provider.ID], model.ClientIdentityChange{Epoch: stored.ClientIdentityEpoch, ClientID: current, ChangedAt: changedAt})
	return nil
}

// ReplaceCredential satisfies the scoped writer. The fake keeps one row, so it reuses the full-row write.
func (r *testProviderRepository) ReplaceCredential(ctx context.Context, provider *model.ThirdpartyOAuth2ProviderEntity, expectedVersion int64, change *model.ClientIdentityChange) error {
	if change != nil {
		return r.UpdateWithClientIdentityChange(ctx, provider, expectedVersion, change.ClientID, change.ChangedAt)
	}
	return r.Update(ctx, provider, &expectedVersion)
}

func (r *testProviderRepository) UpdateConfiguration(ctx context.Context, provider *model.ThirdpartyOAuth2ProviderEntity, expectedVersion int64) error {
	return r.Update(ctx, provider, &expectedVersion)
}

var _ ports.ThirdpartyOAuth2ProviderScopedWriter = (*testProviderRepository)(nil)

func inlineCredential(clientID id.ClientID, secret string) model.ServiceCredentialWrite {
	return model.ServiceCredentialWrite{CredentialSource: model.CredentialSourceStored, ClientID: &clientID, Secret: model.NewPlaintextSecret(secret), SecretStated: true}
}

// replaceCredential applies write at the stored version, as an operator does.
func replaceCredential(t *testing.T, providers *thirdparty.ThirdpartyOAuth2ProviderService, serviceID id.ServiceID, write model.ServiceCredentialWrite) {
	t.Helper()
	stored, err := providers.Describe(t.Context(), serviceID)
	require.NoError(t, err)
	_, err = providers.ReplaceCredential(t.Context(), "operator@example.com", serviceID, write, stored.Version)
	require.NoError(t, err)
}

// moveTokenEndpoint states the credential again for another token endpoint, which a
// configuration write cannot change while the service holds a client secret.
func moveTokenEndpoint(t *testing.T, providers *thirdparty.ThirdpartyOAuth2ProviderService, provider *model.ThirdpartyOAuth2ProviderEntity, tokenEndpoint string) {
	t.Helper()
	write := inlineCredential(provider.ClientID, "test-client-secret")
	endpoints := provider.Endpoints
	endpoints.TokenEndpoint = tokenEndpoint
	write.Endpoints = &endpoints
	replaceCredential(t, providers, provider.ID, write)
}

// clientIdentitySuperseded applies the derived rule as the PostgreSQL session reads do.
func (r *testProviderRepository) clientIdentitySuperseded(session *storage.UserSession) bool {
	if r == nil {
		return false
	}
	r.mu.RLock()
	defer r.mu.RUnlock()
	provider := r.providers[session.ServiceID]
	if provider == nil {
		return false
	}
	source := provider.CredentialSource
	if source == "" {
		source = model.CredentialSourceStored
	}
	var after []model.ClientIdentityChange
	for _, change := range r.history[session.ServiceID] {
		if change.Epoch > session.ClientIdentityEpoch {
			after = append(after, change)
		}
	}
	return storage.ClientIdentitySuperseded(session.UpstreamClientID, session.ClientIdentityEpoch, storage.ServiceClientIdentity{CredentialSource: source, ClientID: provider.ClientID}, after)
}

func storedTestProvider(provider *model.ThirdpartyOAuth2ProviderEntity) *model.ThirdpartyOAuth2ProviderEntity {
	stored := provider.Copy()
	stored.ClientRegistrationProvided = false
	stored.CredentialSourceProvided = false
	stored.ClientIDProvided = false
	stored.IconSVGProvided = false
	return stored
}

type testAgentRepository struct {
	ports.AgentRepository
	agents map[id.AgentID]*storage.Agent
}

func (r *testAgentRepository) Create(_ context.Context, agent *storage.Agent) error {
	if r.agents == nil {
		r.agents = make(map[id.AgentID]*storage.Agent)
	}
	r.agents[agent.ID] = agent.Copy()
	return nil
}

func (r *testAgentRepository) Get(_ context.Context, agentID id.AgentID) (*storage.Agent, error) {
	if agent := r.agents[agentID]; agent != nil {
		return agent.Copy(), nil
	}
	return nil, ports.ErrNotFound
}

type testGrantRepository struct {
	ports.UserGrantRepository
	grants map[id.Principal]map[id.AgentID]*storage.UserGrant
	// capabilities derives the services a grant includes from its granted capabilities.
	capabilities *capabilitytest.Catalog
}

func (r *testGrantRepository) Create(_ context.Context, grant *storage.UserGrant) error {
	if r.grants == nil {
		r.grants = make(map[id.Principal]map[id.AgentID]*storage.UserGrant)
	}
	if r.grants[grant.Principal] == nil {
		r.grants[grant.Principal] = make(map[id.AgentID]*storage.UserGrant)
	}
	if grant.ID.IsZero() {
		grant.ID = id.NewGrantID()
	}
	r.grants[grant.Principal][grant.AgentID] = grant.Copy()
	return nil
}

func (r *testGrantRepository) CountAgentsByPrincipalAndServiceID(ctx context.Context, principal id.Principal, serviceID id.ServiceID) (int, error) {
	agents, err := r.ListByPrincipalAndServiceID(ctx, principal, serviceID)
	return len(agents), err
}

func (r *testGrantRepository) ListByPrincipalAndServiceID(_ context.Context, principal id.Principal, serviceID id.ServiceID) ([]id.AgentID, error) {
	defs := capability.Definitions{}
	if r.capabilities != nil {
		defs = r.capabilities.Definitions()
	}
	var agents []id.AgentID
	for agentID, grant := range r.grants[principal] {
		for _, set := range grant.GrantedPermissionSets {
			if slices.Contains(capability.IncludedServices(set.GrantedCapabilityIDs, defs), serviceID) {
				agents = append(agents, agentID)
				break
			}
		}
	}
	return agents, nil
}

// The assertion test generates one real key and uses it to sign and verify requests.
type testSigningKeyRepository struct {
	ports.SigningKeyRepository
	bootstrap sync.Mutex
	key       atomic.Pointer[storage.SigningKey]
}

func (r *testSigningKeyRepository) WithBootstrapLock(ctx context.Context, execute func(context.Context) error) error {
	r.bootstrap.Lock()
	defer r.bootstrap.Unlock()
	return execute(ctx)
}

func (r *testSigningKeyRepository) CreateAndSetCurrent(_ context.Context, key *storage.SigningKey) error {
	stored := *key
	stored.PublicJWK = slices.Clone(key.PublicJWK)
	stored.PrivateKeyEncrypted = slices.Clone(key.PrivateKeyEncrypted)
	stored.IsCurrent = true
	if !r.key.CompareAndSwap(nil, &stored) {
		return storage.NewStorageError("CreateAndSetCurrent", storage.ErrorKindConflict, nil, "test key already exists")
	}
	return nil
}

func (r *testSigningKeyRepository) CountActiveInDomain(_ context.Context, domain storage.KeyDomain) (int, error) {
	if key := r.key.Load(); key != nil && key.KeyDomain == domain {
		return 1, nil
	}
	return 0, nil
}

func (r *testSigningKeyRepository) ListActiveInDomain(_ context.Context, domain storage.KeyDomain) ([]*storage.SigningKey, error) {
	key := r.key.Load()
	if key == nil || key.KeyDomain != domain {
		return nil, nil
	}
	copy := *key
	copy.PublicJWK = slices.Clone(key.PublicJWK)
	copy.PrivateKeyEncrypted = slices.Clone(key.PrivateKeyEncrypted)
	return []*storage.SigningKey{&copy}, nil
}

func (r *testSigningKeyRepository) KeySetVersion(context.Context) (int64, error) {
	if r.key.Load() != nil {
		return 1, nil
	}
	return 0, nil
}

func (r *testGrantRepository) ListByPrincipalAndAgent(ctx context.Context, principal id.Principal, agentID id.AgentID) ([]*storage.UserGrant, error) {
	panic("unexpected ListByPrincipalAndAgent")
}

func (r *testGrantRepository) FindByPrincipalAndAgent(ctx context.Context, principal id.Principal, agentID id.AgentID) (*storage.UserGrant, error) {
	panic("unexpected FindByPrincipalAndAgent")
}

func (r *testGrantRepository) ListByPrincipal(ctx context.Context, principal id.Principal) ([]storage.UserGrant, error) {
	panic("unexpected ListByPrincipal")
}

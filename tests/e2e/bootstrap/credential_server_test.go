package bootstrap

import (
	"context"
	"net"
	"net/http"
	"net/url"
	"sync"
	"testing"
	"time"

	"github.com/agentic-identity-broker/agentic-identity-broker/internal/app"
	"github.com/agentic-identity-broker/agentic-identity-broker/internal/domain/id"
	"github.com/agentic-identity-broker/agentic-identity-broker/internal/domain/model"
	domstorage "github.com/agentic-identity-broker/agentic-identity-broker/internal/domain/storage"
	"github.com/agentic-identity-broker/agentic-identity-broker/internal/ports"
	"github.com/agentic-identity-broker/agentic-identity-broker/tests/e2e/fixtures"
	"github.com/stretchr/testify/require"
)

func TestCredentialServerKeepsPortsReservedUntilClose(t *testing.T) {
	document := fixtures.CredentialConfigurationDocument("http://127.0.0.1:19000", map[string]any{}, 8000, 14000)
	document["oauth2_authorization_server"] = map[string]any{"mode": "local"}
	delete(document, "token_exchange")
	server, err := prepareCredentialServer(CredentialServerOptions{
		Directory: t.TempDir(),
		Document:  document,
		Principal: fixtures.DefaultPrincipal().String(),
	})
	require.NoError(t, err)
	server.storage = newFakeBootstrapStorage()
	t.Cleanup(server.Close)

	addresses := make([]string, 0, 2)
	for _, baseURL := range []string{server.AdminURL, server.EndUserURL} {
		parsed, err := url.Parse(baseURL)
		require.NoError(t, err)
		addresses = append(addresses, parsed.Host)
		listener, err := net.Listen("tcp", parsed.Host)
		if listener != nil {
			require.NoError(t, listener.Close())
		}
		require.Error(t, err, "another server must not acquire a prepared credential server's port")
	}

	cfg, err := LoadCredentialConfiguration(server.ConfigPath, nil, nil)
	require.NoError(t, err)
	require.NoError(t, server.start(cfg))
	for _, baseURL := range []string{server.AdminURL, server.EndUserURL} {
		response, err := server.client.Get(baseURL + "/health")
		require.NoError(t, err)
		require.NoError(t, response.Body.Close())
		require.Equal(t, http.StatusOK, response.StatusCode)
	}

	server.Close()
	for _, address := range addresses {
		listener, err := net.Listen("tcp", address)
		require.NoError(t, err, "closing the credential server must release both ports")
		require.NoError(t, listener.Close())
	}
}

type fakeBootstrapStorage struct {
	signingKeys *fakeBootstrapSigningKeyRepo
}

var _ app.Storage = (*fakeBootstrapStorage)(nil)

func newFakeBootstrapStorage() *fakeBootstrapStorage {
	return &fakeBootstrapStorage{
		signingKeys: &fakeBootstrapSigningKeyRepo{keys: make(map[id.KeyID]*domstorage.SigningKey)},
	}
}

func (s *fakeBootstrapStorage) BeginTX(ctx context.Context) (context.Context, error) { return ctx, nil }
func (s *fakeBootstrapStorage) Commit(context.Context) error                         { return nil }
func (s *fakeBootstrapStorage) Rollback(context.Context) error                       { return nil }
func (s *fakeBootstrapStorage) Close(context.Context) error                          { return nil }
func (s *fakeBootstrapStorage) HealthCheck(context.Context) error                    { return nil }
func (s *fakeBootstrapStorage) Users() ports.UserRepository                          { return fakeBootstrapUserRepo{} }
func (s *fakeBootstrapStorage) Agents() ports.AgentRepository                        { return fakeBootstrapAgentRepo{} }
func (s *fakeBootstrapStorage) Services() ports.ThirdpartyOAuth2ProviderRepository {
	return fakeBootstrapProviderRepo{}
}
func (s *fakeBootstrapStorage) DiscoveryStatusWriter() ports.ThirdpartyOAuth2ProviderDiscoveryStatusWriter {
	return fakeBootstrapProviderRepo{}
}
func (s *fakeBootstrapStorage) ServiceAccounts() ports.ServiceAccountRepository {
	return fakeBootstrapServiceAccountRepo{}
}
func (s *fakeBootstrapStorage) UserGrants() ports.UserGrantRepository {
	return fakeBootstrapGrantRepo{}
}
func (s *fakeBootstrapStorage) UserSessions() ports.UserSessionRepository {
	return fakeBootstrapSessionRepo{}
}
func (s *fakeBootstrapStorage) SessionRefresh() ports.UserSessionRefreshRepository {
	return fakeBootstrapSessionRepo{}
}
func (s *fakeBootstrapStorage) SessionExpiry() ports.UserSessionExpiryRepository {
	return fakeBootstrapSessionRepo{}
}
func (s *fakeBootstrapStorage) SessionHealth() ports.UserSessionHealthRepository {
	return fakeBootstrapSessionRepo{}
}
func (s *fakeBootstrapStorage) ToolApprovals() ports.ToolApprovalRepository {
	return fakeBootstrapApprovalRepo{}
}
func (s *fakeBootstrapStorage) ToolApprovalQueries() ports.ToolApprovalQueryRepository {
	return fakeBootstrapApprovalRepo{}
}
func (s *fakeBootstrapStorage) ToolApprovalMetrics() ports.ToolApprovalMetricsRepository {
	return fakeBootstrapApprovalRepo{}
}
func (s *fakeBootstrapStorage) ApprovalSyncState() ports.ApprovalSyncStateRepository {
	return fakeBootstrapSyncStateRepo{}
}
func (s *fakeBootstrapStorage) PermissionSets() ports.PermissionSetRepository {
	return fakeBootstrapPermissionSetRepo{}
}
func (s *fakeBootstrapStorage) BrokerCredentials() ports.ClientCredentialRepository {
	return fakeBootstrapCredRepo{}
}
func (s *fakeBootstrapStorage) SigningKeys() ports.SigningKeyRepository { return s.signingKeys }
func (s *fakeBootstrapStorage) SigningKeyBootstrapCoordinator() ports.SigningKeyBootstrapCoordinator {
	return s.signingKeys
}
func (s *fakeBootstrapStorage) AuthorizationCodes() ports.AuthorizationCodeRepository {
	return fakeBootstrapAuthCodeRepo{}
}
func (s *fakeBootstrapStorage) RefreshTokenSessions() ports.RefreshTokenSessionRepository {
	return fakeBootstrapRefreshTokenRepo{}
}
func (s *fakeBootstrapStorage) PKCESessions() ports.PKCESessionRepository {
	return fakeBootstrapPKCERepo{}
}
func (s *fakeBootstrapStorage) ClientAssertionReplays() ports.ClientAssertionReplayRepository {
	return fakeBootstrapReplayRepo{}
}
func (s *fakeBootstrapStorage) DomainEvents() ports.DomainEventAppender {
	return fakeBootstrapDomainEventRepo{}
}
func (s *fakeBootstrapStorage) DomainEventRetention() ports.DomainEventRetention {
	return fakeBootstrapDomainEventRepo{}
}
func (s *fakeBootstrapStorage) DomainEventReferences() ports.DomainEventReferenceReader {
	return fakeBootstrapDomainEventRepo{}
}

type fakeBootstrapUserRepo struct{ ports.UserRepository }
type fakeBootstrapAgentRepo struct{ ports.AgentRepository }
type fakeBootstrapProviderRepo struct {
	ports.ThirdpartyOAuth2ProviderRepository
	ports.ThirdpartyOAuth2ProviderDiscoveryStatusWriter
}

func (fakeBootstrapProviderRepo) List(context.Context) ([]*model.ThirdpartyOAuth2ProviderEntity, error) {
	return nil, nil
}

type fakeBootstrapServiceAccountRepo struct{ ports.ServiceAccountRepository }
type fakeBootstrapGrantRepo struct{ ports.UserGrantRepository }
type fakeBootstrapSessionRepo struct {
	ports.UserSessionRepository
	ports.UserSessionRefreshRepository
	ports.UserSessionExpiryRepository
	ports.UserSessionHealthRepository
}
type fakeBootstrapApprovalRepo struct {
	ports.ToolApprovalRepository
	ports.ToolApprovalQueryRepository
	ports.ToolApprovalMetricsRepository
}
type fakeBootstrapSyncStateRepo struct {
	ports.ApprovalSyncStateRepository
}
type fakeBootstrapPermissionSetRepo struct{ ports.PermissionSetRepository }
type fakeBootstrapCredRepo struct {
	ports.ClientCredentialRepository
}
type fakeBootstrapAuthCodeRepo struct {
	ports.AuthorizationCodeRepository
}

func (fakeBootstrapAuthCodeRepo) DeleteExpired(context.Context) (int, error) { return 0, nil }

type fakeBootstrapRefreshTokenRepo struct {
	ports.RefreshTokenSessionRepository
}

func (fakeBootstrapRefreshTokenRepo) DeleteExpired(context.Context) (int, error) { return 0, nil }

type fakeBootstrapPKCERepo struct{ ports.PKCESessionRepository }

func (fakeBootstrapPKCERepo) DeleteExpired(context.Context) (int, error) { return 0, nil }

type fakeBootstrapReplayRepo struct {
	ports.ClientAssertionReplayRepository
}

func (fakeBootstrapReplayRepo) DeleteExpired(context.Context) (int, error) { return 0, nil }

type fakeBootstrapDomainEventRepo struct {
	ports.DomainEventAppender
	ports.DomainEventRetention
	ports.DomainEventReferenceReader
}

type fakeBootstrapSigningKeyRepo struct {
	mu      sync.Mutex
	lockMu  sync.Mutex
	keys    map[id.KeyID]*domstorage.SigningKey
	version int64
}

func (r *fakeBootstrapSigningKeyRepo) WithBootstrapLock(ctx context.Context, fn func(context.Context) error) error {
	r.lockMu.Lock()
	defer r.lockMu.Unlock()
	return fn(ctx)
}

func (r *fakeBootstrapSigningKeyRepo) Create(_ context.Context, key *domstorage.SigningKey) error {
	r.mu.Lock()
	defer r.mu.Unlock()
	cp := *key
	r.keys[key.KID] = &cp
	r.version++
	return nil
}

func (r *fakeBootstrapSigningKeyRepo) CreateAndSetCurrent(_ context.Context, key *domstorage.SigningKey) error {
	r.mu.Lock()
	defer r.mu.Unlock()
	for _, k := range r.keys {
		if k.KeyDomain == key.KeyDomain {
			k.IsCurrent = false
		}
	}
	cp := *key
	cp.IsCurrent = true
	r.keys[key.KID] = &cp
	r.version++
	return nil
}

func (r *fakeBootstrapSigningKeyRepo) GetByKIDInDomain(_ context.Context, domain domstorage.KeyDomain, kid id.KeyID) (*domstorage.SigningKey, error) {
	r.mu.Lock()
	defer r.mu.Unlock()
	k, ok := r.keys[kid]
	if !ok || k.KeyDomain != domain || k.RemovedAt != nil {
		return nil, domstorage.NewStorageError("GetByKIDInDomain", domstorage.ErrorKindNotFound, ports.ErrNotFound, "not found")
	}
	cp := *k
	return &cp, nil
}

func (r *fakeBootstrapSigningKeyRepo) GetCurrentInDomain(_ context.Context, domain domstorage.KeyDomain) (*domstorage.SigningKey, error) {
	r.mu.Lock()
	defer r.mu.Unlock()
	for _, k := range r.keys {
		if k.KeyDomain == domain && k.IsCurrent && k.RemovedAt == nil {
			cp := *k
			return &cp, nil
		}
	}
	return nil, domstorage.NewStorageError("GetCurrentInDomain", domstorage.ErrorKindNotFound, ports.ErrNotFound, "not found")
}

func (r *fakeBootstrapSigningKeyRepo) ListActiveInDomain(_ context.Context, domain domstorage.KeyDomain) ([]*domstorage.SigningKey, error) {
	r.mu.Lock()
	defer r.mu.Unlock()
	var out []*domstorage.SigningKey
	for _, k := range r.keys {
		if k.KeyDomain == domain && k.RemovedAt == nil {
			cp := *k
			out = append(out, &cp)
		}
	}
	return out, nil
}

func (r *fakeBootstrapSigningKeyRepo) KeySetVersion(context.Context) (int64, error) {
	r.mu.Lock()
	defer r.mu.Unlock()
	return r.version, nil
}

func (r *fakeBootstrapSigningKeyRepo) SetCurrentInDomain(_ context.Context, domain domstorage.KeyDomain, kid id.KeyID, activatesAt time.Time) (*domstorage.SigningKey, error) {
	r.mu.Lock()
	defer r.mu.Unlock()
	target, ok := r.keys[kid]
	if !ok || target.KeyDomain != domain || target.RemovedAt != nil {
		return nil, domstorage.NewStorageError("SetCurrentInDomain", domstorage.ErrorKindNotFound, ports.ErrNotFound, "not found")
	}
	for _, k := range r.keys {
		if k.KeyDomain == domain {
			k.IsCurrent = false
		}
	}
	target.IsCurrent = true
	target.ActivatesAt = activatesAt
	r.version++
	cp := *target
	return &cp, nil
}

func (r *fakeBootstrapSigningKeyRepo) SetPublicJWK(_ context.Context, kid id.KeyID, publicJWK []byte) (bool, error) {
	r.mu.Lock()
	defer r.mu.Unlock()
	k, ok := r.keys[kid]
	if !ok || len(k.PublicJWK) > 0 {
		return false, nil
	}
	k.PublicJWK = append([]byte(nil), publicJWK...)
	r.version++
	return true, nil
}

func (r *fakeBootstrapSigningKeyRepo) DeleteInDomain(_ context.Context, domain domstorage.KeyDomain, kid id.KeyID) error {
	r.mu.Lock()
	defer r.mu.Unlock()
	k, ok := r.keys[kid]
	if !ok || k.KeyDomain != domain {
		return domstorage.NewStorageError("DeleteInDomain", domstorage.ErrorKindNotFound, ports.ErrNotFound, "not found")
	}
	now := time.Now().UTC()
	k.RemovedAt = &now
	k.IsCurrent = false
	r.version++
	return nil
}

func (r *fakeBootstrapSigningKeyRepo) CountActiveInDomain(_ context.Context, domain domstorage.KeyDomain) (int, error) {
	r.mu.Lock()
	defer r.mu.Unlock()
	count := 0
	for _, k := range r.keys {
		if k.KeyDomain == domain && k.RemovedAt == nil {
			count++
		}
	}
	return count, nil
}

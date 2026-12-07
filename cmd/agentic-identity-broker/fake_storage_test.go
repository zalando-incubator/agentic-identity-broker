package main

import (
	"context"
	"log/slog"
	"sync"
	"testing"
	"time"

	"github.com/agentic-identity-broker/agentic-identity-broker/internal/app"
	"github.com/agentic-identity-broker/agentic-identity-broker/internal/domain/id"
	"github.com/agentic-identity-broker/agentic-identity-broker/internal/domain/model"
	domstorage "github.com/agentic-identity-broker/agentic-identity-broker/internal/domain/storage"
	"github.com/agentic-identity-broker/agentic-identity-broker/internal/ports"
)

func useFakeCLIStorage(t *testing.T) {
	t.Helper()
	prev := newStorageAdapter
	newStorageAdapter = func(_ *ports.StorageConfig, _ *slog.Logger) (app.Storage, error) {
		return &fakeCLIStorage{
			signingKeys: &fakeCLISigningKeyRepo{keys: make(map[id.KeyID]*domstorage.SigningKey)},
		}, nil
	}
	t.Cleanup(func() { newStorageAdapter = prev })
}

type fakeCLIStorage struct {
	signingKeys *fakeCLISigningKeyRepo
}

var _ app.Storage = (*fakeCLIStorage)(nil)

func (s *fakeCLIStorage) BeginTX(ctx context.Context) (context.Context, error) { return ctx, nil }
func (s *fakeCLIStorage) Commit(context.Context) error                         { return nil }
func (s *fakeCLIStorage) Rollback(context.Context) error                       { return nil }
func (s *fakeCLIStorage) Close(context.Context) error                          { return nil }
func (s *fakeCLIStorage) HealthCheck(context.Context) error                    { return nil }
func (s *fakeCLIStorage) Users() ports.UserRepository                          { return fakeCLIUserRepo{} }
func (s *fakeCLIStorage) Agents() ports.AgentRepository                        { return fakeCLIAgentRepo{} }
func (s *fakeCLIStorage) Services() ports.ThirdpartyOAuth2ProviderRepository {
	return fakeCLIProviderRepo{}
}
func (s *fakeCLIStorage) DiscoveryStatusWriter() ports.ThirdpartyOAuth2ProviderDiscoveryStatusWriter {
	return fakeCLIProviderRepo{}
}
func (s *fakeCLIStorage) ServiceAccounts() ports.ServiceAccountRepository {
	return fakeCLIServiceAccountRepo{}
}
func (s *fakeCLIStorage) UserGrants() ports.UserGrantRepository     { return fakeCLIGrantRepo{} }
func (s *fakeCLIStorage) UserSessions() ports.UserSessionRepository { return fakeCLISessionRepo{} }
func (s *fakeCLIStorage) SessionRefresh() ports.UserSessionRefreshRepository {
	return fakeCLISessionRepo{}
}
func (s *fakeCLIStorage) SessionExpiry() ports.UserSessionExpiryRepository {
	return fakeCLISessionRepo{}
}
func (s *fakeCLIStorage) SessionHealth() ports.UserSessionHealthRepository {
	return fakeCLISessionRepo{}
}
func (s *fakeCLIStorage) ToolApprovals() ports.ToolApprovalRepository { return fakeCLIApprovalRepo{} }
func (s *fakeCLIStorage) ToolApprovalQueries() ports.ToolApprovalQueryRepository {
	return fakeCLIApprovalRepo{}
}
func (s *fakeCLIStorage) ToolApprovalMetrics() ports.ToolApprovalMetricsRepository {
	return fakeCLIApprovalRepo{}
}
func (s *fakeCLIStorage) ApprovalSyncState() ports.ApprovalSyncStateRepository {
	return fakeCLISyncStateRepo{}
}
func (s *fakeCLIStorage) PermissionSets() ports.PermissionSetRepository {
	return fakeCLIPermissionSetRepo{}
}
func (s *fakeCLIStorage) BrokerCredentials() ports.ClientCredentialRepository {
	return fakeCLICredentialRepo{}
}
func (s *fakeCLIStorage) SigningKeys() ports.SigningKeyRepository { return s.signingKeys }
func (s *fakeCLIStorage) SigningKeyBootstrapCoordinator() ports.SigningKeyBootstrapCoordinator {
	return s.signingKeys
}
func (s *fakeCLIStorage) AuthorizationCodes() ports.AuthorizationCodeRepository {
	return fakeCLIAuthCodeRepo{}
}
func (s *fakeCLIStorage) RefreshTokenSessions() ports.RefreshTokenSessionRepository {
	return fakeCLIRefreshTokenRepo{}
}
func (s *fakeCLIStorage) PKCESessions() ports.PKCESessionRepository { return fakeCLIPKCERepo{} }
func (s *fakeCLIStorage) ClientAssertionReplays() ports.ClientAssertionReplayRepository {
	return fakeCLIReplayRepo{}
}
func (s *fakeCLIStorage) DomainEvents() ports.DomainEventAppender { return fakeCLIDomainEventRepo{} }
func (s *fakeCLIStorage) DomainEventRetention() ports.DomainEventRetention {
	return fakeCLIDomainEventRepo{}
}
func (s *fakeCLIStorage) DomainEventReferences() ports.DomainEventReferenceReader {
	return fakeCLIDomainEventRepo{}
}

type fakeCLIUserRepo struct{ ports.UserRepository }
type fakeCLIAgentRepo struct{ ports.AgentRepository }

func (fakeCLIAgentRepo) List(context.Context) ([]*domstorage.Agent, error) {
	return []*domstorage.Agent{}, nil
}

type fakeCLIProviderRepo struct {
	ports.ThirdpartyOAuth2ProviderRepository
	ports.ThirdpartyOAuth2ProviderDiscoveryStatusWriter
}

func (fakeCLIProviderRepo) List(context.Context) ([]*model.ThirdpartyOAuth2ProviderEntity, error) {
	return nil, nil
}

type fakeCLIServiceAccountRepo struct{ ports.ServiceAccountRepository }
type fakeCLIGrantRepo struct{ ports.UserGrantRepository }
type fakeCLISessionRepo struct {
	ports.UserSessionRepository
	ports.UserSessionRefreshRepository
	ports.UserSessionExpiryRepository
	ports.UserSessionHealthRepository
}
type fakeCLIApprovalRepo struct {
	ports.ToolApprovalRepository
	ports.ToolApprovalQueryRepository
	ports.ToolApprovalMetricsRepository
}
type fakeCLISyncStateRepo struct {
	ports.ApprovalSyncStateRepository
}
type fakeCLIPermissionSetRepo struct{ ports.PermissionSetRepository }
type fakeCLICredentialRepo struct {
	ports.ClientCredentialRepository
}
type fakeCLIAuthCodeRepo struct {
	ports.AuthorizationCodeRepository
}

func (fakeCLIAuthCodeRepo) DeleteExpired(context.Context) (int, error) { return 0, nil }

type fakeCLIRefreshTokenRepo struct {
	ports.RefreshTokenSessionRepository
}

func (fakeCLIRefreshTokenRepo) DeleteExpired(context.Context) (int, error) { return 0, nil }

type fakeCLIPKCERepo struct{ ports.PKCESessionRepository }

func (fakeCLIPKCERepo) DeleteExpired(context.Context) (int, error) { return 0, nil }

type fakeCLIReplayRepo struct {
	ports.ClientAssertionReplayRepository
}

func (fakeCLIReplayRepo) DeleteExpired(context.Context) (int, error) { return 0, nil }

type fakeCLIDomainEventRepo struct {
	ports.DomainEventAppender
	ports.DomainEventRetention
	ports.DomainEventReferenceReader
}

type fakeCLISigningKeyRepo struct {
	mu      sync.Mutex
	lockMu  sync.Mutex
	keys    map[id.KeyID]*domstorage.SigningKey
	version int64
}

func (r *fakeCLISigningKeyRepo) WithBootstrapLock(ctx context.Context, fn func(context.Context) error) error {
	r.lockMu.Lock()
	defer r.lockMu.Unlock()
	return fn(ctx)
}

func (r *fakeCLISigningKeyRepo) Create(_ context.Context, key *domstorage.SigningKey) error {
	r.mu.Lock()
	defer r.mu.Unlock()
	cp := *key
	r.keys[key.KID] = &cp
	r.version++
	return nil
}

func (r *fakeCLISigningKeyRepo) CreateAndSetCurrent(_ context.Context, key *domstorage.SigningKey) error {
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

func (r *fakeCLISigningKeyRepo) GetByKIDInDomain(_ context.Context, domain domstorage.KeyDomain, kid id.KeyID) (*domstorage.SigningKey, error) {
	r.mu.Lock()
	defer r.mu.Unlock()
	k, ok := r.keys[kid]
	if !ok || k.KeyDomain != domain || k.RemovedAt != nil {
		return nil, domstorage.NewStorageError("GetByKIDInDomain", domstorage.ErrorKindNotFound, ports.ErrNotFound, "not found")
	}
	cp := *k
	return &cp, nil
}

func (r *fakeCLISigningKeyRepo) GetCurrentInDomain(_ context.Context, domain domstorage.KeyDomain) (*domstorage.SigningKey, error) {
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

func (r *fakeCLISigningKeyRepo) ListActiveInDomain(_ context.Context, domain domstorage.KeyDomain) ([]*domstorage.SigningKey, error) {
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

func (r *fakeCLISigningKeyRepo) KeySetVersion(context.Context) (int64, error) {
	r.mu.Lock()
	defer r.mu.Unlock()
	return r.version, nil
}

func (r *fakeCLISigningKeyRepo) SetCurrentInDomain(_ context.Context, domain domstorage.KeyDomain, kid id.KeyID, activatesAt time.Time) (*domstorage.SigningKey, error) {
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

func (r *fakeCLISigningKeyRepo) SetPublicJWK(_ context.Context, kid id.KeyID, publicJWK []byte) (bool, error) {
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

func (r *fakeCLISigningKeyRepo) DeleteInDomain(_ context.Context, domain domstorage.KeyDomain, kid id.KeyID) error {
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

func (r *fakeCLISigningKeyRepo) CountActiveInDomain(_ context.Context, domain domstorage.KeyDomain) (int, error) {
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

package app

import (
	"context"
	"sort"
	"sync"
	"time"

	"github.com/agentic-identity-broker/agentic-identity-broker/internal/domain/domainevent"
	"github.com/agentic-identity-broker/agentic-identity-broker/internal/domain/id"
	"github.com/agentic-identity-broker/agentic-identity-broker/internal/domain/model"
	domstorage "github.com/agentic-identity-broker/agentic-identity-broker/internal/domain/storage"
	"github.com/agentic-identity-broker/agentic-identity-broker/internal/ports"
)

const testPostgresURL = "postgresql://user:pass@localhost:5432/testdb"

func testStorageConfig() ports.StorageConfig {
	return ports.StorageConfig{
		Backend:  "postgres",
		Postgres: ports.PostgresConfig{ConnectionURL: testPostgresURL},
		Timeouts: ports.StorageTimeouts{Read: 5 * time.Second, Write: 10 * time.Second},
	}
}

type fakeAppStorage struct {
	users         *fakeUserRepo
	agents        *fakeAgentRepo
	providers     *fakeProviderRepo
	serviceAccts  *fakeServiceAccountRepo
	grants        *fakeGrantRepo
	sessions      *fakeSessionRepo
	approvals     *fakeApprovalRepo
	syncState     *fakeSyncStateRepo
	permSets      *fakePermissionSetRepo
	credentials   *fakeClientCredRepo
	signingKeys   *fakeSigningKeyRepo
	authCodes     *fakeAuthCodeRepo
	refreshTokens *fakeRefreshTokenRepo
	pkceSessions  *fakePKCESessionRepo
	replays       *fakeReplayRepo
	domainEvents  *fakeDomainEventRepo
	omitEvents    bool
}

var _ Storage = (*fakeAppStorage)(nil)

func newFakeAppStorage() *fakeAppStorage {
	return &fakeAppStorage{
		users:         &fakeUserRepo{},
		agents:        &fakeAgentRepo{},
		providers:     &fakeProviderRepo{byID: make(map[id.ServiceID]*model.ThirdpartyOAuth2ProviderEntity)},
		serviceAccts:  &fakeServiceAccountRepo{},
		grants:        &fakeGrantRepo{},
		sessions:      &fakeSessionRepo{byID: make(map[id.SessionID]*domstorage.UserSession), byKey: make(map[string]id.SessionID)},
		approvals:     &fakeApprovalRepo{},
		syncState:     &fakeSyncStateRepo{},
		permSets:      &fakePermissionSetRepo{},
		credentials:   &fakeClientCredRepo{},
		signingKeys:   &fakeSigningKeyRepo{keys: make(map[id.KeyID]*domstorage.SigningKey)},
		authCodes:     &fakeAuthCodeRepo{byHash: make(map[string]*domstorage.AuthorizationCode)},
		refreshTokens: &fakeRefreshTokenRepo{bySig: make(map[string]*domstorage.RefreshTokenSession)},
		pkceSessions:  &fakePKCESessionRepo{bySig: make(map[string]*domstorage.PKCESession)},
		replays:       &fakeReplayRepo{},
		domainEvents:  &fakeDomainEventRepo{},
	}
}

func (s *fakeAppStorage) BeginTX(ctx context.Context) (context.Context, error) { return ctx, nil }
func (s *fakeAppStorage) Commit(context.Context) error                         { return nil }
func (s *fakeAppStorage) Rollback(context.Context) error                       { return nil }
func (s *fakeAppStorage) Close(context.Context) error                          { return nil }
func (s *fakeAppStorage) HealthCheck(context.Context) error                    { return nil }
func (s *fakeAppStorage) Users() ports.UserRepository                          { return s.users }
func (s *fakeAppStorage) Agents() ports.AgentRepository                        { return s.agents }
func (s *fakeAppStorage) Services() ports.ThirdpartyOAuth2ProviderRepository   { return s.providers }
func (s *fakeAppStorage) DiscoveryStatusWriter() ports.ThirdpartyOAuth2ProviderDiscoveryStatusWriter {
	return s.providers
}
func (s *fakeAppStorage) ServiceAccounts() ports.ServiceAccountRepository    { return s.serviceAccts }
func (s *fakeAppStorage) UserGrants() ports.UserGrantRepository              { return s.grants }
func (s *fakeAppStorage) UserSessions() ports.UserSessionRepository          { return s.sessions }
func (s *fakeAppStorage) SessionRefresh() ports.UserSessionRefreshRepository { return s.sessions }
func (s *fakeAppStorage) SessionExpiry() ports.UserSessionExpiryRepository   { return s.sessions }
func (s *fakeAppStorage) SessionHealth() ports.UserSessionHealthRepository   { return s.sessions }
func (s *fakeAppStorage) ToolApprovals() ports.ToolApprovalRepository        { return s.approvals }
func (s *fakeAppStorage) ToolApprovalQueries() ports.ToolApprovalQueryRepository {
	return s.approvals
}
func (s *fakeAppStorage) ToolApprovalMetrics() ports.ToolApprovalMetricsRepository {
	return s.approvals
}
func (s *fakeAppStorage) ApprovalSyncState() ports.ApprovalSyncStateRepository { return s.syncState }
func (s *fakeAppStorage) PermissionSets() ports.PermissionSetRepository        { return s.permSets }
func (s *fakeAppStorage) BrokerCredentials() ports.ClientCredentialRepository  { return s.credentials }
func (s *fakeAppStorage) SigningKeys() ports.SigningKeyRepository              { return s.signingKeys }
func (s *fakeAppStorage) SigningKeyBootstrapCoordinator() ports.SigningKeyBootstrapCoordinator {
	return s.signingKeys
}
func (s *fakeAppStorage) AuthorizationCodes() ports.AuthorizationCodeRepository { return s.authCodes }
func (s *fakeAppStorage) RefreshTokenSessions() ports.RefreshTokenSessionRepository {
	return s.refreshTokens
}
func (s *fakeAppStorage) PKCESessions() ports.PKCESessionRepository { return s.pkceSessions }
func (s *fakeAppStorage) ClientAssertionReplays() ports.ClientAssertionReplayRepository {
	return s.replays
}
func (s *fakeAppStorage) DomainEvents() ports.DomainEventAppender {
	if s.omitEvents {
		return nil
	}
	return s.domainEvents
}
func (s *fakeAppStorage) DomainEventRetention() ports.DomainEventRetention {
	if s.omitEvents {
		return nil
	}
	return s.domainEvents
}
func (s *fakeAppStorage) DomainEventReferences() ports.DomainEventReferenceReader {
	return s.domainEvents
}

type fakeUserRepo struct{ ports.UserRepository }
type fakeAgentRepo struct{ ports.AgentRepository }
type fakeServiceAccountRepo struct{ ports.ServiceAccountRepository }
type fakeGrantRepo struct{ ports.UserGrantRepository }
type fakeApprovalRepo struct {
	ports.ToolApprovalRepository
	ports.ToolApprovalQueryRepository
	ports.ToolApprovalMetricsRepository
}
type fakeSyncStateRepo struct {
	ports.ApprovalSyncStateRepository
}
type fakePermissionSetRepo struct{ ports.PermissionSetRepository }
type fakeClientCredRepo struct {
	ports.ClientCredentialRepository
}
type fakeReplayRepo struct {
	ports.ClientAssertionReplayRepository
}

func (r *fakeReplayRepo) DeleteExpired(context.Context) (int, error) { return 0, nil }

type fakeProviderRepo struct {
	ports.ThirdpartyOAuth2ProviderRepository
	mu   sync.RWMutex
	byID map[id.ServiceID]*model.ThirdpartyOAuth2ProviderEntity
}

func (r *fakeProviderRepo) Create(_ context.Context, entity *model.ThirdpartyOAuth2ProviderEntity) error {
	r.mu.Lock()
	defer r.mu.Unlock()
	if entity.ID.IsZero() {
		entity.ID = id.NewServiceID()
	}
	if entity.Version == 0 {
		entity.Version = 1
	}
	r.byID[entity.ID] = entity.Copy()
	return nil
}

func (r *fakeProviderRepo) Get(_ context.Context, serviceID id.ServiceID) (*model.ThirdpartyOAuth2ProviderEntity, error) {
	r.mu.RLock()
	defer r.mu.RUnlock()
	e, ok := r.byID[serviceID]
	if !ok {
		return nil, domstorage.NewStorageError("Get", domstorage.ErrorKindNotFound, ports.ErrNotFound, "not found")
	}
	return e.Copy(), nil
}

func (r *fakeProviderRepo) Update(_ context.Context, entity *model.ThirdpartyOAuth2ProviderEntity, expectedVersion *int64) error {
	r.mu.Lock()
	defer r.mu.Unlock()
	cur, ok := r.byID[entity.ID]
	if !ok {
		return domstorage.NewStorageError("Update", domstorage.ErrorKindNotFound, ports.ErrNotFound, "not found")
	}
	if expectedVersion != nil && cur.Version != *expectedVersion {
		return domstorage.NewStorageError("Update", domstorage.ErrorKindConflict, nil, "version mismatch")
	}
	entity.Version = cur.Version + 1
	r.byID[entity.ID] = entity.Copy()
	return nil
}

func (r *fakeProviderRepo) List(context.Context) ([]*model.ThirdpartyOAuth2ProviderEntity, error) {
	r.mu.RLock()
	defer r.mu.RUnlock()
	out := make([]*model.ThirdpartyOAuth2ProviderEntity, 0, len(r.byID))
	for _, e := range r.byID {
		out = append(out, e.Copy())
	}
	return out, nil
}

func (r *fakeProviderRepo) RecordDiscoveryFailure(context.Context, id.ServiceID, int64, time.Time, string) error {
	return nil
}

type fakeSigningKeyRepo struct {
	mu      sync.Mutex
	lockMu  sync.Mutex
	keys    map[id.KeyID]*domstorage.SigningKey
	version int64
}

func copySigningKey(k *domstorage.SigningKey) *domstorage.SigningKey {
	if k == nil {
		return nil
	}
	cp := *k
	if k.PrivateKeyEncrypted != nil {
		cp.PrivateKeyEncrypted = append([]byte(nil), k.PrivateKeyEncrypted...)
	}
	if k.PublicJWK != nil {
		cp.PublicJWK = append([]byte(nil), k.PublicJWK...)
	}
	return &cp
}

func (r *fakeSigningKeyRepo) WithBootstrapLock(ctx context.Context, fn func(context.Context) error) error {
	r.lockMu.Lock()
	defer r.lockMu.Unlock()
	return fn(ctx)
}

func (r *fakeSigningKeyRepo) Create(_ context.Context, key *domstorage.SigningKey) error {
	r.mu.Lock()
	defer r.mu.Unlock()
	if _, exists := r.keys[key.KID]; exists {
		return domstorage.NewStorageError("Create", domstorage.ErrorKindConflict, nil, "duplicate kid")
	}
	r.keys[key.KID] = copySigningKey(key)
	r.version++
	return nil
}

func (r *fakeSigningKeyRepo) CreateAndSetCurrent(_ context.Context, key *domstorage.SigningKey) error {
	r.mu.Lock()
	defer r.mu.Unlock()
	if _, exists := r.keys[key.KID]; exists {
		return domstorage.NewStorageError("CreateAndSetCurrent", domstorage.ErrorKindConflict, nil, "duplicate kid")
	}
	for _, existing := range r.keys {
		if existing.KeyDomain == key.KeyDomain {
			existing.IsCurrent = false
		}
	}
	cp := copySigningKey(key)
	cp.IsCurrent = true
	r.keys[key.KID] = cp
	r.version++
	return nil
}

func (r *fakeSigningKeyRepo) GetByKIDInDomain(_ context.Context, domain domstorage.KeyDomain, kid id.KeyID) (*domstorage.SigningKey, error) {
	r.mu.Lock()
	defer r.mu.Unlock()
	k, ok := r.keys[kid]
	if !ok || k.KeyDomain != domain || k.RemovedAt != nil {
		return nil, domstorage.NewStorageError("GetByKIDInDomain", domstorage.ErrorKindNotFound, ports.ErrNotFound, "not found")
	}
	return copySigningKey(k), nil
}

func (r *fakeSigningKeyRepo) GetCurrentInDomain(_ context.Context, domain domstorage.KeyDomain) (*domstorage.SigningKey, error) {
	r.mu.Lock()
	defer r.mu.Unlock()
	now := time.Now().UTC()
	for _, k := range r.keys {
		if k.KeyDomain == domain && k.IsCurrent && k.RemovedAt == nil && !k.ActivatesAt.After(now) {
			return copySigningKey(k), nil
		}
	}
	return nil, domstorage.NewStorageError("GetCurrentInDomain", domstorage.ErrorKindNotFound, ports.ErrNotFound, "not found")
}

func (r *fakeSigningKeyRepo) ListActiveInDomain(_ context.Context, domain domstorage.KeyDomain) ([]*domstorage.SigningKey, error) {
	r.mu.Lock()
	defer r.mu.Unlock()
	var out []*domstorage.SigningKey
	for _, k := range r.keys {
		if k.KeyDomain == domain && k.RemovedAt == nil {
			out = append(out, copySigningKey(k))
		}
	}
	return out, nil
}

func (r *fakeSigningKeyRepo) KeySetVersion(context.Context) (int64, error) {
	r.mu.Lock()
	defer r.mu.Unlock()
	return r.version, nil
}

func (r *fakeSigningKeyRepo) SetCurrentInDomain(_ context.Context, domain domstorage.KeyDomain, kid id.KeyID, activatesAt time.Time) (*domstorage.SigningKey, error) {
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
	return copySigningKey(target), nil
}

func (r *fakeSigningKeyRepo) SetPublicJWK(_ context.Context, kid id.KeyID, publicJWK []byte) (bool, error) {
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

func (r *fakeSigningKeyRepo) DeleteInDomain(_ context.Context, domain domstorage.KeyDomain, kid id.KeyID) error {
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

func (r *fakeSigningKeyRepo) CountActiveInDomain(_ context.Context, domain domstorage.KeyDomain) (int, error) {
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

type fakeDomainEventRepo struct {
	mu     sync.Mutex
	events []*model.DomainEvent
}

func (r *fakeDomainEventRepo) Append(_ context.Context, event *model.DomainEvent) error {
	r.mu.Lock()
	defer r.mu.Unlock()
	cp := *event
	if cp.RecordedAt.IsZero() {
		cp.RecordedAt = time.Now().UTC()
	}
	event.RecordedAt = cp.RecordedAt
	r.events = append(r.events, &cp)
	return nil
}

func (r *fakeDomainEventRepo) StorageTime(context.Context) (time.Time, error) {
	return time.Now().UTC(), nil
}

func (r *fakeDomainEventRepo) DeleteRecordedBefore(_ context.Context, cutoff time.Time, limit int) (int64, error) {
	r.mu.Lock()
	defer r.mu.Unlock()
	sort.Slice(r.events, func(i, j int) bool {
		return r.events[i].RecordedAt.Before(r.events[j].RecordedAt)
	})
	var kept []*model.DomainEvent
	var deleted int64
	for _, e := range r.events {
		if e.RecordedAt.Before(cutoff) && (limit <= 0 || int(deleted) < limit) {
			deleted++
			continue
		}
		kept = append(kept, e)
	}
	r.events = kept
	return deleted, nil
}

func (*fakeDomainEventRepo) GetReferences(context.Context, ports.DomainEventReferenceLookup) ([]domainevent.Reference, error) {
	return nil, nil
}

type fakeAuthCodeRepo struct {
	mu     sync.Mutex
	byHash map[string]*domstorage.AuthorizationCode
}

func (r *fakeAuthCodeRepo) Create(_ context.Context, code *domstorage.AuthorizationCode) error {
	r.mu.Lock()
	defer r.mu.Unlock()
	cp := *code
	r.byHash[code.CodeHash] = &cp
	return nil
}

func (r *fakeAuthCodeRepo) FindByCodeHash(_ context.Context, codeHash string) (*domstorage.AuthorizationCode, error) {
	r.mu.Lock()
	defer r.mu.Unlock()
	c, ok := r.byHash[codeHash]
	if !ok {
		return nil, domstorage.NewStorageError("FindByCodeHash", domstorage.ErrorKindNotFound, ports.ErrNotFound, "not found")
	}
	cp := *c
	return &cp, nil
}

func (r *fakeAuthCodeRepo) MarkUsed(_ context.Context, codeID id.AuthorizationCodeID) error {
	r.mu.Lock()
	defer r.mu.Unlock()
	for _, c := range r.byHash {
		if c.ID == codeID {
			now := time.Now().UTC()
			c.UsedAt = &now
			return nil
		}
	}
	return domstorage.NewStorageError("MarkUsed", domstorage.ErrorKindNotFound, ports.ErrNotFound, "not found")
}

func (r *fakeAuthCodeRepo) DeleteExpired(context.Context) (int, error) {
	r.mu.Lock()
	defer r.mu.Unlock()
	now := time.Now()
	deleted := 0
	for h, c := range r.byHash {
		if !c.ExpiresAt.After(now) {
			delete(r.byHash, h)
			deleted++
		}
	}
	return deleted, nil
}

type fakePKCESessionRepo struct {
	mu    sync.Mutex
	bySig map[string]*domstorage.PKCESession
}

func (r *fakePKCESessionRepo) Create(_ context.Context, session *domstorage.PKCESession) error {
	r.mu.Lock()
	defer r.mu.Unlock()
	cp := *session
	r.bySig[session.Signature] = &cp
	return nil
}

func (r *fakePKCESessionRepo) FindBySignature(_ context.Context, signature string) (*domstorage.PKCESession, error) {
	r.mu.Lock()
	defer r.mu.Unlock()
	s, ok := r.bySig[signature]
	if !ok {
		return nil, domstorage.NewStorageError("FindBySignature", domstorage.ErrorKindNotFound, ports.ErrNotFound, "not found")
	}
	cp := *s
	return &cp, nil
}

func (r *fakePKCESessionRepo) Delete(_ context.Context, signature string) error {
	r.mu.Lock()
	defer r.mu.Unlock()
	delete(r.bySig, signature)
	return nil
}

func (r *fakePKCESessionRepo) DeleteExpired(context.Context) (int, error) {
	r.mu.Lock()
	defer r.mu.Unlock()
	now := time.Now()
	deleted := 0
	for sig, s := range r.bySig {
		if !s.ExpiresAt.After(now) {
			delete(r.bySig, sig)
			deleted++
		}
	}
	return deleted, nil
}

type fakeRefreshTokenRepo struct {
	ports.RefreshTokenSessionRepository
	mu    sync.Mutex
	bySig map[string]*domstorage.RefreshTokenSession
}

func (r *fakeRefreshTokenRepo) Create(_ context.Context, session *domstorage.RefreshTokenSession) error {
	r.mu.Lock()
	defer r.mu.Unlock()
	cp := *session
	r.bySig[session.Signature] = &cp
	return nil
}

func (r *fakeRefreshTokenRepo) FindBySignature(_ context.Context, signature string) (*domstorage.RefreshTokenSession, error) {
	r.mu.Lock()
	defer r.mu.Unlock()
	s, ok := r.bySig[signature]
	if !ok {
		return nil, domstorage.NewStorageError("FindBySignature", domstorage.ErrorKindNotFound, ports.ErrNotFound, "not found")
	}
	cp := *s
	return &cp, nil
}

func (r *fakeRefreshTokenRepo) DeleteExpired(context.Context) (int, error) {
	r.mu.Lock()
	defer r.mu.Unlock()
	now := time.Now()
	deleted := 0
	for sig, s := range r.bySig {
		if !s.ExpiresAt.After(now) {
			delete(r.bySig, sig)
			deleted++
		}
	}
	return deleted, nil
}

type fakeSessionRepo struct {
	ports.UserSessionRepository
	ports.UserSessionExpiryRepository
	ports.UserSessionHealthRepository
	mu      sync.Mutex
	byID    map[id.SessionID]*domstorage.UserSession
	byKey   map[string]id.SessionID
	locksMu sync.Mutex
	locks   map[string]*sync.Mutex
}

func (r *fakeSessionRepo) pairLock(key string) *sync.Mutex {
	r.locksMu.Lock()
	defer r.locksMu.Unlock()
	if r.locks == nil {
		r.locks = make(map[string]*sync.Mutex)
	}
	m, ok := r.locks[key]
	if !ok {
		m = &sync.Mutex{}
		r.locks[key] = m
	}
	return m
}

func sessionPairKey(p id.Principal, s id.ServiceID) string {
	return string(p) + "\x00" + s.String()
}

func copyUserSession(s *domstorage.UserSession) *domstorage.UserSession {
	if s == nil {
		return nil
	}
	cp := *s
	if s.EncryptedAccessToken != nil {
		cp.EncryptedAccessToken = append([]byte(nil), s.EncryptedAccessToken...)
	}
	if s.EncryptedRefreshToken != nil {
		cp.EncryptedRefreshToken = append([]byte(nil), s.EncryptedRefreshToken...)
	}
	if s.Scope != nil {
		cp.Scope = append([]string(nil), s.Scope...)
	}
	if s.AccessTokenExpiresAt != nil {
		t := *s.AccessTokenExpiresAt
		cp.AccessTokenExpiresAt = &t
	}
	return &cp
}

func (r *fakeSessionRepo) Create(_ context.Context, session *domstorage.UserSession) error {
	r.mu.Lock()
	defer r.mu.Unlock()
	cp := copyUserSession(session)
	r.byID[cp.ID] = cp
	r.byKey[sessionPairKey(cp.Principal, cp.ServiceID)] = cp.ID
	return nil
}

func (r *fakeSessionRepo) Get(_ context.Context, sessionID id.SessionID) (*domstorage.UserSession, error) {
	r.mu.Lock()
	defer r.mu.Unlock()
	s, ok := r.byID[sessionID]
	if !ok {
		return nil, domstorage.NewStorageError("Get", domstorage.ErrorKindNotFound, ports.ErrNotFound, "not found")
	}
	return copyUserSession(s), nil
}

func (r *fakeSessionRepo) FindByPrincipalAndService(_ context.Context, principal id.Principal, serviceID id.ServiceID) (*domstorage.UserSession, error) {
	r.mu.Lock()
	defer r.mu.Unlock()
	sid, ok := r.byKey[sessionPairKey(principal, serviceID)]
	if !ok {
		return nil, nil
	}
	return copyUserSession(r.byID[sid]), nil
}

func (r *fakeSessionRepo) WithLockedSession(ctx context.Context, principal id.Principal, serviceID id.ServiceID, refresh func(context.Context, *domstorage.UserSession) (bool, error)) (*domstorage.UserSession, error) {
	key := sessionPairKey(principal, serviceID)
	pl := r.pairLock(key)
	pl.Lock()
	defer pl.Unlock()

	r.mu.Lock()
	sid, ok := r.byKey[key]
	var current *domstorage.UserSession
	if ok {
		current = copyUserSession(r.byID[sid])
	}
	r.mu.Unlock()

	changed, err := refresh(ctx, current)
	if err != nil {
		return nil, err
	}
	if changed && current != nil {
		r.mu.Lock()
		r.byID[current.ID] = copyUserSession(current)
		r.byKey[key] = current.ID
		r.mu.Unlock()
	}
	return copyUserSession(current), nil
}

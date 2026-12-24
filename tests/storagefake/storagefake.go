// Package storagefake provides the one app.Storage fake shared by tests that wire the whole
// broker without PostgreSQL. Its default repositories implement only the operations that
// builder wiring, startup, and background jobs use; other calls panic on the nil embedded port.
// Tests replace individual repositories through Storage.Repos.
package storagefake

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

// Repositories holds the repository returned by each Storage accessor of the same name.
type Repositories struct {
	Users                          ports.UserRepository
	Agents                         ports.AgentRepository
	Services                       ports.ThirdpartyOAuth2ProviderRepository
	DiscoveryStatusWriter          ports.ThirdpartyOAuth2ProviderDiscoveryStatusWriter
	ServiceScopedWriter            ports.ThirdpartyOAuth2ProviderScopedWriter
	ServiceAccounts                ports.ServiceAccountRepository
	ServiceAccountCeilings         ports.ServiceAccountCeilingReader
	ServiceAccountSessions         ports.ServiceAccountSessionRepository
	ServiceAccountSessionSweep     ports.ServiceAccountSessionSweepRepository
	AgentGrants                    ports.AgentGrantRepository
	AgentGrantAgents               ports.AgentGrantAgentReader
	AgentServiceAccountLinks       ports.AgentServiceAccountLinkLoader
	AgentDefinitions               ports.AgentDefinitionSnapshotReader
	ServiceAccountLinks            ports.ServiceAccountLinkRepository
	UserGrants                     ports.UserGrantRepository
	UserSessions                   ports.UserSessionRepository
	UserGrantQueries               ports.UserGrantQueryRepository
	UserSessionQueries             ports.UserSessionQueryRepository
	ServiceSessionReferences       ports.ServiceSessionReferenceCounter
	PermissionSetGrantReferences   ports.PermissionSetGrantReferenceCounter
	CapabilityGrantReferences      ports.CapabilityGrantReferenceCounter
	SessionRefresh                 ports.UserSessionRefreshRepository
	SessionExpiry                  ports.UserSessionExpiryRepository
	SessionHealth                  ports.UserSessionHealthRepository
	ToolApprovals                  ports.ToolApprovalRepository
	ToolApprovalQueries            ports.ToolApprovalQueryRepository
	ToolApprovalMetrics            ports.ToolApprovalMetricsRepository
	ApprovalSyncState              ports.ApprovalSyncStateRepository
	PermissionSets                 ports.PermissionSetRepository
	CapabilityGroups               ports.CapabilityGroupRepository
	Capabilities                   ports.CapabilityRepository
	AgentPermissionSetReferences   ports.AgentPermissionSetReferenceRepository
	CapabilityModelWriteLock       ports.CapabilityModelWriteLock
	BrokerCredentials              ports.ClientCredentialRepository
	SigningKeys                    ports.SigningKeyRepository
	SigningKeyBootstrapCoordinator ports.SigningKeyBootstrapCoordinator
	AuthorizationCodes             ports.AuthorizationCodeRepository
	RefreshTokenSessions           ports.RefreshTokenSessionRepository
	PKCESessions                   ports.PKCESessionRepository
	ClientAssertionReplays         ports.ClientAssertionReplayRepository
	DomainEvents                   ports.DomainEventAppender
	DomainEventRetention           ports.DomainEventRetention
	DomainEventReferences          ports.DomainEventReferenceReader
	DomainEventOwners              ports.DomainEventOwnerReader
}

// Storage implements app.Storage without transactions or network I/O.
type Storage struct {
	Repos Repositories
}

// New returns a Storage with the default fake repositories.
func New() *Storage {
	providers := &providerRepository{byID: make(map[id.ServiceID]*model.ThirdpartyOAuth2ProviderEntity), history: make(map[id.ServiceID][]model.ClientIdentityChange)}
	sessions := &sessionRepository{byID: make(map[id.SessionID]*domstorage.UserSession), byKey: make(map[string]id.SessionID), providers: providers}
	approvals := approvalRepository{}
	signingKeys := &signingKeyRepository{keys: make(map[id.KeyID]*domstorage.SigningKey)}
	events := &domainEventRepository{}
	return &Storage{Repos: Repositories{
		Users:                 struct{ ports.UserRepository }{},
		Agents:                agentRepository{},
		Services:              providers,
		DiscoveryStatusWriter: providers,
		ServiceScopedWriter:   providers,
		ServiceAccounts:       struct{ ports.ServiceAccountRepository }{},
		ServiceAccountSessions: struct {
			ports.ServiceAccountSessionRepository
		}{},
		ServiceAccountSessionSweep: noServiceAccountSessions{},
		AgentServiceAccountLinks:   noServiceAccountLinks{},
		UserGrants:                 struct{ ports.UserGrantRepository }{},
		UserSessions:               sessions,
		UserGrantQueries:           struct{ ports.UserGrantQueryRepository }{},
		UserSessionQueries:         sessions,
		ServiceSessionReferences:   sessions,
		PermissionSetGrantReferences: struct {
			ports.PermissionSetGrantReferenceCounter
		}{},
		CapabilityGrantReferences: struct {
			ports.CapabilityGrantReferenceCounter
		}{},
		SessionRefresh:      sessions,
		SessionExpiry:       sessions,
		SessionHealth:       sessions,
		ToolApprovals:       approvals,
		ToolApprovalQueries: approvals,
		ToolApprovalMetrics: approvals,
		ApprovalSyncState: struct {
			ports.ApprovalSyncStateRepository
		}{},
		PermissionSets: struct{ ports.PermissionSetRepository }{},
		CapabilityGroups: struct {
			ports.CapabilityGroupRepository
		}{},
		Capabilities: struct{ ports.CapabilityRepository }{},
		AgentPermissionSetReferences: struct {
			ports.AgentPermissionSetReferenceRepository
		}{},
		BrokerCredentials: struct {
			ports.ClientCredentialRepository
		}{},
		SigningKeys:                    signingKeys,
		SigningKeyBootstrapCoordinator: signingKeys,
		AuthorizationCodes:             &authorizationCodeRepository{byHash: make(map[string]*domstorage.AuthorizationCode)},
		RefreshTokenSessions:           &refreshTokenRepository{bySig: make(map[string]*domstorage.RefreshTokenSession)},
		PKCESessions:                   &pkceSessionRepository{bySig: make(map[string]*domstorage.PKCESession)},
		ClientAssertionReplays:         replayRepository{},
		DomainEvents:                   events,
		DomainEventRetention:           events,
		DomainEventReferences:          events,
		DomainEventOwners:              events,
	}}
}

func (s *Storage) BeginTX(ctx context.Context) (context.Context, error) { return ctx, nil }
func (s *Storage) Commit(context.Context) error                         { return nil }
func (s *Storage) Rollback(context.Context) error                       { return nil }
func (s *Storage) Close(context.Context) error                          { return nil }
func (s *Storage) HealthCheck(context.Context) error                    { return nil }
func (s *Storage) Users() ports.UserRepository                          { return s.Repos.Users }
func (s *Storage) Agents() ports.AgentRepository                        { return s.Repos.Agents }
func (s *Storage) AgentGrantAgents() ports.AgentGrantAgentReader        { return s.Repos.AgentGrantAgents }
func (s *Storage) AgentGrants() ports.AgentGrantRepository              { return s.Repos.AgentGrants }
func (s *Storage) AgentServiceAccountLinks() ports.AgentServiceAccountLinkLoader {
	return s.Repos.AgentServiceAccountLinks
}

// AgentDefinitions reads the agent and its links through the configured repositories, unless a
// test sets its own reader.
func (s *Storage) AgentDefinitions() ports.AgentDefinitionSnapshotReader {
	if s.Repos.AgentDefinitions != nil {
		return s.Repos.AgentDefinitions
	}
	return agentDefinitions{agents: s.Repos.Agents, links: s.Repos.AgentServiceAccountLinks}
}

// agentDefinitions composes the agent and link fakes; fakes have no concurrent writers, so two
// reads stand for one snapshot.
type agentDefinitions struct {
	agents ports.AgentRepository
	links  ports.AgentServiceAccountLinkLoader
}

func (d agentDefinitions) GetWithServiceAccountLinks(ctx context.Context, agentID id.AgentID) (*domstorage.Agent, error) {
	agent, err := d.agents.Get(ctx, agentID)
	if err != nil {
		return nil, err
	}
	if err := d.links.LoadServiceAccountLinks(ctx, []*domstorage.Agent{agent}); err != nil {
		return nil, err
	}
	return agent, nil
}

func (s *Storage) ServiceAccountCeilings() ports.ServiceAccountCeilingReader {
	return s.Repos.ServiceAccountCeilings
}
func (s *Storage) ServiceAccountSessions() ports.ServiceAccountSessionRepository {
	return s.Repos.ServiceAccountSessions
}
func (s *Storage) ServiceAccountSessionSweep() ports.ServiceAccountSessionSweepRepository {
	return s.Repos.ServiceAccountSessionSweep
}
func (s *Storage) ServiceAccountLinks() ports.ServiceAccountLinkRepository {
	return s.Repos.ServiceAccountLinks
}
func (s *Storage) Services() ports.ThirdpartyOAuth2ProviderRepository { return s.Repos.Services }
func (s *Storage) DiscoveryStatusWriter() ports.ThirdpartyOAuth2ProviderDiscoveryStatusWriter {
	return s.Repos.DiscoveryStatusWriter
}

func (s *Storage) ServiceScopedWriter() ports.ThirdpartyOAuth2ProviderScopedWriter {
	return s.Repos.ServiceScopedWriter
}
func (s *Storage) ServiceAccounts() ports.ServiceAccountRepository  { return s.Repos.ServiceAccounts }
func (s *Storage) UserGrants() ports.UserGrantRepository            { return s.Repos.UserGrants }
func (s *Storage) UserSessions() ports.UserSessionRepository        { return s.Repos.UserSessions }
func (s *Storage) UserGrantQueries() ports.UserGrantQueryRepository { return s.Repos.UserGrantQueries }
func (s *Storage) UserSessionQueries() ports.UserSessionQueryRepository {
	return s.Repos.UserSessionQueries
}
func (s *Storage) ServiceSessionReferences() ports.ServiceSessionReferenceCounter {
	return s.Repos.ServiceSessionReferences
}
func (s *Storage) PermissionSetGrantReferences() ports.PermissionSetGrantReferenceCounter {
	return s.Repos.PermissionSetGrantReferences
}
func (s *Storage) CapabilityGrantReferences() ports.CapabilityGrantReferenceCounter {
	return s.Repos.CapabilityGrantReferences
}
func (s *Storage) SessionRefresh() ports.UserSessionRefreshRepository { return s.Repos.SessionRefresh }
func (s *Storage) SessionExpiry() ports.UserSessionExpiryRepository   { return s.Repos.SessionExpiry }
func (s *Storage) SessionHealth() ports.UserSessionHealthRepository   { return s.Repos.SessionHealth }
func (s *Storage) ToolApprovals() ports.ToolApprovalRepository        { return s.Repos.ToolApprovals }
func (s *Storage) ToolApprovalQueries() ports.ToolApprovalQueryRepository {
	return s.Repos.ToolApprovalQueries
}
func (s *Storage) ToolApprovalMetrics() ports.ToolApprovalMetricsRepository {
	return s.Repos.ToolApprovalMetrics
}
func (s *Storage) ApprovalSyncState() ports.ApprovalSyncStateRepository {
	return s.Repos.ApprovalSyncState
}
func (s *Storage) PermissionSets() ports.PermissionSetRepository { return s.Repos.PermissionSets }
func (s *Storage) CapabilityGroups() ports.CapabilityGroupRepository {
	return s.Repos.CapabilityGroups
}
func (s *Storage) Capabilities() ports.CapabilityRepository { return s.Repos.Capabilities }
func (s *Storage) AgentPermissionSetReferences() ports.AgentPermissionSetReferenceRepository {
	return s.Repos.AgentPermissionSetReferences
}

// CapabilityModelWriteLock returns nil unless a test sets one, so writes run unlocked.
func (s *Storage) CapabilityModelWriteLock() ports.CapabilityModelWriteLock {
	return s.Repos.CapabilityModelWriteLock
}
func (s *Storage) BrokerCredentials() ports.ClientCredentialRepository {
	return s.Repos.BrokerCredentials
}
func (s *Storage) SigningKeys() ports.SigningKeyRepository { return s.Repos.SigningKeys }
func (s *Storage) SigningKeyBootstrapCoordinator() ports.SigningKeyBootstrapCoordinator {
	return s.Repos.SigningKeyBootstrapCoordinator
}
func (s *Storage) AuthorizationCodes() ports.AuthorizationCodeRepository {
	return s.Repos.AuthorizationCodes
}
func (s *Storage) RefreshTokenSessions() ports.RefreshTokenSessionRepository {
	return s.Repos.RefreshTokenSessions
}
func (s *Storage) PKCESessions() ports.PKCESessionRepository { return s.Repos.PKCESessions }
func (s *Storage) ClientAssertionReplays() ports.ClientAssertionReplayRepository {
	return s.Repos.ClientAssertionReplays
}
func (s *Storage) DomainEvents() ports.DomainEventAppender { return s.Repos.DomainEvents }
func (s *Storage) DomainEventRetention() ports.DomainEventRetention {
	return s.Repos.DomainEventRetention
}
func (s *Storage) DomainEventReferences() ports.DomainEventReferenceReader {
	return s.Repos.DomainEventReferences
}
func (s *Storage) DomainEventOwners() ports.DomainEventOwnerReader {
	return s.Repos.DomainEventOwners
}

type agentRepository struct {
	ports.AgentRepository
	ports.AgentCanonicalIDRepository
}

func (agentRepository) List(context.Context) ([]*domstorage.Agent, error) { return nil, nil }

type approvalRepository struct {
	ports.ToolApprovalRepository
	ports.ToolApprovalQueryRepository
	ports.ToolApprovalMetricsRepository
}

func (approvalRepository) ListAllActive(context.Context, *id.Principal, []string) ([]*domstorage.ToolApproval, error) {
	return nil, nil
}

func (approvalRepository) CountPendingByAgent(context.Context) (map[id.AgentID]int, error) {
	return map[id.AgentID]int{}, nil
}

type replayRepository struct {
	ports.ClientAssertionReplayRepository
}

func (replayRepository) DeleteExpired(context.Context) (int, error) { return 0, nil }

type providerRepository struct {
	ports.ThirdpartyOAuth2ProviderRepository
	mu      sync.RWMutex
	byID    map[id.ServiceID]*model.ThirdpartyOAuth2ProviderEntity
	history map[id.ServiceID][]model.ClientIdentityChange
}

func (r *providerRepository) Create(_ context.Context, entity *model.ThirdpartyOAuth2ProviderEntity) error {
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

func (r *providerRepository) Get(_ context.Context, serviceID id.ServiceID) (*model.ThirdpartyOAuth2ProviderEntity, error) {
	r.mu.RLock()
	defer r.mu.RUnlock()
	e, ok := r.byID[serviceID]
	if !ok {
		return nil, domstorage.NewStorageError("Get", domstorage.ErrorKindNotFound, ports.ErrNotFound, "not found")
	}
	return e.Copy(), nil
}

func (r *providerRepository) Update(_ context.Context, entity *model.ThirdpartyOAuth2ProviderEntity, expectedVersion *int64) error {
	r.mu.Lock()
	defer r.mu.Unlock()
	cur, ok := r.byID[entity.ID]
	if !ok {
		return domstorage.NewStorageError("Update", domstorage.ErrorKindNotFound, ports.ErrNotFound, "not found")
	}
	if expectedVersion != nil && cur.Version != *expectedVersion {
		return domstorage.NewStorageError("Update", domstorage.ErrorKindConflict, domstorage.ErrProviderVersionStale, "version mismatch")
	}
	entity.Version = cur.Version + 1
	r.byID[entity.ID] = entity.Copy()
	return nil
}

func (r *providerRepository) UpdateWithClientIdentityChange(ctx context.Context, entity *model.ThirdpartyOAuth2ProviderEntity, expectedVersion int64, current id.ClientID, changedAt time.Time) error {
	r.mu.RLock()
	epoch := int64(0)
	if stored, ok := r.byID[entity.ID]; ok {
		epoch = stored.ClientIdentityEpoch
	}
	r.mu.RUnlock()
	if err := r.Update(ctx, entity, &expectedVersion); err != nil {
		return err
	}
	r.mu.Lock()
	defer r.mu.Unlock()
	entity.ClientIdentityEpoch = epoch + 1
	r.byID[entity.ID] = entity.Copy()
	r.history[entity.ID] = append(r.history[entity.ID], model.ClientIdentityChange{Epoch: entity.ClientIdentityEpoch, ClientID: current, ChangedAt: changedAt})
	return nil
}

// UpdateConfiguration keeps the stored credential, as the PostgreSQL statement does.
func (r *providerRepository) UpdateConfiguration(ctx context.Context, entity *model.ThirdpartyOAuth2ProviderEntity, expectedVersion int64) error {
	stored, err := r.Get(ctx, entity.ID)
	if err != nil {
		return err
	}
	written := entity.Copy()
	if written.AuthorizationParams == nil {
		written.AuthorizationParams = stored.AuthorizationParams
	}
	written.ClientID, written.Secret, written.TokenEndpointAuthMethod = stored.ClientID, stored.Secret, stored.TokenEndpointAuthMethod
	written.CredentialSource, written.ClientRegistration = stored.CredentialSource, stored.ClientRegistration
	written.CredentialSourceTransitioned, written.CredentialChangedAt = stored.CredentialSourceTransitioned, stored.CredentialChangedAt
	written.ClientIdentityEpoch = stored.ClientIdentityEpoch
	if err := r.Update(ctx, written, &expectedVersion); err != nil {
		return err
	}
	entity.Version, entity.CreatedAt, entity.AuthorizationParams = written.Version, written.CreatedAt, written.AuthorizationParams
	return nil
}

// ReplaceCredential keeps every stored member that a credential write does not own.
func (r *providerRepository) ReplaceCredential(ctx context.Context, entity *model.ThirdpartyOAuth2ProviderEntity, expectedVersion int64, identityChange *model.ClientIdentityChange) error {
	written, err := r.Get(ctx, entity.ID)
	if err != nil {
		return err
	}
	proposed := entity.Copy()
	written.CredentialSourceTransitioned = written.CredentialSourceTransitioned || written.CredentialSource != proposed.CredentialSource
	written.ClientID, written.Secret, written.TokenEndpointAuthMethod = proposed.ClientID, proposed.Secret, proposed.TokenEndpointAuthMethod
	written.CredentialSource, written.ClientRegistration, written.CredentialChangedAt = proposed.CredentialSource, proposed.ClientRegistration, proposed.CredentialChangedAt
	written.Flavor, written.IssuerURI, written.Endpoints, written.CanonicalID = proposed.Flavor, proposed.IssuerURI, proposed.Endpoints, proposed.CanonicalID
	written.Discovery.ResourceURL, written.Discovery.ClientMethod = proposed.Discovery.ResourceURL, proposed.Discovery.ClientMethod
	written.ResourceExplicit, written.DiscoveryStatus, written.UpdatedAt = proposed.ResourceExplicit, proposed.DiscoveryStatus, proposed.UpdatedAt
	if identityChange == nil {
		err = r.Update(ctx, written, &expectedVersion)
	} else {
		err = r.UpdateWithClientIdentityChange(ctx, written, expectedVersion, identityChange.ClientID, identityChange.ChangedAt)
	}
	if err != nil {
		return err
	}
	entity.Version, entity.CreatedAt = written.Version, written.CreatedAt
	entity.CredentialSourceTransitioned, entity.ClientIdentityEpoch = written.CredentialSourceTransitioned, written.ClientIdentityEpoch
	return nil
}

// clientIdentitySuperseded applies storage.ClientIdentitySuperseded, the rule that the
// PostgreSQL session reads project into SQL.
func (r *providerRepository) clientIdentitySuperseded(session *domstorage.UserSession) bool {
	r.mu.RLock()
	defer r.mu.RUnlock()
	service, ok := r.byID[session.ServiceID]
	if !ok {
		return false
	}
	source := service.CredentialSource
	if source == "" {
		source = model.CredentialSourceStored
	}
	var after []model.ClientIdentityChange
	for _, change := range r.history[session.ServiceID] {
		if change.Epoch > session.ClientIdentityEpoch {
			after = append(after, change)
		}
	}
	return domstorage.ClientIdentitySuperseded(session.UpstreamClientID, session.ClientIdentityEpoch,
		domstorage.ServiceClientIdentity{CredentialSource: source, ClientID: service.ClientID}, after)
}

func (r *providerRepository) List(context.Context) ([]*model.ThirdpartyOAuth2ProviderEntity, error) {
	r.mu.RLock()
	defer r.mu.RUnlock()
	out := make([]*model.ThirdpartyOAuth2ProviderEntity, 0, len(r.byID))
	for _, e := range r.byID {
		out = append(out, e.Copy())
	}
	return out, nil
}

func (r *providerRepository) RecordDiscoveryFailure(context.Context, id.ServiceID, int64, time.Time, string) error {
	return nil
}

type signingKeyRepository struct {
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

func (r *signingKeyRepository) WithBootstrapLock(ctx context.Context, fn func(context.Context) error) error {
	r.lockMu.Lock()
	defer r.lockMu.Unlock()
	return fn(ctx)
}

func (r *signingKeyRepository) Create(_ context.Context, key *domstorage.SigningKey) error {
	r.mu.Lock()
	defer r.mu.Unlock()
	if _, exists := r.keys[key.KID]; exists {
		return domstorage.NewStorageError("Create", domstorage.ErrorKindConflict, nil, "duplicate kid")
	}
	r.keys[key.KID] = copySigningKey(key)
	r.version++
	return nil
}

func (r *signingKeyRepository) CreateAndSetCurrent(_ context.Context, key *domstorage.SigningKey) error {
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

func (r *signingKeyRepository) GetByKIDInDomain(_ context.Context, domain domstorage.KeyDomain, kid id.KeyID) (*domstorage.SigningKey, error) {
	r.mu.Lock()
	defer r.mu.Unlock()
	k, ok := r.keys[kid]
	if !ok || k.KeyDomain != domain || k.RemovedAt != nil {
		return nil, domstorage.NewStorageError("GetByKIDInDomain", domstorage.ErrorKindNotFound, ports.ErrNotFound, "not found")
	}
	return copySigningKey(k), nil
}

func (r *signingKeyRepository) GetCurrentInDomain(_ context.Context, domain domstorage.KeyDomain) (*domstorage.SigningKey, error) {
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

func (r *signingKeyRepository) ListActiveInDomain(_ context.Context, domain domstorage.KeyDomain) ([]*domstorage.SigningKey, error) {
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

func (r *signingKeyRepository) KeySetVersion(context.Context) (int64, error) {
	r.mu.Lock()
	defer r.mu.Unlock()
	return r.version, nil
}

func (r *signingKeyRepository) SetCurrentInDomain(_ context.Context, domain domstorage.KeyDomain, kid id.KeyID, activatesAt time.Time) (*domstorage.SigningKey, error) {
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

func (r *signingKeyRepository) SetPublicJWK(_ context.Context, kid id.KeyID, publicJWK []byte) (bool, error) {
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

func (r *signingKeyRepository) DeleteInDomain(_ context.Context, domain domstorage.KeyDomain, kid id.KeyID) error {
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

func (r *signingKeyRepository) CountActiveInDomain(_ context.Context, domain domstorage.KeyDomain) (int, error) {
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

type domainEventRepository struct {
	mu     sync.Mutex
	events []*model.DomainEvent
}

func (r *domainEventRepository) Append(_ context.Context, event *model.DomainEvent) error {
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

func (r *domainEventRepository) StorageTime(context.Context) (time.Time, error) {
	return time.Now().UTC(), nil
}

func (r *domainEventRepository) DeleteRecordedBefore(_ context.Context, cutoff time.Time, limit int) (int64, error) {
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

func (*domainEventRepository) GetReferences(context.Context, ports.DomainEventReferenceLookup) ([]domainevent.Reference, error) {
	return nil, nil
}

func (*domainEventRepository) ListByPrincipal(context.Context, ports.DomainEventOwnerQuery) ([]ports.DomainEventOwnerRecord, error) {
	return nil, nil
}

type authorizationCodeRepository struct {
	mu     sync.Mutex
	byHash map[string]*domstorage.AuthorizationCode
}

func (r *authorizationCodeRepository) Create(_ context.Context, code *domstorage.AuthorizationCode) error {
	r.mu.Lock()
	defer r.mu.Unlock()
	cp := *code
	r.byHash[code.CodeHash] = &cp
	return nil
}

func (r *authorizationCodeRepository) FindByCodeHash(_ context.Context, codeHash string) (*domstorage.AuthorizationCode, error) {
	r.mu.Lock()
	defer r.mu.Unlock()
	c, ok := r.byHash[codeHash]
	if !ok {
		return nil, domstorage.NewStorageError("FindByCodeHash", domstorage.ErrorKindNotFound, ports.ErrNotFound, "not found")
	}
	cp := *c
	return &cp, nil
}

func (r *authorizationCodeRepository) MarkUsed(_ context.Context, codeID id.AuthorizationCodeID) error {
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

func (r *authorizationCodeRepository) DeleteExpired(context.Context) (int, error) {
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

type pkceSessionRepository struct {
	mu    sync.Mutex
	bySig map[string]*domstorage.PKCESession
}

func (r *pkceSessionRepository) Create(_ context.Context, session *domstorage.PKCESession) error {
	r.mu.Lock()
	defer r.mu.Unlock()
	cp := *session
	r.bySig[session.Signature] = &cp
	return nil
}

func (r *pkceSessionRepository) FindBySignature(_ context.Context, signature string) (*domstorage.PKCESession, error) {
	r.mu.Lock()
	defer r.mu.Unlock()
	s, ok := r.bySig[signature]
	if !ok {
		return nil, domstorage.NewStorageError("FindBySignature", domstorage.ErrorKindNotFound, ports.ErrNotFound, "not found")
	}
	cp := *s
	return &cp, nil
}

func (r *pkceSessionRepository) Delete(_ context.Context, signature string) error {
	r.mu.Lock()
	defer r.mu.Unlock()
	delete(r.bySig, signature)
	return nil
}

func (r *pkceSessionRepository) DeleteExpired(context.Context) (int, error) {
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

type refreshTokenRepository struct {
	ports.RefreshTokenSessionRepository
	mu    sync.Mutex
	bySig map[string]*domstorage.RefreshTokenSession
}

func (r *refreshTokenRepository) Create(_ context.Context, session *domstorage.RefreshTokenSession) error {
	r.mu.Lock()
	defer r.mu.Unlock()
	cp := *session
	r.bySig[session.Signature] = &cp
	return nil
}

func (r *refreshTokenRepository) FindBySignature(_ context.Context, signature string) (*domstorage.RefreshTokenSession, error) {
	r.mu.Lock()
	defer r.mu.Unlock()
	s, ok := r.bySig[signature]
	if !ok {
		return nil, domstorage.NewStorageError("FindBySignature", domstorage.ErrorKindNotFound, ports.ErrNotFound, "not found")
	}
	cp := *s
	return &cp, nil
}

func (r *refreshTokenRepository) DeleteExpired(context.Context) (int, error) {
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

type sessionRepository struct {
	ports.UserSessionRepository
	ports.UserSessionExpiryRepository
	ports.UserSessionHealthRepository
	mu      sync.Mutex
	byID    map[id.SessionID]*domstorage.UserSession
	byKey   map[string]id.SessionID
	locksMu sync.Mutex
	locks   map[string]*sync.Mutex
	// providers supplies the client identity and change history that each read derives
	// ClientIdentitySuperseded from.
	providers *providerRepository
}

// read returns a copy of a stored session with ClientIdentitySuperseded derived.
func (r *sessionRepository) read(s *domstorage.UserSession) *domstorage.UserSession {
	cp := copyUserSession(s)
	if cp != nil && r.providers != nil {
		cp.ClientIdentitySuperseded = r.providers.clientIdentitySuperseded(cp)
	}
	return cp
}

func (r *sessionRepository) pairLock(key string) *sync.Mutex {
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

func (r *sessionRepository) Create(_ context.Context, session *domstorage.UserSession) error {
	r.mu.Lock()
	defer r.mu.Unlock()
	cp := copyUserSession(session)
	r.byID[cp.ID] = cp
	r.byKey[sessionPairKey(cp.Principal, cp.ServiceID)] = cp.ID
	return nil
}

func (r *sessionRepository) Get(_ context.Context, sessionID id.SessionID) (*domstorage.UserSession, error) {
	r.mu.Lock()
	defer r.mu.Unlock()
	s, ok := r.byID[sessionID]
	if !ok {
		return nil, domstorage.NewStorageError("Get", domstorage.ErrorKindNotFound, ports.ErrNotFound, "not found")
	}
	return r.read(s), nil
}

func (r *sessionRepository) FindByPrincipalAndService(_ context.Context, principal id.Principal, serviceID id.ServiceID) (*domstorage.UserSession, error) {
	r.mu.Lock()
	defer r.mu.Unlock()
	sid, ok := r.byKey[sessionPairKey(principal, serviceID)]
	if !ok {
		return nil, nil
	}
	return r.read(r.byID[sid]), nil
}

func (r *sessionRepository) WithLockedSession(ctx context.Context, principal id.Principal, serviceID id.ServiceID, refresh func(context.Context, *domstorage.UserSession) (bool, error)) (*domstorage.UserSession, error) {
	key := sessionPairKey(principal, serviceID)
	pl := r.pairLock(key)
	pl.Lock()
	defer pl.Unlock()

	r.mu.Lock()
	sid, ok := r.byKey[key]
	var current *domstorage.UserSession
	if ok {
		current = r.read(r.byID[sid])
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
	return r.read(current), nil
}

// ListExpiringSessions reports no sessions: proactive refresh has nothing to do in wiring tests.
func (*sessionRepository) ListExpiringSessions(context.Context, time.Time, domstorage.SessionExpiryCursor, int) ([]*domstorage.UserSession, error) {
	return nil, nil
}

func (r *sessionRepository) ListByPrincipal(ctx context.Context, principal id.Principal) ([]*domstorage.UserSession, error) {
	panic("unexpected ListByPrincipal")
}

func (r *sessionRepository) ListSummariesByPrincipal(ctx context.Context, principal id.Principal) ([]*domstorage.UserSessionSummary, error) {
	panic("unexpected ListSummariesByPrincipal")
}

func (r *sessionRepository) ListActiveServiceIDsByPrincipal(ctx context.Context, principal id.Principal) ([]id.ServiceID, error) {
	panic("unexpected ListActiveServiceIDsByPrincipal")
}

func (r *sessionRepository) ListActiveByPrincipal(ctx context.Context, principal id.Principal) ([]*domstorage.UserSession, error) {
	panic("unexpected ListActiveByPrincipal")
}

func (r *sessionRepository) CountByService(ctx context.Context, serviceID id.ServiceID) (int, error) {
	panic("unexpected CountByService")
}

// noServiceAccountSessions is an empty Service Account Session store, so a sweep through the
// default fake has nothing to remove.
type noServiceAccountSessions struct{}

func (noServiceAccountSessions) ListServiceAccountSessions(context.Context, id.SessionID, int) ([]*domstorage.UserSession, error) {
	return nil, nil
}

func (noServiceAccountSessions) DeleteUnchanged(context.Context, id.SessionID, time.Time) (bool, error) {
	return false, nil
}

// noServiceAccountLinks reports that no agent links a service account.
type noServiceAccountLinks struct{}

func (noServiceAccountLinks) LoadServiceAccountLinks(_ context.Context, agents []*domstorage.Agent) error {
	for _, agent := range agents {
		agent.ServiceAccountLinks = map[id.ServiceID]id.ServiceAccountID{}
	}
	return nil
}

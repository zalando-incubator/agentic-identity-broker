// Package storage implements the PostgreSQL storage adapter and repository factory.
package storage

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"time"

	"github.com/agentic-identity-broker/agentic-identity-broker/internal/adapters/storage/postgres"
	"github.com/agentic-identity-broker/agentic-identity-broker/internal/domain/storage"
	"github.com/agentic-identity-broker/agentic-identity-broker/internal/ports"
)

// Compile-time interface check
var _ ports.StorageTransactionManager = (*Adapter)(nil)

// lifecycleAdapter defines the lifecycle operations expected on storage adapters.
type lifecycleAdapter interface {
	Initialize(context.Context) error
	Close(context.Context) error
	HealthCheck(context.Context) error
}

type signingKeyAdapter interface {
	ports.SigningKeyRepository
	ports.SigningKeyBootstrapCoordinator
}

// Adapter composes storage functionality.
// Adapters implement repository interfaces (UserRepository, etc.)
// This struct is returned by NewAdapter factory function.
type Adapter struct {
	lifecycle                    lifecycleAdapter
	users                        ports.UserRepository
	agents                       ports.AgentRepository
	providers                    ports.ThirdpartyOAuth2ProviderRepository
	discoveryStatusWriter        ports.ThirdpartyOAuth2ProviderDiscoveryStatusWriter
	userGrants                   ports.UserGrantRepository
	userGrantQueries             ports.UserGrantQueryRepository
	permissionSetGrantReferences ports.PermissionSetGrantReferenceCounter
	capabilityGrantReferences    ports.CapabilityGrantReferenceCounter
	userSessions                 ports.UserSessionRepository
	userSessionQueries           ports.UserSessionQueryRepository
	serviceSessionReferences     ports.ServiceSessionReferenceCounter
	sessionRefresh               ports.UserSessionRefreshRepository
	sessionExpiry                ports.UserSessionExpiryRepository
	sessionHealth                ports.UserSessionHealthRepository
	toolApprovals                ports.ToolApprovalRepository
	toolApprovalQueries          ports.ToolApprovalQueryRepository
	toolApprovalMetrics          ports.ToolApprovalMetricsRepository
	approvalSyncState            ports.ApprovalSyncStateRepository
	permissionSets               ports.PermissionSetRepository
	capabilityGroups             ports.CapabilityGroupRepository
	capabilities                 ports.CapabilityRepository
	agentReferences              ports.AgentPermissionSetReferenceRepository
	capabilityModelLock          ports.CapabilityModelWriteLock
	brokerCredentials            ports.ClientCredentialRepository
	signingKeys                  signingKeyAdapter
	refreshTokenSessions         ports.RefreshTokenSessionRepository
	transactions                 ports.StorageTransactionManager
	authorizationCodes           ports.AuthorizationCodeRepository
	pkceSessions                 ports.PKCESessionRepository
	clientAssertionReplays       ports.ClientAssertionReplayRepository
	agentGrants                  ports.AgentGrantRepository
	agentGrantAgents             ports.AgentGrantAgentReader
	agentLinks                   ports.AgentServiceAccountLinkLoader
	agentDefinitions             ports.AgentDefinitionSnapshotReader
	serviceAccountLinks          ports.ServiceAccountLinkRepository
	serviceAccounts              ports.ServiceAccountRepository
	serviceAccountCeilings       ports.ServiceAccountCeilingReader
	lastTokenRequests            ports.ServiceAccountLastTokenRequestRepository
	serviceAccountSessions       *postgres.ServiceAccountSessionRepository
	domainEvents                 ports.DomainEventAppender
	domainEventRetention         ports.DomainEventRetention
	domainEventReferences        ports.DomainEventReferenceReader
	domainEventOwners            ports.DomainEventOwnerReader
}

// NewAdapter creates a PostgreSQL storage adapter based on configuration.
//
// Returns error if:
// - Logger is nil
// - Backend type is unsupported (including removed "memory" backend)
// - PostgreSQL initialization fails
func NewAdapter(config *ports.StorageConfig, logger *slog.Logger) (*Adapter, error) {
	if logger == nil {
		return nil, errors.New("storage.NewAdapter: logger must not be nil")
	}
	if config == nil {
		return nil, errors.New("storage.NewAdapter: config must not be nil")
	}
	backend := storage.StorageBackend(config.Backend)

	switch backend {
	case storage.BackendPostgres:
		return newPostgresAdapter(config, logger)

	case "memory":
		return nil, fmt.Errorf("storage backend %q has been removed; configure storage.backend: postgres with storage.postgres.connection_url", config.Backend)

	default:
		return nil, fmt.Errorf("unsupported storage backend: %s", config.Backend)
	}
}

// newPostgresAdapter creates a PostgreSQL storage adapter.
func newPostgresAdapter(config *ports.StorageConfig, logger *slog.Logger) (*Adapter, error) {
	pgAdapter, err := postgres.NewAdapter(config, logger)
	if err != nil {
		return nil, fmt.Errorf("failed to create PostgreSQL adapter: %w", err)
	}
	if err := initializeAdapter(context.Background(), pgAdapter, config); err != nil {
		return nil, err
	}

	toolApprovalRepo := postgres.NewToolApprovalRepository(pgAdapter)
	signingKeys := postgres.NewSigningKeyRepo(pgAdapter)
	sessions := postgres.NewUserSessionRepository(pgAdapter)
	grants := postgres.NewUserGrantRepository(pgAdapter)
	providerRepo := postgres.NewPostgresThirdpartyOAuth2ProviderRepository(pgAdapter)
	capabilities := postgres.NewCapabilityRepository(pgAdapter)
	agents := postgres.NewAgentRepository(pgAdapter)
	serviceAccounts := postgres.NewServiceAccountRepository(pgAdapter)

	return &Adapter{
		lifecycle:                    pgAdapter,
		users:                        pgAdapter,
		agents:                       agents,
		providers:                    providerRepo,
		discoveryStatusWriter:        providerRepo,
		userGrants:                   grants,
		userGrantQueries:             grants,
		permissionSetGrantReferences: grants,
		capabilityGrantReferences:    grants,
		userSessionQueries:           sessions,
		serviceSessionReferences:     sessions,
		userSessions:                 sessions,
		sessionRefresh:               sessions,
		sessionExpiry:                sessions,
		sessionHealth:                sessions,
		toolApprovals:                toolApprovalRepo,
		toolApprovalQueries:          toolApprovalRepo,
		toolApprovalMetrics:          toolApprovalRepo,
		approvalSyncState:            postgres.NewApprovalSyncStateRepository(pgAdapter),
		permissionSets:               postgres.NewPermissionSetRepository(pgAdapter),
		capabilityGroups:             capabilities,
		capabilities:                 capabilities,
		agentReferences:              agents,
		capabilityModelLock:          postgres.NewCapabilityModelLock(pgAdapter),
		brokerCredentials:            postgres.NewClientCredentialRepo(pgAdapter),
		signingKeys:                  signingKeys,
		authorizationCodes:           postgres.NewAuthorizationCodeRepo(pgAdapter),
		refreshTokenSessions:         postgres.NewRefreshTokenSessionRepo(pgAdapter),
		transactions:                 pgAdapter,
		pkceSessions:                 postgres.NewPKCESessionRepo(pgAdapter),
		clientAssertionReplays:       postgres.NewClientAssertionReplayRepo(pgAdapter),
		agentGrants:                  postgres.NewAgentGrantRepository(pgAdapter),
		agentGrantAgents:             postgres.NewAgentGrantAgentReader(agents),
		agentLinks:                   agents,
		agentDefinitions:             agents,
		serviceAccountLinks:          postgres.NewServiceAccountLinkRepository(pgAdapter),
		serviceAccounts:              serviceAccounts,
		serviceAccountCeilings:       serviceAccounts,
		lastTokenRequests:            postgres.NewServiceAccountLastTokenRequestRepository(pgAdapter),
		serviceAccountSessions:       postgres.NewServiceAccountSessionRepository(pgAdapter),
		domainEvents:                 pgAdapter,
		domainEventRetention:         pgAdapter,
		domainEventReferences:        pgAdapter,
		domainEventOwners:            pgAdapter,
	}, nil
}

// initializeAdapter configures and runs the initialization lifecycle step for a storage adapter.
//
// Timeout behaviour:
//   - If Read/Write timeouts are configured on StorageConfig, the larger of the two is used.
//   - If neither Read nor Write timeouts are configured (zero or negative), a 30s default is used.
//
// The longer default is intended to accommodate database connection establishment and schema
// verification, which may legitimately take longer than steady-state read/write operations.
//
// The provided ctx is used as the parent context; cancellation or deadline on ctx is propagated
// to the Initialize call (the computed timeout is applied on top of the parent).
func initializeAdapter(ctx context.Context, adapter lifecycleAdapter, config *ports.StorageConfig) error {
	initTimeout := config.Timeouts.Write
	if config.Timeouts.Read > initTimeout {
		initTimeout = config.Timeouts.Read
	}
	if initTimeout <= 0 {
		initTimeout = 30 * time.Second
	}

	ctx, cancel := context.WithTimeout(ctx, initTimeout)
	defer cancel()

	if err := adapter.Initialize(ctx); err != nil {
		return fmt.Errorf("failed to initialize storage adapter: %w", err)
	}

	return nil
}

// Close closes the underlying storage adapter.
func (a *Adapter) Close(ctx context.Context) error {
	return a.lifecycle.Close(ctx)
}

// HealthCheck verifies the underlying storage adapter health.
func (a *Adapter) HealthCheck(ctx context.Context) error {
	return a.lifecycle.HealthCheck(ctx)
}

// Users returns the UserRepository interface implementation.
// Used for CRUD operations on user entities.
func (a *Adapter) Users() ports.UserRepository {
	return a.users
}

// Agents returns the AgentRepository interface implementation.
// Used for agent entity CRUD operations.
func (a *Adapter) Agents() ports.AgentRepository {
	return a.agents
}

// Services returns the ThirdpartyOAuth2ProviderRepository interface implementation.
// Used for OAuth2 service configuration CRUD operations.
func (a *Adapter) Services() ports.ThirdpartyOAuth2ProviderRepository {
	return a.providers
}

// DiscoveryStatusWriter records failed discovery without changing active services.
func (a *Adapter) DiscoveryStatusWriter() ports.ThirdpartyOAuth2ProviderDiscoveryStatusWriter {
	return a.discoveryStatusWriter
}

// AgentGrants returns the agent-kind grant repository.
func (a *Adapter) AgentGrants() ports.AgentGrantRepository {
	return a.agentGrants
}

// AgentGrantAgents returns the read-only Agent definition port.
func (a *Adapter) AgentGrantAgents() ports.AgentGrantAgentReader {
	return a.agentGrantAgents
}

// AgentServiceAccountLinks returns the loader for Agent account links.
func (a *Adapter) AgentServiceAccountLinks() ports.AgentServiceAccountLinkLoader {
	return a.agentLinks
}

// AgentDefinitions returns the reader of Agent definitions with their account links in one snapshot.
func (a *Adapter) AgentDefinitions() ports.AgentDefinitionSnapshotReader {
	return a.agentDefinitions
}

// ServiceAccountLinks returns the Agent account-link query repository.
func (a *Adapter) ServiceAccountLinks() ports.ServiceAccountLinkRepository {
	return a.serviceAccountLinks
}

// ServiceAccounts returns the service-account repository.
func (a *Adapter) ServiceAccounts() ports.ServiceAccountRepository {
	return a.serviceAccounts
}

// ServiceAccountCeilings returns the credential-free batch ceiling reader.
func (a *Adapter) ServiceAccountCeilings() ports.ServiceAccountCeilingReader {
	return a.serviceAccountCeilings
}

// ServiceAccountLastTokenRequests returns the repository of last-token-request outcomes.
func (a *Adapter) ServiceAccountLastTokenRequests() ports.ServiceAccountLastTokenRequestRepository {
	return a.lastTokenRequests
}

// ServiceAccountSessions returns the agent-kind session repository.
func (a *Adapter) ServiceAccountSessions() ports.ServiceAccountSessionRepository {
	return a.serviceAccountSessions
}

// ServiceAccountSessionSweep returns the agent-kind session sweep repository.
func (a *Adapter) ServiceAccountSessionSweep() ports.ServiceAccountSessionSweepRepository {
	return a.serviceAccountSessions
}

// UserGrants returns the UserGrantRepository interface implementation.
// Used for user grant CRUD operations.
func (a *Adapter) UserGrants() ports.UserGrantRepository {
	return a.userGrants
}

// UserSessions returns the UserSessionRepository interface implementation.
// Used for user session CRUD operations.
func (a *Adapter) UserSessions() ports.UserSessionRepository {
	return a.userSessions
}

// UserGrantQueries returns the user-grant query port.
func (a *Adapter) UserGrantQueries() ports.UserGrantQueryRepository {
	return a.userGrantQueries
}

// UserSessionQueries returns the user-session query port.
func (a *Adapter) UserSessionQueries() ports.UserSessionQueryRepository {
	return a.userSessionQueries
}

// ServiceSessionReferences returns the service session reference counter.
func (a *Adapter) ServiceSessionReferences() ports.ServiceSessionReferenceCounter {
	return a.serviceSessionReferences
}

// PermissionSetGrantReferences returns the permission-set grant reference counter.
func (a *Adapter) PermissionSetGrantReferences() ports.PermissionSetGrantReferenceCounter {
	return a.permissionSetGrantReferences
}

// CapabilityGrantReferences returns the capability grant reference counter.
func (a *Adapter) CapabilityGrantReferences() ports.CapabilityGrantReferenceCounter {
	return a.capabilityGrantReferences
}

// SessionRefresh returns the refresh transaction interface for user sessions.
func (a *Adapter) SessionRefresh() ports.UserSessionRefreshRepository {
	return a.sessionRefresh
}

// SessionExpiry returns the bounded expiring-session read repository.
func (a *Adapter) SessionExpiry() ports.UserSessionExpiryRepository {
	return a.sessionExpiry
}

// SessionHealth returns the session-health count repository.
func (a *Adapter) SessionHealth() ports.UserSessionHealthRepository {
	return a.sessionHealth
}

// ToolApprovals returns the ToolApprovalRepository interface implementation.
func (a *Adapter) ToolApprovals() ports.ToolApprovalRepository {
	return a.toolApprovals
}

// ToolApprovalQueries returns the ToolApprovalQueryRepository interface implementation.
func (a *Adapter) ToolApprovalQueries() ports.ToolApprovalQueryRepository {
	return a.toolApprovalQueries
}

// ToolApprovalMetrics returns the ToolApprovalMetricsRepository interface implementation.
func (a *Adapter) ToolApprovalMetrics() ports.ToolApprovalMetricsRepository {
	return a.toolApprovalMetrics
}

// ApprovalSyncState returns the ApprovalSyncStateRepository interface implementation.
func (a *Adapter) ApprovalSyncState() ports.ApprovalSyncStateRepository {
	return a.approvalSyncState
}

// PermissionSets returns the PermissionSetRepository interface implementation.
// Used for permission set CRUD operations.
func (a *Adapter) PermissionSets() ports.PermissionSetRepository {
	return a.permissionSets
}

// CapabilityGroups returns the capability-group aggregate repository.
func (a *Adapter) CapabilityGroups() ports.CapabilityGroupRepository {
	return a.capabilityGroups
}

// Capabilities returns the capability definition repository.
func (a *Adapter) Capabilities() ports.CapabilityRepository {
	return a.capabilities
}

// AgentPermissionSetReferences returns the repository that lists agents declaring a set.
func (a *Adapter) AgentPermissionSetReferences() ports.AgentPermissionSetReferenceRepository {
	return a.agentReferences
}

// CapabilityModelWriteLock returns the lock that serializes capability-model writes.
func (a *Adapter) CapabilityModelWriteLock() ports.CapabilityModelWriteLock {
	return a.capabilityModelLock
}

// BrokerCredentials returns the ClientCredentialRepository interface implementation.
func (a *Adapter) BrokerCredentials() ports.ClientCredentialRepository {
	return a.brokerCredentials
}

// SigningKeys returns the SigningKeyRepository interface implementation.
func (a *Adapter) SigningKeys() ports.SigningKeyRepository {
	return a.signingKeys
}

// SigningKeyBootstrapCoordinator returns the bootstrap coordinator for signing-key startup.
func (a *Adapter) SigningKeyBootstrapCoordinator() ports.SigningKeyBootstrapCoordinator {
	return a.signingKeys
}

// AuthorizationCodes returns the AuthorizationCodeRepository interface implementation.
func (a *Adapter) AuthorizationCodes() ports.AuthorizationCodeRepository {
	return a.authorizationCodes
}

// RefreshTokenSessions returns the RefreshTokenSessionRepository interface implementation.
func (a *Adapter) RefreshTokenSessions() ports.RefreshTokenSessionRepository {
	return a.refreshTokenSessions
}

// BeginTX starts the configured backend's transaction scope.
func (a *Adapter) BeginTX(ctx context.Context) (context.Context, error) {
	return a.transactions.BeginTX(ctx)
}

// Commit commits the configured backend's transaction scope.
func (a *Adapter) Commit(ctx context.Context) error {
	return a.transactions.Commit(ctx)
}

// Rollback rolls back the configured backend's transaction scope.
func (a *Adapter) Rollback(ctx context.Context) error {
	return a.transactions.Rollback(ctx)
}

// PKCESessions returns the PKCESessionRepository interface implementation.
func (a *Adapter) PKCESessions() ports.PKCESessionRepository {
	return a.pkceSessions
}

// ClientAssertionReplays returns the client assertion replay repository.
func (a *Adapter) ClientAssertionReplays() ports.ClientAssertionReplayRepository {
	return a.clientAssertionReplays
}

func (a *Adapter) DomainEvents() ports.DomainEventAppender {
	return a.domainEvents
}

func (a *Adapter) DomainEventRetention() ports.DomainEventRetention {
	return a.domainEventRetention
}

func (a *Adapter) DomainEventReferences() ports.DomainEventReferenceReader {
	return a.domainEventReferences
}

func (a *Adapter) DomainEventOwners() ports.DomainEventOwnerReader {
	return a.domainEventOwners
}

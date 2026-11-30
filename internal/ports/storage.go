// Package ports defines interfaces for hexagonal architecture boundaries.
package ports

import (
	"context"
	"errors"
	"time"

	"github.com/agentic-identity-broker/agentic-identity-broker/internal/domain/id"
	"github.com/agentic-identity-broker/agentic-identity-broker/internal/domain/model"
	"github.com/agentic-identity-broker/agentic-identity-broker/internal/domain/storage"
)

// Sentinel errors for storage operations
var (
	// ErrNotFound is returned when a requested entity does not exist.
	ErrNotFound = errors.New("entity not found")
	// ErrExternalIDConflict identifies a set external ID held by another agent.
	ErrExternalIDConflict = errors.New("external_id already held by another agent")
	// ErrServiceAccountCanonicalIDConflict identifies a canonical_id held by another service
	// account of the same service. It is wrapped in a storage.StorageError of kind conflict.
	ErrServiceAccountCanonicalIDConflict = errors.New("service account canonical_id already exists on this service")
	// ErrServiceAccountVersionMismatch identifies a write whose expected version is not the
	// stored version. It is wrapped in a storage.StorageError of kind conflict.
	ErrServiceAccountVersionMismatch = errors.New("service account version mismatch")
	// ErrAgentGrantVersionMismatch identifies an agent-grant write whose expected version is not
	// the stored version, or that lost a concurrent first insert. It is wrapped in a
	// storage.StorageError of kind conflict.
	ErrAgentGrantVersionMismatch = errors.New("agent grant version mismatch")
	// ErrAgentGrantReferenceMissing identifies an agent-grant write that names a permission set
	// or a service account that does not exist, or an account of another service. It is wrapped
	// in a storage.StorageError of kind not_found, and nothing is written.
	ErrAgentGrantReferenceMissing = errors.New("agent grant references a missing permission set or service account")
	// ErrServiceAccountReferenced identifies a service-account delete refused because an agent
	// grant binds the account. It is wrapped in a storage.StorageError of kind conflict.
	ErrServiceAccountReferenced = errors.New("service account is referenced by an agent grant")
)

// IsNotFoundErr returns true if err represents a not-found condition from any
// storage adapter. Handles both ErrNotFound and storage.StorageError with
// ErrorKindNotFound.
func IsNotFoundErr(err error) bool {
	if errors.Is(err, ErrNotFound) {
		return true
	}
	var storageErr *storage.StorageError
	return errors.As(err, &storageErr) && storageErr.Kind == storage.ErrorKindNotFound
}

// HealthChecker verifies storage backend health.
type HealthChecker interface {
	// HealthCheck verifies storage backend is operational.
	// Lightweight operation for monitoring (5-20ms typical).
	// Returns nil if healthy, error with details if unhealthy.
	// Used by monitoring and readiness probes.
	HealthCheck(ctx context.Context) error
}

// StorageTransactionManager supplies a context shared by participating repository operations.
type StorageTransactionManager interface {
	BeginTX(ctx context.Context) (context.Context, error)
	Commit(ctx context.Context) error
	Rollback(ctx context.Context) error
}

// ThirdpartyOAuth2ProviderDiscoveryStatusWriter records a failed discovery
// attempt without changing the service's active configuration or version.
type ThirdpartyOAuth2ProviderDiscoveryStatusWriter interface {
	// RecordDiscoveryFailure rejects a stale version or an attempt no later than
	// the stored attempt or success. failureCode contains no remote response data.
	RecordDiscoveryFailure(ctx context.Context, serviceID id.ServiceID, expectedVersion int64, completedAt time.Time, failureCode string) error
}

// ServiceAccountRepository persists service accounts. Every method is scoped by service: an
// account of another service is not found. The credential is opaque ciphertext on input and
// output. All errors are storage.StorageError; reads use the configured read timeout and writes
// the write timeout.
type ServiceAccountRepository interface {
	// Create stores a new account and sets its Version to 1. An unknown service is not_found; a
	// canonical_id taken within the service is conflict wrapping
	// ErrServiceAccountCanonicalIDConflict.
	Create(ctx context.Context, account *model.ServiceAccount) error
	// Get returns the account with the ID within the service, or not_found.
	Get(ctx context.Context, serviceID id.ServiceID, accountID id.ServiceAccountID) (*model.ServiceAccount, error)
	// GetByCanonicalID returns the account with the canonical_id within the service, or not_found.
	GetByCanonicalID(ctx context.Context, serviceID id.ServiceID, canonicalID string) (*model.ServiceAccount, error)
	// ListByService returns the service's accounts ordered by canonical_id in byte order; an
	// empty slice when it holds none.
	ListByService(ctx context.Context, serviceID id.ServiceID) ([]*model.ServiceAccount, error)
	// Update writes canonical_id, scopes, credential, summary, credential expiry and updated_at,
	// increments the version and sets it on the entity. A missing account is not_found; a taken
	// canonical_id is conflict wrapping ErrServiceAccountCanonicalIDConflict; a set
	// expectedVersion that differs from the stored version is conflict wrapping
	// ErrServiceAccountVersionMismatch. Without expectedVersion the write is unconditional.
	Update(ctx context.Context, account *model.ServiceAccount, expectedVersion *int64) error
	// Delete erases the account and its credential. A missing account is not_found; the version
	// rule is the one of Update.
	Delete(ctx context.Context, serviceID id.ServiceID, accountID id.ServiceAccountID, expectedVersion *int64) error
	// CountByService returns how many accounts the service holds.
	CountByService(ctx context.Context, serviceID id.ServiceID) (int, error)
}

// AgentGrantRepository stores the one agent grant of an agent: a user_grants row of principal
// kind agent, its version and its service-account bindings, written together. It is the only
// port that reads or writes agent-kind grant rows. All errors are storage.StorageError; reads
// use the configured read timeout and writes the write timeout.
type AgentGrantRepository interface {
	// Get returns the agent's grant with its bindings sorted by service ID and its version.
	// Expired grants are included. A missing grant is not_found.
	Get(ctx context.Context, agentID id.AgentID) (*storage.AgentGrant, error)
	// Save creates or replaces the agent's grant whole, in one transaction, and copies the
	// persisted ID, CreatedAt, UpdatedAt and Version back to grant. Without expectedVersion it
	// inserts when absent (created, Version 1) and otherwise replaces (Version + 1); a lost
	// concurrent first insert is conflict wrapping ErrAgentGrantVersionMismatch. With
	// expectedVersion it replaces only the stored grant of that version; an absent or different
	// grant is conflict wrapping ErrAgentGrantVersionMismatch. A replacement keeps the grant's
	// ID and CreatedAt and replaces the binding set. A missing permission set, a missing account
	// or an account of another service is not_found wrapping ErrAgentGrantReferenceMissing with
	// nothing written. A grant whose kind is not agent or whose principal is not the agent's UUID
	// is a validation error.
	Save(ctx context.Context, grant *storage.AgentGrant, expectedVersion *int64) (created bool, err error)
	// Delete removes the grant, its version and its bindings and returns the deleted snapshot.
	// A missing grant is not_found, or conflict wrapping ErrAgentGrantVersionMismatch when
	// expectedVersion is set; a different stored version is the same conflict.
	Delete(ctx context.Context, agentID id.AgentID, expectedVersion *int64) (*storage.AgentGrant, error)
	// ListAgentsBindingServiceAccount returns the distinct agents whose grants, expired ones
	// included, bind the account, in ascending order; an empty slice when none does.
	ListAgentsBindingServiceAccount(ctx context.Context, accountID id.ServiceAccountID) ([]id.AgentID, error)
}

// User represents a user entity in the storage layer.
// Domain entity - does not expose storage implementation details.
type User struct {
	ID        id.UserID `db:"id"`
	Email     string    `db:"email"`
	CreatedAt time.Time `db:"created_at"`
	UpdatedAt time.Time `db:"updated_at"`
}

// UserFilter represents optional filtering criteria for ListUsers operations.
// Allows consumers to filter results by common fields.
type UserFilter struct {
	EmailPattern string // SQL LIKE pattern for email filtering (optional)
	Limit        int    // Maximum results to return (0 = no limit)
	Offset       int    // Number of results to skip (pagination)
}

// UserRepository defines storage operations for user entities.
// Follows Repository pattern with focused CRUD operations.
// This interface isolates domain logic from storage implementation.
// Following Interface Segregation Principle: small, focused interfaces.
type UserRepository interface {
	// CreateUser creates a new user entity in storage.
	// Returns error if:
	// - User ID already exists (StorageError with Kind=Conflict)
	// - Storage connection fails (StorageError with Kind=Connection)
	// - Operation timeout (StorageError with Kind=Timeout)
	CreateUser(ctx context.Context, user *User) error

	// GetUser retrieves a user entity by ID.
	// Returns nil if user not found (checked by caller to distinguish from error).
	// Returns StorageError with Kind=NotFound if user not found.
	// Returns StorageError for connection/timeout issues.
	GetUser(ctx context.Context, id id.UserID) (*User, error)

	// UpdateUser updates an existing user entity.
	// Returns error if:
	// - User ID not found (StorageError with Kind=NotFound)
	// - Storage connection fails (StorageError with Kind=Connection)
	// - Operation timeout (StorageError with Kind=Timeout)
	UpdateUser(ctx context.Context, user *User) error

	// DeleteUser deletes a user entity by ID.
	// Returns error if storage operation fails.
	// It is safe to delete non-existent users (idempotent).
	DeleteUser(ctx context.Context, id id.UserID) error

	// ListUsers retrieves multiple user entities matching optional filter.
	// Returns empty slice if no users match filter (not an error).
	// Returns StorageError for connection/timeout issues.
	ListUsers(ctx context.Context, filter *UserFilter) ([]*User, error)
}

// AgentRepository defines storage operations for agent entities.
// Agents represent AI agents registered in the identity broker.
// Following Interface Segregation Principle: focused interface for agent operations.
type AgentRepository interface {
	// Create and Update atomically reject external IDs held by another agent with
	// ErrorKindConflict wrapping ErrExternalIDConflict; empty IDs are invalid.
	Create(ctx context.Context, agent *storage.Agent) error
	Get(ctx context.Context, id id.AgentID) (*storage.Agent, error)
	// GetByIDs retrieves existing agents once per ID, in requested order; missing IDs are omitted.
	GetByIDs(ctx context.Context, ids []id.AgentID) ([]*storage.Agent, error)
	Update(ctx context.Context, agent *storage.Agent) error
	// Delete reports whether the primary agent row was actually deleted; absence is false, nil.
	Delete(ctx context.Context, id id.AgentID) (bool, error)
	List(ctx context.Context) ([]*storage.Agent, error)
	// GetByExternalID returns an independent copy of the exact match, or ErrNotFound.
	GetByExternalID(ctx context.Context, externalID id.ExternalID) (*storage.Agent, error)
	GetByClientID(ctx context.Context, clientID id.ClientID) (*storage.Agent, error)
	ExistsOtherWithClientID(ctx context.Context, clientID id.ClientID, excludeAgentID *id.AgentID) (bool, error)
	// GetByClientURI resolves an exact CIMD URL first, then a URI pattern.
	// It returns a conflict error when patterns match multiple agents.
	GetByClientURI(ctx context.Context, uri string) (*storage.Agent, error)
}

// AgentCanonicalIDRepository resolves type-scoped canonical agent IDs.
type AgentCanonicalIDRepository interface {
	GetByCanonicalID(ctx context.Context, canonicalID string) (*storage.Agent, error)
}

// UserGrantRepository defines storage operations for user grant entities.
// Grants represent users delegating permissions to agents for third-party services.
// One grant per user-agent pair (upsert semantics).
//
// Human scope: every method reads, writes and deletes only grants of principal kind human,
// ID-keyed methods included, so no human path can see or change an agent grant, also for a
// principal whose text equals an agent's UUID. Create writes human and refuses a grant whose
// PrincipalKind is set to another kind with a validation error; the kind is implied by the port
// and is never set on returned grants. Kind-agnostic on purpose: DeleteByAgent (agent deletion
// removes every grant to the agent) and CountGrantsReferencingPermissionSet (permission-set
// deletion is refused while any unexpired grant, agent grants included, contains the set).
// Agent grants are read and written through AgentGrantRepository only.
type UserGrantRepository interface {
	// Create creates a new user grant or updates existing grant for same principal+agent (upsert).
	// The grant ID should be generated before calling this method.
	// On success, copies persisted ID, CreatedAt, UpdatedAt and ValidUntil back to grant.
	// ValidUntil is a defensive value; failed writes do not publish committed metadata.
	// Returns error if:
	// - Agent ID doesn't exist (StorageError with Kind=NotFound)
	// - Storage connection fails (StorageError with Kind=Connection)
	// - Operation timeout (StorageError with Kind=Timeout)
	Create(ctx context.Context, grant *storage.UserGrant) error

	// Get retrieves a user grant by ID.
	// Returns StorageError with Kind=NotFound if grant not found.
	// Returns StorageError for connection/timeout issues.
	Get(ctx context.Context, id id.GrantID) (*storage.UserGrant, error)

	// Update updates an existing user grant.
	// On success, copies persisted ID, CreatedAt, UpdatedAt and defensive ValidUntil back to grant.
	// Failed writes do not publish committed metadata.
	// Returns error if:
	// - Grant ID not found (StorageError with Kind=NotFound)
	// - Storage connection fails (StorageError with Kind=Connection)
	// - Operation timeout (StorageError with Kind=Timeout)
	Update(ctx context.Context, grant *storage.UserGrant) error

	// Delete deletes a user grant by ID.
	// Returns error if storage operation fails.
	// It is safe to delete non-existent grants (idempotent).
	Delete(ctx context.Context, id id.GrantID) error

	// ListByPrincipalAndAgent retrieves all grants for a principal and specific agent.
	// Includes expired grants; callers filter active grants when needed.
	// Returns an empty slice if no grants exist (not an error).
	// Returns StorageError for connection/timeout issues.
	ListByPrincipalAndAgent(ctx context.Context, principal id.Principal, agentID id.AgentID) ([]*storage.UserGrant, error)

	// FindByPrincipalAndAgent retrieves the grant for a principal and agent (if exists).
	// Returns nil if no grant exists (checked by caller to distinguish from error).
	// Returns StorageError with Kind=NotFound if grant not found.
	// Returns StorageError for connection/timeout issues.
	FindByPrincipalAndAgent(ctx context.Context, principal id.Principal, agentID id.AgentID) (*storage.UserGrant, error)

	// DeleteByAgent deletes all grants associated with an agent.
	// Used during cascade deletion when agent is deleted (FR-021).
	// Returns error if storage operation fails.
	// It is safe to call with non-existent agent (idempotent).
	DeleteByAgent(ctx context.Context, agentID id.AgentID) error

	// DeleteByPrincipalAndAgentID atomically deletes the owned grant and returns a defensive
	// snapshot of the row actually deleted, only after successful persistence.
	// Absence returns StorageError wrapping ports.ErrNotFound, never raw sql.ErrNoRows.
	// This revocation operation is not idempotent and returns no snapshot on error.
	DeleteByPrincipalAndAgentID(ctx context.Context, principal id.Principal, agentID id.AgentID) (*storage.UserGrant, error)

	// ListByPrincipal retrieves all active grants for a principal across all agents.
	// Filters expired grants (valid_until < NOW()).
	// Returns empty slice if no active grants exist (not an error).
	// Returns StorageError for connection/timeout issues.
	ListByPrincipal(ctx context.Context, principal id.Principal) ([]storage.UserGrant, error)

	// CountAgentsByPrincipalAndServiceID counts distinct agents for the exact principal whose GrantedPermissionSets include the service ID.
	// It includes expired grants for session dependency warnings.
	CountAgentsByPrincipalAndServiceID(ctx context.Context, principal id.Principal, serviceID id.ServiceID) (int, error)

	// ListByPrincipalAndServiceID returns distinct agent IDs for the exact principal whose GrantedPermissionSets include the service ID.
	// It includes expired grants for session dependency warnings.
	// Returns empty slice if no matching grants exist.
	// Returns StorageError for connection/timeout issues.
	ListByPrincipalAndServiceID(ctx context.Context, principal id.Principal, serviceID id.ServiceID) ([]id.AgentID, error)

	// CountGrantsReferencingPermissionSet counts user grants whose granted_permission_sets
	// array contains an entry with the given permission set ID.
	// Used for permission set deletion protection — blocks deletion if count > 0.
	// Returns the count of user grants referencing this permission set.
	CountGrantsReferencingPermissionSet(ctx context.Context, psID id.PermissionSetID) (int, error)
}

// UserSessionRepository stores and retrieves user OAuth2 sessions.
//
// IMPORTANT: This repository operates on encrypted tokens. The contract is:
// - Input (Create): UserSession with tokens ALREADY ENCRYPTED by caller (OAuth2SessionService)
// - Output (Get): UserSession with tokens STILL ENCRYPTED (opaque binary data)
// - Caller (OAuth2SessionService) is responsible for decrypt/encrypt lifecycle
//
// This design maintains hexagonal architecture purity: the storage adapter is unaware
// of encryption concerns and focuses solely on persistence.
//
// Encryption Context (EncryptionContext field):
// - Stored as JSONB for audit/debugging purposes
// - Contains {"service_id": "<oauth2-service-id>"}
// - Used by OAuth2SessionService.Decrypt* methods as Additional Authenticated Data (AAD)
//
// One session per (principal kind, principal, service_id).
//
// Human scope: every method reads, writes and deletes only sessions of principal kind human.
// Create and CreateIfAbsent write human and refuse a session whose PrincipalKind is set to
// another kind with a validation error; the kind is never set on returned sessions.
// CountByService is kind-agnostic on purpose: it guards service deletion.
type UserSessionRepository interface {
	// Create creates a new user session.
	// Uses upsert semantics: if session exists for (principal, service_id), replaces tokens.
	// Returns error if:
	// - Service ID doesn't exist (StorageError with Kind=NotFound)
	// - The service's issuer, audience, or discovery source no longer matches the session's expected values (StorageError with Kind=Conflict)
	// - Storage connection fails (StorageError with Kind=Connection)
	// - Operation timeout (StorageError with Kind=Timeout)
	Create(ctx context.Context, session *storage.UserSession) error

	// CreateIfAbsent inserts a first connection without replacing a competing callback's session.
	// Returns the inserted session or the existing winner.
	// It returns the same NotFound and Conflict errors as Create.
	CreateIfAbsent(ctx context.Context, session *storage.UserSession) (*storage.UserSession, error)

	// Get retrieves a session by ID.
	// Returns StorageError with Kind=NotFound if session not found.
	Get(ctx context.Context, id id.SessionID) (*storage.UserSession, error)

	// FindByPrincipalAndService retrieves the session for a principal and service.
	// Returns nil if no session exists (not an error).
	FindByPrincipalAndService(ctx context.Context, principal id.Principal, serviceID id.ServiceID) (*storage.UserSession, error)

	// ListByPrincipal retrieves all sessions for a principal, including expired ones.
	// Used for user-visible session lists (DELETE /api/third-party/sessions).
	// Returns empty slice if no sessions exist (not an error).
	ListByPrincipal(ctx context.Context, principal id.Principal) ([]*storage.UserSession, error)

	// ListSummariesByPrincipal returns session listing metadata, including expired sessions, without encrypted token blobs.
	ListSummariesByPrincipal(ctx context.Context, principal id.Principal) ([]*storage.UserSessionSummary, error)

	// ListActiveServiceIDsByPrincipal returns service IDs with usable access or refresh credentials.
	ListActiveServiceIDsByPrincipal(ctx context.Context, principal id.Principal) ([]id.ServiceID, error)

	// ListActiveByPrincipal retrieves only non-expired sessions for a principal.
	// Used for FR-020 consent submission validation.
	// Returns empty slice if no active sessions exist (not an error).
	ListActiveByPrincipal(ctx context.Context, principal id.Principal) ([]*storage.UserSession, error)

	// Delete deletes a session by ID.
	// Returns error if storage operation fails.
	// Idempotent: safe to delete non-existent session.
	Delete(ctx context.Context, id id.SessionID) error

	// DeleteByPrincipalAndService deletes the session for a principal and service.
	// Returns error if storage operation fails.
	// Idempotent: safe to delete non-existent session.
	DeleteByPrincipalAndService(ctx context.Context, principal id.Principal, serviceID id.ServiceID) error

	// CountByService counts every session referencing a service, including expired ones.
	// Used to block deletion, issuer changes, and effective-audience changes.
	CountByService(ctx context.Context, serviceID id.ServiceID) (int, error)
}

// UserSessionRefreshRepository serializes a read-modify-write of one session's tokens, used by
// refresh and by re-connect. The callback sees the latest session under a lock; it returns true
// only when it has changed the session and the adapter must atomically persist the encrypted
// tokens, access expiry, refresh rejection, token type, scope, encryption context and callback generation.
// Only a new callback generation may replace the established upstream client identity.
// A nil session means the principal has no session for that service. Human-scoped like
// UserSessionRepository.
type UserSessionRefreshRepository interface {
	WithLockedSession(ctx context.Context, principal id.Principal, serviceID id.ServiceID, refresh func(context.Context, *storage.UserSession) (bool, error)) (*storage.UserSession, error)
}

// UserSessionExpiryRepository lists sessions due for a bounded admin sweep.
// Sessions without a recorded access-token expiry are never returned. Kind-agnostic: the sweep
// serves every stored session.
type UserSessionExpiryRepository interface {
	// ListExpiringSessions returns at most limit ciphertext-only sessions with
	// access_token_expires_at <= threshold, ordered by (expiry, ID).
	// A cursor with a zero ID starts at the first row and must have a zero expiry.
	// A cursor with an ID continues strictly after its (expiry, ID) tuple,
	// including a zero expiry. limit must be in [1, 1000].
	// No matches return an empty slice and no error. Failures return domain
	// storage.StorageError values.
	ListExpiringSessions(ctx context.Context, threshold time.Time, cursor storage.SessionExpiryCursor, limit int) ([]*storage.UserSession, error)
}

// UserSessionHealthRepository counts stored sessions for session-health metrics.
// It reads metadata columns only and never returns or decrypts token material. Kind-agnostic.
type UserSessionHealthRepository interface {
	// CountSessionsByExpiry groups every stored session by service, by access-token expiry
	// relative to now and threshold (after threshold; due when after now and at or before
	// threshold; expired when at or before now; unknown when not recorded), and by whether the
	// refresh token is present and not rejected by the provider. Groups with no sessions are omitted.
	// The caller bounds the query through ctx. Failures return domain storage.StorageError values.
	CountSessionsByExpiry(ctx context.Context, threshold, now time.Time) ([]storage.SessionExpiryGroup, error)
}

// PermissionSetRepository defines storage operations for permission set entities.
// Permission sets are admin-defined bundles of OAuth2 scopes spanning one or more third-party services.
// Following Interface Segregation Principle: focused interface for permission set operations.
type PermissionSetRepository interface {
	Create(ctx context.Context, ps *storage.PermissionSet) error
	Get(ctx context.Context, id id.PermissionSetID) (*storage.PermissionSet, error)
	GetByIDs(ctx context.Context, ids []id.PermissionSetID) ([]*storage.PermissionSet, error)
	Update(ctx context.Context, ps *storage.PermissionSet) error
	// Delete reports whether the primary permission-set row was actually deleted; absence is false, nil.
	Delete(ctx context.Context, id id.PermissionSetID) (bool, error)
	List(ctx context.Context, serviceID id.ServiceID) ([]*storage.PermissionSet, error)
	CountAgentsReferencingPermissionSet(ctx context.Context, id id.PermissionSetID) (int, error)
	CountPermissionSetsForService(ctx context.Context, serviceID id.ServiceID) (int, error)
}

// PermissionSetCanonicalIDRepository resolves and batch-loads type-scoped canonical permission-set IDs.
type PermissionSetCanonicalIDRepository interface {
	GetByCanonicalID(ctx context.Context, canonicalID string) (*storage.PermissionSet, error)
	GetCanonicalIDs(ctx context.Context, ids []id.PermissionSetID) (map[id.PermissionSetID]string, error)
}

// ToolApprovalRepository defines core CRUD operations for tool approval entities.
// Follows ISP: max 6 methods. Implementations return approvals with a non-nil ParamsPattern.
type ToolApprovalRepository interface {
	// Create creates a new pending tool approval.
	// Uses partial unique index for deduplication (principal, agent_id, tool_name, arguments_hash)
	// where status=pending AND consumed=false.
	// Returns the existing record if a duplicate is found (idempotent).
	Create(ctx context.Context, approval *storage.ToolApproval) (*storage.ToolApproval, error)

	// Get retrieves a tool approval by ID.
	// Returns StorageError{Kind: NotFound} if not found.
	Get(ctx context.Context, id id.ApprovalID) (*storage.ToolApproval, error)

	// Approve transitions a pending approval to approved status with the user decision.
	Approve(ctx context.Context, id id.ApprovalID, decision storage.ApprovalDecision, approvedAt time.Time) (*storage.ToolApproval, error)

	// Deny transitions a pending approval to denied status, clearing parameter constraints for permanent denials.
	Deny(ctx context.Context, id id.ApprovalID, persistence *storage.ApprovalPersistence, deniedAt time.Time) (*storage.ToolApproval, error)

	// RevokePermanent atomically clears a permanent approval or denial.
	RevokePermanent(ctx context.Context, id id.ApprovalID, revokedAt time.Time) (*storage.ToolApproval, error)

	// Consume marks an approved once-persistence approval as consumed.
	Consume(ctx context.Context, id id.ApprovalID, consumedAt time.Time) (*storage.ToolApproval, error)
}

// ToolApprovalQueryRepository defines read-side queries for sync, consent, and creation.
type ToolApprovalQueryRepository interface {
	// ListAllActive lists all active approvals, optionally filtered by principal and active agent sessions.
	ListAllActive(ctx context.Context, principalFilter *id.Principal, activeAgentSessionIDs []string) ([]*storage.ToolApproval, error)

	// FindPendingByKey returns the active pending approval for its deduplication key, or nil when absent.
	FindPendingByKey(ctx context.Context, principal id.Principal, agentID id.AgentID, toolName, argumentsHash string) (*storage.ToolApproval, error)

	// ListPermanentByPrincipal lists permanent approvals/denials for a principal.
	ListPermanentByPrincipal(ctx context.Context, principal id.Principal) ([]*storage.ToolApproval, error)
}

// ToolApprovalMetricsRepository defines the count query for rate limiting.
type ToolApprovalMetricsRepository interface {
	// CountPendingByPrincipalAndAgent counts pending (non-expired) approvals for rate limiting.
	CountPendingByPrincipalAndAgent(ctx context.Context, principal id.Principal, agentID id.AgentID) (int, error)
}

// ApprovalSyncStateRepository manages the global approval sync version counter.
type ApprovalSyncStateRepository interface {
	// GetVersion returns the current sync version.
	GetVersion(ctx context.Context) (int64, error)

	// IncrementVersion atomically increments the version counter.
	// Returns the new version.
	IncrementVersion(ctx context.Context) (int64, error)
}

// ApprovalMutationSyncRepository reports whether approval mutations update the sync version atomically.
type ApprovalMutationSyncRepository interface {
	ApprovalMutationsSyncAtomically() bool
}

// ClientCredentialRepository manages broker-issued OAuth2 client credentials.
// One credential set per agent (enforced by UNIQUE on agent_id).
type ClientCredentialRepository interface {
	// Create stores a new broker client credential.
	Create(ctx context.Context, credential *storage.ClientCredential) error

	// GetByAgentID retrieves the credential for a given agent.
	GetByAgentID(ctx context.Context, agentID id.AgentID) (*storage.ClientCredential, error)

	// GetByClientID retrieves the credential by its client ID.
	GetByClientID(ctx context.Context, clientID id.ClientID) (*storage.ClientCredential, error)

	// Delete removes the credential for a given agent.
	Delete(ctx context.Context, agentID id.AgentID) error

	// Rotate atomically replaces the existing credential for an agent with a new one.
	// The old credential is only removed after the new one is successfully stored.
	// Returns an error if no existing credential is found for the agent.
	Rotate(ctx context.Context, agentID id.AgentID, newCredential *storage.ClientCredential) error
}

// SigningKeyRepository manages asymmetric signing keys for JWT access tokens.
type SigningKeyRepository interface {
	// Create stores a new signing key.
	Create(ctx context.Context, key *storage.SigningKey) error

	// CreateAndSetCurrent stores a new signing key and atomically promotes it to
	// current while demoting all other keys, in a single transaction.
	CreateAndSetCurrent(ctx context.Context, key *storage.SigningKey) error

	// GetByKIDInDomain retrieves an active signing key from one key domain.
	GetByKIDInDomain(ctx context.Context, domain storage.KeyDomain, kid id.KeyID) (*storage.SigningKey, error)

	// GetCurrentInDomain retrieves the current active signing key from one key domain.
	GetCurrentInDomain(ctx context.Context, domain storage.KeyDomain) (*storage.SigningKey, error)

	// ListActiveInDomain returns active signing keys from one key domain.
	ListActiveInDomain(ctx context.Context, domain storage.KeyDomain) ([]*storage.SigningKey, error)

	// KeySetVersion returns the database-backed revision of the signing-key set.
	// It must change atomically with every committed key mutation.
	KeySetVersion(ctx context.Context) (int64, error)

	// SetCurrentInDomain promotes a signing key within one key domain.
	SetCurrentInDomain(ctx context.Context, domain storage.KeyDomain, kid id.KeyID, activatesAt time.Time) (*storage.SigningKey, error)

	// SetPublicJWK backfills a legacy key without overwriting an existing value.
	// It reports true only when this call writes the public trust anchor.
	SetPublicJWK(ctx context.Context, kid id.KeyID, publicJWK []byte) (bool, error)

	// DeleteInDomain soft-deletes a signing key from one key domain.
	DeleteInDomain(ctx context.Context, domain storage.KeyDomain, kid id.KeyID) error

	// CountActiveInDomain counts non-removed signing keys from one key domain.
	CountActiveInDomain(ctx context.Context, domain storage.KeyDomain) (int, error)
}

// AuthorizationCodeRepository manages ephemeral authorization codes.
type AuthorizationCodeRepository interface {
	// Create stores a new authorization code.
	Create(ctx context.Context, code *storage.AuthorizationCode) error

	// FindByCodeHash retrieves an authorization code by its SHA-256 hash.
	FindByCodeHash(ctx context.Context, codeHash string) (*storage.AuthorizationCode, error)

	// MarkUsed marks an authorization code as used (single-use enforcement).
	MarkUsed(ctx context.Context, id id.AuthorizationCodeID) error

	// DeleteExpired removes expired authorization codes. Returns the count of deleted codes.
	DeleteExpired(ctx context.Context) (int, error)
}

// RefreshTokenSessionRepository stores issued refresh tokens for single-use rotation.
// The signature (SHA-256 of the opaque token) is the primary key.
type RefreshTokenSessionRepository interface {
	// Create stores a refresh token session keyed by token signature.
	Create(ctx context.Context, session *storage.RefreshTokenSession) error

	// CreateSuccessor stores a replacement after MarkUsed consumes its predecessor.
	// Transactional backends require the same rotation transaction for both calls.
	// Nontransactional backends atomically reject a missing or revoked predecessor.
	CreateSuccessor(ctx context.Context, session *storage.RefreshTokenSession, previousSignature string) error

	// FindBySignature retrieves a refresh token session by its signature.
	FindBySignature(ctx context.Context, signature string) (*storage.RefreshTokenSession, error)

	// MarkUsed marks a refresh token session as used or revoked.
	MarkUsed(ctx context.Context, signature string) error

	// RevokeByRequestID revokes all refresh token sessions for a fosite request ID.
	RevokeByRequestID(ctx context.Context, requestID string) error

	// RevokeByPrincipalAndAgent consumes unused sessions for one principal-agent pair.
	RevokeByPrincipalAndAgent(ctx context.Context, principal id.Principal, agentID id.AgentID) (int, error)

	// RevokeByAgent consumes all unused sessions for an agent.
	RevokeByAgent(ctx context.Context, agentID id.AgentID) (int, error)

	// DeleteExpired removes expired refresh token sessions.
	DeleteExpired(ctx context.Context) (int, error)
}

// PKCESessionRepository stores the PKCE challenge for pending authorization codes.
// The signature (fosite code signature) is the primary key; sessions are one-shot
// and deleted immediately after the token endpoint consumes them.
type PKCESessionRepository interface {
	// Create stores a PKCE session keyed by fosite code signature.
	Create(ctx context.Context, session *storage.PKCESession) error

	// FindBySignature retrieves a PKCE session by its code signature.
	FindBySignature(ctx context.Context, signature string) (*storage.PKCESession, error)

	// Delete removes a PKCE session by its code signature.
	Delete(ctx context.Context, signature string) error

	// DeleteExpired removes PKCE sessions whose authorization codes have expired.
	DeleteExpired(ctx context.Context) (int, error)
}

// ClientAssertionReplayRepository atomically consumes each CIMD client assertion jti once.
type ClientAssertionReplayRepository interface {
	// Consume inserts the client/jti pair until expiresAt. It must be atomic and must not join an ambient transaction.
	// A previously consumed pair returns a conflict StorageError.
	Consume(ctx context.Context, clientID, jti string, expiresAt time.Time) error

	// DeleteExpired removes replay records whose retention period has elapsed.
	DeleteExpired(ctx context.Context) (int, error)
}

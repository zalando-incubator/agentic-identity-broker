// Package ports defines interfaces for hexagonal architecture boundaries.
package ports

import (
	"context"
	"errors"
	"time"

	"github.com/agentic-identity-broker/agentic-identity-broker/internal/domain/domainevent"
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
	// ErrAgentGrantVersionMismatch identifies an Agent Grant precondition or CAS conflict.
	ErrAgentGrantVersionMismatch = errors.New("agent grant version mismatch")
	// ErrServiceAccountLinkInvalid identifies an account link with a missing or mismatched account.
	ErrServiceAccountLinkInvalid = errors.New("service account link is invalid")
	// ErrServiceAccountLinked identifies an account protected by an Agent link.
	ErrServiceAccountLinked = errors.New("service account is linked by an agent")
	// ErrRequiredServiceNotFound means that the service of a service requirement does not exist.
	ErrRequiredServiceNotFound = errors.New("required service not found")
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
//
//repolint:drivenport
type HealthChecker interface {
	// HealthCheck verifies storage backend is operational.
	// Lightweight operation for monitoring (5-20ms typical).
	// Returns nil if healthy, error with details if unhealthy.
	// Used by monitoring and readiness probes.
	HealthCheck(ctx context.Context) error
}

// StorageTransactionManager supplies a context shared by participating repository operations.
//
//repolint:drivenport
type StorageTransactionManager interface {
	BeginTX(ctx context.Context) (context.Context, error)
	Commit(ctx context.Context) error
	Rollback(ctx context.Context) error
}

// DomainEventAppender stores immutable occurrences outside any transaction in ctx.
//
//repolint:drivenport
type DomainEventAppender interface {
	// Append assigns RecordedAt. A duplicate ID returns a storage Conflict.
	Append(ctx context.Context, event *model.DomainEvent) error
}

// DomainEventRetention removes expired occurrences, oldest first.
//
//repolint:drivenport
type DomainEventRetention interface {
	// StorageTime samples the clock that assigns RecordedAt, outside any transaction in ctx.
	StorageTime(ctx context.Context) (time.Time, error)
	DeleteRecordedBefore(ctx context.Context, cutoff time.Time, limit int) (int64, error)
}

// DomainEventReferenceLookup identifies related objects whose operator-defined
// display names are read for a typed audit record.
type DomainEventReferenceLookup struct {
	AgentIDs         []id.AgentID
	PermissionSetIDs []id.PermissionSetID
	ServiceIDs       []id.ServiceID
}

// DomainEventReferenceReader reads current operator-defined display names across
// entity types in one storage read, bypassing domain caches and without
// decrypting credentials. Missing IDs are omitted.
//
//repolint:drivenport
type DomainEventReferenceReader interface {
	GetReferences(ctx context.Context, lookup DomainEventReferenceLookup) ([]domainevent.Reference, error)
}

// DomainEventPosition is a point in the ledger order (occurred_at, id).
type DomainEventPosition struct {
	OccurredAt time.Time
	ID         id.DomainEventID
}

// DomainEventOwnerQuery selects one page of the occurrences of one owner.
type DomainEventOwnerQuery struct {
	// StoredPrincipal is the policy-rendered owner value as the ledger stores it, not an
	// id.Principal. It is compared literally.
	StoredPrincipal string
	// Events are the event identifiers to include.
	Events []string
	// Before is an exclusive upper bound in the ledger order. Nil starts at the newest.
	Before *DomainEventPosition
	// Limit is the maximum number of records.
	Limit int
}

// DomainEventOwnerRecord is the part of an occurrence that an owner-facing reader uses.
type DomainEventOwnerRecord struct {
	ID         id.DomainEventID
	Event      string
	OccurredAt time.Time
	// Attributes holds each stored number as a json.Number.
	Attributes map[string]any
}

// DomainEventOwnerReader reads the occurrences of one owner, outside any transaction in ctx.
//
//repolint:drivenport
type DomainEventOwnerReader interface {
	// ListByPrincipal returns at most Limit records whose principal equals StoredPrincipal and
	// whose event is in Events, ordered by OccurredAt descending and then ID descending. An empty
	// StoredPrincipal, a Limit below 1, or a Before.OccurredAt that is not in whole microseconds is a
	// validation error. An empty Events returns no record.
	ListByPrincipal(ctx context.Context, query DomainEventOwnerQuery) ([]DomainEventOwnerRecord, error)
}

// ThirdpartyOAuth2ProviderDiscoveryStatusWriter records a failed discovery
// attempt without changing the service's active configuration or version.
//
//repolint:drivenport
type ThirdpartyOAuth2ProviderDiscoveryStatusWriter interface {
	// RecordDiscoveryFailure rejects a stale version or an attempt no later than
	// the stored attempt or success. failureCode contains no remote response data.
	RecordDiscoveryFailure(ctx context.Context, serviceID id.ServiceID, expectedVersion int64, completedAt time.Time, failureCode string) error
}

// ServiceAccountRepository persists service accounts. Every method is scoped by service: an
// account of another service is not found. The credential is opaque ciphertext on input and
// output. All errors are storage.StorageError; reads use the configured read timeout and writes
// the write timeout.
//
//repolint:drivenport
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
//
//repolint:drivenport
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
//
//repolint:drivenport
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

// CapabilityModelWriteLock serializes the writes whose checks span agents, permission sets,
// capabilities and grants: agent and permission-set coverage (FR-019, FR-021), the capability
// references an agent entry or a grant holds, and the active grants that block capability
// removal. A holder checks against permission sets read from storage, not a cache, so it sees
// every earlier holder's committed write on any replica.
//
//repolint:drivenport
type CapabilityModelWriteLock interface {
	// WithLock runs fn while it holds the lock across replicas. It returns without running fn
	// when ctx ends or the lock cannot be taken.
	WithLock(ctx context.Context, fn func(context.Context) error) error
}

// WithCapabilityModelWriteLock runs fn under lock, or directly when no lock is configured.
func WithCapabilityModelWriteLock(ctx context.Context, lock CapabilityModelWriteLock, fn func(context.Context) error) error {
	if lock == nil {
		return fn(ctx)
	}
	return lock.WithLock(ctx, fn)
}

// AgentCanonicalIDRepository resolves type-scoped canonical agent IDs.
//
//repolint:drivenport
type AgentCanonicalIDRepository interface {
	GetByCanonicalID(ctx context.Context, canonicalID string) (*storage.Agent, error)
}

// AgentGrantRepository persists only agent-kind self-grants.
// Save with nil expected is insert-only; nonnil expected atomically matches ID and version.
// Delete with nil expected is unconditional and returns the erased row.
// Revision conflicts return ErrAgentGrantVersionMismatch.
//
//repolint:drivenport
type AgentGrantRepository interface {
	AgentGrantReader
	Save(ctx context.Context, grant *storage.UserGrant, expected *storage.GrantRevision) (created bool, err error)
	Delete(ctx context.Context, agentID id.AgentID, expected *storage.GrantRevision) (*storage.UserGrant, error)
}

// AgentGrantReader reads an agent's own grant (agent-kind UserGrant) by agent UUID, without
// mutations. The agent-subject branch of token exchange and the session sweep read through it.
//
//repolint:drivenport
type AgentGrantReader interface {
	Get(ctx context.Context, agentID id.AgentID) (*storage.UserGrant, error)
}

// AgentGrantAgentReader reads Agent definitions without exposing mutations.
//
//repolint:drivenport
type AgentGrantAgentReader interface {
	Get(ctx context.Context, agentID id.AgentID) (*storage.Agent, error)
	GetByCanonicalID(ctx context.Context, canonicalID string) (*storage.Agent, error)
}

// AgentServiceRequirementRepository reads and changes the service requirements of one Agent. It writes no
// other Agent column except updated_at.
//
//repolint:drivenport
type AgentServiceRequirementRepository interface {
	// GetWithStoredRequirements is Get of the Agent repository, except that it keeps the difference
	// between an empty and a null scope list. A missing Agent is a not_found StorageError.
	GetWithStoredRequirements(ctx context.Context, agentID id.AgentID) (*storage.Agent, error)
	// WithLockedServiceRequirements locks the Agent row against other writers, reads the committed
	// definition with its account links and without client URIs, and runs change with the caller's
	// context. A nil write stores nothing. An error from change is returned and stores nothing.
	// A missing Agent is a not_found StorageError. If the written service no longer exists, the
	// error wraps ErrRequiredServiceNotFound.
	WithLockedServiceRequirements(ctx context.Context, agentID id.AgentID,
		change func(ctx context.Context, current *storage.Agent) (*storage.ServiceRequirementsWrite, error)) error
}

// AgentServiceAccountLinkLoader fills Agent account links in one query for readers that present,
// compare or check them. Agent reads leave links unloaded, so OAuth2 client lookups and runtime
// reads pay no extra query.
//
//repolint:drivenport
type AgentServiceAccountLinkLoader interface {
	LoadServiceAccountLinks(ctx context.Context, agents []*storage.Agent) error
}

// AgentDefinitionSnapshotReader reads an Agent's definition together with its account links in
// one statement, so the declaration and the links come from one committed state. Client URIs are
// not read. Agent-subject authorization reads through it, so the declaration it checks and the
// link it follows were never committed separately.
//
//repolint:drivenport
type AgentDefinitionSnapshotReader interface {
	GetWithServiceAccountLinks(ctx context.Context, agentID id.AgentID) (*storage.Agent, error)
}

// ServiceAccountCeilingReader reads all linked ceilings in one database snapshot,
// selecting only account ID, service ID, kind and scopes, without credentials.
//
//repolint:drivenport
type ServiceAccountCeilingReader interface {
	GetCeilings(ctx context.Context, links map[id.ServiceID]id.ServiceAccountID) ([]model.ServiceAccount, error)
}

// ServiceAccountLinkRepository checks whether any Agent links an account.
//
//repolint:drivenport
type ServiceAccountLinkRepository interface {
	IsLinked(ctx context.Context, accountID id.ServiceAccountID) (bool, error)
}

// UserGrantRepository stores human-kind grants only; kind is never inferred from principal text.
// Create and Update reject nil, missing-kind, unknown-kind and nonhuman entities with ErrorKindValidation.
// By-ID Get and Update treat agent-kind rows as NotFound; Delete leaves them untouched (idempotent).
// One human grant per principal-agent pair (upsert semantics).
//
//repolint:drivenport
type UserGrantRepository interface {
	// Create creates a new user grant or updates existing grant for same principal+agent (upsert).
	// The grant ID should be generated before calling this method.
	// On success, copies persisted ID, Version, CreatedAt, UpdatedAt and ValidUntil back to grant.
	// New rows start at version 1; conflicts increment the existing version.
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
	// On success, increments Version and copies persisted CreatedAt, UpdatedAt and defensive ValidUntil back to grant.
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

	// DeleteByAgent deletes only human-kind grants associated with an agent.
	// Deleting the Agent itself cascades both kinds through its foreign key.
	// Returns error if storage operation fails.
	// It is safe to call with non-existent agent (idempotent).
	DeleteByAgent(ctx context.Context, agentID id.AgentID) error

	// DeleteByPrincipalAndAgentID atomically deletes the owned grant and returns a defensive
	// snapshot of the row actually deleted, only after successful persistence.
	// Absence returns StorageError wrapping ports.ErrNotFound, never raw sql.ErrNoRows.
	// This revocation operation is not idempotent and returns no snapshot on error.
	DeleteByPrincipalAndAgentID(ctx context.Context, principal id.Principal, agentID id.AgentID) (*storage.UserGrant, error)
}

// UserGrantQueryRepository queries human-kind grants only, including for UUID-shaped principals.
// Every method excludes agent-kind rows in storage, preserving its own expiry rules.
//
//repolint:drivenport
type UserGrantQueryRepository interface {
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
}

// PermissionSetGrantReferenceCounter counts active grants of every principal kind protecting permission-set deletion.
//
//repolint:drivenport
type PermissionSetGrantReferenceCounter interface {
	// CountGrantsReferencingPermissionSet counts user grants whose granted_permission_sets
	// array contains an entry with the given permission set ID.
	// Used for permission set deletion protection — blocks deletion if count > 0.
	// Returns the count of user grants referencing this permission set.
	CountGrantsReferencingPermissionSet(ctx context.Context, psID id.PermissionSetID) (int, error)
}

// CapabilityGrantReferenceCounter counts active grants of every principal kind protecting capability deletion.
//
//repolint:drivenport
type CapabilityGrantReferenceCounter interface {
	// CountActiveGrantsReferencingCapability counts active user grants that hold the capability
	// in any granted permission-set entry. Used for capability deletion protection.
	CountActiveGrantsReferencingCapability(ctx context.Context, capabilityID id.CapabilityID) (int, error)
}

// UserSessionRepository stores and retrieves human-kind OAuth2 sessions only.
// Create and CreateIfAbsent reject wrong-kind entity input with ErrorKindValidation, never normalize it.
// By-ID Get treats agent-kind rows as NotFound; Delete leaves them untouched (idempotent).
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
// One session per (principal, service_id) pair.
//
// Every returned session carries ClientIdentitySuperseded, computed in the same read from the
// service's client identity and change history (storage.ClientIdentitySuperseded). Usability
// filters and counts treat a superseded or persisted-invalidated session as unusable. A session
// read never locks a service or history row.
//
//repolint:drivenport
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
	//
	// A new row and an upsert replacement store the session's ClientIdentityEpoch and
	// ClientIDInvalidatedAt, which is nil for every new connection.
	CreateIfAbsent(ctx context.Context, session *storage.UserSession) (*storage.UserSession, error)

	// Get retrieves a session by ID.
	// Returns StorageError with Kind=NotFound if session not found.
	Get(ctx context.Context, id id.SessionID) (*storage.UserSession, error)

	// FindByPrincipalAndService retrieves the session for a principal and service.
	// Returns nil if no session exists (not an error).
	FindByPrincipalAndService(ctx context.Context, principal id.Principal, serviceID id.ServiceID) (*storage.UserSession, error)

	// Delete deletes a session by ID.
	// Returns error if storage operation fails.
	// Idempotent: safe to delete non-existent session.
	Delete(ctx context.Context, id id.SessionID) error

	// DeleteByPrincipalAndService deletes the session for a principal and service.
	// Returns error if storage operation fails.
	// Idempotent: safe to delete non-existent session.
	DeleteByPrincipalAndService(ctx context.Context, principal id.Principal, serviceID id.ServiceID) error
}

// UserSessionQueryRepository queries human-kind session metadata and active sessions only.
//
//repolint:drivenport
type UserSessionQueryRepository interface {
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
}

// ServiceSessionReferenceCounter counts sessions of every principal kind protecting service identity and deletion.
//
//repolint:drivenport
type ServiceSessionReferenceCounter interface {
	// CountByService counts every session referencing a service, including expired ones.
	// Used to block deletion, issuer changes, and effective-audience changes.
	CountByService(ctx context.Context, serviceID id.ServiceID) (int, error)
}

// UserSessionRefreshRepository serializes a read-modify-write of one session's tokens, used by
// refresh and by re-connect. The callback sees the latest session under a lock; it returns true
// only when it has changed the session and the adapter must atomically persist the encrypted
// tokens, access expiry, refresh rejection, token type, scope, encryption context and callback generation.
// Only a new callback generation may replace the established upstream client identity.
// Only human-kind rows reach the callback; wrong-kind callback output fails validation.
// A nil session means the principal has no session for that service.
//
// The adapter persists ClientIDInvalidatedAt and ClientIdentityEpoch. A callback can set
// ClientIDInvalidatedAt. Only a new callback generation can clear it or change the epoch;
// otherwise the adapter keeps the stored values and returns the merged session. The session that
// the callback receives carries a ClientIdentitySuperseded value read after the row lock was
// acquired, so it reflects every client-identity change committed while the call waited for the
// lock. The same post-lock read fills LockedService (service version, credential source,
// canonical ID). A callback persists a file-detected ClientIDInvalidatedAt only when that binding
// and the callback generation match the ones its comparison used. The lock never covers a service
// or history row.
//
//repolint:drivenport
type UserSessionRefreshRepository interface {
	WithLockedSession(ctx context.Context, principal id.Principal, serviceID id.ServiceID, refresh func(context.Context, *storage.UserSession) (bool, error)) (*storage.UserSession, error)
}

// UserSessionExpiryRepository lists human-kind sessions due for a bounded admin sweep.
// Sessions without a recorded access-token expiry are never returned.
//
// Every returned session carries ClientIdentitySuperseded, computed in the same read from the
// service's client identity and change history (storage.ClientIdentitySuperseded). Usability
// filters and counts treat a superseded or persisted-invalidated session as unusable. A session
// read never locks a service or history row.
//
//repolint:drivenport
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

// ServiceAccountSessionRepository serves agent-kind sessions (Service Account Sessions) only.
// The owner is always the agent; kind is fixed to agent and never inferred from principal text.
//
//repolint:drivenport
type ServiceAccountSessionRepository interface {
	// FindByAgentAndService returns the agent's session for the service, or a not_found
	// StorageError. The session carries its encrypted tokens.
	FindByAgentAndService(ctx context.Context, agentID id.AgentID, serviceID id.ServiceID) (*storage.UserSession, error)
	// WithLockedServiceAccountSession serializes replacement per (agent, service) with a
	// transaction-scoped advisory lock over kind, agent and service. replace receives the current
	// session or nil and returns the session to store, or nil to keep the current one. A stored
	// replacement keeps the current session's ID. The result is the stored or kept session.
	WithLockedServiceAccountSession(ctx context.Context, agentID id.AgentID, serviceID id.ServiceID,
		replace func(context.Context, *storage.UserSession) (*storage.UserSession, error)) (*storage.UserSession, error)
}

// ServiceAccountSessionSweepRepository lists and removes agent-kind sessions for the session sweep.
// It never selects token columns.
//
//repolint:drivenport
type ServiceAccountSessionSweepRepository interface {
	// ListServiceAccountSessions returns at most limit sessions with an ID greater than after, in
	// ID order, without tokens. A zero after starts at the first session. limit must be in [1, 1000].
	ListServiceAccountSessions(ctx context.Context, after id.SessionID, limit int) ([]*storage.UserSession, error)
	// DeleteUnchanged removes the session only if it still has the given updated_at, and reports
	// whether it removed it.
	DeleteUnchanged(ctx context.Context, sessionID id.SessionID, updatedAt time.Time) (bool, error)
}

// UserSessionHealthRepository counts human-kind sessions for session-health metrics.
// It reads metadata columns only and never returns or decrypts token material.
//
// Counts treat a session as not refreshable when storage.ClientIdentitySuperseded holds for it,
// computed in the same read from the service's client identity and change history, or when it
// records a Client-ID Invalidation. The read never locks a service or history row.
//
//repolint:drivenport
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
//
//repolint:drivenport
type PermissionSetRepository interface {
	Create(ctx context.Context, ps *storage.PermissionSet) error
	Get(ctx context.Context, id id.PermissionSetID) (*storage.PermissionSet, error)
	GetByIDs(ctx context.Context, ids []id.PermissionSetID) ([]*storage.PermissionSet, error)
	// Update persists ps. In one serializable transaction it returns ErrorKindConflict when the
	// agents that declare the set differ from expected by ID or updated_at. It compares
	// references only; the caller evaluates the capability rules.
	Update(ctx context.Context, ps *storage.PermissionSet, expected []storage.AgentReference) error
	// Delete reports whether the primary permission-set row was actually deleted; absence is false, nil.
	Delete(ctx context.Context, id id.PermissionSetID) (bool, error)
	List(ctx context.Context, serviceID id.ServiceID) ([]*storage.PermissionSet, error)
	CountAgentsReferencingPermissionSet(ctx context.Context, id id.PermissionSetID) (int, error)
	CountPermissionSetsForService(ctx context.Context, serviceID id.ServiceID) (int, error)
}

// PermissionSetCanonicalIDRepository resolves and batch-loads type-scoped canonical permission-set IDs.
//
//repolint:drivenport
type PermissionSetCanonicalIDRepository interface {
	GetByCanonicalID(ctx context.Context, canonicalID string) (*storage.PermissionSet, error)
	GetCanonicalIDs(ctx context.Context, ids []id.PermissionSetID) (map[id.PermissionSetID]string, error)
}

// CapabilityGroupRepository stores Capability Group aggregates. Create and Update write the
// group, its capabilities and their service scopes in one transaction; capability canonical-ID
// unique violations are ErrorKindValidation. Update deletes stored capabilities omitted from
// the group, and Update and Delete return ErrorKindConflict when a removed capability is
// included by a permission set or held by an active grant.
//
//repolint:drivenport
type CapabilityGroupRepository interface {
	Create(ctx context.Context, group *storage.CapabilityGroup) error
	Get(ctx context.Context, id id.CapabilityGroupID) (*storage.CapabilityGroup, error)
	Update(ctx context.Context, group *storage.CapabilityGroup) error
	// Delete reports whether the group row was actually deleted; absence is false, nil.
	Delete(ctx context.Context, id id.CapabilityGroupID) (bool, error)
	List(ctx context.Context) ([]*storage.CapabilityGroup, error)
}

// CapabilityRepository reads capability definitions across groups.
//
//repolint:drivenport
type CapabilityRepository interface {
	// GetByIDs returns existing capabilities once per ID, in requested order; missing IDs are omitted.
	GetByIDs(ctx context.Context, ids []id.CapabilityID) ([]storage.Capability, error)
	CountPermissionSetsReferencingCapability(ctx context.Context, capabilityID id.CapabilityID) (int, error)
}

// CapabilityCanonicalIDRepository resolves capability-group and capability canonical IDs.
//
//repolint:drivenport
type CapabilityCanonicalIDRepository interface {
	ResolveGroupCanonicalID(ctx context.Context, canonicalID string) (id.CapabilityGroupID, error)
	ResolveCapabilityCanonicalID(ctx context.Context, canonicalID string) (id.CapabilityID, error)
}

// AgentPermissionSetReferenceRepository lists the agents that declare a permission set.
//
//repolint:drivenport
type AgentPermissionSetReferenceRepository interface {
	ListByPermissionSet(ctx context.Context, permissionSetID id.PermissionSetID) ([]*storage.Agent, error)
}

// ToolApprovalRepository defines core CRUD operations for tool approval entities.
// Follows ISP: max 6 methods. Implementations return approvals with a non-nil ParamsPattern.
//
//repolint:drivenport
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
//
//repolint:drivenport
type ToolApprovalQueryRepository interface {
	// ListAllActive lists all active approvals, optionally filtered by principal and active agent sessions.
	ListAllActive(ctx context.Context, principalFilter *id.Principal, activeAgentSessionIDs []string) ([]*storage.ToolApproval, error)

	// FindPendingByKey returns the active pending approval for its deduplication key, or nil when absent.
	FindPendingByKey(ctx context.Context, principal id.Principal, agentID id.AgentID, toolName, argumentsHash string) (*storage.ToolApproval, error)

	// ListPermanentByPrincipal lists permanent approvals/denials for a principal.
	ListPermanentByPrincipal(ctx context.Context, principal id.Principal) ([]*storage.ToolApproval, error)
}

// ToolApprovalMetricsRepository defines the pending-approval counts for rate limiting and for the
// approval.pending gauge.
//
//repolint:drivenport
type ToolApprovalMetricsRepository interface {
	// CountPendingByPrincipalAndAgent counts pending (non-expired) approvals for rate limiting.
	CountPendingByPrincipalAndAgent(ctx context.Context, principal id.Principal, agentID id.AgentID) (int, error)

	// CountPendingByAgent counts pending (non-expired) approvals of each agent. An agent without
	// one is absent from the result.
	CountPendingByAgent(ctx context.Context) (map[id.AgentID]int, error)
}

// ApprovalSyncStateRepository manages the global approval sync version counter.
//
//repolint:drivenport
type ApprovalSyncStateRepository interface {
	// GetVersion returns the current sync version.
	GetVersion(ctx context.Context) (int64, error)

	// IncrementVersion atomically increments the version counter.
	// Returns the new version.
	IncrementVersion(ctx context.Context) (int64, error)
}

// ApprovalMutationSyncRepository reports whether approval mutations update the sync version atomically.
//
//repolint:drivenport
type ApprovalMutationSyncRepository interface {
	ApprovalMutationsSyncAtomically() bool
}

// ClientCredentialRepository manages broker-issued OAuth2 client credentials.
// One credential set per agent (enforced by UNIQUE on agent_id).
//
//repolint:drivenport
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
//
//repolint:drivenport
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
//
//repolint:drivenport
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
//
//repolint:drivenport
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
//
//repolint:drivenport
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
//
//repolint:drivenport
type ClientAssertionReplayRepository interface {
	// Consume inserts the client/jti pair until expiresAt. It must be atomic and must not join an ambient transaction.
	// A previously consumed pair returns a conflict StorageError.
	Consume(ctx context.Context, clientID, jti string, expiresAt time.Time) error

	// DeleteExpired removes replay records whose retention period has elapsed.
	DeleteExpired(ctx context.Context) (int, error)
}

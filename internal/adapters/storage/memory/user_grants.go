package memory

import (
	"context"
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/agentic-identity-broker/agentic-identity-broker/internal/domain/id"
	"github.com/agentic-identity-broker/agentic-identity-broker/internal/domain/model"
	"github.com/agentic-identity-broker/agentic-identity-broker/internal/domain/storage"
	"github.com/agentic-identity-broker/agentic-identity-broker/internal/ports"
)

// UserGrantRepository provides in-memory storage for UserGrant entities of both principal kinds.
// Its ports.UserGrantRepository methods are human-scoped except DeleteByAgent and
// CountGrantsReferencingPermissionSet; AgentGrantRepository reads and writes the agent rows
// under the same mutex, so the kind-scoped unique index is shared as in PostgreSQL.
// Implements upsert semantics: one grant per (principal kind, principal, agent_id).
type UserGrantRepository struct {
	mu                  sync.RWMutex
	grants              map[id.GrantID]*storage.UserGrant              // ID -> Grant
	byPrincipalAndAgent map[string]id.GrantID                          // "kind:principal:agent_id" -> ID
	grantIDsByAgent     map[id.AgentID][]id.GrantID                    // agent_id -> []grant_id (for cascade delete)
	agentVersions       map[id.GrantID]int64                           // agent-kind grant -> version
	agentBindings       map[id.GrantID][]storage.ServiceAccountBinding // agent-kind grant -> bindings
	psRepo              ports.PermissionSetRepository                  // optional: for service-based lookups
}

// NewUserGrantRepository creates a new in-memory user grant repository.
func NewUserGrantRepository() *UserGrantRepository {
	return &UserGrantRepository{
		grants:              make(map[id.GrantID]*storage.UserGrant),
		byPrincipalAndAgent: make(map[string]id.GrantID),
		grantIDsByAgent:     make(map[id.AgentID][]id.GrantID),
		agentVersions:       make(map[id.GrantID]int64),
		agentBindings:       make(map[id.GrantID][]storage.ServiceAccountBinding),
	}
}

// WithPermissionSetRepository sets the permission set repository for service-based lookups.
func (r *UserGrantRepository) WithPermissionSetRepository(psRepo ports.PermissionSetRepository) *UserGrantRepository {
	r.psRepo = psRepo
	return r
}

// Create creates a new user grant or updates existing grant for same principal+agent (upsert semantics).
// On success, copies persisted metadata back into grant without sharing its expiry pointer.
func (r *UserGrantRepository) Create(ctx context.Context, grant *storage.UserGrant) error {
	if err := requireHumanGrant("CreateUserGrant", grant); err != nil {
		return err
	}
	r.mu.Lock()
	defer r.mu.Unlock()

	stored := grant.Copy()
	if stored.ID.IsZero() {
		stored.ID = id.NewGrantID()
	}

	key := principalAgentKey(storage.PrincipalKindHuman, stored.Principal, stored.AgentID)
	if existingID, exists := r.byPrincipalAndAgent[key]; exists {
		stored.ID = existingID
		stored.CreatedAt = r.grants[existingID].CreatedAt
	} else {
		r.byPrincipalAndAgent[key] = stored.ID
		r.grantIDsByAgent[stored.AgentID] = append(r.grantIDsByAgent[stored.AgentID], stored.ID)
	}
	r.grants[stored.ID] = stored

	grant.ID = stored.ID
	grant.CreatedAt = stored.CreatedAt
	grant.UpdatedAt = stored.UpdatedAt
	grant.ValidUntil = nil
	if stored.ValidUntil != nil {
		validUntil := *stored.ValidUntil
		grant.ValidUntil = &validUntil
	}

	return nil
}

// Get retrieves a user grant by ID.
// Returns StorageError with Kind=NotFound if grant not found.
// Returns deep copy to prevent external mutation.
func (r *UserGrantRepository) Get(ctx context.Context, grantID id.GrantID) (*storage.UserGrant, error) {
	r.mu.RLock()
	defer r.mu.RUnlock()

	grant, exists := r.grants[grantID]
	if !exists || !isHumanGrant(grant) {
		return nil, storage.NewStorageError(
			"GetUserGrant",
			storage.ErrorKindNotFound,
			ports.ErrNotFound,
			"user grant not found",
		)
	}

	return grant.Copy(), nil
}

// Update updates an existing user grant.
// Returns StorageError with Kind=NotFound if grant not found.
func (r *UserGrantRepository) Update(ctx context.Context, grant *storage.UserGrant) error {
	r.mu.Lock()
	defer r.mu.Unlock()

	existing, exists := r.grants[grant.ID]
	if !exists || !isHumanGrant(existing) {
		return storage.NewStorageError(
			"UpdateUserGrant",
			storage.ErrorKindNotFound,
			ports.ErrNotFound,
			"user grant not found",
		)
	}

	stored := grant.Copy()
	stored.CreatedAt = existing.CreatedAt
	r.grants[stored.ID] = stored

	grant.ID = stored.ID
	grant.CreatedAt = stored.CreatedAt
	grant.UpdatedAt = stored.UpdatedAt
	grant.ValidUntil = nil
	if stored.ValidUntil != nil {
		validUntil := *stored.ValidUntil
		grant.ValidUntil = &validUntil
	}

	return nil
}

// Delete deletes a user grant by ID.
// Idempotent: returns nil if grant doesn't exist.
func (r *UserGrantRepository) Delete(ctx context.Context, grantID id.GrantID) error {
	r.mu.Lock()
	defer r.mu.Unlock()

	// Get grant to clean up indexes
	if grant, exists := r.grants[grantID]; exists && isHumanGrant(grant) {
		delete(r.byPrincipalAndAgent, grantIndexKey(grant))
		r.removeGrantFromAgentIndex(grant.AgentID, grantID)
		delete(r.grants, grantID)
	}

	return nil
}

// ListByPrincipalAndAgent retrieves all grants for a principal and specific agent.
// Includes expired grants (filtering happens in ConsentService).
// Returns empty slice if no grants exist (not an error).
// Returns deep copies to prevent external mutation.
func (r *UserGrantRepository) ListByPrincipalAndAgent(ctx context.Context, principal id.Principal, agentID id.AgentID) ([]*storage.UserGrant, error) {
	r.mu.RLock()
	defer r.mu.RUnlock()

	key := principalAgentKey(storage.PrincipalKindHuman, principal, agentID)
	grantID, exists := r.byPrincipalAndAgent[key]
	if !exists {
		return []*storage.UserGrant{}, nil
	}

	grant, exists := r.grants[grantID]
	if !exists {
		return []*storage.UserGrant{}, nil
	}

	return []*storage.UserGrant{grant.Copy()}, nil
}

// FindByPrincipalAndAgent retrieves the grant for a principal and agent pair.
// Returns nil if no grant exists (checked by caller to distinguish from error).
// Returns StorageError with Kind=NotFound if grant not found.
// Returns deep copy to prevent external mutation.
func (r *UserGrantRepository) FindByPrincipalAndAgent(ctx context.Context, principal id.Principal, agentID id.AgentID) (*storage.UserGrant, error) {
	r.mu.RLock()
	defer r.mu.RUnlock()

	key := principalAgentKey(storage.PrincipalKindHuman, principal, agentID)
	grantID, exists := r.byPrincipalAndAgent[key]
	if !exists {
		return nil, storage.NewStorageError(
			"FindUserGrant",
			storage.ErrorKindNotFound,
			ports.ErrNotFound,
			"user grant not found",
		)
	}

	grant, exists := r.grants[grantID]
	if !exists {
		return nil, storage.NewStorageError(
			"FindUserGrant",
			storage.ErrorKindNotFound,
			ports.ErrNotFound,
			"user grant not found",
		)
	}

	return grant.Copy(), nil
}

// DeleteByAgent deletes all grants associated with an agent, of both principal kinds,
// including an agent grant's version and bindings.
// Used during cascade deletion when agent is deleted (FR-021).
// Idempotent: returns nil if agent has no grants.
func (r *UserGrantRepository) DeleteByAgent(ctx context.Context, agentID id.AgentID) error {
	r.mu.Lock()
	defer r.mu.Unlock()

	// Get all grant IDs for this agent
	grantIDs, exists := r.grantIDsByAgent[agentID]
	if !exists || len(grantIDs) == 0 {
		return nil
	}

	// Delete all grants for this agent
	for _, grantID := range grantIDs {
		if grant, exists := r.grants[grantID]; exists {
			delete(r.byPrincipalAndAgent, grantIndexKey(grant))
			delete(r.grants, grantID)
			delete(r.agentVersions, grantID)
			delete(r.agentBindings, grantID)
		}
	}

	// Remove agent index
	delete(r.grantIDsByAgent, agentID)

	return nil
}

// DeleteByPrincipalAndAgentID returns a defensive snapshot of the grant it deletes.
// Returns StorageError wrapping ports.ErrNotFound when no grant exists for the pair.
// This is NOT idempotent: absence of a grant is an error (revocation semantics FR-014).
func (r *UserGrantRepository) DeleteByPrincipalAndAgentID(ctx context.Context, principal id.Principal, agentID id.AgentID) (*storage.UserGrant, error) {
	r.mu.Lock()
	defer r.mu.Unlock()

	key := principalAgentKey(storage.PrincipalKindHuman, principal, agentID)
	grantID, exists := r.byPrincipalAndAgent[key]
	grant := r.grants[grantID]
	if !exists || grant == nil {
		return nil, storage.NewStorageError(
			"DeleteByPrincipalAndAgentID",
			storage.ErrorKindNotFound,
			ports.ErrNotFound,
			"no active grant exists for this principal and agent",
		)
	}
	snapshot := grant.Copy()

	// Remove from principal+agent index
	delete(r.byPrincipalAndAgent, key)

	// Remove from agent index
	r.removeGrantFromAgentIndex(agentID, grantID)

	// Remove grant
	delete(r.grants, grantID)

	return snapshot, nil
}

// principalAgentKey creates the composite key of the kind-scoped unique index.
func principalAgentKey(kind storage.PrincipalKind, principal id.Principal, agentID id.AgentID) string {
	return string(kind) + ":" + principal.String() + ":" + agentID.String()
}

// isHumanGrant reports whether a stored grant is human. Human grants are stored and returned
// with the kind unset: it is implied by the human-scoped port.
func isHumanGrant(grant *storage.UserGrant) bool {
	return grant.PrincipalKind != storage.PrincipalKindAgent
}

// grantIndexKey returns the unique-index key of a stored grant of either kind.
func grantIndexKey(grant *storage.UserGrant) string {
	if isHumanGrant(grant) {
		return principalAgentKey(storage.PrincipalKindHuman, grant.Principal, grant.AgentID)
	}
	return principalAgentKey(storage.PrincipalKindAgent, grant.Principal, grant.AgentID)
}

func requireHumanGrant(operation string, grant *storage.UserGrant) error {
	if grant.PrincipalKind != "" && grant.PrincipalKind != storage.PrincipalKindHuman {
		return storage.NewStorageError(operation, storage.ErrorKindValidation, nil, "the user grant repository stores human grants only")
	}
	return nil
}

// ListByPrincipal retrieves all active grants for a principal across all agents.
// Filters expired grants (valid_until < NOW()).
// Returns empty slice if no active grants exist (not an error).
// Returns deep copies to prevent external mutation.
func (r *UserGrantRepository) ListByPrincipal(ctx context.Context, principal id.Principal) ([]storage.UserGrant, error) {
	r.mu.RLock()
	defer r.mu.RUnlock()

	var activeGrants []storage.UserGrant

	// Iterate through all grants and filter by principal
	for _, grant := range r.grants {
		if isHumanGrant(grant) && grant.Principal == principal && grant.IsActive() {
			activeGrants = append(activeGrants, *grant.Copy())
		}
	}

	return activeGrants, nil
}

// CountAgentsByPrincipalAndServiceID counts distinct agents for the exact principal
// whose GrantedPermissionSets include the given service. Expired grants are included for session dependency warnings.
func (r *UserGrantRepository) CountAgentsByPrincipalAndServiceID(ctx context.Context, principal id.Principal, serviceID id.ServiceID) (int, error) {
	r.mu.RLock()
	defer r.mu.RUnlock()

	agentSet := make(map[id.AgentID]bool)
	for _, grant := range r.grants {
		if isHumanGrant(grant) && grant.Principal == principal && r.grantReferencesService(ctx, grant, serviceID) {
			agentSet[grant.AgentID] = true
		}
	}

	return len(agentSet), nil
}

// ListByPrincipalAndServiceID returns distinct agent IDs for the exact principal
// whose GrantedPermissionSets include the given service. Expired grants are included for session dependency warnings.
func (r *UserGrantRepository) ListByPrincipalAndServiceID(ctx context.Context, principal id.Principal, serviceID id.ServiceID) ([]id.AgentID, error) {
	r.mu.RLock()
	defer r.mu.RUnlock()

	agentSet := make(map[id.AgentID]bool)
	for _, grant := range r.grants {
		if isHumanGrant(grant) && grant.Principal == principal && r.grantReferencesService(ctx, grant, serviceID) {
			agentSet[grant.AgentID] = true
		}
	}

	result := make([]id.AgentID, 0, len(agentSet))
	for agentID := range agentSet {
		result = append(result, agentID)
	}

	return result, nil
}

// CountGrantsReferencingPermissionSet counts active grants of both principal kinds that contain
// the given permission set ID.
func (r *UserGrantRepository) CountGrantsReferencingPermissionSet(_ context.Context, psID id.PermissionSetID) (int, error) {
	r.mu.RLock()
	defer r.mu.RUnlock()

	count := 0
	for _, grant := range r.grants {
		if !grant.IsActive() {
			continue
		}
		for _, entry := range grant.GrantedPermissionSets {
			if entry.PermissionSetID == psID {
				count++
				break
			}
		}
	}
	return count, nil
}

// grantReferencesService checks if any of the grant's permission set entries
// include the given service ID. Unlike CountGrantsReferencingPermissionSet,
// this helper does NOT filter by expiry — it matches all grants regardless of
// valid_until. Callers use it for principal-scoped agent-association lookups,
// not deletion-protection, so expired grants are intentionally included.
func (r *UserGrantRepository) grantReferencesService(ctx context.Context, grant *storage.UserGrant, serviceID id.ServiceID) bool {
	for _, entry := range grant.GrantedPermissionSets {
		for _, svcID := range entry.IncludedServiceIDs {
			if svcID == serviceID {
				return true
			}
		}
	}

	return false
}

// removeGrantFromAgentIndex removes a grant ID from the agent's grant list.
func (r *UserGrantRepository) removeGrantFromAgentIndex(agentID id.AgentID, grantID id.GrantID) {
	grantIDs, exists := r.grantIDsByAgent[agentID]
	if !exists {
		return
	}

	// Find and remove grant ID
	for i, id := range grantIDs {
		if id == grantID {
			// Remove by swapping with last element and truncating
			grantIDs[i] = grantIDs[len(grantIDs)-1]
			r.grantIDsByAgent[agentID] = grantIDs[:len(grantIDs)-1]
			break
		}
	}

	// Clean up empty agent index
	if len(r.grantIDsByAgent[agentID]) == 0 {
		delete(r.grantIDsByAgent, agentID)
	}
}

// CreateTestGrant creates a user grant WITHOUT validation - for testing expired/invalid grants.
// This method MUST NOT be used in production - it bypasses all validation.
// Only available on memory storage for testing purposes.
func (r *UserGrantRepository) CreateTestGrant(ctx context.Context, grant *storage.UserGrant) error {
	r.mu.Lock()
	defer r.mu.Unlock()

	if err := requireHumanGrant("CreateTestGrant", grant); err != nil {
		return err
	}
	// Generate ID if not provided
	if grant.ID.IsZero() {
		grant.ID = id.NewGrantID()
	}

	// Check if grant already exists for this principal+agent pair (upsert semantics)
	key := principalAgentKey(storage.PrincipalKindHuman, grant.Principal, grant.AgentID)
	if existingID, exists := r.byPrincipalAndAgent[key]; exists {
		// Update existing grant
		existingGrant := r.grants[existingID]
		existingGrant.ValidUntil = grant.ValidUntil
		existingGrant.GrantedPermissionSets = grant.GrantedPermissionSets
		existingGrant.UpdatedAt = grant.UpdatedAt

		// Copy back the existing ID to the provided grant
		grant.ID = existingID
	} else {
		// Store new grant
		r.grants[grant.ID] = grant.Copy()
		r.byPrincipalAndAgent[key] = grant.ID

		// Update agent index for cascade delete
		r.grantIDsByAgent[grant.AgentID] = append(r.grantIDsByAgent[grant.AgentID], grant.ID)
	}

	return nil
}

var _ ports.AgentGrantRepository = (*AgentGrantRepository)(nil)

// serviceAccountGetter reads a service account within its service.
type serviceAccountGetter interface {
	Get(ctx context.Context, serviceID id.ServiceID, accountID id.ServiceAccountID) (*model.ServiceAccount, error)
}

// AgentGrantRepository stores agent grants in the same grant store as the human grants, under
// its mutex. Lock order is this store, then the service-account store.
type AgentGrantRepository struct {
	grants   *UserGrantRepository
	accounts serviceAccountGetter
}

// NewAgentGrantRepository creates an agent-grant repository on the shared grant store. The
// grant store's permission-set repository and accounts check the references of every write.
func NewAgentGrantRepository(grants *UserGrantRepository, accounts serviceAccountGetter) *AgentGrantRepository {
	return &AgentGrantRepository{grants: grants, accounts: accounts}
}

// Get returns the agent's grant, expired or not, with its bindings and version.
func (r *AgentGrantRepository) Get(_ context.Context, agentID id.AgentID) (*storage.AgentGrant, error) {
	r.grants.mu.RLock()
	defer r.grants.mu.RUnlock()

	grant := r.lookup(agentID)
	if grant == nil {
		return nil, agentGrantNotFound("GetAgentGrant")
	}
	return grant, nil
}

// Save creates or replaces the agent's grant whole, after checking that every permission set
// and bound account exists and that each account belongs to its service.
func (r *AgentGrantRepository) Save(ctx context.Context, grant *storage.AgentGrant, expectedVersion *int64) (bool, error) {
	const operation = "SaveAgentGrant"
	candidate, err := agentGrantCandidate(operation, grant)
	if err != nil {
		return false, err
	}

	r.grants.mu.Lock()
	defer r.grants.mu.Unlock()

	agentID := candidate.Grant.AgentID
	key := principalAgentKey(storage.PrincipalKindAgent, candidate.Grant.Principal, agentID)
	existingID, exists := r.grants.byPrincipalAndAgent[key]
	if expectedVersion != nil && (!exists || r.grants.agentVersions[existingID] != *expectedVersion) {
		return false, agentGrantVersionMismatch(operation)
	}
	if err := r.checkReferences(ctx, operation, candidate); err != nil {
		return false, err
	}

	stored := candidate.Grant.Copy()
	version := int64(1)
	if exists {
		previous := r.grants.grants[existingID]
		stored.ID = existingID
		stored.CreatedAt = previous.CreatedAt
		version = r.grants.agentVersions[existingID] + 1
	} else {
		if stored.ID.IsZero() {
			stored.ID = id.NewGrantID()
		}
		r.grants.byPrincipalAndAgent[key] = stored.ID
		r.grants.grantIDsByAgent[agentID] = append(r.grants.grantIDsByAgent[agentID], stored.ID)
	}
	r.grants.grants[stored.ID] = stored
	r.grants.agentVersions[stored.ID] = version
	r.grants.agentBindings[stored.ID] = slices.Clone(candidate.Bindings)

	grant.Grant.ID = stored.ID
	grant.Grant.Principal = stored.Principal
	grant.Grant.PrincipalKind = stored.PrincipalKind
	grant.Grant.CreatedAt = stored.CreatedAt
	grant.Grant.UpdatedAt = stored.UpdatedAt
	grant.Version = version
	return !exists, nil
}

// Delete removes the agent's grant with its version and bindings and returns the snapshot.
func (r *AgentGrantRepository) Delete(_ context.Context, agentID id.AgentID, expectedVersion *int64) (*storage.AgentGrant, error) {
	const operation = "DeleteAgentGrant"
	r.grants.mu.Lock()
	defer r.grants.mu.Unlock()

	snapshot := r.lookup(agentID)
	switch {
	case snapshot == nil && expectedVersion != nil:
		return nil, agentGrantVersionMismatch(operation)
	case snapshot == nil:
		return nil, agentGrantNotFound(operation)
	case expectedVersion != nil && snapshot.Version != *expectedVersion:
		return nil, agentGrantVersionMismatch(operation)
	}
	grantID := snapshot.Grant.ID
	delete(r.grants.byPrincipalAndAgent, principalAgentKey(storage.PrincipalKindAgent, snapshot.Grant.Principal, agentID))
	r.grants.removeGrantFromAgentIndex(agentID, grantID)
	delete(r.grants.grants, grantID)
	delete(r.grants.agentVersions, grantID)
	delete(r.grants.agentBindings, grantID)
	return snapshot, nil
}

// ListAgentsBindingServiceAccount returns the distinct agents whose grants, expired ones
// included, bind the account, in ascending order.
func (r *AgentGrantRepository) ListAgentsBindingServiceAccount(_ context.Context, accountID id.ServiceAccountID) ([]id.AgentID, error) {
	r.grants.mu.RLock()
	defer r.grants.mu.RUnlock()
	return r.bindingAgents(accountID), nil
}

// WithoutBindings runs remove while no agent grant binds the account, holding the grant store's
// lock so that no write can bind it meanwhile. A bound account is a conflict wrapping
// ports.ErrServiceAccountReferenced.
func (r *AgentGrantRepository) WithoutBindings(accountID id.ServiceAccountID, remove func() error) error {
	r.grants.mu.Lock()
	defer r.grants.mu.Unlock()
	if len(r.bindingAgents(accountID)) > 0 {
		return storage.NewStorageError("DeleteServiceAccount", storage.ErrorKindConflict, ports.ErrServiceAccountReferenced, "service account is bound by an agent grant")
	}
	return remove()
}

func (r *AgentGrantRepository) bindingAgents(accountID id.ServiceAccountID) []id.AgentID {
	agents := []id.AgentID{}
	for grantID, bindings := range r.grants.agentBindings {
		for _, binding := range bindings {
			if binding.ServiceAccountID == accountID {
				agents = append(agents, r.grants.grants[grantID].AgentID)
				break
			}
		}
	}
	slices.SortFunc(agents, func(a, b id.AgentID) int { return strings.Compare(a.String(), b.String()) })
	return slices.Compact(agents)
}

// lookup returns a copy of the agent's grant; the caller holds the lock.
func (r *AgentGrantRepository) lookup(agentID id.AgentID) *storage.AgentGrant {
	grantID, exists := r.grants.byPrincipalAndAgent[principalAgentKey(storage.PrincipalKindAgent, id.Principal(agentID.String()), agentID)]
	if !exists {
		return nil
	}
	return &storage.AgentGrant{
		Grant:    *r.grants.grants[grantID].Copy(),
		Bindings: slices.Clone(r.grants.agentBindings[grantID]),
		Version:  r.grants.agentVersions[grantID],
	}
}

func (r *AgentGrantRepository) checkReferences(ctx context.Context, operation string, grant *storage.AgentGrant) error {
	setIDs := grant.PermissionSetIDs()
	if len(setIDs) > 0 {
		if r.grants.psRepo == nil {
			return storage.NewStorageError(operation, storage.ErrorKindUnknown, nil, "permission sets are not wired")
		}
		sets, err := r.grants.psRepo.GetByIDs(ctx, setIDs)
		if err != nil {
			return storage.NewStorageError(operation, storage.ErrorKindUnknown, err, "failed to read permission sets")
		}
		found := make(map[id.PermissionSetID]bool, len(sets))
		for _, set := range sets {
			found[set.ID] = true
		}
		for _, setID := range setIDs {
			if !found[setID] {
				return agentGrantReferenceMissing(operation)
			}
		}
	}
	for _, binding := range grant.Bindings {
		if r.accounts == nil {
			return agentGrantReferenceMissing(operation)
		}
		if _, err := r.accounts.Get(ctx, binding.ServiceID, binding.ServiceAccountID); err != nil {
			if ports.IsNotFoundErr(err) {
				return agentGrantReferenceMissing(operation)
			}
			return storage.NewStorageError(operation, storage.ErrorKindUnknown, err, "failed to read service account")
		}
	}
	return nil
}

// agentGrantCandidate fills the kind and principal of an agent grant and checks its invariants.
func agentGrantCandidate(operation string, grant *storage.AgentGrant) (*storage.AgentGrant, error) {
	if grant == nil {
		return nil, storage.NewStorageError(operation, storage.ErrorKindValidation, nil, "agent grant is required")
	}
	candidate := grant.Copy()
	agentPrincipal := id.Principal(candidate.Grant.AgentID.String())
	if candidate.Grant.PrincipalKind == "" {
		candidate.Grant.PrincipalKind = storage.PrincipalKindAgent
	}
	if candidate.Grant.Principal == "" {
		candidate.Grant.Principal = agentPrincipal
	}
	candidate.Version = 1
	if candidate.Grant.AgentID.IsZero() {
		return nil, storage.NewStorageError(operation, storage.ErrorKindValidation, nil, "agent grant needs an agent")
	}
	if err := candidate.Validate(); err != nil {
		return nil, storage.NewStorageError(operation, storage.ErrorKindValidation, err, err.Error())
	}
	now := time.Now().UTC()
	if candidate.Grant.CreatedAt.IsZero() {
		candidate.Grant.CreatedAt = now
	}
	if candidate.Grant.UpdatedAt.IsZero() {
		candidate.Grant.UpdatedAt = now
	}
	return candidate, nil
}

func agentGrantNotFound(operation string) error {
	return storage.NewStorageError(operation, storage.ErrorKindNotFound, ports.ErrNotFound, "agent grant not found")
}

func agentGrantVersionMismatch(operation string) error {
	return storage.NewStorageError(operation, storage.ErrorKindConflict, ports.ErrAgentGrantVersionMismatch, "agent grant version mismatch")
}

func agentGrantReferenceMissing(operation string) error {
	return storage.NewStorageError(operation, storage.ErrorKindNotFound, ports.ErrAgentGrantReferenceMissing, "agent grant references a missing permission set or service account")
}

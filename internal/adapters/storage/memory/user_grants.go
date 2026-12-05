package memory

import (
	"context"
	"slices"
	"sync"

	"github.com/agentic-identity-broker/agentic-identity-broker/internal/domain/capability"
	"github.com/agentic-identity-broker/agentic-identity-broker/internal/domain/id"
	"github.com/agentic-identity-broker/agentic-identity-broker/internal/domain/storage"
	"github.com/agentic-identity-broker/agentic-identity-broker/internal/ports"
)

// UserGrantRepository provides in-memory storage for UserGrant entities.
// Thread-safe implementation using sync.RWMutex.
// Implements upsert semantics: one grant per (principal, agent_id) pair.
type UserGrantRepository struct {
	mu                  sync.RWMutex
	grants              map[id.GrantID]*storage.UserGrant // ID -> Grant
	byPrincipalAndAgent map[string]id.GrantID             // "principal:agent_id" -> ID
	grantIDsByAgent     map[id.AgentID][]id.GrantID       // agent_id -> []grant_id (for cascade delete)
	capabilities        ports.CapabilityRepository        // derives granted services for service lookups
	agents              ports.AgentRepository             // resolves Full intent for service lookups
	permissionSets      ports.PermissionSetRepository     // resolves Full intent for service lookups
}

// NewUserGrantRepository creates a new in-memory user grant repository.
func NewUserGrantRepository() *UserGrantRepository {
	return &UserGrantRepository{
		grants:              make(map[id.GrantID]*storage.UserGrant),
		byPrincipalAndAgent: make(map[string]id.GrantID),
		grantIDsByAgent:     make(map[id.AgentID][]id.GrantID),
	}
}

// WithCapabilityRepository sets the capability repository for service-based lookups.
func (r *UserGrantRepository) WithCapabilityRepository(capabilities ports.CapabilityRepository) *UserGrantRepository {
	r.capabilities = capabilities
	return r
}

// WithAgentRepository sets the agent repository that Full intent resolution reads.
func (r *UserGrantRepository) WithAgentRepository(agents ports.AgentRepository) *UserGrantRepository {
	r.agents = agents
	return r
}

// WithPermissionSetRepository sets the permission-set repository that Full intent resolution reads.
func (r *UserGrantRepository) WithPermissionSetRepository(permissionSets ports.PermissionSetRepository) *UserGrantRepository {
	r.permissionSets = permissionSets
	return r
}

// Create creates a new user grant or updates existing grant for same principal+agent (upsert semantics).
// On success, copies persisted metadata back into grant without sharing its expiry pointer.
func (r *UserGrantRepository) Create(ctx context.Context, grant *storage.UserGrant) error {
	r.mu.Lock()
	defer r.mu.Unlock()

	stored := grant.Copy()
	if stored.ID.IsZero() {
		stored.ID = id.NewGrantID()
	}

	key := principalAgentKey(stored.Principal, stored.AgentID)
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
	if !exists {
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
	if !exists {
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
	if grant, exists := r.grants[grantID]; exists {
		// Remove from principal+agent index
		key := principalAgentKey(grant.Principal, grant.AgentID)
		delete(r.byPrincipalAndAgent, key)

		// Remove from agent index
		r.removeGrantFromAgentIndex(grant.AgentID, grantID)

		// Remove grant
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

	key := principalAgentKey(principal, agentID)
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

	key := principalAgentKey(principal, agentID)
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

// DeleteByAgent deletes all grants associated with an agent.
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
			// Remove from principal+agent index
			key := principalAgentKey(grant.Principal, grant.AgentID)
			delete(r.byPrincipalAndAgent, key)

			// Remove grant
			delete(r.grants, grantID)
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

	key := principalAgentKey(principal, agentID)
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

// principalAgentKey creates a composite key for indexing by principal and agent.
func principalAgentKey(principal id.Principal, agentID id.AgentID) string {
	return principal.String() + ":" + agentID.String()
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
		if grant.Principal == principal && grant.IsActive() {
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
		if grant.Principal == principal && r.grantReferencesService(ctx, grant, serviceID) {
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
		if grant.Principal == principal && r.grantReferencesService(ctx, grant, serviceID) {
			agentSet[grant.AgentID] = true
		}
	}

	result := make([]id.AgentID, 0, len(agentSet))
	for agentID := range agentSet {
		result = append(result, agentID)
	}

	return result, nil
}

// CountGrantsReferencingPermissionSet counts active user grants that contain the given permission set ID.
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
	if r.capabilities == nil {
		return false
	}
	entries, ok := r.resolveEntries(ctx, grant)
	if !ok {
		return false
	}
	for _, entry := range entries {
		capabilities, err := r.capabilities.GetByIDs(ctx, entry.GrantedCapabilityIDs)
		if err != nil {
			return false
		}
		if slices.Contains(capability.IncludedServices(entry.GrantedCapabilityIDs, capability.NewDefinitions(capabilities)), serviceID) {
			return true
		}
	}

	return false
}

// resolveEntries returns the grant's entries with Full intent resolved by the same rule as the
// PostgreSQL view. It reports false when a lookup the resolution needs fails.
func (r *UserGrantRepository) resolveEntries(ctx context.Context, grant *storage.UserGrant) ([]storage.GrantedPermissionSetEntry, bool) {
	if !slices.ContainsFunc(grant.GrantedPermissionSets, func(entry storage.GrantedPermissionSetEntry) bool { return entry.Full }) {
		return grant.GrantedPermissionSets, true
	}
	if r.agents == nil || r.permissionSets == nil {
		return nil, false
	}
	agent, err := r.agents.Get(ctx, grant.AgentID)
	if err != nil {
		return nil, false
	}
	setIDs := make([]id.PermissionSetID, 0, len(grant.GrantedPermissionSets))
	for _, entry := range grant.GrantedPermissionSets {
		setIDs = append(setIDs, entry.PermissionSetID)
	}
	resolvedSets, err := r.permissionSets.GetByIDs(ctx, setIDs)
	if err != nil {
		return nil, false
	}
	sets := make(map[id.PermissionSetID]*storage.PermissionSet, len(resolvedSets))
	for _, set := range resolvedSets {
		sets[set.ID] = set
	}
	definitions, err := r.capabilities.GetByIDs(ctx, capability.ReferencedIDs(resolvedSets, grant.GrantedPermissionSets))
	if err != nil {
		return nil, false
	}
	return capability.ResolveGrantEntries(agent, grant.GrantedPermissionSets, sets, capability.NewDefinitions(definitions)), true
}

// CountActiveGrantsReferencingCapability counts active grants that hold capabilityID.
func (r *UserGrantRepository) CountActiveGrantsReferencingCapability(_ context.Context, capabilityID id.CapabilityID) (int, error) {
	r.mu.RLock()
	defer r.mu.RUnlock()

	count := 0
	for _, grant := range r.grants {
		if !grant.IsActive() {
			continue
		}
		if slices.ContainsFunc(grant.GrantedPermissionSets, func(entry storage.GrantedPermissionSetEntry) bool {
			return slices.Contains(entry.GrantedCapabilityIDs, capabilityID)
		}) {
			count++
		}
	}
	return count, nil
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

	// Generate ID if not provided
	if grant.ID.IsZero() {
		grant.ID = id.NewGrantID()
	}

	// Check if grant already exists for this principal+agent pair (upsert semantics)
	key := principalAgentKey(grant.Principal, grant.AgentID)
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

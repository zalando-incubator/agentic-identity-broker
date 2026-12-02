package memory

import (
	"context"
	"sync"

	"github.com/agentic-identity-broker/agentic-identity-broker/internal/domain/id"
	"github.com/agentic-identity-broker/agentic-identity-broker/internal/domain/storage"
	"github.com/agentic-identity-broker/agentic-identity-broker/internal/ports"
)

// PermissionSetRepository provides in-memory storage for PermissionSet entities.
// Thread-safe implementation using sync.RWMutex.
type PermissionSetRepository struct {
	mu             sync.RWMutex
	permissionSets map[id.PermissionSetID]*storage.PermissionSet
	canonicalIndex map[string]id.PermissionSetID
	nameIndex      map[string]id.PermissionSetID // Name -> ID for uniqueness check
	agentRepo      ports.AgentRepository         // used for CountAgentsReferencingPermissionSet
	capabilities   ports.CapabilityRepository    // resolves capability services for service queries
}

// NewPermissionSetRepository creates a new in-memory permission set repository.
func NewPermissionSetRepository() *PermissionSetRepository {
	return &PermissionSetRepository{
		permissionSets: make(map[id.PermissionSetID]*storage.PermissionSet),
		canonicalIndex: make(map[string]id.PermissionSetID),
		nameIndex:      make(map[string]id.PermissionSetID),
	}
}

// WithAgentRepository sets the agent repository for deletion protection checks.
func (r *PermissionSetRepository) WithAgentRepository(agentRepo ports.AgentRepository) *PermissionSetRepository {
	r.mu.Lock()
	r.agentRepo = agentRepo
	r.mu.Unlock()
	return r
}

// WithCapabilityRepository sets the capability repository used to derive set services.
func (r *PermissionSetRepository) WithCapabilityRepository(capabilities ports.CapabilityRepository) *PermissionSetRepository {
	r.mu.Lock()
	r.capabilities = capabilities
	r.mu.Unlock()
	return r
}

// Create stores a new permission set.
func (r *PermissionSetRepository) Create(ctx context.Context, ps *storage.PermissionSet) error {
	r.mu.Lock()
	defer r.mu.Unlock()

	// Generate ID if not provided
	if ps.ID.IsZero() {
		ps.ID = id.NewPermissionSetID()
	}

	// Check for duplicate ID
	if _, exists := r.permissionSets[ps.ID]; exists {
		return storage.NewStorageError(
			"CreatePermissionSet",
			storage.ErrorKindConflict,
			nil,
			"permission set with this ID already exists",
		)
	}

	// Check for duplicate name
	if _, exists := r.nameIndex[ps.Name]; exists {
		return storage.NewStorageError(
			"CreatePermissionSet",
			storage.ErrorKindConflict,
			nil,
			"permission set with this name already exists",
		)
	}

	if ps.CanonicalID != nil {
		if _, exists := r.canonicalIndex[*ps.CanonicalID]; exists {
			return storage.NewStorageError("CreatePermissionSet", storage.ErrorKindConflict, nil, "permission set canonical_id already exists")
		}
	}

	// Store the permission set
	r.permissionSets[ps.ID] = ps.Copy()
	r.nameIndex[ps.Name] = ps.ID
	if ps.CanonicalID != nil {
		r.canonicalIndex[*ps.CanonicalID] = ps.ID
	}

	return nil
}

// Get retrieves a permission set by ID.
func (r *PermissionSetRepository) Get(ctx context.Context, id id.PermissionSetID) (*storage.PermissionSet, error) {
	r.mu.RLock()
	defer r.mu.RUnlock()

	ps, exists := r.permissionSets[id]
	if !exists {
		return nil, storage.NewStorageError(
			"GetPermissionSet",
			storage.ErrorKindNotFound,
			nil,
			"permission set not found",
		)
	}

	return ps.Copy(), nil
}

func (r *PermissionSetRepository) GetByCanonicalID(_ context.Context, canonicalID string) (*storage.PermissionSet, error) {
	r.mu.RLock()
	defer r.mu.RUnlock()
	psID, exists := r.canonicalIndex[canonicalID]
	if !exists {
		return nil, storage.NewStorageError("GetPermissionSetByCanonicalID", storage.ErrorKindNotFound, ports.ErrNotFound, "permission set not found")
	}
	return r.permissionSets[psID].Copy(), nil
}

func (r *PermissionSetRepository) GetCanonicalIDs(_ context.Context, ids []id.PermissionSetID) (map[id.PermissionSetID]string, error) {
	r.mu.RLock()
	defer r.mu.RUnlock()

	canonicalIDs := make(map[id.PermissionSetID]string, len(ids))
	for _, permissionSetID := range ids {
		if permissionSet, exists := r.permissionSets[permissionSetID]; exists && permissionSet.CanonicalID != nil {
			canonicalIDs[permissionSetID] = *permissionSet.CanonicalID
		}
	}
	return canonicalIDs, nil
}

// GetByIDs retrieves multiple permission sets by IDs.
func (r *PermissionSetRepository) GetByIDs(ctx context.Context, ids []id.PermissionSetID) ([]*storage.PermissionSet, error) {
	r.mu.RLock()
	defer r.mu.RUnlock()

	result := make([]*storage.PermissionSet, 0, len(ids))
	for _, id := range ids {
		if ps, exists := r.permissionSets[id]; exists {
			result = append(result, ps.Copy())
		}
	}

	return result, nil
}

// Update replaces a permission set's fields when the agents that declare it still match expected.
func (r *PermissionSetRepository) Update(ctx context.Context, ps *storage.PermissionSet, expected []storage.AgentReference) error {
	r.mu.Lock()
	defer r.mu.Unlock()

	if err := r.checkAgentReferences(ctx, ps.ID, expected); err != nil {
		return err
	}

	existing, exists := r.permissionSets[ps.ID]
	if !exists {
		return storage.NewStorageError(
			"UpdatePermissionSet",
			storage.ErrorKindNotFound,
			nil,
			"permission set not found",
		)
	}

	if ps.CanonicalID != nil {
		if existingID, exists := r.canonicalIndex[*ps.CanonicalID]; exists && existingID != ps.ID {
			return storage.NewStorageError("UpdatePermissionSet", storage.ErrorKindConflict, nil, "permission set canonical_id already exists")
		}
	}

	// Check for duplicate name (if name changed)
	if ps.Name != existing.Name {
		if _, exists := r.nameIndex[ps.Name]; exists {
			return storage.NewStorageError(
				"UpdatePermissionSet",
				storage.ErrorKindConflict,
				nil,
				"permission set with this name already exists",
			)
		}
		// Update name index
		delete(r.nameIndex, existing.Name)
		r.nameIndex[ps.Name] = ps.ID
	}
	if existing.CanonicalID != nil {
		delete(r.canonicalIndex, *existing.CanonicalID)
	}
	if ps.CanonicalID != nil {
		r.canonicalIndex[*ps.CanonicalID] = ps.ID
	}

	// Store the updated permission set
	r.permissionSets[ps.ID] = ps.Copy()

	return nil
}

// Delete removes a permission set by ID.
func (r *PermissionSetRepository) Delete(ctx context.Context, id id.PermissionSetID) (bool, error) {
	r.mu.Lock()
	defer r.mu.Unlock()

	ps, exists := r.permissionSets[id]
	if !exists {
		// Idempotent: safe to delete non-existent
		return false, nil
	}

	delete(r.permissionSets, id)
	delete(r.nameIndex, ps.Name)
	if ps.CanonicalID != nil {
		delete(r.canonicalIndex, *ps.CanonicalID)
	}

	return true, nil
}

// List returns all permission sets, optionally filtered by service ID.
func (r *PermissionSetRepository) List(ctx context.Context, serviceID id.ServiceID) ([]*storage.PermissionSet, error) {
	r.mu.RLock()
	defer r.mu.RUnlock()

	result := make([]*storage.PermissionSet, 0)

	for _, ps := range r.permissionSets {
		if !serviceID.IsZero() {
			includes, err := r.includesService(ctx, ps, serviceID)
			if err != nil {
				return nil, err
			}
			if !includes {
				continue
			}
		}
		result = append(result, ps.Copy())
	}

	return result, nil
}

// CountAgentsReferencingPermissionSet counts agents whose permission_sets list contains the given ID.
func (r *PermissionSetRepository) CountAgentsReferencingPermissionSet(ctx context.Context, psID id.PermissionSetID) (int, error) {
	r.mu.RLock()
	agentRepo := r.agentRepo
	r.mu.RUnlock()

	if agentRepo == nil {
		return 0, nil
	}
	agents, err := agentRepo.List(ctx)
	if err != nil {
		return 0, err
	}
	count := 0
	for _, agent := range agents {
		for _, entry := range agent.PermissionSets {
			if entry.PermissionSetID == psID {
				count++
				break
			}
		}
	}
	return count, nil
}

// CountPermissionSetsForService counts permission sets containing a scope for the given service.
func (r *PermissionSetRepository) CountPermissionSetsForService(ctx context.Context, serviceID id.ServiceID) (int, error) {
	r.mu.RLock()
	defer r.mu.RUnlock()

	count := 0
	for _, ps := range r.permissionSets {
		includes, err := r.includesService(ctx, ps, serviceID)
		if err != nil {
			return 0, err
		}
		if includes {
			count++
		}
	}

	return count, nil
}

// includesService reports whether a capability of ps needs serviceID. Callers hold r.mu.
func (r *PermissionSetRepository) includesService(ctx context.Context, ps *storage.PermissionSet, serviceID id.ServiceID) (bool, error) {
	if r.capabilities == nil {
		return false, nil
	}
	ids := make([]id.CapabilityID, len(ps.Capabilities))
	for i, entry := range ps.Capabilities {
		ids[i] = entry.CapabilityID
	}
	capabilities, err := r.capabilities.GetByIDs(ctx, ids)
	if err != nil {
		return false, err
	}
	for _, capability := range capabilities {
		if _, ok := capability.ScopesFor(serviceID); ok {
			return true, nil
		}
	}
	return false, nil
}

// checkAgentReferences compares the agents that declare psID with expected. Callers hold r.mu.
func (r *PermissionSetRepository) checkAgentReferences(ctx context.Context, psID id.PermissionSetID, expected []storage.AgentReference) error {
	var current []*storage.Agent
	if references, ok := r.agentRepo.(ports.AgentPermissionSetReferenceRepository); ok {
		agents, err := references.ListByPermissionSet(ctx, psID)
		if err != nil {
			return err
		}
		current = agents
	}
	if len(current) != len(expected) {
		return agentReferencesChanged()
	}
	want := make(map[id.AgentID]storage.AgentReference, len(expected))
	for _, reference := range expected {
		want[reference.AgentID] = reference
	}
	for _, agent := range current {
		reference, ok := want[agent.ID]
		if !ok || !reference.UpdatedAt.Equal(agent.UpdatedAt) {
			return agentReferencesChanged()
		}
	}
	return nil
}

func agentReferencesChanged() error {
	return storage.NewStorageError("UpdatePermissionSet", storage.ErrorKindConflict, nil, "agents referencing the permission set changed during the update")
}

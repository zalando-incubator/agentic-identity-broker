package memory

import (
	"context"
	"sync"
	"time"

	"github.com/agentic-identity-broker/agentic-identity-broker/internal/domain/id"
	"github.com/agentic-identity-broker/agentic-identity-broker/internal/domain/storage"
	"github.com/agentic-identity-broker/agentic-identity-broker/internal/ports"
)

var (
	_ ports.CapabilityGroupRepository       = (*CapabilityRepository)(nil)
	_ ports.CapabilityRepository            = (*CapabilityRepository)(nil)
	_ ports.CapabilityCanonicalIDRepository = (*CapabilityRepository)(nil)
)

// CapabilityRepository stores capability groups in memory. It emulates the PostgreSQL
// RESTRICT from permission-set entries and the active-grant reference check.
type CapabilityRepository struct {
	// writeMu serializes writers. Reference checks call other repositories, which may call back
	// into GetByIDs, so they run under writeMu but never under mu.
	writeMu        sync.Mutex
	mu             sync.RWMutex
	groups         map[id.CapabilityGroupID]*storage.CapabilityGroup
	order          []id.CapabilityGroupID
	permissionSets ports.PermissionSetRepository
	grants         ports.UserGrantRepository
}

// NewCapabilityRepository creates an empty in-memory capability repository.
func NewCapabilityRepository() *CapabilityRepository {
	return &CapabilityRepository{groups: map[id.CapabilityGroupID]*storage.CapabilityGroup{}}
}

// WithReferences sets the repositories used for deletion protection.
func (r *CapabilityRepository) WithReferences(permissionSets ports.PermissionSetRepository, grants ports.UserGrantRepository) *CapabilityRepository {
	r.writeMu.Lock()
	r.permissionSets = permissionSets
	r.grants = grants
	r.writeMu.Unlock()
	return r
}

// Create stores a new group, generating missing IDs.
func (r *CapabilityRepository) Create(_ context.Context, group *storage.CapabilityGroup) error {
	r.writeMu.Lock()
	defer r.writeMu.Unlock()
	r.mu.Lock()
	defer r.mu.Unlock()
	if group.ID.IsZero() {
		group.ID = id.NewCapabilityGroupID()
	}
	if _, exists := r.groups[group.ID]; exists {
		return storage.NewStorageError("CreateCapabilityGroup", storage.ErrorKindConflict, nil, "capability group with this ID already exists")
	}
	assignCapabilityIDs(group)
	if err := r.checkUnique(group, "CreateCapabilityGroup"); err != nil {
		return err
	}
	now := time.Now().UTC()
	group.CreatedAt, group.UpdatedAt = now, now
	r.groups[group.ID] = group.Copy()
	r.order = append(r.order, group.ID)
	return nil
}

// Get returns a copy of the group.
func (r *CapabilityRepository) Get(_ context.Context, groupID id.CapabilityGroupID) (*storage.CapabilityGroup, error) {
	r.mu.RLock()
	defer r.mu.RUnlock()
	group, exists := r.groups[groupID]
	if !exists {
		return nil, storage.NewStorageError("GetCapabilityGroup", storage.ErrorKindNotFound, ports.ErrNotFound, "capability group not found")
	}
	return group.Copy(), nil
}

// Update replaces the group. Capabilities omitted from group are deleted when unreferenced.
func (r *CapabilityRepository) Update(ctx context.Context, group *storage.CapabilityGroup) error {
	r.writeMu.Lock()
	defer r.writeMu.Unlock()

	r.mu.RLock()
	existing, exists := r.groups[group.ID]
	if !exists {
		r.mu.RUnlock()
		return storage.NewStorageError("UpdateCapabilityGroup", storage.ErrorKindNotFound, ports.ErrNotFound, "capability group not found")
	}
	for _, capability := range group.Capabilities {
		if capability.ID.IsZero() {
			continue
		}
		if owner, found := r.ownerOf(capability.ID); found && owner != group.ID {
			r.mu.RUnlock()
			return storage.NewStorageError("UpdateCapabilityGroup", storage.ErrorKindValidation, nil, "capability belongs to another capability group")
		}
	}
	assignCapabilityIDs(group)
	if err := r.checkUnique(group, "UpdateCapabilityGroup"); err != nil {
		r.mu.RUnlock()
		return err
	}
	existing = existing.Copy()
	r.mu.RUnlock()

	kept := map[id.CapabilityID]bool{}
	for _, capability := range group.Capabilities {
		kept[capability.ID] = true
	}
	for _, capability := range existing.Capabilities {
		if kept[capability.ID] {
			continue
		}
		if err := r.checkUnreferenced(ctx, capability.ID, "UpdateCapabilityGroup"); err != nil {
			return err
		}
	}

	r.mu.Lock()
	defer r.mu.Unlock()
	group.CreatedAt = existing.CreatedAt
	group.UpdatedAt = time.Now().UTC()
	r.groups[group.ID] = group.Copy()
	return nil
}

// Delete removes the group when none of its capabilities is referenced.
func (r *CapabilityRepository) Delete(ctx context.Context, groupID id.CapabilityGroupID) (bool, error) {
	r.writeMu.Lock()
	defer r.writeMu.Unlock()

	r.mu.RLock()
	group, exists := r.groups[groupID]
	if exists {
		group = group.Copy()
	}
	r.mu.RUnlock()
	if !exists {
		return false, nil
	}
	for _, capability := range group.Capabilities {
		if err := r.checkUnreferenced(ctx, capability.ID, "DeleteCapabilityGroup"); err != nil {
			return false, err
		}
	}

	r.mu.Lock()
	defer r.mu.Unlock()
	delete(r.groups, groupID)
	for i, stored := range r.order {
		if stored == groupID {
			r.order = append(r.order[:i], r.order[i+1:]...)
			break
		}
	}
	return true, nil
}

// List returns every group in creation order.
func (r *CapabilityRepository) List(_ context.Context) ([]*storage.CapabilityGroup, error) {
	r.mu.RLock()
	defer r.mu.RUnlock()
	result := make([]*storage.CapabilityGroup, 0, len(r.order))
	for _, groupID := range r.order {
		result = append(result, r.groups[groupID].Copy())
	}
	return result, nil
}

// GetByIDs returns the existing capabilities in requested order, once per ID.
func (r *CapabilityRepository) GetByIDs(_ context.Context, ids []id.CapabilityID) ([]storage.Capability, error) {
	r.mu.RLock()
	defer r.mu.RUnlock()
	index := r.capabilityIndex()
	result := make([]storage.Capability, 0, len(ids))
	seen := map[id.CapabilityID]bool{}
	for _, capabilityID := range ids {
		if seen[capabilityID] {
			continue
		}
		seen[capabilityID] = true
		if capability, ok := index[capabilityID]; ok {
			result = append(result, capability.Copy())
		}
	}
	return result, nil
}

// CountPermissionSetsReferencingCapability counts permission sets that include the capability.
func (r *CapabilityRepository) CountPermissionSetsReferencingCapability(ctx context.Context, capabilityID id.CapabilityID) (int, error) {
	r.writeMu.Lock()
	permissionSets := r.permissionSets
	r.writeMu.Unlock()
	return countSetsReferencing(ctx, permissionSets, capabilityID)
}

// ResolveGroupCanonicalID returns the ID of the group with canonicalID.
func (r *CapabilityRepository) ResolveGroupCanonicalID(_ context.Context, canonicalID string) (id.CapabilityGroupID, error) {
	r.mu.RLock()
	defer r.mu.RUnlock()
	for _, group := range r.groups {
		if group.CanonicalID != nil && *group.CanonicalID == canonicalID {
			return group.ID, nil
		}
	}
	return id.CapabilityGroupID{}, storage.NewStorageError("ResolveCapabilityGroupCanonicalID", storage.ErrorKindNotFound, ports.ErrNotFound, "capability group not found")
}

// ResolveCapabilityCanonicalID returns the ID of the capability with canonicalID.
func (r *CapabilityRepository) ResolveCapabilityCanonicalID(_ context.Context, canonicalID string) (id.CapabilityID, error) {
	r.mu.RLock()
	defer r.mu.RUnlock()
	for _, capability := range r.capabilityIndex() {
		if capability.CanonicalID == canonicalID {
			return capability.ID, nil
		}
	}
	return id.CapabilityID{}, storage.NewStorageError("ResolveCapabilityCanonicalID", storage.ErrorKindNotFound, ports.ErrNotFound, "capability not found")
}

// CanonicalIDs returns the canonical IDs of the existing capabilities among ids.
func (r *CapabilityRepository) CanonicalIDs(_ context.Context, ids []id.CapabilityID) (map[id.CapabilityID]string, error) {
	r.mu.RLock()
	defer r.mu.RUnlock()
	index := r.capabilityIndex()
	result := make(map[id.CapabilityID]string, len(ids))
	for _, capabilityID := range ids {
		if capability, ok := index[capabilityID]; ok {
			result[capabilityID] = capability.CanonicalID
		}
	}
	return result, nil
}

func (r *CapabilityRepository) capabilityIndex() map[id.CapabilityID]*storage.Capability {
	index := map[id.CapabilityID]*storage.Capability{}
	for _, group := range r.groups {
		for i := range group.Capabilities {
			index[group.Capabilities[i].ID] = &group.Capabilities[i]
		}
	}
	return index
}

func (r *CapabilityRepository) ownerOf(capabilityID id.CapabilityID) (id.CapabilityGroupID, bool) {
	for _, group := range r.groups {
		for _, capability := range group.Capabilities {
			if capability.ID == capabilityID {
				return group.ID, true
			}
		}
	}
	return id.CapabilityGroupID{}, false
}

func (r *CapabilityRepository) checkUnique(group *storage.CapabilityGroup, operation string) error {
	for _, other := range r.groups {
		if other.ID == group.ID {
			continue
		}
		if group.CanonicalID != nil && other.CanonicalID != nil && *group.CanonicalID == *other.CanonicalID {
			return storage.NewStorageError(operation, storage.ErrorKindValidation, nil, "capability group canonical_id already exists")
		}
		for _, capability := range other.Capabilities {
			for _, candidate := range group.Capabilities {
				if candidate.CanonicalID == capability.CanonicalID {
					return storage.NewStorageError(operation, storage.ErrorKindValidation, nil, "capability canonical_id already exists")
				}
				if candidate.ID == capability.ID {
					return storage.NewStorageError(operation, storage.ErrorKindConflict, nil, "capability with this ID already exists")
				}
			}
		}
	}
	return nil
}

func (r *CapabilityRepository) checkUnreferenced(ctx context.Context, capabilityID id.CapabilityID, operation string) error {
	sets, err := countSetsReferencing(ctx, r.permissionSets, capabilityID)
	if err != nil {
		return err
	}
	if sets > 0 {
		return storage.NewStorageError(operation, storage.ErrorKindConflict, nil, "capability is included by a permission set")
	}
	if r.grants == nil {
		return nil
	}
	grants, err := r.grants.CountActiveGrantsReferencingCapability(ctx, capabilityID)
	if err != nil {
		return err
	}
	if grants > 0 {
		return storage.NewStorageError(operation, storage.ErrorKindConflict, nil, "capability is held by an active grant")
	}
	return nil
}

func countSetsReferencing(ctx context.Context, permissionSets ports.PermissionSetRepository, capabilityID id.CapabilityID) (int, error) {
	if permissionSets == nil {
		return 0, nil
	}
	sets, err := permissionSets.List(ctx, id.ServiceID{})
	if err != nil {
		return 0, err
	}
	count := 0
	for _, set := range sets {
		for _, entry := range set.Capabilities {
			if entry.CapabilityID == capabilityID {
				count++
				break
			}
		}
	}
	return count, nil
}

func assignCapabilityIDs(group *storage.CapabilityGroup) {
	for i := range group.Capabilities {
		if group.Capabilities[i].ID.IsZero() {
			group.Capabilities[i].ID = id.NewCapabilityID()
		}
		group.Capabilities[i].GroupID = group.ID
	}
}

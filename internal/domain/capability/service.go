package capability

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"slices"
	"sync"
	"time"

	"github.com/agentic-identity-broker/agentic-identity-broker/internal/domain/id"
	"github.com/agentic-identity-broker/agentic-identity-broker/internal/domain/model"
	"github.com/agentic-identity-broker/agentic-identity-broker/internal/domain/principal"
	"github.com/agentic-identity-broker/agentic-identity-broker/internal/domain/security"
	"github.com/agentic-identity-broker/agentic-identity-broker/internal/domain/storage"
	"github.com/agentic-identity-broker/agentic-identity-broker/internal/ports"
)

// Resolver returns capability definitions; missing IDs are omitted.
type Resolver interface {
	GetByIDs(ctx context.Context, ids []id.CapabilityID) ([]storage.Capability, error)
}

// Resolve returns the definitions of ids in one lookup.
func Resolve(ctx context.Context, resolver Resolver, ids []id.CapabilityID) (Definitions, error) {
	if len(ids) == 0 {
		return Definitions{}, nil
	}
	if resolver == nil {
		return nil, errors.New("capability resolver is required")
	}
	capabilities, err := resolver.GetByIDs(ctx, ids)
	if err != nil {
		return nil, fmt.Errorf("resolve capabilities: %w", err)
	}
	return NewDefinitions(capabilities), nil
}

// ServiceLookup loads a service to check a capability's service scopes.
type ServiceLookup interface {
	Get(ctx context.Context, serviceID id.ServiceID) (*model.ThirdpartyOAuth2ProviderEntity, error)
}

type cacheEntry struct {
	capability storage.Capability
	// groupName is the name of the capability's group once GroupNames has loaded it.
	groupName string
	expiresAt time.Time
}

// GroupNames returns capability group names for the consent read models.
type GroupNames interface {
	GroupNames(ctx context.Context, groupIDs []id.CapabilityGroupID) (map[id.CapabilityGroupID]string, error)
}

const defaultCacheTTL = 60 * time.Second

// Service owns the Capability Group aggregate and implements Resolver with a TTL cache.
type Service struct {
	groups       ports.CapabilityGroupRepository
	capabilities ports.CapabilityRepository
	grants       ports.CapabilityGrantReferenceCounter
	services     ServiceLookup
	writeLock    ports.CapabilityModelWriteLock
	logger       *slog.Logger

	mu       sync.RWMutex
	cache    map[id.CapabilityID]cacheEntry
	cacheTTL time.Duration
	// generation counts invalidations, so that a load that raced one is not cached.
	generation uint64
}

// NewService creates a capability service.
func NewService(groups ports.CapabilityGroupRepository, capabilities ports.CapabilityRepository, grants ports.CapabilityGrantReferenceCounter, services ServiceLookup, logger *slog.Logger) *Service {
	if groups == nil || capabilities == nil || grants == nil || services == nil || logger == nil {
		panic("capability.NewService: dependencies must not be nil")
	}
	return &Service{
		groups:       groups,
		capabilities: capabilities,
		grants:       grants,
		services:     services,
		logger:       logger,
		cache:        map[id.CapabilityID]cacheEntry{},
		cacheTTL:     defaultCacheTTL,
	}
}

func validationError(operation, message string) error {
	return storage.NewStorageError(operation, storage.ErrorKindValidation, nil, message)
}

// WithWriteLock serializes capability removal with grant, agent and permission-set writes, so the
// reference check holds for the state the removal commits against.
func (s *Service) WithWriteLock(lock ports.CapabilityModelWriteLock) *Service {
	s.writeLock = lock
	return s
}

// ResolveGroupID accepts a UUID or a group canonical ID.
func (s *Service) ResolveGroupID(ctx context.Context, value string) (id.CapabilityGroupID, error) {
	if parsed, err := id.ParseCapabilityGroupID(value); err == nil {
		return parsed, nil
	}
	repo, ok := s.capabilities.(ports.CapabilityCanonicalIDRepository)
	if !ok {
		return id.CapabilityGroupID{}, storage.NewStorageError("ResolveCapabilityGroupID", storage.ErrorKindNotFound, ports.ErrNotFound, "capability group not found")
	}
	return repo.ResolveGroupCanonicalID(ctx, value)
}

// ResolveCapabilityID accepts a UUID or a capability canonical ID.
func (s *Service) ResolveCapabilityID(ctx context.Context, value string) (id.CapabilityID, error) {
	if parsed, err := id.ParseCapabilityID(value); err == nil {
		return parsed, nil
	}
	repo, ok := s.capabilities.(ports.CapabilityCanonicalIDRepository)
	if !ok {
		return id.CapabilityID{}, storage.NewStorageError("ResolveCapabilityID", storage.ErrorKindNotFound, ports.ErrNotFound, "capability not found")
	}
	return repo.ResolveCapabilityCanonicalID(ctx, value)
}

// CanonicalIDs returns the canonical IDs of the existing capabilities among ids.
func (s *Service) CanonicalIDs(ctx context.Context, ids []id.CapabilityID) (map[id.CapabilityID]string, error) {
	defs, err := s.Definitions(ctx, ids)
	if err != nil {
		return nil, err
	}
	result := make(map[id.CapabilityID]string, len(defs))
	for capabilityID, definition := range defs {
		result[capabilityID] = definition.CanonicalID
	}
	return result, nil
}

// Definitions resolves ids through the cache.
func (s *Service) Definitions(ctx context.Context, ids []id.CapabilityID) (Definitions, error) {
	return Resolve(ctx, s, ids)
}

// Create validates and stores a new group.
func (s *Service) Create(ctx context.Context, group *storage.CapabilityGroup) error {
	const operation = "CreateCapabilityGroup"
	for _, capability := range group.Capabilities {
		if !capability.ID.IsZero() {
			return validationError(operation, "capability id must not be set on create")
		}
	}
	if err := group.ValidateForCreate(); err != nil {
		return validationError(operation, err.Error())
	}
	if err := s.validateServices(ctx, operation, group); err != nil {
		return err
	}
	if err := s.groups.Create(ctx, group); err != nil {
		return err
	}
	s.invalidate()
	s.logger.InfoContext(ctx, "capability group created",
		append([]any{"event", "capability.capability_group.created", "operator_principal", operatorPrincipal(ctx)}, groupAuditFields(group)...)...)
	return nil
}

// Get returns a group.
func (s *Service) Get(ctx context.Context, groupID id.CapabilityGroupID) (*storage.CapabilityGroup, error) {
	return s.groups.Get(ctx, groupID)
}

// List returns every group.
func (s *Service) List(ctx context.Context) ([]*storage.CapabilityGroup, error) {
	return s.groups.List(ctx)
}

// Update replaces a group. A capability with an ID must belong to the group and keep its set
// of services (FR-022); omitted capabilities are deleted unless referenced (FR-008).
func (s *Service) Update(ctx context.Context, group *storage.CapabilityGroup) error {
	return ports.WithCapabilityModelWriteLock(ctx, s.writeLock, func(ctx context.Context) error {
		return s.update(ctx, group)
	})
}

func (s *Service) update(ctx context.Context, group *storage.CapabilityGroup) error {
	const operation = "UpdateCapabilityGroup"
	existing, err := s.groups.Get(ctx, group.ID)
	if err != nil {
		return err
	}
	if err := group.ValidateForCreate(); err != nil {
		return validationError(operation, err.Error())
	}
	stored := map[id.CapabilityID]storage.Capability{}
	for _, capability := range existing.Capabilities {
		stored[capability.ID] = capability
	}
	for i, capability := range group.Capabilities {
		if capability.ID.IsZero() {
			continue
		}
		previous, ok := stored[capability.ID]
		if !ok {
			return validationError(operation, fmt.Sprintf("capabilities[%d]: id does not belong to this capability group", i))
		}
		if !sameServices(previous, capability) {
			return validationError(operation, fmt.Sprintf("capabilities[%d]: service_scopes services of an existing capability cannot be changed", i))
		}
		if previous.CanonicalID != capability.CanonicalID {
			return validationError(operation, fmt.Sprintf("capabilities[%d]: canonical_id of an existing capability cannot be changed", i))
		}
	}
	if err := s.validateServices(ctx, operation, group); err != nil {
		return err
	}
	kept := map[id.CapabilityID]bool{}
	for _, capability := range group.Capabilities {
		kept[capability.ID] = true
	}
	for _, capability := range existing.Capabilities {
		if !kept[capability.ID] {
			if err := s.checkUnreferenced(ctx, operation, capability.ID); err != nil {
				return err
			}
		}
	}
	if err := s.groups.Update(ctx, group); err != nil {
		return err
	}
	s.invalidate()
	fields := append([]any{"event", "capability.capability_group.updated", "operator_principal", operatorPrincipal(ctx)}, groupAuditFields(group)...)
	fields = append(fields,
		"previous_observed_capabilities", capabilityAuditFields(existing.Capabilities),
		"previous_observed_updated_at", existing.UpdatedAt.UTC().Format(time.RFC3339Nano))
	s.logger.InfoContext(ctx, "capability group updated", fields...)
	return nil
}

// Delete removes a group unless a permission set includes or an active grant holds one of its
// capabilities.
func (s *Service) Delete(ctx context.Context, groupID id.CapabilityGroupID) error {
	return ports.WithCapabilityModelWriteLock(ctx, s.writeLock, func(ctx context.Context) error {
		return s.delete(ctx, groupID)
	})
}

func (s *Service) delete(ctx context.Context, groupID id.CapabilityGroupID) error {
	const operation = "DeleteCapabilityGroup"
	existing, err := s.groups.Get(ctx, groupID)
	if err != nil {
		return err
	}
	for _, capability := range existing.Capabilities {
		if err := s.checkUnreferenced(ctx, operation, capability.ID); err != nil {
			return err
		}
	}
	deleted, err := s.groups.Delete(ctx, groupID)
	if err != nil {
		return err
	}
	s.invalidate()
	if deleted {
		fields := []any{"event", "capability.capability_group.deleted", "operator_principal", operatorPrincipal(ctx), "capability_group_id", groupID}
		if existing.CanonicalID != nil {
			fields = append(fields, "canonical_id", *existing.CanonicalID)
		}
		s.logger.InfoContext(ctx, "capability group deleted", fields...)
	}
	return nil
}

// GetByIDs implements Resolver with a TTL cache. Missing IDs are omitted.
func (s *Service) GetByIDs(ctx context.Context, ids []id.CapabilityID) ([]storage.Capability, error) {
	now := time.Now()
	found := make(map[id.CapabilityID]storage.Capability, len(ids))
	var missing []id.CapabilityID
	s.mu.RLock()
	generation := s.generation
	for _, capabilityID := range ids {
		if entry, ok := s.cache[capabilityID]; ok && now.Before(entry.expiresAt) {
			found[capabilityID] = entry.capability.Copy()
		} else if !slices.Contains(missing, capabilityID) {
			missing = append(missing, capabilityID)
		}
	}
	s.mu.RUnlock()
	if len(missing) > 0 {
		loaded, err := s.capabilities.GetByIDs(ctx, missing)
		if err != nil {
			return nil, err
		}
		s.mu.Lock()
		for _, capability := range loaded {
			if s.generation == generation {
				s.cache[capability.ID] = cacheEntry{capability: capability.Copy(), expiresAt: time.Now().Add(s.cacheTTL)}
			}
			found[capability.ID] = capability
		}
		s.mu.Unlock()
	}
	result := make([]storage.Capability, 0, len(found))
	for _, capabilityID := range ids {
		if capability, ok := found[capabilityID]; ok {
			result = append(result, capability)
			delete(found, capabilityID)
		}
	}
	return result, nil
}

// GroupNames returns the names of groupIDs. A name is served from the cached capabilities of its
// group; on a miss the group is loaded and its name kept on those cache entries, which the
// group's update invalidates.
func (s *Service) GroupNames(ctx context.Context, groupIDs []id.CapabilityGroupID) (map[id.CapabilityGroupID]string, error) {
	names := make(map[id.CapabilityGroupID]string, len(groupIDs))
	now := time.Now()
	var missing []id.CapabilityGroupID
	s.mu.RLock()
	generation := s.generation
	for _, groupID := range groupIDs {
		if _, done := names[groupID]; done || slices.Contains(missing, groupID) {
			continue
		}
		found := false
		for _, entry := range s.cache {
			if entry.capability.GroupID == groupID && entry.groupName != "" && now.Before(entry.expiresAt) {
				names[groupID] = entry.groupName
				found = true
				break
			}
		}
		if !found {
			missing = append(missing, groupID)
		}
	}
	s.mu.RUnlock()
	for _, groupID := range missing {
		group, err := s.groups.Get(ctx, groupID)
		if err != nil {
			return nil, err
		}
		names[groupID] = group.Name
		s.mu.Lock()
		if s.generation == generation {
			for capabilityID, entry := range s.cache {
				if entry.capability.GroupID == groupID {
					entry.groupName = group.Name
					s.cache[capabilityID] = entry
				}
			}
		}
		s.mu.Unlock()
	}
	return names, nil
}

// invalidate drops every cached definition. A group mutation clears the whole cache because the
// group it read before writing may lack a capability that a concurrent update added since.
func (s *Service) invalidate() {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.generation++
	clear(s.cache)
}

func (s *Service) checkUnreferenced(ctx context.Context, operation string, capabilityID id.CapabilityID) error {
	sets, err := s.capabilities.CountPermissionSetsReferencingCapability(ctx, capabilityID)
	if err != nil {
		return fmt.Errorf("check permission set references: %w", err)
	}
	if sets > 0 {
		return storage.NewStorageError(operation, storage.ErrorKindConflict, nil, fmt.Sprintf("capability %s is included by %d permission set(s)", capabilityID, sets))
	}
	grants, err := s.grants.CountActiveGrantsReferencingCapability(ctx, capabilityID)
	if err != nil {
		return fmt.Errorf("check grant references: %w", err)
	}
	if grants > 0 {
		return storage.NewStorageError(operation, storage.ErrorKindConflict, nil, fmt.Sprintf("capability %s is held by %d active grant(s)", capabilityID, grants))
	}
	return nil
}

// validateServices checks that every service exists and that a scoped service gets scopes.
func (s *Service) validateServices(ctx context.Context, operation string, group *storage.CapabilityGroup) error {
	for i, capability := range group.Capabilities {
		for j, scope := range capability.ServiceScopes {
			service, err := s.services.Get(ctx, scope.ServiceID)
			if err != nil {
				var storageErr *storage.StorageError
				if errors.As(err, &storageErr) && storageErr.Kind == storage.ErrorKindNotFound {
					return validationError(operation, fmt.Sprintf("capabilities[%d].service_scopes[%d]: service does not exist", i, j))
				}
				return fmt.Errorf("load service: %w", err)
			}
			if len(scope.Scopes) == 0 && len(service.Scopes) > 0 {
				return validationError(operation, fmt.Sprintf("capabilities[%d].service_scopes[%d]: scopes are required for a scoped service", i, j))
			}
		}
	}
	return nil
}

func sameServices(a, b storage.Capability) bool {
	if len(a.ServiceScopes) != len(b.ServiceScopes) {
		return false
	}
	for _, scope := range a.ServiceScopes {
		if _, ok := b.ScopesFor(scope.ServiceID); !ok {
			return false
		}
	}
	return true
}

type capabilityAudit struct {
	ID            id.CapabilityID                  `json:"id"`
	CanonicalID   string                           `json:"canonical_id"`
	ReadOnly      bool                             `json:"read_only"`
	ServiceScopes []storage.CapabilityServiceScope `json:"service_scopes"`
}

func capabilityAuditFields(capabilities []storage.Capability) []capabilityAudit {
	result := make([]capabilityAudit, len(capabilities))
	for i := range capabilities {
		copied := capabilities[i].Copy()
		result[i] = capabilityAudit{ID: copied.ID, CanonicalID: copied.CanonicalID, ReadOnly: copied.ReadOnly, ServiceScopes: copied.ServiceScopes}
	}
	return result
}

func groupAuditFields(group *storage.CapabilityGroup) []any {
	fields := []any{"capability_group_id", group.ID}
	if group.CanonicalID != nil {
		fields = append(fields, "canonical_id", *group.CanonicalID)
	}
	return append(fields, "capabilities", capabilityAuditFields(group.Capabilities))
}

// operatorPrincipal returns the authenticated operator of the request, or the anonymous actor.
func operatorPrincipal(ctx context.Context) id.Principal {
	if operator, ok := principal.FromContext(ctx); ok && operator != "" {
		return operator
	}
	return id.NewPrincipal(security.AnonymousActor)
}

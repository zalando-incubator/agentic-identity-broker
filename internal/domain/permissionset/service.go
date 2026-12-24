package permissionset

import (
	"context"
	"fmt"
	"log/slog"
	"slices"
	"sync"
	"time"

	"github.com/agentic-identity-broker/agentic-identity-broker/internal/domain/capability"
	"github.com/agentic-identity-broker/agentic-identity-broker/internal/domain/id"
	"github.com/agentic-identity-broker/agentic-identity-broker/internal/domain/principal"
	"github.com/agentic-identity-broker/agentic-identity-broker/internal/domain/security"
	"github.com/agentic-identity-broker/agentic-identity-broker/internal/domain/storage"
	"github.com/agentic-identity-broker/agentic-identity-broker/internal/ports"
)

// psCacheEntry represents a cached permission set with expiration.
type psCacheEntry struct {
	ps        *storage.PermissionSet
	expiresAt time.Time
}

// Service provides business logic for permission set operations.
// Includes TTL caching, validation, and deletion protection.
type Service struct {
	repo         ports.PermissionSetRepository
	grantRepo    ports.PermissionSetGrantReferenceCounter
	capabilities capability.Resolver
	agents       ports.AgentPermissionSetReferenceRepository
	writeLock    ports.CapabilityModelWriteLock
	logger       *slog.Logger

	mu    sync.RWMutex
	cache map[id.PermissionSetID]psCacheEntry

	cacheTTL  time.Duration
	stopChan  chan struct{}
	closeOnce sync.Once
}

const defaultCacheTTL = 60 * time.Second

// NewPermissionSetService creates a new PermissionSetService with TTL caching.
// Background eviction goroutine is started automatically.
func NewPermissionSetService(repo ports.PermissionSetRepository, grantRepo ports.PermissionSetGrantReferenceCounter, logger *slog.Logger) *Service {
	s := &Service{
		repo:      repo,
		grantRepo: grantRepo,
		logger:    logger,
		cache:     make(map[id.PermissionSetID]psCacheEntry),
		cacheTTL:  defaultCacheTTL,
		stopChan:  make(chan struct{}),
	}

	// Start background eviction goroutine
	go s.evictionLoop()

	return s
}

// WithCapabilities sets the capability resolver that validates entries and the agent
// reference repository that the update check reads. Create and Update fail without them.
func (s *Service) WithCapabilities(capabilities capability.Resolver, agents ports.AgentPermissionSetReferenceRepository) *Service {
	s.capabilities = capabilities
	s.agents = agents
	return s
}

// WithWriteLock serializes permission-set updates with agent, capability and grant writes, so the
// declaring-agent check holds for the state the update commits against.
func (s *Service) WithWriteLock(lock ports.CapabilityModelWriteLock) *Service {
	s.writeLock = lock
	return s
}

// evictionLoop periodically evicts expired cache entries.
func (s *Service) evictionLoop() {
	ticker := time.NewTicker(10 * time.Second)
	defer ticker.Stop()

	for {
		select {
		case <-ticker.C:
			s.evictExpired()
		case <-s.stopChan:
			return
		}
	}
}

// evictExpired removes expired entries from the cache.
func (s *Service) evictExpired() {
	s.mu.Lock()
	defer s.mu.Unlock()

	now := time.Now()
	for id, entry := range s.cache {
		if now.After(entry.expiresAt) {
			delete(s.cache, id)
		}
	}
}

// Close stops the background eviction goroutine. Safe to call multiple times.
func (s *Service) Close() {
	s.closeOnce.Do(func() { close(s.stopChan) })
}

// ResolveID accepts a UUID or a type-scoped canonical ID.
func (s *Service) ResolveID(ctx context.Context, value string) (id.PermissionSetID, error) {
	if parsed, err := id.ParsePermissionSetID(value); err == nil {
		return parsed, nil
	}
	repo, ok := s.repo.(ports.PermissionSetCanonicalIDRepository)
	if !ok {
		return id.PermissionSetID{}, storage.NewStorageError("ResolvePermissionSetID", storage.ErrorKindNotFound, nil, "permission set not found")
	}
	permissionSet, err := repo.GetByCanonicalID(ctx, value)
	if err != nil {
		return id.PermissionSetID{}, err
	}
	return permissionSet.ID, nil
}

// CanonicalIDs returns canonical IDs for the requested permission sets.
func (s *Service) CanonicalIDs(ctx context.Context, ids []id.PermissionSetID) (map[id.PermissionSetID]string, error) {
	if repo, ok := s.repo.(ports.PermissionSetCanonicalIDRepository); ok {
		return repo.GetCanonicalIDs(ctx, ids)
	}
	return map[id.PermissionSetID]string{}, nil
}

// Create stores a new permission set.
// Emits a structured audit log entry on success.
func (s *Service) Create(ctx context.Context, ps *storage.PermissionSet) error {
	if err := ps.ValidateForCreate(); err != nil {
		return storage.NewStorageError("CreatePermissionSet", storage.ErrorKindValidation, err, err.Error())
	}
	if _, err := s.resolveEntries(ctx, "CreatePermissionSet", ps.Capabilities); err != nil {
		return err
	}

	// Generate ID if not provided
	if ps.ID.IsZero() {
		ps.ID = id.NewPermissionSetID()
	}

	if err := s.repo.Create(ctx, ps); err != nil {
		return err
	}

	s.logger.InfoContext(ctx, "permission set created",
		"event", "permissionset.permission_set.created",
		"operator_principal", operatorPrincipal(ctx),
		"permission_set_id", ps.ID,
		"capabilities", storage.CopyCapabilityEntries(ps.Capabilities))

	// Invalidate cache for this permission set
	s.mu.Lock()
	delete(s.cache, ps.ID)
	s.mu.Unlock()

	return nil
}

// Forget drops the cached definitions of ids, so the next read loads them from the repository.
// A reader that found a definition that may predate a recent write calls it before reading again.
func (s *Service) Forget(ids []id.PermissionSetID) {
	s.mu.Lock()
	defer s.mu.Unlock()
	for _, psID := range ids {
		delete(s.cache, psID)
	}
}

// Get retrieves a permission set by ID.
// Results are cached with TTL.
func (s *Service) Get(ctx context.Context, psID id.PermissionSetID) (*storage.PermissionSet, error) {
	// Check cache first
	s.mu.RLock()
	if entry, exists := s.cache[psID]; exists && time.Now().Before(entry.expiresAt) {
		defer s.mu.RUnlock()
		return entry.ps.Copy(), nil
	}
	s.mu.RUnlock()

	// Fetch from repo
	ps, err := s.repo.Get(ctx, psID)
	if err != nil {
		return nil, err
	}

	// Cache the result
	s.mu.Lock()
	s.cache[psID] = psCacheEntry{
		ps:        ps,
		expiresAt: time.Now().Add(s.cacheTTL),
	}
	s.mu.Unlock()

	return ps.Copy(), nil
}

// GetByIDs retrieves multiple permission sets by IDs.
// Results are cached with TTL. Missing IDs are silently absent (caller validates).
func (s *Service) GetByIDs(ctx context.Context, ids []id.PermissionSetID) ([]*storage.PermissionSet, error) {
	// Snapshot valid cache entries and collect IDs that need a repo fetch.
	s.mu.RLock()
	now := time.Now()
	cached := make(map[id.PermissionSetID]*storage.PermissionSet, len(ids))
	uncachedIDs := make([]id.PermissionSetID, 0)
	for _, psID := range ids {
		if entry, exists := s.cache[psID]; exists && now.Before(entry.expiresAt) {
			cached[psID] = entry.ps.Copy()
		} else {
			uncachedIDs = append(uncachedIDs, psID)
		}
	}
	s.mu.RUnlock()

	// Fetch uncached IDs from repo and update cache.
	if len(uncachedIDs) > 0 {
		repoResults, err := s.repo.GetByIDs(ctx, uncachedIDs)
		if err != nil {
			return nil, err
		}
		s.mu.Lock()
		for _, ps := range repoResults {
			s.cache[ps.ID] = psCacheEntry{ps: ps, expiresAt: time.Now().Add(s.cacheTTL)}
			cached[ps.ID] = ps.Copy()
		}
		s.mu.Unlock()
	}

	// Assemble result in original request order.
	result := make([]*storage.PermissionSet, 0, len(ids))
	for _, psID := range ids {
		if ps, ok := cached[psID]; ok {
			result = append(result, ps)
		}
	}
	return result, nil
}

// Update updates an existing permission set. It rejects with ErrorKindConflict an update that
// drops a capability an agent entry lists, makes mandatory a capability an agent entry marks
// optional, or newly leaves a declaring agent's service requirement uncovered or a mandatory
// set ungrantable (FR-021, FR-005). The repository re-checks that the declaring agents did not
// change meanwhile.
// Emits a structured audit log entry on success. Invalidates cache entry.
func (s *Service) Update(ctx context.Context, ps *storage.PermissionSet) error {
	return ports.WithCapabilityModelWriteLock(ctx, s.writeLock, func(ctx context.Context) error {
		return s.update(ctx, ps)
	})
}

func (s *Service) update(ctx context.Context, ps *storage.PermissionSet) error {
	const operation = "UpdatePermissionSet"
	if err := ps.Validate(); err != nil {
		return storage.NewStorageError(operation, storage.ErrorKindValidation, err, err.Error())
	}
	if _, err := s.resolveEntries(ctx, operation, ps.Capabilities); err != nil {
		return err
	}

	existing, err := s.repo.Get(ctx, ps.ID)
	if err != nil {
		return err
	}
	previousCapabilities := storage.CopyCapabilityEntries(existing.Capabilities)
	previousUpdatedAt := existing.UpdatedAt

	expected, err := s.checkDeclaringAgents(ctx, existing, ps)
	if err != nil {
		return err
	}

	if err := s.repo.Update(ctx, ps, expected); err != nil {
		return err
	}

	s.logger.InfoContext(ctx, "permission set updated",
		"event", "permissionset.permission_set.updated",
		"operator_principal", operatorPrincipal(ctx),
		"permission_set_id", ps.ID,
		"capabilities", storage.CopyCapabilityEntries(ps.Capabilities),
		"previous_observed_capabilities", previousCapabilities,
		"previous_observed_updated_at", previousUpdatedAt.UTC().Format(time.RFC3339Nano))

	// Invalidate cache for this permission set
	s.mu.Lock()
	delete(s.cache, ps.ID)
	s.mu.Unlock()

	return nil
}

// resolveEntries returns the definitions of the entries' capabilities and rejects unknown ones.
func (s *Service) resolveEntries(ctx context.Context, operation string, entries []storage.CapabilityEntry) (capability.Definitions, error) {
	if s.capabilities == nil {
		return nil, storage.NewStorageError(operation, storage.ErrorKindValidation, nil, "capability resolver is required")
	}
	ids := make([]id.CapabilityID, len(entries))
	for i, entry := range entries {
		ids[i] = entry.CapabilityID
	}
	defs, err := capability.Resolve(ctx, s.capabilities, ids)
	if err != nil {
		return nil, err
	}
	for i, entry := range entries {
		if _, ok := defs[entry.CapabilityID]; !ok {
			return nil, storage.NewStorageError(operation, storage.ErrorKindValidation, nil, fmt.Sprintf("capabilities[%d]: capability %s does not exist", i, entry.CapabilityID))
		}
	}
	return defs, nil
}

// checkDeclaringAgents applies FR-021 to every agent that declares ps and returns the
// references the repository re-checks. A requirement that stored already left uncovered, or a
// mandatory set that consent already could not grant, does not block the update; only what the
// update newly breaks does.
func (s *Service) checkDeclaringAgents(ctx context.Context, stored, ps *storage.PermissionSet) ([]storage.AgentReference, error) {
	const operation = "UpdatePermissionSet"
	if s.agents == nil {
		return nil, storage.NewStorageError(operation, storage.ErrorKindValidation, nil, "agent reference repository is required")
	}
	agents, err := s.agents.ListByPermissionSet(ctx, ps.ID)
	if err != nil {
		return nil, fmt.Errorf("list agents declaring the permission set: %w", err)
	}
	expected := make([]storage.AgentReference, 0, len(agents))
	for _, agent := range agents {
		expected = append(expected, storage.AgentReference{AgentID: agent.ID, UpdatedAt: agent.UpdatedAt})
		for _, entry := range agent.PermissionSets {
			if entry.PermissionSetID != ps.ID || entry.Capabilities == nil {
				continue
			}
			for _, listed := range entry.Capabilities {
				index := slices.IndexFunc(ps.Capabilities, func(setEntry storage.CapabilityEntry) bool {
					return setEntry.CapabilityID == listed.CapabilityID
				})
				if index < 0 {
					return nil, storage.NewStorageError(operation, storage.ErrorKindConflict, nil,
						fmt.Sprintf("agent %s lists capability %s, which the update removes", agent.ID, listed.CapabilityID))
				}
				if listed.RequirementType.IsOptional() && ps.Capabilities[index].RequirementType.IsMandatory() {
					return nil, storage.NewStorageError(operation, storage.ErrorKindConflict, nil,
						fmt.Sprintf("agent %s marks capability %s optional, which the update makes mandatory", agent.ID, listed.CapabilityID))
				}
			}
		}
		if len(agent.ServiceRequirements) == 0 {
			continue
		}
		uncovered, ungrantable, err := s.requirementsWith(ctx, agent, ps)
		if err != nil {
			return nil, err
		}
		if len(uncovered) > 0 || len(ungrantable) > 0 {
			uncoveredBefore, ungrantableBefore, err := s.requirementsWith(ctx, agent, stored)
			if err != nil {
				return nil, err
			}
			uncovered = slices.DeleteFunc(uncovered, func(serviceID id.ServiceID) bool { return slices.Contains(uncoveredBefore, serviceID) })
			ungrantable = slices.DeleteFunc(ungrantable, func(setID id.PermissionSetID) bool { return slices.Contains(ungrantableBefore, setID) })
		}
		if len(uncovered) > 0 {
			return nil, storage.NewStorageError(operation, storage.ErrorKindConflict, nil,
				fmt.Sprintf("agent %s would have service requirements no capability covers: %v", agent.ID, uncovered))
		}
		if len(ungrantable) > 0 {
			return nil, storage.NewStorageError(operation, storage.ErrorKindConflict, nil,
				fmt.Sprintf("agent %s would have mandatory permission set %s without a capability whose services are all among its service requirements", agent.ID, ungrantable[0]))
		}
	}
	return expected, nil
}

// requirementsWith returns, for agent with updated in place of the stored set, the service
// requirements no grantable capability covers and the mandatory sets consent could not grant.
func (s *Service) requirementsWith(ctx context.Context, agent *storage.Agent, updated *storage.PermissionSet) ([]id.ServiceID, []id.PermissionSetID, error) {
	ids := make([]id.PermissionSetID, 0, len(agent.PermissionSets))
	for _, entry := range agent.PermissionSets {
		if entry.PermissionSetID != updated.ID {
			ids = append(ids, entry.PermissionSetID)
		}
	}
	// The other sets are read from storage: a cached copy could miss an update another replica
	// committed under the write lock.
	others, err := s.repo.GetByIDs(ctx, ids)
	if err != nil {
		return nil, nil, err
	}
	sets := map[id.PermissionSetID]*storage.PermissionSet{updated.ID: updated}
	resolved := []*storage.PermissionSet{updated}
	for _, set := range others {
		sets[set.ID] = set
		resolved = append(resolved, set)
	}
	for _, setID := range ids {
		if _, ok := sets[setID]; !ok {
			return nil, nil, storage.NewStorageError("UpdatePermissionSet", storage.ErrorKindValidation, nil, fmt.Sprintf("permission set %s does not exist", setID))
		}
	}
	var entries []storage.CapabilityEntry
	for _, set := range resolved {
		entries = append(entries, set.Capabilities...)
	}
	defs, err := s.resolveEntries(ctx, "UpdatePermissionSet", entries)
	if err != nil {
		return nil, nil, err
	}
	return capability.UncoveredRequirements(agent, sets, defs), capability.UngrantableMandatorySets(agent, sets, defs), nil
}

// Delete removes a permission set by ID.
// Returns a conflict error if agents or user grants reference this permission set.
// Emits a structured audit log entry on success.
func (s *Service) Delete(ctx context.Context, psID id.PermissionSetID) error {
	// The agent and grant reference checks below are advisory: they surface a clear error
	// message before hitting the database. The true atomicity guarantee lives in the
	// repository's serializable transaction, which enforces the same constraints at the
	// database level and prevents a TOCTOU race between check and delete.
	// These counts use a regular (non-serializable) read, so a concurrent creation
	// between the advisory check and the repo-level check may cause the advisory count
	// to differ from what the serializable transaction sees. The advisory counts are
	// informational only; the caller should treat the repo-level conflict error as
	// authoritative if the advisory checks pass but Delete still fails.
	agentCount, err := s.repo.CountAgentsReferencingPermissionSet(ctx, psID)
	if err != nil {
		return fmt.Errorf("failed to check agent references: %w", err)
	}
	if agentCount > 0 {
		return storage.NewStorageError(
			"DeletePermissionSet",
			storage.ErrorKindConflict,
			nil,
			fmt.Sprintf("cannot delete permission set: %d agent(s) reference it", agentCount),
		)
	}

	grantCount, err := s.grantRepo.CountGrantsReferencingPermissionSet(ctx, psID)
	if err != nil {
		return fmt.Errorf("failed to check grant references: %w", err)
	}
	if grantCount > 0 {
		return storage.NewStorageError(
			"DeletePermissionSet",
			storage.ErrorKindConflict,
			nil,
			fmt.Sprintf("cannot delete permission set: %d user grant(s) reference it", grantCount),
		)
	}

	deleted, err := s.repo.Delete(ctx, psID)
	if err != nil {
		return err
	}

	if deleted {
		s.logger.InfoContext(ctx, "permission set deleted",
			"event", "permissionset.permission_set.deleted",
			"operator_principal", operatorPrincipal(ctx),
			"permission_set_id", psID)
	}

	// Invalidate cache for this permission set
	s.mu.Lock()
	delete(s.cache, psID)
	s.mu.Unlock()

	return nil
}

// List returns all permission sets, optionally filtered by service ID.
// Results are NOT cached.
func (s *Service) List(ctx context.Context, serviceID id.ServiceID) ([]*storage.PermissionSet, error) {
	return s.repo.List(ctx, serviceID)
}

// ValidateIDs checks that all permission set IDs exist.
// Returns an error listing missing IDs if any are not found.
func (s *Service) ValidateIDs(ctx context.Context, ids []id.PermissionSetID) error {
	if len(ids) == 0 {
		return nil
	}

	// Fetch all permission sets
	results, err := s.GetByIDs(ctx, ids)
	if err != nil {
		return err
	}

	// Find missing IDs
	found := make(map[id.PermissionSetID]bool)
	for _, ps := range results {
		found[ps.ID] = true
	}

	var missing []id.PermissionSetID
	for _, id := range ids {
		if !found[id] {
			missing = append(missing, id)
		}
	}

	if len(missing) > 0 {
		return fmt.Errorf("validation failed: missing permission set IDs: %v", missing)
	}

	return nil
}

// operatorPrincipal returns the authenticated operator of the request, or the anonymous actor.
func operatorPrincipal(ctx context.Context) id.Principal {
	if operator, ok := principal.FromContext(ctx); ok && operator != "" {
		return operator
	}
	return id.NewPrincipal(security.AnonymousActor)
}

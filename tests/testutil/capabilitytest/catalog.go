// Package capabilitytest builds capability-based permission-set fixtures for tests. It models
// the shape the upgrade migrations produce: one capability per (permission set, service) pair.
package capabilitytest

import (
	"context"
	"fmt"
	"slices"
	"sync"

	"github.com/agentic-identity-broker/agentic-identity-broker/internal/domain/capability"
	"github.com/agentic-identity-broker/agentic-identity-broker/internal/domain/id"
	"github.com/agentic-identity-broker/agentic-identity-broker/internal/domain/storage"
	"github.com/agentic-identity-broker/agentic-identity-broker/internal/ports"
)

// ServiceScope describes one service of a legacy-style permission set: the capability the
// catalog creates for it needs Scopes on ServiceID and carries RequirementType in the set.
type ServiceScope struct {
	ServiceID       id.ServiceID
	Scopes          []string
	RequirementType storage.RequirementType
}

type pair struct {
	set     id.PermissionSetID
	service id.ServiceID
}

// Catalog holds capability definitions and implements capability.Resolver.
type Catalog struct {
	mu     sync.Mutex
	defs   map[id.CapabilityID]storage.Capability
	ids    map[pair]id.CapabilityID
	sets   map[id.PermissionSetID][]id.CapabilityID
	kinds  map[id.CapabilityID]storage.RequirementType
	seeded map[id.PermissionSetID]bool
	order  []id.PermissionSetID
	err    error
}

// New returns an empty catalog.
func New() *Catalog {
	return &Catalog{
		defs:   map[id.CapabilityID]storage.Capability{},
		ids:    map[pair]id.CapabilityID{},
		sets:   map[id.PermissionSetID][]id.CapabilityID{},
		kinds:  map[id.CapabilityID]storage.RequirementType{},
		seeded: map[id.PermissionSetID]bool{},
	}
}

// ID returns the stable capability ID of setID's capability on serviceID, creating an ID
// without a definition when the pair is unknown.
func (c *Catalog) ID(setID id.PermissionSetID, serviceID id.ServiceID) id.CapabilityID {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.idLocked(setID, serviceID)
}

func (c *Catalog) idLocked(setID id.PermissionSetID, serviceID id.ServiceID) id.CapabilityID {
	key := pair{setID, serviceID}
	if existing, ok := c.ids[key]; ok {
		return existing
	}
	c.ids[key] = id.NewCapabilityID()
	return c.ids[key]
}

// Entries defines one capability per service scope for setID and returns the set's entries.
func (c *Catalog) Entries(setID id.PermissionSetID, scopes ...ServiceScope) []storage.CapabilityEntry {
	c.mu.Lock()
	defer c.mu.Unlock()
	entries := make([]storage.CapabilityEntry, len(scopes))
	for i, scope := range scopes {
		capabilityID := c.idLocked(setID, scope.ServiceID)
		values := slices.Clone(scope.Scopes)
		c.defs[capabilityID] = storage.Capability{
			ID:          capabilityID,
			CanonicalID: fmt.Sprintf("cap-%s-%s", setID, scope.ServiceID),
			Name:        "Capability " + scope.ServiceID.String(),
			Description: "Test capability",
			ServiceScopes: []storage.CapabilityServiceScope{
				{ServiceID: scope.ServiceID, Scopes: values},
			},
		}
		if !slices.Contains(c.sets[setID], capabilityID) {
			c.sets[setID] = append(c.sets[setID], capabilityID)
		}
		requirement := scope.RequirementType
		if requirement == "" {
			requirement = storage.RequirementTypeOptional
		}
		c.kinds[capabilityID] = requirement
		entries[i] = storage.CapabilityEntry{CapabilityID: capabilityID, RequirementType: requirement}
	}
	if !slices.Contains(c.order, setID) {
		c.order = append(c.order, setID)
	}
	return entries
}

// Set returns a permission set with entries for scopes.
func (c *Catalog) Set(setID id.PermissionSetID, name string, scopes ...ServiceScope) *storage.PermissionSet {
	return &storage.PermissionSet{ID: setID, Name: name, Description: name, Capabilities: c.Entries(setID, scopes...)}
}

// Grant returns a grant entry holding setID's capabilities on services.
func (c *Catalog) Grant(setID id.PermissionSetID, services ...id.ServiceID) storage.GrantedPermissionSetEntry {
	granted := make([]id.CapabilityID, len(services))
	for i, serviceID := range services {
		granted[i] = c.ID(setID, serviceID)
	}
	return storage.GrantedPermissionSetEntry{PermissionSetID: setID, GrantedCapabilityIDs: granted}
}

// Definitions returns a copy of every definition.
func (c *Catalog) Definitions() capability.Definitions {
	c.mu.Lock()
	defer c.mu.Unlock()
	defs := make(capability.Definitions, len(c.defs))
	for capabilityID, definition := range c.defs {
		defs[capabilityID] = definition.Copy()
	}
	return defs
}

// PermissionSets returns a lookup serving each set the catalog defined, with its capability
// entries and their requirement types.
func (c *Catalog) PermissionSets() PermissionSetLookup { return PermissionSetLookup{catalog: c} }

// PermissionSetLookup serves a catalog's permission sets.
type PermissionSetLookup struct{ catalog *Catalog }

// GetByIDs returns the catalog's sets among ids; unknown IDs are absent.
func (l PermissionSetLookup) GetByIDs(_ context.Context, ids []id.PermissionSetID) ([]*storage.PermissionSet, error) {
	l.catalog.mu.Lock()
	defer l.catalog.mu.Unlock()
	if l.catalog.err != nil {
		return nil, l.catalog.err
	}
	sets := make([]*storage.PermissionSet, 0, len(ids))
	for _, setID := range ids {
		capabilities, ok := l.catalog.sets[setID]
		if !ok {
			continue
		}
		entries := make([]storage.CapabilityEntry, len(capabilities))
		for i, capabilityID := range capabilities {
			entries[i] = storage.CapabilityEntry{CapabilityID: capabilityID, RequirementType: l.catalog.kinds[capabilityID]}
		}
		sets = append(sets, &storage.PermissionSet{ID: setID, Capabilities: entries})
	}
	return sets, nil
}

// FailWith makes GetByIDs return err.
func (c *Catalog) FailWith(err error) {
	c.mu.Lock()
	c.err = err
	c.mu.Unlock()
}

// GetByIDs implements capability.Resolver.
func (c *Catalog) GetByIDs(_ context.Context, ids []id.CapabilityID) ([]storage.Capability, error) {
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.err != nil {
		return nil, c.err
	}
	result := make([]storage.Capability, 0, len(ids))
	for _, capabilityID := range ids {
		if definition, ok := c.defs[capabilityID]; ok {
			result = append(result, definition.Copy())
		}
	}
	return result, nil
}

// CountPermissionSetsReferencingCapability counts the catalog's sets that include capabilityID,
// so the catalog also serves as a ports.CapabilityRepository.
func (c *Catalog) CountPermissionSetsReferencingCapability(_ context.Context, capabilityID id.CapabilityID) (int, error) {
	c.mu.Lock()
	defer c.mu.Unlock()
	count := 0
	for _, capabilityIDs := range c.sets {
		if slices.Contains(capabilityIDs, capabilityID) {
			count++
		}
	}
	return count, nil
}

// Seed writes one capability group per set not yet seeded, keeping the catalog's IDs. A set
// whose group was not created stays pending, so a later Seed retries it.
func (c *Catalog) Seed(ctx context.Context, groups ports.CapabilityGroupRepository) error {
	c.mu.Lock()
	var pendingSets []id.PermissionSetID
	var pending []*storage.CapabilityGroup
	for _, setID := range c.order {
		if c.seeded[setID] {
			continue
		}
		group := &storage.CapabilityGroup{ID: id.NewCapabilityGroupID(), Name: "Group " + setID.String(), Description: "Test capability group"}
		for _, capabilityID := range c.sets[setID] {
			group.Capabilities = append(group.Capabilities, c.defs[capabilityID].Copy())
		}
		c.seeded[setID] = true
		pendingSets = append(pendingSets, setID)
		pending = append(pending, group)
	}
	c.mu.Unlock()
	for i, group := range pending {
		if err := groups.Create(ctx, group); err != nil {
			c.mu.Lock()
			for _, setID := range pendingSets[i:] {
				delete(c.seeded, setID)
			}
			c.mu.Unlock()
			return err
		}
	}
	return nil
}

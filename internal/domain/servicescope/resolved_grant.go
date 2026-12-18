package servicescope

import (
	"context"
	"fmt"
	"slices"

	"github.com/agentic-identity-broker/agentic-identity-broker/internal/domain/capability"
	"github.com/agentic-identity-broker/agentic-identity-broker/internal/domain/id"
	"github.com/agentic-identity-broker/agentic-identity-broker/internal/domain/storage"
)

// ResolvedGrantEntries is a grant selection read for authorization: its entries with every intent
// resolved (FR-011), and the permission sets and capability definitions they were resolved
// with. Coverage and evaluation accept only a ResolvedGrantEntries, so no reader applies them to
// stored entries whose intent is unresolved. A ResolvedGrantEntries is never written back.
type ResolvedGrantEntries struct {
	entries []storage.GrantedPermissionSetEntry
	sets    map[id.PermissionSetID]*storage.PermissionSet
	defs    capability.Definitions
}

// ResolveGrant is the read path for stored grant entries. It loads the permission sets the
// entries name and the capability definitions those sets and entries reference, then resolves
// the entries' intents for agent.
func ResolveGrant(ctx context.Context, permissionSets PermissionSetLookup, capabilities capability.Resolver, agent *storage.Agent, entries []storage.GrantedPermissionSetEntry) (ResolvedGrantEntries, error) {
	setIDs := make([]id.PermissionSetID, 0, len(entries))
	for _, entry := range entries {
		if !slices.Contains(setIDs, entry.PermissionSetID) {
			setIDs = append(setIDs, entry.PermissionSetID)
		}
	}
	var loaded []*storage.PermissionSet
	sets := make(map[id.PermissionSetID]*storage.PermissionSet, len(setIDs))
	if len(setIDs) > 0 {
		var err error
		loaded, err = permissionSets.GetByIDs(ctx, setIDs)
		if err != nil {
			return ResolvedGrantEntries{}, fmt.Errorf("resolve grant permission sets: %w", err)
		}
		for _, set := range loaded {
			sets[set.ID] = set
		}
	}
	defs, err := capability.Resolve(ctx, capabilities, capability.ReferencedIDs(loaded, entries))
	if err != nil {
		return ResolvedGrantEntries{}, fmt.Errorf("resolve grant capabilities: %w", err)
	}
	return NewResolvedGrantEntries(agent, entries, sets, defs), nil
}

// NewResolvedGrantEntries resolves entries with permission sets and definitions the caller already
// loaded. sets must hold every set the entries name that exists, and defs every capability
// those sets and entries reference.
func NewResolvedGrantEntries(agent *storage.Agent, entries []storage.GrantedPermissionSetEntry, sets map[id.PermissionSetID]*storage.PermissionSet, defs capability.Definitions) ResolvedGrantEntries {
	return ResolvedGrantEntries{entries: capability.ResolveIntents(agent, entries, sets, defs), sets: sets, defs: defs}
}

// Entries returns a copy of the resolved entries.
func (g ResolvedGrantEntries) Entries() []storage.GrantedPermissionSetEntry {
	entries := make([]storage.GrantedPermissionSetEntry, len(g.entries))
	for i, entry := range g.entries {
		entries[i] = storage.GrantedPermissionSetEntry{
			PermissionSetID:      entry.PermissionSetID,
			GrantedCapabilityIDs: slices.Clone(entry.GrantedCapabilityIDs),
			Intent:               entry.Intent,
		}
	}
	return entries
}

// Sets returns the permission sets the grant was resolved with.
func (g ResolvedGrantEntries) Sets() map[id.PermissionSetID]*storage.PermissionSet {
	return g.sets
}

// Definitions returns the capability definitions the grant was resolved with.
func (g ResolvedGrantEntries) Definitions() capability.Definitions {
	return g.defs
}

// IncludedServices returns the services the resolved capabilities need, in grant order.
func (g ResolvedGrantEntries) IncludedServices() []id.ServiceID {
	var services []id.ServiceID
	for _, entry := range g.entries {
		for _, serviceID := range capability.IncludedServices(entry.GrantedCapabilityIDs, g.defs) {
			if !slices.Contains(services, serviceID) {
				services = append(services, serviceID)
			}
		}
	}
	return services
}

// GrantFailure names why a resolved grant no longer authorizes anything.
type GrantFailure string

const (
	GrantValid                      GrantFailure = ""
	GrantPermissionSetUndeclared    GrantFailure = "permission_set_undeclared"
	GrantCapabilityUndeclared       GrantFailure = "capability_undeclared"
	GrantCapabilityStale            GrantFailure = "capability_stale"
	GrantMandatoryCapabilityMissing GrantFailure = "mandatory_capability_missing"
)

// Validity applies the grant-validity rules in the one order every reader uses: a permission
// set the agent no longer declares, a granted capability the agent no longer declares, a
// granted capability its set no longer includes or that has no definition (a missing set
// reports a zero ID), and an entry lacking a capability now mandatory for the agent (FR-012).
// Any failure invalidates the whole grant until the user approves again. It returns the first
// failure and the capability it concerns. An intent entry that resolves to no capability is
// valid and grants nothing: capabilities removed later drop out without failing closed (FR-011).
func (g ResolvedGrantEntries) Validity(agent *storage.Agent) (GrantFailure, id.CapabilityID) {
	if capabilityID, undeclared := firstUndeclaredCapability(agent, g.entries, g.sets); undeclared {
		if capabilityID.IsZero() {
			return GrantPermissionSetUndeclared, capabilityID
		}
		return GrantCapabilityUndeclared, capabilityID
	}
	if capabilityID, stale := firstStaleCapability(g.entries, g.sets, g.defs); stale {
		return GrantCapabilityStale, capabilityID
	}
	if capabilityID, missing := firstMissingMandatoryCapability(agent, g.entries, g.sets, g.defs); missing {
		return GrantMandatoryCapabilityMissing, capabilityID
	}
	return GrantValid, id.CapabilityID{}
}

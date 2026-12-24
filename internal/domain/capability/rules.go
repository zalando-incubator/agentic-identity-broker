package capability

import (
	"errors"
	"fmt"
	"slices"

	"github.com/agentic-identity-broker/agentic-identity-broker/internal/domain/id"
	"github.com/agentic-identity-broker/agentic-identity-broker/internal/domain/storage"
)

var (
	// ErrMandatoryCapabilityExcluded means a capability mandatory for the agent needs a service
	// the request excluded.
	ErrMandatoryCapabilityExcluded = errors.New("a mandatory capability needs an excluded service")
	// ErrIncludedServiceWithoutCapability means an included service would contribute no
	// granted capability.
	ErrIncludedServiceWithoutCapability = errors.New("an included service yields no capability")
	// ErrDefinitionMissing means a referenced capability has no definition.
	ErrDefinitionMissing = errors.New("capability definition missing")
)

// UndeclaredSets returns selected IDs absent from declared, in selection order.
func UndeclaredSets(declared []storage.AgentPermissionSetEntry, selected []id.PermissionSetID) []id.PermissionSetID {
	declaredIDs := make(map[id.PermissionSetID]bool, len(declared))
	for _, entry := range declared {
		declaredIDs[entry.PermissionSetID] = true
	}
	var undeclared []id.PermissionSetID
	for _, setID := range selected {
		if !declaredIDs[setID] {
			undeclared = append(undeclared, setID)
		}
	}
	return undeclared
}

// MissingMandatorySets returns absent mandatory IDs in declaration order, without filling them.
func MissingMandatorySets(declared []storage.AgentPermissionSetEntry, selected []id.PermissionSetID) []id.PermissionSetID {
	selectedIDs := make(map[id.PermissionSetID]bool, len(selected))
	for _, setID := range selected {
		selectedIDs[setID] = true
	}
	var missing []id.PermissionSetID
	for _, entry := range declared {
		if entry.RequirementType == storage.RequirementTypeMandatory && !selectedIDs[entry.PermissionSetID] {
			missing = append(missing, entry.PermissionSetID)
		}
	}
	return missing
}

// AgentGrantStale reports whether a saved agent grant no longer matches the agent's current
// declaration and definitions. It replays the write-time rule AgentGrantSelection on the saved
// entries: a grant is stale when the rule refuses them (an undeclared set, a capability outside
// the agent entry's effective capabilities, a missing set or capability definition, a duplicate)
// or would change them (a declared mandatory set or a mandatory effective capability is missing).
// Order is ignored. It never trims or fills a grant.
//
// The missing-mandatory part has no human counterpart (servicescope.FirstStaleCapability): a
// person completes a newly mandatory set through the consent flow, while nobody consents for an
// agent, so the broker refuses an agent grant that no longer satisfies the declaration instead.
func AgentGrantStale(agent *storage.Agent, sets map[id.PermissionSetID]*storage.PermissionSet, defs Definitions, entries []storage.GrantedPermissionSetEntry) bool {
	replayed, err := AgentGrantSelection(agent, sets, defs, entries)
	return err != nil || !sameGrantEntries(replayed, entries)
}

// sameGrantEntries compares two grants as sets of permission sets, each with its set of capabilities.
func sameGrantEntries(a, b []storage.GrantedPermissionSetEntry) bool {
	if len(a) != len(b) {
		return false
	}
	capabilities := make(map[id.PermissionSetID][]id.CapabilityID, len(a))
	for _, entry := range a {
		capabilities[entry.PermissionSetID] = entry.GrantedCapabilityIDs
	}
	for _, entry := range b {
		other, ok := capabilities[entry.PermissionSetID]
		if !ok || len(other) != len(entry.GrantedCapabilityIDs) {
			return false
		}
		for _, capabilityID := range entry.GrantedCapabilityIDs {
			if !slices.Contains(other, capabilityID) {
				return false
			}
		}
	}
	return true
}

// SelectionError identifies an invalid permission-set or capability selection.
type SelectionError struct {
	PermissionSetID id.PermissionSetID
	CapabilityID    id.CapabilityID
}

func (e *SelectionError) Error() string {
	if e.CapabilityID != (id.CapabilityID{}) {
		return fmt.Sprintf("invalid agent grant selection for permission set %s: capability %s", e.PermissionSetID, e.CapabilityID)
	}
	return fmt.Sprintf("invalid agent grant selection for permission set %s", e.PermissionSetID)
}

// AgentGrantSelection resolves explicit selections, filling only mandatory sets and
// effective mandatory capabilities. Results follow declaration and set capability order.
func AgentGrantSelection(agent *storage.Agent, sets map[id.PermissionSetID]*storage.PermissionSet, defs Definitions, requested []storage.GrantedPermissionSetEntry) ([]storage.GrantedPermissionSetEntry, error) {
	selected := make(map[id.PermissionSetID][]id.CapabilityID, len(requested))
	var selectedIDs []id.PermissionSetID
	for _, entry := range requested {
		if _, duplicate := selected[entry.PermissionSetID]; duplicate {
			return nil, &SelectionError{PermissionSetID: entry.PermissionSetID}
		}
		selected[entry.PermissionSetID] = entry.GrantedCapabilityIDs
		selectedIDs = append(selectedIDs, entry.PermissionSetID)
	}
	for _, entry := range agent.PermissionSets {
		if _, present := selected[entry.PermissionSetID]; !present && entry.RequirementType.IsMandatory() {
			selected[entry.PermissionSetID] = nil
			selectedIDs = append(selectedIDs, entry.PermissionSetID)
		}
	}
	if undeclared := UndeclaredSets(agent.PermissionSets, selectedIDs); len(undeclared) > 0 {
		return nil, &SelectionError{PermissionSetID: undeclared[0]}
	}
	if missing := MissingMandatorySets(agent.PermissionSets, selectedIDs); len(missing) > 0 {
		return nil, &SelectionError{PermissionSetID: missing[0]}
	}
	var granted []storage.GrantedPermissionSetEntry
	for _, entry := range agent.PermissionSets {
		capabilityIDs, present := selected[entry.PermissionSetID]
		if !present {
			continue
		}
		set := sets[entry.PermissionSetID]
		if set == nil {
			return nil, &SelectionError{PermissionSetID: entry.PermissionSetID}
		}
		effective := EffectiveForAgent(agent, set, entry, defs)
		resolved, err := agentGrantCapabilities(entry.PermissionSetID, effective, defs, capabilityIDs)
		if err != nil {
			return nil, err
		}
		granted = append(granted, storage.GrantedPermissionSetEntry{PermissionSetID: entry.PermissionSetID, GrantedCapabilityIDs: resolved})
	}
	return granted, nil
}

func agentGrantCapabilities(setID id.PermissionSetID, effective []EffectiveCapability, defs Definitions, requested []id.CapabilityID) ([]id.CapabilityID, error) {
	selected := make(map[id.CapabilityID]bool, len(requested))
	for _, capabilityID := range requested {
		if selected[capabilityID] || !Contains(effective, capabilityID) {
			return nil, &SelectionError{PermissionSetID: setID, CapabilityID: capabilityID}
		}
		selected[capabilityID] = true
	}
	var granted []id.CapabilityID
	for _, candidate := range effective {
		if !selected[candidate.CapabilityID] && !candidate.RequirementType.IsMandatory() {
			continue
		}
		if _, exists := defs[candidate.CapabilityID]; !exists {
			return nil, &SelectionError{PermissionSetID: setID, CapabilityID: candidate.CapabilityID}
		}
		granted = append(granted, candidate.CapabilityID)
	}
	if len(granted) == 0 {
		return nil, &SelectionError{PermissionSetID: setID}
	}
	return granted, nil
}

// Definitions indexes capability definitions by ID.
type Definitions map[id.CapabilityID]storage.Capability

// NewDefinitions indexes capabilities by ID.
func NewDefinitions(capabilities []storage.Capability) Definitions {
	defs := make(Definitions, len(capabilities))
	for _, capability := range capabilities {
		defs[capability.ID] = capability
	}
	return defs
}

// EffectiveCapability is one capability an agent uses from a permission set, with its
// requirement type for that agent.
type EffectiveCapability struct {
	CapabilityID    id.CapabilityID
	RequirementType storage.RequirementType
}

// EffectiveForAgent returns the agent's effective capabilities of set that consent can grant. An
// agent with service requirements can only be granted services among them, so capabilities that
// need any other service are left out, as consent ignored set services outside the requirements
// before capabilities existed.
func EffectiveForAgent(agent *storage.Agent, set *storage.PermissionSet, entry storage.AgentPermissionSetEntry, defs Definitions) []EffectiveCapability {
	effective := Effective(set, entry)
	if len(agent.ServiceRequirements) == 0 {
		return effective
	}
	required := make(map[id.ServiceID]bool, len(agent.ServiceRequirements))
	for _, requirement := range agent.ServiceRequirements {
		required[requirement.ServiceID] = true
	}
	within := make([]EffectiveCapability, 0, len(effective))
	for _, candidate := range effective {
		if !slices.ContainsFunc(defs[candidate.CapabilityID].ServiceIDs(), func(serviceID id.ServiceID) bool { return !required[serviceID] }) {
			within = append(within, candidate)
		}
	}
	return within
}

// Effective returns the agent's effective capabilities for a set (FR-005–FR-007): the agent
// entry's list, or every set entry when the entry lists none. A capability is mandatory when
// the set entry or the agent entry says so. Order follows the set. Agent-listed capabilities
// the set no longer includes are dropped.
func Effective(set *storage.PermissionSet, entry storage.AgentPermissionSetEntry) []EffectiveCapability {
	effective := make([]EffectiveCapability, 0, len(set.Capabilities))
	for _, setEntry := range set.Capabilities {
		requirement := setEntry.RequirementType
		if entry.Capabilities != nil {
			index := slices.IndexFunc(entry.Capabilities, func(agentEntry storage.CapabilityEntry) bool {
				return agentEntry.CapabilityID == setEntry.CapabilityID
			})
			if index < 0 {
				continue
			}
			if entry.Capabilities[index].RequirementType.IsMandatory() {
				requirement = storage.RequirementTypeMandatory
			}
		}
		effective = append(effective, EffectiveCapability{CapabilityID: setEntry.CapabilityID, RequirementType: requirement})
	}
	return effective
}

// Contains reports whether capabilityID is among the effective capabilities.
func Contains(effective []EffectiveCapability, capabilityID id.CapabilityID) bool {
	return slices.ContainsFunc(effective, func(e EffectiveCapability) bool { return e.CapabilityID == capabilityID })
}

// ForIncludedServices returns the effective capabilities that an included-service consent
// request grants: those whose services are all included (FR-010). It rejects a request in
// which a mandatory capability needs an excluded service, or an included service contributes
// no granted capability. A missing definition fails closed.
func ForIncludedServices(effective []EffectiveCapability, defs Definitions, included []id.ServiceID) ([]id.CapabilityID, error) {
	granted := []id.CapabilityID{}
	carried := map[id.ServiceID]bool{}
	for _, candidate := range effective {
		definition, ok := defs[candidate.CapabilityID]
		if !ok {
			return nil, ErrDefinitionMissing
		}
		allIncluded := true
		for _, serviceID := range definition.ServiceIDs() {
			if !slices.Contains(included, serviceID) {
				allIncluded = false
				break
			}
		}
		if !allIncluded {
			if candidate.RequirementType.IsMandatory() {
				return nil, ErrMandatoryCapabilityExcluded
			}
			continue
		}
		granted = append(granted, candidate.CapabilityID)
		for _, serviceID := range definition.ServiceIDs() {
			carried[serviceID] = true
		}
	}
	for _, serviceID := range included {
		if !carried[serviceID] {
			return nil, ErrIncludedServiceWithoutCapability
		}
	}
	return granted, nil
}

// ServiceRequirement is one service of the derived end-user view of a set for an agent.
type ServiceRequirement struct {
	ServiceID       id.ServiceID
	Scopes          []string
	RequirementType storage.RequirementType
}

// ServiceView derives the services an agent's effective capabilities need. A service is
// mandatory when a capability mandatory for the agent needs it. Scopes are the union over the
// effective capabilities for the service, in first-seen order. Services appear in first-seen
// order. Capabilities without a definition are skipped; callers fail closed elsewhere.
func ServiceView(effective []EffectiveCapability, defs Definitions) []ServiceRequirement {
	var view []ServiceRequirement
	index := map[id.ServiceID]int{}
	for _, candidate := range effective {
		definition, ok := defs[candidate.CapabilityID]
		if !ok {
			continue
		}
		for _, scope := range definition.ServiceScopes {
			position, seen := index[scope.ServiceID]
			if !seen {
				position = len(view)
				index[scope.ServiceID] = position
				view = append(view, ServiceRequirement{ServiceID: scope.ServiceID, Scopes: []string{}, RequirementType: storage.RequirementTypeOptional})
			}
			if candidate.RequirementType.IsMandatory() {
				view[position].RequirementType = storage.RequirementTypeMandatory
			}
			for _, value := range scope.Scopes {
				if !slices.Contains(view[position].Scopes, value) {
					view[position].Scopes = append(view[position].Scopes, value)
				}
			}
		}
	}
	return view
}

// SetServiceView derives the services a permission set's capabilities need, as ServiceView does
// for every set entry with the set's requirement types. The Admin API renders it as the
// deprecated permission-set service_scopes.
func SetServiceView(set *storage.PermissionSet, defs Definitions) []ServiceRequirement {
	return ServiceView(Effective(set, storage.AgentPermissionSetEntry{}), defs)
}

// IncludedServices returns the union of the services of the granted capabilities, in
// first-seen order (FR-015). Capabilities without a definition contribute nothing.
func IncludedServices(grantedIDs []id.CapabilityID, defs Definitions) []id.ServiceID {
	services := []id.ServiceID{}
	for _, capabilityID := range grantedIDs {
		definition, ok := defs[capabilityID]
		if !ok {
			continue
		}
		for _, serviceID := range definition.ServiceIDs() {
			if !slices.Contains(services, serviceID) {
				services = append(services, serviceID)
			}
		}
	}
	return services
}

// UncoveredRequirements returns the agent's required services that no capability consent can
// grant (EffectiveForAgent) of any declared set needs. sets must hold every declared set the
// caller resolved.
func UncoveredRequirements(agent *storage.Agent, sets map[id.PermissionSetID]*storage.PermissionSet, defs Definitions) []id.ServiceID {
	if len(agent.ServiceRequirements) == 0 {
		return nil
	}
	covered := map[id.ServiceID]bool{}
	for _, entry := range agent.PermissionSets {
		set, ok := sets[entry.PermissionSetID]
		if !ok {
			continue
		}
		for _, candidate := range EffectiveForAgent(agent, set, entry, defs) {
			if definition, ok := defs[candidate.CapabilityID]; ok {
				for _, serviceID := range definition.ServiceIDs() {
					covered[serviceID] = true
				}
			}
		}
	}
	var uncovered []id.ServiceID
	for _, requirement := range agent.ServiceRequirements {
		if !covered[requirement.ServiceID] {
			uncovered = append(uncovered, requirement.ServiceID)
		}
	}
	return uncovered
}

// UngrantableMandatorySets returns the sets the agent declares as mandatory that have no
// capability consent can grant (EffectiveForAgent). Consent requires at least one included
// service for a mandatory set, so such an agent could never be granted. Sets missing from sets
// are left to the caller's existence check.
func UngrantableMandatorySets(agent *storage.Agent, sets map[id.PermissionSetID]*storage.PermissionSet, defs Definitions) []id.PermissionSetID {
	var ungrantable []id.PermissionSetID
	for _, entry := range agent.PermissionSets {
		set, ok := sets[entry.PermissionSetID]
		if !ok || !entry.RequirementType.IsMandatory() {
			continue
		}
		if len(EffectiveForAgent(agent, set, entry, defs)) == 0 {
			ungrantable = append(ungrantable, set.ID)
		}
	}
	return ungrantable
}

// ReferencedIDs returns the distinct capability IDs that sets include and entries grant, in
// first-seen order, for one definition lookup.
func ReferencedIDs(sets []*storage.PermissionSet, entries []storage.GrantedPermissionSetEntry) []id.CapabilityID {
	var ids []id.CapabilityID
	seen := map[id.CapabilityID]bool{}
	add := func(capabilityID id.CapabilityID) {
		if !seen[capabilityID] {
			seen[capabilityID] = true
			ids = append(ids, capabilityID)
		}
	}
	for _, set := range sets {
		if set == nil {
			continue
		}
		for _, entry := range set.Capabilities {
			add(entry.CapabilityID)
		}
	}
	for _, entry := range entries {
		for _, capabilityID := range entry.GrantedCapabilityIDs {
			add(capabilityID)
		}
	}
	return ids
}

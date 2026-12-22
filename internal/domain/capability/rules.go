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

// AgentGrantSelectionError identifies an invalid permission-set or capability selection of an
// agent self-grant.
type AgentGrantSelectionError struct {
	PermissionSetID id.PermissionSetID
	CapabilityID    id.CapabilityID
}

func (e *AgentGrantSelectionError) Error() string {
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
			return nil, &AgentGrantSelectionError{PermissionSetID: entry.PermissionSetID}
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
		return nil, &AgentGrantSelectionError{PermissionSetID: undeclared[0]}
	}
	if missing := MissingMandatorySets(agent.PermissionSets, selectedIDs); len(missing) > 0 {
		return nil, &AgentGrantSelectionError{PermissionSetID: missing[0]}
	}
	var granted []storage.GrantedPermissionSetEntry
	for _, entry := range agent.PermissionSets {
		capabilityIDs, present := selected[entry.PermissionSetID]
		if !present {
			continue
		}
		set := sets[entry.PermissionSetID]
		if set == nil {
			return nil, &AgentGrantSelectionError{PermissionSetID: entry.PermissionSetID}
		}
		effective := Offered(agent, set, entry, defs)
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
			return nil, &AgentGrantSelectionError{PermissionSetID: setID, CapabilityID: capabilityID}
		}
		selected[capabilityID] = true
	}
	var granted []id.CapabilityID
	for _, candidate := range effective {
		if !selected[candidate.CapabilityID] && !candidate.RequirementType.IsMandatory() {
			continue
		}
		if _, exists := defs[candidate.CapabilityID]; !exists {
			return nil, &AgentGrantSelectionError{PermissionSetID: setID, CapabilityID: candidate.CapabilityID}
		}
		granted = append(granted, candidate.CapabilityID)
	}
	if len(granted) == 0 {
		return nil, &AgentGrantSelectionError{PermissionSetID: setID}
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
// grant (Offered) of any declared set needs. A mandatory requirement counts as covered only by
// a mandatory set: consent lets the user switch an optional set off, yet authorization still
// requires a session for every mandatory requirement, so a service reached only through
// optional sets could be left without a login. sets must hold every declared set the caller
// resolved.
func UncoveredRequirements(agent *storage.Agent, sets map[id.PermissionSetID]*storage.PermissionSet, defs Definitions) []id.ServiceID {
	if len(agent.ServiceRequirements) == 0 {
		return nil
	}
	covered := map[id.ServiceID]bool{}
	coveredByMandatory := map[id.ServiceID]bool{}
	for _, entry := range agent.PermissionSets {
		set, ok := sets[entry.PermissionSetID]
		if !ok {
			continue
		}
		for _, candidate := range Offered(agent, set, entry, defs) {
			if definition, ok := defs[candidate.CapabilityID]; ok {
				for _, serviceID := range definition.ServiceIDs() {
					covered[serviceID] = true
					coveredByMandatory[serviceID] = coveredByMandatory[serviceID] || entry.RequirementType.IsMandatory()
				}
			}
		}
	}
	var uncovered []id.ServiceID
	for _, requirement := range agent.ServiceRequirements {
		if !covered[requirement.ServiceID] || (requirement.IsMandatory() && !coveredByMandatory[requirement.ServiceID]) {
			uncovered = append(uncovered, requirement.ServiceID)
		}
	}
	return uncovered
}

// UngrantableMandatorySets returns the sets the agent declares as mandatory that have no
// capability consent can grant (Offered). Consent requires at least one included
// service for a mandatory set, so such an agent could never be granted. Sets missing from sets
// are left to the caller's existence check.
func UngrantableMandatorySets(agent *storage.Agent, sets map[id.PermissionSetID]*storage.PermissionSet, defs Definitions) []id.PermissionSetID {
	var ungrantable []id.PermissionSetID
	for _, entry := range agent.PermissionSets {
		set, ok := sets[entry.PermissionSetID]
		if !ok || !entry.RequirementType.IsMandatory() {
			continue
		}
		if len(Offered(agent, set, entry, defs)) == 0 {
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

// Offered returns the agent's Offered Capabilities of set: its effective capabilities, less
// those needing a service outside the agent's service requirements. A capability without a
// definition is kept, so grant validity fails closed on it; consent refuses to offer one
// (RequireDefinitions). An agent with service
// requirements can only be granted services among them, as consent ignored set services
// outside the requirements before capabilities existed.
func Offered(agent *storage.Agent, set *storage.PermissionSet, entry storage.AgentPermissionSetEntry, defs Definitions) []EffectiveCapability {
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

var (
	// ErrEmptySelection means a capability selection lists no capability.
	ErrEmptySelection = errors.New("no capability is selected")
	// ErrDuplicateCapability means a capability selection lists a capability twice.
	ErrDuplicateCapability = errors.New("capability is selected more than once")
	// ErrCapabilityNotOffered means a capability selection lists a capability the agent may
	// not request in the set.
	ErrCapabilityNotOffered = errors.New("capability is not offered")
	// ErrMandatoryCapabilityNotSelected means a capability selection leaves out a capability
	// mandatory for the agent.
	ErrMandatoryCapabilityNotSelected = errors.New("mandatory capability is not selected")
	// ErrMandatoryServiceNotSelected means a capability selection leaves out every offered
	// capability that needs a service the agent requires.
	ErrMandatoryServiceNotSelected = errors.New("no selected capability needs a mandatory service")
)

// SelectionError names the capability, or the mandatory service, that makes a selection invalid.
type SelectionError struct {
	CapabilityID id.CapabilityID
	ServiceID    id.ServiceID
	Err          error
}

func (e *SelectionError) Error() string {
	switch {
	case errors.Is(e.Err, ErrDuplicateCapability):
		return "capability " + e.CapabilityID.String() + " is selected more than once"
	case errors.Is(e.Err, ErrCapabilityNotOffered):
		return "capability " + e.CapabilityID.String() + " is not offered"
	case errors.Is(e.Err, ErrMandatoryCapabilityNotSelected):
		return "mandatory capability " + e.CapabilityID.String() + " is not selected"
	case errors.Is(e.Err, ErrMandatoryServiceNotSelected):
		return "no selected capability needs mandatory service " + e.ServiceID.String()
	default:
		return e.Err.Error()
	}
}

func (e *SelectionError) Unwrap() error { return e.Err }

// ValidateSelection checks an explicit capability selection against the capabilities offered
// for a set (FR-008): non-empty, no duplicates, only offered capabilities, and every mandatory
// one. It reports the first offending capability.
func ValidateSelection(offered []EffectiveCapability, ids []id.CapabilityID) error {
	if len(ids) == 0 {
		return &SelectionError{Err: ErrEmptySelection}
	}
	seen := make(map[id.CapabilityID]bool, len(ids))
	for _, capabilityID := range ids {
		if seen[capabilityID] {
			return &SelectionError{CapabilityID: capabilityID, Err: ErrDuplicateCapability}
		}
		seen[capabilityID] = true
		if !Contains(offered, capabilityID) {
			return &SelectionError{CapabilityID: capabilityID, Err: ErrCapabilityNotOffered}
		}
	}
	if missing, ok := MissingMandatory(offered, ids); ok {
		return &SelectionError{CapabilityID: missing, Err: ErrMandatoryCapabilityNotSelected}
	}
	return nil
}

// EqualsOffered reports whether ids equals the offered capabilities as a set (FR-004).
func EqualsOffered(offered []EffectiveCapability, ids []id.CapabilityID) bool {
	if len(offered) == 0 || len(ids) != len(offered) {
		return false
	}
	seen := make(map[id.CapabilityID]bool, len(ids))
	for _, capabilityID := range ids {
		if seen[capabilityID] || !Contains(offered, capabilityID) {
			return false
		}
		seen[capabilityID] = true
	}
	return true
}

// MissingMandatory returns the first offered capability mandatory for the agent that ids
// lacks (FR-012).
func MissingMandatory(offered []EffectiveCapability, ids []id.CapabilityID) (id.CapabilityID, bool) {
	for _, candidate := range offered {
		if candidate.RequirementType.IsMandatory() && !slices.Contains(ids, candidate.CapabilityID) {
			return candidate.CapabilityID, true
		}
	}
	return id.CapabilityID{}, false
}

// RequiredServices returns, in requirement order, the services that the agent's service
// requirements make mandatory and that an offered capability needs. A capability selection for
// the set must keep a capability needing each of them. The consent screen receives them, so it
// applies this rule instead of a copy.
func RequiredServices(agent *storage.Agent, offered []EffectiveCapability, defs Definitions) []id.ServiceID {
	required := []id.ServiceID{}
	for _, requirement := range agent.ServiceRequirements {
		if !requirement.IsMandatory() {
			continue
		}
		if slices.ContainsFunc(offered, func(candidate EffectiveCapability) bool {
			return slices.Contains(defs[candidate.CapabilityID].ServiceIDs(), requirement.ServiceID)
		}) {
			required = append(required, requirement.ServiceID)
		}
	}
	return required
}

// MissingMandatoryService returns the first of the RequiredServices that no capability in ids
// needs. It is the capability-selection counterpart of a mandatory service an included-service
// request must include.
func MissingMandatoryService(agent *storage.Agent, offered []EffectiveCapability, ids []id.CapabilityID, defs Definitions) (id.ServiceID, bool) {
	for _, serviceID := range RequiredServices(agent, offered, defs) {
		if !slices.ContainsFunc(ids, func(capabilityID id.CapabilityID) bool {
			return slices.Contains(defs[capabilityID].ServiceIDs(), serviceID)
		}) {
			return serviceID, true
		}
	}
	return id.ServiceID{}, false
}

// RequireDefinitions returns ErrDefinitionMissing when a capability that sets include has no
// definition. Permission sets reference existing capabilities, so a missing one is an
// inconsistent read that consent must not offer or store.
func RequireDefinitions(sets []*storage.PermissionSet, defs Definitions) error {
	for _, set := range sets {
		if set == nil {
			continue
		}
		for _, entry := range set.Capabilities {
			if _, ok := defs[entry.CapabilityID]; !ok {
				return fmt.Errorf("%w: capability %s", ErrDefinitionMissing, entry.CapabilityID)
			}
		}
	}
	return nil
}

// ReadOnly returns the offered capabilities classified read-only. A capability without a
// definition is not read-only.
func ReadOnly(offered []EffectiveCapability, defs Definitions) []EffectiveCapability {
	readOnly := make([]EffectiveCapability, 0, len(offered))
	for _, candidate := range offered {
		if definition, ok := defs[candidate.CapabilityID]; ok && definition.ReadOnly {
			readOnly = append(readOnly, candidate)
		}
	}
	return readOnly
}

// ReadOnlyPreset returns the Read-only preset of a set: the offered capabilities that are
// read-only or mandatory for the agent, in offered order.
func ReadOnlyPreset(offered []EffectiveCapability, defs Definitions) []EffectiveCapability {
	preset := make([]EffectiveCapability, 0, len(offered))
	for _, candidate := range offered {
		definition, ok := defs[candidate.CapabilityID]
		if candidate.RequirementType.IsMandatory() || (ok && definition.ReadOnly) {
			preset = append(preset, candidate)
		}
	}
	return preset
}

// ResolveIntents returns copies of the stored grant entries with every intent resolved
// (FR-011). An explicit entry keeps its capability IDs. A Full entry lists the agent's offered
// capabilities of the set and a Read-only entry its read-only offered capabilities, in set
// order, or none when the agent no longer declares the set or the set is missing, so callers
// fail closed as for an undeclared set. Resolved entries keep their intent, are for reading
// only and must never be written back. Grant readers use servicescope.ResolveGrant.
func ResolveIntents(agent *storage.Agent, entries []storage.GrantedPermissionSetEntry, sets map[id.PermissionSetID]*storage.PermissionSet, defs Definitions) []storage.GrantedPermissionSetEntry {
	resolved := make([]storage.GrantedPermissionSetEntry, 0, len(entries))
	for _, entry := range entries {
		out := storage.GrantedPermissionSetEntry{PermissionSetID: entry.PermissionSetID, Intent: entry.Intent}
		if !entry.HasIntent() {
			out.GrantedCapabilityIDs = slices.Clone(entry.GrantedCapabilityIDs)
			resolved = append(resolved, out)
			continue
		}
		out.GrantedCapabilityIDs = []id.CapabilityID{}
		set, found := sets[entry.PermissionSetID]
		index := slices.IndexFunc(agent.PermissionSets, func(declared storage.AgentPermissionSetEntry) bool {
			return declared.PermissionSetID == entry.PermissionSetID
		})
		if found && set != nil && index >= 0 {
			offered := Offered(agent, set, agent.PermissionSets[index], defs)
			switch entry.Intent {
			case storage.GrantIntentFull:
			case storage.GrantIntentReadOnly:
				offered = ReadOnly(offered, defs)
			default:
				offered = nil
			}
			for _, candidate := range offered {
				out.GrantedCapabilityIDs = append(out.GrantedCapabilityIDs, candidate.CapabilityID)
			}
		}
		resolved = append(resolved, out)
	}
	return resolved
}

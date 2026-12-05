package servicescope

import (
	"slices"
	"sort"

	"github.com/agentic-identity-broker/agentic-identity-broker/internal/domain/capability"
	"github.com/agentic-identity-broker/agentic-identity-broker/internal/domain/id"
	"github.com/agentic-identity-broker/agentic-identity-broker/internal/domain/storage"
)

// CoverageFailure explains why a grant selection does not authorize a service.
type CoverageFailure string

const (
	CoverageSatisfied                  CoverageFailure = ""
	CoveragePermissionSetMissing       CoverageFailure = "permission_set_missing"
	CoverageServiceOmitted             CoverageFailure = "service_omitted"
	CoverageServiceRequirementExcluded CoverageFailure = "service_requirement_excluded"
	CoverageScopeIntersectionEmpty     CoverageFailure = "scope_intersection_empty"
)

// Coverage is the grant-derived authorization of one service. EffectiveScopes is the union of
// the granted capabilities' scopes for the service, intersected with an explicit fixed
// requirement's required_scopes. require_all_scopes and agents without requirements use the
// full union. This is the single rule shared by exchange, authorization, consent and refresh.
type Coverage struct {
	EffectiveScopes       []string
	RequiredScopesCovered bool
	Failure               CoverageFailure
}

// UndeclaredPermissionSet reports whether a grant entry names a permission set the agent no
// longer declares, or a capability outside the agent's effective capabilities for that set.
// Sets absent from sets are left to Cover, which fails closed on them.
func UndeclaredPermissionSet(agent *storage.Agent, entries []storage.GrantedPermissionSetEntry, sets map[id.PermissionSetID]*storage.PermissionSet) bool {
	_, undeclared := FirstUndeclaredCapability(agent, entries, sets)
	return undeclared
}

// FirstUndeclaredCapability returns the first granted capability the agent does not declare
// (zero when a whole permission set is undeclared) and whether anything is undeclared.
func FirstUndeclaredCapability(agent *storage.Agent, entries []storage.GrantedPermissionSetEntry, sets map[id.PermissionSetID]*storage.PermissionSet) (id.CapabilityID, bool) {
	for _, entry := range entries {
		index := slices.IndexFunc(agent.PermissionSets, func(declared storage.AgentPermissionSetEntry) bool {
			return declared.PermissionSetID == entry.PermissionSetID
		})
		if index < 0 {
			return id.CapabilityID{}, true
		}
		set, ok := sets[entry.PermissionSetID]
		if !ok {
			continue
		}
		effective := capability.Effective(set, agent.PermissionSets[index])
		for _, capabilityID := range entry.GrantedCapabilityIDs {
			if !inSet(set, capabilityID) {
				continue
			}
			if !capability.Contains(effective, capabilityID) {
				return capabilityID, true
			}
		}
	}
	return id.CapabilityID{}, false
}

// FirstStaleCapability returns the first granted capability that its set no longer includes
// or that has no definition, and whether one exists. A missing set reports true with a zero ID.
func FirstStaleCapability(entries []storage.GrantedPermissionSetEntry, sets map[id.PermissionSetID]*storage.PermissionSet, defs capability.Definitions) (id.CapabilityID, bool) {
	for _, entry := range entries {
		set, ok := sets[entry.PermissionSetID]
		if !ok {
			return id.CapabilityID{}, true
		}
		for _, capabilityID := range entry.GrantedCapabilityIDs {
			if !inSet(set, capabilityID) {
				return capabilityID, true
			}
			if _, ok := defs[capabilityID]; !ok {
				return capabilityID, true
			}
		}
	}
	return id.CapabilityID{}, false
}

// FirstMissingMandatoryCapability returns the first capability now mandatory for the agent
// that an explicit entry of a declared set lacks, and whether one exists (FR-012). Resolved
// Full entries hold every offered capability and never trip it.
func FirstMissingMandatoryCapability(agent *storage.Agent, entries []storage.GrantedPermissionSetEntry, sets map[id.PermissionSetID]*storage.PermissionSet, defs capability.Definitions) (id.CapabilityID, bool) {
	for _, entry := range entries {
		if entry.Full {
			continue
		}
		index := slices.IndexFunc(agent.PermissionSets, func(declared storage.AgentPermissionSetEntry) bool {
			return declared.PermissionSetID == entry.PermissionSetID
		})
		set, ok := sets[entry.PermissionSetID]
		if index < 0 || !ok {
			continue
		}
		offered := capability.EffectiveWithinRequirements(agent, set, agent.PermissionSets[index], defs)
		if missing, found := capability.MissingMandatory(offered, entry.GrantedCapabilityIDs); found {
			return missing, true
		}
	}
	return id.CapabilityID{}, false
}

func inSet(set *storage.PermissionSet, capabilityID id.CapabilityID) bool {
	return slices.ContainsFunc(set.Capabilities, func(entry storage.CapabilityEntry) bool { return entry.CapabilityID == capabilityID })
}

// RequiredScopes returns the service's configured required scopes and whether they form a
// fixed-scope ceiling. A require_all_scopes requirement or no explicit requirement has none.
func RequiredScopes(agent *storage.Agent, serviceID id.ServiceID) ([]string, bool) {
	for _, requirement := range agent.ServiceRequirements {
		if requirement.ServiceID == serviceID && !requirement.RequireAllScopes {
			return requirement.RequiredScopes, true
		}
	}
	return nil, false
}

// requirementMode reports whether the agent declares requirements and whether the service is
// among them.
func requirementMode(agent *storage.Agent, serviceID id.ServiceID) (hasRequirements, listed bool) {
	for _, requirement := range agent.ServiceRequirements {
		if requirement.ServiceID == serviceID {
			return true, true
		}
	}
	return len(agent.ServiceRequirements) > 0, false
}

// effectiveContribution applies the requirement ceiling to a scope union.
func effectiveContribution(agent *storage.Agent, serviceID id.ServiceID, union map[string]bool) []string {
	required, fixed := RequiredScopes(agent, serviceID)
	var scopes []string
	for scope := range union {
		if !fixed || slices.Contains(required, scope) {
			scopes = append(scopes, scope)
		}
	}
	sort.Strings(scopes)
	return scopes
}

// Cover computes the coverage of serviceID by the selected grant entries, which must already be
// resolved (capability.ResolveGrantEntries). Every set referenced
// by entries must be present in sets and every granted capability must be in its set and in
// defs, and in the agent's effective capabilities for its set, and an explicit entry must hold
// every capability mandatory for the agent; otherwise coverage fails closed with
// CoveragePermissionSetMissing.
func Cover(agent *storage.Agent, entries []storage.GrantedPermissionSetEntry, sets map[id.PermissionSetID]*storage.PermissionSet, defs capability.Definitions, serviceID id.ServiceID) Coverage {
	if _, stale := FirstStaleCapability(entries, sets, defs); stale {
		return Coverage{Failure: CoveragePermissionSetMissing}
	}
	if _, undeclared := FirstUndeclaredCapability(agent, entries, sets); undeclared {
		return Coverage{Failure: CoveragePermissionSetMissing}
	}
	if _, missing := FirstMissingMandatoryCapability(agent, entries, sets, defs); missing {
		return Coverage{Failure: CoveragePermissionSetMissing}
	}
	// A persisted grant can repeat a permission set; its final entry decides inclusion.
	granted := make(map[id.PermissionSetID][]id.CapabilityID, len(entries))
	for _, entry := range entries {
		granted[entry.PermissionSetID] = entry.GrantedCapabilityIDs
	}
	union := map[string]bool{}
	included := false
	for _, capabilityIDs := range granted {
		for _, capabilityID := range capabilityIDs {
			scopes, needs := defs[capabilityID].ScopesFor(serviceID)
			if !needs {
				continue
			}
			included = true
			for _, value := range scopes {
				union[value] = true
			}
		}
	}
	if !included {
		return Coverage{Failure: CoverageServiceOmitted}
	}
	if hasRequirements, listed := requirementMode(agent, serviceID); hasRequirements && !listed {
		return Coverage{Failure: CoverageServiceRequirementExcluded}
	}
	effective := effectiveContribution(agent, serviceID, union)
	if len(effective) == 0 && len(union) > 0 {
		return Coverage{Failure: CoverageScopeIntersectionEmpty}
	}
	required, _ := RequiredScopes(agent, serviceID)
	return Coverage{EffectiveScopes: effective, RequiredScopesCovered: containsAll(effective, required)}
}

func containsAll(scopes, required []string) bool {
	for _, scope := range required {
		if !slices.Contains(scopes, scope) {
			return false
		}
	}
	return true
}

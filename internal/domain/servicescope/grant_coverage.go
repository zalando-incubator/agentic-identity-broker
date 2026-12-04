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
	CoverageServiceDefinitionMissing   CoverageFailure = "service_definition_missing"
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
// longer declares.
func UndeclaredPermissionSet(agent *storage.Agent, entries []storage.GrantedPermissionSetEntry) bool {
	for _, entry := range entries {
		if declaredEntry(agent, entry.PermissionSetID) == nil {
			return true
		}
	}
	return false
}

func declaredEntry(agent *storage.Agent, setID id.PermissionSetID) *storage.AgentPermissionSetEntry {
	index := slices.IndexFunc(agent.PermissionSets, func(declared storage.AgentPermissionSetEntry) bool {
		return declared.PermissionSetID == setID
	})
	if index < 0 {
		return nil
	}
	return &agent.PermissionSets[index]
}

// GrantedCapabilities returns the capabilities a stored grant entry holds: the agent's effective
// capabilities of the set whose services the entry includes.
func GrantedCapabilities(agent *storage.Agent, set *storage.PermissionSet, entry storage.GrantedPermissionSetEntry, defs capability.Definitions) []id.CapabilityID {
	declared := storage.AgentPermissionSetEntry{PermissionSetID: set.ID}
	if found := declaredEntry(agent, set.ID); found != nil {
		declared = *found
	}
	return capability.GrantedForIncludedServices(capability.Effective(set, declared), defs, entry.IncludedServiceIDs)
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

// Cover computes the coverage of serviceID by the selected grant entries. Every set referenced
// by entries must be present in sets, and every capability of a set that includes serviceID must
// have a definition; otherwise coverage fails closed with CoveragePermissionSetMissing. An entry contributes the scopes of its granted capabilities
// (GrantedCapabilities) for the service when it includes the service.
func Cover(agent *storage.Agent, entries []storage.GrantedPermissionSetEntry, sets map[id.PermissionSetID]*storage.PermissionSet, defs capability.Definitions, serviceID id.ServiceID) Coverage {
	// A persisted grant can repeat a permission set; its final entry decides inclusion.
	final := make(map[id.PermissionSetID]storage.GrantedPermissionSetEntry, len(entries))
	for _, entry := range entries {
		final[entry.PermissionSetID] = entry
	}
	union := map[string]bool{}
	included, defined := false, false
	for _, entry := range entries {
		set, ok := sets[entry.PermissionSetID]
		if !ok {
			return Coverage{Failure: CoveragePermissionSetMissing}
		}
		entry = final[entry.PermissionSetID]
		if !slices.Contains(entry.IncludedServiceIDs, serviceID) {
			continue
		}
		if slices.ContainsFunc(set.Capabilities, func(listed storage.CapabilityEntry) bool {
			_, ok := defs[listed.CapabilityID]
			return !ok
		}) {
			return Coverage{Failure: CoveragePermissionSetMissing}
		}
		included = true
		for _, capabilityID := range GrantedCapabilities(agent, set, entry, defs) {
			scopes, needs := defs[capabilityID].ScopesFor(serviceID)
			if !needs {
				continue
			}
			defined = true
			for _, value := range scopes {
				union[value] = true
			}
		}
	}
	if !included {
		return Coverage{Failure: CoverageServiceOmitted}
	}
	if !defined {
		return Coverage{Failure: CoverageServiceDefinitionMissing}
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

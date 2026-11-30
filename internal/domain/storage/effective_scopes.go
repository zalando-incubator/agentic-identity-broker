package storage

import (
	"sort"

	"github.com/agentic-identity-broker/agentic-identity-broker/internal/domain/id"
)

// ScopeExclusionReason says why a service covered by granted permission sets has no
// effective scopes.
type ScopeExclusionReason string

const (
	// ScopeExclusionServiceRequirementExcluded marks a service outside the agent's declared
	// service requirements.
	ScopeExclusionServiceRequirementExcluded ScopeExclusionReason = "service_requirement_excluded"
	// ScopeExclusionIntersectionEmpty marks a service whose scopes share nothing with the
	// requirement's required_scopes.
	ScopeExclusionIntersectionEmpty ScopeExclusionReason = "scope_intersection_empty"
)

// EffectiveScopeResult holds the sorted effective scopes per service and the reason each
// dropped service was excluded.
type EffectiveScopeResult struct {
	Scopes   map[id.ServiceID][]string
	Excluded map[id.ServiceID]ScopeExclusionReason
}

// EffectiveScopes is the single effective-scope definition of a grant: per service, the
// union of the scopes of every granted entry that includes the service, limited by the
// agent's service requirements when it declares any. A require_all_scopes requirement
// passes the union; other requirements intersect it with required_scopes. Entries whose
// permission set is absent from sets contribute nothing; callers fail closed on them first.
func EffectiveScopes(agent *Agent, entries []GrantedPermissionSetEntry, sets map[id.PermissionSetID]*PermissionSet) EffectiveScopeResult {
	includedBySet := IncludedServicesBySet(entries)
	perServiceScopes := make(map[id.ServiceID]map[string]bool)
	for _, entry := range entries {
		ps, ok := sets[entry.PermissionSetID]
		if !ok {
			continue
		}
		included := includedBySet[entry.PermissionSetID]
		for _, ss := range ps.ServiceScopes {
			if !included[ss.ServiceID] {
				continue
			}
			if perServiceScopes[ss.ServiceID] == nil {
				perServiceScopes[ss.ServiceID] = make(map[string]bool)
			}
			for _, scope := range ss.Scopes {
				perServiceScopes[ss.ServiceID][scope] = true
			}
		}
	}

	hasSR := len(agent.ServiceRequirements) > 0
	srCeiling := make(map[id.ServiceID]map[string]bool)
	srAllScopes := make(map[id.ServiceID]bool)
	for _, sr := range agent.ServiceRequirements {
		if sr.RequireAllScopes {
			srAllScopes[sr.ServiceID] = true
			continue
		}
		ceiling := make(map[string]bool, len(sr.RequiredScopes))
		for _, scope := range sr.RequiredScopes {
			ceiling[scope] = true
		}
		srCeiling[sr.ServiceID] = ceiling
	}

	result := EffectiveScopeResult{
		Scopes:   make(map[id.ServiceID][]string, len(perServiceScopes)),
		Excluded: make(map[id.ServiceID]ScopeExclusionReason),
	}
	for svcID, scopeSet := range perServiceScopes {
		_, hasCeiling := srCeiling[svcID]
		allScopes := srAllScopes[svcID]
		if hasSR && !hasCeiling && !allScopes {
			result.Excluded[svcID] = ScopeExclusionServiceRequirementExcluded
			continue
		}
		var scopes []string
		if !hasSR || allScopes {
			for scope := range scopeSet {
				scopes = append(scopes, scope)
			}
		} else {
			ceiling := srCeiling[svcID]
			for scope := range scopeSet {
				if ceiling[scope] {
					scopes = append(scopes, scope)
				}
			}
		}
		sort.Strings(scopes)
		if len(scopes) == 0 && len(scopeSet) > 0 {
			result.Excluded[svcID] = ScopeExclusionIntersectionEmpty
			continue
		}
		result.Scopes[svcID] = scopes
	}
	return result
}

// IncludedServicesBySet indexes the included services of each granted permission set. A
// set listed more than once takes the inclusion list of its last entry.
func IncludedServicesBySet(entries []GrantedPermissionSetEntry) map[id.PermissionSetID]map[id.ServiceID]bool {
	index := make(map[id.PermissionSetID]map[id.ServiceID]bool, len(entries))
	for _, entry := range entries {
		included := make(map[id.ServiceID]bool, len(entry.IncludedServiceIDs))
		for _, svcID := range entry.IncludedServiceIDs {
			included[svcID] = true
		}
		index[entry.PermissionSetID] = included
	}
	return index
}

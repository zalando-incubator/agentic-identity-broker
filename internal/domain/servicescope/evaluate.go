package servicescope

import (
	"slices"

	"github.com/agentic-identity-broker/agentic-identity-broker/internal/domain/capability"
	"github.com/agentic-identity-broker/agentic-identity-broker/internal/domain/id"
	"github.com/agentic-identity-broker/agentic-identity-broker/internal/domain/storage"
)

// Usability is the verified ability of a user session to supply a service's access now.
type Usability string

const (
	UsabilityUsable                Usability = "usable"
	UsabilityMissing               Usability = "missing"
	UsabilityUnusableDefinitive    Usability = "unusable_definitive"
	UsabilityUnverifiableTransient Usability = "unverifiable_transient"
)

// SessionSnapshot is one verified read of a session: whether valid (or successfully
// refreshed) access with a matching client identity exists, and its stored provider scopes.
type SessionSnapshot struct {
	Usability Usability
	Scopes    []string
}

// For returns the snapshot's usability for an effective provider-scope set.
func (s SessionSnapshot) For(effectiveScopes []string) Usability {
	if s.Usability != UsabilityUsable {
		return s.Usability
	}
	if !containsAll(s.Scopes, effectiveScopes) {
		return UsabilityUnusableDefinitive
	}
	return UsabilityUsable
}

// Candidate is a declared permission set that covers a requested service.
type Candidate struct {
	PermissionSetID        id.PermissionSetID
	SuppliedRequiredScopes []string
	Usability              Usability
	// Capabilities are the set's capabilities that need the service, each with the required
	// scopes it supplies, so a capability screen can gate on the checked ones.
	Capabilities []CoveringCapability
}

// CoveringCapability is one capability of a candidate set that needs a requested service.
type CoveringCapability struct {
	CapabilityID           id.CapabilityID
	SuppliedRequiredScopes []string
}

// Outcome is the evaluation of one requested service against a grant selection.
type Outcome struct {
	ServiceID             id.ServiceID
	RequiredScopes        []string
	Candidates            []Candidate
	Selected              bool
	RequiredScopesCovered bool
	EffectiveScopes       []string
	Baseline              Usability
	Usability             Usability
	Satisfied             bool
	Failure               CoverageFailure
}

// OutcomeReason is an Outcome's log projection, not its structural CoverageFailure.
type OutcomeReason string

const (
	OutcomeReasonNotSelected             OutcomeReason = "not_selected"
	OutcomeReasonRequiredScopesUncovered OutcomeReason = "required_scopes_uncovered"
	OutcomeReasonUsable                  OutcomeReason = "usable"
	OutcomeReasonMissing                 OutcomeReason = "missing"
	OutcomeReasonUnusableDefinitive      OutcomeReason = "unusable_definitive"
	OutcomeReasonUnverifiableTransient   OutcomeReason = "unverifiable_transient"
)

// Reason preserves selection and coverage precedence over session usability.
func (o Outcome) Reason() OutcomeReason {
	switch {
	case !o.Selected:
		return OutcomeReasonNotSelected
	case !o.RequiredScopesCovered:
		return OutcomeReasonRequiredScopesUncovered
	case o.Usability == UsabilityUsable:
		return OutcomeReasonUsable
	case o.Usability == UsabilityMissing:
		return OutcomeReasonMissing
	case o.Usability == UsabilityUnusableDefinitive:
		return OutcomeReasonUnusableDefinitive
	case o.Usability == UsabilityUnverifiableTransient:
		return OutcomeReasonUnverifiableTransient
	default:
		return OutcomeReason(o.Usability)
	}
}

// Evaluate checks one requested service against the selected grant entries and a session
// snapshot. sets must contain every selected and declared permission set the caller resolved,
// and defs every capability they reference; declared sets absent from sets are not candidates.
func Evaluate(agent *storage.Agent, selection []storage.GrantedPermissionSetEntry, sets map[id.PermissionSetID]*storage.PermissionSet, defs capability.Definitions, serviceID id.ServiceID, snapshot SessionSnapshot) Outcome {
	required, fixed := RequiredScopes(agent, serviceID)
	outcome := Outcome{ServiceID: serviceID, RequiredScopes: slices.Clone(required)}
	if outcome.RequiredScopes == nil {
		outcome.RequiredScopes = []string{}
	}
	outcome.Baseline = snapshot.For(required)
	for _, declared := range agent.PermissionSets {
		set, ok := sets[declared.PermissionSetID]
		if !ok {
			continue
		}
		contribution, granted, covers := candidateContribution(agent, set, declared, defs, serviceID)
		// A set is a candidate only when coverage would accept it as the sole selection: a fixed
		// requirement without matching scopes, or requirements that leave the service out, make
		// it supply nothing.
		if !covers || Cover(agent, []storage.GrantedPermissionSetEntry{{PermissionSetID: set.ID, GrantedCapabilityIDs: granted}}, sets, defs, serviceID).Failure != CoverageSatisfied {
			continue
		}
		supplied := []string{}
		if fixed {
			for _, scope := range required {
				if contribution[scope] {
					supplied = append(supplied, scope)
				}
			}
		}
		outcome.Candidates = append(outcome.Candidates, Candidate{
			PermissionSetID:        set.ID,
			SuppliedRequiredScopes: supplied,
			Usability:              snapshot.For(effectiveContribution(agent, serviceID, contribution)),
			Capabilities:           coveringCapabilities(granted, defs, serviceID, required, fixed),
		})
	}

	coverage := Cover(agent, selection, sets, defs, serviceID)
	outcome.Failure = coverage.Failure
	outcome.Selected = coverage.Failure != CoverageServiceOmitted && coverage.Failure != CoveragePermissionSetMissing
	outcome.RequiredScopesCovered = coverage.Failure == CoverageSatisfied && coverage.RequiredScopesCovered
	outcome.EffectiveScopes = coverage.EffectiveScopes
	outcome.Usability = snapshot.For(coverage.EffectiveScopes)
	outcome.Satisfied = outcome.Selected && outcome.RequiredScopesCovered && outcome.Usability == UsabilityUsable
	return outcome
}

// coveringCapabilities lists the granted capabilities that need serviceID with the fixed required
// scopes each supplies, by the contribution rule of candidateContribution.
func coveringCapabilities(granted []id.CapabilityID, defs capability.Definitions, serviceID id.ServiceID, required []string, fixed bool) []CoveringCapability {
	var covering []CoveringCapability
	for _, capabilityID := range granted {
		scopes, needs := defs[capabilityID].ScopesFor(serviceID)
		if !needs {
			continue
		}
		supplied := []string{}
		if fixed {
			for _, scope := range required {
				if slices.Contains(scopes, scope) {
					supplied = append(supplied, scope)
				}
			}
		}
		covering = append(covering, CoveringCapability{CapabilityID: capabilityID, SuppliedRequiredScopes: supplied})
	}
	return covering
}

// candidateContribution returns the scopes for serviceID of the capabilities that a consent for
// set would grant (FR-010). That consent includes serviceID, every other service of a capability
// needing serviceID, and the services of the agent's mandatory capabilities, as consent requires.
// Like consent, it considers only capabilities whose services the agent's service requirements
// allow. A set covers the service only when that consent would grant a capability needing it.
func candidateContribution(agent *storage.Agent, set *storage.PermissionSet, declared storage.AgentPermissionSetEntry, defs capability.Definitions, serviceID id.ServiceID) (map[string]bool, []id.CapabilityID, bool) {
	effective := capability.EffectiveWithinRequirements(agent, set, declared, defs)
	included := []id.ServiceID{serviceID}
	for _, candidate := range effective {
		services := defs[candidate.CapabilityID].ServiceIDs()
		if !candidate.RequirementType.IsMandatory() && !slices.Contains(services, serviceID) {
			continue
		}
		for _, needed := range services {
			if !slices.Contains(included, needed) {
				included = append(included, needed)
			}
		}
	}
	granted, err := capability.ForIncludedServices(effective, defs, included)
	if err != nil {
		return nil, nil, false
	}
	contribution := map[string]bool{}
	covers := false
	for _, capabilityID := range granted {
		scopes, needs := defs[capabilityID].ScopesFor(serviceID)
		if !needs {
			continue
		}
		covers = true
		for _, value := range scopes {
			contribution[value] = true
		}
	}
	return contribution, granted, covers
}

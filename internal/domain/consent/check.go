package consent

import (
	"context"
	"errors"
	"fmt"
	"slices"

	"github.com/agentic-identity-broker/agentic-identity-broker/internal/domain/capability"
	"github.com/agentic-identity-broker/agentic-identity-broker/internal/domain/id"
	"github.com/agentic-identity-broker/agentic-identity-broker/internal/domain/servicescope"
	"github.com/agentic-identity-broker/agentic-identity-broker/internal/domain/storage"
	"github.com/agentic-identity-broker/agentic-identity-broker/internal/ports"
)

// CheckConsent determines whether the user must return to the agent consent page.
// It reads grant and session metadata without decrypting tokens or refreshing them.
func CheckConsent(
	ctx context.Context,
	grants ports.UserGrantRepository,
	sessions ports.UserSessionRepository,
	permissionSets servicescope.PermissionSetLookup,
	capabilities capability.Resolver,
	principal id.Principal,
	agent *storage.Agent,
) (ports.ConsentStatus, error) {
	grant, err := grants.FindByPrincipalAndAgent(ctx, principal, agent.ID)
	if err != nil && !ports.IsNotFoundErr(err) {
		return ports.ConsentStatus{Reason: ports.ConsentGrantLookupFailed}, fmt.Errorf("find user grant: %w", err)
	}
	if grant == nil || ports.IsNotFoundErr(err) {
		return ports.ConsentStatus{Reason: ports.ConsentGrantMissing}, nil
	}
	if !grant.IsActive() {
		return ports.ConsentStatus{Reason: ports.ConsentGrantExpired}, nil
	}

	for _, entry := range grant.GrantedPermissionSets {
		if !slices.ContainsFunc(agent.PermissionSets, func(declared storage.AgentPermissionSetEntry) bool {
			return declared.PermissionSetID == entry.PermissionSetID
		}) {
			return ports.ConsentStatus{Reason: ports.ConsentPermissionSetUndeclared}, nil
		}
	}

	var setIDs []id.PermissionSetID
	for _, entry := range grant.GrantedPermissionSets {
		if !slices.Contains(setIDs, entry.PermissionSetID) {
			setIDs = append(setIDs, entry.PermissionSetID)
		}
	}
	sets, err := resolvePermissionSets(ctx, permissionSets, setIDs)
	if err != nil {
		return ports.ConsentStatus{Reason: ports.ConsentGrantLookupFailed}, err
	}
	resolvedSets := make([]*storage.PermissionSet, 0, len(sets))
	for _, setID := range setIDs {
		if set, ok := sets[setID]; ok {
			resolvedSets = append(resolvedSets, set)
		}
	}
	defs, err := capability.Resolve(ctx, capabilities, capability.ReferencedIDs(resolvedSets, grant.GrantedPermissionSets))
	if err != nil {
		return ports.ConsentStatus{Reason: ports.ConsentGrantLookupFailed}, err
	}
	// Token exchange refuses a grant holding a capability that its set no longer includes, that
	// has no definition, or that the agent no longer declares; such a grant needs renewed consent.
	if _, stale := servicescope.FirstStaleCapability(grant.GrantedPermissionSets, sets, defs); stale {
		return ports.ConsentStatus{Reason: ports.ConsentCapabilityStale}, nil
	}
	if _, undeclared := servicescope.FirstUndeclaredCapability(agent, grant.GrantedPermissionSets, sets); undeclared {
		return ports.ConsentStatus{Reason: ports.ConsentPermissionSetUndeclared}, nil
	}
	// A capability that became mandatory after consent must be granted again (FR-023).
	if lacksMandatoryCapability(agent, grant.GrantedPermissionSets, sets, defs) {
		return ports.ConsentStatus{Reason: ports.ConsentCapabilityStale}, nil
	}

	// One lookup per service, even when multiple permission sets or mandatory requirements
	// include the same service. Keep the first failing service in grant order.
	var seen map[id.ServiceID]*storage.UserSession
	for _, entry := range grant.GrantedPermissionSets {
		for _, serviceID := range capability.IncludedServices(entry.GrantedCapabilityIDs, defs) {
			if _, exists := seen[serviceID]; exists {
				continue
			}
			session, err := sessions.FindByPrincipalAndService(ctx, principal, serviceID)
			if err != nil {
				return ports.ConsentStatus{Reason: ports.ConsentSessionLookupFailed, ServiceID: serviceID}, fmt.Errorf("find included session for service %s: %w", serviceID, err)
			}
			if session == nil {
				return ports.ConsentStatus{Reason: ports.ConsentIncludedSessionMissing, ServiceID: serviceID}, nil
			}
			if session.RequiresReauthentication() {
				return ports.ConsentStatus{Reason: ports.ConsentIncludedSessionUnusable, ServiceID: serviceID}, nil
			}
			if seen == nil {
				seen = make(map[id.ServiceID]*storage.UserSession)
			}
			seen[serviceID] = session
		}
	}

	for _, requirement := range agent.ServiceRequirements {
		if !requirement.IsMandatory() {
			continue
		}
		session, exists := seen[requirement.ServiceID]
		if !exists {
			var err error
			session, err = sessions.FindByPrincipalAndService(ctx, principal, requirement.ServiceID)
			if err != nil {
				return ports.ConsentStatus{Reason: ports.ConsentSessionLookupFailed, ServiceID: requirement.ServiceID}, fmt.Errorf("find mandatory session for service %s: %w", requirement.ServiceID, err)
			}
			if session != nil && !session.RequiresReauthentication() {
				if seen == nil {
					seen = make(map[id.ServiceID]*storage.UserSession)
				}
				seen[requirement.ServiceID] = session
			}
		}
		if session == nil {
			return ports.ConsentStatus{Reason: ports.ConsentMandatorySessionMissing, ServiceID: requirement.ServiceID}, nil
		}
		if session.RequiresReauthentication() {
			return ports.ConsentStatus{Reason: ports.ConsentMandatorySessionUnusable, ServiceID: requirement.ServiceID}, nil
		}
		for _, scope := range requirement.RequiredScopes {
			if !slices.Contains(session.Scope, scope) {
				return ports.ConsentStatus{
					Reason:         ports.ConsentMandatoryScopeInsufficient,
					ServiceID:      requirement.ServiceID,
					RequiredScopes: slices.Clone(requirement.RequiredScopes),
					SessionScopes:  slices.Clone(session.Scope),
				}, nil
			}
		}
	}
	return ports.ConsentStatus{GrantedPermissionSets: grant.GrantedPermissionSets}, nil
}

// CheckConsent uses the consent service's repositories and the resolved agent.
func (s *Service) CheckConsent(ctx context.Context, principal id.Principal, agent *storage.Agent) (ports.ConsentStatus, error) {
	return CheckConsent(ctx, s.grantRepo, s.sessionRepo, s.psService, s.capabilities, principal, agent)
}

func resolvePermissionSets(ctx context.Context, lookup servicescope.PermissionSetLookup, setIDs []id.PermissionSetID) (map[id.PermissionSetID]*storage.PermissionSet, error) {
	sets := make(map[id.PermissionSetID]*storage.PermissionSet, len(setIDs))
	if len(setIDs) == 0 {
		return sets, nil
	}
	if lookup == nil {
		return nil, errors.New("permission set lookup is required")
	}
	resolved, err := lookup.GetByIDs(ctx, setIDs)
	if err != nil {
		return nil, fmt.Errorf("resolve granted permission sets: %w", err)
	}
	for _, set := range resolved {
		sets[set.ID] = set
	}
	return sets, nil
}

// lacksMandatoryCapability reports whether a granted set lacks a capability that is mandatory for
// the agent and that consent could grant: one whose services the agent's service requirements
// allow, as grant validation requires. A repeated set is judged by its final entry.
func lacksMandatoryCapability(agent *storage.Agent, entries []storage.GrantedPermissionSetEntry, sets map[id.PermissionSetID]*storage.PermissionSet, defs capability.Definitions) bool {
	final := make(map[id.PermissionSetID]storage.GrantedPermissionSetEntry, len(entries))
	for _, entry := range entries {
		final[entry.PermissionSetID] = entry
	}
	for setID, entry := range final {
		set, ok := sets[setID]
		if !ok {
			continue
		}
		index := slices.IndexFunc(agent.PermissionSets, func(declared storage.AgentPermissionSetEntry) bool { return declared.PermissionSetID == setID })
		if index < 0 {
			continue
		}
		for _, candidate := range capability.EffectiveWithinRequirements(agent, set, agent.PermissionSets[index], defs) {
			if candidate.RequirementType.IsMandatory() && !slices.Contains(entry.GrantedCapabilityIDs, candidate.CapabilityID) {
				return true
			}
		}
	}
	return false
}

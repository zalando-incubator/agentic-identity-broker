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
	defs, err := capability.Resolve(ctx, capabilities, capability.ReferencedIDs(setValues(sets, setIDs), grant.GrantedPermissionSets))
	if err != nil {
		return ports.ConsentStatus{Reason: ports.ConsentGrantLookupFailed}, err
	}
	entries := capability.ResolveGrantEntries(agent, grant.GrantedPermissionSets, sets, defs)
	// Token exchange refuses a grant holding a capability that its set no longer includes, that
	// has no definition, or that the agent no longer declares, and an explicit grant that lacks a
	// capability now mandatory for the agent; such a grant needs renewed consent.
	if _, stale := servicescope.FirstStaleCapability(entries, sets, defs); stale {
		return ports.ConsentStatus{Reason: ports.ConsentCapabilityStale}, nil
	}
	if _, undeclared := servicescope.FirstUndeclaredCapability(agent, entries, sets); undeclared {
		return ports.ConsentStatus{Reason: ports.ConsentPermissionSetUndeclared}, nil
	}
	if _, missing := servicescope.FirstMissingMandatoryCapability(agent, entries, sets, defs); missing {
		return ports.ConsentStatus{Reason: ports.ConsentMandatoryCapabilityMissing}, nil
	}

	// One lookup per service, even when multiple permission sets or mandatory requirements
	// include the same service. Keep the first failing service in grant order.
	var seen map[id.ServiceID]*storage.UserSession
	for _, entry := range entries {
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
	return ports.ConsentStatus{GrantedPermissionSets: entries}, nil
}

// CheckConsent uses the consent service's repositories and the resolved agent.
func (s *Service) CheckConsent(ctx context.Context, principal id.Principal, agent *storage.Agent) (ports.ConsentStatus, error) {
	return CheckConsent(ctx, s.grantRepo, s.sessionRepo, s.psService, s.capabilities, principal, agent)
}

// setValues returns the resolved sets in setIDs order, skipping missing ones.
func setValues(sets map[id.PermissionSetID]*storage.PermissionSet, setIDs []id.PermissionSetID) []*storage.PermissionSet {
	values := make([]*storage.PermissionSet, 0, len(setIDs))
	for _, setID := range setIDs {
		if set, ok := sets[setID]; ok {
			values = append(values, set)
		}
	}
	return values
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

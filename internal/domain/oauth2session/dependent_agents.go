package oauth2session

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"strings"

	"github.com/agentic-identity-broker/agentic-identity-broker/internal/domain/capability"
	"github.com/agentic-identity-broker/agentic-identity-broker/internal/domain/id"
	"github.com/agentic-identity-broker/agentic-identity-broker/internal/domain/servicescope"
	"github.com/agentic-identity-broker/agentic-identity-broker/internal/domain/storage"
)

var errGrantResolutionUnavailable = errors.New("grant resolution is not configured")

// WithGrantResolution sets the lookups that resolve grants into the services they include, for
// the agents that depend on a session.
func (s *OAuth2SessionService) WithGrantResolution(permissionSets servicescope.PermissionSetLookup, capabilities capability.Resolver) *OAuth2SessionService {
	s.permissionSets = permissionSets
	s.capabilities = capabilities
	return s
}

// dependentAgents maps each service to the agents whose grants from principal include it, in
// agent ID order. Grants resolve as servicescope.ResolveGrant resolves them, so Full and
// Read-only Intent count with the capabilities they resolve to now. Expired and invalid grants
// still count: the user can extend or approve them again, and they then rely on the session.
func (s *OAuth2SessionService) dependentAgents(ctx context.Context, principal id.Principal) (map[id.ServiceID][]id.AgentID, error) {
	if s.permissionSets == nil || s.capabilities == nil {
		return nil, errGrantResolutionUnavailable
	}
	grants, err := s.grantRepo.ListIncludingExpiredByPrincipal(ctx, principal)
	if err != nil {
		return nil, fmt.Errorf("list grants: %w", err)
	}
	if len(grants) == 0 {
		return map[id.ServiceID][]id.AgentID{}, nil
	}

	agentIDs := make([]id.AgentID, 0, len(grants))
	var setIDs []id.PermissionSetID
	var entries []storage.GrantedPermissionSetEntry
	for _, grant := range grants {
		agentIDs = append(agentIDs, grant.AgentID)
		for _, entry := range grant.GrantedPermissionSets {
			if !slices.Contains(setIDs, entry.PermissionSetID) {
				setIDs = append(setIDs, entry.PermissionSetID)
			}
			entries = append(entries, entry)
		}
	}
	agents, err := s.agentRepo.GetByIDs(ctx, agentIDs)
	if err != nil {
		return nil, fmt.Errorf("load grant agents: %w", err)
	}
	agentsByID := make(map[id.AgentID]*storage.Agent, len(agents))
	for _, agent := range agents {
		agentsByID[agent.ID] = agent
	}
	loaded, err := s.permissionSets.GetByIDs(ctx, setIDs)
	if err != nil {
		return nil, fmt.Errorf("load grant permission sets: %w", err)
	}
	sets := make(map[id.PermissionSetID]*storage.PermissionSet, len(loaded))
	for _, set := range loaded {
		sets[set.ID] = set
	}
	defs, err := capability.Resolve(ctx, s.capabilities, capability.ReferencedIDs(loaded, entries))
	if err != nil {
		return nil, fmt.Errorf("load grant capabilities: %w", err)
	}

	dependents := map[id.ServiceID][]id.AgentID{}
	for _, grant := range grants {
		agent := agentsByID[grant.AgentID]
		if agent == nil {
			continue
		}
		resolved := servicescope.NewResolvedGrantEntries(agent, grant.GrantedPermissionSets, sets, defs)
		for _, serviceID := range resolved.IncludedServices() {
			if !slices.Contains(dependents[serviceID], grant.AgentID) {
				dependents[serviceID] = append(dependents[serviceID], grant.AgentID)
			}
		}
	}
	for _, agents := range dependents {
		slices.SortFunc(agents, func(a, b id.AgentID) int { return strings.Compare(a.String(), b.String()) })
	}
	return dependents, nil
}

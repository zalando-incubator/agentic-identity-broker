package storage

import (
	"errors"
	"fmt"
	"slices"
	"strings"

	"github.com/agentic-identity-broker/agentic-identity-broker/internal/domain/id"
)

// ServiceAccountBinding is the explicit choice, on an agent grant, of the service account of
// a covered service that the agent uses.
type ServiceAccountBinding struct {
	ServiceID        id.ServiceID
	ServiceAccountID id.ServiceAccountID
}

// AgentGrant is an administrator's delegation of permission sets to an agent for its own use.
// It is persisted as a UserGrant of principal kind agent whose principal is the agent's UUID,
// with its version and its service-account bindings stored beside it.
type AgentGrant struct {
	Grant UserGrant
	// Bindings holds at most one binding per service, sorted by service ID.
	Bindings []ServiceAccountBinding
	// Version starts at 1 and increments with every committed write; it is the strong ETag.
	Version int64
}

// AgentID returns the agent the grant delegates to.
func (g *AgentGrant) AgentID() id.AgentID {
	return g.Grant.AgentID
}

// PermissionSetIDs returns the granted permission set IDs in ascending order.
func (g *AgentGrant) PermissionSetIDs() []id.PermissionSetID {
	ids := make([]id.PermissionSetID, 0, len(g.Grant.GrantedPermissionSets))
	for _, entry := range g.Grant.GrantedPermissionSets {
		ids = append(ids, entry.PermissionSetID)
	}
	slices.SortFunc(ids, func(a, b id.PermissionSetID) int { return strings.Compare(a.String(), b.String()) })
	return ids
}

// Validate checks the agent-grant invariants: principal kind agent, the agent's UUID as
// principal, at most one binding per service in ascending service order, and a version of at
// least 1.
func (g *AgentGrant) Validate() error {
	if g.Grant.PrincipalKind != PrincipalKindAgent {
		return fmt.Errorf("agent grant must have principal kind %q", PrincipalKindAgent)
	}
	if g.Grant.Principal != id.Principal(g.Grant.AgentID.String()) {
		return errors.New("agent grant principal must be the agent's UUID")
	}
	for i := 1; i < len(g.Bindings); i++ {
		if strings.Compare(g.Bindings[i-1].ServiceID.String(), g.Bindings[i].ServiceID.String()) >= 0 {
			return errors.New("agent grant bindings must name each service once, in ascending order")
		}
	}
	if g.Version < 1 {
		return errors.New("agent grant version must be at least 1")
	}
	return nil
}

// Copy returns a deep copy of the grant.
func (g *AgentGrant) Copy() *AgentGrant {
	if g == nil {
		return nil
	}
	return &AgentGrant{
		Grant:    *g.Grant.Copy(),
		Bindings: slices.Clone(g.Bindings),
		Version:  g.Version,
	}
}

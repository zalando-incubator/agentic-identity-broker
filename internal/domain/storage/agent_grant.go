package storage

import (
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
	return id.AgentID{}
}

// PermissionSetIDs returns the granted permission set IDs in ascending order.
func (g *AgentGrant) PermissionSetIDs() []id.PermissionSetID {
	return nil
}

// Copy returns a deep copy of the grant.
func (g *AgentGrant) Copy() *AgentGrant {
	return nil
}

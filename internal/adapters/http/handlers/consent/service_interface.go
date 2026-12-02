package consent

import (
	"context"

	"github.com/agentic-identity-broker/agentic-identity-broker/internal/domain/consent"
	"github.com/agentic-identity-broker/agentic-identity-broker/internal/domain/id"
	"github.com/agentic-identity-broker/agentic-identity-broker/internal/domain/servicescope"
	"github.com/agentic-identity-broker/agentic-identity-broker/internal/domain/storage"
)

// ConsentService defines the interface that handlers depend on.
type ConsentService interface {
	GetAgentConsentDetail(ctx context.Context, agentID id.AgentID, principal id.Principal) (*consent.AgentConsentDetail, error)
	GrantConsent(ctx context.Context, req *consent.GrantRequest) (*storage.UserGrant, error)
	RevokeConsent(ctx context.Context, principal id.Principal, agentID id.AgentID) error
	RevokeConsentForPrincipal(ctx context.Context, principal id.Principal, agentID id.AgentID) error
	GetAgentDelegations(ctx context.Context, principal id.Principal) ([]consent.AgentDelegation, error)
	GetUserGrants(ctx context.Context, principal id.Principal, agentID id.AgentID) ([]*storage.UserGrant, error)
	IncludedServices(ctx context.Context, grant *storage.UserGrant) (map[id.PermissionSetID][]id.ServiceID, error)
	RequestedServiceCoverage(ctx context.Context, principal id.Principal, agentID id.AgentID, serviceIDs []id.ServiceID) ([]servicescope.Outcome, error)
}

var _ ConsentService = (*consent.Service)(nil)

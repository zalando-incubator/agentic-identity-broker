package app

import (
	"context"

	"github.com/agentic-identity-broker/agentic-identity-broker/internal/domain/id"
	"github.com/agentic-identity-broker/agentic-identity-broker/internal/ports"
)

// agentGrantBindings answers the service-account delete guard from the agent-grant store.
type agentGrantBindings struct {
	repo ports.AgentGrantRepository
}

func (b agentGrantBindings) BindingAgents(ctx context.Context, accountID id.ServiceAccountID) ([]id.AgentID, error) {
	return b.repo.ListAgentsBindingServiceAccount(ctx, accountID)
}

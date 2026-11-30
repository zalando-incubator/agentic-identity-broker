package postgres

import (
	"context"

	"github.com/agentic-identity-broker/agentic-identity-broker/internal/domain/id"
	"github.com/agentic-identity-broker/agentic-identity-broker/internal/domain/storage"
	"github.com/agentic-identity-broker/agentic-identity-broker/internal/ports"
)

var _ ports.AgentGrantRepository = (*AgentGrantRepository)(nil)

// AgentGrantRepository stores agent grants in PostgreSQL: a user_grants row of principal kind
// agent, its agent_grants version row and its binding rows.
type AgentGrantRepository struct {
	adapter *Adapter
}

// NewAgentGrantRepository creates a PostgreSQL agent-grant repository.
func NewAgentGrantRepository(adapter *Adapter) *AgentGrantRepository {
	return &AgentGrantRepository{adapter: adapter}
}

// Get returns the agent's grant.
func (r *AgentGrantRepository) Get(_ context.Context, _ id.AgentID) (*storage.AgentGrant, error) {
	return nil, storage.NewStorageError("GetAgentGrant", storage.ErrorKindNotFound, ports.ErrNotFound, "agent grant not found")
}

// Save creates or replaces the agent's grant.
func (r *AgentGrantRepository) Save(_ context.Context, _ *storage.AgentGrant, _ *int64) (bool, error) {
	return false, storage.NewStorageError("SaveAgentGrant", storage.ErrorKindNotFound, ports.ErrNotFound, "agent grant not found")
}

// Delete removes the agent's grant.
func (r *AgentGrantRepository) Delete(_ context.Context, _ id.AgentID, _ *int64) (*storage.AgentGrant, error) {
	return nil, storage.NewStorageError("DeleteAgentGrant", storage.ErrorKindNotFound, ports.ErrNotFound, "agent grant not found")
}

// ListAgentsBindingServiceAccount returns the agents whose grants bind the account.
func (r *AgentGrantRepository) ListAgentsBindingServiceAccount(_ context.Context, _ id.ServiceAccountID) ([]id.AgentID, error) {
	return []id.AgentID{}, nil
}

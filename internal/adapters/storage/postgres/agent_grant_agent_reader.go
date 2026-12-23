package postgres

import (
	"context"

	"github.com/agentic-identity-broker/agentic-identity-broker/internal/domain/id"
	"github.com/agentic-identity-broker/agentic-identity-broker/internal/domain/storage"
)

// AgentGrantAgentReader reads Agents with their account links, which Agent Grant writes check
// against linked account ceilings.
type AgentGrantAgentReader struct {
	agents *AgentRepository
}

// NewAgentGrantAgentReader creates the Agent reader for Agent Grant writes.
func NewAgentGrantAgentReader(agents *AgentRepository) *AgentGrantAgentReader {
	return &AgentGrantAgentReader{agents: agents}
}

// Get retrieves an Agent by ID with its account links.
func (r *AgentGrantAgentReader) Get(ctx context.Context, agentID id.AgentID) (*storage.Agent, error) {
	return r.withLinks(ctx, func() (*storage.Agent, error) { return r.agents.Get(ctx, agentID) })
}

// GetByCanonicalID retrieves an Agent by canonical ID with its account links.
func (r *AgentGrantAgentReader) GetByCanonicalID(ctx context.Context, canonicalID string) (*storage.Agent, error) {
	return r.withLinks(ctx, func() (*storage.Agent, error) { return r.agents.GetByCanonicalID(ctx, canonicalID) })
}

func (r *AgentGrantAgentReader) withLinks(ctx context.Context, read func() (*storage.Agent, error)) (*storage.Agent, error) {
	agent, err := read()
	if err != nil {
		return nil, err
	}
	if err := r.agents.LoadServiceAccountLinks(ctx, []*storage.Agent{agent}); err != nil {
		return nil, err
	}
	return agent, nil
}

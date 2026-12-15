package postgres

import (
	"context"
	"errors"

	"github.com/agentic-identity-broker/agentic-identity-broker/internal/domain/id"
	"github.com/agentic-identity-broker/agentic-identity-broker/internal/domain/storage"
	"github.com/agentic-identity-broker/agentic-identity-broker/internal/ports"
)

var errAgentGrantRepositoryNotImplemented = errors.New("agent grant persistence is not implemented")

// AgentGrantRepository is an unimplemented agent-kind persistence scaffold.
type AgentGrantRepository struct {
	adapter *Adapter
}

var _ ports.AgentGrantRepository = (*AgentGrantRepository)(nil)
var _ ports.AgentGrantAgentReader = (*AgentRepository)(nil)

func NewAgentGrantRepository(adapter *Adapter) *AgentGrantRepository {
	return &AgentGrantRepository{adapter: adapter}
}

func (*AgentGrantRepository) Get(context.Context, id.AgentID) (*storage.UserGrant, error) {
	return nil, errAgentGrantRepositoryNotImplemented
}

func (*AgentGrantRepository) Save(context.Context, *storage.UserGrant, *storage.GrantRevision) (bool, error) {
	return false, errAgentGrantRepositoryNotImplemented
}

func (*AgentGrantRepository) Delete(context.Context, id.AgentID, *storage.GrantRevision) (*storage.UserGrant, error) {
	return nil, errAgentGrantRepositoryNotImplemented
}

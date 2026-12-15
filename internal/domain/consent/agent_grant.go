package consent

import (
	"context"
	"errors"
	"time"

	"github.com/agentic-identity-broker/agentic-identity-broker/internal/domain/storage"
	"github.com/agentic-identity-broker/agentic-identity-broker/internal/ports"
)

// ErrAgentGrantNotImplemented identifies the unimplemented Agent Grant scaffold.
var ErrAgentGrantNotImplemented = errors.New("agent grant management is not implemented")

// AgentGrantView carries the saved grant and its strong representation validator.
type AgentGrantView struct {
	Grant *storage.UserGrant
	ETag  string
}

// AgentGrantService is the administrative Agent Grant lifecycle scaffold.
type AgentGrantService struct {
	grants ports.AgentGrantRepository
	agents ports.AgentGrantAgentReader
}

func NewAgentGrantService(grants ports.AgentGrantRepository, agents ports.AgentGrantAgentReader) *AgentGrantService {
	return &AgentGrantService{grants: grants, agents: agents}
}

// Get is unimplemented in the entity scaffold.
func (*AgentGrantService) Get(context.Context, string) (*AgentGrantView, error) {
	return nil, ErrAgentGrantNotImplemented
}

// Replace is unimplemented in the entity scaffold.
func (*AgentGrantService) Replace(context.Context, string, []storage.GrantedPermissionSetEntry, *time.Time, *storage.GrantRevision) (*AgentGrantView, bool, error) {
	return nil, false, ErrAgentGrantNotImplemented
}

// Delete is unimplemented in the entity scaffold.
func (*AgentGrantService) Delete(context.Context, string, *storage.GrantRevision) error {
	return ErrAgentGrantNotImplemented
}

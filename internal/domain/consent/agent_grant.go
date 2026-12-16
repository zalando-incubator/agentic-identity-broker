package consent

import (
	"context"
	"errors"
	"log/slog"
	"time"

	"github.com/agentic-identity-broker/agentic-identity-broker/internal/domain/capability"
	"github.com/agentic-identity-broker/agentic-identity-broker/internal/domain/servicescope"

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
	grants       ports.AgentGrantRepository
	agents       ports.AgentGrantAgentReader
	sets         servicescope.PermissionSetLookup
	capabilities capability.Resolver
	ceilings     ports.ServiceAccountCeilingReader
	writeLock    ports.CapabilityModelWriteLock
	now          func() time.Time
	logger       *slog.Logger
}

func NewAgentGrantService(grants ports.AgentGrantRepository, agents ports.AgentGrantAgentReader) *AgentGrantService {
	return &AgentGrantService{grants: grants, agents: agents}
}

// WithDefinitions supplies the current-definition readers and shared write lock.
func (s *AgentGrantService) WithDefinitions(sets servicescope.PermissionSetLookup, capabilities capability.Resolver, ceilings ports.ServiceAccountCeilingReader, lock ports.CapabilityModelWriteLock) *AgentGrantService {
	s.sets, s.capabilities, s.ceilings, s.writeLock = sets, capabilities, ceilings, lock
	return s
}

// WithClock supplies the time source for expiry validation.
func (s *AgentGrantService) WithClock(now func() time.Time) *AgentGrantService {
	s.now = now
	return s
}

// WithLogger supplies the operational audit logger.
func (s *AgentGrantService) WithLogger(logger *slog.Logger) *AgentGrantService {
	s.logger = logger
	return s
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

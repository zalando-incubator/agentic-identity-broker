package consent

import (
	"context"
	"log/slog"
	"time"

	"github.com/agentic-identity-broker/agentic-identity-broker/internal/domain/id"
	"github.com/agentic-identity-broker/agentic-identity-broker/internal/domain/model"
	"github.com/agentic-identity-broker/agentic-identity-broker/internal/domain/storage"
	"github.com/agentic-identity-broker/agentic-identity-broker/internal/ports"
)

// ServiceAccountReader reads a service account of a service. The agent-grant service reads
// only the ceiling; it never reads or decrypts the credential.
type ServiceAccountReader interface {
	Get(ctx context.Context, serviceID id.ServiceID, accountID id.ServiceAccountID) (*model.ServiceAccount, error)
}

// AgentGrantRequest is a write of an agent's agent grant: the optional permission sets to add
// to the agent's mandatory ones, the service-account bindings and an optional expiry.
type AgentGrantRequest struct {
	PermissionSetIDs []id.PermissionSetID
	Bindings         map[id.ServiceID]id.ServiceAccountID
	ValidUntil       *time.Time
}

// AgentGrantOutcome says what a write did.
type AgentGrantOutcome string

const (
	// AgentGrantCreated means no grant existed and one was stored.
	AgentGrantCreated AgentGrantOutcome = "created"
	// AgentGrantReplaced means an existing grant was replaced with different content.
	AgentGrantReplaced AgentGrantOutcome = "replaced"
	// AgentGrantUnchanged means the request equalled the stored grant and nothing was written.
	AgentGrantUnchanged AgentGrantOutcome = "unchanged"
)

// AgentGrantService owns the agent-grant workflow: an administrator's delegation of permission
// sets to an agent for its own use, bound to service accounts.
type AgentGrantService struct {
	agents         ports.AgentRepository
	permissionSets PermissionSetQuerier
	accounts       ServiceAccountReader
	grants         ports.AgentGrantRepository
	now            func() time.Time
	logger         *slog.Logger
}

// NewAgentGrantService creates the agent-grant service.
func NewAgentGrantService(
	agents ports.AgentRepository,
	permissionSets PermissionSetQuerier,
	accounts ServiceAccountReader,
	grants ports.AgentGrantRepository,
	now func() time.Time,
	logger *slog.Logger,
) *AgentGrantService {
	if logger == nil {
		panic("consent.NewAgentGrantService: logger must not be nil")
	}
	return &AgentGrantService{agents: agents, permissionSets: permissionSets, accounts: accounts, grants: grants, now: now, logger: logger}
}

// Get returns the agent's agent grant.
func (s *AgentGrantService) Get(_ context.Context, _ id.AgentID) (*storage.AgentGrant, error) {
	return nil, nil
}

// Put creates or replaces the agent's agent grant.
func (s *AgentGrantService) Put(_ context.Context, _ id.Principal, _ id.AgentID, _ AgentGrantRequest, _ *int64) (*storage.AgentGrant, AgentGrantOutcome, error) {
	return nil, "", nil
}

// Delete removes the agent's agent grant.
func (s *AgentGrantService) Delete(_ context.Context, _ id.Principal, _ id.AgentID, _ *int64) error {
	return nil
}

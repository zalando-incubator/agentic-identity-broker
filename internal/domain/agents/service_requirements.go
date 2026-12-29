package agents

import (
	"context"
	"errors"

	"github.com/agentic-identity-broker/agentic-identity-broker/internal/domain/id"
	"github.com/agentic-identity-broker/agentic-identity-broker/internal/domain/storage"
	"github.com/agentic-identity-broker/agentic-identity-broker/internal/ports"
)

var (
	// ErrServiceRequirementNotFound means that the agent has no requirement for the service.
	ErrServiceRequirementNotFound = errors.New("the agent has no requirement for this service")
	// ErrServiceRequirementExists means that the agent already has a requirement for the service.
	ErrServiceRequirementExists = errors.New("the agent already has a requirement for this service")
)

// ServiceRequirementOutcome is the effect of one targeted change.
type ServiceRequirementOutcome string

const (
	ServiceRequirementAdded     ServiceRequirementOutcome = "added"
	ServiceRequirementReplaced  ServiceRequirementOutcome = "replaced"
	ServiceRequirementUnchanged ServiceRequirementOutcome = "unchanged"
	ServiceRequirementRemoved   ServiceRequirementOutcome = "removed"
)

// ServiceRequirementChange is the result of one targeted change.
type ServiceRequirementChange struct {
	// Requirement is the requirement as stored, or the removed one.
	Requirement storage.ServiceRequirement
	// Requirements is the complete resulting set. It is never nil.
	Requirements []storage.ServiceRequirement
	Outcome      ServiceRequirementOutcome
}

// WithServiceRequirements supplies the locked storage change that the targeted operations use.
func (s *Service) WithServiceRequirements(repository ports.AgentServiceRequirementRepository) *Service {
	s.serviceRequirements = repository
	return s
}

func (s *Service) ListServiceRequirements(ctx context.Context, agentID id.AgentID) ([]storage.ServiceRequirement, error) {
	return nil, errors.New("not implemented")
}

func (s *Service) GetServiceRequirement(ctx context.Context, agentID id.AgentID, serviceID id.ServiceID) (*storage.ServiceRequirement, error) {
	return nil, errors.New("not implemented")
}

func (s *Service) AddServiceRequirement(ctx context.Context, agentID id.AgentID, requirement storage.ServiceRequirement) (*ServiceRequirementChange, error) {
	return nil, errors.New("not implemented")
}

func (s *Service) SetServiceRequirement(ctx context.Context, agentID id.AgentID, requirement storage.ServiceRequirement) (*ServiceRequirementChange, error) {
	return nil, errors.New("not implemented")
}

func (s *Service) RemoveServiceRequirement(ctx context.Context, agentID id.AgentID, serviceID id.ServiceID) (*ServiceRequirementChange, error) {
	return nil, errors.New("not implemented")
}

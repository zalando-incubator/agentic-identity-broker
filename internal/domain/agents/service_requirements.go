package agents

import (
	"context"
	"errors"
	"slices"
	"time"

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

// ListServiceRequirements returns the agent's requirements in their stored order.
func (s *Service) ListServiceRequirements(ctx context.Context, agentID id.AgentID) ([]storage.ServiceRequirement, error) {
	agent, err := s.repo.Get(ctx, agentID)
	if err != nil {
		return nil, err
	}
	return agent.ServiceRequirements, nil
}

// GetServiceRequirement returns the agent's requirement for one service.
func (s *Service) GetServiceRequirement(ctx context.Context, agentID id.AgentID, serviceID id.ServiceID) (*storage.ServiceRequirement, error) {
	requirements, err := s.ListServiceRequirements(ctx, agentID)
	if err != nil {
		return nil, err
	}
	index := requirementIndex(requirements, serviceID)
	if index < 0 {
		return nil, serviceRequirementNotFound("GetServiceRequirement")
	}
	return &requirements[index], nil
}

// AddServiceRequirement adds a requirement in the last position. It fails with
// ErrServiceRequirementExists if the agent has one for the service.
func (s *Service) AddServiceRequirement(ctx context.Context, agentID id.AgentID, requirement storage.ServiceRequirement) (*ServiceRequirementChange, error) {
	const operation = "AddServiceRequirement"
	return s.changeServiceRequirements(ctx, agentID, func(ctx context.Context, current []storage.ServiceRequirement) (*ServiceRequirementChange, error) {
		if requirementIndex(current, requirement.ServiceID) >= 0 {
			return nil, storage.NewStorageError(operation, storage.ErrorKindConflict, ErrServiceRequirementExists, ErrServiceRequirementExists.Error())
		}
		return s.writeServiceRequirement(ctx, operation, current, requirement)
	})
}

// SetServiceRequirement adds the requirement, or replaces the complete requirement for the same
// service in its position. An equal requirement stores nothing.
func (s *Service) SetServiceRequirement(ctx context.Context, agentID id.AgentID, requirement storage.ServiceRequirement) (*ServiceRequirementChange, error) {
	return s.changeServiceRequirements(ctx, agentID, func(ctx context.Context, current []storage.ServiceRequirement) (*ServiceRequirementChange, error) {
		return s.writeServiceRequirement(ctx, "SetServiceRequirement", current, requirement)
	})
}

// RemoveServiceRequirement removes the agent's requirement for one service. The scopes of the
// removed requirement are not checked, so an outdated one can be removed.
func (s *Service) RemoveServiceRequirement(ctx context.Context, agentID id.AgentID, serviceID id.ServiceID) (*ServiceRequirementChange, error) {
	return s.changeServiceRequirements(ctx, agentID, func(_ context.Context, current []storage.ServiceRequirement) (*ServiceRequirementChange, error) {
		index := requirementIndex(current, serviceID)
		if index < 0 {
			return nil, serviceRequirementNotFound("RemoveServiceRequirement")
		}
		return &ServiceRequirementChange{
			Requirement:  current[index],
			Requirements: slices.Delete(slices.Clone(current), index, index+1),
			Outcome:      ServiceRequirementRemoved,
		}, nil
	})
}

// changeServiceRequirements runs one targeted change under the capability-model write lock and
// then the lock of the agent. decide applies the rules of the single requirement. The rules of the
// complete resulting set are those of a full replacement.
func (s *Service) changeServiceRequirements(ctx context.Context, agentID id.AgentID,
	decide func(context.Context, []storage.ServiceRequirement) (*ServiceRequirementChange, error)) (*ServiceRequirementChange, error) {
	var change *ServiceRequirementChange
	err := ports.WithCapabilityModelWriteLock(ctx, s.writeLock, func(ctx context.Context) error {
		var previous, updated *storage.Agent
		err := s.serviceRequirements.WithLockedServiceRequirements(ctx, agentID, func(ctx context.Context, current *storage.Agent) (*storage.ServiceRequirementsWrite, error) {
			var err error
			if change, err = decide(ctx, current.ServiceRequirements); err != nil || change.Outcome == ServiceRequirementUnchanged {
				return nil, err
			}
			candidate := current.Copy()
			candidate.ServiceRequirements = change.Requirements
			candidate.UpdatedAt = time.Now().UTC()
			if err := s.validatePermissionSetCapabilities(ctx, candidate); err != nil {
				return nil, err
			}
			previous, updated = current, candidate
			write := &storage.ServiceRequirementsWrite{Requirements: candidate.ServiceRequirements, UpdatedAt: candidate.UpdatedAt}
			if change.Outcome != ServiceRequirementRemoved {
				write.Written = &change.Requirement.ServiceID
			}
			return write, nil
		})
		if err != nil {
			return err
		}
		if updated != nil {
			s.auditUpdate(ctx, previous, updated)
		}
		return nil
	})
	if err != nil {
		return nil, err
	}
	return change, nil
}

// writeServiceRequirement checks only the written requirement, so an outdated requirement for
// another service does not block the change
// (adrs/20261229-094902-agent-service-requirement-subresource.md).
func (s *Service) writeServiceRequirement(ctx context.Context, operation string, current []storage.ServiceRequirement, requirement storage.ServiceRequirement) (*ServiceRequirementChange, error) {
	if err := requirement.Validate(); err != nil {
		return nil, storage.NewStorageError(operation, storage.ErrorKindValidation, err, err.Error())
	}
	if err := s.providerService.ValidateServiceRequirement(ctx, requirement); err != nil {
		return nil, err
	}
	requirement.RequiredScopes = append([]string{}, requirement.RequiredScopes...)

	index := requirementIndex(current, requirement.ServiceID)
	if index < 0 {
		return &ServiceRequirementChange{
			Requirement:  requirement,
			Requirements: slices.Concat(current, []storage.ServiceRequirement{requirement}),
			Outcome:      ServiceRequirementAdded,
		}, nil
	}
	if current[index].Equal(requirement) {
		return &ServiceRequirementChange{Requirement: current[index], Requirements: current, Outcome: ServiceRequirementUnchanged}, nil
	}
	requirements := slices.Clone(current)
	requirements[index] = requirement
	return &ServiceRequirementChange{Requirement: requirement, Requirements: requirements, Outcome: ServiceRequirementReplaced}, nil
}

func requirementIndex(requirements []storage.ServiceRequirement, serviceID id.ServiceID) int {
	return slices.IndexFunc(requirements, func(requirement storage.ServiceRequirement) bool { return requirement.ServiceID == serviceID })
}

func serviceRequirementNotFound(operation string) error {
	return storage.NewStorageError(operation, storage.ErrorKindNotFound, ErrServiceRequirementNotFound, ErrServiceRequirementNotFound.Error())
}

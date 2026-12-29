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
	// ErrServiceReferenceMismatch means that a requirement names another service than its address.
	ErrServiceReferenceMismatch = errors.New("service_id must name the service in the path")
)

// ServiceRequirementError is a failed change of an agent that exists.
type ServiceRequirementError struct {
	AgentID id.AgentID
	Err     error
}

func (e *ServiceRequirementError) Error() string { return e.Err.Error() }

func (e *ServiceRequirementError) Unwrap() error { return e.Err }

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
	AgentID id.AgentID
	// Requirement is the requirement as stored, or the removed one.
	Requirement storage.ServiceRequirement
	// Requirements is the complete resulting set. It is never nil.
	Requirements []storage.ServiceRequirement
	Outcome      ServiceRequirementOutcome
}

// WithServiceRequirements supplies the storage that the operations on single requirements use.
func (s *Service) WithServiceRequirements(repository ports.AgentServiceRequirementRepository) *Service {
	s.serviceRequirements = repository
	return s
}

// ListServiceRequirements returns the agent's requirements in their stored order.
func (s *Service) ListServiceRequirements(ctx context.Context, agentRef string) ([]storage.ServiceRequirement, error) {
	agentID, err := s.resolveExistingID(ctx, agentRef)
	if err != nil {
		return nil, err
	}
	return s.storedServiceRequirements(ctx, agentID)
}

func (s *Service) storedServiceRequirements(ctx context.Context, agentID id.AgentID) ([]storage.ServiceRequirement, error) {
	agent, err := s.serviceRequirements.GetWithStoredRequirements(ctx, agentID)
	if err != nil {
		return nil, err
	}
	return agent.ServiceRequirements, nil
}

// GetServiceRequirement returns the agent's requirement for one service.
func (s *Service) GetServiceRequirement(ctx context.Context, agentRef, serviceRef string) (*storage.ServiceRequirement, error) {
	agentID, err := s.resolveExistingID(ctx, agentRef)
	if err != nil {
		return nil, err
	}
	serviceID, err := s.providerService.ResolveExistingServiceID(ctx, serviceRef)
	if err != nil {
		return nil, err
	}
	requirements, err := s.storedServiceRequirements(ctx, agentID)
	if err != nil {
		return nil, err
	}
	index := requirementIndex(requirements, serviceID)
	if index < 0 {
		return nil, serviceRequirementNotFound("GetServiceRequirement")
	}
	return &requirements[index], nil
}

// AddServiceRequirement adds a requirement for the referenced service in the last position. It
// fails with ErrServiceRequirementExists if the agent has one.
func (s *Service) AddServiceRequirement(ctx context.Context, agentRef, serviceRef string, requirement storage.ServiceRequirement) (*ServiceRequirementChange, error) {
	const operation = "AddServiceRequirement"
	return s.changeServiceRequirements(ctx, agentRef, serviceRef, nil, func(ctx context.Context, serviceID id.ServiceID, current []storage.ServiceRequirement) (*ServiceRequirementChange, error) {
		if requirementIndex(current, serviceID) >= 0 {
			return nil, storage.NewStorageError(operation, storage.ErrorKindConflict, ErrServiceRequirementExists, ErrServiceRequirementExists.Error())
		}
		requirement.ServiceID = serviceID
		return s.writeServiceRequirement(ctx, operation, current, requirement)
	})
}

// SetServiceRequirement adds the requirement, or replaces the complete requirement for the same
// service in its position. An equal requirement stores nothing. bodyServiceRef is the reference
// that the requirement itself has, if any. It fails with ErrServiceReferenceMismatch unless it names
// the service of serviceRef.
func (s *Service) SetServiceRequirement(ctx context.Context, agentRef, serviceRef string, bodyServiceRef *string, requirement storage.ServiceRequirement) (*ServiceRequirementChange, error) {
	return s.changeServiceRequirements(ctx, agentRef, serviceRef, bodyServiceRef, func(ctx context.Context, serviceID id.ServiceID, current []storage.ServiceRequirement) (*ServiceRequirementChange, error) {
		requirement.ServiceID = serviceID
		return s.writeServiceRequirement(ctx, "SetServiceRequirement", current, requirement)
	})
}

// RemoveServiceRequirement removes the agent's requirement for one service. The scopes of the
// removed requirement are not checked, so an outdated one can be removed.
func (s *Service) RemoveServiceRequirement(ctx context.Context, agentRef, serviceRef string) (*ServiceRequirementChange, error) {
	return s.changeServiceRequirements(ctx, agentRef, serviceRef, nil, func(_ context.Context, serviceID id.ServiceID, current []storage.ServiceRequirement) (*ServiceRequirementChange, error) {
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

// resolveExistingID resolves a reference to an agent that exists. ResolveID accepts any UUID.
func (s *Service) resolveExistingID(ctx context.Context, reference string) (id.AgentID, error) {
	agentID, err := id.ParseAgentID(reference)
	if err != nil {
		return s.ResolveID(ctx, reference)
	}
	if agentID.IsZero() {
		return id.AgentID{}, storage.NewStorageError("ResolveExistingID", storage.ErrorKindNotFound, ports.ErrNotFound, "agent not found")
	}
	if _, err := s.repo.Get(ctx, agentID); err != nil {
		return id.AgentID{}, err
	}
	return agentID, nil
}

// decideServiceRequirement applies the rules of the single requirement to the current set.
type decideServiceRequirement = func(ctx context.Context, serviceID id.ServiceID, current []storage.ServiceRequirement) (*ServiceRequirementChange, error)

// changeServiceRequirements resolves the agent before a service, so that a missing agent is
// reported first, and then runs the change. Once the agent is resolved, an error is a
// ServiceRequirementError.
func (s *Service) changeServiceRequirements(ctx context.Context, agentRef, serviceRef string, bodyServiceRef *string, decide decideServiceRequirement) (*ServiceRequirementChange, error) {
	agentID, err := s.resolveExistingID(ctx, agentRef)
	if err != nil {
		return nil, err
	}
	serviceID, err := s.requirementTarget(ctx, serviceRef, bodyServiceRef)
	if err != nil {
		return nil, &ServiceRequirementError{AgentID: agentID, Err: err}
	}
	change, err := s.runServiceRequirementChange(ctx, agentID, serviceID, decide)
	if err != nil {
		return nil, &ServiceRequirementError{AgentID: agentID, Err: err}
	}
	change.AgentID = agentID
	return change, nil
}

func (s *Service) requirementTarget(ctx context.Context, serviceRef string, bodyServiceRef *string) (id.ServiceID, error) {
	serviceID, err := s.providerService.ResolveExistingServiceID(ctx, serviceRef)
	if err != nil || bodyServiceRef == nil {
		return serviceID, err
	}
	named, err := s.providerService.ResolveExistingServiceID(ctx, *bodyServiceRef)
	if errors.Is(err, ports.ErrRequiredServiceNotFound) || err == nil && named != serviceID {
		return id.ServiceID{}, storage.NewStorageError("SetServiceRequirement", storage.ErrorKindValidation, ErrServiceReferenceMismatch, ErrServiceReferenceMismatch.Error())
	}
	return serviceID, err
}

// runServiceRequirementChange runs one targeted change under the capability-model write lock and
// then the lock of the agent. The rules of the complete resulting set are those of a full
// replacement.
func (s *Service) runServiceRequirementChange(ctx context.Context, agentID id.AgentID, serviceID id.ServiceID, decide decideServiceRequirement) (*ServiceRequirementChange, error) {
	var change *ServiceRequirementChange
	err := ports.WithCapabilityModelWriteLock(ctx, s.writeLock, func(ctx context.Context) error {
		var previous, updated *storage.Agent
		err := s.serviceRequirements.WithLockedServiceRequirements(ctx, agentID, func(ctx context.Context, current *storage.Agent) (*storage.ServiceRequirementsWrite, error) {
			var err error
			if change, err = decide(ctx, serviceID, current.ServiceRequirements); err != nil || change.Outcome == ServiceRequirementUnchanged {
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

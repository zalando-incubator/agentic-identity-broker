package consent

import (
	"context"
	"errors"
	"fmt"
	"strings"

	"github.com/agentic-identity-broker/agentic-identity-broker/internal/domain/id"
	"github.com/agentic-identity-broker/agentic-identity-broker/internal/domain/servicescope"
	"github.com/agentic-identity-broker/agentic-identity-broker/internal/domain/storage"
	"github.com/agentic-identity-broker/agentic-identity-broker/internal/ports"
)

// ErrRequestedServiceNotSatisfied rejects a grant submission that leaves a requested service
// unselected, without required-scope coverage or without a usable session.
var ErrRequestedServiceNotSatisfied = errors.New("requested service not satisfied")

// WithRequestedServices enables requested-service coverage in consent detail and enforcement
// on grant submission (ADR 20261106-141214-virtual-service-scopes).
func (s *Service) WithRequestedServices(resolver *servicescope.Resolver, evaluator *servicescope.Evaluator) *Service {
	s.requestedServices = resolver
	s.serviceEvaluator = evaluator
	return s
}

// RequestedServiceStatus is one requested service's coverage with the service's display name
// and icon, so consent can name and offer Login for a service the agent does not list as a
// requirement.
type RequestedServiceStatus struct {
	servicescope.Outcome
	DisplayName string
	IconSVG     *string
}

// RequestedServiceCoverage evaluates server-derived requested services against the
// principal's current grant. Baseline and candidate usability share one verified snapshot per
// service and never expose raw permission-set scopes.
func (s *Service) RequestedServiceCoverage(ctx context.Context, principal id.Principal, agentID id.AgentID, serviceIDs []id.ServiceID) ([]RequestedServiceStatus, error) {
	if len(serviceIDs) == 0 || s.serviceEvaluator == nil || s.requestedServices == nil {
		return []RequestedServiceStatus{}, nil
	}
	agent, err := s.agentRepo.Get(ctx, agentID)
	if err != nil {
		if errors.Is(err, ports.ErrNotFound) {
			return nil, fmt.Errorf("%w: agent_id=%s", ErrAgentNotFound, agentID)
		}
		return nil, fmt.Errorf("failed to get agent: %w", err)
	}
	var selection []storage.GrantedPermissionSetEntry
	grant, err := s.grantQueries.FindByPrincipalAndAgent(ctx, principal, agentID)
	if err != nil && !errors.Is(err, ports.ErrNotFound) {
		return nil, fmt.Errorf("failed to find existing grant: %w", err)
	}
	if grant != nil {
		selection = grant.GrantedPermissionSets
	}
	outcomes, err := s.serviceEvaluator.Evaluate(ctx, principal, agent, selection, serviceIDs)
	if err != nil {
		return nil, err
	}
	statuses := make([]RequestedServiceStatus, len(outcomes))
	for i, outcome := range outcomes {
		service, err := s.requestedServices.Service(ctx, outcome.ServiceID)
		if err != nil {
			return nil, fmt.Errorf("failed to load requested service: %w", err)
		}
		statuses[i] = RequestedServiceStatus{Outcome: outcome, DisplayName: service.DisplayName, IconSVG: service.IconSVG}
	}
	return statuses, nil
}

// validateRequestedServices rechecks the sealed bindings and evaluates the submitted selection
// afresh before any grant is written.
func (s *Service) validateRequestedServices(ctx context.Context, req *GrantRequest, prepared *preparedGrant) error {
	if len(req.RequestedServiceIDs) == 0 {
		return nil
	}
	if s.serviceEvaluator == nil || s.requestedServices == nil {
		s.logRequestedServicesRejected(ctx, req, serviceIDStrings(req.RequestedServiceIDs), submissionUnevaluable)
		return fmt.Errorf("%w: requested services cannot be evaluated", ErrRequestedServiceNotSatisfied)
	}
	if len(req.ServiceScopeBindings) > 0 {
		if _, err := s.requestedServices.ResolveBindings(ctx, req.ServiceScopeBindings, prepared.agent); err != nil {
			if servicescope.IsPermissionFailure(err) {
				return s.rejectRequestedServices(ctx, req, req.RequestedServiceIDs, submissionBindingMismatch)
			}
			return fmt.Errorf("failed to resolve requested services: %w", err)
		}
	}
	var outcomes []servicescope.Outcome
	if s.currentCapabilities != nil {
		outcomes = s.serviceEvaluator.EvaluateResolved(ctx, req.Principal, prepared.agent, prepared.granted, req.RequestedServiceIDs, prepared.sets, prepared.defs)
	} else {
		var err error
		outcomes, err = s.serviceEvaluator.Evaluate(ctx, req.Principal, prepared.agent, prepared.granted, req.RequestedServiceIDs)
		if err != nil {
			return fmt.Errorf("failed to evaluate requested services: %w", err)
		}
	}
	var unsatisfied []id.ServiceID
	for _, outcome := range outcomes {
		if !outcome.Satisfied {
			unsatisfied = append(unsatisfied, outcome.ServiceID)
		}
	}
	if len(unsatisfied) == 0 {
		return nil
	}
	return s.rejectRequestedServices(ctx, req, unsatisfied, submissionUnsatisfied)
}

type submissionReason string

const (
	submissionBindingMismatch submissionReason = "binding_mismatch"
	submissionUnsatisfied     submissionReason = "unsatisfied"
	submissionUnevaluable     submissionReason = "unevaluable"
)

func (s *Service) rejectRequestedServices(ctx context.Context, req *GrantRequest, serviceIDs []id.ServiceID, reason submissionReason) error {
	ids := serviceIDStrings(serviceIDs)
	s.logRequestedServicesRejected(ctx, req, ids, reason)
	return fmt.Errorf("%w: requested services must be selected, cover required scopes and have a usable session: %s",
		ErrRequestedServiceNotSatisfied, strings.Join(ids, ", "))
}

func (s *Service) logRequestedServicesRejected(ctx context.Context, req *GrantRequest, serviceIDs []string, reason submissionReason) {
	s.logger.WarnContext(ctx, "requested service submission rejected", "event", "consent.requested_service.submission_rejected",
		"principal", req.Principal, "agent_id", req.AgentID, "service_ids", serviceIDs, "reason", reason)
}

func serviceIDStrings(serviceIDs []id.ServiceID) []string {
	ids := make([]string, len(serviceIDs))
	for i, serviceID := range serviceIDs {
		ids[i] = serviceID.String()
	}
	return ids
}

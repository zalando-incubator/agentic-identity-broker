package consent

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"slices"
	"strings"
	"time"

	"github.com/agentic-identity-broker/agentic-identity-broker/internal/domain/capability"
	"github.com/agentic-identity-broker/agentic-identity-broker/internal/domain/id"
	"github.com/agentic-identity-broker/agentic-identity-broker/internal/domain/model"
	"github.com/agentic-identity-broker/agentic-identity-broker/internal/domain/security"
	"github.com/agentic-identity-broker/agentic-identity-broker/internal/domain/servicescope"

	"github.com/agentic-identity-broker/agentic-identity-broker/internal/domain/storage"
	"github.com/agentic-identity-broker/agentic-identity-broker/internal/ports"
)

// AgentGrantView carries the saved grant and its storage revision.
type AgentGrantView struct {
	Grant    *storage.UserGrant
	Revision storage.GrantRevision
}

// AgentGrantService manages administrative Agent Grants independently of human consent.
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

func NewAgentGrantService(grants ports.AgentGrantRepository, agents ports.AgentGrantAgentReader, logger *slog.Logger) *AgentGrantService {
	return &AgentGrantService{grants: grants, agents: agents, now: time.Now, logger: logger}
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

// Get returns the saved selection, including expired grants.
func (s *AgentGrantService) Get(ctx context.Context, reference string) (*AgentGrantView, error) {
	agent, err := s.resolveAgent(ctx, reference)
	if err != nil {
		return nil, err
	}
	grant, err := s.grants.Get(ctx, agent.ID)
	if errors.Is(err, ports.ErrNotFound) {
		return nil, ErrGrantNotFound
	}
	if err != nil {
		return nil, err
	}
	return agentGrantView(grant), nil
}

// Replace validates fresh definitions and saves against the observed incarnation and version.
func (s *AgentGrantService) Replace(ctx context.Context, reference string, requested []storage.GrantedPermissionSetEntry, expiry *time.Time, expected *storage.GrantRevision) (*AgentGrantView, bool, error) {
	agent, err := s.resolveAgent(ctx, reference)
	if err != nil {
		return nil, false, err
	}
	if expiry != nil {
		normalized := expiry.Truncate(time.Microsecond)
		expiry = &normalized
	}
	for range 3 {
		var saved, previous *storage.UserGrant
		var created, changed bool
		err = s.writeLock.WithLock(ctx, func(ctx context.Context) error {
			current, readErr := s.agents.Get(ctx, agent.ID)
			if errors.Is(readErr, ports.ErrNotFound) || (readErr == nil && current == nil) {
				return ErrAgentNotFound
			}
			if readErr != nil {
				return readErr
			}
			selection, validationErr := s.validateSelection(ctx, current, requested, expiry)
			if validationErr != nil {
				return validationErr
			}
			previous, readErr = s.grants.Get(ctx, agent.ID)
			if readErr != nil && !errors.Is(readErr, ports.ErrNotFound) {
				return readErr
			}
			if errors.Is(readErr, ports.ErrNotFound) {
				previous = nil
			}
			var revision *storage.GrantRevision
			if previous != nil {
				revision = &storage.GrantRevision{GrantID: previous.ID, Version: previous.Version}
			}
			if expected != nil && (revision == nil || *expected != *revision) {
				return ports.ErrAgentGrantVersionMismatch
			}
			if previous != nil && validUntilMatches(previous.ValidUntil, expiry) && agentGrantMembershipEqual(previous.GrantedPermissionSets, selection) {
				saved = previous
				return nil
			}
			saved = (&storage.UserGrant{PrincipalKind: id.PrincipalKindAgent, Principal: id.NewPrincipal(agent.ID.String()), AgentID: agent.ID, GrantedPermissionSets: selection, ValidUntil: expiry}).Copy()
			created, readErr = s.grants.Save(ctx, saved, revision)
			changed = readErr == nil
			return readErr
		})
		if errors.Is(err, ports.ErrAgentGrantVersionMismatch) && expected == nil {
			continue
		}
		if err != nil {
			rejected := new(AgentGrantWriteError)
			rejected.AgentID, rejected.Err = agent.ID, err
			return nil, false, rejected
		}
		if changed {
			if created {
				s.auditGrant(ctx, saved, nil, "created")
			} else {
				s.auditGrant(ctx, saved, previous, "updated")
			}
		}
		return agentGrantView(saved), created, nil
	}
	rejected := new(AgentGrantWriteError)
	rejected.AgentID, rejected.Err = agent.ID, ports.ErrAgentGrantVersionMismatch
	return nil, false, rejected
}

// Delete atomically removes the matching grant without taking the definition write lock.
func (s *AgentGrantService) Delete(ctx context.Context, reference string, expected *storage.GrantRevision) error {
	agent, err := s.resolveAgent(ctx, reference)
	if err != nil {
		return err
	}
	deleted, err := s.grants.Delete(ctx, agent.ID, expected)
	if errors.Is(err, ports.ErrNotFound) {
		return ErrGrantNotFound
	}
	if err != nil {
		rejected := new(AgentGrantWriteError)
		rejected.AgentID, rejected.Err = agent.ID, err
		return rejected
	}
	s.auditGrant(ctx, deleted, nil, "revoked")
	return nil
}

func (s *AgentGrantService) resolveAgent(ctx context.Context, reference string) (*storage.Agent, error) {
	var agent *storage.Agent
	var err error
	if agentID, parseErr := id.ParseAgentID(reference); parseErr == nil {
		agent, err = s.agents.Get(ctx, agentID)
	} else {
		agent, err = s.agents.GetByCanonicalID(ctx, reference)
	}
	if errors.Is(err, ports.ErrNotFound) || (err == nil && agent == nil) {
		return nil, ErrAgentNotFound
	}
	return agent, err
}

func (s *AgentGrantService) validateSelection(ctx context.Context, agent *storage.Agent, requested []storage.GrantedPermissionSetEntry, expiry *time.Time) ([]storage.GrantedPermissionSetEntry, error) {
	setIDs := make([]id.PermissionSetID, 0, len(agent.PermissionSets))
	for _, entry := range agent.PermissionSets {
		setIDs = append(setIDs, entry.PermissionSetID)
	}
	sets, err := s.sets.GetByIDs(ctx, setIDs)
	if err != nil {
		return nil, err
	}
	byID := make(map[id.PermissionSetID]*storage.PermissionSet, len(sets))
	for _, set := range sets {
		byID[set.ID] = set
	}
	for _, setID := range setIDs {
		if byID[setID] == nil {
			return nil, agentGrantValidationError(string(AgentGrantUnknownReference), fmt.Sprintf("permission set %s does not exist", setID))
		}
	}
	capabilityIDs := capability.ReferencedIDs(sets, nil)
	defs, err := capability.Resolve(ctx, s.capabilities, capabilityIDs)
	if err != nil {
		return nil, err
	}
	for _, capabilityID := range capabilityIDs {
		if _, present := defs[capabilityID]; !present {
			return nil, agentGrantValidationError(string(AgentGrantUnknownReference), fmt.Sprintf("capability %s does not exist", capabilityID))
		}
	}
	ceilings, err := s.linkedCeilings(ctx, agent)
	if err != nil {
		return nil, err
	}
	if expiry != nil && !expiry.After(s.now()) {
		return nil, agentGrantValidationError(string(AgentGrantInvalidExpiry), "valid_until must be in the future")
	}
	seen := make(map[id.PermissionSetID]bool, len(requested))
	for _, entry := range requested {
		if seen[entry.PermissionSetID] {
			return nil, agentGrantValidationError(string(AgentGrantDuplicateReference), fmt.Sprintf("duplicate permission set %s", entry.PermissionSetID))
		}
		seen[entry.PermissionSetID] = true
		seenCapabilities := make(map[id.CapabilityID]bool, len(entry.GrantedCapabilityIDs))
		for _, capabilityID := range entry.GrantedCapabilityIDs {
			if seenCapabilities[capabilityID] {
				return nil, agentGrantValidationError(string(AgentGrantDuplicateReference), fmt.Sprintf("duplicate capability %s in permission set %s", capabilityID, entry.PermissionSetID))
			}
			seenCapabilities[capabilityID] = true
		}
	}
	selectedIDs := make([]id.PermissionSetID, 0, len(requested))
	for _, entry := range requested {
		selectedIDs = append(selectedIDs, entry.PermissionSetID)
	}
	if undeclared := capability.UndeclaredSets(agent.PermissionSets, selectedIDs); len(undeclared) > 0 {
		return nil, agentGrantValidationError(string(AgentGrantUndeclaredPermissionSet), fmt.Sprintf("permission set %s is not declared by the agent", undeclared[0]))
	}
	selection, err := capability.AgentGrantSelection(agent, byID, defs, requested)
	if err != nil {
		var invalid *capability.SelectionError
		if errors.As(err, &invalid) {
			if invalid.CapabilityID != (id.CapabilityID{}) {
				return nil, agentGrantValidationError(string(AgentGrantIneligibleCapability), fmt.Sprintf("capability %s is not effective for the agent in permission set %s", invalid.CapabilityID, invalid.PermissionSetID))
			}
			return nil, agentGrantValidationError(string(AgentGrantEmptyPermissionSet), fmt.Sprintf("select at least one capability for permission set %s", invalid.PermissionSetID))
		}
		return nil, err
	}
	selected := make(map[id.PermissionSetID][]id.CapabilityID, len(selection))
	for _, entry := range selection {
		selected[entry.PermissionSetID] = entry.GrantedCapabilityIDs
	}
	var granted []capability.EffectiveCapability
	for _, entry := range agent.PermissionSets {
		ids, present := selected[entry.PermissionSetID]
		if !present {
			continue
		}
		for _, candidate := range capability.EffectiveForAgent(agent, byID[entry.PermissionSetID], entry, defs) {
			if slices.Contains(ids, candidate.CapabilityID) {
				granted = append(granted, candidate)
			}
		}
	}
	view := capability.ServiceView(granted, defs)
	slices.SortFunc(view, func(a, b capability.ServiceRequirement) int {
		return strings.Compare(a.ServiceID.String(), b.ServiceID.String())
	})
	for _, service := range view {
		if _, linked := agent.ServiceAccountLinks[service.ServiceID]; !linked && service.RequirementType.IsMandatory() {
			return nil, agentGrantValidationError(string(AgentGrantMissingAccountLink), fmt.Sprintf("mandatory capability requires an account link for service %s", service.ServiceID))
		}
	}
	for _, service := range view {
		account, linked := ceilings[service.ServiceID]
		if !linked {
			continue
		}
		missing, containmentErr := account.CeilingContains(service.Scopes)
		if containmentErr != nil {
			return nil, agentGrantValidationError(string(AgentGrantUnsupportedAccountKind), fmt.Sprintf("linked service account for service %s has an unsupported kind", service.ServiceID))
		}
		if len(missing) > 0 {
			return nil, agentGrantValidationError(string(AgentGrantCeilingExceeded), fmt.Sprintf("granted scopes exceed account ceiling for service %s", service.ServiceID))
		}
	}
	return selection, nil
}

func (s *AgentGrantService) linkedCeilings(ctx context.Context, agent *storage.Agent) (map[id.ServiceID]model.ServiceAccount, error) {
	links := agent.ServiceAccountLinks
	rows, err := s.ceilings.GetCeilings(ctx, links)
	if err != nil {
		return nil, err
	}
	ceilings := make(map[id.ServiceID]model.ServiceAccount, len(rows))
	invalid := make(map[id.ServiceID]bool)
	for _, row := range rows {
		accountID, linked := links[row.ServiceID]
		_, duplicate := ceilings[row.ServiceID]
		if !linked || accountID != row.ID || duplicate {
			invalid[row.ServiceID] = true
		}
		ceilings[row.ServiceID] = row
	}
	for serviceID := range links {
		if _, present := ceilings[serviceID]; !present {
			invalid[serviceID] = true
		}
	}
	var invalidIDs []id.ServiceID
	for serviceID := range invalid {
		invalidIDs = append(invalidIDs, serviceID)
	}
	sortServiceIDs := func(ids []id.ServiceID) {
		slices.SortFunc(ids, func(a, b id.ServiceID) int { return strings.Compare(a.String(), b.String()) })
	}
	sortServiceIDs(invalidIDs)
	if len(invalidIDs) > 0 {
		return nil, agentGrantValidationError(string(AgentGrantUnknownReference), fmt.Sprintf("linked service account for service %s does not match the current link", invalidIDs[0]))
	}
	serviceIDs := make([]id.ServiceID, 0, len(ceilings))
	for serviceID := range ceilings {
		serviceIDs = append(serviceIDs, serviceID)
	}
	sortServiceIDs(serviceIDs)
	for _, serviceID := range serviceIDs {
		if err := model.ValidateServiceAccountKind(ceilings[serviceID].Kind); err != nil {
			return nil, agentGrantValidationError(string(AgentGrantUnsupportedAccountKind), fmt.Sprintf("linked service account for service %s has an unsupported kind", serviceID))
		}
	}
	return ceilings, nil
}

func agentGrantValidationError(reason, message string) error {
	err := new(AgentGrantValidationError)
	err.Reason, err.Message = AgentGrantRejectionReason(reason), message
	return err
}

func agentGrantView(grant *storage.UserGrant) *AgentGrantView {
	view := new(AgentGrantView)
	view.Grant = grant.Copy()
	view.Revision = storage.GrantRevision{GrantID: grant.ID, Version: grant.Version}
	return view
}

func agentGrantMembershipEqual(left, right []storage.GrantedPermissionSetEntry) bool {
	if len(left) != len(right) {
		return false
	}
	byID := make(map[id.PermissionSetID][]id.CapabilityID, len(left))
	for _, entry := range left {
		byID[entry.PermissionSetID] = entry.GrantedCapabilityIDs
	}
	for _, entry := range right {
		ids, present := byID[entry.PermissionSetID]
		if !present || len(ids) != len(entry.GrantedCapabilityIDs) {
			return false
		}
		for _, capabilityID := range entry.GrantedCapabilityIDs {
			if !slices.Contains(ids, capabilityID) {
				return false
			}
		}
	}
	return true
}

func (s *AgentGrantService) auditGrant(ctx context.Context, grant, previous *storage.UserGrant, operation string) {
	sc, _ := security.FromContext(ctx)
	fields := []any{
		"event", "consent.agent_grant." + operation,
		"operator_principal", sc.Actor,
		"agent_id", grant.AgentID,
		"grant_id", grant.ID,
		"granted_permission_sets", grant.Copy().GrantedPermissionSets,
		"version", grant.Version,
	}
	if grant.ValidUntil != nil {
		fields = append(fields, "valid_until", grantAuditValidUntil(grant.ValidUntil))
	}
	if previous != nil {
		fields = append(fields, "previous_observed_granted_permission_sets", previous.Copy().GrantedPermissionSets,
			"previous_observed_valid_until", grantAuditValidUntil(previous.ValidUntil))
	}
	switch operation {
	case "created":
		s.logger.InfoContext(ctx, "agent grant created", fields...)
	case "updated":
		s.logger.InfoContext(ctx, "agent grant updated", fields...)
	case "revoked":
		s.logger.InfoContext(ctx, "agent grant revoked", fields...)
	}
}

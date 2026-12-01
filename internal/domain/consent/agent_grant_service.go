package consent

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"maps"
	"slices"
	"strings"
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

var (
	// ErrAgentGrantAgentNotFound means the agent does not exist (404 agent not found).
	ErrAgentGrantAgentNotFound = errors.New("agent not found")
	// ErrAgentGrantNotFound means the agent has no agent grant (404 agent grant not found).
	ErrAgentGrantNotFound = errors.New("agent grant not found")
	// ErrAgentGrantInvalid classifies every AgentGrantValidationError (400 validation failed).
	ErrAgentGrantInvalid = errors.New("agent grant is invalid")
	// ErrAgentGrantPreconditionFailed means an If-Match did not equal the current version, the
	// agent had no grant while one was supplied, or three successive attempts lost a race (412).
	ErrAgentGrantPreconditionFailed = errors.New("agent grant was changed or removed")
)

// AgentGrantValidationError is a refused write; Message is the text the API returns.
type AgentGrantValidationError struct {
	Message string
}

func (e *AgentGrantValidationError) Error() string { return e.Message }

// Is lets errors.Is(err, ErrAgentGrantInvalid) classify the error.
func (e *AgentGrantValidationError) Is(target error) bool { return target == ErrAgentGrantInvalid }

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

// maxAgentGrantAttempts bounds the re-reads of a request without If-Match that loses races with
// concurrent writers.
const maxAgentGrantAttempts = 3

const (
	agentGrantOperationPut    = "put"
	agentGrantOperationDelete = "delete"
)

// Get returns the agent's agent grant, expired or not.
func (s *AgentGrantService) Get(ctx context.Context, agentID id.AgentID) (*storage.AgentGrant, error) {
	if _, err := s.agent(ctx, agentID); err != nil {
		return nil, err
	}
	grant, err := s.grants.Get(ctx, agentID)
	if ports.IsNotFoundErr(err) {
		return nil, ErrAgentGrantNotFound
	}
	if err != nil {
		return nil, fmt.Errorf("read agent grant: %w", err)
	}
	return grant, nil
}

// Put creates or replaces the agent's agent grant whole. The agent's mandatory permission sets
// are always granted; each granted set covers its services within the agent's service
// requirements; every binding names an account of a covered service; every effectively
// mandatory covered service is bound; and the effective scopes on each bound service lie within
// the account's ceiling. A request error is reported before a failed precondition. Without
// expectedVersion a write that loses a race is re-read and applied again, up to three attempts.
func (s *AgentGrantService) Put(ctx context.Context, operator id.Principal, agentID id.AgentID, req AgentGrantRequest, expectedVersion *int64) (*storage.AgentGrant, AgentGrantOutcome, error) {
	for attempt := 1; ; attempt++ {
		agent, err := s.agent(ctx, agentID)
		if err != nil {
			return nil, "", err
		}
		stored, err := s.grants.Get(ctx, agentID)
		if err != nil && !ports.IsNotFoundErr(err) {
			return nil, "", fmt.Errorf("read agent grant: %w", err)
		}
		if err != nil {
			stored = nil
		}
		now := s.now().UTC().Truncate(time.Microsecond)
		candidate, err := s.resolve(ctx, agent, req, now)
		if err != nil {
			return nil, "", err
		}
		if expectedVersion != nil && (stored == nil || stored.Version != *expectedVersion) {
			return nil, "", ErrAgentGrantPreconditionFailed
		}
		if stored != nil && sameAgentGrantContent(stored, candidate) {
			return stored, AgentGrantUnchanged, nil
		}

		var readVersion *int64
		candidate.Grant.CreatedAt, candidate.Grant.UpdatedAt = now, now
		if stored != nil {
			candidate.Grant.ID = stored.Grant.ID
			candidate.Grant.CreatedAt = stored.Grant.CreatedAt
			version := stored.Version
			readVersion = &version
		} else {
			candidate.Grant.ID = id.NewGrantID()
		}
		created, err := s.grants.Save(ctx, candidate, readVersion)
		switch {
		case errors.Is(err, ports.ErrAgentGrantVersionMismatch):
			if expectedVersion != nil || attempt == maxAgentGrantAttempts {
				return nil, "", ErrAgentGrantPreconditionFailed
			}
			continue
		case errors.Is(err, ports.ErrAgentGrantReferenceMissing):
			return nil, "", &AgentGrantValidationError{Message: "agent grant references a permission set or service account that no longer exists"}
		case err != nil:
			s.logWriteFailure(ctx, operator, agentID, agentGrantOperationPut, err)
			return nil, "", fmt.Errorf("save agent grant: %w", err)
		}

		if created {
			s.logger.InfoContext(ctx, "agent grant created", s.auditArgs("consent.agent_grant.created", operator, candidate)...)
			return candidate, AgentGrantCreated, nil
		}
		args := s.auditArgs("consent.agent_grant.replaced", operator, candidate)
		if stored != nil {
			args = append(args,
				"previous_observed_permission_sets", auditPermissionSets(stored),
				"previous_observed_granted_permission_sets", auditCoverage(stored),
				"previous_observed_service_account_bindings", auditBindings(stored))
			if stored.Grant.ValidUntil != nil {
				args = append(args, "previous_observed_valid_until", stored.Grant.ValidUntil.UTC().Format(time.RFC3339Nano))
			}
		}
		s.logger.InfoContext(ctx, "agent grant replaced", args...)
		return candidate, AgentGrantReplaced, nil
	}
}

// Delete removes the agent's agent grant and its bindings.
func (s *AgentGrantService) Delete(ctx context.Context, operator id.Principal, agentID id.AgentID, expectedVersion *int64) error {
	for attempt := 1; ; attempt++ {
		if _, err := s.agent(ctx, agentID); err != nil {
			return err
		}
		stored, err := s.grants.Get(ctx, agentID)
		switch {
		case ports.IsNotFoundErr(err) && expectedVersion != nil:
			return ErrAgentGrantPreconditionFailed
		case ports.IsNotFoundErr(err):
			return ErrAgentGrantNotFound
		case err != nil:
			return fmt.Errorf("read agent grant: %w", err)
		}
		if expectedVersion != nil && stored.Version != *expectedVersion {
			return ErrAgentGrantPreconditionFailed
		}
		readVersion := stored.Version
		deleted, err := s.grants.Delete(ctx, agentID, &readVersion)
		switch {
		case errors.Is(err, ports.ErrAgentGrantVersionMismatch):
			if expectedVersion != nil || attempt == maxAgentGrantAttempts {
				return ErrAgentGrantPreconditionFailed
			}
			continue
		case ports.IsNotFoundErr(err):
			return ErrAgentGrantNotFound
		case err != nil:
			s.logWriteFailure(ctx, operator, agentID, agentGrantOperationDelete, err)
			return fmt.Errorf("delete agent grant: %w", err)
		}
		s.logger.InfoContext(ctx, "agent grant deleted", s.auditArgs("consent.agent_grant.deleted", operator, deleted)...)
		return nil
	}
}

func (s *AgentGrantService) agent(ctx context.Context, agentID id.AgentID) (*storage.Agent, error) {
	agent, err := s.agents.Get(ctx, agentID)
	if ports.IsNotFoundErr(err) {
		return nil, ErrAgentGrantAgentNotFound
	}
	if err != nil {
		return nil, fmt.Errorf("read agent: %w", err)
	}
	return agent, nil
}

func invalid(format string, args ...any) error {
	return &AgentGrantValidationError{Message: fmt.Sprintf(format, args...)}
}

// resolve builds the candidate grant from the request and evaluates rules 1–10 in order,
// stopping at the first failure.
func (s *AgentGrantService) resolve(ctx context.Context, agent *storage.Agent, req AgentGrantRequest, now time.Time) (*storage.AgentGrant, error) {
	// Rule 1.
	if req.ValidUntil != nil && !req.ValidUntil.After(now) {
		return nil, invalid("valid_until must be in the future")
	}
	// Rule 2.
	listed := make(map[id.PermissionSetID]bool, len(req.PermissionSetIDs))
	for _, setID := range req.PermissionSetIDs {
		if listed[setID] {
			return nil, invalid("permission_sets must not contain duplicates")
		}
		listed[setID] = true
	}
	// Rule 3.
	declared := make(map[id.PermissionSetID]storage.RequirementType, len(agent.PermissionSets))
	for _, entry := range agent.PermissionSets {
		declared[entry.PermissionSetID] = entry.RequirementType
	}
	for _, setID := range req.PermissionSetIDs {
		if _, ok := declared[setID]; !ok {
			return nil, invalid("permission set %s is not declared by the agent", setID)
		}
	}
	// Rule 4.
	granted := map[id.PermissionSetID]bool{}
	for setID := range listed {
		granted[setID] = true
	}
	for setID, requirement := range declared {
		if requirement == storage.RequirementTypeMandatory {
			granted[setID] = true
		}
	}
	if len(granted) == 0 {
		return nil, invalid("agent grant must contain at least one permission set")
	}
	grantedIDs := slices.SortedFunc(maps.Keys(granted), compareIDs[id.PermissionSetID])
	// Rule 5.
	resolved, err := s.permissionSets.GetByIDs(ctx, grantedIDs)
	if err != nil {
		return nil, fmt.Errorf("read permission sets: %w", err)
	}
	sets := make(map[id.PermissionSetID]*storage.PermissionSet, len(resolved))
	for _, set := range resolved {
		sets[set.ID] = set
	}
	for _, setID := range grantedIDs {
		if sets[setID] == nil {
			return nil, invalid("permission set %s no longer exists", setID)
		}
	}
	// Rule 6.
	required := make(map[id.ServiceID]storage.ServiceRequirement, len(agent.ServiceRequirements))
	for _, requirement := range agent.ServiceRequirements {
		required[requirement.ServiceID] = requirement
	}
	entries := make([]storage.GrantedPermissionSetEntry, 0, len(grantedIDs))
	covered := map[id.ServiceID]bool{}
	mandatory := map[id.ServiceID]bool{}
	for _, setID := range grantedIDs {
		services := map[id.ServiceID]bool{}
		for _, scope := range sets[setID].ServiceScopes {
			requirement, inRequirements := required[scope.ServiceID]
			if len(required) > 0 && !inRequirements {
				continue
			}
			services[scope.ServiceID] = true
			if scope.RequirementType == storage.RequirementTypeMandatory || (inRequirements && requirement.RequirementType == storage.RequirementTypeMandatory) {
				mandatory[scope.ServiceID] = true
			}
		}
		if len(services) == 0 {
			return nil, invalid("permission set %s covers no service of the agent", setID)
		}
		included := slices.SortedFunc(maps.Keys(services), compareIDs[id.ServiceID])
		for _, serviceID := range included {
			covered[serviceID] = true
		}
		entries = append(entries, storage.GrantedPermissionSetEntry{PermissionSetID: setID, IncludedServiceIDs: included})
	}
	if err := validateScopeInclusionWithResolved(ctx, entries, resolved); err != nil {
		return nil, &AgentGrantValidationError{Message: err.Error()}
	}
	if err := validateGrantStructureWithResolved(ctx, agent, entries, resolved); err != nil {
		return nil, &AgentGrantValidationError{Message: err.Error()}
	}

	bound := slices.SortedFunc(maps.Keys(req.Bindings), compareIDs[id.ServiceID])
	// Rule 7.
	for _, serviceID := range bound {
		if !covered[serviceID] {
			return nil, invalid("service_account_bindings[%s]: service is not covered by the grant", serviceID)
		}
	}
	// Rule 8.
	ceilings := make(map[id.ServiceID][]string, len(bound))
	bindings := make([]storage.ServiceAccountBinding, 0, len(bound))
	for _, serviceID := range bound {
		accountID := req.Bindings[serviceID]
		account, err := s.accounts.Get(ctx, serviceID, accountID)
		if ports.IsNotFoundErr(err) {
			return nil, invalid("service_account_bindings[%s]: service account %s is not an account of this service", serviceID, accountID)
		}
		if err != nil {
			return nil, fmt.Errorf("read service account: %w", err)
		}
		ceilings[serviceID] = account.Scopes
		bindings = append(bindings, storage.ServiceAccountBinding{ServiceID: serviceID, ServiceAccountID: accountID})
	}
	// Rule 9.
	for _, serviceID := range slices.SortedFunc(maps.Keys(mandatory), compareIDs[id.ServiceID]) {
		if _, ok := req.Bindings[serviceID]; !ok {
			return nil, invalid("service_account_bindings[%s]: service is mandatory for the agent and must be bound", serviceID)
		}
	}
	// Rule 10.
	effective := storage.EffectiveScopes(agent, entries, sets).Scopes
	for _, serviceID := range bound {
		var excess []string
		for _, scope := range effective[serviceID] {
			if !slices.Contains(ceilings[serviceID], scope) {
				excess = append(excess, scope)
			}
		}
		if len(excess) > 0 {
			slices.Sort(excess)
			return nil, invalid("service_account_bindings[%s]: scopes [%s] exceed the ceiling of service account %s", serviceID, strings.Join(excess, " "), req.Bindings[serviceID])
		}
	}

	candidate := &storage.AgentGrant{
		Grant: storage.UserGrant{
			Principal:             id.Principal(agent.ID.String()),
			PrincipalKind:         storage.PrincipalKindAgent,
			AgentID:               agent.ID,
			ValidUntil:            req.ValidUntil,
			GrantedPermissionSets: entries,
		},
		Bindings: bindings,
	}
	if candidate.Grant.ValidUntil != nil {
		validUntil := candidate.Grant.ValidUntil.UTC()
		candidate.Grant.ValidUntil = &validUntil
	}
	check := candidate.Grant.Copy()
	check.ID, check.CreatedAt, check.UpdatedAt = id.NewGrantID(), now, now
	if err := check.ValidateForCreate(); err != nil {
		return nil, &AgentGrantValidationError{Message: err.Error()}
	}
	return candidate, nil
}

// sameAgentGrantContent reports whether a candidate equals the stored grant: the same granted
// sets and coverage, the same bindings and the same valid_until.
func sameAgentGrantContent(stored, candidate *storage.AgentGrant) bool {
	if !slices.EqualFunc(stored.Grant.GrantedPermissionSets, candidate.Grant.GrantedPermissionSets, func(a, b storage.GrantedPermissionSetEntry) bool {
		return a.PermissionSetID == b.PermissionSetID && slices.Equal(a.IncludedServiceIDs, b.IncludedServiceIDs)
	}) {
		return false
	}
	if !slices.Equal(stored.Bindings, candidate.Bindings) {
		return false
	}
	switch {
	case stored.Grant.ValidUntil == nil || candidate.Grant.ValidUntil == nil:
		return stored.Grant.ValidUntil == nil && candidate.Grant.ValidUntil == nil
	default:
		return stored.Grant.ValidUntil.Equal(*candidate.Grant.ValidUntil)
	}
}

func compareIDs[T interface{ String() string }](a, b T) int {
	return strings.Compare(a.String(), b.String())
}

func (s *AgentGrantService) auditArgs(event string, operator id.Principal, grant *storage.AgentGrant) []any {
	args := []any{
		"event", event,
		"operator_principal", operator,
		"agent_id", grant.Grant.AgentID,
		"grant_id", grant.Grant.ID,
		"permission_sets", auditPermissionSets(grant),
		"granted_permission_sets", auditCoverage(grant),
		"service_account_bindings", auditBindings(grant),
	}
	if grant.Grant.ValidUntil != nil {
		args = append(args, "valid_until", grant.Grant.ValidUntil.UTC().Format(time.RFC3339Nano))
	}
	return args
}

func auditPermissionSets(grant *storage.AgentGrant) []string {
	ids := grant.PermissionSetIDs()
	out := make([]string, 0, len(ids))
	for _, setID := range ids {
		out = append(out, setID.String())
	}
	return out
}

func auditCoverage(grant *storage.AgentGrant) map[string][]string {
	out := make(map[string][]string, len(grant.Grant.GrantedPermissionSets))
	for _, entry := range grant.Grant.GrantedPermissionSets {
		services := make([]string, 0, len(entry.IncludedServiceIDs))
		for _, serviceID := range entry.IncludedServiceIDs {
			services = append(services, serviceID.String())
		}
		out[entry.PermissionSetID.String()] = services
	}
	return out
}

func auditBindings(grant *storage.AgentGrant) map[string]string {
	out := make(map[string]string, len(grant.Bindings))
	for _, binding := range grant.Bindings {
		out[binding.ServiceID.String()] = binding.ServiceAccountID.String()
	}
	return out
}

// logWriteFailure records a storage failure after validation; client errors are not logged.
func (s *AgentGrantService) logWriteFailure(ctx context.Context, operator id.Principal, agentID id.AgentID, operation string, err error) {
	var storageErr *storage.StorageError
	kind := storage.ErrorKindUnknown
	if errors.As(err, &storageErr) {
		kind = storageErr.Kind
	}
	switch kind {
	case storage.ErrorKindNotFound, storage.ErrorKindConflict, storage.ErrorKindValidation:
		return
	}
	s.logger.ErrorContext(ctx, "agent grant write failed",
		"event", "consent.agent_grant.write_failed",
		"operator_principal", operator,
		"agent_id", agentID,
		"operation", operation,
		"error_kind", string(kind))
}

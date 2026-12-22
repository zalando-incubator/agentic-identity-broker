package consent

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"slices"
	"sort"
	"time"

	"github.com/agentic-identity-broker/agentic-identity-broker/internal/domain/capability"
	"github.com/agentic-identity-broker/agentic-identity-broker/internal/domain/id"
	"github.com/agentic-identity-broker/agentic-identity-broker/internal/domain/model"
	"github.com/agentic-identity-broker/agentic-identity-broker/internal/domain/servicescope"
	"github.com/agentic-identity-broker/agentic-identity-broker/internal/domain/storage"
	"github.com/agentic-identity-broker/agentic-identity-broker/internal/domain/thirdparty"
	"github.com/agentic-identity-broker/agentic-identity-broker/internal/ports"
)

var (
	// ErrAgentNotFound is returned when the specified agent does not exist.
	ErrAgentNotFound = errors.New("agent not found")
	// ErrInvalidScopes is returned when requested scopes don't exist in the service configuration.
	ErrInvalidScopes = errors.New("invalid scopes requested")
	// ErrServiceNotFound is returned when a referenced service does not exist.
	ErrServiceNotFound = errors.New("third-party service not found")
	// ErrAgentAccessDenied is returned when a user has not granted an agent access.
	ErrAgentAccessDenied = errors.New("agent access denied")
	// ErrGrantExpired is returned when a user grant has expired.
	ErrGrantExpired = errors.New("grant expired")
	// ErrGrantNotFound is returned by RevokeConsentForPrincipal when no grant exists
	// for the (principal, agent) pair. The handler maps this to HTTP 404.
	ErrGrantNotFound = errors.New("grant not found")
	// ErrUnconnectedServices is returned when the submission includes services without active sessions.
	ErrUnconnectedServices = errors.New("unconnected services")
	// ErrMissingMandatoryPS is returned when a mandatory permission set is not present in the grant.
	ErrMissingMandatoryPS = errors.New("missing mandatory permission set")
	// ErrInvalidServiceInclusion is returned when included_service_ids contains invalid service IDs.
	ErrInvalidServiceInclusion = errors.New("invalid service inclusion")
	// ErrInvalidCapabilitySelection is returned when a capability selection is empty, repeats a
	// capability, lists one the agent may not request, or mixes forms.
	ErrInvalidCapabilitySelection = errors.New("invalid capability selection")
	// ErrCapabilitySelectionConflict is returned when a capability selection lacks a capability
	// that is mandatory for the agent. The selection was built for an earlier definition of the
	// agent, so the caller must show the user the change. The handler maps it to 409.
	ErrCapabilitySelectionConflict = errors.New("capability selection conflict")
	// ErrReadOnlyIntentConflict is returned when a Read-only intent is requested for a set in
	// which a write capability is mandatory for the agent; that intent would fail the grant
	// closed, so the caller must send the capabilities explicitly. The handler maps it to 409.
	ErrReadOnlyIntentConflict = errors.New("read-only intent conflicts with a mandatory write capability")
	// ErrGrantValidation is returned when a UserGrant fails domain validation (e.g. empty
	// scope list, duplicate scopes). The handler maps this to HTTP 400.
	ErrGrantValidation = errors.New("grant validation failed")
)

// PermissionSetQuerier is the minimal interface of permissionset.Service used by consent.
// Defined here to allow test doubles without coupling to the concrete type.
type PermissionSetQuerier interface {
	ValidateIDs(ctx context.Context, ids []id.PermissionSetID) error
	GetByIDs(ctx context.Context, ids []id.PermissionSetID) ([]*storage.PermissionSet, error)
}

// Service provides consent management business logic.
// This service orchestrates between agent, service, and grant repositories
// to implement consent workflows following FR-009 through FR-020.
type Service struct {
	agentRepo           ports.AgentRepository
	providerService     *thirdparty.ThirdpartyOAuth2ProviderService
	grantRepo           ports.UserGrantRepository
	grantQueries        ports.UserGrantQueryRepository
	psService           PermissionSetQuerier
	capabilities        capability.Resolver
	currentCapabilities capability.Resolver
	writeLock           ports.CapabilityModelWriteLock
	currentSets         servicescope.PermissionSetLookup
	sessionRepo         ports.UserSessionRepository
	sessionQueries      ports.UserSessionQueryRepository
	refreshRepo         ports.RefreshTokenSessionRepository
	referenceReader     ports.DomainEventReferenceReader
	now                 func() time.Time
	logger              *slog.Logger

	requestedServices *servicescope.Resolver
	serviceEvaluator  *servicescope.Evaluator
	groupNames        capability.GroupNames
}

// NewService creates a new ConsentService.
func NewService(
	agentRepo ports.AgentRepository,
	providerService *thirdparty.ThirdpartyOAuth2ProviderService,
	grantRepo ports.UserGrantRepository,
	grantQueries ports.UserGrantQueryRepository,
	sessionRepo ports.UserSessionRepository,
	sessionQueries ports.UserSessionQueryRepository,
	refreshRepo ports.RefreshTokenSessionRepository,
	psService PermissionSetQuerier,
	logger *slog.Logger,
) *Service {
	return &Service{
		agentRepo:       agentRepo,
		providerService: providerService,
		grantRepo:       grantRepo,
		grantQueries:    grantQueries,
		sessionRepo:     sessionRepo,
		sessionQueries:  sessionQueries,
		refreshRepo:     refreshRepo,
		psService:       psService,
		logger:          logger,
		now:             time.Now,
	}
}

// WithEventReferenceReader configures the single-query reader used to snapshot
// operator-defined display names on typed audit records.
func (s *Service) WithEventReferenceReader(reader ports.DomainEventReferenceReader) *Service {
	s.referenceReader = reader
	return s
}

// WithCapabilities sets the capability resolver that derives granted capabilities and the
// service views. Consent fails closed without it.
func (s *Service) WithCapabilities(capabilities capability.Resolver) *Service {
	s.capabilities = capabilities
	return s
}

// WithGroupNames sets the source of capability group names for the consent screen.
func (s *Service) WithGroupNames(groupNames capability.GroupNames) *Service {
	s.groupNames = groupNames
	return s
}

// ServiceScopeInfo is an OAuth2 scope with its human-readable description.
type ServiceScopeInfo struct {
	Name        string
	Description string
}

// ServiceRequirementStatus is an agent service requirement enriched with the user's session status.
type ServiceRequirementStatus struct {
	ServiceID       id.ServiceID
	DisplayName     string
	IconSVG         *string
	RequirementType storage.RequirementType
	RequiredScopes  []ServiceScopeInfo
	IsConnected     bool
}

// ResolvedPermissionSetEntry represents a permission set that has been resolved from the agent's
// PermissionSets array, paired with its requirement type (mandatory or optional) and the
// services its effective capabilities need for this agent.
type ResolvedPermissionSetEntry struct {
	PermissionSet   *storage.PermissionSet
	RequirementType storage.RequirementType
	Services        []capability.ServiceRequirement
	// Capabilities are the capabilities this agent may request in the set, in set order
	// (FR-001). Full is all of them.
	Capabilities []CapabilityOffer
	// ReadOnlyPreset is the set's Read-only preset in set order: the offered capabilities that
	// are read-only or mandatory.
	ReadOnlyPreset []id.CapabilityID
	// RequiredServiceIDs are the services a capability selection for the set must keep a
	// capability for (capability.RequiredServices).
	RequiredServiceIDs []id.ServiceID
}

// CapabilityOffer is one capability the consent screen offers for a set, with its effective
// requirement type for the agent and the services it needs.
type CapabilityOffer struct {
	ID              id.CapabilityID
	Name            string
	Description     string
	ReadOnly        bool
	RequirementType storage.RequirementType
	GroupID         id.CapabilityGroupID
	GroupName       string
	ServiceIDs      []id.ServiceID
}

// CapabilitySelectionView is a granted set's selection: the intent it is stored with, if any,
// and the capabilities it holds now, with the intent resolved.
type CapabilitySelectionView struct {
	Intent                storage.GrantIntent
	ResolvedCapabilityIDs []id.CapabilityID
}

// GrantView is the read model of a grant: per granted set, the services of its resolved
// capabilities and its capability selection, and whether the grant needs a new approval.
type GrantView struct {
	IncludedServices     map[id.PermissionSetID][]id.ServiceID
	CapabilitySelections map[id.PermissionSetID]CapabilitySelectionView
	// ReconsentRequired reports that the grant fails servicescope.ResolvedGrantEntries.Validity.
	ReconsentRequired bool
}

// AgentConsentDetail is the unified result of GetAgentConsentDetail, containing everything
// needed to render the consent screen: the agent, enriched service requirements with
// connection status, resolved permission sets, and active session service IDs.
type AgentConsentDetail struct {
	Agent                   *storage.Agent
	ServiceRequirements     []ServiceRequirementStatus
	ResolvedPermissionSets  []ResolvedPermissionSetEntry
	ActiveSessionServiceIDs []id.ServiceID
}

// GetAgentConsentDetail retrieves all information needed to render the consent screen
// for the given agent and principal. This includes:
//   - The agent entity
//   - Service requirements enriched with user connection status
//   - Resolved permission sets with requirement types
//   - Active session service IDs for the principal
//
// Returns ErrAgentNotFound if the agent does not exist.
func (s *Service) GetAgentConsentDetail(ctx context.Context, agentID id.AgentID, principal id.Principal) (*AgentConsentDetail, error) {
	agent, err := s.agentRepo.Get(ctx, agentID)
	if err != nil {
		if errors.Is(err, ports.ErrNotFound) {
			return nil, ErrAgentNotFound
		}
		return nil, fmt.Errorf("failed to get agent: %w", err)
	}
	if agent == nil {
		return nil, ErrAgentNotFound
	}

	// Resolve permission sets before enriching requirements so the consent response can
	// disclose every scope a require_all_scopes requirement can receive.
	resolvedPermissionSets, err := s.resolvePermissionSets(ctx, agent)
	if err != nil {
		return nil, err
	}

	activeSessionServiceIDs, err := s.sessionQueries.ListActiveServiceIDsByPrincipal(ctx, principal)
	if err != nil {
		return nil, fmt.Errorf("failed to list sessions for principal: %w", err)
	}
	requirements, err := s.resolveServiceRequirements(ctx, agent, resolvedPermissionSets, activeSessionServiceIDs)
	if err != nil {
		return nil, err
	}

	return &AgentConsentDetail{
		Agent:                   agent.Copy(),
		ServiceRequirements:     requirements,
		ResolvedPermissionSets:  resolvedPermissionSets,
		ActiveSessionServiceIDs: activeSessionServiceIDs,
	}, nil
}

func (s *Service) resolveServiceRequirements(ctx context.Context, agent *storage.Agent, resolvedPermissionSets []ResolvedPermissionSetEntry, activeSessionServiceIDs []id.ServiceID) ([]ServiceRequirementStatus, error) {
	if len(agent.ServiceRequirements) == 0 {
		return s.permissionSetServices(ctx, resolvedPermissionSets, activeSessionServiceIDs)
	}

	serviceIDs := make(map[id.ServiceID]bool, len(agent.ServiceRequirements))
	for _, req := range agent.ServiceRequirements {
		serviceIDs[req.ServiceID] = true
	}
	ids := make([]id.ServiceID, 0, len(serviceIDs))
	for serviceID := range serviceIDs {
		ids = append(ids, serviceID)
	}
	services, err := s.providerService.GetByIDs(ctx, ids)
	if err != nil {
		return nil, fmt.Errorf("loading services: %w", err)
	}
	serviceMap := make(map[id.ServiceID]*model.ThirdpartyOAuth2ProviderEntity, len(services))
	for _, service := range services {
		serviceMap[service.ID] = service
	}
	for serviceID := range serviceIDs {
		if serviceMap[serviceID] == nil {
			s.logger.WarnContext(ctx, "service not found for agent requirement", "service_id", serviceID, "agent_id", agent.ID)
		}
	}
	connected := make(map[id.ServiceID]bool, len(activeSessionServiceIDs))
	for _, serviceID := range activeSessionServiceIDs {
		connected[serviceID] = true
	}

	requirements := make([]ServiceRequirementStatus, 0, len(agent.ServiceRequirements))
	for _, req := range agent.ServiceRequirements {
		svc, ok := serviceMap[req.ServiceID]
		if !ok {
			continue
		}

		scopeDesc := make(map[string]string, len(svc.Scopes))
		for _, scope := range svc.Scopes {
			scopeDesc[scope.ScopeValue] = scope.Description
		}

		scopeNames := req.RequiredScopes
		if req.RequireAllScopes {
			scopeSet := make(map[string]struct{})
			for _, entry := range resolvedPermissionSets {
				for _, serviceScopes := range entry.Services {
					if serviceScopes.ServiceID != req.ServiceID {
						continue
					}
					for _, scope := range serviceScopes.Scopes {
						scopeSet[scope] = struct{}{}
					}
				}
			}
			scopeNames = make([]string, 0, len(scopeSet))
			for scope := range scopeSet {
				scopeNames = append(scopeNames, scope)
			}
			sort.Strings(scopeNames)
		}

		scopes := make([]ServiceScopeInfo, len(scopeNames))
		for i, name := range scopeNames {
			scopes[i] = ServiceScopeInfo{Name: name, Description: scopeDesc[name]}
		}

		requirements = append(requirements, ServiceRequirementStatus{
			ServiceID:       req.ServiceID,
			DisplayName:     svc.DisplayName,
			IconSVG:         svc.IconSVG,
			RequirementType: req.RequirementType,
			RequiredScopes:  scopes,
			IsConnected:     connected[req.ServiceID],
		})
	}

	return requirements, nil
}

// permissionSetServices lists the services an agent without service requirements reaches
// through its permission sets, so the consent screen can name them and offer their logins. A
// service is mandatory when a mandatory set needs it, as the screen requires its login whenever
// the set is granted; its scopes are those the sets' capabilities need.
func (s *Service) permissionSetServices(ctx context.Context, resolvedPermissionSets []ResolvedPermissionSetEntry, activeSessionServiceIDs []id.ServiceID) ([]ServiceRequirementStatus, error) {
	var order []id.ServiceID
	mandatory := map[id.ServiceID]bool{}
	scopeSets := map[id.ServiceID]map[string]struct{}{}
	for _, entry := range resolvedPermissionSets {
		for _, service := range entry.Services {
			if scopeSets[service.ServiceID] == nil {
				order = append(order, service.ServiceID)
				scopeSets[service.ServiceID] = map[string]struct{}{}
			}
			for _, scope := range service.Scopes {
				scopeSets[service.ServiceID][scope] = struct{}{}
			}
			if entry.RequirementType == storage.RequirementTypeMandatory {
				mandatory[service.ServiceID] = true
			}
		}
	}
	if len(order) == 0 {
		return []ServiceRequirementStatus{}, nil
	}
	services, err := s.providerService.GetByIDs(ctx, order)
	if err != nil {
		return nil, fmt.Errorf("loading services: %w", err)
	}
	serviceMap := make(map[id.ServiceID]*model.ThirdpartyOAuth2ProviderEntity, len(services))
	for _, service := range services {
		serviceMap[service.ID] = service
	}
	statuses := make([]ServiceRequirementStatus, 0, len(order))
	for _, serviceID := range order {
		service := serviceMap[serviceID]
		if service == nil {
			s.logger.WarnContext(ctx, "service not found for permission set", "service_id", serviceID)
			continue
		}
		descriptions := make(map[string]string, len(service.Scopes))
		for _, scope := range service.Scopes {
			descriptions[scope.ScopeValue] = scope.Description
		}
		names := make([]string, 0, len(scopeSets[serviceID]))
		for scope := range scopeSets[serviceID] {
			names = append(names, scope)
		}
		sort.Strings(names)
		scopes := make([]ServiceScopeInfo, len(names))
		for i, name := range names {
			scopes[i] = ServiceScopeInfo{Name: name, Description: descriptions[name]}
		}
		requirementType := storage.RequirementTypeOptional
		if mandatory[serviceID] {
			requirementType = storage.RequirementTypeMandatory
		}
		statuses = append(statuses, ServiceRequirementStatus{
			ServiceID:       serviceID,
			DisplayName:     service.DisplayName,
			IconSVG:         service.IconSVG,
			RequirementType: requirementType,
			RequiredScopes:  scopes,
			IsConnected:     slices.Contains(activeSessionServiceIDs, serviceID),
		})
	}
	return statuses, nil
}

func (s *Service) resolvePermissionSets(ctx context.Context, agent *storage.Agent) ([]ResolvedPermissionSetEntry, error) {
	if len(agent.PermissionSets) == 0 {
		return nil, fmt.Errorf("%w: agent must declare at least one permission set", ErrMissingMandatoryPS)
	}

	psIDs := make([]id.PermissionSetID, len(agent.PermissionSets))
	for i, entry := range agent.PermissionSets {
		psIDs[i] = entry.PermissionSetID
	}

	resolvedSets, err := s.psService.GetByIDs(ctx, psIDs)
	if err != nil {
		return nil, fmt.Errorf("failed to resolve permission sets for consent: %w", err)
	}

	defs, err := capability.Resolve(ctx, s.capabilities, capability.ReferencedIDs(resolvedSets, nil))
	if err != nil {
		return nil, fmt.Errorf("failed to resolve capabilities for consent: %w", err)
	}
	if err := capability.RequireDefinitions(resolvedSets, defs); err != nil {
		return nil, fmt.Errorf("failed to resolve capabilities for consent: %w", err)
	}

	declaredByID := make(map[id.PermissionSetID]storage.AgentPermissionSetEntry)
	for _, entry := range agent.PermissionSets {
		declaredByID[entry.PermissionSetID] = entry
	}

	result := make([]ResolvedPermissionSetEntry, 0, len(resolvedSets))
	var groupIDs []id.CapabilityGroupID
	for _, ps := range resolvedSets {
		if declared, exists := declaredByID[ps.ID]; exists {
			offered := capability.Offered(agent, ps, declared, defs)
			offers := make([]CapabilityOffer, 0, len(offered))
			for _, candidate := range offered {
				definition := defs[candidate.CapabilityID]
				offers = append(offers, CapabilityOffer{
					ID: candidate.CapabilityID, Name: definition.Name, Description: definition.Description,
					ReadOnly: definition.ReadOnly, RequirementType: candidate.RequirementType,
					GroupID: definition.GroupID, ServiceIDs: definition.ServiceIDs(),
				})
				if !slices.Contains(groupIDs, definition.GroupID) {
					groupIDs = append(groupIDs, definition.GroupID)
				}
			}
			result = append(result, ResolvedPermissionSetEntry{
				PermissionSet:      ps,
				RequirementType:    declared.RequirementType,
				Services:           capability.ServiceView(offered, defs),
				Capabilities:       offers,
				ReadOnlyPreset:     capabilityIDs(capability.ReadOnlyPreset(offered, defs)),
				RequiredServiceIDs: capability.RequiredServices(agent, offered, defs),
			})
		}
	}

	if s.groupNames != nil && len(groupIDs) > 0 {
		names, err := s.groupNames.GroupNames(ctx, groupIDs)
		if err != nil {
			return nil, fmt.Errorf("failed to resolve capability group names for consent: %w", err)
		}
		for i := range result {
			for j := range result[i].Capabilities {
				result[i].Capabilities[j].GroupName = names[result[i].Capabilities[j].GroupID]
			}
		}
	}

	return result, nil
}

// SetGrantRequest is one permission set of a consent request in exactly one form: the services
// the user included, from which the broker derives the granted capabilities (FR-010) and which
// never store an intent (FR-015); an intent, Full (FR-004) or Read-only; or explicit capability
// IDs (FR-008).
type SetGrantRequest struct {
	PermissionSetID    id.PermissionSetID
	IncludedServiceIDs []id.ServiceID
	Intent             storage.GrantIntent
	CapabilityIDs      []id.CapabilityID
}

// capabilityForm reports whether the request uses an intent or explicit capability IDs.
func (e SetGrantRequest) capabilityForm() bool {
	return e.Intent != "" || e.CapabilityIDs != nil
}

// GrantRequest represents a request to grant or update permissions.
type GrantRequest struct {
	Principal             id.Principal
	AgentID               id.AgentID
	ValidUntil            *time.Time
	GrantedPermissionSets []SetGrantRequest
	// RequestedServiceIDs and ServiceScopeBindings come only from the validated, server-sealed
	// authorization session; browser-supplied values never populate them.
	RequestedServiceIDs  []id.ServiceID
	ServiceScopeBindings map[string]id.ServiceID
}

// GrantConsent creates or updates a user grant (upsert semantics per FR-013, FR-015).
// Validates that:
// - Agent exists (FR-020)
// - All requested scopes exist in their respective service configurations (FR-018)
// - ValidUntil is in the future if provided (FR-016)
// Returns the created/updated grant and its read model (FR-007, FR-015). The read model comes
// from the capability definitions the grant was validated against, so a caller needs no lookup
// after the write.
//
// Session checks can refresh provider tokens, so they run before the capability-model write
// lock. Under the lock the capability checks run again; if the granted capabilities or their
// definitions changed in between, the session checks are repeated against the new state.
func (s *Service) GrantConsent(ctx context.Context, req *GrantRequest) (grant *storage.UserGrant, view GrantView, err error) {
	for attempt := 1; ; attempt++ {
		checked, err := s.prepareGrant(ctx, req)
		if err != nil {
			return nil, GrantView{}, err
		}
		if err := s.checkSessions(ctx, req, checked); err != nil {
			return nil, GrantView{}, err
		}
		changed := false
		err = ports.WithCapabilityModelWriteLock(ctx, s.writeLock, func(ctx context.Context) error {
			current, err := s.prepareGrant(ctx, req)
			if err != nil {
				return err
			}
			if !checked.sameCapabilities(current) {
				changed = true
				return nil
			}
			grant, view, err = s.saveGrant(ctx, req, current)
			return err
		})
		if err != nil || !changed {
			return grant, view, err
		}
		if attempt == maxGrantAttempts {
			return nil, GrantView{}, fmt.Errorf("%w: capabilities kept changing during consent", ErrGrantValidation)
		}
	}
}

// WithCurrentCapabilities supplies storage-backed definitions for grant validation without
// changing the cached resolver used by ordinary consent reads.
func (s *Service) WithCurrentCapabilities(capabilities capability.Resolver) *Service {
	s.currentCapabilities = capabilities
	return s
}

// maxGrantAttempts bounds how often GrantConsent repeats its session checks when concurrent
// capability-model writes change the grant between the checks and the lock.
const maxGrantAttempts = 3

// WithWriteLock serializes grant writes with capability removal, so a grant never stores a
// capability that a concurrent removal deletes. Under the lock the grant is validated against
// permission sets read from currentSets, which must read storage, not a cache.
func (s *Service) WithWriteLock(lock ports.CapabilityModelWriteLock, currentSets servicescope.PermissionSetLookup) *Service {
	s.writeLock = lock
	s.currentSets = currentSets
	return s
}

// preparedGrant is a grant request validated against one read of the capability model.
type preparedGrant struct {
	agent   *storage.Agent
	sets    map[id.PermissionSetID]*storage.PermissionSet
	defs    capability.Definitions
	granted []storage.GrantedPermissionSetEntry
	// resolved is granted with every intent resolved.
	resolved servicescope.ResolvedGrantEntries
}

// sameCapabilities reports whether other grants the same capabilities with the same
// definitions, so session checks made against p still hold for other.
func (p *preparedGrant) sameCapabilities(other *preparedGrant) bool {
	if !permissionSetsMatch(p.granted, other.granted) ||
		!slices.EqualFunc(p.agent.ServiceRequirements, other.agent.ServiceRequirements, func(left, right storage.ServiceRequirement) bool {
			return left.ServiceID == right.ServiceID && left.RequirementType == right.RequirementType &&
				left.RequireAllScopes == right.RequireAllScopes && slices.Equal(left.RequiredScopes, right.RequiredScopes)
		}) {
		return false
	}
	if !permissionSetsMatch(p.resolved.Entries(), other.resolved.Entries()) {
		return false
	}
	for _, entry := range p.resolved.Entries() {
		for _, capabilityID := range entry.GrantedCapabilityIDs {
			if !slices.EqualFunc(p.defs[capabilityID].ServiceScopes, other.defs[capabilityID].ServiceScopes,
				func(l, r storage.CapabilityServiceScope) bool {
					return l.ServiceID == r.ServiceID && slices.Equal(l.Scopes, r.Scopes)
				}) {
				return false
			}
		}
	}
	return true
}

// prepareGrant runs the capability checks of a grant request and derives the capabilities it
// grants. It reads only the broker's storage.
func (s *Service) prepareGrant(ctx context.Context, req *GrantRequest) (*preparedGrant, error) {
	agent, err := s.agentRepo.Get(ctx, req.AgentID)
	if err != nil {
		if errors.Is(err, ports.ErrNotFound) {
			return nil, fmt.Errorf("%w: agent_id=%s", ErrAgentNotFound, req.AgentID)
		}
		return nil, fmt.Errorf("failed to get agent: %w", err)
	}
	if agent == nil {
		return nil, fmt.Errorf("%w: agent_id=%s", ErrAgentNotFound, req.AgentID)
	}

	// Validate permission sets
	psIDs := make([]id.PermissionSetID, len(req.GrantedPermissionSets))
	for i, entry := range req.GrantedPermissionSets {
		psIDs[i] = entry.PermissionSetID
	}
	if len(psIDs) > 0 {
		if err := s.psService.ValidateIDs(ctx, psIDs); err != nil {
			return nil, fmt.Errorf("invalid permission set IDs: %w", err)
		}
	}

	// Resolve permission sets once; pass into both validators to avoid double GetByIDs.
	var resolvedPS []*storage.PermissionSet
	if len(psIDs) > 0 {
		var resolveErr error
		var sets servicescope.PermissionSetLookup = s.psService
		if s.currentSets != nil {
			sets = s.currentSets
		}
		resolvedPS, resolveErr = sets.GetByIDs(ctx, psIDs)
		if resolveErr != nil {
			return nil, fmt.Errorf("failed to resolve permission sets: %w", resolveErr)
		}
	}

	resolver := s.currentCapabilities
	if resolver == nil {
		resolver = s.capabilities
	}
	capabilityIDs := capability.ReferencedIDs(resolvedPS, nil)
	defs, err := capability.Resolve(ctx, resolver, capabilityIDs)
	if err != nil {
		return nil, fmt.Errorf("failed to resolve capabilities: %w", err)
	}
	if err := capability.RequireDefinitions(resolvedPS, defs); err != nil {
		return nil, fmt.Errorf("%w: %w", ErrGrantValidation, err)
	}

	sets := make(map[id.PermissionSetID]*storage.PermissionSet, len(resolvedPS))
	for _, ps := range resolvedPS {
		sets[ps.ID] = ps
	}
	// FR-008, SR-003: a capability selection is validated before any other check.
	if err := validateCapabilitySelections(agent, req.GrantedPermissionSets, sets, defs); err != nil {
		return nil, err
	}

	// FR-018: Validate that every included service is needed by a capability of the referenced
	// permission set.
	if err := s.validateScopeInclusionWithResolved(ctx, req.GrantedPermissionSets, resolvedPS, defs); err != nil {
		return nil, err
	}

	// T047: Validate mandatory PS presence and service ID subset.
	if err := s.validateGrantStructureWithResolved(ctx, agent, req.GrantedPermissionSets, resolvedPS, defs); err != nil {
		return nil, err
	}

	// FR-004, FR-010, FR-015: the stored form of each selection.
	granted, err := grantedEntries(agent, req.GrantedPermissionSets, sets, defs)
	if err != nil {
		return nil, err
	}
	resolved := servicescope.NewResolvedGrantEntries(agent, granted, sets, defs)
	return &preparedGrant{agent: agent, sets: sets, defs: defs, granted: granted, resolved: resolved}, nil
}

// checkSessions validates the user's sessions for a prepared grant. Requested-service checks
// can refresh provider tokens.
func (s *Service) checkSessions(ctx context.Context, req *GrantRequest, p *preparedGrant) error {
	// Requested services (Feature 055) are checked against what will be stored, before the
	// generic session-presence rule, so the submission reports which requested service is
	// unsatisfied.
	if err := s.validateRequestedServices(ctx, req, p); err != nil {
		return err
	}

	// FR-020: Validate every included service has an active OAuth2 session.
	if len(req.GrantedPermissionSets) > 0 {
		sessions, sessErr := s.sessionQueries.ListActiveByPrincipal(ctx, req.Principal)
		if sessErr != nil {
			return fmt.Errorf("failed to list sessions for submission validation: %w", sessErr)
		}
		activeIDs := make([]id.ServiceID, len(sessions))
		for i, sess := range sessions {
			activeIDs[i] = sess.ServiceID
		}
		if err := s.ValidateSubmission(ctx, p.agent, includedServiceSelections(p.resolved), activeIDs); err != nil {
			return err
		}
	}
	return nil
}

// saveGrant writes a prepared grant.
func (s *Service) saveGrant(ctx context.Context, req *GrantRequest, p *preparedGrant) (*storage.UserGrant, GrantView, error) {
	granted, agent, resolved := p.granted, p.agent, p.resolved

	// Check for existing grant (upsert semantics)
	existingGrant, err := s.grantQueries.FindByPrincipalAndAgent(ctx, req.Principal, req.AgentID)
	if err != nil && !errors.Is(err, ports.ErrNotFound) {
		return nil, GrantView{}, fmt.Errorf("failed to find existing grant: %w", err)
	}

	var grant *storage.UserGrant
	var previousFields []any
	event := "consent.grant.created"
	if existingGrant != nil {
		if grantMatchesRequest(existingGrant, req, granted) {
			return existingGrant.Copy(), newGrantView(agent, resolved), nil
		}
		expired := existingGrant.ValidUntil != nil && !existingGrant.ValidUntil.UTC().After(s.now().UTC())

		previousFields = []any{
			"previous_observed_valid_until", grantAuditValidUntil(existingGrant.ValidUntil),
			"previous_observed_updated_at", existingGrant.UpdatedAt.UTC().Format(time.RFC3339Nano),
			"previous_observed_granted_permission_sets", (&storage.UserGrant{GrantedPermissionSets: existingGrant.GrantedPermissionSets}).Copy().GrantedPermissionSets,
		}
		// Update existing grant (FR-013)
		existingGrant.ValidUntil = req.ValidUntil
		existingGrant.GrantedPermissionSets = granted
		existingGrant.UpdatedAt = time.Now()

		if err := existingGrant.Validate(); err != nil {
			return nil, GrantView{}, fmt.Errorf("%w: %w", ErrGrantValidation, err)
		}
		if expired {
			if err := s.revokeRefreshSessions(ctx, req.Principal, req.AgentID, "expired_grant_renewed"); err != nil {
				return nil, GrantView{}, err
			}
		}

		if err := s.grantRepo.Update(ctx, existingGrant); err != nil {
			return nil, GrantView{}, fmt.Errorf("failed to update grant: %w", err)
		}
		grant = existingGrant
		event = "consent.grant.updated"
	} else {
		// Create new grant (FR-011)
		grant = &storage.UserGrant{
			ID:                    id.NewGrantID(),
			PrincipalKind:         id.PrincipalKindHuman,
			Principal:             req.Principal,
			AgentID:               req.AgentID,
			ValidUntil:            req.ValidUntil,
			GrantedPermissionSets: granted,
			CreatedAt:             time.Now(),
			UpdatedAt:             time.Now(),
		}

		if err := grant.ValidateForCreate(); err != nil {
			return nil, GrantView{}, fmt.Errorf("%w: %w", ErrGrantValidation, err)
		}

		candidateID := grant.ID
		if err := s.grantRepo.Create(ctx, grant); err != nil {
			return nil, GrantView{}, fmt.Errorf("failed to create grant: %w", err)
		}
		if grant.ID != candidateID {
			event = "consent.grant.updated"
		}
	}

	fields := []any{
		"event", event,
		"principal", grant.Principal,
		"agent_id", grant.AgentID,
		"grant_id", grant.ID,
		"valid_until", grantAuditValidUntil(grant.ValidUntil),
		"created_at", grant.CreatedAt.UTC().Format(time.RFC3339Nano),
		"updated_at", grant.UpdatedAt.UTC().Format(time.RFC3339Nano),
		"granted_permission_sets", (&storage.UserGrant{GrantedPermissionSets: grant.GrantedPermissionSets}).Copy().GrantedPermissionSets,
	}
	fields = append(fields, previousFields...)
	if event == "consent.grant.updated" {
		s.logger.InfoContext(ctx, "grant updated", fields...)
	} else {
		s.logger.InfoContext(ctx, "grant created", fields...)
	}

	return grant.Copy(), newGrantView(agent, resolved), nil
}

func grantAuditValidUntil(validUntil *time.Time) any {
	if validUntil == nil {
		return nil
	}
	return validUntil.UTC().Format(time.RFC3339Nano)
}

// ValidateSubmission validates that every included service has an active session (FR-020).
// Returns a descriptive error listing unconnected services if not.
func (s *Service) ValidateSubmission(ctx context.Context, agent *storage.Agent, grantedPS []SetGrantRequest, activeSessionServiceIDs []id.ServiceID) error {
	if len(grantedPS) == 0 {
		return nil
	}

	// Build set of active session service IDs for O(1) lookup
	activeSet := make(map[id.ServiceID]bool, len(activeSessionServiceIDs))
	for _, svcID := range activeSessionServiceIDs {
		activeSet[svcID] = true
	}

	// Collect all unique included service IDs from the grant
	includedServices := make(map[id.ServiceID]bool)
	for _, entry := range grantedPS {
		for _, svcID := range entry.IncludedServiceIDs {
			includedServices[svcID] = true
		}
	}

	// Check each included service has an active session
	var unconnected []string
	for svcID := range includedServices {
		if !activeSet[svcID] {
			unconnected = append(unconnected, svcID.String())
		}
	}

	if len(unconnected) > 0 {
		return fmt.Errorf("%w: services without active sessions: %v", ErrUnconnectedServices, unconnected)
	}

	return nil
}

// validateGrantStructureWithResolved validates the structure of granted permission sets
// against the agent's declaration (T047). Accepts pre-resolved permission sets.
// Checks:
// 1. Every granted permission set is declared by the agent
// 2. All mandatory permission_set_ids for the agent are present
// 3. Mandatory PS entries must have len(IncludedServiceIDs) >= 1
// 4. For each PS entry, included_service_ids is a subset of PS ServiceScope ∩ agent SR
func (s *Service) validateGrantStructureWithResolved(_ context.Context, agent *storage.Agent, entries []SetGrantRequest, resolvedSets []*storage.PermissionSet, defs capability.Definitions) error {
	if len(agent.PermissionSets) == 0 {
		return fmt.Errorf("%w: agent must declare at least one permission set", ErrMissingMandatoryPS)
	}

	// FR-014: empty granted_permission_sets is never valid for PS-using agents
	if len(entries) == 0 {
		return fmt.Errorf("%w: at least one permission set must be granted for agents that use permission sets",
			ErrMissingMandatoryPS)
	}

	declaredPS := make(map[id.PermissionSetID]storage.RequirementType, len(agent.PermissionSets))
	for _, aps := range agent.PermissionSets {
		declaredPS[aps.PermissionSetID] = aps.RequirementType
	}

	grantedPSIDs := make([]id.PermissionSetID, 0, len(entries))
	for _, entry := range entries {
		grantedPSIDs = append(grantedPSIDs, entry.PermissionSetID)
	}
	if undeclared := capability.UndeclaredSets(agent.PermissionSets, grantedPSIDs); len(undeclared) > 0 {
		return fmt.Errorf("%w: permission set %s is not declared by the agent", ErrGrantValidation, undeclared[0])
	}

	var missingMandatory []string
	for _, setID := range capability.MissingMandatorySets(agent.PermissionSets, grantedPSIDs) {
		missingMandatory = append(missingMandatory, setID.String())
	}
	if len(missingMandatory) > 0 {
		return fmt.Errorf("%w: %v", ErrMissingMandatoryPS, missingMandatory)
	}

	// Mandatory PS entries must include at least one service.
	// An empty IncludedServiceIDs on a mandatory PS is a no-op grant and must be rejected.
	for _, entry := range entries {
		if !entry.capabilityForm() && declaredPS[entry.PermissionSetID] == storage.RequirementTypeMandatory && len(entry.IncludedServiceIDs) == 0 {
			return fmt.Errorf("%w: mandatory permission set %s must include at least one service",
				ErrInvalidServiceInclusion, entry.PermissionSetID)
		}
	}

	// Build indexes: SR mandatory services and PS-level effective mandatory services
	agentSRServiceIDs := make(map[id.ServiceID]bool, len(agent.ServiceRequirements))
	srMandatoryServiceIDs := make(map[id.ServiceID]bool, len(agent.ServiceRequirements))
	for _, sr := range agent.ServiceRequirements {
		agentSRServiceIDs[sr.ServiceID] = true
		if sr.RequirementType == storage.RequirementTypeMandatory {
			srMandatoryServiceIDs[sr.ServiceID] = true
		}
	}

	declaredEntries := make(map[id.PermissionSetID]storage.AgentPermissionSetEntry, len(agent.PermissionSets))
	for _, aps := range agent.PermissionSets {
		declaredEntries[aps.PermissionSetID] = aps
	}
	psValidServices := make(map[id.PermissionSetID]map[id.ServiceID]bool, len(resolvedSets))
	// psMandatoryServices: services that must always be in included_service_ids for a selected PS
	// (SR mandatory OR needed by a capability mandatory for the agent, intersected with agent SR)
	psMandatoryServices := make(map[id.PermissionSetID][]id.ServiceID, len(resolvedSets))
	for _, ps := range resolvedSets {
		validServices := make(map[id.ServiceID]bool)
		for _, ss := range capability.ServiceView(capability.Offered(agent, ps, declaredEntries[ps.ID], defs), defs) {
			// When the agent has no service_requirements, all PS ServiceScopes are valid.
			// When the agent has SR, only services in the intersection (PS ∩ SR) are valid.
			if len(agentSRServiceIDs) == 0 || agentSRServiceIDs[ss.ServiceID] {
				validServices[ss.ServiceID] = true
				if srMandatoryServiceIDs[ss.ServiceID] || ss.RequirementType == storage.RequirementTypeMandatory {
					psMandatoryServices[ps.ID] = append(psMandatoryServices[ps.ID], ss.ServiceID)
				}
			}
		}
		psValidServices[ps.ID] = validServices
	}

	// Validate each grant entry's included_service_ids
	for _, entry := range entries {
		validServices, ok := psValidServices[entry.PermissionSetID]
		if !ok || entry.capabilityForm() {
			continue // a missing set is rejected by validateScopeInclusionWithResolved
		}

		for _, svcID := range entry.IncludedServiceIDs {
			if !validServices[svcID] {
				return fmt.Errorf("%w: service %s is not in the valid set for permission set %s (must be in PS ServiceScope ∩ agent ServiceRequirements)",
					ErrInvalidServiceInclusion, svcID, entry.PermissionSetID)
			}
		}

		// Enforce effective-mandatory services are always included (FR-014)
		includedSet := make(map[id.ServiceID]bool, len(entry.IncludedServiceIDs))
		for _, svcID := range entry.IncludedServiceIDs {
			includedSet[svcID] = true
		}
		for _, mandatorySvcID := range psMandatoryServices[entry.PermissionSetID] {
			if !includedSet[mandatorySvcID] {
				return fmt.Errorf("%w: effectively mandatory service %s must be included in permission set %s",
					ErrInvalidServiceInclusion, mandatorySvcID, entry.PermissionSetID)
			}
		}
	}

	return nil
}

// validateCapabilitySelections checks every capability-form selection against the capabilities
// offered for its set (FR-008): exactly one form, a valid selection, and a capability for each
// mandatory service requirement the set can supply. Undeclared and missing sets are left to the
// structure checks.
func validateCapabilitySelections(agent *storage.Agent, entries []SetGrantRequest, sets map[id.PermissionSetID]*storage.PermissionSet, defs capability.Definitions) error {
	for _, entry := range entries {
		if !entry.capabilityForm() {
			continue
		}
		if (entry.Intent != "" && entry.CapabilityIDs != nil) || entry.IncludedServiceIDs != nil {
			return fmt.Errorf("%w: permission set %s: exactly one of intent, granted capability IDs or included services is required",
				ErrInvalidCapabilitySelection, entry.PermissionSetID)
		}
		if entry.Intent != "" && !entry.Intent.Valid() {
			return fmt.Errorf("%w: permission set %s: unknown intent %q", ErrInvalidCapabilitySelection, entry.PermissionSetID, entry.Intent)
		}
		offered, ok := offeredCapabilities(agent, entry.PermissionSetID, sets, defs)
		if !ok {
			continue
		}
		ids := entry.CapabilityIDs
		switch entry.Intent {
		case storage.GrantIntentFull:
			ids = capabilityIDs(offered)
		case storage.GrantIntentReadOnly:
			preset := capability.ReadOnlyPreset(offered, defs)
			if writes := mandatoryWrites(preset, defs); len(writes) > 0 {
				return fmt.Errorf("%w: permission set %s: mandatory write capabilities %v",
					ErrReadOnlyIntentConflict, entry.PermissionSetID, writes)
			}
			ids = capabilityIDs(preset)
		}
		if err := capability.ValidateSelection(offered, ids); err != nil {
			if errors.Is(err, capability.ErrMandatoryCapabilityNotSelected) {
				return fmt.Errorf("%w: permission set %s: %w", ErrCapabilitySelectionConflict, entry.PermissionSetID, err)
			}
			return fmt.Errorf("%w: permission set %s: %w", ErrInvalidCapabilitySelection, entry.PermissionSetID, err)
		}
		// The included-service form must include the set's mandatory services; a capability
		// selection must keep a capability for each of them.
		if serviceID, missing := capability.MissingMandatoryService(agent, offered, ids, defs); missing {
			return fmt.Errorf("%w: permission set %s: %w", ErrInvalidCapabilitySelection, entry.PermissionSetID,
				&capability.SelectionError{ServiceID: serviceID, Err: capability.ErrMandatoryServiceNotSelected})
		}
	}
	return nil
}

// grantedEntries returns the stored form of each request. An intent comes only from the
// capability form. Full intent: the Full intent, or explicit IDs equal to the offered
// capabilities when the Read-only preset differs from them (FR-004). Explicit IDs equal to both
// presets may be a Read-only approval that keeps a mandatory write capability, so they stay
// explicit and never widen. Read-only intent: the Read-only intent, which validation has
// already rejected for a set with a mandatory write capability. A Read-only request equal to
// Full stays Read-only, so a write capability added later is never granted. An
// included-service request stores its derived capabilities explicitly (FR-010, FR-015), and
// those go through the same selection rule.
func grantedEntries(agent *storage.Agent, entries []SetGrantRequest, sets map[id.PermissionSetID]*storage.PermissionSet, defs capability.Definitions) ([]storage.GrantedPermissionSetEntry, error) {
	granted := make([]storage.GrantedPermissionSetEntry, 0, len(entries))
	for _, entry := range entries {
		offered, ok := offeredCapabilities(agent, entry.PermissionSetID, sets, defs)
		if !ok {
			if _, exists := sets[entry.PermissionSetID]; !exists {
				return nil, fmt.Errorf("%w: permission set %s no longer exists", ErrInvalidServiceInclusion, entry.PermissionSetID)
			}
			return nil, fmt.Errorf("%w: permission set %s is not declared by the agent", ErrGrantValidation, entry.PermissionSetID)
		}
		if entry.capabilityForm() {
			switch {
			case entry.Intent == storage.GrantIntentReadOnly:
				granted = append(granted, storage.GrantedPermissionSetEntry{PermissionSetID: entry.PermissionSetID, Intent: storage.GrantIntentReadOnly})
				continue
			case entry.Intent == storage.GrantIntentFull || (capability.EqualsOffered(offered, entry.CapabilityIDs) &&
				len(capability.ReadOnlyPreset(offered, defs)) != len(offered)):
				granted = append(granted, storage.GrantedPermissionSetEntry{PermissionSetID: entry.PermissionSetID, Intent: storage.GrantIntentFull})
				continue
			}
			granted = append(granted, storage.GrantedPermissionSetEntry{PermissionSetID: entry.PermissionSetID, GrantedCapabilityIDs: slices.Clone(entry.CapabilityIDs)})
			continue
		}
		ids, err := capability.ForIncludedServices(offered, defs, entry.IncludedServiceIDs)
		if err != nil {
			return nil, fmt.Errorf("%w: permission set %s: %w", ErrInvalidServiceInclusion, entry.PermissionSetID, err)
		}
		if len(ids) > 0 {
			if err := capability.ValidateSelection(offered, ids); err != nil {
				return nil, fmt.Errorf("%w: permission set %s: %w", ErrInvalidCapabilitySelection, entry.PermissionSetID, err)
			}
		}
		granted = append(granted, storage.GrantedPermissionSetEntry{PermissionSetID: entry.PermissionSetID, GrantedCapabilityIDs: ids})
	}
	return granted, nil
}

// mandatoryWrites returns the IDs of the write capabilities in preset, which the Read-only
// preset holds only because they are mandatory.
func mandatoryWrites(preset []capability.EffectiveCapability, defs capability.Definitions) []id.CapabilityID {
	var writes []id.CapabilityID
	for _, candidate := range preset {
		if !defs[candidate.CapabilityID].ReadOnly {
			writes = append(writes, candidate.CapabilityID)
		}
	}
	return writes
}

// offeredCapabilities returns the capabilities the agent may request in the set, and false when
// the set is missing or not declared by the agent.
func offeredCapabilities(agent *storage.Agent, setID id.PermissionSetID, sets map[id.PermissionSetID]*storage.PermissionSet, defs capability.Definitions) ([]capability.EffectiveCapability, bool) {
	set, ok := sets[setID]
	if !ok {
		return nil, false
	}
	index := slices.IndexFunc(agent.PermissionSets, func(declared storage.AgentPermissionSetEntry) bool {
		return declared.PermissionSetID == setID
	})
	if index < 0 {
		return nil, false
	}
	return capability.Offered(agent, set, agent.PermissionSets[index], defs), true
}

func capabilityIDs(effective []capability.EffectiveCapability) []id.CapabilityID {
	ids := make([]id.CapabilityID, len(effective))
	for i, candidate := range effective {
		ids[i] = candidate.CapabilityID
	}
	return ids
}

// includedServiceSelections states the resolved grant as included services, for the session
// presence check.
func includedServiceSelections(resolved servicescope.ResolvedGrantEntries) []SetGrantRequest {
	entries := resolved.Entries()
	selections := make([]SetGrantRequest, len(entries))
	for i, entry := range entries {
		selections[i] = SetGrantRequest{PermissionSetID: entry.PermissionSetID, IncludedServiceIDs: capability.IncludedServices(entry.GrantedCapabilityIDs, resolved.Definitions())}
	}
	return selections
}

func grantMatchesRequest(grant *storage.UserGrant, req *GrantRequest, granted []storage.GrantedPermissionSetEntry) bool {
	if grant == nil || req == nil {
		return false
	}

	return validUntilMatches(grant.ValidUntil, req.ValidUntil) &&
		permissionSetsMatch(grant.GrantedPermissionSets, granted)
}

func validUntilMatches(left, right *time.Time) bool {
	switch {
	case left == nil && right == nil:
		return true
	case left == nil || right == nil:
		return false
	default:
		return left.Equal(*right)
	}
}

func permissionSetsMatch(left, right []storage.GrantedPermissionSetEntry) bool {
	return slices.EqualFunc(left, right, func(l, r storage.GrantedPermissionSetEntry) bool {
		return l.PermissionSetID == r.PermissionSetID && l.Intent == r.Intent &&
			slices.Equal(l.GrantedCapabilityIDs, r.GrantedCapabilityIDs)
	})
}

// RevokeConsent deletes a user grant (FR-014).
// Idempotent: returns nil if the grant doesn't exist (absence is not an error).
func (s *Service) RevokeConsent(ctx context.Context, principal id.Principal, agentID id.AgentID) error {
	err := s.RevokeConsentForPrincipal(ctx, principal, agentID)
	if errors.Is(err, ErrGrantNotFound) {
		return s.revokeRefreshSessions(ctx, principal, agentID, "consent_revoked")
	}
	return err
}

func (s *Service) revokeRefreshSessions(ctx context.Context, principal id.Principal, agentID id.AgentID, trigger string) error {
	count, err := s.refreshRepo.RevokeByPrincipalAndAgent(ctx, principal, agentID)
	if err != nil {
		return fmt.Errorf("failed to revoke refresh sessions: %w", err)
	}
	s.logger.InfoContext(ctx, "refresh sessions revoked", "trigger", trigger, "principal", principal, "agent_id", agentID, "row_count", count)
	return nil
}

// RevokeConsentForPrincipal revokes the authenticated user's grant for the given agent (FR-014).
// This is the user-facing revocation entry point for DELETE /api/consent/agents/{agent-id}/grants.
//
// Revocation behavior:
// - Is NOT idempotent: absence of grant returns ErrGrantNotFound (handler maps to 404)
// - Emits one audit record from the committed deletion, even if refresh cleanup fails
func (s *Service) RevokeConsentForPrincipal(ctx context.Context, principal id.Principal, agentID id.AgentID) error {
	grant, err := s.grantRepo.DeleteByPrincipalAndAgentID(ctx, principal, agentID)
	if err != nil {
		if errors.Is(err, ports.ErrNotFound) {
			return fmt.Errorf("%w", ErrGrantNotFound)
		}
		return fmt.Errorf("failed to revoke consent: %w", err)
	}
	err = s.revokeRefreshSessions(ctx, principal, agentID, "consent_revoked")
	if !s.logger.Enabled(ctx, slog.LevelInfo) {
		return err
	}
	attrs := []slog.Attr{
		slog.Any("event", GrantRevoked),
		slog.Any("principal", grant.Principal),
		slog.Any("agent_id", grant.AgentID),
		slog.Any("grant_id", grant.ID),
		slog.Any("valid_until", grantAuditValidUntil(grant.ValidUntil)),
		slog.String("updated_at", grant.UpdatedAt.UTC().Format(time.RFC3339Nano)),
		slog.Any("granted_permission_sets", (&storage.UserGrant{GrantedPermissionSets: grant.GrantedPermissionSets}).Copy().GrantedPermissionSets),
		slog.String("revoked_at", time.Now().UTC().Format(time.RFC3339Nano)),
	}
	if err != nil {
		attrs = append(attrs, slog.String("refresh_cleanup", "failed"))
	}
	attrs = s.grantRevocationReferences(ctx, grant).AppendAttrs(attrs)
	s.logger.LogAttrs(ctx, slog.LevelInfo, "grant revoked", attrs...)
	return err
}

// GetActiveGrants retrieves all active grants for a principal and agent.
// Filters expired grants per FR-019.
// Returns empty slice if no active grants exist (not an error per FR-012).
func (s *Service) GetActiveGrants(ctx context.Context, principal id.Principal, agentID id.AgentID) ([]*storage.UserGrant, error) {
	grants, err := s.grantQueries.ListByPrincipalAndAgent(ctx, principal, agentID)
	if err != nil {
		return nil, fmt.Errorf("failed to list grants: %w", err)
	}

	// Filter to only active grants (FR-019)
	activeGrants := make([]*storage.UserGrant, 0, len(grants))
	for _, grant := range grants {
		if grant.IsActive() {
			activeGrants = append(activeGrants, grant.Copy())
		}
	}

	return activeGrants, nil
}

// VerifyAgentAccess verifies that a user has granted an agent access.
// This method checks for grant existence, expiration, and revocation status.
// Returns a defensive copy of a found active or expired grant; callers must check the error first.
//
// Error handling:
// - ErrAgentAccessDenied: User has not granted the agent any access
// - ErrGrantExpired: User grant has expired
// - Other errors: Repository or system errors
//
// This method is used by token exchange flows to verify authorization before
// issuing delegated tokens. Per Constitution Principle I (Security-First),
// fails closed with access denied for any ambiguous state.
func (s *Service) VerifyAgentAccess(ctx context.Context, principal id.Principal, agentID id.AgentID) (*storage.UserGrant, error) {
	// Look up grant by principal and agent
	grant, err := s.grantQueries.FindByPrincipalAndAgent(ctx, principal, agentID)
	if err != nil {
		// Check if it's a NotFound error
		if errors.Is(err, ports.ErrNotFound) {
			return nil, fmt.Errorf("%w: user has not granted permission for agent (agent: %s)",
				ErrAgentAccessDenied, agentID)
		}
		return nil, fmt.Errorf("failed to verify user grant: %w", err)
	}

	// Defensive check: ensure grant is not nil
	if grant == nil {
		return nil, fmt.Errorf("%w: user has not granted permission for agent (agent: %s)",
			ErrAgentAccessDenied, agentID)
	}

	// Check grant is active (not expired)
	if grant.ValidUntil != nil && !grant.ValidUntil.UTC().After(s.now().UTC()) {
		return grant.Copy(), fmt.Errorf("%w: user grant expired at %s (agent: %s)",
			ErrGrantExpired, grant.ValidUntil.Format(time.RFC3339), agentID)
	}

	// Hard deletion is the revocation mechanism: a missing grant (ports.ErrNotFound) is treated
	// as access denied (fail closed). No revoked status field is needed.

	// Return the stored form: readers of the entries resolve them through
	// servicescope.ResolveGrant and never write the resolved copy back.
	return grant.Copy(), nil
}

// validateScopeInclusionWithResolved checks that every included service of each entry is
// needed by a capability of the referenced permission set (FR-018).
// Accepts pre-resolved permission sets to avoid a redundant GetByIDs call.
// Returns ErrInvalidScopes if any included service is not declared in the PS.
func (s *Service) validateScopeInclusionWithResolved(_ context.Context, entries []SetGrantRequest, resolvedSets []*storage.PermissionSet, defs capability.Definitions) error {
	if len(entries) == 0 {
		return nil
	}

	psServiceIDs := make(map[id.PermissionSetID]map[id.ServiceID]bool, len(resolvedSets))
	for _, ps := range resolvedSets {
		svcSet := make(map[id.ServiceID]bool)
		for _, entry := range ps.Capabilities {
			for _, serviceID := range defs[entry.CapabilityID].ServiceIDs() {
				svcSet[serviceID] = true
			}
		}
		psServiceIDs[ps.ID] = svcSet
	}

	for _, entry := range entries {
		validServices, ok := psServiceIDs[entry.PermissionSetID]
		if !ok {
			// PS was not resolved — it may have been deleted concurrently between
			// the earlier existence check and this GetByIDs call. Reject to avoid
			// persisting a grant that references a non-existent permission set.
			return fmt.Errorf("%w: permission set %s no longer exists",
				ErrInvalidServiceInclusion, entry.PermissionSetID)
		}
		for _, svcID := range entry.IncludedServiceIDs {
			if !validServices[svcID] {
				return fmt.Errorf("%w: service %s is not declared in permission set %s",
					ErrInvalidScopes, svcID, entry.PermissionSetID)
			}
		}
	}

	return nil
}

// AgentDelegation represents aggregated information about grants for a specific agent.
// This is used for the consent management UI to display active delegations.
type AgentDelegation struct {
	AgentID          id.AgentID `json:"agentId"`
	DisplayName      string     `json:"displayName"`
	LogoURL          *string    `json:"logoUrl,omitempty"`
	ActiveGrantCount int        `json:"activeGrantCount"`
	LastModifiedAt   time.Time  `json:"lastModifiedAt"`
	ExpiresAt        *time.Time `json:"expiresAt,omitempty"`
}

func sortAgentDelegations(delegations []AgentDelegation) {
	sort.Slice(delegations, func(i, j int) bool {
		if delegations[i].DisplayName != delegations[j].DisplayName {
			return delegations[i].DisplayName < delegations[j].DisplayName
		}
		return delegations[i].AgentID.String() < delegations[j].AgentID.String()
	})
}

// GrantView returns the read model of grant with its intents resolved (FR-007, FR-015): per
// granted set, the services its capabilities need and its capability selection, and whether the
// grant fails validity, so that it authorizes nothing until the user approves again.
func (s *Service) GrantView(ctx context.Context, grant *storage.UserGrant) (GrantView, error) {
	agent, err := s.agentRepo.Get(ctx, grant.AgentID)
	if err != nil {
		return GrantView{}, fmt.Errorf("grant view: load agent: %w", err)
	}
	resolved, err := servicescope.ResolveGrant(ctx, s.psService, s.capabilities, agent, grant.GrantedPermissionSets)
	if err != nil {
		return GrantView{}, fmt.Errorf("grant view: %w", err)
	}
	return newGrantView(agent, resolved), nil
}

// newGrantView builds the read model of a grant resolved for agent.
func newGrantView(agent *storage.Agent, resolved servicescope.ResolvedGrantEntries) GrantView {
	failure, _ := resolved.Validity(agent)
	entries := resolved.Entries()
	view := GrantView{
		IncludedServices:     make(map[id.PermissionSetID][]id.ServiceID, len(entries)),
		CapabilitySelections: make(map[id.PermissionSetID]CapabilitySelectionView, len(entries)),
		ReconsentRequired:    failure != servicescope.GrantValid,
	}
	for _, entry := range entries {
		view.IncludedServices[entry.PermissionSetID] = capability.IncludedServices(entry.GrantedCapabilityIDs, resolved.Definitions())
		view.CapabilitySelections[entry.PermissionSetID] = CapabilitySelectionView{
			Intent: entry.Intent, ResolvedCapabilityIDs: entry.GrantedCapabilityIDs,
		}
	}
	return view
}

// GetUserGrants retrieves all grants for a specific principal and agent.
// This is used for User Story 2 to display what permissions the user has already granted to an agent.
// Returns empty slice if no grants exist (not an error).
// Returns ErrAgentNotFound if the agent doesn't exist.
func (s *Service) GetUserGrants(ctx context.Context, principal id.Principal, agentID id.AgentID) ([]*storage.UserGrant, error) {
	// Verify agent exists first
	agent, err := s.agentRepo.Get(ctx, agentID)
	if err != nil {
		if errors.Is(err, ports.ErrNotFound) {
			return nil, ErrAgentNotFound
		}
		return nil, fmt.Errorf("failed to get agent: %w", err)
	}
	if agent == nil {
		return nil, ErrAgentNotFound
	}

	// Fetch grants for this principal and agent
	grants, err := s.grantQueries.ListByPrincipalAndAgent(ctx, principal, agentID)
	if err != nil {
		return nil, fmt.Errorf("failed to list grants: %w", err)
	}

	// Return copies to prevent external mutation
	result := make([]*storage.UserGrant, len(grants))
	for i, grant := range grants {
		result[i] = grant.Copy()
	}

	return result, nil
}

// GetAgentDelegations retrieves all agent delegations for a principal.
// Groups grants by agent_id and returns summary information for each agent.
// Returns empty slice if no grants exist (not an error).
func (s *Service) GetAgentDelegations(ctx context.Context, principal id.Principal) ([]AgentDelegation, error) {
	// Fetch all active grants for this principal
	grants, err := s.grantQueries.ListByPrincipal(ctx, principal)
	if err != nil {
		return nil, fmt.Errorf("failed to list grants: %w", err)
	}

	agentIDs := make([]id.AgentID, len(grants))
	for i, grant := range grants {
		agentIDs[i] = grant.AgentID
	}
	agents, err := s.agentRepo.GetByIDs(ctx, agentIDs)
	if err != nil {
		return nil, fmt.Errorf("failed to get agents: %w", err)
	}
	agentsByID := make(map[id.AgentID]*storage.Agent, len(agents))
	for _, agent := range agents {
		agentsByID[agent.ID] = agent
	}

	// Group grants by agent_id
	agentMap := make(map[id.AgentID]*AgentDelegation)

	for _, grant := range grants {
		delegation, exists := agentMap[grant.AgentID]
		if !exists {
			agent, ok := agentsByID[grant.AgentID]
			if !ok {
				continue
			}
			delegation = &AgentDelegation{
				AgentID:          grant.AgentID,
				DisplayName:      agent.DisplayName,
				LogoURL:          nil, // TODO: add logo_url field to Agent entity
				ActiveGrantCount: 0,
				LastModifiedAt:   grant.UpdatedAt,
				ExpiresAt:        grant.ValidUntil,
			}
			agentMap[grant.AgentID] = delegation
		}

		// Update delegation stats
		delegation.ActiveGrantCount++
		if grant.UpdatedAt.After(delegation.LastModifiedAt) {
			delegation.LastModifiedAt = grant.UpdatedAt
		}
		// Update ExpiresAt to the earliest expiration if multiple grants exist
		if grant.ValidUntil != nil {
			if delegation.ExpiresAt == nil || grant.ValidUntil.Before(*delegation.ExpiresAt) {
				delegation.ExpiresAt = grant.ValidUntil
			}
		}
	}

	// Convert map to slice
	delegations := make([]AgentDelegation, 0, len(agentMap))
	for _, delegation := range agentMap {
		delegations = append(delegations, *delegation)
	}

	sortAgentDelegations(delegations)

	return delegations, nil
}

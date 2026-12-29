package agents

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"slices"
	"time"

	"github.com/agentic-identity-broker/agentic-identity-broker/internal/domain/capability"
	"github.com/agentic-identity-broker/agentic-identity-broker/internal/domain/id"
	"github.com/agentic-identity-broker/agentic-identity-broker/internal/domain/model"
	"github.com/agentic-identity-broker/agentic-identity-broker/internal/domain/storage"
	"github.com/agentic-identity-broker/agentic-identity-broker/internal/ports"
)

// ErrAmbiguousClientID means more than one agent matches a client ID.
var ErrAmbiguousClientID = errors.New("client ID resolves to multiple agents")

// ErrInvalidExternalID marks an unusable agent-list filter.
var ErrInvalidExternalID = errors.New("invalid external_id")

// Service encapsulates agent business logic: client ID generation, uniqueness enforcement,
// and unambiguous client ID resolution. It sits between the HTTP handler and the repository,
// owning the policies that were previously scattered across the handler and builder.
type Service struct {
	repo                ports.AgentRepository
	serviceAccounts     ServiceAccountReader
	providerService     ServiceRequirementValidator
	permissionSets      PermissionSetResolver
	capabilities        capability.Resolver
	writeLock           ports.CapabilityModelWriteLock
	links               ports.AgentServiceAccountLinkLoader
	serviceRequirements ports.AgentServiceRequirementRepository
	logger              *slog.Logger
	multiAgentEnabled   bool
}

// ServiceRequirementValidator validates that service requirements reference existing services
// with valid scopes. Satisfied by *thirdparty.ThirdpartyOAuth2ProviderService.
type ServiceRequirementValidator interface {
	ValidateServiceRequirements(ctx context.Context, reqs []storage.ServiceRequirement) error
	// ValidateServiceRequirement checks the one requirement that a targeted change writes. For an
	// unknown service the error wraps ports.ErrRequiredServiceNotFound.
	ValidateServiceRequirement(ctx context.Context, requirement storage.ServiceRequirement) error
	// ResolveExistingServiceID resolves a UUID or a canonical ID. If no such service exists, the error
	// wraps ports.ErrRequiredServiceNotFound.
	ResolveExistingServiceID(ctx context.Context, reference string) (id.ServiceID, error)
}

// PermissionSetResolver loads the permission sets an agent declares. Agent writes check coverage
// against it under the capability-model write lock, so it must read storage, not a cache.
type PermissionSetResolver interface {
	GetByIDs(context.Context, []id.PermissionSetID) ([]*storage.PermissionSet, error)
}

// ServiceAccountReader resolves the exact service-owned account named by a link.
type ServiceAccountReader interface {
	Get(context.Context, id.ServiceID, id.ServiceAccountID) (*model.ServiceAccount, error)
}

// NewService creates a new agent domain service.
func NewService(
	repo ports.AgentRepository,
	providerService ServiceRequirementValidator,
	logger *slog.Logger,
	multiAgentEnabled bool,
	permissionSets PermissionSetResolver,
) *Service {
	if logger == nil {
		panic("agents.NewService: logger must not be nil")
	}
	return &Service{
		repo:              repo,
		permissionSets:    permissionSets,
		providerService:   providerService,
		logger:            logger,
		multiAgentEnabled: multiAgentEnabled,
	}
}

// WithServiceAccounts supplies the reader used to validate account-link ownership.
func (s *Service) WithServiceAccounts(accounts ServiceAccountReader) *Service {
	s.serviceAccounts = accounts
	return s
}

// WithServiceAccountLinks supplies the loader for the account links that admin reads present and
// that updates and reconciliation compare. Repository reads leave links unloaded.
func (s *Service) WithServiceAccountLinks(links ports.AgentServiceAccountLinkLoader) *Service {
	s.links = links
	return s
}

func (s *Service) loadServiceAccountLinks(ctx context.Context, agents ...*storage.Agent) error {
	if s.links == nil || len(agents) == 0 {
		return nil
	}
	return s.links.LoadServiceAccountLinks(ctx, agents)
}

// WithCapabilities sets the capability resolver used for capability-list validation and
// service-requirement coverage.
func (s *Service) WithCapabilities(capabilities capability.Resolver) *Service {
	s.capabilities = capabilities
	return s
}

// WithWriteLock serializes agent writes with permission-set, capability and grant writes, so the
// coverage and capability-list checks hold for the state each write commits against.
func (s *Service) WithWriteLock(lock ports.CapabilityModelWriteLock) *Service {
	s.writeLock = lock
	return s
}

// ResolveID accepts a UUID or a type-scoped canonical ID.
func (s *Service) ResolveID(ctx context.Context, value string) (id.AgentID, error) {
	if parsed, err := id.ParseAgentID(value); err == nil {
		return parsed, nil
	}
	repo, ok := s.repo.(ports.AgentCanonicalIDRepository)
	if !ok {
		return id.AgentID{}, storage.NewStorageError("ResolveAgentID", storage.ErrorKindNotFound, nil, "agent not found")
	}
	agent, err := repo.GetByCanonicalID(ctx, value)
	if err != nil {
		return id.AgentID{}, err
	}
	return agent.ID, nil
}

// Create validates and persists a new agent. When clientID is nil, the agent has no
// upstream client_id (local-minting or CIMD agents). When multiAgentEnabled is false,
// client_id uniqueness is enforced for agents that have one.
func (s *Service) Create(ctx context.Context, agent *storage.Agent) error {
	return ports.WithCapabilityModelWriteLock(ctx, s.writeLock, func(ctx context.Context) error {
		return s.create(ctx, agent)
	})
}

func (s *Service) create(ctx context.Context, agent *storage.Agent) error {
	if agent.ID.IsZero() {
		agent.ID = id.NewAgentID()
	}

	if err := agent.ValidateForCreate(); err != nil {
		return storage.NewStorageError("Create", storage.ErrorKindValidation, err, err.Error())
	}

	if err := s.validateServiceAccountLinks(ctx, agent); err != nil {
		return err
	}
	if err := s.validatePermissionSetCapabilities(ctx, agent); err != nil {
		return err
	}
	if err := s.providerService.ValidateServiceRequirements(ctx, agent.ServiceRequirements); err != nil {
		return err
	}

	if !s.multiAgentEnabled && agent.ClientID != nil {
		if err := s.checkClientIDUniqueness(ctx, *agent.ClientID, nil); err != nil {
			return err
		}
	}

	if err := s.repo.Create(ctx, agent); err != nil {
		return err
	}

	definition := (&storage.Agent{
		PermissionSets: agent.PermissionSets, ServiceRequirements: agent.ServiceRequirements,
		ServiceAccountLinks: agent.ServiceAccountLinks,
	}).Copy()
	s.logger.InfoContext(ctx, "agent created",
		"event", "agents.agent.created",
		"agent_id", agent.ID,
		"permission_sets", definition.PermissionSets,
		"service_requirements", definition.ServiceRequirements,
		"service_account_links", definition.ServiceAccountLinks)
	return nil
}

// UpdateInput carries explicit clear/presence instructions independently of nullable values.
type UpdateInput struct {
	IconSVGPresent     bool
	ClearClientID      bool
	CanonicalIDPresent bool
}

// Update validates and persists the effective definition, preserving omitted identities (ADR 017).
func (s *Service) Update(ctx context.Context, agentID id.AgentID, agent *storage.Agent, input UpdateInput) error {
	return ports.WithCapabilityModelWriteLock(ctx, s.writeLock, func(ctx context.Context) error {
		existing, err := s.GetWithServiceAccountLinks(ctx, agentID)
		if err != nil {
			return err
		}
		candidate, err := s.updateCandidate(ctx, existing, agent, input)
		if err != nil {
			return err
		}
		*agent = *candidate
		return s.persistUpdate(ctx, existing, agent)
	})
}

func (s *Service) updateCandidate(ctx context.Context, existing, desired *storage.Agent, input UpdateInput) (*storage.Agent, error) {
	agent := desired.Copy()
	agent.ID = existing.ID
	if agent.CanonicalID == nil && !input.CanonicalIDPresent {
		agent.CanonicalID = existing.CanonicalID
	}
	agent.CreatedAt = existing.CreatedAt
	if !input.IconSVGPresent {
		agent.IconSVG = existing.Copy().IconSVG
	}

	if input.ClearClientID {
		agent.ClientID = nil
	} else if agent.ClientID == nil {
		agent.ClientID = existing.ClientID
	}

	if err := agent.Validate(); err != nil {
		return nil, storage.NewStorageError("Update", storage.ErrorKindValidation, err, err.Error())
	}

	if err := s.validateServiceAccountLinks(ctx, agent); err != nil {
		return nil, err
	}
	if err := s.validatePermissionSetCapabilities(ctx, agent); err != nil {
		return nil, err
	}
	if err := s.providerService.ValidateServiceRequirements(ctx, agent.ServiceRequirements); err != nil {
		return nil, err
	}

	if !s.multiAgentEnabled && agent.ClientID != nil {
		if err := s.checkClientIDUniqueness(ctx, *agent.ClientID, &existing.ID); err != nil {
			return nil, err
		}
	}

	return agent, nil
}

func (s *Service) persistUpdate(ctx context.Context, existing, agent *storage.Agent) error {
	previous := existing.Copy()

	if err := s.repo.Update(ctx, agent); err != nil {
		return err
	}

	s.auditUpdate(ctx, previous, agent.Copy())
	return nil
}

// auditUpdate records one committed agent update. previous is the definition that the write
// replaced. Every write path uses it, so all updates have the same keys. The record keeps the
// values of definition, so the caller must not change them later.
func (s *Service) auditUpdate(ctx context.Context, previous, definition *storage.Agent) {
	s.logger.InfoContext(ctx, "agent updated",
		"event", "agents.agent.updated",
		"agent_id", definition.ID,
		"permission_sets", definition.PermissionSets,
		"service_requirements", definition.ServiceRequirements,
		"service_account_links", definition.ServiceAccountLinks,
		"previous_observed_service_account_links", previous.ServiceAccountLinks,
		"previous_observed_permission_sets", previous.PermissionSets,
		"previous_observed_service_requirements", previous.ServiceRequirements,
		"previous_observed_updated_at", previous.UpdatedAt.UTC().Format(time.RFC3339Nano))
}

// ResolveUniqueByClientID looks up an agent by client_id and verifies that the resolution
// is unambiguous — no other agent shares the same client_id. Used by the CEL resolver
// when multi_agent_client is disabled.
func (s *Service) ResolveUniqueByClientID(ctx context.Context, clientID id.ClientID) (*storage.Agent, error) {
	agent, err := s.repo.GetByClientID(ctx, clientID)
	if err != nil {
		return nil, fmt.Errorf("resolveAgentByClientID: %w", err)
	}

	dup, err := s.repo.ExistsOtherWithClientID(ctx, clientID, &agent.ID)
	if err != nil {
		return nil, fmt.Errorf("resolveAgentByClientID: duplicate check failed: %w", err)
	}
	if dup {
		return nil, fmt.Errorf("resolveAgentByClientID: %w", ErrAmbiguousClientID)
	}

	return agent, nil
}

// Get retrieves an agent by ID without its account links.
func (s *Service) Get(ctx context.Context, agentID id.AgentID) (*storage.Agent, error) {
	return s.repo.Get(ctx, agentID)
}

// GetWithServiceAccountLinks retrieves an agent by ID with its account links. Its requirements are
// those that the operations on single requirements return.
func (s *Service) GetWithServiceAccountLinks(ctx context.Context, agentID id.AgentID) (*storage.Agent, error) {
	get := s.repo.Get
	if s.serviceRequirements != nil {
		get = s.serviceRequirements.GetWithStoredRequirements
	}
	agent, err := get(ctx, agentID)
	if err != nil {
		return nil, err
	}
	if err := s.loadServiceAccountLinks(ctx, agent); err != nil {
		return nil, err
	}
	return agent, nil
}

// Delete removes an agent by ID.
func (s *Service) Delete(ctx context.Context, agentID id.AgentID) error {
	deleted, err := s.repo.Delete(ctx, agentID)
	if err != nil {
		return err
	}
	if deleted {
		s.logger.InfoContext(ctx, "agent deleted", "event", "agents.agent.deleted", "agent_id", agentID)
	}
	return nil
}

// List retrieves all agents with their account links.
func (s *Service) List(ctx context.Context) ([]*storage.Agent, error) {
	agents, err := s.repo.List(ctx)
	if err != nil {
		return nil, err
	}
	if err := s.loadServiceAccountLinks(ctx, agents...); err != nil {
		return nil, err
	}
	return agents, nil
}

// ListByExternalID rejects unusable filters before querying storage.
func (s *Service) ListByExternalID(ctx context.Context, externalID id.ExternalID) ([]*storage.Agent, error) {
	if err := validateExternalID(externalID); err != nil {
		return nil, err
	}
	agent, err := s.repo.GetByExternalID(ctx, externalID)
	if errors.Is(err, ports.ErrNotFound) {
		return []*storage.Agent{}, nil
	}
	if err != nil {
		return nil, err
	}
	if err := s.loadServiceAccountLinks(ctx, agent); err != nil {
		return nil, err
	}
	return []*storage.Agent{agent}, nil
}

func validateExternalID(externalID id.ExternalID) error {
	if err := storage.ValidateExternalID(externalID); err != nil {
		return invalidExternalID(err.Error())
	}
	return nil
}

func invalidExternalID(message string) error {
	return storage.NewStorageError("ValidateExternalID", storage.ErrorKindValidation, ErrInvalidExternalID, message)
}

func (s *Service) validateServiceAccountLinks(ctx context.Context, agent *storage.Agent) error {
	const operation = "ValidateAgent"
	for serviceID, accountID := range agent.ServiceAccountLinks {
		if s.serviceAccounts == nil {
			return storage.NewStorageError(operation, storage.ErrorKindValidation, nil,
				fmt.Sprintf("service_account_links[%s]: service account reader is required", serviceID))
		}
		account, err := s.serviceAccounts.Get(ctx, serviceID, accountID)
		if err != nil {
			var storageErr *storage.StorageError
			notFound := errors.Is(err, ports.ErrNotFound) || errors.As(err, &storageErr) && storageErr.Kind == storage.ErrorKindNotFound
			if !notFound {
				return fmt.Errorf("resolve service account link for service %s: %w", serviceID, err)
			}
		}
		if err != nil || account == nil || account.ID != accountID || account.ServiceID != serviceID {
			return storage.NewStorageError(operation, storage.ErrorKindValidation, ports.ErrServiceAccountLinkInvalid,
				fmt.Sprintf("service account %s is not an account of service %s", accountID, serviceID))
		}
	}
	return nil
}

// FR-019 requires every service requirement to be covered by a declared permission set.
// validatePermissionSetCapabilities checks each agent capability list against its resolved set
// (FR-005: a subset of the set that never relaxes a mandatory capability) and that the
// declared sets' effective capabilities cover every service requirement.
func (s *Service) validatePermissionSetCapabilities(ctx context.Context, agent *storage.Agent) error {
	const operation = "ValidateAgent"
	listsCapabilities := slices.ContainsFunc(agent.PermissionSets, func(entry storage.AgentPermissionSetEntry) bool { return entry.Capabilities != nil })
	if len(agent.ServiceRequirements) == 0 && !listsCapabilities && s.capabilities == nil {
		return nil
	}
	if s.permissionSets == nil || s.capabilities == nil {
		return storage.NewStorageError(operation, storage.ErrorKindValidation, nil, "permission set and capability resolvers are required for capability validation")
	}
	psIDs := make([]id.PermissionSetID, len(agent.PermissionSets))
	for i, entry := range agent.PermissionSets {
		psIDs[i] = entry.PermissionSetID
	}
	resolvedSets, err := s.permissionSets.GetByIDs(ctx, psIDs)
	if err != nil {
		return fmt.Errorf("failed to resolve permission sets for capability validation: %w", err)
	}
	sets := make(map[id.PermissionSetID]*storage.PermissionSet, len(resolvedSets))
	for _, set := range resolvedSets {
		sets[set.ID] = set
	}

	for i, entry := range agent.PermissionSets {
		set, ok := sets[entry.PermissionSetID]
		if !ok {
			message := fmt.Sprintf("permission_sets[%d]: permission set does not exist", i)
			if len(agent.ServiceRequirements) > 0 {
				message += "; service_requirements reference services not covered by any permission set"
			}
			return storage.NewStorageError(operation, storage.ErrorKindValidation, nil, message)
		}
		if entry.Capabilities == nil {
			continue
		}
		for j, listed := range entry.Capabilities {
			index := slices.IndexFunc(set.Capabilities, func(setEntry storage.CapabilityEntry) bool { return setEntry.CapabilityID == listed.CapabilityID })
			if index < 0 {
				return storage.NewStorageError(operation, storage.ErrorKindValidation, nil,
					fmt.Sprintf("permission_sets[%d].capabilities[%d]: capability %s is not in the permission set", i, j, listed.CapabilityID))
			}
			if set.Capabilities[index].RequirementType.IsMandatory() && !listed.RequirementType.IsMandatory() {
				return storage.NewStorageError(operation, storage.ErrorKindValidation, nil,
					fmt.Sprintf("permission_sets[%d].capabilities[%d]: capability %s is mandatory in the permission set and cannot be optional", i, j, listed.CapabilityID))
			}
		}
	}

	capabilityIDs := capability.ReferencedIDs(resolvedSets, nil)
	defs, err := capability.Resolve(ctx, s.capabilities, capabilityIDs)
	if err != nil {
		return err
	}
	for _, capabilityID := range capabilityIDs {
		if _, ok := defs[capabilityID]; !ok {
			return storage.NewStorageError(operation, storage.ErrorKindValidation, nil, fmt.Sprintf("capability %s does not exist", capabilityID))
		}
	}
	if len(agent.ServiceRequirements) == 0 {
		return nil
	}
	uncovered := capability.UncoveredRequirements(agent, sets, defs)
	if len(uncovered) > 0 {
		uncoveredIDs := make([]string, len(uncovered))
		for i, serviceID := range uncovered {
			uncoveredIDs[i] = serviceID.String()
		}
		return storage.NewStorageError(operation, storage.ErrorKindValidation, nil, fmt.Sprintf("service_requirements reference services not covered by any permission set: %v", uncoveredIDs))
	}
	if ungrantable := capability.UngrantableMandatorySets(agent, sets, defs); len(ungrantable) > 0 {
		index := slices.IndexFunc(agent.PermissionSets, func(entry storage.AgentPermissionSetEntry) bool { return entry.PermissionSetID == ungrantable[0] })
		return storage.NewStorageError(operation, storage.ErrorKindValidation, nil,
			fmt.Sprintf("permission_sets[%d]: mandatory permission set %s has no capability whose services are all among the service requirements, so consent could never grant it", index, ungrantable[0]))
	}
	return nil
}

// checkClientIDUniqueness returns an error if another agent already uses the given client_id.
// excludeAgentID exempts one agent from the check (self-update).
func (s *Service) checkClientIDUniqueness(ctx context.Context, clientID id.ClientID, excludeAgentID *id.AgentID) error {
	exists, err := s.repo.ExistsOtherWithClientID(ctx, clientID, excludeAgentID)
	if err != nil {
		return fmt.Errorf("failed to check client_id uniqueness: %w", err)
	}
	if exists {
		return storage.NewStorageError(
			"checkClientIDUniqueness",
			storage.ErrorKindConflict,
			nil,
			"agent with this client_id already exists",
		)
	}
	return nil
}

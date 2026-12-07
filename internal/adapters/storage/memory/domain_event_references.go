package memory

import (
	"context"

	"github.com/agentic-identity-broker/agentic-identity-broker/internal/domain/domainevent"
	"github.com/agentic-identity-broker/agentic-identity-broker/internal/domain/storage"
	"github.com/agentic-identity-broker/agentic-identity-broker/internal/ports"
)

// DomainEventReferenceReader resolves operator-defined display names from in-memory repositories.
type DomainEventReferenceReader struct {
	agents         ports.AgentRepository
	permissionSets ports.PermissionSetRepository
	providers      ports.ThirdpartyOAuth2ProviderRepository
}

// NewDomainEventReferenceReader wires the in-memory repositories queried for audit references.
func NewDomainEventReferenceReader(
	agents ports.AgentRepository,
	permissionSets ports.PermissionSetRepository,
	providers ports.ThirdpartyOAuth2ProviderRepository,
) *DomainEventReferenceReader {
	return &DomainEventReferenceReader{
		agents:         agents,
		permissionSets: permissionSets,
		providers:      providers,
	}
}

// GetReferences returns the current operator-defined display names for existing requested IDs.
func (r *DomainEventReferenceReader) GetReferences(ctx context.Context, lookup ports.DomainEventReferenceLookup) ([]domainevent.Reference, error) {
	const operation = "GetReferences"
	if err := ctx.Err(); err != nil {
		return nil, storage.NewStorageError(operation, storage.ErrorKindTimeout, err, "operation cancelled or timed out")
	}
	if len(lookup.AgentIDs) == 0 && len(lookup.PermissionSetIDs) == 0 && len(lookup.ServiceIDs) == 0 {
		return nil, nil
	}
	refs := make([]domainevent.Reference, 0, len(lookup.AgentIDs)+len(lookup.PermissionSetIDs)+len(lookup.ServiceIDs))
	if len(lookup.AgentIDs) > 0 && r.agents != nil {
		agents, err := r.agents.GetByIDs(ctx, lookup.AgentIDs)
		if err != nil {
			return nil, err
		}
		for _, agent := range agents {
			refs = append(refs, domainevent.AgentReference(agent.ID, agent.DisplayName))
		}
	}
	if len(lookup.PermissionSetIDs) > 0 && r.permissionSets != nil {
		permissionSets, err := r.permissionSets.GetByIDs(ctx, lookup.PermissionSetIDs)
		if err != nil {
			return nil, err
		}
		for _, ps := range permissionSets {
			refs = append(refs, domainevent.PermissionSetReference(ps.ID, ps.Name))
		}
	}
	if len(lookup.ServiceIDs) > 0 && r.providers != nil {
		providers, err := r.providers.GetByIDs(ctx, lookup.ServiceIDs)
		if err != nil {
			return nil, err
		}
		for _, provider := range providers {
			refs = append(refs, domainevent.ServiceReference(provider.ID, provider.DisplayName))
		}
	}
	return refs, nil
}

var _ ports.DomainEventReferenceReader = (*DomainEventReferenceReader)(nil)

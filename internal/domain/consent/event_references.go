package consent

import (
	"context"
	"errors"
	"log/slog"
	"maps"
	"slices"
	"time"

	"github.com/agentic-identity-broker/agentic-identity-broker/internal/domain/domainevent"
	"github.com/agentic-identity-broker/agentic-identity-broker/internal/domain/id"
	"github.com/agentic-identity-broker/agentic-identity-broker/internal/domain/storage"
)

const referenceReadTimeout = 250 * time.Millisecond

func (s *Service) grantRevocationReferences(ctx context.Context, grant *storage.UserGrant) domainevent.References {
	readCtx, cancel := context.WithTimeout(context.WithoutCancel(ctx), referenceReadTimeout)
	defer cancel()

	var refs []domainevent.Reference
	agents, err := s.agentRepo.GetByIDs(readCtx, []id.AgentID{grant.AgentID})
	if err != nil {
		s.warnReferenceRead(ctx, "agent", err)
	} else {
		for _, agent := range agents {
			refs = append(refs, domainevent.AgentReference(agent.ID, agent.DisplayName))
		}
	}
	if len(grant.GrantedPermissionSets) == 0 {
		return domainevent.NewReferences(refs)
	}

	permissionSetIDs := make([]id.PermissionSetID, 0, len(grant.GrantedPermissionSets))
	serviceIDs := make(map[id.ServiceID]struct{})
	for _, entry := range grant.GrantedPermissionSets {
		permissionSetIDs = append(permissionSetIDs, entry.PermissionSetID)
		for _, serviceID := range entry.IncludedServiceIDs {
			serviceIDs[serviceID] = struct{}{}
		}
	}

	permissionSets, err := s.psService.GetUncachedByIDs(readCtx, permissionSetIDs)
	s.warnReferenceRead(ctx, "permission_set", err)
	for _, set := range permissionSets {
		refs = append(refs, domainevent.PermissionSetReference(set.ID, set.Name))
	}
	if len(serviceIDs) > 0 {
		services, err := s.providerService.GetDisplayNamesByIDs(readCtx, slices.Collect(maps.Keys(serviceIDs)))
		s.warnReferenceRead(ctx, "service", err)
		for serviceID, name := range services {
			refs = append(refs, domainevent.ServiceReference(serviceID, name))
		}
	}
	return domainevent.NewReferences(refs)
}

func (s *Service) warnReferenceRead(ctx context.Context, referenceType string, err error) {
	if err != nil {
		s.logger.LogAttrs(ctx, slog.LevelWarn, "could not read event reference names",
			slog.String("reference_type", referenceType),
			slog.String("error_kind", string(referenceReadErrorKind(err))),
		)
	}
}

func referenceReadErrorKind(err error) storage.ErrorKind {
	if errors.Is(err, context.DeadlineExceeded) {
		return storage.ErrorKindTimeout
	}
	if storageErr, ok := errors.AsType[*storage.StorageError](err); ok {
		return storageErr.Kind
	}
	return storage.ErrorKindUnknown
}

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
	"github.com/agentic-identity-broker/agentic-identity-broker/internal/ports"
)

const referenceReadTimeout = 250 * time.Millisecond

func (s *Service) grantRevocationReferences(ctx context.Context, grant *storage.UserGrant) domainevent.References {
	if s.referenceReader == nil {
		return domainevent.References{}
	}
	lookup := ports.DomainEventReferenceLookup{
		AgentIDs: []id.AgentID{grant.AgentID},
	}
	if len(grant.GrantedPermissionSets) > 0 {
		lookup.PermissionSetIDs = make([]id.PermissionSetID, 0, len(grant.GrantedPermissionSets))
		serviceIDs := make(map[id.ServiceID]struct{})
		for _, entry := range grant.GrantedPermissionSets {
			lookup.PermissionSetIDs = append(lookup.PermissionSetIDs, entry.PermissionSetID)
			for _, serviceID := range entry.IncludedServiceIDs {
				serviceIDs[serviceID] = struct{}{}
			}
		}
		if len(serviceIDs) > 0 {
			lookup.ServiceIDs = slices.Collect(maps.Keys(serviceIDs))
		}
	}

	readCtx, cancel := context.WithTimeout(context.WithoutCancel(ctx), referenceReadTimeout)
	defer cancel()

	refs, err := s.referenceReader.GetReferences(readCtx, lookup)
	if err != nil {
		s.logger.LogAttrs(ctx, slog.LevelWarn, "could not read event reference names",
			slog.String("error_kind", string(referenceReadErrorKind(err))),
		)
		return domainevent.References{}
	}
	return domainevent.NewReferences(refs)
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

package consent

import (
	"context"
	"errors"
	"log/slog"
	"time"

	"github.com/agentic-identity-broker/agentic-identity-broker/internal/domain/capability"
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
	readCtx, cancel := context.WithTimeout(context.WithoutCancel(ctx), referenceReadTimeout)
	defer cancel()

	lookup := ports.DomainEventReferenceLookup{
		AgentIDs: []id.AgentID{grant.AgentID},
	}
	var capabilityIDs []id.CapabilityID
	for _, entry := range grant.GrantedPermissionSets {
		lookup.PermissionSetIDs = append(lookup.PermissionSetIDs, entry.PermissionSetID)
		capabilityIDs = append(capabilityIDs, entry.GrantedCapabilityIDs...)
	}
	if serviceIDs := s.grantedServiceIDs(ctx, readCtx, capabilityIDs); len(serviceIDs) > 0 {
		lookup.ServiceIDs = serviceIDs
	}

	refs, err := s.referenceReader.GetReferences(readCtx, lookup)
	if err != nil {
		s.logger.LogAttrs(ctx, slog.LevelWarn, "could not read event reference names",
			slog.String("error_kind", string(referenceReadErrorKind(err))),
		)
		return domainevent.References{}
	}
	return domainevent.NewReferences(refs)
}

// grantedServiceIDs returns the services the granted capabilities need. A resolution failure
// omits the service references rather than the whole audit record.
func (s *Service) grantedServiceIDs(ctx, readCtx context.Context, capabilityIDs []id.CapabilityID) []id.ServiceID {
	if len(capabilityIDs) == 0 {
		return nil
	}
	defs, err := capability.Resolve(readCtx, s.capabilities, capabilityIDs)
	if err != nil {
		s.logger.LogAttrs(ctx, slog.LevelWarn, "could not resolve granted capabilities for event references",
			slog.String("error_kind", string(referenceReadErrorKind(err))),
		)
		return nil
	}
	return capability.IncludedServices(capabilityIDs, defs)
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

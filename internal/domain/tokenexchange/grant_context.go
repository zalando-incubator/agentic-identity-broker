package tokenexchange

import (
	"context"
	"sort"
	"time"

	"github.com/agentic-identity-broker/agentic-identity-broker/internal/domain/capability"
	"github.com/agentic-identity-broker/agentic-identity-broker/internal/domain/id"
	"github.com/agentic-identity-broker/agentic-identity-broker/internal/domain/storage"
)

func projectGrantContext(ctx context.Context, d *ResolvedGrant, canonicalReader ServiceCanonicalIDReader) (*GrantContext, error) {
	serviceIDs := make([]id.ServiceID, 0)
	seen := make(map[id.ServiceID]bool)
	for _, entry := range d.Grant.GrantedPermissionSets {
		for _, svcID := range capability.IncludedServices(entry.GrantedCapabilityIDs, d.Capabilities) {
			if !seen[svcID] {
				seen[svcID] = true
				serviceIDs = append(serviceIDs, svcID)
			}
		}
	}
	canonicalIDs, err := canonicalReader.CanonicalIDs(ctx, serviceIDs)
	if err != nil {
		return nil, err
	}
	// The resolved service keeps the canonical ID read during resolution, even when unset,
	// so a concurrent rename cannot give one UUID two names in the same permit.
	canonicalID := func(svcID id.ServiceID) string {
		if svcID == d.Service.ID {
			return deref(d.Service.CanonicalID)
		}
		return canonicalIDs[svcID]
	}

	result := &GrantContext{
		SubjectCategory: d.SubjectCategory,
		Agent:           GrantEntityRef{ID: d.Agent.ID.String(), CanonicalID: deref(d.Agent.CanonicalID)},
		Resource: GrantResource{
			ServiceID:   d.Service.ID.String(),
			CanonicalID: deref(d.Service.CanonicalID),
			ResourceURI: d.ResourceURI,
			Scopes:      sortedCopy(d.EffectiveScopes),
		},
		Grant: GrantDetails{
			ID:        d.Grant.ID.String(),
			UpdatedAt: d.Grant.UpdatedAt.UTC().Format(time.RFC3339Nano),
		},
		PermissionSets:      make([]GrantPermissionSet, 0, len(d.Grant.GrantedPermissionSets)),
		GrantedCapabilities: grantedCapabilityRefs(d.Grant.GrantedPermissionSets, d.Capabilities),
	}
	if d.SubjectCategory == id.SubjectCategoryAgent {
		version := d.Grant.Version
		result.Grant.Version = &version
	} else {
		result.Subject = &GrantSubject{ID: string(d.Principal)}
	}
	if d.Grant.ValidUntil != nil {
		result.Grant.ValidUntil = d.Grant.ValidUntil.UTC().Format(time.RFC3339Nano)
	}
	for _, entry := range d.Grant.GrantedPermissionSets {
		ps := d.PermissionSets[entry.PermissionSetID]
		included := capability.IncludedServices(entry.GrantedCapabilityIDs, d.Capabilities)
		projected := GrantPermissionSet{
			ID:       entry.PermissionSetID.String(),
			Services: make([]GrantService, 0, len(included)),
		}
		if ps != nil {
			projected.CanonicalID = deref(ps.CanonicalID)
		}
		contributions := make(map[id.ServiceID][]string)
		for _, capabilityID := range entry.GrantedCapabilityIDs {
			for _, ss := range d.Capabilities[capabilityID].ServiceScopes {
				contributions[ss.ServiceID] = append(contributions[ss.ServiceID], ss.Scopes...)
			}
		}
		for _, svcID := range included {
			projected.Services = append(projected.Services, GrantService{
				ID:          svcID.String(),
				CanonicalID: canonicalID(svcID),
				Scopes:      sortedCopy(contributions[svcID]),
			})
		}
		result.PermissionSets = append(result.PermissionSets, projected)
	}
	return result, nil
}

// grantedCapabilityRefs returns one reference per granted capability, de-duplicated by ID
// and sorted bytewise by canonical ID.
func grantedCapabilityRefs(entries []storage.GrantedPermissionSetEntry, defs capability.Definitions) []GrantEntityRef {
	refs := make([]GrantEntityRef, 0)
	seen := make(map[id.CapabilityID]bool)
	for _, entry := range entries {
		for _, capabilityID := range entry.GrantedCapabilityIDs {
			if seen[capabilityID] {
				continue
			}
			seen[capabilityID] = true
			refs = append(refs, GrantEntityRef{ID: capabilityID.String(), CanonicalID: defs[capabilityID].CanonicalID})
		}
	}
	sort.Slice(refs, func(i, j int) bool { return refs[i].CanonicalID < refs[j].CanonicalID })
	return refs
}

func deref(value *string) string {
	if value == nil {
		return ""
	}
	return *value
}

func sortedCopy(values []string) []string {
	out := make([]string, 0, len(values))
	seen := make(map[string]bool, len(values))
	for _, v := range values {
		if !seen[v] {
			seen[v] = true
			out = append(out, v)
		}
	}
	sort.Strings(out)
	return out
}

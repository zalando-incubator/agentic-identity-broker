package admin

import (
	"context"
	"errors"
	"fmt"

	"github.com/agentic-identity-broker/agentic-identity-broker/internal/domain/capability"
	"github.com/agentic-identity-broker/agentic-identity-broker/internal/domain/id"
	"github.com/agentic-identity-broker/agentic-identity-broker/internal/domain/storage"
)

// CapabilityReferences resolves capability references at the HTTP boundary.
type CapabilityReferences interface {
	ResolveCapabilityID(ctx context.Context, value string) (id.CapabilityID, error)
	CanonicalIDs(ctx context.Context, ids []id.CapabilityID) (map[id.CapabilityID]string, error)
	Definitions(ctx context.Context, ids []id.CapabilityID) (capability.Definitions, error)
}

// CapabilityEntryRequest is one capability entry of a permission set or agent entry.
type CapabilityEntryRequest struct {
	CapabilityID    string `json:"capability_id"`
	RequirementType string `json:"requirement_type"`
}

// CapabilityEntryResponse is one capability entry in a response. CanonicalID is always present
// because it is the capability's policy key.
type CapabilityEntryResponse struct {
	CapabilityID    string `json:"capability_id"`
	CanonicalID     string `json:"canonical_id"`
	RequirementType string `json:"requirement_type"`
}

// AgentCapabilityEntryResponse is one capability entry of an agent permission-set declaration.
type AgentCapabilityEntryResponse struct {
	CapabilityID    string `json:"capability_id"`
	RequirementType string `json:"requirement_type"`
}

// referenceResolutionError is a failure to resolve a reference other than an unknown or invalid
// reference, such as a storage outage.
type referenceResolutionError struct{ err error }

func (e referenceResolutionError) Error() string { return e.err.Error() }

func (e referenceResolutionError) Unwrap() error { return e.err }

// unknownReference reports whether a resolver error means that the reference is unknown or
// invalid, as opposed to a failure to look it up.
func unknownReference(err error) bool {
	var storageErr *storage.StorageError
	return errors.As(err, &storageErr) && (storageErr.Kind == storage.ErrorKindNotFound || storageErr.Kind == storage.ErrorKindValidation)
}

// capabilityEntryIDs returns the capability IDs of entries in order.
func capabilityEntryIDs(entries []storage.CapabilityEntry) []id.CapabilityID {
	ids := make([]id.CapabilityID, len(entries))
	for i, entry := range entries {
		ids[i] = entry.CapabilityID
	}
	return ids
}

func convertCapabilityEntries(ctx context.Context, refs CapabilityReferences, reqs []CapabilityEntryRequest, path string) ([]storage.CapabilityEntry, error) {
	entries := make([]storage.CapabilityEntry, len(reqs))
	seen := make(map[id.CapabilityID]int, len(reqs))
	for i, req := range reqs {
		if req.CapabilityID == "" {
			return nil, fmt.Errorf("%s[%d]: capability_id is required", path, i)
		}
		var (
			capabilityID id.CapabilityID
			err          error
		)
		if refs != nil {
			capabilityID, err = refs.ResolveCapabilityID(ctx, req.CapabilityID)
		} else {
			capabilityID, err = id.ParseCapabilityID(req.CapabilityID)
		}
		if err != nil {
			if refs != nil && !unknownReference(err) {
				return nil, referenceResolutionError{err: err}
			}
			return nil, fmt.Errorf("%s[%d]: unknown capability_id %q", path, i, req.CapabilityID)
		}
		requirement := storage.RequirementType(req.RequirementType)
		if !requirement.Valid() {
			return nil, fmt.Errorf("%s[%d]: invalid requirement_type %q", path, i, req.RequirementType)
		}
		if previous, duplicate := seen[capabilityID]; duplicate {
			return nil, fmt.Errorf("%s[%d]: duplicate capability_id %q, also at index %d", path, i, req.CapabilityID, previous)
		}
		seen[capabilityID] = i
		entries[i] = storage.CapabilityEntry{CapabilityID: capabilityID, RequirementType: requirement}
	}
	return entries, nil
}

func capabilityCanonicalIDs(ctx context.Context, refs CapabilityReferences, ids []id.CapabilityID) (map[id.CapabilityID]string, error) {
	if refs == nil || len(ids) == 0 {
		return map[id.CapabilityID]string{}, nil
	}
	return refs.CanonicalIDs(ctx, ids)
}

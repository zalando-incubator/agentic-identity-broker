// Package capabilitytest builds permission-set and grant fixtures for tests.
package capabilitytest

import (
	"github.com/agentic-identity-broker/agentic-identity-broker/internal/domain/id"
	"github.com/agentic-identity-broker/agentic-identity-broker/internal/domain/storage"
)

// Catalog builds fixture grant entries.
type Catalog struct{}

// New returns an empty catalog.
func New() *Catalog {
	return &Catalog{}
}

// Grant returns a grant entry of setID that includes services.
func (c *Catalog) Grant(setID id.PermissionSetID, services ...id.ServiceID) storage.GrantedPermissionSetEntry {
	return storage.GrantedPermissionSetEntry{PermissionSetID: setID, IncludedServiceIDs: append([]id.ServiceID{}, services...)}
}

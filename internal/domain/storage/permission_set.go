package storage

import (
	"errors"
	"fmt"
	"time"

	"github.com/agentic-identity-broker/agentic-identity-broker/internal/domain/id"
	"github.com/agentic-identity-broker/agentic-identity-broker/internal/domain/model"
)

// ServiceScope is one service of a permission set's per-service view: the union of the scopes
// its capabilities need on ServiceID, mandatory when any capability needing the service is.
type ServiceScope struct {
	ServiceID       id.ServiceID
	Scopes          []string
	RequirementType RequirementType
}

// PermissionSet is an admin-defined bundle of capabilities, each mandatory or optional.
type PermissionSet struct {
	ID               id.PermissionSetID `json:"id" db:"id"`
	CanonicalID      *string            `json:"canonical_id,omitempty" db:"canonical_id"`
	ClearCanonicalID bool               `json:"-" db:"-"`
	Name             string             `json:"name" db:"name"`
	Description      string             `json:"description" db:"description"`
	Capabilities     []CapabilityEntry  `json:"capabilities" db:"-"`
	// ServiceScopes is the per-service view of Capabilities that permissionset.Service fills on
	// read. It is never stored.
	ServiceScopes  []ServiceScope       `json:"-" db:"-"`
	ObjectMetadata model.ObjectMetadata `json:"-" db:"-"`
	CreatedAt      time.Time            `json:"created_at" db:"created_at"`
	UpdatedAt      time.Time            `json:"updated_at" db:"updated_at"`
}

// validateCommon validates fields shared between Validate and ValidateForCreate.
func (ps *PermissionSet) validateCommon() error {
	if err := ValidateCanonicalID(ps.CanonicalID); err != nil {
		return err
	}
	if err := ps.ObjectMetadata.Validate(); err != nil {
		return err
	}

	if ps.Name == "" {
		return errors.New("name is required")
	}
	if len(ps.Name) > 255 {
		return fmt.Errorf("name exceeds 255 characters (got %d)", len(ps.Name))
	}
	if ps.Description == "" {
		return errors.New("description is required")
	}

	if err := ValidateCapabilityEntries(ps.Capabilities); err != nil {
		return err
	}

	return nil
}

// Validate performs validation on the PermissionSet entity.
func (ps *PermissionSet) Validate() error {
	if ps.ID.IsZero() {
		return errors.New("permission set ID cannot be empty")
	}
	return ps.validateCommon()
}

// ValidateForCreate validates a permission set before creation.
// ID will be generated, so it may be empty.
func (ps *PermissionSet) ValidateForCreate() error {
	return ps.validateCommon()
}

// Copy creates a deep copy of the PermissionSet.
func (ps *PermissionSet) Copy() *PermissionSet {
	if ps == nil {
		return nil
	}

	copy := &PermissionSet{
		ID:             ps.ID,
		Name:           ps.Name,
		Description:    ps.Description,
		ObjectMetadata: ps.ObjectMetadata,
		CreatedAt:      ps.CreatedAt,
		UpdatedAt:      ps.UpdatedAt,
	}

	if ps.CanonicalID != nil {
		canonicalID := *ps.CanonicalID
		copy.CanonicalID = &canonicalID
	}

	copy.Capabilities = CopyCapabilityEntries(ps.Capabilities)
	if ps.ServiceScopes != nil {
		copy.ServiceScopes = make([]ServiceScope, len(ps.ServiceScopes))
		for i, ss := range ps.ServiceScopes {
			copy.ServiceScopes[i] = ServiceScope{ServiceID: ss.ServiceID, Scopes: append([]string(nil), ss.Scopes...), RequirementType: ss.RequirementType}
		}
	}

	return copy
}

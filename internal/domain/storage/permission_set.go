package storage

import (
	"errors"
	"fmt"
	"time"

	"github.com/agentic-identity-broker/agentic-identity-broker/internal/domain/id"
	"github.com/agentic-identity-broker/agentic-identity-broker/internal/domain/model"
)

// PermissionSet is an admin-defined bundle of capabilities, each mandatory or optional.
type PermissionSet struct {
	ID               id.PermissionSetID   `json:"id" db:"id"`
	CanonicalID      *string              `json:"canonical_id,omitempty" db:"canonical_id"`
	ClearCanonicalID bool                 `json:"-" db:"-"`
	Name             string               `json:"name" db:"name"`
	Description      string               `json:"description" db:"description"`
	Capabilities     []CapabilityEntry    `json:"capabilities" db:"-"`
	ObjectMetadata   model.ObjectMetadata `json:"-" db:"-"`
	// ObjectMetadataProvided is false when an update omitted metadata, which keeps the stored
	// value. It is never persisted.
	ObjectMetadataProvided bool      `json:"-" db:"-"`
	CreatedAt              time.Time `json:"created_at" db:"created_at"`
	UpdatedAt              time.Time `json:"updated_at" db:"updated_at"`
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
		ID:                     ps.ID,
		Name:                   ps.Name,
		Description:            ps.Description,
		ObjectMetadata:         ps.ObjectMetadata,
		ObjectMetadataProvided: ps.ObjectMetadataProvided,
		CreatedAt:              ps.CreatedAt,
		UpdatedAt:              ps.UpdatedAt,
	}

	if ps.CanonicalID != nil {
		canonicalID := *ps.CanonicalID
		copy.CanonicalID = &canonicalID
	}

	copy.Capabilities = CopyCapabilityEntries(ps.Capabilities)

	return copy
}

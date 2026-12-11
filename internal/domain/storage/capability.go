package storage

import (
	"errors"
	"fmt"
	"slices"
	"time"

	"github.com/agentic-identity-broker/agentic-identity-broker/internal/domain/canonical"
	"github.com/agentic-identity-broker/agentic-identity-broker/internal/domain/id"
	"github.com/agentic-identity-broker/agentic-identity-broker/internal/domain/model"
)

// CapabilityServiceScope pairs one service with the scopes a capability needs on it.
type CapabilityServiceScope struct {
	ServiceID id.ServiceID `json:"service_id"`
	Scopes    []string     `json:"scopes"`
}

// Capability is a named unit of access that a user can grant. Its canonical ID and its set of
// services are fixed after creation; scopes within a service may change.
type Capability struct {
	ID            id.CapabilityID          `json:"id"`
	GroupID       id.CapabilityGroupID     `json:"group_id"`
	CanonicalID   string                   `json:"canonical_id"`
	Name          string                   `json:"name"`
	Description   string                   `json:"description"`
	ReadOnly      bool                     `json:"read_only"`
	ServiceScopes []CapabilityServiceScope `json:"service_scopes"`
	// ObjectMetadata is Admin-only and has no runtime effect.
	ObjectMetadata model.ObjectMetadata `json:"-"`
	// ObjectMetadataProvided is false when an update omitted metadata, which keeps the stored
	// value. It is never persisted.
	ObjectMetadataProvided bool `json:"-"`
}

// ServiceIDs returns the capability's services in definition order.
func (c Capability) ServiceIDs() []id.ServiceID {
	ids := make([]id.ServiceID, len(c.ServiceScopes))
	for i, scope := range c.ServiceScopes {
		ids[i] = scope.ServiceID
	}
	return ids
}

// ScopesFor returns the capability's scopes for serviceID and whether it needs that service.
func (c Capability) ScopesFor(serviceID id.ServiceID) ([]string, bool) {
	for _, scope := range c.ServiceScopes {
		if scope.ServiceID == serviceID {
			return scope.Scopes, true
		}
	}
	return nil, false
}

// CapabilityGroup is the aggregate root that owns capabilities.
type CapabilityGroup struct {
	ID           id.CapabilityGroupID `json:"id"`
	CanonicalID  *string              `json:"canonical_id,omitempty"`
	Name         string               `json:"name"`
	Description  string               `json:"description"`
	Capabilities []Capability         `json:"capabilities"`
	// ObjectMetadata is Admin-only and has no runtime effect.
	ObjectMetadata model.ObjectMetadata `json:"-"`
	// ObjectMetadataProvided is false when an update omitted metadata, which keeps the stored
	// value. It is never persisted.
	ObjectMetadataProvided bool      `json:"-"`
	CreatedAt              time.Time `json:"created_at"`
	UpdatedAt              time.Time `json:"updated_at"`
}

// CapabilityEntry references a capability with a requirement type, in a permission set or an
// agent's permission-set entry.
type CapabilityEntry struct {
	CapabilityID    id.CapabilityID `json:"capability_id"`
	RequirementType RequirementType `json:"requirement_type"`
}

// AgentReference identifies an agent's state as read when a permission-set update was
// validated. It is never persisted.
type AgentReference struct {
	AgentID   id.AgentID
	UpdatedAt time.Time
}

// Validate validates a stored group: the group ID and every capability ID must be set.
func (g *CapabilityGroup) Validate() error {
	if g.ID.IsZero() {
		return errors.New("capability group ID cannot be empty")
	}
	for i, capability := range g.Capabilities {
		if capability.ID.IsZero() {
			return fmt.Errorf("capabilities[%d]: id is required", i)
		}
	}
	return g.validateCommon()
}

// ValidateForCreate validates a group before creation; IDs may be absent.
func (g *CapabilityGroup) ValidateForCreate() error {
	return g.validateCommon()
}

func (g *CapabilityGroup) validateCommon() error {
	if err := ValidateCanonicalID(g.CanonicalID); err != nil {
		return err
	}
	if err := validateNameAndDescription(g.Name, g.Description); err != nil {
		return err
	}
	if err := g.ObjectMetadata.Validate(); err != nil {
		return err
	}
	if len(g.Capabilities) == 0 {
		return errors.New("at least one capability is required")
	}
	seenIDs := map[id.CapabilityID]int{}
	seenCanonical := map[string]int{}
	for i := range g.Capabilities {
		capability := &g.Capabilities[i]
		if err := capability.validate(); err != nil {
			return fmt.Errorf("capabilities[%d]: %w", i, err)
		}
		if !capability.ID.IsZero() {
			if prev, ok := seenIDs[capability.ID]; ok {
				return fmt.Errorf("duplicate capability id %q at indices %d and %d", capability.ID, prev, i)
			}
			seenIDs[capability.ID] = i
		}
		if prev, ok := seenCanonical[capability.CanonicalID]; ok {
			return fmt.Errorf("duplicate capability canonical_id %q at indices %d and %d", capability.CanonicalID, prev, i)
		}
		seenCanonical[capability.CanonicalID] = i
	}
	return nil
}

func (c *Capability) validate() error {
	if c.CanonicalID == "" {
		return errors.New("canonical_id is required")
	}
	if err := canonical.Validate(&c.CanonicalID); err != nil {
		return err
	}
	if err := validateNameAndDescription(c.Name, c.Description); err != nil {
		return err
	}
	if err := c.ObjectMetadata.Validate(); err != nil {
		return err
	}
	if len(c.ServiceScopes) == 0 {
		return errors.New("at least one service scope is required")
	}
	seenServices := map[id.ServiceID]int{}
	for i, scope := range c.ServiceScopes {
		if scope.ServiceID.IsZero() {
			return fmt.Errorf("service_scopes[%d]: service_id is required", i)
		}
		if prev, ok := seenServices[scope.ServiceID]; ok {
			return fmt.Errorf("duplicate service_id %q at indices %d and %d", scope.ServiceID, prev, i)
		}
		seenServices[scope.ServiceID] = i
		seenScopes := map[string]bool{}
		for _, value := range scope.Scopes {
			if value == "" {
				return fmt.Errorf("service_scopes[%d]: scope cannot be empty", i)
			}
			if seenScopes[value] {
				return fmt.Errorf("service_scopes[%d]: duplicate scope %q", i, value)
			}
			seenScopes[value] = true
		}
	}
	return nil
}

func validateNameAndDescription(name, description string) error {
	if name == "" {
		return errors.New("name is required")
	}
	if len(name) > 255 {
		return fmt.Errorf("name exceeds 255 characters (got %d)", len(name))
	}
	if description == "" {
		return errors.New("description is required")
	}
	return nil
}

// ValidateCapabilityEntries checks a non-empty capability entry list without duplicates.
func ValidateCapabilityEntries(entries []CapabilityEntry) error {
	if len(entries) == 0 {
		return errors.New("at least one capability entry is required")
	}
	seen := map[id.CapabilityID]int{}
	for i, entry := range entries {
		if entry.CapabilityID.IsZero() {
			return fmt.Errorf("capabilities[%d]: capability_id is required", i)
		}
		if entry.RequirementType == "" {
			return fmt.Errorf("capabilities[%d]: requirement_type is required", i)
		}
		if !entry.RequirementType.Valid() {
			return fmt.Errorf("capabilities[%d]: invalid requirement_type %q", i, entry.RequirementType)
		}
		if prev, ok := seen[entry.CapabilityID]; ok {
			return fmt.Errorf("duplicate capability_id %q at indices %d and %d", entry.CapabilityID, prev, i)
		}
		seen[entry.CapabilityID] = i
	}
	return nil
}

// Copy returns a deep copy of the capability.
func (c Capability) Copy() Capability {
	copied := c
	if c.ServiceScopes != nil {
		copied.ServiceScopes = make([]CapabilityServiceScope, len(c.ServiceScopes))
		for i, scope := range c.ServiceScopes {
			copied.ServiceScopes[i] = CapabilityServiceScope{ServiceID: scope.ServiceID, Scopes: slices.Clone(scope.Scopes)}
		}
	}
	return copied
}

// Copy returns a deep copy of the group.
func (g *CapabilityGroup) Copy() *CapabilityGroup {
	if g == nil {
		return nil
	}
	copied := *g
	if g.CanonicalID != nil {
		canonicalID := *g.CanonicalID
		copied.CanonicalID = &canonicalID
	}
	if g.Capabilities != nil {
		copied.Capabilities = make([]Capability, len(g.Capabilities))
		for i := range g.Capabilities {
			copied.Capabilities[i] = g.Capabilities[i].Copy()
		}
	}
	return &copied
}

// CopyCapabilityEntries returns a copy of entries that preserves nil.
func CopyCapabilityEntries(entries []CapabilityEntry) []CapabilityEntry {
	if entries == nil {
		return nil
	}
	return append([]CapabilityEntry{}, entries...)
}

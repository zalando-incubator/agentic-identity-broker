package storage

import (
	"errors"
	"fmt"
	"time"

	"github.com/agentic-identity-broker/agentic-identity-broker/internal/domain/id"
)

// GrantedPermissionSetEntry pairs a granted permission set with the capabilities of that set
// the grant holds, in exactly one of two forms: explicit capability IDs, or Full intent, which
// resolves at read time to the agent's current effective capabilities of the set. Included
// services are derived from the resolved capabilities.
type GrantedPermissionSetEntry struct {
	PermissionSetID      id.PermissionSetID `json:"permission_set_id"`
	GrantedCapabilityIDs []id.CapabilityID  `json:"granted_capability_ids,omitempty"`
	Full                 bool               `json:"full,omitempty"`
}

// UserGrant represents a user delegating specific permissions to an agent
// for one or more third-party OAuth2 services.
type UserGrant struct {
	ID                    id.GrantID                  `json:"id" db:"id"`
	Principal             id.Principal                `json:"principal" db:"principal"`
	AgentID               id.AgentID                  `json:"agent_id" db:"agent_id"`
	ValidUntil            *time.Time                  `json:"valid_until,omitempty" db:"valid_until"`
	GrantedPermissionSets []GrantedPermissionSetEntry `json:"granted_permission_sets" db:"granted_permission_sets"`
	CreatedAt             time.Time                   `json:"created_at" db:"created_at"`
	UpdatedAt             time.Time                   `json:"updated_at" db:"updated_at"`
}

// Validate performs validation on the UserGrant entity.
func (g *UserGrant) Validate() error {
	// Required fields
	if g.ID.IsZero() {
		return errors.New("grant ID cannot be empty")
	}
	if g.Principal.IsZero() {
		return errors.New("principal is required")
	}
	if g.AgentID.IsZero() {
		return errors.New("agent_id is required")
	}

	// valid_until must be in future if provided
	if g.ValidUntil != nil && g.ValidUntil.Before(time.Now()) {
		return errors.New("valid_until must be in the future")
	}

	// Validate each granted permission set entry
	for i, entry := range g.GrantedPermissionSets {
		if entry.PermissionSetID.IsZero() {
			return fmt.Errorf("granted_permission_sets[%d]: permission_set_id is required", i)
		}
		if err := entry.validateCapabilities(i); err != nil {
			return err
		}
	}

	return nil
}

// ValidateForCreate validates a grant before creation.
func (g *UserGrant) ValidateForCreate() error {
	if g.Principal.IsZero() {
		return errors.New("principal is required")
	}
	if g.AgentID.IsZero() {
		return errors.New("agent_id is required")
	}

	if g.ValidUntil != nil && g.ValidUntil.Before(time.Now()) {
		return errors.New("valid_until must be in the future")
	}

	for i, entry := range g.GrantedPermissionSets {
		if entry.PermissionSetID.IsZero() {
			return fmt.Errorf("granted_permission_sets[%d]: permission_set_id is required", i)
		}
		if err := entry.validateCapabilities(i); err != nil {
			return err
		}
	}

	return nil
}

// IsActive returns true if the grant is currently active (not expired).
func (g *UserGrant) IsActive() bool {
	// Indefinite grant (valid_until = null)
	if g.ValidUntil == nil {
		return true
	}
	// Active if not yet expired
	return g.ValidUntil.After(time.Now())
}

// Copy creates a deep copy of the UserGrant.
func (g *UserGrant) Copy() *UserGrant {
	if g == nil {
		return nil
	}

	copy := &UserGrant{
		ID:        g.ID,
		Principal: g.Principal,
		AgentID:   g.AgentID,
		CreatedAt: g.CreatedAt,
		UpdatedAt: g.UpdatedAt,
	}

	if g.ValidUntil != nil {
		validUntil := *g.ValidUntil
		copy.ValidUntil = &validUntil
	}

	// Deep copy granted permission sets
	if g.GrantedPermissionSets != nil {
		copy.GrantedPermissionSets = make([]GrantedPermissionSetEntry, len(g.GrantedPermissionSets))
		for i, entry := range g.GrantedPermissionSets {
			copy.GrantedPermissionSets[i] = GrantedPermissionSetEntry{
				PermissionSetID:      entry.PermissionSetID,
				GrantedCapabilityIDs: append([]id.CapabilityID(nil), entry.GrantedCapabilityIDs...),
				Full:                 entry.Full,
			}
		}
	}

	return copy
}

func (e GrantedPermissionSetEntry) validateCapabilities(index int) error {
	if e.Full {
		if len(e.GrantedCapabilityIDs) > 0 {
			return fmt.Errorf("granted_permission_sets[%d]: a full entry must not list granted_capability_ids", index)
		}
		return nil
	}
	if len(e.GrantedCapabilityIDs) == 0 {
		return fmt.Errorf("granted_permission_sets[%d]: at least one granted_capability_id is required", index)
	}
	seen := make(map[id.CapabilityID]bool, len(e.GrantedCapabilityIDs))
	for j, capabilityID := range e.GrantedCapabilityIDs {
		if capabilityID.IsZero() {
			return fmt.Errorf("granted_permission_sets[%d].granted_capability_ids[%d]: capability ID is required", index, j)
		}
		if seen[capabilityID] {
			return fmt.Errorf("granted_permission_sets[%d].granted_capability_ids[%d]: duplicate capability ID %q", index, j, capabilityID)
		}
		seen[capabilityID] = true
	}
	return nil
}

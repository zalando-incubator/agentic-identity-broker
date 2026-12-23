package storage

import (
	"errors"
	"fmt"
	"time"

	"github.com/agentic-identity-broker/agentic-identity-broker/internal/domain/id"
)

// GrantRevision identifies one persisted grant incarnation and version.
type GrantRevision struct {
	GrantID id.GrantID
	Version int64
}

// GrantedPermissionSetEntry pairs a granted permission set with the capabilities of that set
// the grant holds. Included services are derived from the capabilities.
type GrantedPermissionSetEntry struct {
	PermissionSetID      id.PermissionSetID `json:"permission_set_id"`
	GrantedCapabilityIDs []id.CapabilityID  `json:"granted_capability_ids"`
}

// UserGrant represents a user delegating specific permissions to an agent
// for one or more third-party OAuth2 services.
type UserGrant struct {
	PrincipalKind         id.PrincipalKind            `json:"-" db:"principal_kind"`
	Version               int64                       `json:"-" db:"version"`
	ID                    id.GrantID                  `json:"id" db:"id"`
	Principal             id.Principal                `json:"principal" db:"principal"`
	AgentID               id.AgentID                  `json:"agent_id" db:"agent_id"`
	ValidUntil            *time.Time                  `json:"valid_until,omitempty" db:"valid_until"`
	GrantedPermissionSets []GrantedPermissionSetEntry `json:"granted_permission_sets" db:"granted_permission_sets"`
	CreatedAt             time.Time                   `json:"created_at" db:"created_at"`
	UpdatedAt             time.Time                   `json:"updated_at" db:"updated_at"`
}

// Validate checks a grant before a write, not when reading potentially expired state.
func (g *UserGrant) Validate() error {
	if g.ID.IsZero() {
		return errors.New("grant ID cannot be empty")
	}
	return g.ValidateForCreate()
}

// ValidateForCreate validates a grant before creation.
func (g *UserGrant) ValidateForCreate() error {
	if g.Principal.IsZero() {
		return errors.New("principal is required")
	}
	if g.AgentID.IsZero() {
		return errors.New("agent_id is required")
	}

	if err := g.validateOwnership(); err != nil {
		return err
	}

	if g.ValidUntil != nil && !g.ValidUntil.After(time.Now()) {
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

func (g *UserGrant) validateOwnership() error {
	if err := g.PrincipalKind.Validate(); err != nil {
		return err
	}
	if g.PrincipalKind == id.PrincipalKindAgent && g.Principal.String() != g.AgentID.String() {
		return errors.New("agent principal must equal agent_id")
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

// ExpiredAt reports whether the grant has expired at now: from its valid_until instant on. An
// indefinite grant never expires.
func (g *UserGrant) ExpiredAt(now time.Time) bool {
	return g.ValidUntil != nil && !now.Before(*g.ValidUntil)
}

// Copy creates a deep copy of the UserGrant.
func (g *UserGrant) Copy() *UserGrant {
	if g == nil {
		return nil
	}

	copy := &UserGrant{
		ID:            g.ID,
		PrincipalKind: g.PrincipalKind,
		Version:       g.Version,
		Principal:     g.Principal,
		AgentID:       g.AgentID,
		CreatedAt:     g.CreatedAt,
		UpdatedAt:     g.UpdatedAt,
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
			}
		}
	}

	return copy
}

func (e GrantedPermissionSetEntry) validateCapabilities(index int) error {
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

package storage

import (
	"strings"
	"testing"

	"github.com/agentic-identity-broker/agentic-identity-broker/internal/domain/id"
	"github.com/agentic-identity-broker/agentic-identity-broker/internal/domain/model"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func validCapabilityGroup() *CapabilityGroup {
	return &CapabilityGroup{
		ID:          id.NewCapabilityGroupID(),
		Name:        "Google Calendar",
		Description: "Calendar access",
		Capabilities: []Capability{
			{ID: id.NewCapabilityID(), CanonicalID: "google-calendar-view", Name: "View calendar", Description: "Read events", ReadOnly: true,
				ServiceScopes: []CapabilityServiceScope{{ServiceID: id.NewServiceID(), Scopes: []string{"calendar.readonly"}}}},
			{ID: id.NewCapabilityID(), CanonicalID: "google-calendar-edit", Name: "Edit calendar", Description: "Write events",
				ServiceScopes: []CapabilityServiceScope{{ServiceID: id.NewServiceID(), Scopes: []string{"calendar.events"}}}},
		},
	}
}

func TestCapabilityGroup_Validate(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name    string
		mutate  func(*CapabilityGroup)
		wantErr string
	}{
		{"valid", func(*CapabilityGroup) {}, ""},
		{"zero group id", func(g *CapabilityGroup) { g.ID = id.CapabilityGroupID{} }, "capability group ID cannot be empty"},
		{"zero capability id", func(g *CapabilityGroup) { g.Capabilities[0].ID = id.CapabilityID{} }, "id is required"},
		{"invalid group canonical id", func(g *CapabilityGroup) { bad := "a b"; g.CanonicalID = &bad }, "canonical_id"},
		{"group name missing", func(g *CapabilityGroup) { g.Name = "" }, "name is required"},
		{"group name too long", func(g *CapabilityGroup) { g.Name = strings.Repeat("n", 256) }, "name exceeds 255"},
		{"group description missing", func(g *CapabilityGroup) { g.Description = "" }, "description is required"},
		{"no capabilities", func(g *CapabilityGroup) { g.Capabilities = nil }, "at least one capability is required"},
		{"capability canonical id missing", func(g *CapabilityGroup) { g.Capabilities[0].CanonicalID = "" }, "canonical_id is required"},
		{"capability canonical id uuid-shaped", func(g *CapabilityGroup) { g.Capabilities[0].CanonicalID = id.NewCapabilityID().String() }, "UUID-shaped"},
		{"capability canonical id not url-safe", func(g *CapabilityGroup) { g.Capabilities[0].CanonicalID = "view/calendar" }, "canonical_id must be"},
		{"capability canonical id too long", func(g *CapabilityGroup) { g.Capabilities[0].CanonicalID = strings.Repeat("c", 129) }, "canonical_id must be"},
		{"duplicate canonical id", func(g *CapabilityGroup) { g.Capabilities[1].CanonicalID = g.Capabilities[0].CanonicalID }, "duplicate capability canonical_id"},
		{"duplicate capability id", func(g *CapabilityGroup) { g.Capabilities[1].ID = g.Capabilities[0].ID }, "duplicate capability id"},
		{"capability name missing", func(g *CapabilityGroup) { g.Capabilities[0].Name = "" }, "name is required"},
		{"capability description missing", func(g *CapabilityGroup) { g.Capabilities[0].Description = "" }, "description is required"},
		{"no service scopes", func(g *CapabilityGroup) { g.Capabilities[0].ServiceScopes = nil }, "at least one service scope is required"},
		{"zero service", func(g *CapabilityGroup) { g.Capabilities[0].ServiceScopes[0].ServiceID = id.ServiceID{} }, "service_id is required"},
		{"duplicate service", func(g *CapabilityGroup) {
			g.Capabilities[0].ServiceScopes = append(g.Capabilities[0].ServiceScopes, g.Capabilities[0].ServiceScopes[0])
		}, "duplicate service_id"},
		{"blank scope", func(g *CapabilityGroup) { g.Capabilities[0].ServiceScopes[0].Scopes = []string{""} }, "scope cannot be empty"},
		{"duplicate scope", func(g *CapabilityGroup) { g.Capabilities[0].ServiceScopes[0].Scopes = []string{"a", "a"} }, "duplicate scope"},
		{"scope-less service is allowed", func(g *CapabilityGroup) { g.Capabilities[0].ServiceScopes[0].Scopes = nil }, ""},
		{"group metadata is allowed", func(g *CapabilityGroup) {
			g.ObjectMetadata = model.RestoreObjectMetadata(map[string]string{"team.example.com/owner": "calendar"}, map[string]string{"note": "x"})
		}, ""},
		{"invalid group metadata", func(g *CapabilityGroup) {
			g.ObjectMetadata = model.RestoreObjectMetadata(nil, map[string]string{"note": "\x00"})
		}, "metadata.annotations contains an invalid value"},
		{"invalid capability metadata", func(g *CapabilityGroup) {
			g.Capabilities[1].ObjectMetadata = model.RestoreObjectMetadata(map[string]string{"bad key": "v"}, nil)
		}, "capabilities[1]: metadata.labels contains an invalid key"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			group := validCapabilityGroup()
			tt.mutate(group)
			err := group.Validate()
			if tt.wantErr == "" {
				require.NoError(t, err)
				return
			}
			require.Error(t, err)
			assert.Contains(t, err.Error(), tt.wantErr)
		})
	}
}

func TestCapabilityGroup_ValidateForCreateAllowsAbsentIDs(t *testing.T) {
	group := validCapabilityGroup()
	group.ID = id.CapabilityGroupID{}
	group.Capabilities[0].ID = id.CapabilityID{}
	group.Capabilities[1].ID = id.CapabilityID{}
	require.NoError(t, group.ValidateForCreate())
	require.Error(t, group.Validate())
}

func TestCapabilityGroup_CopyIsDeep(t *testing.T) {
	canonicalID := "google-calendar"
	group := validCapabilityGroup()
	group.CanonicalID = &canonicalID
	copied := group.Copy()
	*copied.CanonicalID = "other"
	copied.Capabilities[0].ServiceScopes[0].Scopes[0] = "changed"
	copied.Capabilities[1].Name = "changed"
	assert.Equal(t, "google-calendar", *group.CanonicalID)
	assert.Equal(t, "calendar.readonly", group.Capabilities[0].ServiceScopes[0].Scopes[0])
	assert.Equal(t, "Edit calendar", group.Capabilities[1].Name)
	assert.Nil(t, (*CapabilityGroup)(nil).Copy())
}

// A scope-less service's empty scope list stays empty, as PostgreSQL returns it, so audit
// records render it as [] rather than null.
func TestCapability_CopyKeepsEmptyScopes(t *testing.T) {
	capability := Capability{ServiceScopes: []CapabilityServiceScope{
		{ServiceID: id.NewServiceID(), Scopes: []string{}},
		{ServiceID: id.NewServiceID()},
	}}
	copied := capability.Copy()
	assert.NotNil(t, copied.ServiceScopes[0].Scopes)
	assert.Empty(t, copied.ServiceScopes[0].Scopes)
	assert.Nil(t, copied.ServiceScopes[1].Scopes)
}

func TestCapability_ScopesFor(t *testing.T) {
	serviceID := id.NewServiceID()
	capability := Capability{ServiceScopes: []CapabilityServiceScope{{ServiceID: serviceID, Scopes: []string{"read"}}}}
	scopes, ok := capability.ScopesFor(serviceID)
	assert.True(t, ok)
	assert.Equal(t, []string{"read"}, scopes)
	_, ok = capability.ScopesFor(id.NewServiceID())
	assert.False(t, ok)
	assert.Equal(t, []id.ServiceID{serviceID}, capability.ServiceIDs())
}

func TestCapabilityGroup_CopyKeepsObjectMetadata(t *testing.T) {
	groupMetadata := model.RestoreObjectMetadata(map[string]string{"domain": "calendar"}, nil)
	capabilityMetadata := model.RestoreObjectMetadata(nil, map[string]string{"gitops.example.com/source": "calendar.yaml"})
	group := validCapabilityGroup()
	group.ObjectMetadata = groupMetadata
	group.Capabilities[0].ObjectMetadata = capabilityMetadata

	copied := group.Copy()

	assert.True(t, copied.ObjectMetadata.Equal(groupMetadata))
	assert.True(t, copied.Capabilities[0].ObjectMetadata.Equal(capabilityMetadata))
	assert.True(t, copied.Capabilities[1].ObjectMetadata.IsEmpty())
}

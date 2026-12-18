package storage

import (
	"encoding/json"
	"testing"
	"time"

	"github.com/agentic-identity-broker/agentic-identity-broker/internal/domain/id"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestUserGrant_Validate(t *testing.T) {
	future := time.Now().Add(24 * time.Hour)
	past := time.Now().Add(-24 * time.Hour)
	psID := id.NewPermissionSetID()
	capID := id.NewCapabilityID()

	tests := []struct {
		name    string
		grant   *UserGrant
		wantErr string
	}{
		{
			name: "valid grant with expiration",
			grant: &UserGrant{
				ID:         id.MustParseGrantID("750e8400-e29b-41d4-a716-446655440002"),
				Principal:  id.Principal("user123@example.com"),
				AgentID:    id.MustParseAgentID("550e8400-e29b-41d4-a716-446655440000"),
				ValidUntil: &future,
				GrantedPermissionSets: []GrantedPermissionSetEntry{
					{PermissionSetID: psID, GrantedCapabilityIDs: []id.CapabilityID{capID}},
				},
			},
			wantErr: "",
		},
		{
			name: "valid grant without expiration (indefinite)",
			grant: &UserGrant{
				ID:         id.MustParseGrantID("750e8400-e29b-41d4-a716-446655440002"),
				Principal:  id.Principal("user123@example.com"),
				AgentID:    id.MustParseAgentID("550e8400-e29b-41d4-a716-446655440000"),
				ValidUntil: nil,
				GrantedPermissionSets: []GrantedPermissionSetEntry{
					{PermissionSetID: psID, GrantedCapabilityIDs: []id.CapabilityID{capID}},
				},
			},
			wantErr: "",
		},
		{
			name: "multiple permission sets with multiple services",
			grant: &UserGrant{
				ID:        id.MustParseGrantID("750e8400-e29b-41d4-a716-446655440002"),
				Principal: id.Principal("user123@example.com"),
				AgentID:   id.MustParseAgentID("550e8400-e29b-41d4-a716-446655440000"),
				GrantedPermissionSets: []GrantedPermissionSetEntry{
					{PermissionSetID: id.NewPermissionSetID(), GrantedCapabilityIDs: []id.CapabilityID{id.NewCapabilityID(), id.NewCapabilityID()}},
					{PermissionSetID: id.NewPermissionSetID(), GrantedCapabilityIDs: []id.CapabilityID{id.NewCapabilityID()}},
				},
			},
			wantErr: "",
		},
		{
			name: "missing ID",
			grant: &UserGrant{
				Principal: id.Principal("user123@example.com"),
				AgentID:   id.MustParseAgentID("550e8400-e29b-41d4-a716-446655440000"),
				GrantedPermissionSets: []GrantedPermissionSetEntry{
					{PermissionSetID: psID, GrantedCapabilityIDs: []id.CapabilityID{capID}},
				},
			},
			wantErr: "grant ID cannot be empty",
		},
		{
			name: "missing principal",
			grant: &UserGrant{
				ID:      id.MustParseGrantID("750e8400-e29b-41d4-a716-446655440002"),
				AgentID: id.MustParseAgentID("550e8400-e29b-41d4-a716-446655440000"),
				GrantedPermissionSets: []GrantedPermissionSetEntry{
					{PermissionSetID: psID, GrantedCapabilityIDs: []id.CapabilityID{capID}},
				},
			},
			wantErr: "principal is required",
		},
		{
			name: "missing agent_id",
			grant: &UserGrant{
				ID:        id.MustParseGrantID("750e8400-e29b-41d4-a716-446655440002"),
				Principal: id.Principal("user123@example.com"),
				GrantedPermissionSets: []GrantedPermissionSetEntry{
					{PermissionSetID: psID, GrantedCapabilityIDs: []id.CapabilityID{capID}},
				},
			},
			wantErr: "agent_id is required",
		},
		{
			name: "valid_until in the past",
			grant: &UserGrant{
				ID:         id.MustParseGrantID("750e8400-e29b-41d4-a716-446655440002"),
				Principal:  id.Principal("user123@example.com"),
				AgentID:    id.MustParseAgentID("550e8400-e29b-41d4-a716-446655440000"),
				ValidUntil: &past,
				GrantedPermissionSets: []GrantedPermissionSetEntry{
					{PermissionSetID: psID, GrantedCapabilityIDs: []id.CapabilityID{capID}},
				},
			},
			wantErr: "valid_until must be in the future",
		},
		{
			name: "no permission sets (allowed - agent may have only optional requirements)",
			grant: &UserGrant{
				ID:                    id.MustParseGrantID("750e8400-e29b-41d4-a716-446655440002"),
				Principal:             id.Principal("user123@example.com"),
				AgentID:               id.MustParseAgentID("550e8400-e29b-41d4-a716-446655440000"),
				GrantedPermissionSets: []GrantedPermissionSetEntry{},
			},
			wantErr: "",
		},
		{
			name: "entry with empty included_service_ids",
			grant: &UserGrant{
				ID:        id.MustParseGrantID("750e8400-e29b-41d4-a716-446655440002"),
				Principal: id.Principal("user123@example.com"),
				AgentID:   id.MustParseAgentID("550e8400-e29b-41d4-a716-446655440000"),
				GrantedPermissionSets: []GrantedPermissionSetEntry{
					{PermissionSetID: psID, GrantedCapabilityIDs: []id.CapabilityID{}},
				},
			},
			wantErr: "at least one granted_capability_id is required",
		},
		{
			name: "entry with duplicate granted capability",
			grant: &UserGrant{
				ID:        id.MustParseGrantID("750e8400-e29b-41d4-a716-446655440002"),
				Principal: id.Principal("user123@example.com"),
				AgentID:   id.MustParseAgentID("550e8400-e29b-41d4-a716-446655440000"),
				GrantedPermissionSets: []GrantedPermissionSetEntry{
					{PermissionSetID: psID, GrantedCapabilityIDs: []id.CapabilityID{capID, capID}},
				},
			},
			wantErr: "duplicate capability ID",
		},
		{
			name: "entry with zero granted capability",
			grant: &UserGrant{
				ID:        id.MustParseGrantID("750e8400-e29b-41d4-a716-446655440002"),
				Principal: id.Principal("user123@example.com"),
				AgentID:   id.MustParseAgentID("550e8400-e29b-41d4-a716-446655440000"),
				GrantedPermissionSets: []GrantedPermissionSetEntry{
					{PermissionSetID: psID, GrantedCapabilityIDs: []id.CapabilityID{{}}},
				},
			},
			wantErr: "capability ID is required",
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			tt.grant.PrincipalKind = id.PrincipalKindHuman
			err := tt.grant.Validate()
			if tt.wantErr != "" {
				require.Error(t, err)
				assert.Contains(t, err.Error(), tt.wantErr)
			} else {
				require.NoError(t, err)
			}
		})
	}
}

func TestUserGrant_OwnershipValidation(t *testing.T) {
	agentID := id.NewAgentID()
	future := time.Now().Add(time.Hour)
	past := time.Now().Add(-time.Hour)
	for _, tc := range []struct {
		name      string
		kind      id.PrincipalKind
		principal id.Principal
		expiry    *time.Time
		wantErr   string
	}{
		{"human", id.PrincipalKindHuman, "alice", nil, ""},
		{"UUID-looking human", id.PrincipalKindHuman, id.Principal(agentID.String()), nil, ""},
		{"agent", id.PrincipalKindAgent, id.Principal(agentID.String()), &future, ""},
		{"missing kind", "", "alice", nil, "principal kind"},
		{"unknown kind", "machine", "alice", nil, "principal kind"},
		{"agent principal mismatch", id.PrincipalKindAgent, id.Principal(id.NewAgentID().String()), nil, "principal must equal agent_id"},
		{"human expired write", id.PrincipalKindHuman, "alice", &past, "valid_until must be in the future"},
		{"agent expired write", id.PrincipalKindAgent, id.Principal(agentID.String()), &past, "valid_until must be in the future"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			grant := &UserGrant{ID: id.NewGrantID(), PrincipalKind: tc.kind, Principal: tc.principal, AgentID: agentID, ValidUntil: tc.expiry}
			for _, validate := range []func() error{grant.Validate, grant.ValidateForCreate} {
				if tc.wantErr == "" {
					require.NoError(t, validate(), "version is assigned by the repository, not the caller")
				} else {
					require.ErrorContains(t, validate(), tc.wantErr)
				}
			}
			if tc.expiry == &past {
				stored := grant.Copy()
				assert.Equal(t, grant, stored, "expired grants remain readable and copyable")
				assert.False(t, stored.IsActive())
			}
		})
	}
}

func TestUserGrant_CopyOwnership(t *testing.T) {
	for _, kind := range []id.PrincipalKind{id.PrincipalKindHuman, id.PrincipalKindAgent} {
		t.Run(string(kind), func(t *testing.T) {
			agentID := id.NewAgentID()
			expiry := time.Now().Add(time.Hour)
			grant := &UserGrant{
				ID: id.NewGrantID(), PrincipalKind: kind, Principal: id.Principal(agentID.String()), AgentID: agentID,
				Version: 7, ValidUntil: &expiry, CreatedAt: time.Now(), UpdatedAt: time.Now(),
				GrantedPermissionSets: []GrantedPermissionSetEntry{{PermissionSetID: id.NewPermissionSetID(), GrantedCapabilityIDs: []id.CapabilityID{id.NewCapabilityID()}}},
			}
			copied := grant.Copy()
			require.Equal(t, grant, copied)
			copied.GrantedPermissionSets[0].GrantedCapabilityIDs[0] = id.NewCapabilityID()
			copied.GrantedPermissionSets[0].PermissionSetID = id.NewPermissionSetID()
			*copied.ValidUntil = expiry.Add(time.Hour)
			assert.NotEqual(t, grant.GrantedPermissionSets, copied.GrantedPermissionSets)
			assert.NotEqual(t, grant.ValidUntil, copied.ValidUntil)
			assert.Equal(t, kind, grant.PrincipalKind)
			assert.Equal(t, int64(7), grant.Version)
		})
	}
}

func TestUserGrant_IsActive(t *testing.T) {
	future := time.Now().Add(24 * time.Hour)
	past := time.Now().Add(-24 * time.Hour)

	tests := []struct {
		name   string
		grant  *UserGrant
		active bool
	}{
		{
			name: "indefinite grant is active",
			grant: &UserGrant{
				ValidUntil: nil,
			},
			active: true,
		},
		{
			name: "future expiration is active",
			grant: &UserGrant{
				ValidUntil: &future,
			},
			active: true,
		},
		{
			name: "past expiration is not active",
			grant: &UserGrant{
				ValidUntil: &past,
			},
			active: false,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			assert.Equal(t, tt.active, tt.grant.IsActive())
		})
	}
}

func TestUserGrant_Copy(t *testing.T) {
	future := time.Now().Add(24 * time.Hour)
	ps1 := id.NewPermissionSetID()
	ps2 := id.NewPermissionSetID()
	cap1 := id.NewCapabilityID()
	cap2 := id.NewCapabilityID()

	original := &UserGrant{
		ID:         id.MustParseGrantID("750e8400-e29b-41d4-a716-446655440002"),
		Principal:  id.Principal("user123@example.com"),
		AgentID:    id.MustParseAgentID("550e8400-e29b-41d4-a716-446655440000"),
		ValidUntil: &future,
		GrantedPermissionSets: []GrantedPermissionSetEntry{
			{PermissionSetID: ps1, GrantedCapabilityIDs: []id.CapabilityID{cap1}},
			{PermissionSetID: ps2, GrantedCapabilityIDs: []id.CapabilityID{cap1, cap2}},
		},
	}

	cp := original.Copy()

	// Verify equality
	assert.Equal(t, original.ID, cp.ID)
	assert.Equal(t, original.Principal, cp.Principal)
	assert.Equal(t, original.AgentID, cp.AgentID)
	assert.Len(t, cp.GrantedPermissionSets, len(original.GrantedPermissionSets))

	// Verify deep copy of ValidUntil
	*cp.ValidUntil = time.Now().Add(48 * time.Hour)
	assert.NotEqual(t, original.ValidUntil.Unix(), cp.ValidUntil.Unix())

	// Verify slice independence
	assert.Equal(t, original.GrantedPermissionSets[0].PermissionSetID, cp.GrantedPermissionSets[0].PermissionSetID)
	assert.Equal(t, original.GrantedPermissionSets[1].GrantedCapabilityIDs, cp.GrantedPermissionSets[1].GrantedCapabilityIDs)
}

func TestUserGrant_Copy_Nil(t *testing.T) {
	var grant *UserGrant
	cp := grant.Copy()
	assert.Nil(t, cp)
}

func TestUserGrant_ValidateForCreate(t *testing.T) {
	future := time.Now().Add(24 * time.Hour)
	psID := id.NewPermissionSetID()
	capID := id.NewCapabilityID()

	tests := []struct {
		name    string
		grant   *UserGrant
		wantErr string
	}{
		{
			name: "valid grant for creation",
			grant: &UserGrant{
				Principal:  id.Principal("user123@example.com"),
				AgentID:    id.MustParseAgentID("550e8400-e29b-41d4-a716-446655440000"),
				ValidUntil: &future,
				GrantedPermissionSets: []GrantedPermissionSetEntry{
					{PermissionSetID: psID, GrantedCapabilityIDs: []id.CapabilityID{capID}},
				},
			},
			wantErr: "",
		},
		{
			name: "missing principal",
			grant: &UserGrant{
				AgentID: id.MustParseAgentID("550e8400-e29b-41d4-a716-446655440000"),
				GrantedPermissionSets: []GrantedPermissionSetEntry{
					{PermissionSetID: psID, GrantedCapabilityIDs: []id.CapabilityID{capID}},
				},
			},
			wantErr: "principal is required",
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			tt.grant.PrincipalKind = id.PrincipalKindHuman
			err := tt.grant.ValidateForCreate()
			if tt.wantErr != "" {
				require.Error(t, err)
				assert.Contains(t, err.Error(), tt.wantErr)
			} else {
				require.NoError(t, err)
			}
		})
	}
}

func TestGrantedPermissionSetEntry_Forms(t *testing.T) {
	psID := id.NewPermissionSetID()
	capID := id.NewCapabilityID()

	tests := []struct {
		name    string
		entry   GrantedPermissionSetEntry
		wantErr string
	}{
		{"explicit form", GrantedPermissionSetEntry{PermissionSetID: psID, GrantedCapabilityIDs: []id.CapabilityID{capID}}, ""},
		{"full intent", GrantedPermissionSetEntry{PermissionSetID: psID, Intent: GrantIntentFull}, ""},
		{"read-only intent", GrantedPermissionSetEntry{PermissionSetID: psID, Intent: GrantIntentReadOnly}, ""},
		{"intent with capability IDs", GrantedPermissionSetEntry{PermissionSetID: psID, Intent: GrantIntentReadOnly, GrantedCapabilityIDs: []id.CapabilityID{capID}},
			"an intent entry must not list granted_capability_ids"},
		{"intent with an empty list", GrantedPermissionSetEntry{PermissionSetID: psID, Intent: GrantIntentFull, GrantedCapabilityIDs: []id.CapabilityID{}}, ""},
		{"unknown intent", GrantedPermissionSetEntry{PermissionSetID: psID, Intent: "write_only"}, `unknown intent "write_only"`},
		{"neither form", GrantedPermissionSetEntry{PermissionSetID: psID}, "at least one granted_capability_id is required"},
		{"intent without a permission set", GrantedPermissionSetEntry{Intent: GrantIntentFull}, "permission_set_id is required"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			grant := &UserGrant{
				ID:                    id.NewGrantID(),
				PrincipalKind:         id.PrincipalKindHuman,
				Principal:             id.Principal("user123@example.com"),
				AgentID:               id.NewAgentID(),
				GrantedPermissionSets: []GrantedPermissionSetEntry{tt.entry},
			}
			for _, validate := range []func() error{grant.Validate, grant.ValidateForCreate} {
				err := validate()
				if tt.wantErr == "" {
					require.NoError(t, err)
					continue
				}
				require.Error(t, err)
				assert.Contains(t, err.Error(), tt.wantErr)
			}
		})
	}
}

func TestUserGrant_CopyKeepsIntent(t *testing.T) {
	original := &UserGrant{
		ID:        id.NewGrantID(),
		Principal: id.Principal("user123@example.com"),
		AgentID:   id.NewAgentID(),
		GrantedPermissionSets: []GrantedPermissionSetEntry{
			{PermissionSetID: id.NewPermissionSetID(), Intent: GrantIntentReadOnly},
			{PermissionSetID: id.NewPermissionSetID(), GrantedCapabilityIDs: []id.CapabilityID{id.NewCapabilityID()}},
		},
	}

	cp := original.Copy()

	assert.Equal(t, original.GrantedPermissionSets, cp.GrantedPermissionSets)
	assert.Equal(t, GrantIntentReadOnly, cp.GrantedPermissionSets[0].Intent)
	assert.False(t, cp.GrantedPermissionSets[1].HasIntent())
}

func TestGrantedPermissionSetEntry_JSON(t *testing.T) {
	psID := id.MustParsePermissionSetID("770e8400-e29b-41d4-a716-446655440001")
	capID := id.MustParseCapabilityID("9a7e0000-0000-4000-8000-000000000001")

	full, err := json.Marshal(GrantedPermissionSetEntry{PermissionSetID: psID, Intent: GrantIntentFull})
	require.NoError(t, err)
	assert.JSONEq(t, `{"permission_set_id":"770e8400-e29b-41d4-a716-446655440001","intent":"full"}`, string(full))

	readOnly, err := json.Marshal(GrantedPermissionSetEntry{PermissionSetID: psID, Intent: GrantIntentReadOnly})
	require.NoError(t, err)
	assert.JSONEq(t, `{"permission_set_id":"770e8400-e29b-41d4-a716-446655440001","intent":"read_only"}`, string(readOnly))

	explicit, err := json.Marshal(GrantedPermissionSetEntry{PermissionSetID: psID, GrantedCapabilityIDs: []id.CapabilityID{capID}})
	require.NoError(t, err)
	assert.JSONEq(t, `{"permission_set_id":"770e8400-e29b-41d4-a716-446655440001","granted_capability_ids":["9a7e0000-0000-4000-8000-000000000001"]}`, string(explicit))
}

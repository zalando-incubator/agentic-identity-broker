package storage

import (
	"testing"

	"github.com/agentic-identity-broker/agentic-identity-broker/internal/domain/id"
	"github.com/agentic-identity-broker/agentic-identity-broker/internal/domain/model"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestPermissionSet_ValidateCapabilities(t *testing.T) {
	t.Parallel()

	capabilityID := id.NewCapabilityID()
	tests := []struct {
		name    string
		entries []CapabilityEntry
		wantErr string
	}{
		{"one mandatory entry", []CapabilityEntry{{CapabilityID: capabilityID, RequirementType: RequirementTypeMandatory}}, ""},
		{"mandatory and optional", []CapabilityEntry{{CapabilityID: capabilityID, RequirementType: RequirementTypeMandatory}, {CapabilityID: id.NewCapabilityID(), RequirementType: RequirementTypeOptional}}, ""},
		{"nil list", nil, "at least one capability entry is required"},
		{"empty list", []CapabilityEntry{}, "at least one capability entry is required"},
		{"zero capability", []CapabilityEntry{{RequirementType: RequirementTypeOptional}}, "capability_id is required"},
		{"missing requirement type", []CapabilityEntry{{CapabilityID: capabilityID}}, "requirement_type is required"},
		{"invalid requirement type", []CapabilityEntry{{CapabilityID: capabilityID, RequirementType: "sometimes"}}, "invalid requirement_type"},
		{"duplicate entry", []CapabilityEntry{{CapabilityID: capabilityID, RequirementType: RequirementTypeMandatory}, {CapabilityID: capabilityID, RequirementType: RequirementTypeOptional}}, "duplicate capability_id"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			ps := &PermissionSet{Name: "Calendar", Description: "Calendar access", Capabilities: tt.entries}
			err := ps.ValidateForCreate()
			if tt.wantErr == "" {
				require.NoError(t, err)
				return
			}
			require.Error(t, err)
			assert.Contains(t, err.Error(), tt.wantErr)
		})
	}
}

func TestPermissionSet_CopyIsDeep(t *testing.T) {
	ps := &PermissionSet{ID: id.NewPermissionSetID(), Name: "Read", Description: "Read",
		Capabilities: []CapabilityEntry{{CapabilityID: id.NewCapabilityID(), RequirementType: RequirementTypeOptional}}}
	copied := ps.Copy()
	copied.Capabilities[0].RequirementType = RequirementTypeMandatory
	assert.Equal(t, RequirementTypeOptional, ps.Capabilities[0].RequirementType)
}

func TestPermissionSetCanonicalIDValidationAndCopy(t *testing.T) {
	canonicalID := "repository-read"
	permissionSet := &PermissionSet{
		ID:          id.NewPermissionSetID(),
		CanonicalID: &canonicalID,
		Name:        "Repository Read",
		Description: "Read repository data",
		Capabilities: []CapabilityEntry{{
			CapabilityID:    id.NewCapabilityID(),
			RequirementType: RequirementTypeOptional,
		}},
	}
	require.NoError(t, permissionSet.Validate())

	copy := permissionSet.Copy()
	require.NotNil(t, copy.CanonicalID)
	*copy.CanonicalID = "other-permission-set"
	assert.Equal(t, canonicalID, *permissionSet.CanonicalID)
}

func TestPermissionSetObjectMetadata(t *testing.T) {
	metadata, err := model.NewObjectMetadata(map[string]string{"exposure": "internal"}, nil)
	require.NoError(t, err)
	ps := &PermissionSet{
		ID: id.NewPermissionSetID(), Name: "Read", Description: "Read",
		Capabilities:   []CapabilityEntry{{CapabilityID: id.NewCapabilityID(), RequirementType: RequirementTypeMandatory}},
		ObjectMetadata: metadata,
	}

	t.Run("survives Copy", func(t *testing.T) {
		assert.True(t, ps.Copy().ObjectMetadata.Equal(metadata))
	})
	t.Run("validation applies the re-check", func(t *testing.T) {
		invalid := ps.Copy()
		invalid.ObjectMetadata = model.RestoreObjectMetadata(nil, map[string]string{"k": "\x00"})
		require.ErrorIs(t, invalid.Validate(), model.ErrMetadataAnnotationsInvalidValue)
		require.ErrorIs(t, invalid.ValidateForCreate(), model.ErrMetadataAnnotationsInvalidValue)
		require.NoError(t, ps.Validate())
	})
}

package storage

import (
	"strconv"
	"strings"
	"testing"

	"github.com/agentic-identity-broker/agentic-identity-broker/internal/domain/id"
	"github.com/stretchr/testify/require"
)

func TestNameLengthCountsCharacters(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name string
		text string
	}{
		{"ASCII", "a"},
		{"two-byte character", "é"},
		{"four-byte character", "🌻"},
		{"combining character", "\u0301"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			for _, length := range []int{255, 256} {
				name := strings.Repeat(tt.text, length)
				agent := &Agent{
					ID: id.NewAgentID(), DisplayName: name, Description: "Agent",
					PermissionSets: []AgentPermissionSetEntry{{PermissionSetID: id.NewPermissionSetID(), RequirementType: RequirementTypeOptional}},
				}
				permissionSet := &PermissionSet{
					ID: id.NewPermissionSetID(), Name: name, Description: "Permission set",
					Capabilities: []CapabilityEntry{{CapabilityID: id.NewCapabilityID(), RequirementType: RequirementTypeOptional}},
				}
				group := validCapabilityGroup()
				group.Name = name
				capabilityGroup := validCapabilityGroup()
				capabilityGroup.Capabilities[0].Name = name

				validators := []struct {
					name     string
					validate func() error
					wantErr  string
				}{
					{"agent create", agent.ValidateForCreate, "display_name exceeds 255 characters"},
					{"agent update", agent.Validate, "display_name exceeds 255 characters"},
					{"permission set create", permissionSet.ValidateForCreate, "name exceeds 255 characters (got 256)"},
					{"permission set update", permissionSet.Validate, "name exceeds 255 characters (got 256)"},
					{"group create", group.ValidateForCreate, "name exceeds 255 characters (got 256)"},
					{"group update", group.Validate, "name exceeds 255 characters (got 256)"},
					{"capability create", capabilityGroup.ValidateForCreate, "capabilities[0]: name exceeds 255 characters (got 256)"},
					{"capability update", capabilityGroup.Validate, "capabilities[0]: name exceeds 255 characters (got 256)"},
				}
				for _, validator := range validators {
					t.Run(validator.name+"/"+strconv.Itoa(length), func(t *testing.T) {
						err := validator.validate()
						if length == 255 {
							require.NoError(t, err)
							return
						}
						require.EqualError(t, err, validator.wantErr)
					})
				}
			}
		})
	}
}

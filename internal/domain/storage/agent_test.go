package storage

import (
	"maps"
	"strings"
	"testing"

	"github.com/agentic-identity-broker/agentic-identity-broker/internal/domain/id"
	"github.com/agentic-identity-broker/agentic-identity-broker/internal/domain/model"
	"github.com/agentic-identity-broker/agentic-identity-broker/internal/ptr"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestAgent_Validate(t *testing.T) {
	validGovernanceURL := "https://governance.example.com"
	validUserDocURL := "https://docs.example.com"
	validAgentURL := "https://chat.example.com"

	tests := []struct {
		name    string
		agent   *Agent
		wantErr string
	}{
		{
			name: "valid agent with all fields",
			agent: &Agent{
				ID:                   id.MustParseAgentID("550e8400-e29b-41d4-a716-446655440000"),
				ClientID:             ptr.To(id.ClientID("test-client")),
				DisplayName:          "Test Agent",
				Description:          "A test agent for validation",
				GovernanceURL:        &validGovernanceURL,
				UserDocumentationURL: &validUserDocURL,
				AgentInterfaceURL:    &validAgentURL,
				PermissionSets: []AgentPermissionSetEntry{{
					PermissionSetID: id.NewPermissionSetID(),
					RequirementType: RequirementTypeOptional,
				}},
			},
			wantErr: "",
		},
		{
			name: "valid agent with minimal fields",
			agent: &Agent{
				ID:          id.MustParseAgentID("550e8400-e29b-41d4-a716-446655440000"),
				ClientID:    ptr.To(id.ClientID("test-client")),
				DisplayName: "Test Agent",
				Description: "A test agent",
				PermissionSets: []AgentPermissionSetEntry{{
					PermissionSetID: id.NewPermissionSetID(),
					RequirementType: RequirementTypeOptional,
				}},
			},
			wantErr: "",
		},
		{
			name: "web loopback and private-use redirects coexist",
			agent: &Agent{
				ID:             id.MustParseAgentID("550e8400-e29b-41d4-a716-446655440000"),
				ClientID:       ptr.To(id.ClientID("test-client")),
				DisplayName:    "Test Agent",
				Description:    "A test agent",
				RedirectURIs:   []string{"https://agent.example.com/callback", "http://127.0.0.1/callback", "github-app://oauth/callback", "com.example.app:/oauth2redirect/example-provider"},
				PermissionSets: []AgentPermissionSetEntry{{PermissionSetID: id.NewPermissionSetID(), RequirementType: RequirementTypeOptional}},
			},
		},
		{
			name: "unsafe redirect rejected at its index",
			agent: &Agent{
				ID:             id.MustParseAgentID("550e8400-e29b-41d4-a716-446655440000"),
				ClientID:       ptr.To(id.ClientID("test-client")),
				DisplayName:    "Test Agent",
				Description:    "A test agent",
				RedirectURIs:   []string{"javascript://oauth/callback"},
				PermissionSets: []AgentPermissionSetEntry{{PermissionSetID: id.NewPermissionSetID(), RequirementType: RequirementTypeOptional}},
			},
			wantErr: "redirect_uris[0] invalid: invalid redirect URI registration",
		},
		{
			name: "mixed-case callback rejected at its index",
			agent: &Agent{
				ID:             id.MustParseAgentID("550e8400-e29b-41d4-a716-446655440000"),
				ClientID:       ptr.To(id.ClientID("test-client")),
				DisplayName:    "Test Agent",
				Description:    "A test agent",
				RedirectURIs:   []string{"github-app://oauth/callback", "GitHub-App://oauth/callback"},
				PermissionSets: []AgentPermissionSetEntry{{PermissionSetID: id.NewPermissionSetID(), RequirementType: RequirementTypeOptional}},
			},
			wantErr: "redirect_uris[1]",
		},
		{
			name: "missing ID",
			agent: &Agent{
				ClientID:    ptr.To(id.ClientID("test-client")),
				DisplayName: "Test Agent",
				Description: "A test agent",
			},
			wantErr: "agent ID cannot be empty",
		},
		{
			name: "nil client_id is valid",
			agent: &Agent{
				ID:          id.MustParseAgentID("550e8400-e29b-41d4-a716-446655440000"),
				DisplayName: "Test Agent",
				Description: "A test agent",
				PermissionSets: []AgentPermissionSetEntry{{
					PermissionSetID: id.NewPermissionSetID(),
					RequirementType: RequirementTypeOptional,
				}},
			},
			wantErr: "",
		},
		{
			name: "missing display_name",
			agent: &Agent{
				ID:          id.MustParseAgentID("550e8400-e29b-41d4-a716-446655440000"),
				ClientID:    ptr.To(id.ClientID("test-client")),
				Description: "A test agent",
			},
			wantErr: "display_name is required",
		},
		{
			name: "display_name too long",
			agent: &Agent{
				ID:          id.MustParseAgentID("550e8400-e29b-41d4-a716-446655440000"),
				ClientID:    ptr.To(id.ClientID("test-client")),
				DisplayName: strings.Repeat("a", 256),
				Description: "A test agent",
			},
			wantErr: "display_name exceeds 255 characters",
		},
		{
			name: "missing description",
			agent: &Agent{
				ID:          id.MustParseAgentID("550e8400-e29b-41d4-a716-446655440000"),
				ClientID:    ptr.To(id.ClientID("test-client")),
				DisplayName: "Test Agent",
			},
			wantErr: "description is required",
		},
		{
			name: "description too long",
			agent: &Agent{
				ID:          id.MustParseAgentID("550e8400-e29b-41d4-a716-446655440000"),
				ClientID:    ptr.To(id.ClientID("test-client")),
				DisplayName: "Test Agent",
				Description: strings.Repeat("a", 1001),
			},
			wantErr: "description exceeds 1000 characters",
		},
		{
			name: "invalid governance_url",
			agent: &Agent{
				ID:            id.MustParseAgentID("550e8400-e29b-41d4-a716-446655440000"),
				ClientID:      ptr.To(id.ClientID("test-client")),
				DisplayName:   "Test Agent",
				Description:   "A test agent",
				GovernanceURL: stringPtr("not-a-url"),
			},
			wantErr: "governance_url is not a valid HTTP/HTTPS URL",
		},
		{
			name: "invalid user_documentation_url",
			agent: &Agent{
				ID:                   id.MustParseAgentID("550e8400-e29b-41d4-a716-446655440000"),
				ClientID:             ptr.To(id.ClientID("test-client")),
				DisplayName:          "Test Agent",
				Description:          "A test agent",
				UserDocumentationURL: stringPtr("ftp://invalid.com"),
			},
			wantErr: "user_documentation_url is not a valid HTTP/HTTPS URL",
		},
		{
			name: "invalid agent_interface_url",
			agent: &Agent{
				ID:                id.MustParseAgentID("550e8400-e29b-41d4-a716-446655440000"),
				ClientID:          ptr.To(id.ClientID("test-client")),
				DisplayName:       "Test Agent",
				Description:       "A test agent",
				AgentInterfaceURL: stringPtr("javascript:alert(1)"),
			},
			wantErr: "agent_interface_url is not a valid HTTP/HTTPS URL",
		},
		{
			name: "client_id and client_uris both set is invalid",
			agent: &Agent{
				ID:          id.MustParseAgentID("550e8400-e29b-41d4-a716-446655440000"),
				ClientID:    ptr.To(id.ClientID("upstream-id")),
				ClientURIs:  []string{"https://example.com/.well-known/agent"},
				DisplayName: "Ambiguous Agent",
				Description: "A test agent",
			},
			wantErr: "agent cannot have both client_id and client_uris set",
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			err := tt.agent.Validate()
			if tt.wantErr != "" {
				require.Error(t, err)
				assert.Contains(t, err.Error(), tt.wantErr)
			} else {
				require.NoError(t, err)
			}
		})
	}
}

func TestAgent_ValidatePermissionSets_RejectsEmpty(t *testing.T) {
	err := (&Agent{}).ValidatePermissionSets()
	require.Error(t, err)
	assert.EqualError(t, err, "at least one permission set entry is required")
}

func TestAgent_ValidatePermissionSets_CapabilityLists(t *testing.T) {
	capabilityID := id.NewCapabilityID()
	tests := []struct {
		name         string
		capabilities []CapabilityEntry
		wantErr      string
	}{
		{"absent list means every set capability", nil, ""},
		{"subset", []CapabilityEntry{{CapabilityID: capabilityID, RequirementType: RequirementTypeMandatory}}, ""},
		{"empty list", []CapabilityEntry{}, "at least one capability entry is required"},
		{"duplicate", []CapabilityEntry{{CapabilityID: capabilityID, RequirementType: RequirementTypeMandatory}, {CapabilityID: capabilityID, RequirementType: RequirementTypeOptional}}, "duplicate capability_id"},
		{"invalid requirement type", []CapabilityEntry{{CapabilityID: capabilityID, RequirementType: "x"}}, "invalid requirement_type"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			agent := &Agent{PermissionSets: []AgentPermissionSetEntry{{
				PermissionSetID: id.NewPermissionSetID(), RequirementType: RequirementTypeMandatory, Capabilities: tt.capabilities,
			}}}
			err := agent.ValidatePermissionSets()
			if tt.wantErr == "" {
				require.NoError(t, err)
				copied := agent.Copy()
				if tt.capabilities == nil {
					assert.Nil(t, copied.PermissionSets[0].Capabilities)
				} else {
					copied.PermissionSets[0].Capabilities[0].RequirementType = RequirementTypeOptional
					assert.Equal(t, RequirementTypeMandatory, agent.PermissionSets[0].Capabilities[0].RequirementType)
				}
				return
			}
			require.Error(t, err)
			assert.Contains(t, err.Error(), tt.wantErr)
		})
	}
}

func TestAgent_ValidateForCreate(t *testing.T) {
	validGovernanceURL := "https://governance.example.com"

	tests := []struct {
		name    string
		agent   *Agent
		wantErr string
	}{
		{
			name: "valid agent for creation",
			agent: &Agent{
				ClientID:      ptr.To(id.ClientID("test-client")),
				DisplayName:   "Test Agent",
				Description:   "A test agent",
				GovernanceURL: &validGovernanceURL,
				PermissionSets: []AgentPermissionSetEntry{{
					PermissionSetID: id.NewPermissionSetID(),
					RequirementType: RequirementTypeOptional,
				}},
			},
			wantErr: "",
		},
		{
			name: "nil client_id is valid for create",
			agent: &Agent{
				DisplayName: "Test Agent",
				Description: "A test agent",
				PermissionSets: []AgentPermissionSetEntry{{
					PermissionSetID: id.NewPermissionSetID(),
					RequirementType: RequirementTypeOptional,
				}},
			},
			wantErr: "",
		},
		{
			name: "display_name exceeds limit with character count",
			agent: &Agent{
				ClientID:    ptr.To(id.ClientID("test-client")),
				DisplayName: strings.Repeat("a", 256),
				Description: "A test agent",
			},
			wantErr: "display_name exceeds 255 characters",
		},
		{
			name: "client_id and client_uris both set is invalid",
			agent: &Agent{
				ClientID:    ptr.To(id.ClientID("upstream-id")),
				ClientURIs:  []string{"https://example.com/.well-known/agent"},
				DisplayName: "Ambiguous Agent",
				Description: "A test agent",
			},
			wantErr: "agent cannot have both client_id and client_uris set",
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			err := tt.agent.ValidateForCreate()
			if tt.wantErr != "" {
				require.Error(t, err)
				assert.Contains(t, err.Error(), tt.wantErr)
			} else {
				require.NoError(t, err)
			}
		})
	}
}

func TestAgent_ValidateRedirectURIRegistration(t *testing.T) {
	tests := []struct {
		name    string
		uri     string
		wantErr bool
	}{
		{"accepts preview wildcard registration", "https://preview*.app-*.example.com/api/oidc/callback", false},
		{"preserves exact HTTPS IP callback", "https://192.0.2.1/callback", false},
		{"preserves exact single-label HTTPS callback", "https://internal/callback", false},
		{"rejects wildcarded public suffix", "https://preview*.app-*.example.*/api/oidc/callback", true},
		{"rejects wildcarded registrable domain", "https://preview*.app-*.*.com/api/oidc/callback", true},
		{"rejects wildcard replacing full host", "https://*/api/oidc/callback", true},
		{"accepts exact HTTPS callback with wildcard in path", "https://preview.example.com/*", false},
		{"accepts exact HTTPS callback with wildcard in query", "https://preview.example.com/callback?target=*", false},
	}
	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			agent := &Agent{
				DisplayName:  "Wildcard Validation Agent",
				Description:  "Agent used to validate redirect URI registrations",
				RedirectURIs: []string{test.uri},
				PermissionSets: []AgentPermissionSetEntry{{
					PermissionSetID: id.NewPermissionSetID(),
					RequirementType: RequirementTypeOptional,
				}},
			}

			err := agent.ValidateForCreate()
			if test.wantErr {
				require.Error(t, err)
			} else {
				require.NoError(t, err)
			}

			agent.ID = id.NewAgentID()
			err = agent.Validate()
			if test.wantErr {
				require.Error(t, err)
			} else {
				require.NoError(t, err)
			}
		})
	}
}

func TestAgent_ValidateRedirectURIRegistrationPreservesReason(t *testing.T) {
	agent := &Agent{
		DisplayName:  "Wildcard Validation Agent",
		Description:  "Agent used to validate redirect URI registrations",
		RedirectURIs: []string{"https://preview*.app-*.*.com/api/oidc/callback"},
	}

	err := agent.ValidateForCreate()
	require.Error(t, err)
	require.ErrorContains(t, err, "redirect_uris[0]")
	require.ErrorContains(t, err, "wildcard cannot replace a registrable-domain or public-suffix label")
}

func TestAgent_Copy(t *testing.T) {
	externalID := id.ExternalID("ext-123")
	governanceURL := "https://governance.example.com"
	userDocURL := "https://docs.example.com"
	agentURL := "https://chat.example.com"

	original := &Agent{
		ID:                   id.MustParseAgentID("550e8400-e29b-41d4-a716-446655440000"),
		ClientID:             ptr.To(id.ClientID("test-client")),
		ExternalID:           &externalID,
		DisplayName:          "Test Agent",
		Description:          "A test agent",
		GovernanceURL:        &governanceURL,
		UserDocumentationURL: &userDocURL,
		AgentInterfaceURL:    &agentURL,
	}

	// Create copy
	copy := original.Copy()

	// Verify copy is equal
	assert.Equal(t, original.ID, copy.ID)
	assert.Equal(t, original.ClientID, copy.ClientID)
	assert.Equal(t, original.DisplayName, copy.DisplayName)
	assert.Equal(t, original.Description, copy.Description)
	require.NotNil(t, copy.ExternalID)
	assert.Equal(t, *original.ExternalID, *copy.ExternalID)
	require.NotNil(t, copy.GovernanceURL)
	assert.Equal(t, *original.GovernanceURL, *copy.GovernanceURL)

	// Verify deep copy (modifying copy doesn't affect original)
	*copy.ExternalID = id.ExternalID("modified")
	assert.Equal(t, id.ExternalID("ext-123"), *original.ExternalID)
	assert.Equal(t, id.ExternalID("modified"), *copy.ExternalID)
}

func TestAgent_Copy_StringCollections(t *testing.T) {
	for _, tc := range []struct {
		name   string
		values []string
	}{
		{name: "nil"},
		{name: "empty", values: []string{}},
		{name: "populated", values: []string{"first", "second"}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			original := &Agent{
				RedirectURIs:  tc.values,
				AllowedScopes: tc.values,
				ClientURIs:    tc.values,
			}
			cloned := original.Copy()
			require.Equal(t, original, cloned)
			if len(tc.values) > 0 {
				cloned.RedirectURIs[0] = "changed redirect"
				cloned.AllowedScopes[0] = "changed scope"
				cloned.ClientURIs[0] = "changed client URI"
				assert.Equal(t, "first", original.RedirectURIs[0])
				assert.Equal(t, "first", original.AllowedScopes[0])
				assert.Equal(t, "first", original.ClientURIs[0])
			}
		})
	}
}

func TestAgent_ValidateServiceAccountLinks(t *testing.T) {
	serviceID := id.NewServiceID()
	accountID := id.NewServiceAccountID()
	var zeroServiceID id.ServiceID
	var zeroAccountID id.ServiceAccountID

	for _, tc := range []struct {
		name    string
		links   map[id.ServiceID]id.ServiceAccountID
		wantErr bool
	}{
		{name: "nil links"},
		{name: "empty links", links: map[id.ServiceID]id.ServiceAccountID{}},
		{name: "valid link", links: map[id.ServiceID]id.ServiceAccountID{serviceID: accountID}},
		{name: "zero service ID", links: map[id.ServiceID]id.ServiceAccountID{zeroServiceID: accountID}, wantErr: true},
		{name: "zero account ID", links: map[id.ServiceID]id.ServiceAccountID{serviceID: zeroAccountID}, wantErr: true},
		{name: "both IDs zero", links: map[id.ServiceID]id.ServiceAccountID{zeroServiceID: zeroAccountID}, wantErr: true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			agent := &Agent{
				ID:                  id.NewAgentID(),
				DisplayName:         "Linked Agent",
				Description:         "Agent with explicit service account links",
				ServiceAccountLinks: tc.links,
				PermissionSets: []AgentPermissionSetEntry{{
					PermissionSetID: id.NewPermissionSetID(),
					RequirementType: RequirementTypeOptional,
				}},
			}
			for _, validation := range []struct {
				name string
				run  func() error
			}{
				{name: "Validate", run: agent.Validate},
				{name: "ValidateForCreate", run: agent.ValidateForCreate},
			} {
				t.Run(validation.name, func(t *testing.T) {
					err := validation.run()
					if tc.wantErr {
						require.Error(t, err)
					} else {
						require.NoError(t, err)
					}
				})
			}
		})
	}
}

func TestAgent_Copy_ServiceAccountLinks(t *testing.T) {
	serviceID := id.NewServiceID()
	accountID := id.NewServiceAccountID()
	for _, tc := range []struct {
		name  string
		links map[id.ServiceID]id.ServiceAccountID
	}{
		{name: "nil"},
		{name: "empty", links: map[id.ServiceID]id.ServiceAccountID{}},
		{name: "populated", links: map[id.ServiceID]id.ServiceAccountID{serviceID: accountID}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			original := &Agent{ServiceAccountLinks: tc.links}
			shared := &Agent{ServiceAccountLinks: tc.links}
			cloned := original.Copy()
			require.Equal(t, original.ServiceAccountLinks, cloned.ServiceAccountLinks)
			if tc.links == nil {
				return
			}

			originalAccountID := original.ServiceAccountLinks[serviceID]
			replacementID := id.NewServiceAccountID()
			cloned.ServiceAccountLinks[serviceID] = replacementID
			assert.Equal(t, originalAccountID, original.ServiceAccountLinks[serviceID])
			assert.Equal(t, originalAccountID, shared.ServiceAccountLinks[serviceID])

			otherServiceID := id.NewServiceID()
			original.ServiceAccountLinks[otherServiceID] = accountID
			assert.NotContains(t, cloned.ServiceAccountLinks, otherServiceID)
			delete(cloned.ServiceAccountLinks, serviceID)
			assert.Equal(t, originalAccountID, original.ServiceAccountLinks[serviceID])
		})
	}
}

func TestAgent_Copy_ServiceAccountLinksNilEmptyEquality(t *testing.T) {
	withoutLinks := (&Agent{}).Copy()
	emptyLinks := (&Agent{ServiceAccountLinks: map[id.ServiceID]id.ServiceAccountID{}}).Copy()
	linked := (&Agent{ServiceAccountLinks: map[id.ServiceID]id.ServiceAccountID{
		id.NewServiceID(): id.NewServiceAccountID(),
	}}).Copy()

	assert.True(t, maps.Equal(withoutLinks.ServiceAccountLinks, emptyLinks.ServiceAccountLinks))
	assert.False(t, maps.Equal(withoutLinks.ServiceAccountLinks, linked.ServiceAccountLinks))
	assert.False(t, maps.Equal(emptyLinks.ServiceAccountLinks, linked.ServiceAccountLinks))
}

func TestAgent_Copy_Nil(t *testing.T) {
	var agent *Agent
	copy := agent.Copy()
	assert.Nil(t, copy)
}

func stringPtr(s string) *string {
	return &s
}

func TestAgent_ValidateServiceRequirements(t *testing.T) {
	tests := []struct {
		name    string
		agent   *Agent
		wantErr string
	}{
		{
			name: "valid agent with no service requirements",
			agent: &Agent{
				ServiceRequirements: nil,
			},
			wantErr: "",
		},
		{
			name: "valid agent with empty service requirements array",
			agent: &Agent{
				ServiceRequirements: []ServiceRequirement{},
			},
			wantErr: "",
		},
		{
			name: "valid agent with single mandatory requirement",
			agent: &Agent{
				ServiceRequirements: []ServiceRequirement{
					{
						ServiceID:       id.MustParseServiceID("550e8400-e29b-41d4-a716-446655440000"),
						RequirementType: RequirementTypeMandatory,
						RequiredScopes:  []string{"repo", "user:email"},
					},
				},
			},
			wantErr: "",
		},
		{
			name: "valid agent with single optional requirement",
			agent: &Agent{
				ServiceRequirements: []ServiceRequirement{
					{
						ServiceID:       id.MustParseServiceID("550e8400-e29b-41d4-a716-446655440000"),
						RequirementType: RequirementTypeOptional,
						RequiredScopes:  []string{"read:user"},
					},
				},
			},
			wantErr: "",
		},
		{
			name: "valid agent with multiple requirements for different services",
			agent: &Agent{
				ServiceRequirements: []ServiceRequirement{
					{
						ServiceID:       id.MustParseServiceID("550e8400-e29b-41d4-a716-446655440000"),
						RequirementType: RequirementTypeMandatory,
						RequiredScopes:  []string{"repo"},
					},
					{
						ServiceID:       id.MustParseServiceID("660e8400-e29b-41d4-a716-446655440001"),
						RequirementType: RequirementTypeOptional,
						RequiredScopes:  []string{"profile"},
					},
				},
			},
			wantErr: "",
		},
		{
			name: "invalid requirement - missing service_id",
			agent: &Agent{
				ServiceRequirements: []ServiceRequirement{
					{
						RequirementType: RequirementTypeMandatory,
						RequiredScopes:  []string{"repo"},
					},
				},
			},
			wantErr: "service_requirements[0] invalid: service_id is required",
		},
		{
			name: "invalid requirement - invalid requirement_type",
			agent: &Agent{
				ServiceRequirements: []ServiceRequirement{
					{
						ServiceID:       id.MustParseServiceID("550e8400-e29b-41d4-a716-446655440000"),
						RequirementType: RequirementType("invalid"),
						RequiredScopes:  []string{"repo"},
					},
				},
			},
			wantErr: "service_requirements[0] invalid: requirement_type validation failed",
		},
		{
			name: "valid requirement with empty required_scopes",
			agent: &Agent{
				ServiceRequirements: []ServiceRequirement{
					{
						ServiceID:       id.MustParseServiceID("550e8400-e29b-41d4-a716-446655440000"),
						RequirementType: RequirementTypeMandatory,
						RequiredScopes:  []string{},
					},
				},
			},
			wantErr: "",
		},
		{
			name: "duplicate service_id in requirements",
			agent: &Agent{
				ServiceRequirements: []ServiceRequirement{
					{
						ServiceID:       id.MustParseServiceID("550e8400-e29b-41d4-a716-446655440000"),
						RequirementType: RequirementTypeMandatory,
						RequiredScopes:  []string{"repo"},
					},
					{
						ServiceID:       id.MustParseServiceID("550e8400-e29b-41d4-a716-446655440000"), // Duplicate
						RequirementType: RequirementTypeOptional,
						RequiredScopes:  []string{"user:email"},
					},
				},
			},
			wantErr: "duplicate service_id \"550e8400-e29b-41d4-a716-446655440000\" found at indices 0 and 1",
		},
		{
			name: "multiple invalid requirements - reports first error",
			agent: &Agent{
				ServiceRequirements: []ServiceRequirement{
					{
						ServiceID:       id.MustParseServiceID("550e8400-e29b-41d4-a716-446655440000"),
						RequirementType: RequirementTypeMandatory,
						RequiredScopes:  []string{"repo"},
					},
					{
						RequirementType: RequirementTypeMandatory,
						RequiredScopes:  []string{"user:email"},
					},
				},
			},
			wantErr: "service_requirements[1] invalid: service_id is required",
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			err := tt.agent.ValidateServiceRequirements()
			if tt.wantErr != "" {
				require.Error(t, err)
				assert.Contains(t, err.Error(), tt.wantErr)
			} else {
				require.NoError(t, err)
			}
		})
	}
}

func TestAgent_ValidateServiceRequirements_IntegrationWithValidate(t *testing.T) {
	t.Run("Validate() allows empty required_scopes", func(t *testing.T) {
		agent := &Agent{
			ID:          id.MustParseAgentID("550e8400-e29b-41d4-a716-446655440000"),
			ClientID:    ptr.To(id.ClientID("test-client")),
			DisplayName: "Test Agent",
			Description: "A test agent",
			ServiceRequirements: []ServiceRequirement{{
				ServiceID:       id.MustParseServiceID("550e8400-e29b-41d4-a716-446655440000"),
				RequirementType: RequirementTypeMandatory,
				RequiredScopes:  []string{},
			}},
			PermissionSets: []AgentPermissionSetEntry{{
				PermissionSetID: id.NewPermissionSetID(),
				RequirementType: RequirementTypeOptional,
			}},
		}

		require.NoError(t, agent.Validate())
	})

	t.Run("ValidateForCreate() calls ValidateServiceRequirements()", func(t *testing.T) {
		agent := &Agent{
			ClientID:    ptr.To(id.ClientID("test-client")),
			DisplayName: "Test Agent",
			Description: "A test agent",
			ServiceRequirements: []ServiceRequirement{
				{
					ServiceID:       id.MustParseServiceID("550e8400-e29b-41d4-a716-446655440000"),
					RequirementType: RequirementType("invalid"), // Invalid type
					RequiredScopes:  []string{"repo"},
				},
			},
		}

		err := agent.ValidateForCreate()
		require.Error(t, err)
		assert.Contains(t, err.Error(), "service_requirements validation failed")
		assert.Contains(t, err.Error(), "requirement_type validation failed")
	})
}

func TestAgent_Copy_WithServiceRequirements(t *testing.T) {
	t.Run("copies service requirements with deep copy", func(t *testing.T) {
		original := &Agent{
			ID:          id.MustParseAgentID("550e8400-e29b-41d4-a716-446655440000"),
			ClientID:    ptr.To(id.ClientID("test-client")),
			DisplayName: "Test Agent",
			Description: "A test agent",
			ServiceRequirements: []ServiceRequirement{
				{
					ServiceID:       id.MustParseServiceID("660e8400-e29b-41d4-a716-446655440001"),
					RequirementType: RequirementTypeMandatory,
					RequiredScopes:  []string{"repo", "user:email"},
				},
				{
					ServiceID:       id.MustParseServiceID("770e8400-e29b-41d4-a716-446655440002"),
					RequirementType: RequirementTypeOptional,
					RequiredScopes:  []string{"read:user"},
				},
			},
		}

		copy := original.Copy()

		// Verify copy is equal
		require.Len(t, copy.ServiceRequirements, 2)
		assert.Equal(t, original.ServiceRequirements[0].ServiceID, copy.ServiceRequirements[0].ServiceID)
		assert.Equal(t, original.ServiceRequirements[0].RequirementType, copy.ServiceRequirements[0].RequirementType)
		assert.Equal(t, original.ServiceRequirements[0].RequiredScopes, copy.ServiceRequirements[0].RequiredScopes)

		// Verify deep copy (modifying copy doesn't affect original)
		copy.ServiceRequirements[0].RequiredScopes[0] = "modified"
		assert.Equal(t, "repo", original.ServiceRequirements[0].RequiredScopes[0])
		assert.Equal(t, "modified", copy.ServiceRequirements[0].RequiredScopes[0])

		// Verify modifying copy array doesn't affect original
		copy.ServiceRequirements = append(copy.ServiceRequirements, ServiceRequirement{
			ServiceID:       id.MustParseServiceID("880e8400-e29b-41d4-a716-446655440003"),
			RequirementType: RequirementTypeMandatory,
			RequiredScopes:  []string{"new"},
		})
		assert.Len(t, original.ServiceRequirements, 2)
		assert.Len(t, copy.ServiceRequirements, 3)
	})

	t.Run("handles nil service requirements", func(t *testing.T) {
		original := &Agent{
			ID:                  id.MustParseAgentID("550e8400-e29b-41d4-a716-446655440000"),
			ClientID:            ptr.To(id.ClientID("test-client")),
			DisplayName:         "Test Agent",
			Description:         "A test agent",
			ServiceRequirements: nil,
		}

		copy := original.Copy()
		assert.Nil(t, copy.ServiceRequirements)
	})

	t.Run("handles empty service requirements", func(t *testing.T) {
		original := &Agent{
			ID:                  id.MustParseAgentID("550e8400-e29b-41d4-a716-446655440000"),
			ClientID:            ptr.To(id.ClientID("test-client")),
			DisplayName:         "Test Agent",
			Description:         "A test agent",
			ServiceRequirements: []ServiceRequirement{},
		}

		copy := original.Copy()
		assert.NotNil(t, copy.ServiceRequirements)
		assert.Empty(t, copy.ServiceRequirements)
	})
}

func TestValidateClientURIsForWrite(t *testing.T) {
	t.Run("accepts single valid CIMD URI", func(t *testing.T) {
		err := ValidateClientURIsForWrite([]string{"https://example.com/client"})
		require.NoError(t, err)
	})

	t.Run("accepts a valid CIMD URI pattern", func(t *testing.T) {
		err := ValidateClientURIsForWrite([]string{"https://chatgpt.com/oauth/codex/*/client.json"})
		require.NoError(t, err)
	})

	t.Run("rejects trailing colon with empty port", func(t *testing.T) {
		err := ValidateClientURIsForWrite([]string{"https://example.com:/client"})
		require.Error(t, err)
		assert.Contains(t, err.Error(), "malformed authority")
	})

	t.Run("rejects empty hostname with port", func(t *testing.T) {
		err := ValidateClientURIsForWrite([]string{"https://:443/client"})
		require.Error(t, err)
	})

}

func TestAgentCanonicalIDValidationAndCopy(t *testing.T) {
	canonicalID := "research-agent"
	agent := &Agent{
		ID:          id.NewAgentID(),
		CanonicalID: &canonicalID,
		DisplayName: "Research",
		Description: "Research agent",
		PermissionSets: []AgentPermissionSetEntry{{
			PermissionSetID: id.NewPermissionSetID(),
			RequirementType: RequirementTypeOptional,
		}},
	}
	require.NoError(t, agent.Validate())

	copy := agent.Copy()
	require.NotNil(t, copy.CanonicalID)
	assert.Equal(t, canonicalID, *copy.CanonicalID)
	*copy.CanonicalID = "other-agent"
	assert.Equal(t, canonicalID, *agent.CanonicalID)
}

func TestAgentObjectMetadata(t *testing.T) {
	metadata, err := model.NewObjectMetadata(map[string]string{"tier": "gold"}, map[string]string{"note": "x"})
	require.NoError(t, err)
	agent := &Agent{
		ID: id.NewAgentID(), DisplayName: "Agent", Description: "Agent", ObjectMetadata: metadata,
		PermissionSets: []AgentPermissionSetEntry{{PermissionSetID: id.NewPermissionSetID(), RequirementType: RequirementTypeMandatory}},
	}

	t.Run("survives Copy", func(t *testing.T) {
		assert.True(t, agent.Copy().ObjectMetadata.Equal(metadata))
	})
	t.Run("Validate and ValidateForCreate apply the re-check", func(t *testing.T) {
		invalid := agent.Copy()
		invalid.ObjectMetadata = model.RestoreObjectMetadata(map[string]string{"bad key": "v"}, nil)
		require.ErrorIs(t, invalid.Validate(), model.ErrMetadataLabelsInvalidKey)
		require.ErrorIs(t, invalid.ValidateForCreate(), model.ErrMetadataLabelsInvalidKey)
		require.NoError(t, agent.Validate())
	})
	t.Run("re-check accepts a reserved-prefix key", func(t *testing.T) {
		reserved := agent.Copy()
		reserved.ObjectMetadata = model.RestoreObjectMetadata(map[string]string{"agenticidentitybroker.dev/x": "v"}, nil)
		assert.NoError(t, reserved.Validate())
	})
}

func TestAgentConsentGranularity(t *testing.T) {
	base := func(granularity ConsentGranularity) *Agent {
		return &Agent{ID: id.NewAgentID(), DisplayName: "Workspace Assistant", Description: "Reads your calendar", ConsentGranularity: granularity,
			PermissionSets: []AgentPermissionSetEntry{{PermissionSetID: id.NewPermissionSetID(), RequirementType: RequirementTypeMandatory}}}
	}

	for _, granularity := range []ConsentGranularity{ConsentGranularityServices, ConsentGranularityCapabilities} {
		t.Run(string(granularity), func(t *testing.T) {
			require.NoError(t, base(granularity).Validate())
			require.NoError(t, base(granularity).ValidateForCreate())
		})
	}
	t.Run("unset is left to the agents domain to derive", func(t *testing.T) {
		require.NoError(t, base("").Validate())
	})
	t.Run("unknown value", func(t *testing.T) {
		err := base("other").Validate()
		require.Error(t, err)
		assert.Contains(t, err.Error(), "consent_granularity")
	})
	t.Run("copy", func(t *testing.T) {
		assert.Equal(t, ConsentGranularityCapabilities, base(ConsentGranularityCapabilities).Copy().ConsentGranularity)
	})
}

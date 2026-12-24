package fixtures

import (
	"context"
	"testing"
	"time"

	"github.com/open-policy-agent/opa/v1/rego"
	"github.com/open-policy-agent/opa/v1/storage/inmem"
	"github.com/stretchr/testify/require"
)

func TestOPATokenExchangeCast(t *testing.T) {
	agent := OPATokenExchangeAgent()
	require.NoError(t, agent.Validate())
	require.Equal(t, "550e8400-e29b-41d4-a716-446655440000", agent.ID.String())
	require.Equal(t, "inventory-assistant", *agent.CanonicalID)
	require.Equal(t, "inventory-agent", agent.ExternalID.String())
	require.Equal(t, map[string]string{"application": "inventory-api", "team": "logistics"}, agent.ObjectMetadata.Labels())
	service := OPATokenExchangeService("https://provider.example.com")
	require.Equal(t, "880e8400-e29b-41d4-a716-446655440010", service.ID.String())
	require.Equal(t, []string{"https://mcp.platform.example.com/"}, service.ProtectedResources)
	require.Equal(t, map[string]string{"environment": "production", "data-classification": "internal"}, service.ObjectMetadata.Labels())
	group := OPATokenExchangeCapabilityGroup()
	require.NoError(t, group.Validate())
	require.Equal(t, "9a7e0000-0000-4000-8000-000000000001", group.Capabilities[0].ID.String())
	require.Equal(t, service.ID, group.Capabilities[0].ServiceScopes[0].ServiceID)
	require.Equal(t, []string{"platform.read"}, group.Capabilities[0].ServiceScopes[0].Scopes)
	set := OPATokenExchangePermissionSet()
	require.NoError(t, set.Validate())
	require.Equal(t, group.Capabilities[0].ID, set.Capabilities[0].CapabilityID)
	grant := OPATokenExchangeGrant()
	require.Equal(t, "990e8400-e29b-41d4-a716-446655440020", grant.ID.String())
	require.Equal(t, "2026-12-01T09:00:00Z", grant.UpdatedAt.Format(time.RFC3339))
	require.Equal(t, "2027-03-01T00:00:00Z", grant.ValidUntil.Format(time.RFC3339))
	require.Equal(t, set.ID, grant.GrantedPermissionSets[0].PermissionSetID)
	require.Equal(t, group.Capabilities[0].ID, grant.GrantedPermissionSets[0].GrantedCapabilityIDs[0])
	session := OPATokenExchangeSession(time.Now())
	require.Equal(t, service.ID, session.ServiceID)
	require.Equal(t, []string{"platform.read"}, session.Scope)
	require.NotEmpty(t, session.EncryptedAccessToken)
}

func TestOPATokenExchangePolicyContextNormalizedResource(t *testing.T) {
	service := OPATokenExchangeService("https://provider.example.com")
	service.NormalizeProtectedResources()
	policyContext := OPATokenExchangePolicyContext(nil, nil, service, OPATokenExchangeAgent(), OPATokenExchangeGrant(), OPATokenExchangePermissionSet())
	require.Equal(t, "https://mcp.platform.example.com", policyContext["service"].(map[string]any)["resource_uri"])
	require.Equal(t, "https://mcp.platform.example.com", policyContext["resource"].(map[string]any)["resource_uri"])
	require.Equal(t, OPACallerPolicyResource, policyContext["request"].(map[string]any)["resource"])
}

func TestOPATokenExchangePolicy(t *testing.T) {
	for _, test := range []struct {
		name, inputType, status, gateway, action string
		approvals                                bool
	}{
		{name: "approved application", inputType: "token_exchange", status: "approved", gateway: OPACallerPolicyGateway, action: "allow"},
		{name: "blocked application", inputType: "token_exchange", status: "blocked", gateway: OPACallerPolicyGateway, action: "deny"},
		{name: "untrusted gateway", inputType: "token_exchange", status: "approved", gateway: "untrusted", action: "deny"},
		{name: "approval branch enabled", inputType: "tool_approval", gateway: OPACallerPolicyGateway, action: "allow", approvals: true},
		{name: "approval branch removed", inputType: "tool_approval", gateway: OPACallerPolicyGateway, action: "deny"},
	} {
		t.Run(test.name, func(t *testing.T) {
			input := map[string]any{"type": test.inputType, "context": map[string]any{
				"client_assertion": map[string]any{"sub": test.gateway},
				"agent":            map[string]any{"labels": OPATokenExchangeAgent().ObjectMetadata.Labels()},
				"service":          map[string]any{"labels": OPATokenExchangeService("https://provider.example.com").ObjectMetadata.Labels()},
			}}
			result, err := rego.New(rego.Query("data.aib.broker.token_exchange.result"), rego.Module("policy.rego", OPATokenExchangePolicy(test.approvals)), rego.Store(inmem.NewFromObject(OPATokenExchangeGovernance(test.status))), rego.Input(input)).Eval(context.Background())
			require.NoError(t, err)
			require.Len(t, result, 1)
			require.Equal(t, map[string]any{"action": test.action}, result[0].Expressions[0].Value)
		})
	}
}

func TestOPATokenExchangeFreshMutableFixtures(t *testing.T) {
	first, second := OPATokenExchangeAgent(), OPATokenExchangeAgent()
	first.PermissionSets[0].RequirementType = "mandatory"
	require.Equal(t, "optional", string(second.PermissionSets[0].RequirementType))
	blocked := OPATokenExchangeGovernance("blocked")
	require.NotEqual(t, blocked, OPATokenExchangeGovernance("approved"))
}

package fixtures

import (
	"time"

	"github.com/agentic-identity-broker/agentic-identity-broker/internal/domain/id"
	"github.com/agentic-identity-broker/agentic-identity-broker/internal/domain/model"
	"github.com/agentic-identity-broker/agentic-identity-broker/internal/domain/storage"
	"github.com/agentic-identity-broker/agentic-identity-broker/internal/ptr"
)

// The fixed IDs belong to the isolated cast of specs/20261211-123753-opa-token-exchange.
const (
	OPACallerPolicyPrincipal              = "alice@example.com"
	OPACallerPolicyGateway                = "system:serviceaccount:gateway:agentgateway"
	OPACallerPolicyAgentID                = "550e8400-e29b-41d4-a716-446655440000"
	OPACallerPolicyServiceID              = "880e8400-e29b-41d4-a716-446655440010"
	OPACallerPolicySetID                  = "770e8400-e29b-41d4-a716-446655440001"
	OPACallerPolicyCapabilityID           = "9a7e0000-0000-4000-8000-000000000001"
	OPACallerPolicyGrantID                = "990e8400-e29b-41d4-a716-446655440020"
	OPACallerPolicyResource               = "https://mcp.platform.example.com/"
	OPACallerPolicyPublicURL              = "https://broker.example.com"
	OPACallerPolicySubjectIssuer          = "https://idp.example.com"
	OPACallerPolicyAssertionIssuer        = "https://k8s.example.com"
	OPACallerPolicyAudience               = OPACallerPolicyPublicURL + "/oauth2/token"
	OPACallerPolicyScope                  = "platform.read"
	OPACallerPolicySyntheticProviderValue = "SYNTHETIC_OPAQUE_PROVIDER_TOKEN"
	OPACallerPolicyPackage                = "aib.broker.token_exchange"
	OPACallerPolicyDecision               = "result"
	OPACallerPolicyDeniedDescription      = "privileged client authorization failed"
)

func OPATokenExchangeAgent() *storage.Agent {
	agent := ValidAgent()
	agent.ID = id.MustParseAgentID(OPACallerPolicyAgentID)
	agent.CanonicalID = ptr.To("inventory-assistant")
	agent.ExternalID = ptr.To(id.NewExternalID("inventory-agent"))
	agent.ObjectMetadata = model.RestoreObjectMetadata(map[string]string{"application": "inventory-api", "team": "logistics"}, nil)
	agent.PermissionSets = []storage.AgentPermissionSetEntry{{PermissionSetID: id.MustParsePermissionSetID(OPACallerPolicySetID), RequirementType: storage.RequirementTypeOptional}}
	agent.ServiceRequirements = []storage.ServiceRequirement{{ServiceID: id.MustParseServiceID(OPACallerPolicyServiceID), RequiredScopes: []string{OPACallerPolicyScope}, RequirementType: storage.RequirementTypeOptional}}
	return agent
}

func OPATokenExchangeService(providerURL string) *model.ThirdpartyOAuth2ProviderEntity {
	service := scopedService("company-platform", "Company platform", providerURL, OPACallerPolicyResource, OPACallerPolicyScope)
	service.ID = id.MustParseServiceID(OPACallerPolicyServiceID)
	service.Secret = EncryptedSecret(service.ID.String(), "synthetic-platform-client-secret")
	service.ObjectMetadata = model.RestoreObjectMetadata(map[string]string{"environment": "production", "data-classification": "internal"}, nil)
	return service
}

func OPATokenExchangeCapabilityGroup() *storage.CapabilityGroup {
	groupID := id.MustParseCapabilityGroupID("9a7e0000-0000-4000-8000-000000000002")
	return &storage.CapabilityGroup{ID: groupID, Name: "Platform", Description: "Platform capabilities", Capabilities: []storage.Capability{{
		ID: id.MustParseCapabilityID(OPACallerPolicyCapabilityID), GroupID: groupID, CanonicalID: "platform-read", Name: "Read platform", Description: "Read platform data", ReadOnly: true,
		ServiceScopes: []storage.CapabilityServiceScope{{ServiceID: id.MustParseServiceID(OPACallerPolicyServiceID), Scopes: []string{OPACallerPolicyScope}}},
	}}}
}

func OPATokenExchangePermissionSet() *storage.PermissionSet {
	return &storage.PermissionSet{ID: id.MustParsePermissionSetID(OPACallerPolicySetID), CanonicalID: ptr.To("platform-reader"), Name: "Platform reader", Description: "Read platform data",
		Capabilities: []storage.CapabilityEntry{{CapabilityID: id.MustParseCapabilityID(OPACallerPolicyCapabilityID), RequirementType: storage.RequirementTypeOptional}}}
}

// OPATokenExchangeGrant preserves the example instants; runtime callers may explicitly move
// ValidUntil forward when running after the example's lifetime, without changing its identity.
func OPATokenExchangeGrant() *storage.UserGrant {
	updated := time.Date(2026, 12, 1, 9, 0, 0, 0, time.UTC)
	until := time.Date(2027, 3, 1, 0, 0, 0, 0, time.UTC)
	return &storage.UserGrant{ID: id.MustParseGrantID(OPACallerPolicyGrantID), Principal: id.Principal(OPACallerPolicyPrincipal), PrincipalKind: id.PrincipalKindHuman, AgentID: id.MustParseAgentID(OPACallerPolicyAgentID),
		CreatedAt: updated, UpdatedAt: updated, ValidUntil: &until,
		GrantedPermissionSets: []storage.GrantedPermissionSetEntry{{PermissionSetID: id.MustParsePermissionSetID(OPACallerPolicySetID), GrantedCapabilityIDs: []id.CapabilityID{id.MustParseCapabilityID(OPACallerPolicyCapabilityID)}}}}
}

func OPATokenExchangeSession(now time.Time) *storage.UserSession {
	session := SessionForServiceWithScopes(OPACallerPolicyPrincipal, id.MustParseServiceID(OPACallerPolicyServiceID), []string{OPACallerPolicyScope})
	session.EncryptedAccessToken = EncryptedToken(OPACallerPolicyServiceID, OPACallerPolicySyntheticProviderValue)
	session.EncryptedRefreshToken = nil
	session.AccessTokenExpiresAt = ptr.To(now.Add(time.Hour))
	session.UpstreamClientID = ptr.To(ServiceWithID(id.MustParseServiceID(OPACallerPolicyServiceID)).ClientID)
	return session
}

func OPATokenExchangeGovernance(status string) map[string]any {
	return map[string]any{"cmdb": map[string]any{"applications": map[string]any{"inventory-api": map[string]any{"status": status}}}}
}

// OPATokenExchangePolicy adds the approval branch only when the journey authorizes it.
func OPATokenExchangePolicy(allowApprovals bool) string {
	policy := `package aib.broker.token_exchange
import rego.v1
default result := {"action": "deny"}
trusted_gateway if input.context.client_assertion.sub == "system:serviceaccount:gateway:agentgateway"
result := {"action": "allow"} if {
 input.type == "token_exchange"
 trusted_gateway
 input.context.service.labels.environment != "production"
}
result := {"action": "allow"} if {
 input.type == "token_exchange"
 trusted_gateway
 input.context.service.labels.environment == "production"
 app := data.cmdb.applications[input.context.agent.labels.application]
 app.status == "approved"
}
`
	if allowApprovals {
		policy += `result := {"action": "allow"} if {
 input.type == "tool_approval"
 trusted_gateway
}
`
	}
	return policy
}

func OPATokenExchangeApprovalBody(invocation string) map[string]any {
	return map[string]any{"metadata": map[string]any{"description": "Read inventory", "tool_invocation_id": invocation}, "tool_name": "inventory.read", "arguments": map[string]any{}, "risk_level": "low"}
}

// OPATokenExchangeConfigDocument keeps engine settings untyped until the production loader validates them.
func OPATokenExchangeConfigDocument(upstreamURL, assertionJWKSURL, connectionURL string, authorization map[string]any) map[string]any {
	if authorization == nil {
		authorization = map[string]any{"type": "cel", "cel": map[string]any{"expression": "true", "evaluation_timeout": "100ms"}}
	}
	return map[string]any{
		"server": map[string]any{
			"enduser": map[string]any{"public_url": OPACallerPolicyPublicURL, "authentication": map[string]any{"preauth": map[string]any{"principal_header_name": "X-Remote-User"}}},
			"admin":   map[string]any{"authentication": map[string]any{"preauth": map[string]any{"principal_header_name": "X-Remote-User"}}},
		},
		"storage":            map[string]any{"backend": "postgres", "postgres": map[string]any{"connection_url": connectionURL}},
		"encryption":         map[string]any{"memory": map[string]any{"raw_key": TestKEKMaterialDeterministic()}},
		"third_party_oauth2": map[string]any{"jwe_signing_key": DefaultOAuth2Config().ThirdPartyOAuth2.JWESigningKey},
		"oauth2_authorization_server": map[string]any{"mode": "proxy", "proxy": map[string]any{
			"upstream_issuer_uri": upstreamURL, "upstream_authorize_endpoint": upstreamURL + "/oauth/authorize", "upstream_token_endpoint": upstreamURL + "/oauth/token",
		}},
		"token_exchange": map[string]any{
			"expected_audience": OPACallerPolicyAudience,
			"client_assertion":  map[string]any{"issuer_uri": OPACallerPolicyAssertionIssuer, "jwks_uri": assertionJWKSURL, "expected_audience": OPACallerPolicyAudience},
			"claim_extraction":  map[string]any{"principal_expression": "subject_token.sub", "agent_id_expression": "subject_token.azp"},
			"authorization":     authorization,
		},
		"telemetry": map[string]any{"enabled": true, "service_name": "opa-token-exchange-e2e", "traces": map[string]any{"enabled": true, "sampling_rate": 1.0}, "metrics": map[string]any{"enabled": false}, "logs": map[string]any{"enabled": false}, "exporter": map[string]any{"protocol": "grpc", "endpoint": "127.0.0.1:4317", "insecure": true}},
		"security":  map[string]any{"skip_thirdparty_https_validation": true},
	}
}

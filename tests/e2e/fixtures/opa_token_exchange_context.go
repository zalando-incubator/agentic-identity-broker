package fixtures

import (
	"time"

	"github.com/agentic-identity-broker/agentic-identity-broker/internal/domain/model"
	"github.com/agentic-identity-broker/agentic-identity-broker/internal/domain/storage"
)

// OPATokenExchangePolicyContext is the independent expected document for Journey 2's
// exact-context Rego policy. Persisted grant timestamps account for database precision.
func OPATokenExchangePolicyContext(assertion, subject map[string]any, service *model.ThirdpartyOAuth2ProviderEntity, agent *storage.Agent, grant *storage.UserGrant, set *storage.PermissionSet) map[string]any {
	return map[string]any{
		"client_assertion": assertion, "subject_token": subject, "subject_category": "human",
		"request":              map[string]any{"resource": OPATokenExchangeResource, "grant_type": "urn:ietf:params:oauth:grant-type:token-exchange", "scope": "", "principal": OPATokenExchangePrincipal, "agent_id": agent.ID.String()},
		"service":              map[string]any{"id": service.ID.String(), "canonical_id": *service.CanonicalID, "resource_uri": service.ProtectedResources[0], "labels": map[string]any{"environment": "production", "data-classification": "internal"}},
		"agent":                map[string]any{"id": agent.ID.String(), "canonical_id": *agent.CanonicalID, "external_id": string(*agent.ExternalID), "labels": map[string]any{"application": "inventory-api", "team": "logistics"}},
		"principal":            OPATokenExchangePrincipal,
		"resource":             map[string]any{"service_id": service.ID.String(), "canonical_id": *service.CanonicalID, "resource_uri": service.ProtectedResources[0], "scopes": []any{OPATokenExchangeScope}},
		"grant":                map[string]any{"id": grant.ID.String(), "updated_at": grant.UpdatedAt.UTC().Format(time.RFC3339Nano), "valid_until": grant.ValidUntil.UTC().Format(time.RFC3339Nano)},
		"permission_sets":      []any{map[string]any{"id": set.ID.String(), "canonical_id": *set.CanonicalID, "services": []any{map[string]any{"id": service.ID.String(), "canonical_id": *service.CanonicalID, "scopes": []any{OPATokenExchangeScope}}}}},
		"granted_capabilities": []any{map[string]any{"id": OPATokenExchangeCapabilityID, "canonical_id": "platform-read"}},
	}
}

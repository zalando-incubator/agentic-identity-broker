package tokenexchange

import (
	"errors"
	"net/url"
	"strings"

	"github.com/agentic-identity-broker/agentic-identity-broker/internal/domain/id"
	"github.com/agentic-identity-broker/agentic-identity-broker/internal/domain/policyenvelope"
	"github.com/agentic-identity-broker/agentic-identity-broker/internal/ports"
)

func buildPolicyInput(in CallerPolicyInput, publicURL *url.URL) (ports.PolicyInput, error) {
	switch in.Type {
	case "token_exchange":
		if in.Operation != "exchange" && in.Operation != "evaluation" {
			return nil, errors.New("unsupported token exchange policy operation")
		}
		if in.Service == nil {
			return nil, errors.New("token exchange policy requires a resolved service")
		}
	case "tool_approval":
		if in.Operation != "create" && in.Operation != "sync" {
			return nil, errors.New("unsupported tool approval policy operation")
		}
	default:
		return nil, errors.New("unsupported caller policy input type")
	}
	httpFacts := in.HTTP
	if in.Type == "tool_approval" {
		httpFacts.Headers = make(map[string][]string, len(in.HTTP.Headers))
		for name, values := range in.HTTP.Headers {
			if !strings.EqualFold(name, "x-client-assertion") {
				httpFacts.Headers[name] = values
			}
		}
	}
	envelope, err := policyenvelope.Build(httpFacts, publicURL)
	if err != nil {
		return nil, err
	}
	projection := map[string]any{
		"client_assertion": copyPolicyClaims(in.ClientClaims),
		"subject_token":    copyPolicyClaims(in.SubjectClaims),
		"request":          in.Request.ToMap(),
	}
	envelope["operation"] = in.Operation
	if in.Type == "token_exchange" {
		if in.SubjectCategory != id.SubjectCategoryHuman && in.SubjectCategory != id.SubjectCategoryAgent {
			return nil, errors.New("policy subject category is not resolved")
		}
		projection["subject_category"] = string(in.SubjectCategory)
		labels := make(map[string]any)
		for key, value := range in.Service.ObjectMetadata.Labels() {
			labels[key] = value
		}
		service := map[string]any{"id": in.Service.ID.String(), "resource_uri": Normalize(in.Request.Resource), "labels": labels}
		optionalPolicyString(service, "canonical_id", deref(in.Service.CanonicalID))
		projection["service"] = service
		if in.Agent != nil {
			projection["agent"] = policyenvelope.NewAgentContext(in.Agent).Map()
		}
		if grant := in.GrantContext; grant != nil {
			if in.Agent == nil || grant.Resource.ServiceID != in.Service.ID.String() || grant.Resource.ResourceURI != service["resource_uri"] {
				return nil, errors.New("policy delegation does not match the resolved target")
			}
			if !delegationMatchesCategory(grant, in.SubjectCategory) {
				return nil, errors.New("policy delegation does not match the subject category")
			}
			projectPolicyDelegation(projection, grant)
		}
	}
	envelope["type"] = in.Type
	envelope["context"] = projection
	return ports.PolicyInput(envelope), nil
}

// delegationMatchesCategory requires a human delegation to name its principal and an agent
// delegation to carry its Grant Revision version instead.
func delegationMatchesCategory(grant *GrantContext, category id.SubjectCategory) bool {
	if grant.SubjectCategory != category {
		return false
	}
	if category == id.SubjectCategoryAgent {
		return grant.Subject == nil && grant.Grant.Version != nil
	}
	return grant.Subject != nil && grant.Grant.Version == nil
}

func projectPolicyDelegation(out map[string]any, grant *GrantContext) {
	if grant.Subject != nil {
		out["principal"] = grant.Subject.ID
	}
	resource := map[string]any{"service_id": grant.Resource.ServiceID, "resource_uri": grant.Resource.ResourceURI, "scopes": policyStrings(grant.Resource.Scopes)}
	optionalPolicyString(resource, "canonical_id", grant.Resource.CanonicalID)
	out["resource"] = resource
	details := map[string]any{"id": grant.Grant.ID, "updated_at": grant.Grant.UpdatedAt}
	if grant.Grant.Version != nil {
		details["version"] = *grant.Grant.Version
	}
	optionalPolicyString(details, "valid_until", grant.Grant.ValidUntil)
	out["grant"] = details
	sets := make([]any, 0, len(grant.PermissionSets))
	for _, set := range grant.PermissionSets {
		services := make([]any, 0, len(set.Services))
		for _, service := range set.Services {
			projected := map[string]any{"id": service.ID, "scopes": policyStrings(service.Scopes)}
			optionalPolicyString(projected, "canonical_id", service.CanonicalID)
			services = append(services, projected)
		}
		projected := map[string]any{"id": set.ID, "services": services}
		optionalPolicyString(projected, "canonical_id", set.CanonicalID)
		sets = append(sets, projected)
	}
	out["permission_sets"] = sets
	capabilities := make([]any, 0, len(grant.GrantedCapabilities))
	for _, ref := range grant.GrantedCapabilities {
		projected := map[string]any{"id": ref.ID}
		optionalPolicyString(projected, "canonical_id", ref.CanonicalID)
		capabilities = append(capabilities, projected)
	}
	out["granted_capabilities"] = capabilities
}

func optionalPolicyString(out map[string]any, key, value string) {
	if value != "" {
		out[key] = value
	}
}

func policyStrings(values []string) []any {
	out := make([]any, 0, len(values))
	for _, value := range values {
		out = append(out, value)
	}
	return out
}

func copyPolicyClaims(claims map[string]any) map[string]any {
	out := make(map[string]any, len(claims))
	for key, value := range claims {
		out[key] = copyPolicyClaim(value)
	}
	return out
}

func copyPolicyClaim(value any) any {
	switch typed := value.(type) {
	case map[string]any:
		return copyPolicyClaims(typed)
	case []any:
		out := make([]any, len(typed))
		for i, item := range typed {
			out[i] = copyPolicyClaim(item)
		}
		return out
	case []string:
		return append([]string{}, typed...)
	default:
		return value
	}
}

package impersonation

import (
	"encoding/json"
	"net/url"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/agentic-identity-broker/agentic-identity-broker/internal/domain/id"
	"github.com/agentic-identity-broker/agentic-identity-broker/internal/domain/policyenvelope"
	"github.com/agentic-identity-broker/agentic-identity-broker/internal/domain/storage"
	"github.com/agentic-identity-broker/agentic-identity-broker/internal/ports"
)

func samplePolicyInputs() policyInputs {
	return policyInputs{
		clientClaims:      map[string]any{"iss": "https://idp.example.com", "sub": "gateway-1", "level": float64(3)},
		actorClaims:       map[string]any{"sub": "automation-worker", "groups": []any{"ops"}},
		subjectClaims:     map[string]any{"sub": "alice@example.com", "profile": map[string]any{"dept": "inventory"}},
		subjectUnverified: false,
		subjectCategory:   SubjectCategoryHuman,
		request:           requestContext{GrantType: GrantType, Scope: "read", AgentID: "550e8400-e29b-41d4-a716-446655440000"}.toMap(),
		http: policyenvelope.RequestAttributes{
			Method: "POST", Path: "/oauth2/token", RawQuery: "", Protocol: "HTTP/1.1",
			ContentType: "application/x-www-form-urlencoded",
			Headers: map[string][]string{
				"Content-Type":  {"application/x-www-form-urlencoded"},
				"X-Tenant":      {"acme", "blue"},
				"Authorization": {"Bearer synthetic"}, "Cookie": {"s=1"}, "Proxy-Authorization": {"Basic x"}, ":authority": {"broker"},
			},
			Form: map[string][]string{
				"grant_type": {GrantType}, "scope": {"read"}, "audience": {"https://broker/impersonation/x"},
				"client_assertion": {"jwt-a"}, "actor_token": {"jwt-b"}, "subject_token": {"jwt-c"}, "client_secret": {"s"},
				"refresh_token": {"r"}, "code": {"c"}, "code_verifier": {"v"}, "resource": {"", "x"},
			},
		},
		agent: &policyenvelope.AgentContext{ID: "550e8400-e29b-41d4-a716-446655440000", CanonicalID: "inventory-assistant", ExternalID: "inventory-agent"},
	}
}

func TestBuildPolicyInput(t *testing.T) {
	publicURL, err := url.Parse("https://broker.example.com")
	require.NoError(t, err)
	input := mustPolicyInput(t, samplePolicyInputs(), publicURL)

	assert.Equal(t, "impersonation", input["type"])
	assert.Equal(t, map[string]any{"ext_authz": "v3", "encoding": "protojson"}, input["version"])
	assert.Equal(t, false, input["truncated_body"])
	http := input["attributes"].(map[string]any)["request"].(map[string]any)["http"].(map[string]any)
	assert.Equal(t, map[string]any{
		"method": "POST", "path": "/oauth2/token", "protocol": "HTTP/1.1", "host": "broker.example.com", "scheme": "https",
		"headers": map[string]any{"content-type": "application/x-www-form-urlencoded", "x-tenant": "acme, blue"},
	}, http)
	assert.Equal(t, []any{"oauth2", "token"}, input["parsed_path"])
	assert.Equal(t, map[string]any{}, input["parsed_query"])
	assert.Equal(t, map[string]any{
		"grant_type": []any{GrantType}, "scope": []any{"read"}, "audience": []any{"https://broker/impersonation/x"}, "resource": []any{"", "x"},
	}, input["parsed_body"], "credential-bearing parameters never reach parsed_body")

	context := input["context"].(map[string]any)
	assert.Equal(t, float64(3), context["client_assertion"].(map[string]any)["level"])
	assert.Equal(t, []any{"ops"}, context["actor_token"].(map[string]any)["groups"])
	assert.Equal(t, map[string]any{"dept": "inventory"}, context["subject_token"].(map[string]any)["profile"])
	assert.Equal(t, false, context["subject_unverified"])
	assert.Equal(t, "human", context["subject_category"])
	assert.Equal(t, map[string]any{"resource": "", "grant_type": GrantType, "scope": "read", "agent_id": "550e8400-e29b-41d4-a716-446655440000"}, context["request"])
	assert.Equal(t, map[string]any{"id": "550e8400-e29b-41d4-a716-446655440000", "canonical_id": "inventory-assistant", "external_id": "inventory-agent", "labels": map[string]any{}}, context["agent"])
	for _, reserved := range []string{"principal", "resource", "grant", "permission_sets", "granted_permission_sets", "granted_permission_sets_available", "agent_session_id"} {
		assert.NotContains(t, context, reserved)
	}
	for _, absent := range []string{"mcp", "source", "destination", "id", "raw_body", "operation"} {
		assert.NotContains(t, input, absent)
	}
	assert.NotContains(t, http, "body")

	encoded, err := json.Marshal(map[string]any(input))
	require.NoError(t, err)
	for _, credential := range []string{"jwt-a", "jwt-b", "jwt-c", "Bearer synthetic", "s=1", "Basic x"} {
		assert.NotContains(t, string(encoded), credential)
	}
}

func mustPolicyInput(t *testing.T, in policyInputs, publicURL *url.URL) ports.PolicyInput {
	t.Helper()
	input, err := buildPolicyInput(in, publicURL)
	require.NoError(t, err)
	return input
}

func TestBuildPolicyInputRejectsAMalformedQuery(t *testing.T) {
	in := samplePolicyInputs()
	in.http.RawQuery = "blocked=1&bad=%zz"
	_, err := buildPolicyInput(in, nil)
	assert.ErrorIs(t, err, policyenvelope.ErrMalformedQuery)
}

func TestBuildPolicyInputEdgeCases(t *testing.T) {
	in := samplePolicyInputs()
	in.clientClaims, in.actorClaims, in.subjectClaims = nil, nil, nil
	in.http.ContentType = "application/json"
	in.http.RawQuery = "trace=1&tag=a&tag=b"
	in.agent = policyenvelope.NewAgentContext(&storage.Agent{ID: id.NewAgentID()})
	input := mustPolicyInput(t, in, nil)

	assert.Nil(t, input["parsed_body"], "parsed_body is null for other content types")
	assert.Equal(t, map[string]any{"trace": []any{"1"}, "tag": []any{"a", "b"}}, input["parsed_query"])
	context := input["context"].(map[string]any)
	assert.Equal(t, map[string]any{}, context["client_assertion"])
	agent := context["agent"].(map[string]any)
	assert.NotContains(t, agent, "canonical_id", "unset identifiers are omitted, never empty")
	assert.NotContains(t, agent, "external_id")

	in.http.ContentType = "application/x-www-form-urlencoded; charset=utf-8"
	assert.NotNil(t, mustPolicyInput(t, in, nil)["parsed_body"])
}

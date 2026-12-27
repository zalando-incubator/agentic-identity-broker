package integration_test

import (
	"encoding/json"
	"os"
	"regexp"
	"testing"

	"github.com/santhosh-tekuri/jsonschema/v6"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"go.yaml.in/yaml/v3"
)

func credentialSchemaValue(t *testing.T, value any) any {
	t.Helper()
	encoded, err := json.Marshal(value)
	require.NoError(t, err)
	var decoded any
	require.NoError(t, json.Unmarshal(encoded, &decoded))
	return decoded
}

func credentialOpenAPINullable(value any) {
	switch node := value.(type) {
	case map[string]any:
		if nullable, _ := node["nullable"].(bool); nullable {
			if kind, ok := node["type"].(string); ok {
				node["type"] = []any{kind, "null"}
			}
		}
		delete(node, "nullable")
		for _, child := range node {
			credentialOpenAPINullable(child)
		}
	case []any:
		for _, child := range node {
			credentialOpenAPINullable(child)
		}
	}
}

func incrementalAuthorizationContract(t *testing.T) (map[string]any, *jsonschema.Compiler) {
	t.Helper()
	encoded, err := os.ReadFile("../../api/enduser/openapi.yaml")
	require.NoError(t, err)
	var document map[string]any
	require.NoError(t, yaml.Unmarshal(encoded, &document))
	root := credentialSchemaValue(t, document).(map[string]any)
	credentialOpenAPINullable(root)
	compiler := jsonschema.NewCompiler()
	require.NoError(t, compiler.AddResource("https://broker.test/enduser-contract.json", root))
	return document, compiler
}

func incrementalAuthorizationSchema(t *testing.T, compiler *jsonschema.Compiler, name string) *jsonschema.Schema {
	t.Helper()
	schema, err := compiler.Compile("https://broker.test/enduser-contract.json#/components/schemas/" + name)
	require.NoError(t, err)
	return schema
}

func TestIncrementalAuthorizationRevisionContract(t *testing.T) {
	document, compiler := incrementalAuthorizationContract(t)
	assert.Equal(t, "3.4.0", document["info"].(map[string]any)["version"])
	paths := document["paths"].(map[string]any)
	token := paths["/oauth2/token"].(map[string]any)["post"].(map[string]any)
	schema := incrementalAuthorizationSchema(t, compiler, "OAuth2Error")
	for _, want := range []struct{ status, name, error string }{
		{"400", "proxy_service_scope_rejected", "invalid_scope"},
		{"500", "proxy_service_scope_lookup_failed", "server_error"},
	} {
		examples := token["responses"].(map[string]any)[want.status].(map[string]any)["content"].(map[string]any)["application/json"].(map[string]any)["examples"].(map[string]any)
		example, ok := examples[want.name]
		if assert.True(t, ok, "missing %s", want.name) {
			value := example.(map[string]any)["value"]
			assert.NoError(t, schema.Validate(credentialSchemaValue(t, value)))
			assert.Equal(t, want.error, value.(map[string]any)["error"])
		}
	}
	encoded, err := os.ReadFile("../../specs/055-incremental-service-authorization/spec.md")
	require.NoError(t, err)
	example := regexp.MustCompile(`(?m)^\{"data":\{"service":.*$`).Find(encoded)
	require.NotEmpty(t, example)
	var body any
	require.NoError(t, json.Unmarshal(example, &body))
	assert.NoError(t, incrementalAuthorizationSchema(t, compiler, "ServiceSessionDetailResponse").Validate(body))
}

func TestReviewedArgumentNamesRevisionContract(t *testing.T) {
	document, _ := incrementalAuthorizationContract(t)
	assert.Contains(t, document["info"].(map[string]any)["description"], "Reviewed Argument Names in Approval Sync (End-User API 3.4.0)")
	summary := document["components"].(map[string]any)["schemas"].(map[string]any)["ToolApprovalSummary"].(map[string]any)
	assert.Contains(t, summary["required"], "reviewed_argument_names")
	names := summary["properties"].(map[string]any)["reviewed_argument_names"].(map[string]any)
	assert.Equal(t, "array", names["type"])
	assert.Equal(t, map[string]any{"type": "string"}, names["items"])
}

func TestAgentIconsRevisionContract(t *testing.T) {
	document, _ := incrementalAuthorizationContract(t)
	info := document["info"].(map[string]any)
	assert.Equal(t, "3.4.0", info["version"])
	assert.Contains(t, info["description"], "Agent Icons (End-User API 3.2.0)")
	assert.Contains(t, info["description"], "Granted Capabilities (End-User API 2.3.0)")
	assert.Contains(t, info["description"], "context.granted_capabilities")
	schemas := document["components"].(map[string]any)["schemas"].(map[string]any)
	for _, member := range []struct{ schema, field string }{
		{"AgentDelegation", "iconSvg"},
		{"AgentDetail", "icon_svg"},
		{"ToolApprovalSingleDetail", "agent_icon_svg"},
	} {
		t.Run(member.schema, func(t *testing.T) {
			owner := schemas[member.schema].(map[string]any)
			if member.schema == "ToolApprovalSingleDetail" {
				owner = owner["allOf"].([]any)[1].(map[string]any)
			}
			property := owner["properties"].(map[string]any)[member.field].(map[string]any)
			assert.Equal(t, []any{map[string]any{"$ref": "#/components/schemas/IconSvg"}}, property["allOf"])
			required, _ := owner["required"].([]any)
			assert.NotContains(t, required, member.field)
		})
	}
	t.Run("CIMDMetadata_informational_logo", func(t *testing.T) {
		owner := schemas["CIMDMetadata"].(map[string]any)
		logo := owner["properties"].(map[string]any)["logo_uri"].(map[string]any)
		assert.Equal(t, "string", logo["type"])
		assert.Equal(t, "uri", logo["format"])
		assert.Equal(t, true, logo["nullable"])
		assert.NotContains(t, owner["required"], "logo_uri")
		deprecated, _ := logo["deprecated"].(bool)
		assert.False(t, deprecated)
		for _, phrase := range []string{"Client-asserted informational", "Never Agent identity artwork", "cannot override operator SVG", "absent, loading, or failed icon fallback", "CIMD section renders no artwork"} {
			assert.Contains(t, logo["description"], phrase)
		}
	})
	assert.Contains(t, schemas["AgentDetail"].(map[string]any)["description"], "Mixed-casing compatibility")
	for _, member := range []struct{ schema, replacement string }{
		{"AgentDelegation", "iconSvg"},
		{"AgentDetail", "icon_svg"},
	} {
		t.Run(member.schema+"_legacy_logo", func(t *testing.T) {
			owner := schemas[member.schema].(map[string]any)
			logo := owner["properties"].(map[string]any)["logoUrl"].(map[string]any)
			assert.Equal(t, true, logo["deprecated"])
			assert.Equal(t, "string", logo["type"])
			assert.Equal(t, "uri", logo["format"])
			assert.Equal(t, true, logo["nullable"])
			assert.NotContains(t, owner["required"], "logoUrl")
			for _, phrase := range []string{member.replacement, "unpopulated", "3.x", "4.0.0", "not 3.2.0"} {
				assert.Contains(t, logo["description"], phrase)
			}
		})
	}
}

func TestAgentIconsCompatibleSchemaContract(t *testing.T) {
	var neutral map[string]any
	for _, api := range []string{"admin", "enduser"} {
		t.Run(api, func(t *testing.T) {
			encoded, err := os.ReadFile("../../api/" + api + "/openapi.yaml")
			require.NoError(t, err)
			var document map[string]any
			require.NoError(t, yaml.Unmarshal(encoded, &document))
			schemas := document["components"].(map[string]any)["schemas"].(map[string]any)
			value, ok := schemas["IconSvg"]
			require.True(t, ok, "missing owner-neutral IconSvg")
			base := value.(map[string]any)
			constraints := make(map[string]any)
			for key, value := range base {
				if key != "description" && key != "example" {
					constraints[key] = value
				}
			}
			assert.Equal(t, map[string]any{"type": "string", "nullable": true, "minLength": 1}, constraints,
				"retain effective service constraints; decoded byte bounds are not character bounds")
			if neutral == nil {
				neutral = base
			} else {
				assert.Equal(t, neutral, base, "both APIs publish the same owner-neutral policy")
			}
			root := credentialSchemaValue(t, document).(map[string]any)
			credentialOpenAPINullable(root)
			compiler := jsonschema.NewCompiler()
			const location = "https://broker.test/icon-contract.json"
			require.NoError(t, compiler.AddResource(location, root))
			names := []string{"ServiceIconSvg"}
			if api == "admin" {
				names = append(names, "AgentIconSvg")
			}
			for _, name := range names {
				t.Run(name, func(t *testing.T) {
					wrapper := schemas[name].(map[string]any)
					assert.Equal(t, []any{map[string]any{"$ref": "#/components/schemas/IconSvg"}}, wrapper["allOf"])
					for key := range wrapper {
						assert.Contains(t, []string{"allOf", "description", "example"}, key, "wrapper must not alter effective constraints")
					}
					schema, err := compiler.Compile(location + "#/components/schemas/" + name)
					require.NoError(t, err)
					assert.NoError(t, schema.Validate(nil))
					assert.NoError(t, schema.Validate(`<svg xmlns="http://www.w3.org/2000/svg"/>`))
					require.Error(t, schema.Validate(""))
					require.Error(t, schema.Validate(12))
					require.Error(t, schema.Validate(map[string]any{}))
				})
			}
		})
	}
}

func TestIncrementalAuthorizationSessionDetailContract(t *testing.T) {
	document, compiler := incrementalAuthorizationContract(t)
	schema := incrementalAuthorizationSchema(t, compiler, "ServiceSessionDetailResponse")
	paths := document["paths"].(map[string]any)
	operation := paths["/api/third-party/sessions/{service}"].(map[string]any)["get"].(map[string]any)
	assert.Equal(t, "getServiceSessionDetail", operation["operationId"])
	assert.Equal(t, []any{map[string]any{"preAuth": []any{}}}, operation["security"])
	responses := operation["responses"].(map[string]any)
	for _, status := range []string{"200", "401", "404", "500"} {
		assert.Contains(t, responses, status)
	}
	examples := responses["200"].(map[string]any)["content"].(map[string]any)["application/json"].(map[string]any)["examples"].(map[string]any)
	for name, example := range examples {
		t.Run(name, func(t *testing.T) {
			body := credentialSchemaValue(t, example.(map[string]any)["value"])
			require.NoError(t, schema.Validate(body))
			data := body.(map[string]any)["data"].(map[string]any)
			for _, field := range []string{"service", "session", "dependent_agents"} {
				t.Run("requires_"+field, func(t *testing.T) {
					copy := credentialSchemaValue(t, body).(map[string]any)
					delete(copy["data"].(map[string]any), field)
					assert.Error(t, schema.Validate(copy))
				})
			}
			if data["session"] != nil {
				delete(data["session"].(map[string]any), "id")
				assert.Error(t, schema.Validate(body), "non-null sessions retain SessionStatus requirements")
			}
		})
	}
}

func TestIncrementalAuthorizationConsentContract(t *testing.T) {
	_, compiler := incrementalAuthorizationContract(t)
	schema := incrementalAuthorizationSchema(t, compiler, "RequestedServiceCoverage")
	for _, usability := range []string{"usable", "missing", "unusable", "unavailable"} {
		t.Run(usability, func(t *testing.T) {
			body := map[string]any{
				"service_id":      "880e8400-e29b-41d4-a716-446655440010",
				"display_name":    "GitHub Production",
				"required_scopes": []any{"repo", "user:email"},
				"usability":       usability,
				"covering_permission_sets": []any{map[string]any{
					"permission_set_id":        "770e8400-e29b-41d4-a716-446655440001",
					"supplied_required_scopes": []any{"repo"},
					"usability":                usability,
				}},
			}
			require.NoError(t, schema.Validate(body))
			candidate := body["covering_permission_sets"].([]any)[0].(map[string]any)
			candidate["usability"] = "connected"
			require.Error(t, schema.Validate(body), "connectionStatus is not contribution usability")
			candidate["usability"] = usability
			body["usability"] = "unusable_definitive"
			assert.Error(t, schema.Validate(body), "internal classifications are not public API values")
		})
	}
	document, _ := incrementalAuthorizationContract(t)
	components := document["components"].(map[string]any)["schemas"].(map[string]any)
	detail := components["GetAgentDetailResponse"].(map[string]any)["properties"].(map[string]any)["data"].(map[string]any)
	assert.Contains(t, detail["required"], "requested_service_ids")
	assert.Contains(t, detail["required"], "requested_service_coverage")
	detailSchema := incrementalAuthorizationSchema(t, compiler, "GetAgentDetailResponse")
	operation := document["paths"].(map[string]any)["/api/consent/agents/{agent-id}"].(map[string]any)["get"].(map[string]any)
	examples := operation["responses"].(map[string]any)["200"].(map[string]any)["content"].(map[string]any)["application/json"].(map[string]any)["examples"].(map[string]any)
	for name, example := range examples {
		t.Run(name, func(t *testing.T) {
			assert.NoError(t, detailSchema.Validate(credentialSchemaValue(t, example.(map[string]any)["value"])))
		})
	}
}

func TestIncrementalAuthorizationExchangeErrorContract(t *testing.T) {
	document, compiler := incrementalAuthorizationContract(t)
	tokenSchema := incrementalAuthorizationSchema(t, compiler, "OAuth2TokenResponse")
	operation := document["paths"].(map[string]any)["/oauth2/token"].(map[string]any)["post"].(map[string]any)
	examples := operation["responses"].(map[string]any)["200"].(map[string]any)["content"].(map[string]any)["application/json"].(map[string]any)["examples"].(map[string]any)
	for _, name := range []string{"local_service_scope", "narrowed_local_refresh"} {
		t.Run(name, func(t *testing.T) {
			assert.NoError(t, tokenSchema.Validate(credentialSchemaValue(t, examples[name].(map[string]any)["value"])))
		})
	}
	schema := incrementalAuthorizationSchema(t, compiler, "OAuth2Error")
	for _, code := range []string{"invalid_grant", "access_denied", "invalid_scope", "server_error"} {
		t.Run(code, func(t *testing.T) {
			assert.NoError(t, schema.Validate(map[string]any{"error": code}))
		})
	}
	assert.NoError(t, schema.Validate(map[string]any{
		"error":     "invalid_grant",
		"error_uri": "https://broker.example.com/api/third-party/880e8400-e29b-41d4-a716-446655440010/oauth2/authorize?redirect_uri=https%3A%2F%2Fbroker.example.com%2Fsessions%2Fgithub",
		"scope":     "https://broker.example.com/sessions/github",
	}))
}

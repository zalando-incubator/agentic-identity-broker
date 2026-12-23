//go:build integration

package integration

import (
	"bytes"
	"encoding/json"
	"io"
	"maps"
	"net/http"
	"net/url"
	"os"
	"slices"
	"strings"
	"sync"
	"testing"

	e2ebootstrap "github.com/agentic-identity-broker/agentic-identity-broker/tests/e2e/bootstrap"
	"github.com/agentic-identity-broker/agentic-identity-broker/tests/e2e/fixtures"
	"github.com/agentic-identity-broker/agentic-identity-broker/tests/e2e/helpers"
	"github.com/agentic-identity-broker/agentic-identity-broker/tests/integration/bootstrap"
	"github.com/santhosh-tekuri/jsonschema/v6"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"go.yaml.in/yaml/v3"
)

var credentialPostgres struct {
	sync.Once
	err error
}

// Use the infrastructure package's database template for the shared E2E journey.
func requireCredentialPostgres(t *testing.T) {
	t.Helper()
	pg := bootstrap.RequireSharedPostgres(t)
	template := pg.MigratedTemplateName(t)
	credentialPostgres.Do(func() {
		conn, err := url.Parse(pg.ConnectionString("postgres"))
		if err != nil {
			credentialPostgres.err = err
			return
		}
		password, _ := conn.User.Password()
		data, err := json.Marshal(e2ebootstrap.SharedPostgresInfo{
			Host: conn.Hostname(), Port: conn.Port(), User: conn.User.Username(), Password: password,
			AdminDB: "postgres", TemplateDB: template,
		})
		if err != nil {
			credentialPostgres.err = err
			return
		}
		credentialPostgres.err = e2ebootstrap.ConfigureSharedPostgresFromBytes(data)
	})
	require.NoError(t, credentialPostgres.err)
}

// These contracts use the same loader, production Builder, separate administrative
// and end-user routers, and protocol provider as the acceptance journeys.
func newCredentialAPIJourney(t *testing.T) (*helpers.OAuth2CredentialJourney, map[string]string) {
	t.Helper()
	requireCredentialPostgres(t)
	journey, err := helpers.NewOAuth2CredentialJourney()
	require.NoError(t, err)
	t.Cleanup(func() { require.NoError(t, journey.Close()) })
	binding, err := journey.WritePair(fixtures.CredentialClientID, fixtures.CredentialClientSecret)
	require.NoError(t, err)
	require.NoError(t, journey.Start(map[string]map[string]string{"api-source": binding}))
	return journey, binding
}

func credentialAPIRequest(t *testing.T, journey *helpers.OAuth2CredentialJourney, method, path string, body any, headers map[string]string) (*http.Response, any) {
	t.Helper()
	var encoded []byte
	if body != nil {
		var err error
		encoded, err = json.Marshal(body)
		require.NoError(t, err)
	}
	requestHeaders := map[string]string{"Content-Type": "application/json"}
	for key, value := range headers {
		requestHeaders[key] = value
	}
	response, err := journey.Admin.DirectRequest(method, path, journey.Principal, requestHeaders, bytes.NewReader(encoded))
	require.NoError(t, err)
	defer func() { require.NoError(t, response.Body.Close()) }()
	var result any
	require.NoError(t, json.NewDecoder(response.Body).Decode(&result))
	return response, result
}

func credentialAPIObject(t *testing.T, journey *helpers.OAuth2CredentialJourney, method, path string, body any, headers map[string]string, status int) (*http.Response, map[string]any) {
	t.Helper()
	response, result := credentialAPIRequest(t, journey, method, path, body, headers)
	require.Equal(t, status, response.StatusCode, "response: %v", result)
	object, ok := result.(map[string]any)
	require.True(t, ok, "expected an object, got %T", result)
	return response, object
}

func credentialAPIServiceRequest(journey *helpers.OAuth2CredentialJourney, source string) map[string]any {
	return fixtures.CredentialServiceRequest("api-source", journey.Upstream.URL(), source)
}

func credentialAPIReplace(t *testing.T, journey *helpers.OAuth2CredentialJourney, path string, credential map[string]any, etag string, status int) (*http.Response, map[string]any) {
	t.Helper()
	return credentialAPIObject(t, journey, http.MethodPut, path+"/credential", credential, map[string]string{"If-Match": etag}, status)
}

func credentialAPIBlock(t *testing.T, service map[string]any) map[string]any {
	t.Helper()
	credential, err := helpers.ServiceCredential(service)
	require.NoError(t, err)
	return credential
}

func credentialSchemaValue(t *testing.T, value any) any {
	t.Helper()
	encoded, err := json.Marshal(value)
	require.NoError(t, err)
	var decoded any
	require.NoError(t, json.Unmarshal(encoded, &decoded))
	return decoded
}

// OpenAPI 3.0's nullable is the only dialect adaptation. In particular, retain
// required, oneOf, not, enums and field-presence constraints from the approved API.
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

func credentialAPISchemas(t *testing.T) map[string]*jsonschema.Schema {
	t.Helper()
	encoded, err := os.ReadFile("../../../api/admin/openapi.yaml")
	require.NoError(t, err)
	var document map[string]any
	require.NoError(t, yaml.Unmarshal(encoded, &document))
	components := document["components"].(map[string]any)
	root := map[string]any{
		"$schema":    "http://json-schema.org/draft-07/schema#",
		"components": map[string]any{"schemas": components["schemas"]},
	}
	credentialOpenAPINullable(root)
	compiler := jsonschema.NewCompiler()
	const location = "https://broker.test/admin-contract.json"
	require.NoError(t, compiler.AddResource(location, root))
	schemas := make(map[string]*jsonschema.Schema)
	for _, name := range []string{"ServiceCreateRequest", "ServiceUpdateRequest", "ServiceCredentialWriteRequest", "ServiceCredentialMetadata", "Service"} {
		schema, err := compiler.Compile(location + "#/components/schemas/" + name)
		require.NoError(t, err)
		schemas[name] = schema
	}
	return schemas
}

func assertCredentialAPIService(t *testing.T, schemas map[string]*jsonschema.Schema, body map[string]any, source string, binding map[string]string) {
	t.Helper()
	require.NoError(t, schemas["Service"].Validate(body), "actual HTTP representation must satisfy the Admin API contract")
	credential := credentialAPIBlock(t, body)
	assert.Equal(t, source, credential["credential_source"])
	for _, field := range []string{"client_id_file", "client_secret_file", "credential_files", "credential_source_transitioned"} {
		assert.NotContains(t, body, field)
	}
	encoded, err := json.Marshal(body)
	require.NoError(t, err)
	for _, forbidden := range []string{fixtures.CredentialClientSecret, binding["client_id_file"], binding["client_secret_file"]} {
		assert.NotContains(t, string(encoded), forbidden)
	}
	if source == "filesystem" {
		assert.NotContains(t, credential, "client_id")
		assert.Equal(t, false, credential["secret_stored"])
		assert.NotContains(t, string(encoded), fixtures.CredentialClientID)
		return
	}
	assert.NotEmpty(t, credential["client_id"])
	assert.Equal(t, credential["token_endpoint_auth_method"] == nil, credential["secret_stored"])
}

func TestServiceCredentialSourceAPIAllCRUDRepresentations(t *testing.T) {
	schemas := credentialAPISchemas(t)
	for _, mode := range []string{"default-stored", "stored", "filesystem", "filesystem-github", "public-stored"} {
		t.Run(mode, func(t *testing.T) {
			journey, binding := newCredentialAPIJourney(t)
			source := "stored"
			request := credentialAPIServiceRequest(journey, source)
			switch mode {
			case "default-stored":
				delete(request["credential"].(map[string]any), "credential_source")
			case "filesystem", "filesystem-github":
				source = "filesystem"
				request = credentialAPIServiceRequest(journey, source)
				if mode == "filesystem-github" {
					request["oauth2_flavor"] = "github"
				}
			case "public-stored":
				request["credential"].(map[string]any)["token_endpoint_auth_method"] = "none"
				delete(request["credential"].(map[string]any), "client_secret")
			}
			require.NoError(t, schemas["ServiceCreateRequest"].Validate(credentialSchemaValue(t, request)))
			_, created := credentialAPIObject(t, journey, http.MethodPost, "/api/services", request, nil, http.StatusCreated)
			assertCredentialAPIService(t, schemas, created, source, binding)
			if source == "stored" {
				assert.Equal(t, fixtures.CredentialClientID, credentialAPIBlock(t, created)["client_id"])
			}
			serviceID := created["id"].(string)
			path := "/api/services/" + serviceID
			response, read := credentialAPIObject(t, journey, http.MethodGet, path, nil, nil, http.StatusOK)
			assertCredentialAPIService(t, schemas, read, source, binding)
			assert.Equal(t, created, read)
			require.Regexp(t, `^"[0-9]+"$`, response.Header.Get("ETag"))
			_, byCanonicalID := credentialAPIObject(t, journey, http.MethodGet, "/api/services/api-source", nil, nil, http.StatusOK)
			assert.Equal(t, read, byCanonicalID)

			credentialResponse, credential := credentialAPIObject(t, journey, http.MethodGet, path+"/credential", nil, nil, http.StatusOK)
			require.NoError(t, schemas["ServiceCredentialMetadata"].Validate(credential))
			assert.Equal(t, credentialAPIBlock(t, read), credential)
			assert.Equal(t, response.Header.Get("ETag"), credentialResponse.Header.Get("ETag"))

			delete(request, "credential")
			delete(request, "canonical_id")
			delete(request, "protected_resources")
			request["display_name"] = "Replacement metadata"
			require.NoError(t, schemas["ServiceUpdateRequest"].Validate(credentialSchemaValue(t, request)))
			_, updated := credentialAPIObject(t, journey, http.MethodPut, path, request, nil, http.StatusOK)
			assertCredentialAPIService(t, schemas, updated, source, binding)
			if source == "stored" {
				assert.Equal(t, fixtures.CredentialClientID, credentialAPIBlock(t, updated)["client_id"])
			}
			assert.Equal(t, credential, updated["credential"], "a configuration write keeps the credential")
			assert.Equal(t, "api-source", updated["canonical_id"])
			assert.Equal(t, "Replacement metadata", updated["display_name"])
			assert.Equal(t, created["created_at"], updated["created_at"])
			assert.Equal(t, created["protected_resources"], updated["protected_resources"])
			_, read = credentialAPIObject(t, journey, http.MethodGet, path, nil, nil, http.StatusOK)
			assert.Equal(t, updated, read)
			assertCredentialAPIService(t, schemas, read, source, binding)
			response, listed := credentialAPIRequest(t, journey, http.MethodGet, "/api/services", nil, nil)
			require.Equal(t, http.StatusOK, response.StatusCode)
			services, ok := listed.([]any)
			require.True(t, ok)
			require.Len(t, services, 1)
			assert.Equal(t, read, services[0])
			assertCredentialAPIService(t, schemas, services[0].(map[string]any), source, binding)
			assert.Empty(t, journey.Upstream.GetTokenRequests())
			assert.Zero(t, journey.Upstream.GetAuthorizationRequestCount())
		})
	}
}

func TestServiceCredentialSourceAPIRejectsInvalidRequestsWithoutMutation(t *testing.T) {
	schemas := credentialAPISchemas(t)
	type invalidCase struct {
		name   string
		source string
		field  string
		value  any
		omit   bool
		// prose marks a rule across members, or a format, that the schema only describes.
		prose bool
	}
	prose := func(cases []invalidCase) []invalidCase {
		for i := range cases {
			cases[i].prose = true
		}
		return cases
	}
	shared := []invalidCase{}
	add := func(cases []invalidCase, prefix, source, field string, values ...any) []invalidCase {
		for _, value := range values {
			encoded, err := json.Marshal(value)
			require.NoError(t, err)
			cases = append(cases, invalidCase{name: prefix + field + "=" + string(encoded), source: source, field: field, value: value})
		}
		return cases
	}
	shared = add(shared, "", "stored", "credential_source", nil, "", "Filesystem", " filesystem", "unknown", 1, true, []any{"filesystem"}, map[string]any{"source": "filesystem"})
	for _, field := range []string{"client_id", "client_secret"} {
		shared = add(shared, "filesystem/", "filesystem", field, nil, "", 1, true, []any{}, map[string]any{})
		shared = append(shared, prose(add(nil, "filesystem/", "filesystem", field, "inline-synthetic-value"))...)
		shared = add(shared, "stored/", "stored", field, nil, "", 1, true, []any{}, map[string]any{})
		shared = append(shared, invalidCase{name: "stored/omit-" + field, source: "stored", field: field, omit: true, prose: true})
	}
	shared = append(shared, prose(add(nil, "excluded/", "filesystem", "token_endpoint_auth_method", "none", "private_key_jwt"))...)
	for _, field := range []string{"client_id_file", "client_secret_file", "credential_files", "credential_source_transitioned"} {
		shared = add(shared, "configuration-boundary/", "stored", field, nil, "", "/administrator-controlled/path", map[string]any{"api-source": "/path"}, true)
	}
	malformed := []any{"", " ", "invalid/slash", strings.Repeat("x", 129)}
	wrongTypes := []any{1, true, []any{}, map[string]any{}}
	const uuidForm = "00000000-0000-0000-0000-000000000001"
	filesystemOnly := prose(add(nil, "excluded/", "filesystem", "oauth2_flavor", "google"))
	filesystemOnly = append(filesystemOnly, prose(add(nil, "filesystem/", "filesystem", "canonical_id", uuidForm))...)
	filesystemOnly = add(filesystemOnly, "filesystem/", "filesystem", "canonical_id", wrongTypes...)
	// Null means absence at create, which a filesystem service does not permit.
	createOnly := append(slices.Clone(filesystemOnly), prose(add(nil, "filesystem/", "filesystem", "canonical_id", nil))...)
	createOnly = add(createOnly, "filesystem/", "filesystem", "canonical_id", malformed...)
	writeOnly := append(slices.Clone(filesystemOnly), prose(add(nil, "filesystem/", "filesystem", "canonical_id", malformed...))...)
	writeOnly = append(writeOnly, invalidCase{name: "omit-credential_source", source: "stored", field: "credential_source", omit: true})

	set := func(object map[string]any, test invalidCase) {
		if test.omit {
			delete(object, test.field)
		} else {
			object[test.field] = test.value
		}
	}
	for _, target := range []string{"create", "credential write"} {
		t.Run(target, func(t *testing.T) {
			journey, _ := newCredentialAPIJourney(t)
			_, created := credentialAPIObject(t, journey, http.MethodPost, "/api/services", credentialAPIServiceRequest(journey, "stored"), nil, http.StatusCreated)
			path := "/api/services/" + created["id"].(string)
			beforeResponse, before := credentialAPIObject(t, journey, http.MethodGet, path, nil, nil, http.StatusOK)
			beforeETag := beforeResponse.Header.Get("ETag")
			reject := func(t *testing.T, test invalidCase, configuration bool) {
				request := credentialAPIServiceRequest(journey, test.source)
				credential := request["credential"].(map[string]any)
				if target == "create" {
					delete(request, "protected_resources")
					request["display_name"] = "Must never be committed"
					request["canonical_id"] = "rejected-source"
					if configuration {
						set(request, test)
					} else {
						set(credential, test)
					}
					assert.Equal(t, test.prose, schemas["ServiceCreateRequest"].Validate(credentialSchemaValue(t, request)) == nil, "the schema must reject this request unless only its description states the rule")
					credentialAPIObject(t, journey, http.MethodPost, "/api/services", request, nil, http.StatusBadRequest)
				} else {
					set(credential, test)
					assert.Equal(t, test.prose, schemas["ServiceCredentialWriteRequest"].Validate(credentialSchemaValue(t, credential)) == nil, "the schema must reject this request unless only its description states the rule")
					credentialAPIReplace(t, journey, path, credential, beforeETag, http.StatusBadRequest)
				}
				afterResponse, after := credentialAPIObject(t, journey, http.MethodGet, path, nil, nil, http.StatusOK)
				assert.Equal(t, before, after, "invalid source input cannot mutate any service metadata or credential")
				assert.Equal(t, beforeETag, afterResponse.Header.Get("ETag"))
				response, listed := credentialAPIRequest(t, journey, http.MethodGet, "/api/services", nil, nil)
				require.Equal(t, http.StatusOK, response.StatusCode)
				assert.Equal(t, []any{before}, listed, "rejected registration must not leave a service")
				assert.Empty(t, journey.Upstream.GetTokenRequests())
				assert.Zero(t, journey.Upstream.GetAuthorizationRequestCount())
			}
			for _, test := range shared {
				t.Run(test.name, func(t *testing.T) { reject(t, test, false) })
			}
			specific, configuration := writeOnly, false
			if target == "create" {
				specific, configuration = createOnly, true
			}
			for _, test := range specific {
				t.Run(test.name, func(t *testing.T) { reject(t, test, configuration) })
			}
		})
	}
}

func TestServiceCredentialSourceAPIConfigurationWriteKeepsStoredCredential(t *testing.T) {
	schemas := credentialAPISchemas(t)
	schema := schemas["ServiceUpdateRequest"]
	journey, binding := newCredentialAPIJourney(t)
	_, created := credentialAPIObject(t, journey, http.MethodPost, "/api/services", credentialAPIServiceRequest(journey, "stored"), nil, http.StatusCreated)
	path := "/api/services/" + created["id"].(string)
	configuration := func() map[string]any {
		request := credentialAPIServiceRequest(journey, "stored")
		delete(request, "protected_resources")
		delete(request, "credential")
		return request
	}
	for _, form := range []string{"omitted", "echoed"} {
		t.Run(form, func(t *testing.T) {
			request := configuration()
			if form == "echoed" {
				request["credential"] = created["credential"]
			}
			request["display_name"] = "Credential " + form
			require.NoError(t, schema.Validate(credentialSchemaValue(t, request)))
			_, updated := credentialAPIObject(t, journey, http.MethodPut, path, request, nil, http.StatusOK)
			assertCredentialAPIService(t, schemas, updated, "stored", binding)
			assert.Equal(t, request["display_name"], updated["display_name"])
			assert.Equal(t, created["credential"], updated["credential"])
		})
	}

	beforeResponse, before := credentialAPIObject(t, journey, http.MethodGet, path, nil, nil, http.StatusOK)
	beforeETag := beforeResponse.Header.Get("ETag")
	refuse := func(t *testing.T, request map[string]any, status int) map[string]any {
		t.Helper()
		_, refusal := credentialAPIObject(t, journey, http.MethodPut, path, request, nil, status)
		afterResponse, after := credentialAPIObject(t, journey, http.MethodGet, path, nil, nil, http.StatusOK)
		assert.Equal(t, before, after)
		assert.Equal(t, beforeETag, afterResponse.Header.Get("ETag"))
		return refusal
	}
	for _, member := range []string{"client_secret", "client_id", "credential_source", "client_registration", "token_endpoint_auth_method"} {
		for _, value := range []any{nil, "", "inline-synthetic-value"} {
			encoded, err := json.Marshal(value)
			require.NoError(t, err)
			t.Run("refuses/"+member+"="+string(encoded), func(t *testing.T) {
				request := configuration()
				request[member] = value
				require.Error(t, schema.Validate(credentialSchemaValue(t, request)))
				refuse(t, request, http.StatusBadRequest)
			})
		}
	}
	t.Run("changed token_endpoint with protected_resources without If-Match returns 428", func(t *testing.T) {
		request := configuration()
		request["protected_resources"] = []string{journey.Upstream.URL() + "/resource"}
		request["endpoints"].(map[string]any)["token_endpoint"] = journey.Upstream.URL() + "/oauth/other-token"
		require.NoError(t, schema.Validate(credentialSchemaValue(t, request)))
		refuse(t, request, http.StatusPreconditionRequired)
	})
	for _, tc := range []struct {
		name   string
		mutate func(map[string]any)
	}{
		{"token endpoint", func(request map[string]any) {
			request["endpoints"].(map[string]any)["token_endpoint"] = journey.Upstream.URL() + "/oauth/other-token"
		}},
		{"google flavor", func(request map[string]any) { request["oauth2_flavor"] = "google" }},
		{"cimd registration", func(request map[string]any) {
			request["credential"] = map[string]any{"client_registration": "cimd"}
		}},
		{"private_key_jwt auth method", func(request map[string]any) {
			request["credential"] = map[string]any{"token_endpoint_auth_method": "private_key_jwt"}
		}},
		{"protected-resource discovery", func(request map[string]any) {
			delete(request, "endpoints")
			request["discovery"] = map[string]any{"enable_discovery": true, "resource_url": "https://mcp.example.test/resource"}
		}},
	} {
		t.Run("conflict/"+tc.name, func(t *testing.T) {
			request := configuration()
			tc.mutate(request)
			refusal := refuse(t, request, http.StatusConflict)
			assert.Equal(t, "conflict", refusal["error"])
		})
	}
}

func TestServiceCredentialSourceAPIMissingFilesystemCanonicalIDOnCreate(t *testing.T) {
	journey, _ := newCredentialAPIJourney(t)
	request := credentialAPIServiceRequest(journey, "filesystem")
	delete(request, "canonical_id")
	credentialAPIObject(t, journey, http.MethodPost, "/api/services", request, nil, http.StatusBadRequest)
	response, result := credentialAPIRequest(t, journey, http.MethodGet, "/api/services", nil, nil)
	require.Equal(t, http.StatusOK, response.StatusCode)
	assert.Empty(t, result)
}

func TestServiceCredentialSourceAPIFilesystemConfigurationRejectsInlinePresence(t *testing.T) {
	journey, binding := newCredentialAPIJourney(t)
	schemas := credentialAPISchemas(t)
	_, created := credentialAPIObject(t, journey, http.MethodPost, "/api/services", credentialAPIServiceRequest(journey, "filesystem"), nil, http.StatusCreated)
	path := "/api/services/" + created["id"].(string)
	beforeResponse, before := credentialAPIObject(t, journey, http.MethodGet, path, nil, nil, http.StatusOK)
	for _, field := range []string{"client_id", "client_secret"} {
		for _, value := range []any{nil, "", "inline-synthetic-value"} {
			request := credentialAPIServiceRequest(journey, "filesystem")
			delete(request, "credential")
			delete(request, "protected_resources")
			request[field] = value
			credentialAPIObject(t, journey, http.MethodPut, path, request, nil, http.StatusBadRequest)
			afterResponse, after := credentialAPIObject(t, journey, http.MethodGet, path, nil, nil, http.StatusOK)
			assert.Equal(t, before, after)
			assert.Equal(t, beforeResponse.Header.Get("ETag"), afterResponse.Header.Get("ETag"))
			assertCredentialAPIService(t, schemas, after, "filesystem", binding)
		}
	}
}

func TestServiceCredentialSourceAPITransitionsPreserveConfigurationAndETagContracts(t *testing.T) {
	journey, binding := newCredentialAPIJourney(t)
	schemas := credentialAPISchemas(t)
	require.NoError(t, os.Remove(binding["client_id_file"]))
	require.NoError(t, os.Remove(binding["client_secret_file"]))
	_, created := credentialAPIObject(t, journey, http.MethodPost, "/api/services", credentialAPIServiceRequest(journey, "stored"), nil, http.StatusCreated)
	path := "/api/services/" + created["id"].(string)
	beforeResponse, before := credentialAPIObject(t, journey, http.MethodGet, path, nil, nil, http.StatusOK)
	originalETag := beforeResponse.Header.Get("ETag")
	configurationOf := func(service map[string]any) map[string]any {
		configuration := maps.Clone(service)
		delete(configuration, "credential")
		delete(configuration, "updated_at")
		return configuration
	}
	replace := func(credential map[string]any, etag string) (string, map[string]any) {
		t.Helper()
		require.NoError(t, schemas["ServiceCredentialWriteRequest"].Validate(credentialSchemaValue(t, credential)))
		response, metadata := credentialAPIReplace(t, journey, path, credential, etag, http.StatusOK)
		require.NoError(t, schemas["ServiceCredentialMetadata"].Validate(metadata))
		readResponse, read := credentialAPIObject(t, journey, http.MethodGet, path, nil, nil, http.StatusOK)
		assert.Equal(t, metadata, read["credential"])
		assert.Equal(t, response.Header.Get("ETag"), readResponse.Header.Get("ETag"))
		assert.NotEqual(t, etag, response.Header.Get("ETag"))
		return response.Header.Get("ETag"), read
	}

	filesystem := map[string]any{"credential_source": "filesystem"}
	credentialAPIObject(t, journey, http.MethodPut, path+"/credential", filesystem, nil, http.StatusPreconditionRequired)
	credentialAPIReplace(t, journey, path, filesystem, `"999999"`, http.StatusPreconditionFailed)
	afterResponse, unchanged := credentialAPIObject(t, journey, http.MethodGet, path, nil, nil, http.StatusOK)
	assert.Equal(t, before, unchanged)
	assert.Equal(t, originalETag, afterResponse.Header.Get("ETag"))
	_, transitioned := replace(filesystem, originalETag)
	assertCredentialAPIService(t, schemas, transitioned, "filesystem", binding)
	assert.Equal(t, configurationOf(before), configurationOf(transitioned))

	configuration := credentialAPIServiceRequest(journey, "filesystem")
	delete(configuration, "credential")
	delete(configuration, "canonical_id")
	delete(configuration, "protected_resources")
	configuration["display_name"] = "Filesystem metadata replacement"
	preservedResponse, preserved := credentialAPIObject(t, journey, http.MethodPut, path, configuration, nil, http.StatusOK)
	preservedETag := preservedResponse.Header.Get("ETag")
	assertCredentialAPIService(t, schemas, preserved, "filesystem", binding)
	assert.Equal(t, transitioned["canonical_id"], preserved["canonical_id"])
	assert.Equal(t, transitioned["protected_resources"], preserved["protected_resources"])
	assert.Equal(t, transitioned["credential"], preserved["credential"])

	const reverseClientID = "explicit-reverse-client"
	const reverseSecret = "explicit-reverse-secret"
	stored := map[string]any{"credential_source": "stored", "client_id": reverseClientID, "client_secret": reverseSecret}
	for _, field := range []string{"client_id", "client_secret"} {
		invalid := maps.Clone(stored)
		delete(invalid, field)
		credentialAPIReplace(t, journey, path, invalid, preservedETag, http.StatusBadRequest)
		_, current := credentialAPIObject(t, journey, http.MethodGet, path, nil, nil, http.StatusOK)
		assert.Equal(t, preserved, current)
	}
	_, reversed := replace(stored, preservedETag)
	assertCredentialAPIService(t, schemas, reversed, "stored", binding)
	assert.Equal(t, reverseClientID, credentialAPIBlock(t, reversed)["client_id"], "reverse transitions use supplied credentials, never current file contents")
	assert.Equal(t, configurationOf(preserved), configurationOf(reversed))
	credentialAPIReplace(t, journey, path, filesystem, originalETag, http.StatusPreconditionFailed)
	_, afterConflict := credentialAPIObject(t, journey, http.MethodGet, path, nil, nil, http.StatusOK)
	assert.Equal(t, reversed, afterConflict)
	assert.Empty(t, journey.Upstream.GetTokenRequests())
	// Neither transition required available files. After reversal the real
	// provider protocol must receive the explicitly supplied pair, not a file value.
	response, err := journey.EndUser.AuthenticatedGET("/api/third-party/"+created["id"].(string)+"/oauth2/authorize?redirect_uri="+url.QueryEscape(journey.Config.Server.EndUser.PublicURL+"/done"), journey.Principal)
	require.NoError(t, err)
	authorization, err := url.Parse(response.Header.Get("Location"))
	require.NoError(t, err)
	require.NoError(t, response.Body.Close())
	require.Equal(t, http.StatusFound, response.StatusCode)
	assert.Equal(t, reverseClientID, authorization.Query().Get("client_id"))
	callback, err := helpers.ProviderAuthorizationCallback(authorization.String())
	require.NoError(t, err)
	response, err = journey.EndUser.AuthenticatedGET(callback.RequestURI(), journey.Principal)
	require.NoError(t, err)
	completed, err := url.Parse(response.Header.Get("Location"))
	require.NoError(t, err)
	require.NoError(t, response.Body.Close())
	require.Equal(t, http.StatusFound, response.StatusCode)
	require.Equal(t, "true", completed.Query().Get("success"))
	requests := journey.Upstream.GetTokenRequests()
	require.NotEmpty(t, requests)
	for _, request := range requests {
		clientID, clientSecret, err := helpers.CredentialTokenRequest(request)
		require.NoError(t, err)
		assert.Equal(t, reverseClientID, clientID)
		assert.Equal(t, reverseSecret, clientSecret)
	}
	_, afterAuthentication := credentialAPIObject(t, journey, http.MethodGet, path, nil, nil, http.StatusOK)
	assert.Equal(t, reversed, afterAuthentication)
}

func TestServiceCredentialSourceAPIWritesReplaceCompletely(t *testing.T) {
	journey, binding := newCredentialAPIJourney(t)
	schemas := credentialAPISchemas(t)
	public := credentialAPIServiceRequest(journey, "stored")
	public["credential"] = map[string]any{"client_id": fixtures.CredentialClientID, "token_endpoint_auth_method": "none"}
	public["authorization_params"] = map[string]string{"audience": "synthetic-audience"}
	_, created := credentialAPIObject(t, journey, http.MethodPost, "/api/services", public, nil, http.StatusCreated)
	path := "/api/services/" + created["id"].(string)
	credentialAPIObject(t, journey, http.MethodPut, path, map[string]any{"display_name": "Not a PATCH"}, nil, http.StatusBadRequest)
	unchangedResponse, unchanged := credentialAPIObject(t, journey, http.MethodGet, path, nil, nil, http.StatusOK)
	assert.Equal(t, created, unchanged)

	confidential := map[string]any{"credential_source": "stored", "client_id": fixtures.CredentialClientID, "client_secret": fixtures.CredentialClientSecret}
	_, credential := credentialAPIReplace(t, journey, path, confidential, unchangedResponse.Header.Get("ETag"), http.StatusOK)
	assert.Nil(t, credential["token_endpoint_auth_method"], "omitted authentication method means shared-secret, not preserve-public")

	configuration := credentialAPIServiceRequest(journey, "stored")
	delete(configuration, "credential")
	delete(configuration, "protected_resources")
	configuration["scopes"] = []any{}
	_, updated := credentialAPIObject(t, journey, http.MethodPut, path, configuration, nil, http.StatusOK)
	assertCredentialAPIService(t, schemas, updated, "stored", binding)
	assert.Equal(t, credential, updated["credential"])
	assert.Empty(t, updated["scopes"], "ordinary fields retain full-replacement semantics")
	assert.Equal(t, created["authorization_params"], updated["authorization_params"], "existing documented omission exceptions remain intact")
}

func TestServiceCredentialSourceAPIRejectsNonObjectJSON(t *testing.T) {
	journey, _ := newCredentialAPIJourney(t)
	for _, body := range []string{`null`, `true`, `42`, `"filesystem"`, `[]`} {
		response, err := journey.Admin.DirectRequest(http.MethodPost, "/api/services", journey.Principal, map[string]string{"Content-Type": "application/json"}, strings.NewReader(body))
		require.NoError(t, err)
		encoded, err := io.ReadAll(response.Body)
		require.NoError(t, response.Body.Close())
		require.NoError(t, err)
		assert.Equal(t, http.StatusBadRequest, response.StatusCode, "body %s; response %s", body, encoded)
	}
	response, listed := credentialAPIRequest(t, journey, http.MethodGet, "/api/services", nil, nil)
	require.Equal(t, http.StatusOK, response.StatusCode)
	assert.Empty(t, listed)
}

package admin

import (
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/mock"
	"github.com/stretchr/testify/require"

	"github.com/agentic-identity-broker/agentic-identity-broker/internal/domain/id"
	"github.com/agentic-identity-broker/agentic-identity-broker/internal/domain/model"
	"github.com/agentic-identity-broker/agentic-identity-broker/internal/domain/principal"
	"github.com/agentic-identity-broker/agentic-identity-broker/internal/domain/storage"
)

const (
	credentialSentinel    = "zz-credential-sentinel"
	staleServiceMessage   = "service was changed; read it again and retry"
	invalidIfMatchMessage = "If-Match must be one strong ETag"
)

// submittedValues are JSON values that a refused credential member can carry.
var submittedValues = map[string]string{
	"text": `"` + credentialSentinel + `"`, "placeholder": `"REDACTED"`, "empty": `""`, "null": `null`,
	"number": `7`, "object": `{"value":"` + credentialSentinel + `"}`, "list": `["` + credentialSentinel + `"]`,
}

// send sends a request as the test operator, with an If-Match header when ifMatch is not empty.
func (h *metadataHarness) send(method, path, ifMatch, body string) *httptest.ResponseRecorder {
	h.t.Helper()
	request := httptest.NewRequest(method, path, strings.NewReader(body))
	if ifMatch != "" {
		request.Header.Set("If-Match", ifMatch)
	}
	request = request.WithContext(principal.WithPrincipal(request.Context(), id.NewPrincipal(serviceTestOperator)))
	recorder := httptest.NewRecorder()
	h.router.ServeHTTP(recorder, request)
	return recorder
}

// storedService creates a confidential service and returns its path and response body.
func (h *metadataHarness) storedService() (string, string) {
	h.t.Helper()
	created := h.do(http.MethodPost, "/api/services", serviceBody(""))
	require.Equal(h.t, http.StatusCreated, created.Code, created.Body.String())
	return "/api/services/" + h.decode(created)["id"].(string), created.Body.String()
}

// withMember returns the JSON object body with one more member.
func withMember(body, name, value string) string {
	return strings.TrimSuffix(body, "}") + `,"` + name + `":` + value + `}`
}

func TestServiceReadsCarryNoSecretAndNoTopLevelCredentialMember(t *testing.T) {
	h := newMetadataHarness(t)
	path, created := h.storedService()

	for _, body := range []string{created, h.do(http.MethodGet, path, "").Body.String(), h.do(http.MethodGet, "/api/services", "").Body.String()} {
		assert.NotContains(t, body, "client_secret")
		assert.NotContains(t, body, "REDACTED")
		assert.NotContains(t, body, `"secret"`)
		var services []map[string]any
		if json.Unmarshal([]byte(body), &services) != nil {
			var service map[string]any
			require.NoError(t, json.Unmarshal([]byte(body), &service))
			services = append(services, service)
		}
		require.Len(t, services, 1)
		for _, member := range credentialMemberNames {
			assert.NotContains(t, services[0], member)
		}
		credential := services[0]["credential"].(map[string]any)
		assert.NotEmpty(t, credential["changed_at"])
		delete(credential, "changed_at")
		assert.Equal(t, map[string]any{"credential_source": "stored", "client_registration": "static", "token_endpoint_auth_method": nil,
			"client_id": "atlas-client", "secret_stored": true, "managed_by": "operator"}, credential)
	}
}

func TestServiceWritesRefuseCredentialMembers(t *testing.T) {
	const create, update = "; use the credential member", "; use PUT /api/services/{service-id}/credential"
	unreadID := id.NewServiceID().String()
	for _, write := range []struct{ name, method, path, body, hint string }{
		{"create", http.MethodPost, "/api/services", serviceBody(""), create},
		{"update", http.MethodPut, "/api/services/" + unreadID, serviceConfigurationBody(""), update},
	} {
		for _, member := range credentialMemberNames {
			for value, submitted := range submittedValues {
				t.Run(write.name+"/"+member+"/"+value, func(t *testing.T) {
					h := newMetadataHarness(t)
					// The malformed If-Match and the unknown service show that nothing runs before this check.
					response := h.send(write.method, write.path, `W/"1"`, withMember(write.body, member, submitted))

					assertErrorBody(t, response, http.StatusBadRequest, "validation failed", member+" is not accepted here"+write.hint)
					assert.Zero(t, h.sideEffects.Load())
					assert.Empty(t, h.services.services)
					assert.NotContains(t, response.Body.String()+h.logs.String(), credentialSentinel)
				})
			}
		}
	}
	for value, submitted := range submittedValues {
		t.Run("update/credential.client_secret/"+value, func(t *testing.T) {
			h := newMetadataHarness(t)
			response := h.send(http.MethodPut, "/api/services/"+unreadID, `W/"1"`, withMember(serviceConfigurationBody(""), "credential", `{"client_secret":`+submitted+`}`))
			assertErrorBody(t, response, http.StatusBadRequest, "validation failed", "credential.client_secret is not accepted here"+update)
			assert.NotContains(t, response.Body.String()+h.logs.String(), credentialSentinel)
		})
	}
}

func TestCreateServiceRefusesAnInvalidCredentialMember(t *testing.T) {
	for name, credential := range map[string]string{
		"null": `null`, "text": `"` + credentialSentinel + `"`, "list": `[]`,
		"unknown member":       `{"client_id":"a","client_secret":"` + credentialSentinel + `","secret":"b"}`,
		"destination member":   `{"client_id":"a","client_secret":"` + credentialSentinel + `","issuer_uri":"https://atlas.example"}`,
		"member of a read":     `{"client_id":"a","client_secret":"` + credentialSentinel + `","secret_stored":true}`,
		"case variant":         `{"client_id":"a","CLIENT_SECRET":"` + credentialSentinel + `"}`,
		"repeated member":      `{"client_id":"a","client_secret":"` + credentialSentinel + `","client_secret":"` + credentialSentinel + `"}`,
		"secret of wrong type": `{"client_id":"a","client_secret":{"value":"` + credentialSentinel + `"}}`,
	} {
		t.Run(name, func(t *testing.T) {
			h := newMetadataHarness(t)
			response := h.send(http.MethodPost, "/api/services", "", withMember(serviceConfigurationBody(""), "credential", credential))
			assertErrorBody(t, response, http.StatusBadRequest, "validation failed", invalidCredentialMember)
			assert.Empty(t, h.services.services)
			assert.NotContains(t, response.Body.String()+h.logs.String(), credentialSentinel)
		})
	}
	t.Run("protected-resource discovery", func(t *testing.T) {
		h := newMetadataHarness(t)
		response := h.send(http.MethodPost, "/api/services", "", withMember(discoveryServiceBody(""), "credential", `{"client_id":"a","client_secret":"`+credentialSentinel+`"}`))
		require.Equal(t, http.StatusBadRequest, response.Code, response.Body.String())
		assert.Empty(t, h.services.services)
		assert.NotContains(t, response.Body.String()+h.logs.String(), credentialSentinel)
	})
}

func TestServiceWritesRefuseARepeatedCredentialMember(t *testing.T) {
	const secret, empty = `{"client_id":"a","client_secret":"` + credentialSentinel + `"}`, `{}`
	const message = "request body must contain at most one credential member spelled exactly credential"
	for name, members := range map[string][2][2]string{
		"secret first":              {{"credential", secret}, {"credential", empty}},
		"secret last":               {{"credential", empty}, {"credential", secret}},
		"secret in a case variant":  {{"credential", empty}, {"Credential", secret}},
		"secret under escaped name": {{"credential", empty}, {`\u0063redential`, secret}},
	} {
		t.Run(name, func(t *testing.T) {
			h := newMetadataHarness(t)
			path, _ := h.storedService()
			before := h.do(http.MethodGet, "/api/services", "").Body.String()
			body := serviceConfigurationBody("")
			for _, member := range members {
				body = withMember(body, member[0], member[1])
			}
			assertErrorBody(t, h.send(http.MethodPut, path, `"1"`, body), http.StatusBadRequest, "validation failed", message)
			assertErrorBody(t, h.send(http.MethodPost, "/api/services", "", body), http.StatusBadRequest, "validation failed", message)
			assert.Equal(t, before, h.do(http.MethodGet, "/api/services", "").Body.String())
			assert.NotContains(t, h.logs.String(), credentialSentinel)
		})
	}
	t.Run("repeated members of the block", func(t *testing.T) {
		h := newMetadataHarness(t)
		path, _ := h.storedService()
		for block, want := range map[string]string{
			`{"client_secret":"` + credentialSentinel + `","client_secret":null}`: "credential.client_secret is not accepted here; use PUT /api/services/{service-id}/credential",
			`{"CLIENT_SECRET":"` + credentialSentinel + `"}`:                      "credential.client_secret is not accepted here; use PUT /api/services/{service-id}/credential",
			`{"client_id":"another","client_id":"atlas-client"}`:                  invalidCredentialMember,
		} {
			assertErrorBody(t, h.send(http.MethodPut, path, `"1"`, withMember(serviceConfigurationBody(""), "credential", block)), http.StatusBadRequest, "validation failed", want)
		}
		assert.Equal(t, `"1"`, h.do(http.MethodGet, path, "").Header().Get("ETag"))
	})
}

func TestConfigurationWriteAcceptsTheBodyOfARead(t *testing.T) {
	h := newMetadataHarness(t)
	path, _ := h.storedService()
	read := h.decode(h.do(http.MethodGet, path, ""))
	body := h.decode(h.do(http.MethodGet, path, ""))
	body["display_name"] = "Atlas renamed"
	body["credential"].(map[string]any)["rotated_by"] = "a member of a later version"
	encoded, err := json.Marshal(body)
	require.NoError(t, err)

	response := h.send(http.MethodPut, path, `"1"`, string(encoded))

	require.Equal(t, http.StatusOK, response.Code, response.Body.String())
	assert.Equal(t, `"2"`, response.Header().Get("ETag"))
	updated := h.decode(response)
	assert.Equal(t, "Atlas renamed", updated["display_name"])
	assert.Equal(t, read["credential"], updated["credential"])
	assert.Equal(t, read["id"], updated["id"])
	assert.Equal(t, read["created_at"], updated["created_at"])
	assert.NotContains(t, response.Body.String(), "client_secret")
}

func TestConfigurationWriteAcceptsMetadataKeysNamedAsACredentialMember(t *testing.T) {
	h := newMetadataHarness(t)
	path, _ := h.storedService()
	metadata := `{"labels":{"client_secret":"managed"},"annotations":{"client_secret":"managed"}}`
	response := h.send(http.MethodPut, path, "", serviceConfigurationBody(metadata))
	require.Equal(t, http.StatusOK, response.Code, response.Body.String())
	encoded, err := json.Marshal(h.decode(response)["metadata"])
	require.NoError(t, err)
	assert.JSONEq(t, metadata, string(encoded))
}

func TestConfigurationWritePreconditions(t *testing.T) {
	resources := `["https://files.example/api"]`
	invalid := strings.Replace(serviceConfigurationBody(""), `"Atlas"`, `""`, 1)
	renamed := withMember(serviceConfigurationBody(""), "canonical_id", `"atlas"`)
	h := newMetadataHarness(t)
	path, _ := h.storedService()
	missing := "/api/services/" + id.NewServiceID().String()
	require.Equal(t, http.StatusOK, h.send(http.MethodPut, path, `"1"`, serviceConfigurationBody("")).Code)
	before := h.do(http.MethodGet, path, "").Body.String()

	for _, tc := range []struct {
		name, path, ifMatch, body string
		status                    int
		code, message             string
	}{
		{"428 before 404", missing, "", withMember(serviceConfigurationBody(""), "protected_resources", resources), http.StatusPreconditionRequired, "precondition required", ""},
		{"428 before validation", path, "", withMember(invalid, "protected_resources", resources), http.StatusPreconditionRequired, "precondition required", ""},
		{"428 before malformed credential echo", path, "", withMember(withMember(serviceConfigurationBody(""), "protected_resources", resources), "credential", "false"), http.StatusPreconditionRequired, "precondition required", ""},
		{"malformed credential echo after If-Match", path, `"2"`, withMember(withMember(serviceConfigurationBody(""), "protected_resources", resources), "credential", "false"), http.StatusBadRequest, "validation failed", invalidCredentialMember},
		{"refused credential.client_secret after malformed echo field before 428", path, "", withMember(withMember(serviceConfigurationBody(""), "protected_resources", resources), "credential", `{"client_id":false,"client_secret":null}`), http.StatusBadRequest, "validation failed", "credential.client_secret" + refusedOnUpdate},
		{"weak with resources", path, `W/"2"`, withMember(serviceConfigurationBody(""), "protected_resources", resources), http.StatusBadRequest, "invalid If-Match", invalidIfMatchMessage},
		{"weak before 404", missing, `W/"2"`, serviceConfigurationBody(""), http.StatusBadRequest, "invalid If-Match", invalidIfMatchMessage},
		{"malformed on a rename", path, `2`, renamed, http.StatusBadRequest, "invalid If-Match", invalidIfMatchMessage},
		{"stale on a rename", path, `"1"`, renamed, http.StatusPreconditionFailed, "precondition failed", ""},
		{"stale with resources", path, `"1"`, withMember(serviceConfigurationBody(""), "protected_resources", resources), http.StatusPreconditionFailed, "precondition failed", ""},
		{"validation before stale", path, `"1"`, invalid, http.StatusBadRequest, "validation failed", ""},
		{"404", missing, `"1"`, serviceConfigurationBody(""), http.StatusNotFound, "service not found", ""},
	} {
		t.Run(tc.name, func(t *testing.T) {
			response := h.send(http.MethodPut, tc.path, tc.ifMatch, tc.body)
			require.Equal(t, tc.status, response.Code, response.Body.String())
			failure := h.decode(response)
			assert.Equal(t, tc.code, failure["error"])
			if tc.message != "" {
				assert.Equal(t, tc.message, failure["message"])
			}
			assert.Equal(t, before, h.do(http.MethodGet, path, "").Body.String())
		})
	}

	accepted := h.send(http.MethodPut, path, `"2"`, renamed)
	require.Equal(t, http.StatusOK, accepted.Code, accepted.Body.String())
	assert.Equal(t, `"3"`, accepted.Header().Get("ETag"))
}

// A lost race is a store that refuses the version which the handler read or got from the caller.
func TestConfigurationWriteAnswersALostRace(t *testing.T) {
	for ifMatch, want := range map[string]ErrorResponse{
		`"7"`: {Error: "precondition failed", Message: "provider version does not match"},
		"":    {Error: "conflict", Message: "provider version does not match"},
	} {
		t.Run("If-Match "+ifMatch, func(t *testing.T) {
			repo := new(MockProviderRepository)
			serviceID := id.NewServiceID()
			expectStoredProviderForUpdate(repo, serviceID, 7)
			repo.On("UpdateConfiguration", mock.Anything, mock.Anything, int64(7)).
				Return(storage.NewStorageError("UpdateProvider", storage.ErrorKindConflict, storage.ErrProviderVersionStale, "provider version does not match")).Once()
			response := credentialSourceHandlerRequest(t, credentialSourceHandlerRouter(t, repo), http.MethodPut, "/api/services/"+serviceID.String(), storedProviderConfiguration(), ifMatch)
			status := http.StatusConflict
			if ifMatch != "" {
				status = http.StatusPreconditionFailed
			}
			assertErrorBody(t, response, status, want.Error, want.Message)
			repo.AssertExpectations(t)
		})
	}
}

// storedProviderConfiguration is a configuration write of the service of expectStoredProviderForUpdate.
func storedProviderConfiguration() map[string]any {
	return map[string]any{
		"display_name": "Renamed", "issuer_uri": "https://provider.example.com",
		"endpoints": map[string]any{"token_endpoint": "https://provider.example.com/token", "authorize_endpoint": "https://provider.example.com/authorize"},
	}
}

func TestConfigurationWriteNeverInfersAFlavor(t *testing.T) {
	const github = "https://github.com/login/oauth/access_token"
	repo := new(MockProviderRepository)
	serviceID := id.NewServiceID()
	stored := expectStoredProviderForUpdate(repo, serviceID, 7)
	stored.Flavor, stored.Endpoints.TokenEndpoint = model.OAuth2FlavorStandard, github
	repo.On("UpdateConfiguration", mock.Anything, mock.MatchedBy(func(entity *model.ThirdpartyOAuth2ProviderEntity) bool {
		return entity.Flavor == model.OAuth2FlavorStandard
	}), int64(7)).Return(nil).Once()
	body := storedProviderConfiguration()
	body["endpoints"].(map[string]any)["token_endpoint"] = github

	response := credentialSourceHandlerRequest(t, credentialSourceHandlerRouter(t, repo), http.MethodPut, "/api/services/"+serviceID.String(), body, "")

	require.Equal(t, http.StatusOK, response.Code, response.Body.String())
	assert.Equal(t, "standard", decodeObject(t, response)["oauth2_flavor"])
	repo.AssertExpectations(t)
}

func TestConfigurationWriteRefusesWhatNeedsACredentialWrite(t *testing.T) {
	const use = "; use PUT /api/services/{service-id}/credential"
	differs := "credential differs from the stored credential" + use
	echo := func(member string, value any) func(map[string]any) {
		return func(body map[string]any) { body["credential"] = map[string]any{member: value} }
	}
	for _, tc := range []struct {
		name, mode string
		change     func(body map[string]any)
		message    string
	}{
		{"source echo", "stored", echo("credential_source", "filesystem"), differs},
		{"registration echo", "stored", echo("client_registration", "cimd"), differs},
		{"method echo", "stored", echo("token_endpoint_auth_method", "none"), differs},
		{"client ID echo", "stored", echo("client_id", "another-client"), differs},
		{"client ID echo of a filesystem service", "filesystem", echo("client_id", "another-client"), differs},
		{"google flavor", "stored", func(body map[string]any) { body["oauth2_flavor"] = "google" }, "oauth2_flavor change to or from google requires a credential write" + use},
		{"discovery resource", "stored", func(body map[string]any) {
			body["discovery"] = map[string]any{"enable_discovery": true, "resource_url": adminTestResource}
		}, "conversion to a discovery-backed client requires a service without a stored secret"},
		{"discovery removal", "discovery", func(map[string]any) {}, "leaving discovery management requires a credential write" + use},
		{"issuer", "stored", func(body map[string]any) { body["issuer_uri"] = "https://moved.example" }, "issuer_uri or token_endpoint change requires a credential write"},
		{"token endpoint", "stored", func(body map[string]any) {
			body["endpoints"].(map[string]any)["token_endpoint"] = "https://moved.example/token"
		}, "issuer_uri or token_endpoint change requires a credential write"},
		{"issuer of a filesystem service", "filesystem", func(body map[string]any) { body["issuer_uri"] = "https://moved.example" }, "issuer_uri or token_endpoint change requires a credential write"},
		{"binding key", "filesystem", func(body map[string]any) { body["canonical_id"] = "moved" }, "canonical_id change of a filesystem service requires a credential write" + use},
		{"cleared binding key", "filesystem", func(body map[string]any) { body["canonical_id"] = nil }, "canonical_id change of a filesystem service requires a credential write" + use},
	} {
		t.Run(tc.name, func(t *testing.T) {
			repo := new(MockProviderRepository)
			var serviceID id.ServiceID
			switch tc.mode {
			case "filesystem":
				entity := credentialSourceHandlerFilesystemFixture()
				serviceID = entity.ID
				repo.On("Get", mock.Anything, serviceID).Return(entity, nil)
			case "discovery":
				serviceID = expectDiscoveredProvider(repo).ID
			default:
				serviceID = id.NewServiceID()
				expectStoredProviderForUpdate(repo, serviceID, 7)
			}
			body := storedProviderConfiguration()
			if tc.mode == "filesystem" {
				delete(body, "issuer_uri")
			}
			tc.change(body)
			// A conflict comes before the version check.
			response := credentialSourceHandlerRequest(t, credentialSourceHandlerRouter(t, repo), http.MethodPut, "/api/services/"+serviceID.String(), body, `"3"`)
			assertErrorBody(t, response, http.StatusConflict, "conflict", tc.message)
		})
	}
}

// unreadableBody fails the test when a handler reads it.
type unreadableBody struct{ t *testing.T }

func (b unreadableBody) Read([]byte) (int, error) {
	b.t.Error("the request body was read")
	return 0, errors.New("unreadable")
}

func (unreadableBody) Close() error { return nil }

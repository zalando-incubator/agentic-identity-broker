package admin

import (
	"context"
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
	"github.com/agentic-identity-broker/agentic-identity-broker/internal/domain/principal"
	"github.com/agentic-identity-broker/agentic-identity-broker/internal/domain/storage"
)

const replacementCredential = `{"credential_source":"stored","client_id":"atlas-client","client_secret":"` + credentialSentinel + `"}`

func TestGetServiceCredential(t *testing.T) {
	h := newMetadataHarness(t)
	path, _ := h.storedService()
	renamed := h.send(http.MethodPut, path, "", withMember(serviceConfigurationBody(""), "canonical_id", `"atlas"`))
	require.Equal(t, http.StatusOK, renamed.Code, renamed.Body.String())
	service := h.do(http.MethodGet, path, "")

	for _, reference := range []string{path, "/api/services/atlas"} {
		response := h.do(http.MethodGet, reference+"/credential", "")
		require.Equal(t, http.StatusOK, response.Code, response.Body.String())
		assert.Equal(t, `"2"`, response.Header().Get("ETag"))
		assert.Equal(t, service.Header().Get("ETag"), response.Header().Get("ETag"))
		assert.Equal(t, h.decode(service)["credential"], any(h.decode(response)))
		assert.NotContains(t, response.Body.String(), "client_secret")
		assert.NotContains(t, response.Body.String(), "REDACTED")
	}

	for _, unknown := range []string{id.NewServiceID().String(), "unknown"} {
		response := h.do(http.MethodGet, "/api/services/"+unknown+"/credential", "")
		require.Equal(t, http.StatusNotFound, response.Code)
		assert.Equal(t, "service not found", h.decode(response)["error"])
	}
	assertErrorBody(t, h.do(http.MethodGet, "/api/services/not%20valid/credential", ""), http.StatusBadRequest, "invalid service ID", "service ID is invalid")
}

func TestReplaceServiceCredential(t *testing.T) {
	h := newMetadataHarness(t)
	path, _ := h.storedService()
	service := h.decode(h.do(http.MethodGet, path, ""))

	response := h.send(http.MethodPut, path+"/credential", `"1"`, `{"credential_source":"stored","client_id":"atlas-client-2","client_secret":"`+credentialSentinel+`"}`)

	require.Equal(t, http.StatusOK, response.Code, response.Body.String())
	assert.Equal(t, `"2"`, response.Header().Get("ETag"))
	credential := h.decode(response)
	assert.Equal(t, "atlas-client-2", credential["client_id"])
	assert.Equal(t, true, credential["secret_stored"])
	assert.NotContains(t, response.Body.String()+h.logs.String(), credentialSentinel)
	assert.NotContains(t, response.Body.String(), "client_secret")
	assert.Equal(t, 1, strings.Count(h.logs.String(), `"event":"service.thirdparty.credential_changed"`))
	assert.Contains(t, h.logs.String(), `"operator_principal":"`+serviceTestOperator+`"`)

	after := h.decode(h.do(http.MethodGet, path, ""))
	assert.Equal(t, any(credential), after["credential"])
	for _, body := range []map[string]any{service, after} {
		delete(body, "credential")
		delete(body, "updated_at")
	}
	assert.Equal(t, service, after, "a credential write changes no configuration")
}

func TestReplaceServiceCredentialAuthenticatesFirst(t *testing.T) {
	h := newMetadataHarness(t)
	request := httptest.NewRequest(http.MethodPut, "/api/services/atlas/credential", nil)
	request.Body = unreadableBody{t}
	response := httptest.NewRecorder()
	h.router.ServeHTTP(response, request)
	assertErrorBody(t, response, http.StatusUnauthorized, "unauthorized", "authentication required")
}

func TestReplaceServiceCredentialNeedsAPreconditionBeforeTheBody(t *testing.T) {
	h := newMetadataHarness(t)
	for ifMatch, want := range map[string]struct {
		status        int
		code, message string
	}{
		"":                      {http.StatusPreconditionRequired, "precondition required", "If-Match is required"},
		`W/"1"`:                 {http.StatusBadRequest, "invalid If-Match", invalidIfMatchMessage},
		`1`:                     {http.StatusBadRequest, "invalid If-Match", invalidIfMatchMessage},
		`*`:                     {http.StatusBadRequest, "invalid If-Match", invalidIfMatchMessage},
		`"1", "2"`:              {http.StatusBadRequest, "invalid If-Match", invalidIfMatchMessage},
		`"9999999999999999999"`: {http.StatusBadRequest, "invalid If-Match", invalidIfMatchMessage},
	} {
		t.Run("If-Match "+ifMatch, func(t *testing.T) {
			request := httptest.NewRequest(http.MethodPut, "/api/services/atlas/credential", nil)
			request.Body = unreadableBody{t}
			if ifMatch != "" {
				request.Header.Set("If-Match", ifMatch)
			}
			request = request.WithContext(principal.WithPrincipal(request.Context(), id.NewPrincipal(serviceTestOperator)))
			response := httptest.NewRecorder()
			h.router.ServeHTTP(response, request)
			assertErrorBody(t, response, want.status, want.code, want.message)
		})
	}
}

func TestCreateServiceNeverRepeatsAGoogleKey(t *testing.T) {
	for name, tc := range map[string]struct{ member, value, issuer, message string }{
		"malformed token_uri with issuer":    {"token_uri", "https://oauth2.googleapis.com/token?key=" + credentialSentinel + "\x7f", "https://oauth2.googleapis.com", "token_uri"},
		"malformed token_uri without issuer": {"token_uri", "https://oauth2.googleapis.com/token?key=" + credentialSentinel + "\x7f", "", "token_uri"},
		"token_uri on another host":          {"token_uri", "https://" + credentialSentinel + ".example.com/token", "https://oauth2.googleapis.com", "token_uri"},
		"wrong type":                         {"type", credentialSentinel, "", "service_account"},
	} {
		t.Run(name, func(t *testing.T) {
			h := newMetadataHarness(t)
			key := map[string]string{
				"type": "service_account", "client_id": "google-client", "client_email": "broker@example.iam.gserviceaccount.com",
				"private_key": "synthetic", "token_uri": "https://oauth2.googleapis.com/token",
			}
			key[tc.member] = tc.value
			secret, err := json.Marshal(key)
			require.NoError(t, err)
			request := map[string]any{
				"display_name": "Google Drive", "oauth2_flavor": "google",
				"discovery":  map[string]any{"enable_discovery": false},
				"credential": map[string]any{"client_secret": string(secret)},
			}
			if tc.issuer != "" {
				request["issuer_uri"] = tc.issuer
			}
			body, err := json.Marshal(request)
			require.NoError(t, err)

			response := h.do(http.MethodPost, "/api/services", string(body))

			require.Equal(t, http.StatusBadRequest, response.Code, response.Body.String())
			assert.Contains(t, h.decode(response)["message"], tc.message)
			require.Contains(t, h.logs.String(), "service validation failed")
			assert.NotContains(t, strings.ToLower(response.Body.String()+h.logs.String()), strings.ToLower(credentialSentinel))
		})
	}
}

func TestReplaceServiceCredentialNeedsTheIssuedETagSpelling(t *testing.T) {
	h := newMetadataHarness(t)
	path, _ := h.storedService()
	for _, ifMatch := range []string{`"01"`, `"+1"`} {
		response := h.send(http.MethodPut, path+"/credential", ifMatch, replacementCredential)
		assertErrorBody(t, response, http.StatusBadRequest, "invalid If-Match", invalidIfMatchMessage)
		assert.Equal(t, `"1"`, h.do(http.MethodGet, path, "").Header().Get("ETag"))
	}
}

func TestReplaceServiceCredentialRefusals(t *testing.T) {
	const invalidBody = "request body must be one JSON object of at most 512 KiB with known members"
	h := newMetadataHarness(t)
	path, _ := h.storedService()
	require.Equal(t, http.StatusOK, h.send(http.MethodPut, path, "", withMember(serviceConfigurationBody(""), "canonical_id", `"atlas"`)).Code)
	before := h.do(http.MethodGet, path, "").Body.String()
	missing := "/api/services/" + id.NewServiceID().String()
	const current, stale = `"2"`, `"1"`

	for _, tc := range []struct {
		name, path, ifMatch, body string
		status                    int
		code, message, reason     string
	}{
		{"canonical ID in the path", "/api/services/atlas", current, `not JSON`, http.StatusBadRequest, "validation failed", "a credential write addresses the service by its UUID", ""},
		{"invalid JSON before 404", missing, current, `{"credential_source":"` + credentialSentinel, http.StatusBadRequest, "invalid request body", invalidBody, ""},
		{"null", path, current, `null`, http.StatusBadRequest, "invalid request body", invalidBody, ""},
		{"empty body", path, current, ``, http.StatusBadRequest, "invalid request body", invalidBody, ""},
		{"two objects", path, current, replacementCredential + `{}`, http.StatusBadRequest, "invalid request body", invalidBody, ""},
		{"unknown member", path, current, withMember(replacementCredential, "secret_stored", "true"), http.StatusBadRequest, "invalid request body", invalidBody, ""},
		{"case variant", path, current, `{"credential_source":"stored","client_id":"atlas-client","CLIENT_SECRET":"` + credentialSentinel + `"}`, http.StatusBadRequest, "invalid request body", invalidBody, ""},
		{"case variant beside the member", path, current, withMember(replacementCredential, "CLIENT_SECRET", `"`+credentialSentinel+`-2"`), http.StatusBadRequest, "invalid request body", invalidBody, ""},
		{"repeated member", path, current, withMember(replacementCredential, "client_secret", `"`+credentialSentinel+`-2"`), http.StatusBadRequest, "invalid request body", invalidBody, ""},
		{"repeated member in endpoints", path, current, withMember(replacementCredential, "endpoints", `{"token_endpoint":"https://a.example/token","token_endpoint":"https://b.example/token","authorize_endpoint":"https://a.example/authorize"}`), http.StatusBadRequest, "invalid request body", invalidBody, ""},
		{"unknown member in endpoints", path, current, withMember(replacementCredential, "endpoints", `{"token_endpoint":"https://a.example/token","authorize_endpoint":"https://a.example/authorize","jwks_uri":"https://a.example/jwks"}`), http.StatusBadRequest, "invalid request body", invalidBody, ""},
		{"null destination", path, current, withMember(withMember(replacementCredential, "issuer_uri", "null"), "endpoints", "null"), http.StatusBadRequest, "validation failed", "issuer_uri must not be null", ""},
		{"null endpoints", path, current, withMember(replacementCredential, "endpoints", "null"), http.StatusBadRequest, "validation failed", "endpoints must not be null", ""},
		{"null token endpoint", path, current, withMember(replacementCredential, "endpoints", `{"token_endpoint":null,"authorize_endpoint":"https://a.example/authorize"}`), http.StatusBadRequest, "validation failed", "endpoints.token_endpoint must not be null", ""},
		{"null authorize endpoint", path, current, withMember(replacementCredential, "endpoints", `{"token_endpoint":"https://a.example/token","authorize_endpoint":null}`), http.StatusBadRequest, "validation failed", "endpoints.authorize_endpoint must not be null", ""},
		{"null flavor", path, current, withMember(replacementCredential, "oauth2_flavor", "null"), http.StatusBadRequest, "validation failed", "oauth2_flavor must not be null", ""},
		{"null binding key", path, current, withMember(replacementCredential, "canonical_id", "null"), http.StatusBadRequest, "validation failed", "canonical_id must not be null", ""},
		{"all-zero UUID", "/api/services/" + id.ServiceID{}.String(), current, `not JSON`, http.StatusBadRequest, "validation failed", "a credential write addresses the service by its UUID", ""},
		{"over 512 KiB", path, current, `{"credential_source":"stored","client_id":"a","client_secret":"` + strings.Repeat("s", credentialMaxBodyBytes) + `"}`, http.StatusBadRequest, "invalid request body", invalidBody, ""},
		{"404 before the credential rules", missing, current, `{}`, http.StatusNotFound, "service not found", "", ""},
		{"no source", path, stale, `{"client_id":"atlas-client","client_secret":"` + credentialSentinel + `"}`, http.StatusBadRequest, "validation failed", "credential_source is required", "credential_source_required"},
		{"placeholder", path, stale, `{"credential_source":"stored","client_id":"atlas-client","client_secret":"REDACTED"}`, http.StatusBadRequest, "validation failed", "client_secret must not be a redaction placeholder", "secret_placeholder"},
		{"stale", path, stale, replacementCredential, http.StatusPreconditionFailed, "precondition failed", staleServiceMessage, ""},
	} {
		t.Run(tc.name, func(t *testing.T) {
			h.logs.Reset()
			response := h.send(http.MethodPut, tc.path+"/credential", tc.ifMatch, tc.body)
			require.Equal(t, tc.status, response.Code, response.Body.String())
			failure := h.decode(response)
			assert.Equal(t, tc.code, failure["error"])
			if tc.message != "" {
				assert.Equal(t, tc.message, failure["message"])
			}
			assert.NotContains(t, response.Body.String()+h.logs.String(), credentialSentinel)
			records := h.logs.String()
			if tc.reason == "" {
				assert.NotContains(t, records, "service.thirdparty.credential_")
			} else {
				assert.Equal(t, 1, strings.Count(records, "\n"), "one record: %s", records)
				assert.Contains(t, records, `"event":"service.thirdparty.credential_rejected"`)
				assert.Contains(t, records, `"reason":"`+tc.reason+`"`)
			}
			assert.Equal(t, before, h.do(http.MethodGet, path, "").Body.String())
		})
	}
}

func TestReplaceServiceCredentialMapsStoreFailures(t *testing.T) {
	for _, tc := range []struct {
		name          string
		err           error
		status        int
		code, message string
	}{
		{"lost race", storage.NewStorageError("ReplaceProviderCredential", storage.ErrorKindConflict, storage.ErrProviderVersionStale, "stale"), http.StatusPreconditionFailed, "precondition failed", staleServiceMessage},
		{"deleted", storage.NewStorageError("ReplaceProviderCredential", storage.ErrorKindNotFound, nil, "provider not found"), http.StatusNotFound, "service not found", "provider not found"},
		{"failed", errors.New(credentialSentinel), http.StatusInternalServerError, "internal server error", ""},
	} {
		t.Run(tc.name, func(t *testing.T) {
			repo := new(MockProviderRepository)
			serviceID := id.NewServiceID()
			expectStoredProviderForUpdate(repo, serviceID, 7)
			repo.On("ReplaceCredential", mock.Anything, mock.Anything, int64(7), mock.Anything).Return(tc.err).Once()
			var body map[string]any
			require.NoError(t, json.Unmarshal([]byte(replacementCredential), &body))
			response := credentialSourceHandlerRequest(t, credentialSourceHandlerRouter(t, repo), http.MethodPut, "/api/services/"+serviceID.String()+"/credential", body, `"7"`)
			assertErrorBody(t, response, tc.status, tc.code, tc.message)
			repo.AssertExpectations(t)
		})
	}
}

func TestReplaceServiceCredentialRefusesATakenBindingKey(t *testing.T) {
	h := newMetadataHarness(t)
	path, _ := h.storedService()
	require.Equal(t, http.StatusOK, h.send(http.MethodPut, path, "", withMember(serviceConfigurationBody(""), "canonical_id", `"atlas"`)).Code)
	serviceID, err := id.ParseServiceID(strings.TrimPrefix(path, "/api/services/"))
	require.NoError(t, err)
	stored, err := h.services.Get(context.Background(), serviceID)
	require.NoError(t, err)
	repo := new(MockProviderRepository)
	repo.On("Get", mock.Anything, serviceID).Return(stored, nil)
	repo.On("GetByCanonicalID", mock.Anything, "taken").Return(stored, nil).Maybe()
	repo.On("ReplaceCredential", mock.Anything, mock.Anything, int64(2), mock.Anything).
		Return(storage.NewStorageError("ReplaceProviderCredential", storage.ErrorKindConflict, storage.ErrServiceCanonicalIDTaken, "canonical_id already exists")).Once()

	response := credentialSourceHandlerRequest(t, credentialSourceHandlerRouter(t, repo), http.MethodPut, path+"/credential",
		map[string]any{"credential_source": "filesystem", "canonical_id": "taken"}, `"2"`)

	assertErrorBody(t, response, http.StatusBadRequest, "validation failed", "canonical_id is already used by another service")
}

package admin

import (
	"encoding/json"
	"net/http"
	"testing"

	"github.com/getkin/kin-openapi/openapi3"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// The published schemas and the broker accept and refuse the same credentials.
func TestServiceCredentialSchemasAgreeWithTheBroker(t *testing.T) {
	document, err := openapi3.NewLoader().LoadFromFile("../../../../../api/admin/openapi.yaml")
	require.NoError(t, err)

	for name, tc := range map[string]struct {
		credential string
		accepted   bool
	}{
		"confidential":                       {`{"client_id":"client","client_secret":"secret"}`, true},
		"confidential with a null method":    {`{"client_id":"client","client_secret":"secret","token_endpoint_auth_method":null}`, true},
		"confidential with an empty method":  {`{"client_id":"client","client_secret":"secret","token_endpoint_auth_method":""}`, false},
		"confidential without a secret":      {`{"client_id":"client"}`, false},
		"confidential with an empty secret":  {`{"client_id":"client","client_secret":""}`, false},
		"confidential with a null secret":    {`{"client_id":"client","client_secret":null}`, false},
		"public":                             {`{"client_id":"client","token_endpoint_auth_method":"none"}`, true},
		"public with an empty secret":        {`{"client_id":"client","client_secret":"","token_endpoint_auth_method":"none"}`, true},
		"public with a null secret":          {`{"client_id":"client","client_secret":null,"token_endpoint_auth_method":"none"}`, true},
		"public without a client ID":         {`{"token_endpoint_auth_method":"none"}`, false},
		"public with a null client ID":       {`{"client_id":null,"token_endpoint_auth_method":"none"}`, false},
		"CIMD confidential":                  {`{"token_endpoint_auth_method":"private_key_jwt"}`, true},
		"CIMD confidential with null values": {`{"client_id":null,"client_secret":null,"token_endpoint_auth_method":"private_key_jwt"}`, true},
		"CIMD public with empty values":      {`{"client_registration":"cimd","client_id":null,"client_secret":"","token_endpoint_auth_method":"none"}`, true},
		"CIMD without a method":              {`{"client_registration":"cimd"}`, false},
		"public with a secret":               {`{"client_id":"client","client_secret":"secret","token_endpoint_auth_method":"none"}`, false},
		"static registration":                {`{"client_registration":"static","client_id":"client","client_secret":"secret"}`, true},
		"static with private_key_jwt":        {`{"client_registration":"static","token_endpoint_auth_method":"private_key_jwt"}`, false},
		"CIMD with a secret":                 {`{"client_registration":"cimd","client_id":"client","client_secret":"secret"}`, false},
		"CIMD public with a client ID":       {`{"client_registration":"cimd","client_id":"client","token_endpoint_auth_method":"none"}`, false},
		"CIMD public with a secret":          {`{"client_registration":"cimd","client_secret":"secret","token_endpoint_auth_method":"none"}`, false},
		"CIMD confidential with a client ID": {`{"client_id":"client","token_endpoint_auth_method":"private_key_jwt"}`, false},
		"CIMD confidential with a secret":    {`{"client_secret":"secret","token_endpoint_auth_method":"private_key_jwt"}`, false},
		"CIMD with an empty client ID":       {`{"client_id":"","token_endpoint_auth_method":"private_key_jwt"}`, true},
		"null registration":                  {`{"client_registration":null,"client_id":"client","client_secret":"secret"}`, false},
		"null source":                        {`{"credential_source":null,"client_id":"client","client_secret":"secret"}`, false},
	} {
		t.Run(name, func(t *testing.T) {
			h := newMetadataHarness(t)
			path, _ := h.storedService()
			verify := func(schema, body string, status int) {
				var value any
				require.NoError(t, json.Unmarshal([]byte(body), &value))
				err := document.Components.Schemas[schema].Value.VisitJSON(value)
				if tc.accepted {
					require.NoError(t, err, schema)
					assert.Less(t, status, http.StatusBadRequest, schema)
				} else {
					require.Error(t, err, schema)
					assert.Equal(t, http.StatusBadRequest, status, schema)
				}
			}

			created := h.do(http.MethodPost, "/api/services", withMember(serviceConfigurationBody(""), "credential", tc.credential))
			verify("ServiceCredentialCreateRequest", tc.credential, created.Code)

			replacement := tc.credential
			if name != "null source" {
				replacement = withMember(tc.credential, "credential_source", `"stored"`)
			}
			verify("ServiceCredentialWriteRequest", replacement, h.send(http.MethodPut, path+"/credential", `"1"`, replacement).Code)
		})
	}

	for name, tc := range map[string]struct {
		body     string
		accepted bool
	}{
		"endpoints accepted":               {`{"credential_source":"stored","client_id":"client","client_secret":"secret","endpoints":{"token_endpoint":"https://atlas.example/token","authorize_endpoint":"https://atlas.example/authorize"}}`, true},
		"endpoints without authorize":      {`{"credential_source":"stored","client_id":"client","client_secret":"secret","endpoints":{"token_endpoint":"https://atlas.example/token"}}`, false},
		"endpoints with an unknown member": {`{"credential_source":"stored","client_id":"client","client_secret":"secret","endpoints":{"token_endpoint":"https://atlas.example/token","authorize_endpoint":"https://atlas.example/authorize","extra":"value"}}`, false},
	} {
		t.Run(name, func(t *testing.T) {
			h := newMetadataHarness(t)
			path, _ := h.storedService()
			var value any
			require.NoError(t, json.Unmarshal([]byte(tc.body), &value))
			schemaErr := document.Components.Schemas["ServiceCredentialWriteRequest"].Value.VisitJSON(value)
			status := h.send(http.MethodPut, path+"/credential", `"1"`, tc.body).Code
			if tc.accepted {
				require.NoError(t, schemaErr)
				assert.Less(t, status, http.StatusBadRequest)
			} else {
				require.Error(t, schemaErr)
				assert.Equal(t, http.StatusBadRequest, status)
			}
		})
	}
}

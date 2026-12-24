//go:build integration

package main

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/url"
	"os"
	"os/exec"
	"path/filepath"
	"syscall"
	"testing"
	"time"

	"github.com/agentic-identity-broker/agentic-identity-broker/tests/e2e/bootstrap"
	"github.com/agentic-identity-broker/agentic-identity-broker/tests/e2e/fixtures"
	"github.com/agentic-identity-broker/agentic-identity-broker/tests/e2e/helpers"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestMain(m *testing.M) {
	code := m.Run()
	bootstrap.ClearSharedPostgres()
	os.Exit(code)
}

func credentialRootServer(t *testing.T, providerURL, value string) (*bootstrap.CredentialServer, error) {
	t.Helper()
	t.Chdir(t.TempDir())
	require.NoError(t, credentialRootParse(t, []string{"--" + credentialRootFlag + "=" + value}))
	server, err := bootstrap.StartCredentialServer(bootstrap.CredentialServerOptions{
		Directory: t.TempDir(),
		Document:  fixtures.CredentialConfigurationDocument(providerURL, map[string]any{}, 8000, 14000),
		Command:   rootCmd,
		Principal: fixtures.DefaultPrincipal().String(),
	})
	if server != nil {
		t.Cleanup(server.Close)
	}
	return server, err
}

func TestCredentialFilesRootCLIUnknownUnavailableBindingsHaveNoStartupSideEffects(t *testing.T) {
	if os.Getenv("AIB_CREDENTIAL_CLI_FIFO_CHILD") != "1" {
		binary, err := os.Executable()
		require.NoError(t, err)
		env := append([]string(nil), os.Environ()...)
		if os.Getenv("E2E_SHARED_POSTGRES_JSON") == "" {
			pgCtx, pgCancel := context.WithTimeout(context.Background(), 3*time.Minute)
			defer pgCancel()
			suite, pgData, pgErr := bootstrap.StartSharedPostgresSuite(pgCtx)
			require.NoError(t, pgErr, "start shared PostgreSQL suite before FIFO watchdog")
			t.Cleanup(func() { _ = suite.Close() })
			env = append(env, "E2E_SHARED_POSTGRES_JSON="+string(pgData))
		}
		ctx, cancel := context.WithTimeout(context.Background(), 60*time.Second)
		defer cancel()
		command := exec.CommandContext(ctx, binary, "-test.run=^TestCredentialFilesRootCLIUnknownUnavailableBindingsHaveNoStartupSideEffects$", "-test.count=1", "-test.timeout=90s")
		command.Env = append(env, "AIB_CREDENTIAL_CLI_FIFO_CHILD=1")
		output, err := command.CombinedOutput()
		require.NoError(t, ctx.Err(), "unused credential files blocked CLI startup: %s", output)
		require.NoError(t, err, "isolated production CLI bootstrap failed: %s", output)
		return
	}
	provider := helpers.NewMockUpstreamOAuth2Server().WithSuccessfulTokenResponse()
	t.Cleanup(provider.Close)
	root := t.TempDir()
	fifo := filepath.Join(root, "unopened-fifo")
	require.NoError(t, syscall.Mkfifo(fifo, 0o600))
	bindings := map[string]map[string]string{
		"CLI.Unknown.FIFO":    {"client_id_file": fifo, "client_secret_file": fifo},
		"CLI.Unknown.Missing": {"client_id_file": filepath.Join(root, "missing-id"), "client_secret_file": filepath.Join(root, "missing-secret")},
	}
	process, err := credentialRootServer(t, provider.URL(), credentialRootJSON(t, bindings))
	require.NoError(t, err, "the actual CLI must start without accessing unavailable credentials or waiting for a FIFO writer")
	require.NotNil(t, process)
	response, err := process.AdminJSON(http.MethodGet, "/api/services", nil)
	require.NoError(t, err)
	var services []map[string]any
	require.NoError(t, json.NewDecoder(response.Body).Decode(&services))
	require.NoError(t, response.Body.Close())
	require.Equal(t, http.StatusOK, response.StatusCode)
	assert.Empty(t, services)
	assert.Zero(t, provider.GetAuthorizationRequestCount())
	assert.Empty(t, provider.GetTokenRequests())

	request := fixtures.CredentialServiceRequest("CLI.Unknown.FIFO", provider.URL(), "")
	response, err = process.AdminJSON(http.MethodPost, "/api/services", request)
	require.NoError(t, err)
	body, err := helpers.CredentialResponseObject(response)
	require.NoError(t, err)
	require.Equal(t, http.StatusCreated, response.StatusCode)
	serviceID, ok := body["id"].(string)
	require.True(t, ok)
	stored, err := helpers.ServiceCredential(body)
	require.NoError(t, err)
	assert.Equal(t, "stored", stored["credential_source"])
	assert.Equal(t, fixtures.CredentialClientID, stored["client_id"])
	assert.Equal(t, true, stored["secret_stored"])
	credentialRootConnectAndRefresh(t, process, provider, serviceID, fixtures.CredentialClientID, fixtures.CredentialClientSecret)
	assert.NotContains(t, process.Logs.Raw(), fifo)
	assert.NotContains(t, process.Logs.Raw(), filepath.Join(root, "missing-id"))
	assert.NotContains(t, process.Logs.Raw(), filepath.Join(root, "missing-secret"))

	filesystem := fixtures.CredentialServiceRequest("CLI.Unknown.Missing", provider.URL(), "filesystem")
	filesystem["protected_resources"] = []string{provider.URL() + "/filesystem-resource"}
	response, err = process.AdminJSON(http.MethodPost, "/api/services", filesystem)
	require.NoError(t, err)
	metadata, err := helpers.CredentialResponseObject(response)
	require.NoError(t, err)
	require.Equal(t, http.StatusCreated, response.StatusCode)
	credentialRootAssertFilesystem(t, metadata)
	filesystemID, ok := metadata["id"].(string)
	require.True(t, ok)
	response, err = process.AdminJSON(http.MethodGet, "/api/services/"+filesystemID, nil)
	require.NoError(t, err)
	read, err := helpers.CredentialResponseObject(response)
	require.NoError(t, err)
	assert.Equal(t, http.StatusOK, response.StatusCode)
	assert.Equal(t, metadata, read)
	response, err = process.EndUserRequest(http.MethodGet, fmt.Sprintf("/api/third-party/%s/oauth2/authorize?redirect_uri=%s", filesystemID, url.QueryEscape(process.EndUserURL+"/done")), nil)
	require.NoError(t, err)
	failure, err := helpers.CredentialResponseObject(response)
	require.NoError(t, err)
	assert.Equal(t, http.StatusInternalServerError, response.StatusCode)
	assert.Equal(t, "internal_error", failure["error"])
	assert.Len(t, provider.GetTokenRequests(), 2)
}

func credentialRootAssertFilesystem(t *testing.T, service map[string]any) {
	t.Helper()
	credential, err := helpers.ServiceCredential(service)
	require.NoError(t, err)
	assert.Equal(t, "filesystem", credential["credential_source"])
	assert.NotContains(t, credential, "client_id")
	assert.Equal(t, false, credential["secret_stored"])
}

func credentialRootConnectAndRefresh(t *testing.T, process *bootstrap.CredentialServer, provider *helpers.MockUpstreamOAuth2Server, serviceID, clientID, secret string) {
	t.Helper()
	before := len(provider.GetTokenRequests())
	response, err := process.EndUserRequest(http.MethodGet, "/api/third-party/"+serviceID+"/oauth2/authorize?redirect_uri="+url.QueryEscape(process.EndUserURL+"/done"), nil)
	require.NoError(t, err)
	location, err := url.Parse(response.Header.Get("Location"))
	require.NoError(t, response.Body.Close())
	require.NoError(t, err)
	require.Equal(t, http.StatusFound, response.StatusCode)
	assert.Equal(t, provider.URL(), location.Scheme+"://"+location.Host)
	assert.Equal(t, clientID, location.Query().Get("client_id"))
	callback, err := helpers.ProviderAuthorizationCallback(location.String())
	require.NoError(t, err)
	response, err = process.EndUserRequest(http.MethodGet, callback.RequestURI(), nil)
	require.NoError(t, err)
	result, err := url.Parse(response.Header.Get("Location"))
	require.NoError(t, response.Body.Close())
	require.NoError(t, err)
	require.Equal(t, http.StatusFound, response.StatusCode)
	require.Equal(t, "true", result.Query().Get("success"))
	assert.Empty(t, result.Query().Get("error"))
	response, err = process.EndUserRequest(http.MethodPost, "/api/third-party/"+serviceID+"/session/refresh", nil)
	require.NoError(t, err)
	require.NoError(t, response.Body.Close())
	require.Equal(t, http.StatusOK, response.StatusCode)
	requests := provider.GetTokenRequests()
	require.Len(t, requests, before+2)
	for i, grantType := range []string{"authorization_code", "refresh_token"} {
		selectedID, selectedSecret, err := helpers.CredentialTokenRequest(requests[before+i])
		require.NoError(t, err)
		assert.Equal(t, clientID, selectedID)
		assert.Equal(t, secret, selectedSecret)
		form, err := url.ParseQuery(requests[before+i].Body)
		require.NoError(t, err)
		assert.Equal(t, grantType, form.Get("grant_type"))
	}
}

func TestCredentialFilesRootCLIWholeMapPrecedenceAndWinningEmpty(t *testing.T) {
	for _, winningEmpty := range []bool{false, true} {
		t.Run(fmt.Sprintf("winning empty=%t", winningEmpty), func(t *testing.T) {
			t.Chdir(t.TempDir())
			journey, err := helpers.NewOAuth2CredentialJourney()
			require.NoError(t, err)
			t.Cleanup(func() { require.NoError(t, journey.Close()) })
			yamlPair, err := journey.WritePair("synthetic-yaml-client", "synthetic-yaml-secret")
			require.NoError(t, err)
			envPair, err := journey.WritePair("synthetic-env-client", "synthetic-env-secret")
			require.NoError(t, err)
			cliPair, err := journey.WritePair("synthetic-cli-client", "synthetic-cli-secret")
			require.NoError(t, err)
			winning := map[string]map[string]string{"CLI.Pair": cliPair}
			if winningEmpty {
				winning = map[string]map[string]string{}
			}
			require.NoError(t, credentialRootParse(t, []string{"--" + credentialRootFlag + "=" + credentialRootJSON(t, winning)}))
			process, err := bootstrap.StartCredentialServer(bootstrap.CredentialServerOptions{
				Directory:   t.TempDir(),
				Document:    fixtures.CredentialConfigurationDocument(journey.Upstream.URL(), map[string]map[string]string{"CLI.Pair": yamlPair, "YAML.Only": yamlPair}, 8000, 14000),
				Environment: map[string]string{credentialRootEnvironment: credentialRootJSON(t, map[string]map[string]string{"CLI.Pair": envPair, "Env.Only": envPair})},
				Command:     rootCmd,
				Principal:   fixtures.DefaultPrincipal().String(),
			})
			if process != nil {
				t.Cleanup(process.Close)
			}
			require.NoError(t, err)
			require.NotNil(t, process)
			response, err := process.AdminJSON(http.MethodGet, "/api/services", nil)
			require.NoError(t, err)
			var services []map[string]any
			require.NoError(t, json.NewDecoder(response.Body).Decode(&services))
			require.NoError(t, response.Body.Close())
			assert.Empty(t, services)
			for _, canonicalID := range []string{"CLI.Pair", "YAML.Only", "Env.Only"} {
				request := fixtures.CredentialServiceRequest(canonicalID, journey.Upstream.URL(), "filesystem")
				request["protected_resources"] = []string{journey.Upstream.URL() + "/resource/" + canonicalID}
				response, err := process.AdminJSON(http.MethodPost, "/api/services", request)
				require.NoError(t, err)
				metadata, err := helpers.CredentialResponseObject(response)
				require.NoError(t, err)
				require.Equal(t, http.StatusCreated, response.StatusCode)
				credentialRootAssertFilesystem(t, metadata)
				serviceID, ok := metadata["id"].(string)
				require.True(t, ok)
				if canonicalID == "CLI.Pair" && !winningEmpty {
					credentialRootConnectAndRefresh(t, process, journey.Upstream, serviceID, "synthetic-cli-client", "synthetic-cli-secret")
				} else {
					authorizations := journey.Upstream.GetAuthorizationRequestCount()
					tokens := len(journey.Upstream.GetTokenRequests())
					response, err = process.EndUserRequest(http.MethodGet, "/api/third-party/"+serviceID+"/oauth2/authorize?redirect_uri="+url.QueryEscape(process.EndUserURL+"/done"), nil)
					require.NoError(t, err)
					failure, err := helpers.CredentialResponseObject(response)
					require.NoError(t, err)
					assert.Equal(t, http.StatusInternalServerError, response.StatusCode)
					assert.Equal(t, "internal_error", failure["error"])
					assert.Equal(t, authorizations, journey.Upstream.GetAuthorizationRequestCount())
					assert.Len(t, journey.Upstream.GetTokenRequests(), tokens)
				}
				response, err = process.AdminJSON(http.MethodGet, "/api/services/"+serviceID, nil)
				require.NoError(t, err)
				read, err := helpers.CredentialResponseObject(response)
				require.NoError(t, err)
				assert.Equal(t, http.StatusOK, response.StatusCode)
				assert.Equal(t, metadata, read, "winning empty and missing entries must never change the registered source")
			}
			for _, private := range []string{yamlPair["client_id_file"], yamlPair["client_secret_file"], envPair["client_id_file"], envPair["client_secret_file"], cliPair["client_id_file"], cliPair["client_secret_file"], "synthetic-cli-client", "synthetic-cli-secret"} {
				assert.NotContains(t, process.Logs.Raw(), private)
			}
		})
	}
}

package bootstrap

import (
	"log/slog"
	"net/http"
	"testing"

	"github.com/agentic-identity-broker/agentic-identity-broker/tests/e2e/fixtures"
	"github.com/agentic-identity-broker/agentic-identity-broker/tests/storagefake"
	"github.com/stretchr/testify/require"
)

func TestCIMDServerRejectsIncompleteAuthorizationRequest(t *testing.T) {
	logger := TestLogger(slog.LevelError)
	storage := storagefake.New()

	fetcher, err := NewCIMDTestFetcherFromClient(&http.Client{}, 5120)
	if err != nil {
		t.Fatal(err)
	}
	server, err := NewCIMDEndUserTestServer(storage,
		NewServerFactory(fixtures.OAuth2ConfigWithCIMD(""), logger), fetcher, logger)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(server.Close)

	resp, err := server.AuthenticatedGET("/oauth2/authorize?response_type=code", fixtures.DefaultPrincipal().String())
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = resp.Body.Close() })
	if resp.StatusCode != http.StatusBadRequest {
		t.Fatalf("incomplete authorize request: got HTTP %d, want %d", resp.StatusCode, http.StatusBadRequest)
	}
}

func TestNewCIMDEndUserTestServerPreservesHTTPSPublicURL(t *testing.T) {
	const publicURL = "https://broker.e2e.test"

	logger := TestLogger(slog.LevelError)
	storage := storagefake.New()

	config := fixtures.LocalConfig()
	config.Server.EndUser.PublicURL = publicURL
	server, err := NewCIMDEndUserTestServer(storage, NewServerFactory(config, logger), nil, logger)
	require.NoError(t, err)
	defer server.Close()

	require.Equal(t, publicURL, server.App().Config.Server.EndUser.PublicURL)
	brokerClient, err := CIMDUpstreamHTTPClient(server, publicURL)
	require.NoError(t, err)

	response, err := brokerClient.Get(publicURL + "/health")
	require.NoError(t, err)
	defer func() { require.NoError(t, response.Body.Close()) }()
	require.Equal(t, http.StatusOK, response.StatusCode)
}

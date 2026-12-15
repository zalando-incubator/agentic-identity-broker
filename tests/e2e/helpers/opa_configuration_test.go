package helpers

import (
	"context"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/stretchr/testify/require"
	"go.yaml.in/yaml/v3"

	"github.com/agentic-identity-broker/agentic-identity-broker/tests/e2e/fixtures"
)

func opaConfigPath(t *testing.T) string {
	t.Helper()
	dir, err := os.MkdirTemp("", "opa-config-")
	require.NoError(t, err)
	t.Cleanup(func() { require.NoError(t, os.RemoveAll(dir)) })
	return filepath.Join(dir, "broker.yaml")
}

func TestLoadBrokerConfigOverlayUsesProductionLoader(t *testing.T) {
	path := opaConfigPath(t)
	base := fixtures.OPATokenExchangeConfigDocument("http://127.0.0.1:19000", "http://127.0.0.1:19001/jwks", "postgres://127.0.0.1:5432/e2e?sslmode=disable", nil)
	config, err := LoadBrokerConfigOverlay(context.Background(), path, base, "token_exchange:\n  authorization:\n    cel:\n      evaluation_timeout: 25ms\n")
	require.NoError(t, err)
	require.Equal(t, "cel", config.TokenExchange.Authorization.Type)
	require.Equal(t, "true", config.TokenExchange.Authorization.CEL.Expression)
	require.Equal(t, 25*time.Millisecond, config.TokenExchange.Authorization.CEL.EvaluationTimeout)
	require.Equal(t, fixtures.OPATokenExchangeAssertionIssuer, config.TokenExchange.ClientAssertion.IssuerURI)
	require.Equal(t, fixtures.OPATokenExchangeAudience, config.TokenExchange.ExpectedAudience)
	authorization := base["token_exchange"].(map[string]any)["authorization"].(map[string]any)
	require.Equal(t, "100ms", authorization["cel"].(map[string]any)["evaluation_timeout"], "merging cannot mutate another scenario's base document")
	_, err = LoadBrokerConfigOverlay(context.Background(), path, base, "token_exchange:\n  authorization:\n    type: unsupported-engine\n")
	require.ErrorContains(t, err, "token_exchange.authorization.type")
}

func TestOPAManagedBootstrapKeepsIndependentBundleNames(t *testing.T) {
	server := NewOPABundleServer()
	defer server.Close()
	bootstrap := OPAManagedBootstrap(server, "token-exchange", "cmdb")
	raw, err := yaml.Marshal(bootstrap)
	require.NoError(t, err)
	require.Contains(t, string(raw), "bundles/token-exchange.tar.gz")
	require.Contains(t, string(raw), "bundles/cmdb.tar.gz")
	require.Contains(t, string(raw), server.URL())
	bundles := bootstrap["bundles"].(map[string]any)
	require.Len(t, bundles, 2)
	require.NotContains(t, bootstrap, "decision_logs")
}

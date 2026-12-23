package app

import (
	"context"
	"io"
	"log/slog"
	"net"
	"net/http"
	"os"
	"path/filepath"
	"testing"
	"time"

	httpadapter "github.com/agentic-identity-broker/agentic-identity-broker/internal/adapters/http"
	"github.com/agentic-identity-broker/agentic-identity-broker/internal/ports"
	"github.com/go-chi/chi/v5"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestPolicyStartupServesLivenessAndConjunctReadiness(t *testing.T) {
	ctx, cancel := context.WithCancel(t.Context())
	t.Cleanup(cancel)
	app := &App{}
	started := make(chan struct{}, 2)
	release := make(chan struct{})
	sources := []*lifecyclePolicySource{{}, {}}
	for _, source := range sources {
		source.await = func(ctx context.Context) error {
			started <- struct{}{}
			select {
			case <-release:
				return nil
			case <-ctx.Done():
				return ctx.Err()
			}
		}
		registerLifecycleSource(app, source, 10*time.Second)
	}
	done := make(chan error, 1)
	go func() { done <- app.AwaitStartup(ctx) }()
	t.Cleanup(func() {
		cancel()
		require.NoError(t, app.Shutdown(context.Background()))
	})
	for range sources {
		select {
		case <-started:
		case <-time.After(2 * time.Second):
			t.Fatal("both engines must await admission while probes are served")
		}
	}
	server := httpadapter.NewServer(httpadapter.ServerConfig{Name: "enduser", Ready: app.EnduserReady}, func(chi.Router) {}, slog.New(slog.DiscardHandler))
	listener, err := net.Listen("tcp", "127.0.0.1:0")
	require.NoError(t, err)
	served := make(chan error, 1)
	go func() { served <- server.Serve(ctx, listener) }()
	t.Cleanup(func() {
		require.NoError(t, server.Shutdown(context.Background(), time.Second))
		require.NoError(t, <-served)
	})
	client := &http.Client{Timeout: time.Second}
	probe := func(path string) int {
		t.Helper()
		response, err := client.Get("http://" + listener.Addr().String() + path)
		require.NoError(t, err)
		_, err = io.Copy(io.Discard, response.Body)
		require.NoError(t, response.Body.Close())
		require.NoError(t, err)
		return response.StatusCode
	}
	assert.Equal(t, http.StatusOK, probe("/health"))
	assert.Equal(t, http.StatusServiceUnavailable, probe("/ready"))
	sources[0].revision.Store(&lifecyclePolicyRevision{})
	assert.Equal(t, http.StatusOK, probe("/health"))
	assert.Equal(t, http.StatusServiceUnavailable, probe("/ready"))
	sources[1].revision.Store(&lifecyclePolicyRevision{})
	close(release)
	require.NoError(t, <-done)
	assert.Equal(t, http.StatusOK, probe("/ready"))
}

func TestLocalPolicyAdmissionMustSucceedDuringBuild(t *testing.T) {
	for _, consumer := range []string{"impersonation", "token exchange"} {
		t.Run(consumer, func(t *testing.T) {
			cfg := opaBuilderConfig(t, "package other\nimport rego.v1\nvalue := true\n")
			if consumer == "token exchange" {
				bundle := cfg.OAuth2AuthServer.Impersonation.OPA.Policy.Path
				cfg.OAuth2AuthServer.Impersonation = nil
				key := newTrustAnchorKey(t, "gateway")
				cfg.TokenExchange = ports.TokenExchangeConfig{
					ClientAssertion: ports.ClientAssertionTrustConfig{IssuerURI: "https://idp.example.com", JWKS: key.set},
					ClaimExtraction: ports.ClaimExtractionConfig{PrincipalExpression: "subject_token.sub", AgentIDExpression: "subject_token.azp"},
					Authorization:   ports.AuthorizationConfig{Type: "opa", OPA: ports.TokenExchangeOPAConfig{Policy: ports.OPAPolicyLocation{Path: bundle}}},
				}
			}
			app, _, err := buildTrustAnchorApp(t, cfg)
			require.Error(t, err, "an invalid local decision must fail Build, before any server can bind")
			assert.Nil(t, app)
		})
	}
}

func TestLocalPolicyIsReadyBeforeAwaitAndChangesRequireRestart(t *testing.T) {
	cfg := opaBuilderConfig(t, "package aib.broker.impersonation\nimport rego.v1\nresult := {\"action\": \"allow\"}\n")
	app, _, err := buildTrustAnchorApp(t, cfg)
	require.NoError(t, err)
	assert.True(t, app.EnduserReady(), "local admission finishes during Build")
	path := filepath.Join(cfg.OAuth2AuthServer.Impersonation.OPA.Policy.Path, "policy.rego")
	require.NoError(t, os.WriteFile(path, []byte("package other\nimport rego.v1\nvalue := true\n"), 0o600))
	assert.True(t, app.EnduserReady(), "the running local engine does not reread files")
	require.NoError(t, app.AwaitStartup(t.Context()))
	restarted, _, err := buildTrustAnchorApp(t, cfg)
	require.Error(t, err, "a restart must read and reject the changed local bundle")
	assert.Nil(t, restarted)
}

func TestCELOnlyBuilderHasNoTokenExchangeOPAEngine(t *testing.T) {
	for _, kind := range []string{"", "cel"} {
		t.Run("type="+kind, func(t *testing.T) {
			cfg := trustAnchorTestConfig(newTrustDir(t))
			key := newTrustAnchorKey(t, "gateway")
			cfg.TokenExchange = ports.TokenExchangeConfig{
				ClientAssertion: ports.ClientAssertionTrustConfig{IssuerURI: "https://idp.example.com", JWKS: key.set},
				ClaimExtraction: ports.ClaimExtractionConfig{PrincipalExpression: "subject_token.sub", AgentIDExpression: "subject_token.azp"},
				Authorization:   ports.AuthorizationConfig{Type: kind, CEL: ports.CELAuthorizationConfig{Expression: "true"}},
			}
			app, logs, err := buildTrustAnchorApp(t, cfg)
			require.NoError(t, err)
			require.NotNil(t, app.TokenExchangeService)
			assert.Empty(t, app.policyEngines)
			require.NoError(t, app.AwaitStartup(t.Context()))
			assert.True(t, app.EnduserReady())
			assert.Empty(t, logs.records(t, "token exchange policy revision admitted"))
		})
	}
}

func combinedTokenExchangeConfig(t *testing.T, policy string) *ports.Config {
	t.Helper()
	bundle := t.TempDir()
	require.NoError(t, os.WriteFile(filepath.Join(bundle, "policy.rego"), []byte(policy), 0o600))
	cfg := trustAnchorTestConfig(newTrustDir(t))
	key := newTrustAnchorKey(t, "gateway")
	cfg.TokenExchange = ports.TokenExchangeConfig{
		ClientAssertion: ports.ClientAssertionTrustConfig{IssuerURI: "https://idp.example.com", JWKS: key.set},
		ClaimExtraction: ports.ClaimExtractionConfig{PrincipalExpression: "subject_token.sub", AgentIDExpression: "subject_token.azp"},
		Authorization: ports.AuthorizationConfig{
			Type: ports.AuthorizationTypeCELOPA,
			CEL:  ports.CELAuthorizationConfig{Expression: "client_assertion.sub == 'gateway'"},
			OPA:  ports.TokenExchangeOPAConfig{Policy: ports.OPAPolicyLocation{Path: bundle}},
		},
	}
	return cfg
}

func TestCombinedCallerPolicyOwnsOneOPAEngine(t *testing.T) {
	const policy = "package aib.broker.token_exchange\nimport rego.v1\nresult := {\"action\": \"allow\"}\n"
	app, logs, err := buildTrustAnchorApp(t, combinedTokenExchangeConfig(t, policy))
	require.NoError(t, err)
	require.Len(t, app.policyEngines, 1)
	require.NoError(t, app.AwaitStartup(t.Context()))
	assert.True(t, app.EnduserReady())
	assert.Len(t, logs.records(t, "token exchange policy revision admitted"), 1)

	app.policyEngines[0].ready = func() bool { return false }
	assert.False(t, app.EnduserReady(), "the registered engine gates readiness")
	require.NoError(t, app.Shutdown(context.Background()))
	require.NoError(t, app.Shutdown(context.Background()), "the engine closure is idempotent")
}

func TestCombinedCallerPolicyStartupFailures(t *testing.T) {
	const policy = "package aib.broker.token_exchange\nimport rego.v1\nresult := {\"action\": \"allow\"}\n"
	for _, tc := range []struct {
		name, policy, message string
		change                func(*ports.AuthorizationConfig)
	}{
		{"decision rule missing", "package other\nimport rego.v1\nvalue := true\n", "token exchange", func(*ports.AuthorizationConfig) {}},
		{"empty expression", policy, "token_exchange.authorization.cel.expression", func(c *ports.AuthorizationConfig) { c.CEL.Expression = " " }},
		{"invalid expression", policy, "authorization", func(c *ports.AuthorizationConfig) { c.CEL.Expression = "client_assertion.sub ==" }},
	} {
		t.Run(tc.name, func(t *testing.T) {
			cfg := combinedTokenExchangeConfig(t, tc.policy)
			tc.change(&cfg.TokenExchange.Authorization)
			app, _, err := buildTrustAnchorApp(t, cfg)
			require.ErrorContains(t, err, tc.message)
			assert.Nil(t, app)
		})
	}
}

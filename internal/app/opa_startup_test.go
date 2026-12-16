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

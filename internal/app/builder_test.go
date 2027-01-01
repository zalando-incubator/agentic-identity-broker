package app

import (
	"bytes"
	"context"
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"net"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"path/filepath"
	"runtime/pprof"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/lestrrat-go/jwx/v4/jwa"
	"github.com/lestrrat-go/jwx/v4/jwk"
	"github.com/lestrrat-go/jwx/v4/jwt"

	httpmiddleware "github.com/agentic-identity-broker/agentic-identity-broker/internal/adapters/http/middleware"
	agentsservice "github.com/agentic-identity-broker/agentic-identity-broker/internal/domain/agents"
	"github.com/agentic-identity-broker/agentic-identity-broker/internal/domain/id"
	"github.com/agentic-identity-broker/agentic-identity-broker/internal/domain/model"
	"github.com/agentic-identity-broker/agentic-identity-broker/internal/domain/oauth2/servermode"
	domstorage "github.com/agentic-identity-broker/agentic-identity-broker/internal/domain/storage"
	"github.com/agentic-identity-broker/agentic-identity-broker/internal/domain/tokenexchange"
	"github.com/agentic-identity-broker/agentic-identity-broker/internal/ports"
	"github.com/agentic-identity-broker/agentic-identity-broker/internal/testutil"
	"github.com/agentic-identity-broker/agentic-identity-broker/tests/storagefake"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// mockJWKSPublisher is a minimal JWKS publisher stub for builder tests.
type mockJWKSPublisher struct{}

func (m *mockJWKSPublisher) PublishJWKS(_ context.Context) (jwk.Set, error) {
	return jwk.NewSet(), nil
}

type mockJWKSPublisherWithHealth struct {
	state ports.ComponentHealth
}

func (m *mockJWKSPublisherWithHealth) PublishJWKS(_ context.Context) (jwk.Set, error) {
	return jwk.NewSet(), nil
}

func (m *mockJWKSPublisherWithHealth) HealthState() ports.ComponentHealth {
	return m.state
}

func countHTTPRCGoroutines(t *testing.T) int {
	t.Helper()

	var dump bytes.Buffer
	if err := pprof.Lookup("goroutine").WriteTo(&dump, 1); err != nil {
		t.Fatalf("pprof.Lookup(goroutine).WriteTo() failed: %v", err)
	}

	count := 0
	for _, block := range strings.Split(dump.String(), "\n\n") {
		if !strings.Contains(block, "github.com/lestrrat-go/httprc/v3.") {
			continue
		}
		var (
			groupCount int
			parsed     bool
		)
		for _, line := range strings.Split(block, "\n") {
			if _, err := fmt.Sscanf(line, "%d @", &groupCount); err == nil {
				parsed = true
				break
			}
		}
		if !parsed {
			t.Fatalf("failed to parse goroutine profile block:\n%s", block)
		}
		count += groupCount
	}
	return count
}

func waitForHTTPRCGoroutineCount(t *testing.T, want func(int) bool, failure string) {
	t.Helper()

	deadline := time.Now().Add(5 * time.Second)
	last := countHTTPRCGoroutines(t)
	for time.Now().Before(deadline) {
		last = countHTTPRCGoroutines(t)
		if want(last) {
			return
		}
		time.Sleep(20 * time.Millisecond)
	}

	t.Fatalf("%s (last count=%d)", failure, last)
}

// TestBuilderMinimalConfiguration validates that the builder can construct an application
// with a storage port fake and the minimum required configuration.
//
// This test documents the minimal setup needed to start the application:
// - Configuration with logging and server settings
// - Storage implementation
// - Logger instance
//
// The test proves that the builder pattern works for dependency injection
// without requiring a live PostgreSQL database.
func TestBuilderMinimalConfiguration(t *testing.T) {
	// Generate a valid JWE signing key for testing (32 bytes = 256 bits)
	jweKey := base64.StdEncoding.EncodeToString([]byte("0123456789abcdef0123456789abcdef"))

	// Create minimal configuration
	cfg := &ports.Config{
		Log: ports.LogConfig{
			Level:  ports.LogLevelInfo,
			Format: ports.LogFormatText,
		},
		Server: ports.ServerConfig{
			EndUser: ports.ServerInstanceConfig{
				Port:      8000,
				Bind:      "::1",
				PublicURL: "http://localhost:8000",
				Authentication: ports.AuthenticationConfig{
					Preauth: ports.PreauthConfig{
						PrincipalHeaderName: "X-Remote-User",
					},
				},
			},
			Admin: ports.ServerInstanceConfig{
				Port:      14000,
				Bind:      "::1",
				PublicURL: "http://localhost:14000",
				Authentication: ports.AuthenticationConfig{
					Preauth: ports.PreauthConfig{
						PrincipalHeaderName: "X-Remote-User",
					},
				},
			},
			Shutdown: ports.ShutdownConfig{
				Timeout: 30 * time.Second,
			},
		},
		Storage: testStorageConfig(),
		ThirdPartyOAuth2: ports.ThirdPartyOAuth2Config{
			JWESigningKey: jweKey,
		},
		Encryption: ports.EncryptionConfig{
			Memory: &ports.MemoryConfig{
				RawKey: testutil.TestKEKBase64,
			},
		},
		OAuth2AuthServer: ports.OAuth2AuthServerConfig{
			Mode:  "local",
			Local: ports.LocalModeConfig{TokenTTL: time.Hour},
		},
	}

	// Create logger
	logger := slog.New(slog.NewTextHandler(os.Stdout, &slog.HandlerOptions{
		Level: slog.LevelInfo,
	}))

	adapter := storagefake.New()

	// Build application with minimal configuration
	app, err := NewBuilder().
		WithConfig(cfg).
		WithStorage(adapter).
		WithLogger(logger).
		Build()

	if err != nil {
		t.Fatalf("failed to build application: %v", err)
	}

	// Verify application is wired correctly
	if app == nil {
		t.Fatal("expected non-nil application")
	}
	t.Cleanup(func() { assert.NoError(t, app.Shutdown(context.Background())) })

	// Verify required fields are set
	if app.Config == nil {
		t.Error("expected Config to be set")
	}

	if app.Storage == nil {
		t.Error("expected Storage to be set")
	}

	if app.Logger == nil {
		t.Error("expected Logger to be set")
	}

	// Verify handlers are created
	if app.AdminHandlers == nil {
		t.Error("expected AdminHandlers to be set")
	}

	if app.EnduserHandlers == nil {
		t.Error("expected EnduserHandlers to be set")
	}

	if app.EnduserHandlers.UserInfo == nil {
		t.Error("expected UserInfo handler to be created")
	}

	if app.ApprovalSyncSubscriber == nil {
		t.Error("expected ApprovalSyncSubscriber to be set")
	}
}

func TestBuilderAdminJWTAuthentication(t *testing.T) {
	newIssuer := func(keyID string) (string, jwk.Key) {
		t.Helper()
		privateKey, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
		require.NoError(t, err)
		key, err := jwk.Import[jwk.Key](privateKey)
		require.NoError(t, err)
		require.NoError(t, key.Set(jwk.KeyIDKey, keyID))
		require.NoError(t, key.Set(jwk.AlgorithmKey, jwa.ES256()))
		publicKey, err := key.PublicKey()
		require.NoError(t, err)
		set := jwk.NewSet()
		require.NoError(t, set.AddKey(publicKey))
		jwks, err := json.Marshal(set)
		require.NoError(t, err)
		server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
			w.Header().Set("Content-Type", "application/json")
			_, _ = w.Write(jwks)
		}))
		t.Cleanup(server.Close)
		return server.URL, key
	}

	adminJWKS, adminKey := newIssuer("admin-key")
	enduserJWKS, enduserKey := newIssuer("enduser-key")
	adminJWT := &ports.JWTConfig{
		HeaderName: "Authorization", Verification: "jwks", JWKSURI: adminJWKS,
		ExpectedIssuer: "admin-issuer", ExpectedAudience: "admin-api",
		ClaimExtraction: ports.JWTClaimExtractionConfig{PrincipalExpression: "claims.sub"},
	}
	enduserJWT := &ports.JWTConfig{
		HeaderName: "Authorization", Verification: "jwks", JWKSURI: enduserJWKS,
		ExpectedIssuer: "enduser-issuer", ExpectedAudience: "enduser-api",
		ClaimExtraction: ports.JWTClaimExtractionConfig{PrincipalExpression: "claims.sub"},
	}
	sign := func(key jwk.Key, issuer, audience, principal string) string {
		t.Helper()
		token, err := jwt.NewBuilder().Issuer(issuer).Audience([]string{audience}).
			Subject(principal).Expiration(time.Now().Add(time.Hour)).Build()
		require.NoError(t, err)
		serialized, err := jwt.Sign(token, jwt.WithKey(jwa.ES256(), key))
		require.NoError(t, err)
		return "Bearer " + string(serialized)
	}
	adminToken := sign(adminKey, "admin-issuer", "admin-api", "operator@example.com")
	enduserToken := sign(enduserKey, "enduser-issuer", "enduser-api", "user@example.com")

	newConfig := func(adminConfig *ports.JWTConfig) *ports.Config {
		return &ports.Config{
			Log: ports.LogConfig{Level: ports.LogLevelInfo, Format: ports.LogFormatText},
			Server: ports.ServerConfig{
				EndUser: ports.ServerInstanceConfig{
					Port: 8000, Bind: "::1", PublicURL: "http://localhost:8000",
					Authentication: ports.AuthenticationConfig{JWT: enduserJWT},
				},
				Admin: ports.ServerInstanceConfig{
					Port: 14000, Bind: "::1", PublicURL: "http://localhost:14000",
					Authentication: ports.AuthenticationConfig{JWT: adminConfig},
				},
				Shutdown: ports.ShutdownConfig{Timeout: 5 * time.Second},
			},
			Storage: testStorageConfig(),
			ThirdPartyOAuth2: ports.ThirdPartyOAuth2Config{
				JWESigningKey: base64.StdEncoding.EncodeToString([]byte("0123456789abcdef0123456789abcdef")),
			},
			Encryption: ports.EncryptionConfig{Memory: &ports.MemoryConfig{RawKey: testutil.TestKEKBase64}},
			OAuth2AuthServer: ports.OAuth2AuthServerConfig{
				Mode: "local", Local: ports.LocalModeConfig{TokenTTL: time.Hour},
			},
		}
	}
	build := func(t *testing.T, adminConfig *ports.JWTConfig) *App {
		t.Helper()
		cfg := newConfig(adminConfig)
		store := storagefake.New()
		app, err := NewBuilder().WithConfig(cfg).WithStorage(store).
			WithLogger(slog.New(slog.NewTextHandler(os.Stdout, &slog.HandlerOptions{Level: slog.LevelError}))).Build()
		require.NoError(t, err)
		t.Cleanup(func() { assert.NoError(t, app.Shutdown(context.Background())) })
		return app
	}

	t.Run("configured admin JWT authenticates independently", func(t *testing.T) {
		app := build(t, adminJWT)
		require.NotNil(t, app.AdminJWTAuthenticator)
		authenticated, err := app.AdminJWTAuthenticator.Authenticate(context.Background(), adminToken)
		require.NoError(t, err)
		require.NotNil(t, authenticated)
		assert.Equal(t, id.Principal("operator@example.com"), authenticated.Principal)

		require.NotNil(t, app.EnduserJWTAuthenticator)
		enduser, err := app.EnduserJWTAuthenticator.Authenticate(context.Background(), enduserToken)
		require.NoError(t, err)
		require.NotNil(t, enduser)
		assert.Equal(t, id.Principal("user@example.com"), enduser.Principal)
		_, err = app.EnduserJWTAuthenticator.Authenticate(context.Background(), adminToken)
		require.Error(t, err, "end-user authenticator must not trust the admin issuer")
		_, err = app.AdminJWTAuthenticator.Authenticate(context.Background(), enduserToken)
		assert.Error(t, err, "admin authenticator must not trust the end-user issuer")
	})

	t.Run("absent admin JWT leaves admin authenticator nil", func(t *testing.T) {
		app := build(t, nil)
		assert.Nil(t, app.AdminJWTAuthenticator)
		require.NotNil(t, app.EnduserJWTAuthenticator)
		enduser, err := app.EnduserJWTAuthenticator.Authenticate(context.Background(), enduserToken)
		require.NoError(t, err)
		assert.Equal(t, id.Principal("user@example.com"), enduser.Principal)
	})

}

func TestBuilderUpstreamClientReusesConcurrentConnections(t *testing.T) {
	const parallel = 8
	var connections atomic.Int32
	var closed atomic.Int32
	var arrived [2]atomic.Int32
	released := [2]chan struct{}{make(chan struct{}), make(chan struct{})}
	server := httptest.NewUnstartedServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if err := r.ParseForm(); err != nil {
			http.Error(w, "invalid form", http.StatusBadRequest)
			return
		}
		burst := 0
		if r.Form.Get("refresh_token") == "second" {
			burst = 1
		}
		if arrived[burst].Add(1) == parallel {
			close(released[burst])
		}
		select {
		case <-released[burst]:
		case <-r.Context().Done():
			return
		}
		w.Header().Set("Content-Type", "application/json")
		_, _ = fmt.Fprint(w, `{"access_token":"token","token_type":"Bearer"}`)
	}))
	server.Config.ConnState = func(_ net.Conn, state http.ConnState) {
		switch state {
		case http.StateNew:
			connections.Add(1)
		case http.StateClosed:
			closed.Add(1)
		}
	}
	server.Start()
	defer server.Close()

	cfg := &ports.Config{
		Server: ports.ServerConfig{
			EndUser: ports.ServerInstanceConfig{
				Port: 8000, Bind: "::1", PublicURL: "http://localhost:8000",
				Authentication: ports.AuthenticationConfig{Preauth: ports.PreauthConfig{PrincipalHeaderName: "X-Remote-User"}},
			},
			Admin: ports.ServerInstanceConfig{
				Port: 14000, Bind: "::1", PublicURL: "http://localhost:14000",
				Authentication: ports.AuthenticationConfig{Preauth: ports.PreauthConfig{PrincipalHeaderName: "X-Remote-User"}},
			},
			Shutdown: ports.ShutdownConfig{Timeout: 5 * time.Second},
		},
		Storage: testStorageConfig(),
		ThirdPartyOAuth2: ports.ThirdPartyOAuth2Config{
			JWESigningKey: base64.StdEncoding.EncodeToString([]byte("0123456789abcdef0123456789abcdef")),
		},
		Encryption:       ports.EncryptionConfig{Memory: &ports.MemoryConfig{RawKey: testutil.TestKEKBase64}},
		OAuth2AuthServer: ports.OAuth2AuthServerConfig{Mode: "local", Local: ports.LocalModeConfig{TokenTTL: time.Hour}},
	}
	store := storagefake.New()
	app, err := NewBuilder().WithConfig(cfg).WithStorage(store).
		WithLogger(slog.New(slog.NewTextHandler(os.Stdout, &slog.HandlerOptions{Level: slog.LevelError}))).Build()
	require.NoError(t, err)
	shutdown := false
	t.Cleanup(func() {
		if !shutdown {
			require.NoError(t, app.Shutdown(context.Background()))
		}
	})

	provider := &model.ThirdpartyOAuth2ProviderEntity{
		ID: id.NewServiceID(), ClientID: id.ClientID("client"),
		Secret: model.NewAbsentSecret(), TokenEndpointAuthMethod: model.TokenEndpointAuthMethodNone,
		Endpoints: model.OAuth2Endpoints{TokenEndpoint: server.URL},
	}
	runBurst := func(refreshToken string) {
		results := make(chan error, parallel)
		for range parallel {
			go func() {
				ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
				defer cancel()
				_, err := app.OAuth2SessionService.RefreshAccessToken(ctx, provider, refreshToken, nil)
				results <- err
			}()
		}
		for range parallel {
			require.NoError(t, <-results)
		}
	}

	runBurst("first")
	firstConnections := connections.Load()
	require.Equal(t, int32(parallel), firstConnections)
	runBurst("second")
	require.Equal(t, firstConnections, connections.Load(), "idle connections must serve the next burst")
	require.Zero(t, closed.Load(), "connections should remain idle before shutdown")
	require.NoError(t, app.Shutdown(context.Background()))
	shutdown = true
	require.Eventually(t, func() bool { return closed.Load() == int32(parallel) }, time.Second, 10*time.Millisecond,
		"app shutdown must close idle upstream connections")
}

// TestBuilderMissingRequiredDependency validates that the builder rejects invalid configurations.
func TestNewSigningKeyStartupContext(t *testing.T) {
	timeout := 3 * time.Second
	ctx, cancel := newSigningKeyStartupContext(timeout)
	defer cancel()

	deadline, ok := ctx.Deadline()
	require.True(t, ok, "startup context should have a deadline")

	remaining := time.Until(deadline)
	assert.GreaterOrEqual(t, remaining, 2*time.Second)
	assert.LessOrEqual(t, remaining, timeout)
}

func TestBuilderMissingRequiredDependency(t *testing.T) {
	logger := slog.New(slog.NewTextHandler(os.Stdout, &slog.HandlerOptions{
		Level: slog.LevelInfo,
	}))

	// Try to build without configuration
	_, err := NewBuilder().
		WithStorage(nil).
		WithLogger(logger).
		Build()

	if err == nil {
		t.Error("expected error when building without configuration")
	}

	// Try to build without storage
	cfg := &ports.Config{}
	_, err = NewBuilder().
		WithConfig(cfg).
		WithLogger(logger).
		Build()

	if err == nil {
		t.Error("expected error when building without storage")
	}

	// Try to build without logger
	_, err = NewBuilder().
		WithConfig(cfg).
		WithStorage(nil).
		Build()

	if err == nil {
		t.Error("expected error when building without logger")
	}

	// Try to build with config + storage + logger but no encryption configured.
	// This specifically exercises the encryption guard at builder.go:130-132 which
	// fires after the nil-dependency checks. The test ensures that reordering or
	// removing that guard would cause a failure here, not silently pass.
	t.Run("missing encryption config", func(t *testing.T) {
		storageAdapter := storagefake.New()

		_, err := NewBuilder().
			WithConfig(&ports.Config{
				OAuth2AuthServer: ports.OAuth2AuthServerConfig{
					Mode: "proxy",
					Proxy: ports.ProxyModeConfig{
						UpstreamIssuerURI:         "https://auth.example.com",
						UpstreamAuthorizeEndpoint: "https://auth.example.com/authorize",
						UpstreamTokenEndpoint:     "https://auth.example.com/token",
					},
				},
			}).
			WithStorage(storageAdapter).
			WithLogger(logger).
			Build()

		if err == nil {
			t.Fatal("expected error when building without encryption configuration")
		}
		if !strings.Contains(err.Error(), "encryption configuration required") {
			t.Errorf("expected error to contain %q, got: %v", "encryption configuration required", err)
		}
	})
}

// TestBuilderTokenExchangeExpectedAudience verifies that the builder correctly reads
// ExpectedAudience from config and passes it to the JWT validator, including the
// default fallback when no value is set.
//
// The test spins up a minimal httptest server that mimics the discovery and JWKS
// endpoints of a real upstream OAuth2 server, so the builder can complete
// JWKS-discovery and JWT-validator wiring without any external dependencies.
func TestBuilderTokenExchangeExpectedAudience(t *testing.T) {
	jweKey := base64.StdEncoding.EncodeToString([]byte("0123456789abcdef0123456789abcdef"))

	// Spin up a minimal mock upstream that serves OAuth2 discovery + empty JWKS.
	// We need discovery so the builder can find the jwks_uri, and we need
	// the JWKS endpoint so NewJWKSAdapter succeeds. The key set can be empty
	// because we are only testing wiring, not actual JWT verification here.
	upstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		switch r.URL.Path {
		case "/.well-known/oauth-authorization-server":
			baseURL := "http://" + r.Host
			_ = json.NewEncoder(w).Encode(map[string]string{
				"issuer":                 baseURL,
				"authorization_endpoint": baseURL + "/oauth/authorize",
				"token_endpoint":         baseURL + "/oauth/token",
				"jwks_uri":               baseURL + "/.well-known/jwks.json",
			})
		case "/.well-known/jwks.json":
			_ = json.NewEncoder(w).Encode(map[string]interface{}{
				"keys": []interface{}{},
			})
		default:
			http.NotFound(w, r)
		}
	}))
	defer upstream.Close()

	// buildAppWithTokenExchange constructs a complete App with token exchange enabled,
	// using the provided config modifier to adjust individual fields.
	buildAppWithTokenExchange := func(t *testing.T, modifyConfig func(*ports.Config)) (*App, error) {
		t.Helper()
		storageAdapter := storagefake.New()

		cfg := &ports.Config{
			Log: ports.LogConfig{Level: ports.LogLevelInfo, Format: ports.LogFormatText},
			Server: ports.ServerConfig{
				EndUser: ports.ServerInstanceConfig{
					Port:      8000,
					Bind:      "::1",
					PublicURL: "http://localhost:8000",
					Authentication: ports.AuthenticationConfig{
						Preauth: ports.PreauthConfig{PrincipalHeaderName: "X-Remote-User"},
					},
				},
				Admin: ports.ServerInstanceConfig{
					Port:      14000,
					Bind:      "::1",
					PublicURL: "http://localhost:14000",
					Authentication: ports.AuthenticationConfig{
						Preauth: ports.PreauthConfig{PrincipalHeaderName: "X-Remote-User"},
					},
				},
				Shutdown: ports.ShutdownConfig{Timeout: 5 * time.Second},
			},
			Storage:          testStorageConfig(),
			ThirdPartyOAuth2: ports.ThirdPartyOAuth2Config{JWESigningKey: jweKey},
			Encryption:       ports.EncryptionConfig{Memory: &ports.MemoryConfig{RawKey: testutil.TestKEKBase64}},
			OAuth2AuthServer: ports.OAuth2AuthServerConfig{
				Mode: "proxy",
				Proxy: ports.ProxyModeConfig{
					UpstreamIssuerURI:         upstream.URL,
					UpstreamAuthorizeEndpoint: upstream.URL + "/oauth/authorize",
					UpstreamTokenEndpoint:     upstream.URL + "/oauth/token",
					UpstreamTimeout:           5 * time.Second,
				},
			},
			TokenExchange: ports.TokenExchangeConfig{
				ClaimExtraction: ports.ClaimExtractionConfig{
					PrincipalExpression: "subject_token.sub",
					AgentIDExpression:   "subject_token.azp",
				},
				Authorization: ports.AuthorizationConfig{
					Type: "cel",
					CEL: ports.CELAuthorizationConfig{
						Expression:        "true",
						EvaluationTimeout: 100 * time.Millisecond,
					},
				},
			},
			Security: ports.SecurityConfig{SkipThirdpartyHTTPSValidation: true},
		}
		modifyConfig(cfg)

		logger := slog.New(slog.NewTextHandler(os.Stdout, &slog.HandlerOptions{Level: slog.LevelInfo}))

		app, err := NewBuilder().
			WithConfig(cfg).
			WithStorage(storageAdapter).
			WithLogger(logger).
			Build()
		if err == nil {
			t.Cleanup(func() { assert.NoError(t, app.Shutdown(context.Background())) })
		}
		return app, err
	}

	t.Run("empty ExpectedAudience falls back to default and builds successfully", func(t *testing.T) {
		app, err := buildAppWithTokenExchange(t, func(cfg *ports.Config) {
			cfg.TokenExchange.ExpectedAudience = "" // use default "token-exchange-broker"
		})
		if err != nil {
			t.Fatalf("Build() with empty ExpectedAudience failed: %v", err)
		}
		if app.TokenExchangeService == nil {
			t.Error("expected TokenExchangeService to be set when token exchange is configured")
		}
		if app.ApprovalRequestAuthenticator == nil {
			t.Error("expected ApprovalRequestAuthenticator to be set when token exchange is configured")
		}
	})

	t.Run("custom ExpectedAudience is accepted and service is wired", func(t *testing.T) {
		app, err := buildAppWithTokenExchange(t, func(cfg *ports.Config) {
			cfg.TokenExchange.ExpectedAudience = "my-gateway"
		})
		if err != nil {
			t.Fatalf("Build() with custom ExpectedAudience failed: %v", err)
		}
		if app.TokenExchangeService == nil {
			t.Error("expected TokenExchangeService to be set when token exchange is configured")
		}
		if app.ApprovalRequestAuthenticator == nil {
			t.Error("expected ApprovalRequestAuthenticator to be set when token exchange is configured")
		}
	})

	t.Run("local mode wires token exchange with an external trust anchor", func(t *testing.T) {
		app, err := buildAppWithTokenExchange(t, func(cfg *ports.Config) {
			cfg.OAuth2AuthServer = ports.OAuth2AuthServerConfig{
				Mode:  "local",
				Local: ports.LocalModeConfig{TokenTTL: time.Hour},
			}
			cfg.TokenExchange.ClientAssertion.IssuerURI = upstream.URL
		})
		require.NoError(t, err)
		require.NotNil(t, app.TokenExchangeService)
		require.NotNil(t, app.EnduserHandlers.AuthZENConfiguration, "AuthZEN discovery exists whenever token exchange is configured")
		require.NotNil(t, app.EnduserHandlers.AuthZENEvaluation, "AuthZEN evaluation exists whenever token exchange is configured")

		request := httptest.NewRequest(http.MethodGet, "/api/approvals", nil)
		request.Header.Set("Authorization", "Bearer invalid")
		recorder := httptest.NewRecorder()
		httpmiddleware.RequireApprovalClientAssertion(app.ApprovalRequestAuthenticator)(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
			w.WriteHeader(http.StatusNoContent)
		})).ServeHTTP(recorder, request)
		require.Equal(t, http.StatusUnauthorized, recorder.Code)
	})

	t.Run("local mode rejects the broker issuer as trust anchor", func(t *testing.T) {
		_, err := buildAppWithTokenExchange(t, func(cfg *ports.Config) {
			cfg.OAuth2AuthServer = ports.OAuth2AuthServerConfig{
				Mode:  "local",
				Local: ports.LocalModeConfig{TokenTTL: time.Hour},
			}
			cfg.TokenExchange.ClientAssertion.IssuerURI = " HTTP://LOCALHOST:8000/ "
		})
		require.ErrorContains(t, err, "token_exchange.client_assertion.issuer_uri: must be an external identity provider")
	})

	t.Run("local mode rejects an impersonation client assertion signed by the broker issuer", func(t *testing.T) {
		_, err := buildAppWithTokenExchange(t, func(cfg *ports.Config) {
			cfg.TokenExchange.ClientAssertion.IssuerURI = upstream.URL
			cfg.OAuth2AuthServer = ports.OAuth2AuthServerConfig{
				Mode:  "local",
				Local: ports.LocalModeConfig{TokenTTL: time.Hour},
				Impersonation: &ports.ImpersonationConfig{
					Rules: []ports.ImpersonationRuleConfig{{
						Name: "external-client",
						TrustedIssuers: []ports.TrustedTokenIssuerConfig{
							{IssuerURI: upstream.URL, SignsRoles: []string{"subject"}},
							{IssuerURI: " HTTP://LOCALHOST:8000/ ", SignsRoles: []string{"client_assertion"}},
						},
					}},
				},
			}
		})
		require.ErrorContains(t, err, "oauth2_authorization_server.impersonation.rules[0].trusted_issuers[1].issuer_uri: must be an external identity provider")
	})

	t.Run("wires approval authentication without token exchange service", func(t *testing.T) {
		app, err := buildAppWithTokenExchange(t, func(cfg *ports.Config) {
			cfg.TokenExchange.ClaimExtraction.PrincipalExpression = ""
			cfg.TokenExchange.Authorization.CEL.Expression = ""
			cfg.TokenExchange.ClaimExtraction.AgentIDExpression = "subject_token.azp"
		})
		require.NoError(t, err)
		require.Nil(t, app.TokenExchangeService)
		require.Nil(t, app.EnduserHandlers.AuthZENConfiguration)
		require.Nil(t, app.EnduserHandlers.AuthZENEvaluation)

		handler := httpmiddleware.RequireApprovalClientAssertion(app.ApprovalRequestAuthenticator)(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
			w.WriteHeader(http.StatusNoContent)
		}))
		req := httptest.NewRequest(http.MethodGet, "/api/approvals", nil)
		req.Header.Set("Authorization", "Bearer invalid")
		rec := httptest.NewRecorder()
		handler.ServeHTTP(rec, req)

		require.Equal(t, http.StatusUnauthorized, rec.Code)
	})
}

// T056: Builder produces the correct strategy set for each OAuth2 server mode.
// Proxy → JWKS handler nil; Local/Hybrid → JWKS handler non-nil (signing keys served).
func TestBuilder_ModeStrategyWiring(t *testing.T) {
	baseConfig := func(jweKey string) *ports.Config {
		return &ports.Config{
			Log: ports.LogConfig{Level: ports.LogLevelInfo, Format: ports.LogFormatText},
			Server: ports.ServerConfig{
				EndUser: ports.ServerInstanceConfig{
					Port: 8000, Bind: "::1", PublicURL: "http://localhost:8000",
					Authentication: ports.AuthenticationConfig{
						Preauth: ports.PreauthConfig{PrincipalHeaderName: "X-Remote-User"},
					},
				},
				Admin: ports.ServerInstanceConfig{
					Port: 14000, Bind: "::1", PublicURL: "http://localhost:14000",
					Authentication: ports.AuthenticationConfig{
						Preauth: ports.PreauthConfig{PrincipalHeaderName: "X-Remote-User"},
					},
				},
				Shutdown: ports.ShutdownConfig{Timeout: 5 * time.Second},
			},
			Storage:          testStorageConfig(),
			ThirdPartyOAuth2: ports.ThirdPartyOAuth2Config{JWESigningKey: jweKey},
			Encryption:       ports.EncryptionConfig{Memory: &ports.MemoryConfig{RawKey: testutil.TestKEKBase64}},
		}
	}

	newStorage := func(t *testing.T) Storage {
		t.Helper()
		return storagefake.New()
	}

	jweKey := base64.StdEncoding.EncodeToString([]byte("0123456789abcdef0123456789abcdef"))
	logger := slog.New(slog.NewTextHandler(os.Stdout, &slog.HandlerOptions{Level: slog.LevelError}))

	t.Run("proxy mode — JWKS handler is non-nil", func(t *testing.T) {
		cfg := baseConfig(jweKey)
		cfg.OAuth2AuthServer = ports.OAuth2AuthServerConfig{
			Mode: "proxy",
			Proxy: ports.ProxyModeConfig{
				UpstreamIssuerURI:         "https://issuer.example.com",
				UpstreamAuthorizeEndpoint: "https://issuer.example.com/authorize",
				UpstreamTokenEndpoint:     "https://issuer.example.com/token",
			},
		}
		app, err := NewBuilder().WithConfig(cfg).WithStorage(newStorage(t)).WithLogger(logger).
			WithJWKSPublisher(&mockJWKSPublisher{}).Build()
		if err != nil {
			t.Fatalf("Build() in proxy mode failed: %v", err)
		}
		t.Cleanup(func() { assert.NoError(t, app.Shutdown(context.Background())) })
		if app.EnduserHandlers.JWKS == nil {
			t.Error("proxy mode must wire a JWKS handler")
		}
	})

	t.Run("proxy mode exposes upstream JWKS health", func(t *testing.T) {
		cfg := baseConfig(jweKey)
		cfg.OAuth2AuthServer = ports.OAuth2AuthServerConfig{
			Mode: "proxy",
			Proxy: ports.ProxyModeConfig{
				UpstreamIssuerURI:         "https://issuer.example.com",
				UpstreamAuthorizeEndpoint: "https://issuer.example.com/authorize",
				UpstreamTokenEndpoint:     "https://issuer.example.com/token",
			},
		}
		app, err := NewBuilder().WithConfig(cfg).WithStorage(newStorage(t)).WithLogger(logger).
			WithJWKSPublisher(&mockJWKSPublisherWithHealth{state: ports.ComponentHealthDegraded}).Build()
		if err != nil {
			t.Fatalf("Build() in proxy mode failed: %v", err)
		}
		t.Cleanup(func() { assert.NoError(t, app.Shutdown(context.Background())) })
		if got := app.EnduserHealthComponents(); got["upstream_jwks"] != "degraded" {
			t.Fatalf("EnduserHealthComponents()[\"upstream_jwks\"] = %q, want %q", got["upstream_jwks"], "degraded")
		}
		if app.AdminHandlers.SigningKeys != nil {
			t.Error("proxy mode must not wire signing key admin handlers")
		}
	})

	t.Run("local mode — JWKS handler is non-nil", func(t *testing.T) {
		cfg := baseConfig(jweKey)
		cfg.OAuth2AuthServer = ports.OAuth2AuthServerConfig{
			Mode:  "local",
			Local: ports.LocalModeConfig{TokenTTL: time.Hour},
		}
		app, err := NewBuilder().WithConfig(cfg).WithStorage(newStorage(t)).WithLogger(logger).Build()
		if err != nil {
			t.Fatalf("Build() in local mode failed: %v", err)
		}
		t.Cleanup(func() { assert.NoError(t, app.Shutdown(context.Background())) })
		if app.EnduserHandlers.JWKS == nil {
			t.Error("local mode must wire a JWKS handler")
		}
		if got := app.EnduserHealthComponents(); got != nil {
			t.Fatalf("EnduserHealthComponents() = %#v, want nil in local mode", got)
		}
	})

	t.Run("detector-only configuration requires an external trust anchor", func(t *testing.T) {
		cfg := baseConfig(jweKey)
		cfg.OAuth2AuthServer = ports.OAuth2AuthServerConfig{Mode: "local", Local: ports.LocalModeConfig{TokenTTL: time.Hour}}
		cfg.TokenExchange.ClaimExtraction.AgentSubjectExpression = "subject_token.sub"
		built, err := NewBuilder().WithConfig(cfg).WithStorage(newStorage(t)).WithLogger(logger).Build()
		if built != nil {
			t.Cleanup(func() { assert.NoError(t, built.Shutdown(context.Background())) })
		}
		require.ErrorContains(t, err, "no client-assertion trust anchor is set")
	})

	t.Run("local mode with token exchange requires an external trust anchor", func(t *testing.T) {
		cfg := baseConfig(jweKey)
		cfg.OAuth2AuthServer = ports.OAuth2AuthServerConfig{
			Mode:  "local",
			Local: ports.LocalModeConfig{TokenTTL: time.Hour},
		}
		cfg.TokenExchange = ports.TokenExchangeConfig{
			ClaimExtraction: ports.ClaimExtractionConfig{
				PrincipalExpression: "subject_token.sub",
				AgentIDExpression:   "resolveAgentIdByClientId(subject_token.azp)",
			},
			Authorization: ports.AuthorizationConfig{
				Type: "cel",
				CEL:  ports.CELAuthorizationConfig{Expression: "true"},
			},
		}
		_, err := NewBuilder().WithConfig(cfg).WithStorage(newStorage(t)).WithLogger(logger).Build()
		if err == nil || !strings.Contains(err.Error(), "no client-assertion trust anchor is set") {
			t.Fatalf("Build() error = %v, want missing client-assertion trust anchor", err)
		}
	})

	t.Run("hybrid mode — JWKS handler is non-nil", func(t *testing.T) {
		cfg := baseConfig(jweKey)
		cfg.OAuth2AuthServer = ports.OAuth2AuthServerConfig{
			Mode: "hybrid",
			Proxy: ports.ProxyModeConfig{
				UpstreamIssuerURI:         "https://issuer.example.com",
				UpstreamAuthorizeEndpoint: "https://issuer.example.com/authorize",
				UpstreamTokenEndpoint:     "https://issuer.example.com/token",
			},
			Local: ports.LocalModeConfig{TokenTTL: time.Hour},
		}
		app, err := NewBuilder().WithConfig(cfg).WithStorage(newStorage(t)).WithLogger(logger).
			WithJWKSPublisher(&mockJWKSPublisher{}).Build()
		if err != nil {
			t.Fatalf("Build() in hybrid mode failed: %v", err)
		}
		t.Cleanup(func() { assert.NoError(t, app.Shutdown(context.Background())) })
		if app.EnduserHandlers.JWKS == nil {
			t.Error("hybrid mode must wire a JWKS handler")
		}
	})
}

func TestNewTokenExchangeAgentIDResolver(t *testing.T) {
	newService := func(repo ports.AgentRepository) *agentsservice.Service {
		return agentsservice.NewService(repo, builderTestRequirementValidator{}, slog.Default(), false, nil)
	}

	t.Run("resolves upstream client ID before any UUID fallback", func(t *testing.T) {
		agentID := id.NewAgentID()
		repo := &builderTestAgentRepo{
			byClientID: map[id.ClientID]*domstorage.Agent{
				id.ClientID("upstream-client"): {
					ID:          agentID,
					DisplayName: "Agent",
					Description: "desc",
				},
			},
		}

		resolve := newTokenExchangeAgentIDResolver(newService(repo), time.Second)
		got, err := resolve("upstream-client")
		require.NoError(t, err)
		assert.Equal(t, agentID.String(), got)
	})

	t.Run("falls back to agent UUID when client ID lookup is not found", func(t *testing.T) {
		agentID := id.NewAgentID()
		repo := &builderTestAgentRepo{
			byID: map[id.AgentID]*domstorage.Agent{
				agentID: {
					ID:          agentID,
					DisplayName: "Agent",
					Description: "desc",
				},
			},
		}

		resolve := newTokenExchangeAgentIDResolver(newService(repo), time.Second)
		got, err := resolve(agentID.String())
		require.NoError(t, err)
		assert.Equal(t, agentID.String(), got)
	})

	t.Run("ambiguous client ID still fails even when raw value parses as UUID", func(t *testing.T) {
		rawIdentifier := id.NewAgentID().String()
		firstAgentID := id.NewAgentID()
		repo := &builderTestAgentRepo{
			byClientID: map[id.ClientID]*domstorage.Agent{
				id.ClientID(rawIdentifier): {
					ID:          firstAgentID,
					DisplayName: "Agent A",
					Description: "desc",
				},
			},
			existsOtherWithClientID: true,
		}

		resolve := newTokenExchangeAgentIDResolver(newService(repo), time.Second)
		_, err := resolve(rawIdentifier)
		require.Error(t, err)
		require.ErrorIs(t, err, agentsservice.ErrAmbiguousClientID)
		var tokenErr *tokenexchange.TokenExchangeError
		require.ErrorAs(t, err, &tokenErr)
		assert.Equal(t, tokenexchange.OutcomeConfigurationError, tokenErr.Diagnostic().Outcome())
		assert.Equal(t, tokenexchange.DetailAgentInvalid, tokenErr.Diagnostic().Detail())
		assert.NotContains(t, tokenErr.Error(), rawIdentifier)
	})
}

func TestTokenExchangeAgentIDResolverFailureDiagnostics(t *testing.T) {
	t.Parallel()
	secretCause := errors.New("https://secret-store.example/private?credential=secret-store-token")
	missingCause := domstorage.NewStorageError("GetByClientID", domstorage.ErrorKindNotFound, ports.ErrNotFound, "secret-missing-value")
	unavailableCause := domstorage.NewStorageError("Get", domstorage.ErrorKindConnection, secretCause, "secret-dependency-value")
	agentID := id.NewAgentID()
	for _, tc := range []struct {
		name          string
		rawIdentifier string
		repo          *builderTestAgentRepo
		cause         error
		outcome       tokenexchange.Outcome
		detail        tokenexchange.FailureDetail
	}{
		{"unregistered upstream ID", "secret-client-id", &builderTestAgentRepo{getByClientIDErr: missingCause}, missingCause, tokenexchange.OutcomeConfigurationError, tokenexchange.DetailAgentMissing},
		{"unregistered UUID", agentID.String(), &builderTestAgentRepo{}, ports.ErrNotFound, tokenexchange.OutcomeConfigurationError, tokenexchange.DetailAgentMissing},
		{"client lookup unavailable", "secret-client-id", &builderTestAgentRepo{getByClientIDErr: unavailableCause}, unavailableCause, tokenexchange.OutcomeInfrastructureError, tokenexchange.DetailAgentRepositoryUnavailable},
		{"UUID lookup unavailable", agentID.String(), &builderTestAgentRepo{getErr: unavailableCause}, unavailableCause, tokenexchange.OutcomeInfrastructureError, tokenexchange.DetailAgentRepositoryUnavailable},
		{"shared deadline", "secret-client-id", &builderTestAgentRepo{getByClientIDErr: context.DeadlineExceeded}, context.DeadlineExceeded, tokenexchange.OutcomeInfrastructureError, tokenexchange.DetailAgentRepositoryUnavailable},
		{"duplicate check unavailable", "secret-client-id", &builderTestAgentRepo{byClientID: map[id.ClientID]*domstorage.Agent{"secret-client-id": {ID: agentID}}, existsOtherErr: unavailableCause}, unavailableCause, tokenexchange.OutcomeInfrastructureError, tokenexchange.DetailAgentRepositoryUnavailable},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			svc := agentsservice.NewService(tc.repo, builderTestRequirementValidator{}, slog.Default(), false, nil)
			resolve := newTokenExchangeAgentIDResolver(svc, time.Second)
			assertFailure := func(err error) {
				t.Helper()
				var tokenErr *tokenexchange.TokenExchangeError
				require.ErrorAs(t, err, &tokenErr)
				assert.Equal(t, "server_error", tokenErr.Code())
				assert.Equal(t, tc.outcome, tokenErr.Diagnostic().Outcome())
				assert.Equal(t, tokenexchange.StageIdentityResolution, tokenErr.Diagnostic().Stage())
				assert.Equal(t, tc.detail, tokenErr.Diagnostic().Detail())
				require.ErrorIs(t, err, tc.cause)
				if storageCause, ok := tc.cause.(*domstorage.StorageError); ok {
					var preserved *domstorage.StorageError
					require.ErrorAs(t, err, &preserved)
					assert.Same(t, storageCause, preserved)
				}
				for _, secret := range []string{tc.rawIdentifier, "secret-store", "secret-missing-value", "secret-dependency-value"} {
					assert.NotContains(t, fmt.Sprint(tokenErr, tokenErr.Description(), tokenErr.Diagnostic()), secret)
				}
			}
			_, err := resolve(tc.rawIdentifier)
			assertFailure(err)
			evaluator, err := tokenexchange.NewCELEvaluator(tokenexchange.CELEvaluatorConfig{
				AgentIDExpression:        "resolveAgentIdByClientId(subject_token.azp)",
				ResolveAgentIDByClientID: resolve,
				EvaluationTimeout:        time.Second,
			})
			require.NoError(t, err)
			_, err = evaluator.ExtractAgentID(map[string]any{"azp": tc.rawIdentifier})
			assertFailure(err)
		})
	}
}

type builderTestRequirementValidator struct{}

func (builderTestRequirementValidator) ValidateServiceRequirements(context.Context, []domstorage.ServiceRequirement) error {
	return nil
}

type builderTestAgentRepo struct {
	ports.AgentRepository
	byID                    map[id.AgentID]*domstorage.Agent
	byClientID              map[id.ClientID]*domstorage.Agent
	getErr                  error
	getByClientIDErr        error
	existsOtherWithClientID bool
	existsOtherErr          error
}

func (r *builderTestAgentRepo) Create(context.Context, *domstorage.Agent) error { return nil }

func (r *builderTestAgentRepo) Get(_ context.Context, agentID id.AgentID) (*domstorage.Agent, error) {
	if r.getErr != nil {
		return nil, r.getErr
	}
	if agent, ok := r.byID[agentID]; ok {
		return agent.Copy(), nil
	}
	return nil, ports.ErrNotFound
}

func (r *builderTestAgentRepo) Update(context.Context, *domstorage.Agent) error { return nil }

func (r *builderTestAgentRepo) Delete(_ context.Context, agentID id.AgentID) (bool, error) {
	_, existed := r.byID[agentID]
	delete(r.byID, agentID)
	for clientID, agent := range r.byClientID {
		if agent.ID == agentID {
			existed = true
			delete(r.byClientID, clientID)
		}
	}
	return existed, nil
}

func (r *builderTestAgentRepo) List(context.Context) ([]*domstorage.Agent, error) { return nil, nil }

func (r *builderTestAgentRepo) GetByClientID(_ context.Context, clientID id.ClientID) (*domstorage.Agent, error) {
	if r.getByClientIDErr != nil {
		return nil, r.getByClientIDErr
	}
	if agent, ok := r.byClientID[clientID]; ok {
		return agent.Copy(), nil
	}
	return nil, ports.ErrNotFound
}

func (r *builderTestAgentRepo) ExistsOtherWithClientID(context.Context, id.ClientID, *id.AgentID) (bool, error) {
	return r.existsOtherWithClientID, r.existsOtherErr
}

func (r *builderTestAgentRepo) GetByClientURI(context.Context, string) (*domstorage.Agent, error) {
	return nil, ports.ErrNotFound
}

func TestBuilder_ProxyJWKSFailsWhenStartupMetadataDiscoveryFails(t *testing.T) {
	newStorage := func(t *testing.T) Storage {
		t.Helper()
		return storagefake.New()
	}

	newConfig := func(jweKey string, upstreamURL string) *ports.Config {
		return &ports.Config{
			Log: ports.LogConfig{Level: ports.LogLevelInfo, Format: ports.LogFormatText},
			Server: ports.ServerConfig{
				EndUser: ports.ServerInstanceConfig{
					Port: 8000, Bind: "::1", PublicURL: "http://localhost:8000",
					Authentication: ports.AuthenticationConfig{
						Preauth: ports.PreauthConfig{PrincipalHeaderName: "X-Remote-User"},
					},
				},
				Admin: ports.ServerInstanceConfig{
					Port: 14000, Bind: "::1", PublicURL: "http://localhost:14000",
					Authentication: ports.AuthenticationConfig{
						Preauth: ports.PreauthConfig{PrincipalHeaderName: "X-Remote-User"},
					},
				},
				Shutdown: ports.ShutdownConfig{Timeout: 5 * time.Second},
			},
			Storage:          testStorageConfig(),
			ThirdPartyOAuth2: ports.ThirdPartyOAuth2Config{JWESigningKey: jweKey},
			Encryption:       ports.EncryptionConfig{Memory: &ports.MemoryConfig{RawKey: testutil.TestKEKBase64}},
			Security:         ports.SecurityConfig{SkipThirdpartyHTTPSValidation: true},
			OAuth2AuthServer: ports.OAuth2AuthServerConfig{
				Mode: "proxy",
				Proxy: ports.ProxyModeConfig{
					UpstreamIssuerURI:         upstreamURL,
					UpstreamAuthorizeEndpoint: upstreamURL + "/authorize",
					UpstreamTokenEndpoint:     upstreamURL + "/token",
					UpstreamTimeout:           time.Second,
					UpstreamJWKSMinRefresh:    time.Second,
					UpstreamJWKSMaxRefresh:    time.Second,
				},
			},
		}
	}

	jweKey := base64.StdEncoding.EncodeToString([]byte("0123456789abcdef0123456789abcdef"))
	logger := slog.New(slog.NewTextHandler(os.Stdout, &slog.HandlerOptions{Level: slog.LevelError}))

	upstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/.well-known/oauth-authorization-server" {
			w.WriteHeader(http.StatusInternalServerError)
			return
		}
		http.NotFound(w, r)
	}))
	defer upstream.Close()

	_, err := NewBuilder().
		WithConfig(newConfig(jweKey, upstream.URL)).
		WithStorage(newStorage(t)).
		WithLogger(logger).
		Build()
	if err == nil {
		t.Fatal("Build() in proxy mode succeeded, want metadata discovery startup error")
	}
	if !strings.Contains(err.Error(), "failed to discover OAuth2 server metadata") {
		t.Fatalf("Build() error = %v, want discovery failure", err)
	}
}

func TestBuilder_HybridJWKSWarnsWhenStartupProbeFails(t *testing.T) {
	newStorage := func(t *testing.T) Storage {
		t.Helper()
		return storagefake.New()
	}

	newConfig := func(jweKey string, upstreamURL string) *ports.Config {
		return &ports.Config{
			Log: ports.LogConfig{Level: ports.LogLevelInfo, Format: ports.LogFormatText},
			Server: ports.ServerConfig{
				EndUser: ports.ServerInstanceConfig{
					Port: 8000, Bind: "::1", PublicURL: "http://localhost:8000",
					Authentication: ports.AuthenticationConfig{
						Preauth: ports.PreauthConfig{PrincipalHeaderName: "X-Remote-User"},
					},
				},
				Admin: ports.ServerInstanceConfig{
					Port: 14000, Bind: "::1", PublicURL: "http://localhost:14000",
					Authentication: ports.AuthenticationConfig{
						Preauth: ports.PreauthConfig{PrincipalHeaderName: "X-Remote-User"},
					},
				},
				Shutdown: ports.ShutdownConfig{Timeout: 5 * time.Second},
			},
			Storage:          testStorageConfig(),
			ThirdPartyOAuth2: ports.ThirdPartyOAuth2Config{JWESigningKey: jweKey},
			Encryption:       ports.EncryptionConfig{Memory: &ports.MemoryConfig{RawKey: testutil.TestKEKBase64}},
			Security:         ports.SecurityConfig{SkipThirdpartyHTTPSValidation: true},
			OAuth2AuthServer: ports.OAuth2AuthServerConfig{
				Mode: "hybrid",
				Proxy: ports.ProxyModeConfig{
					UpstreamIssuerURI:         upstreamURL,
					UpstreamAuthorizeEndpoint: upstreamURL + "/authorize",
					UpstreamTokenEndpoint:     upstreamURL + "/token",
					UpstreamTimeout:           time.Second,
					UpstreamJWKSMinRefresh:    time.Second,
					UpstreamJWKSMaxRefresh:    time.Second,
				},
				Local: ports.LocalModeConfig{TokenTTL: time.Hour},
			},
		}
	}

	jweKey := base64.StdEncoding.EncodeToString([]byte("0123456789abcdef0123456789abcdef"))
	var logs bytes.Buffer
	logger := slog.New(slog.NewTextHandler(&logs, &slog.HandlerOptions{Level: slog.LevelWarn}))

	upstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		switch r.URL.Path {
		case "/.well-known/oauth-authorization-server":
			baseURL := "http://" + r.Host
			_ = json.NewEncoder(w).Encode(map[string]string{
				"issuer":                 baseURL,
				"authorization_endpoint": baseURL + "/authorize",
				"token_endpoint":         baseURL + "/token",
				"jwks_uri":               baseURL + "/.well-known/jwks.json",
			})
		case "/.well-known/jwks.json":
			w.WriteHeader(http.StatusInternalServerError)
		default:
			http.NotFound(w, r)
		}
	}))
	defer upstream.Close()

	app, err := NewBuilder().
		WithConfig(newConfig(jweKey, upstream.URL)).
		WithStorage(newStorage(t)).
		WithLogger(logger).
		Build()
	if err != nil {
		t.Fatalf("Build() in hybrid mode failed: %v", err)
	}
	if app == nil {
		t.Fatal("expected non-nil app")
	}
	defer func() {
		shutdownCtx, shutdownCancel := context.WithTimeout(context.Background(), 5*time.Second)
		defer shutdownCancel()
		_ = app.Shutdown(shutdownCtx)
	}()

	if !strings.Contains(logs.String(), "startup upstream jwks probe failed") {
		t.Fatalf("expected startup JWKS probe warning, got logs: %s", logs.String())
	}
}

func TestBuilder_ShutdownStopsUpstreamJWKSAdapterWorkers(t *testing.T) {
	newStorage := func(t *testing.T) Storage {
		t.Helper()
		return storagefake.New()
	}

	newConfig := func(jweKey string, mode string, upstreamURL string) *ports.Config {
		cfg := &ports.Config{
			Log: ports.LogConfig{Level: ports.LogLevelInfo, Format: ports.LogFormatText},
			Server: ports.ServerConfig{
				EndUser: ports.ServerInstanceConfig{
					Port: 8000, Bind: "::1", PublicURL: "http://localhost:8000",
					Authentication: ports.AuthenticationConfig{
						Preauth: ports.PreauthConfig{PrincipalHeaderName: "X-Remote-User"},
					},
				},
				Admin: ports.ServerInstanceConfig{
					Port: 14000, Bind: "::1", PublicURL: "http://localhost:14000",
					Authentication: ports.AuthenticationConfig{
						Preauth: ports.PreauthConfig{PrincipalHeaderName: "X-Remote-User"},
					},
				},
				Shutdown: ports.ShutdownConfig{Timeout: 5 * time.Second},
			},
			Storage:          testStorageConfig(),
			ThirdPartyOAuth2: ports.ThirdPartyOAuth2Config{JWESigningKey: jweKey},
			Encryption:       ports.EncryptionConfig{Memory: &ports.MemoryConfig{RawKey: testutil.TestKEKBase64}},
			Security:         ports.SecurityConfig{SkipThirdpartyHTTPSValidation: true},
		}

		switch mode {
		case "proxy":
			cfg.OAuth2AuthServer = ports.OAuth2AuthServerConfig{
				Mode: "proxy",
				Proxy: ports.ProxyModeConfig{
					UpstreamIssuerURI:         upstreamURL,
					UpstreamAuthorizeEndpoint: upstreamURL + "/authorize",
					UpstreamTokenEndpoint:     upstreamURL + "/token",
					UpstreamTimeout:           time.Second,
				},
			}
		case "hybrid":
			cfg.OAuth2AuthServer = ports.OAuth2AuthServerConfig{
				Mode: "hybrid",
				Proxy: ports.ProxyModeConfig{
					UpstreamIssuerURI:         upstreamURL,
					UpstreamAuthorizeEndpoint: upstreamURL + "/authorize",
					UpstreamTokenEndpoint:     upstreamURL + "/token",
					UpstreamTimeout:           time.Second,
				},
				Local: ports.LocalModeConfig{TokenTTL: time.Hour},
			}
		default:
			t.Fatalf("unsupported mode %q", mode)
		}

		return cfg
	}

	newUpstream := func(t *testing.T) *httptest.Server {
		t.Helper()
		return httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			w.Header().Set("Content-Type", "application/json")
			switch r.URL.Path {
			case "/.well-known/oauth-authorization-server":
				baseURL := "http://" + r.Host
				_ = json.NewEncoder(w).Encode(map[string]string{
					"issuer":                 baseURL,
					"authorization_endpoint": baseURL + "/authorize",
					"token_endpoint":         baseURL + "/token",
					"jwks_uri":               baseURL + "/.well-known/jwks.json",
				})
			case "/.well-known/jwks.json":
				_ = json.NewEncoder(w).Encode(map[string]any{"keys": []any{}})
			default:
				http.NotFound(w, r)
			}
		}))
	}

	jweKey := base64.StdEncoding.EncodeToString([]byte("0123456789abcdef0123456789abcdef"))
	logger := slog.New(slog.NewTextHandler(os.Stdout, &slog.HandlerOptions{Level: slog.LevelError}))

	for _, mode := range []string{"proxy", "hybrid"} {
		t.Run(mode, func(t *testing.T) {
			upstream := newUpstream(t)
			defer upstream.Close()

			baseline := countHTTPRCGoroutines(t)

			app, err := NewBuilder().
				WithConfig(newConfig(jweKey, mode, upstream.URL)).
				WithStorage(newStorage(t)).
				WithLogger(logger).
				Build()
			if err != nil {
				t.Fatalf("Build() in %s mode failed: %v", mode, err)
			}
			if app.Shutdown == nil {
				t.Fatalf("Build() in %s mode returned nil Shutdown", mode)
			}

			waitForHTTPRCGoroutineCount(t,
				func(count int) bool { return count > baseline },
				"expected upstream JWKS adapter workers to start")

			shutdownCtx, shutdownCancel := context.WithTimeout(context.Background(), 5*time.Second)
			defer shutdownCancel()
			if err := app.Shutdown(shutdownCtx); err != nil {
				t.Fatalf("Shutdown() in %s mode failed: %v", mode, err)
			}

			waitForHTTPRCGoroutineCount(t,
				func(count int) bool { return count <= baseline },
				"expected upstream JWKS adapter workers to stop after shutdown")
		})
	}
}

func TestBuilderJWTPreauthClosesBothJWKSWorkers(t *testing.T) {
	newJWKS := func() (*httptest.Server, *atomic.Int32) {
		fetches := &atomic.Int32{}
		server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
			fetches.Add(1)
			w.Header().Set("Content-Type", "application/json")
			_, _ = io.WriteString(w, `{"keys":[]}`)
		}))
		t.Cleanup(server.Close)
		return server, fetches
	}
	enduserJWKS, enduserFetches := newJWKS()
	adminJWKS, adminFetches := newJWKS()
	config := &ports.Config{
		Server: ports.ServerConfig{
			EndUser: ports.ServerInstanceConfig{
				PublicURL: "http://localhost:8000",
				Authentication: ports.AuthenticationConfig{JWT: &ports.JWTConfig{
					HeaderName: "Authorization", Verification: "jwks", JWKSURI: enduserJWKS.URL,
					ClaimExtraction: ports.JWTClaimExtractionConfig{PrincipalExpression: "claims.sub"},
				}},
			},
			Admin: ports.ServerInstanceConfig{
				PublicURL: "http://localhost:14000",
				Authentication: ports.AuthenticationConfig{JWT: &ports.JWTConfig{
					HeaderName: "X-Userinfo", Verification: "jwks", JWKSURI: adminJWKS.URL,
					ClaimExtraction: ports.JWTClaimExtractionConfig{PrincipalExpression: "claims.principal"},
				}},
			},
		},
		Storage:          testStorageConfig(),
		ThirdPartyOAuth2: ports.ThirdPartyOAuth2Config{JWESigningKey: base64.StdEncoding.EncodeToString([]byte("0123456789abcdef0123456789abcdef"))},
		Encryption:       ports.EncryptionConfig{Memory: &ports.MemoryConfig{RawKey: testutil.TestKEKBase64}},
		OAuth2AuthServer: ports.OAuth2AuthServerConfig{
			Mode: "local", Local: ports.LocalModeConfig{TokenTTL: time.Hour},
		},
	}
	adapter := storagefake.New()
	t.Cleanup(func() { require.NoError(t, adapter.Close(context.Background())) })

	baseline := countHTTPRCGoroutines(t)
	built, err := NewBuilder().WithConfig(config).WithStorage(adapter).
		WithLogger(slog.New(slog.DiscardHandler)).Build()
	require.NoError(t, err)
	t.Cleanup(func() {
		if built != nil {
			require.NoError(t, built.Shutdown(context.Background()))
		}
	})
	require.Positive(t, enduserFetches.Load())
	require.Positive(t, adminFetches.Load())
	waitForHTTPRCGoroutineCount(t,
		func(count int) bool { return count >= baseline+2 },
		"expected a JWKS refresh worker for each server")

	require.NoError(t, built.Shutdown(context.Background()))
	built = nil
	waitForHTTPRCGoroutineCount(t,
		func(count int) bool { return count <= baseline },
		"expected both JWT JWKS refresh workers to stop after shutdown")
}

func TestBuilder_LocalModeSigningKeyReadiness(t *testing.T) {
	newConfig := func(jweKey string) *ports.Config {
		return &ports.Config{
			Log: ports.LogConfig{Level: ports.LogLevelInfo, Format: ports.LogFormatText},
			Server: ports.ServerConfig{
				EndUser: ports.ServerInstanceConfig{
					Port: 8000, Bind: "::1", PublicURL: "http://localhost:8000",
					Authentication: ports.AuthenticationConfig{
						Preauth: ports.PreauthConfig{PrincipalHeaderName: "X-Remote-User"},
					},
				},
				Admin: ports.ServerInstanceConfig{
					Port: 14000, Bind: "::1", PublicURL: "http://localhost:14000",
					Authentication: ports.AuthenticationConfig{
						Preauth: ports.PreauthConfig{PrincipalHeaderName: "X-Remote-User"},
					},
				},
				Shutdown: ports.ShutdownConfig{Timeout: 5 * time.Second},
			},
			Storage:          testStorageConfig(),
			ThirdPartyOAuth2: ports.ThirdPartyOAuth2Config{JWESigningKey: jweKey},
			Encryption:       ports.EncryptionConfig{Memory: &ports.MemoryConfig{RawKey: testutil.TestKEKBase64}},
			OAuth2AuthServer: ports.OAuth2AuthServerConfig{
				Mode:  "local",
				Local: ports.LocalModeConfig{TokenTTL: time.Hour},
			},
		}
	}

	newStorage := func(t *testing.T) Storage {
		t.Helper()
		return storagefake.New()
	}

	jweKey := base64.StdEncoding.EncodeToString([]byte("0123456789abcdef0123456789abcdef"))

	t.Run("auto-generates an initial signing key when none exist", func(t *testing.T) {
		adapter := newStorage(t)

		var logBuf bytes.Buffer
		logger := slog.New(slog.NewTextHandler(&logBuf, &slog.HandlerOptions{Level: slog.LevelInfo}))

		app, err := NewBuilder().WithConfig(newConfig(jweKey)).WithStorage(adapter).WithLogger(logger).Build()
		if err != nil {
			t.Fatalf("Build() failed: %v", err)
		}
		if app == nil {
			t.Fatal("expected non-nil app")
		}
		t.Cleanup(func() { assert.NoError(t, app.Shutdown(context.Background())) })

		count, err := adapter.SigningKeys().CountActiveInDomain(context.Background(), domstorage.KeyDomainTokenSigning)
		if err != nil {
			t.Fatalf("CountActive() failed: %v", err)
		}
		if count != 1 {
			t.Fatalf("expected one auto-generated signing key, got %d", count)
		}

		current, err := adapter.SigningKeys().GetCurrentInDomain(context.Background(), domstorage.KeyDomainTokenSigning)
		if err != nil {
			t.Fatalf("GetCurrent() failed: %v", err)
		}
		if current.ActivatesAt.After(time.Now().Add(time.Second)) {
			t.Fatalf("expected auto-generated signing key to be immediately active, activates_at=%s", current.ActivatesAt)
		}
		if !strings.Contains(logBuf.String(), "auto-generated initial signing key") {
			t.Fatalf("expected auto-generation log entry, got: %s", logBuf.String())
		}
	})

	t.Run("uses the local signing-key bootstrap timeout for both startup contexts", func(t *testing.T) {
		adapter := newStorage(t)

		originalNewSigningKeyStartupContext := newSigningKeyStartupContext
		t.Cleanup(func() {
			newSigningKeyStartupContext = originalNewSigningKeyStartupContext
		})

		calls := 0
		var requestedTimeouts []time.Duration
		newSigningKeyStartupContext = func(timeout time.Duration) (context.Context, context.CancelFunc) {
			calls++
			requestedTimeouts = append(requestedTimeouts, timeout)
			return context.WithCancel(context.Background())
		}

		cfg := newConfig(jweKey)
		cfg.OAuth2AuthServer.Local.SigningKeys.BootstrapTimeout = 12 * time.Second

		var logBuf bytes.Buffer
		logger := slog.New(slog.NewTextHandler(&logBuf, &slog.HandlerOptions{Level: slog.LevelInfo}))

		app, err := NewBuilder().WithConfig(cfg).WithStorage(adapter).WithLogger(logger).Build()
		require.NoError(t, err)
		require.NotNil(t, app)
		t.Cleanup(func() { assert.NoError(t, app.Shutdown(context.Background())) })
		assert.Equal(t, 2, calls)
		require.Len(t, requestedTimeouts, 2)
		assert.Equal(t, cfg.OAuth2AuthServer.Local.SigningKeys.BootstrapTimeout, requestedTimeouts[0])
		assert.Equal(t, cfg.OAuth2AuthServer.Local.SigningKeys.BootstrapTimeout, requestedTimeouts[1])
	})

	t.Run("propagates EnsureInitialKey failure from bootstrap", func(t *testing.T) {
		adapter := newStorage(t)

		originalNewSigningKeyStartupContext := newSigningKeyStartupContext
		t.Cleanup(func() {
			newSigningKeyStartupContext = originalNewSigningKeyStartupContext
		})

		newSigningKeyStartupContext = func(time.Duration) (context.Context, context.CancelFunc) {
			ctx, cancel := context.WithCancel(context.Background())
			cancel()
			return ctx, func() {}
		}

		_, err := NewBuilder().WithConfig(newConfig(jweKey)).WithStorage(adapter).WithLogger(slog.New(slog.NewTextHandler(&bytes.Buffer{}, nil))).Build()
		require.Error(t, err)
		require.ErrorContains(t, err, "failed to ensure initial signing key")
		assert.ErrorIs(t, err, context.Canceled)
	})

	t.Run("warns when only a grace-period key exists", func(t *testing.T) {
		adapter := newStorage(t)
		err := adapter.SigningKeys().Create(context.Background(), &domstorage.SigningKey{
			ID:                  id.NewSigningKeyID(),
			KID:                 id.NewKeyID("550e8400-e29b-41d4-a716-446655440000"),
			KeyDomain:           domstorage.KeyDomainTokenSigning,
			Algorithm:           "ES256",
			PrivateKeyEncrypted: []byte("ciphertext"),
			IsCurrent:           true,
			ActivatesAt:         time.Now().Add(time.Hour),
			CreatedAt:           time.Now().UTC(),
		})
		if err != nil {
			t.Fatalf("seed signing key: %v", err)
		}

		var logBuf bytes.Buffer
		logger := slog.New(slog.NewJSONHandler(&logBuf, &slog.HandlerOptions{Level: slog.LevelWarn}))

		app, err := NewBuilder().WithConfig(newConfig(jweKey)).WithStorage(adapter).WithLogger(logger).Build()
		if err != nil {
			t.Fatalf("Build() failed: %v", err)
		}
		if app == nil {
			t.Fatal("expected non-nil app")
		}
		t.Cleanup(func() { assert.NoError(t, app.Shutdown(context.Background())) })
		assert.Contains(t, logBuf.String(), `"level":"WARN"`)
		assert.Contains(t, logBuf.String(), "no currently-active signing key available")
		assert.Contains(t, logBuf.String(), "local token issuance is unavailable")
	})
}

func TestBuilder_HybridModeSigningKeyReadiness(t *testing.T) {
	newConfig := func(jweKey string, upstreamURL string) *ports.Config {
		return &ports.Config{
			Log: ports.LogConfig{Level: ports.LogLevelInfo, Format: ports.LogFormatText},
			Server: ports.ServerConfig{
				EndUser: ports.ServerInstanceConfig{
					Port: 8000, Bind: "::1", PublicURL: "http://localhost:8000",
					Authentication: ports.AuthenticationConfig{
						Preauth: ports.PreauthConfig{PrincipalHeaderName: "X-Remote-User"},
					},
				},
				Admin: ports.ServerInstanceConfig{
					Port: 14000, Bind: "::1", PublicURL: "http://localhost:14000",
					Authentication: ports.AuthenticationConfig{
						Preauth: ports.PreauthConfig{PrincipalHeaderName: "X-Remote-User"},
					},
				},
				Shutdown: ports.ShutdownConfig{Timeout: 5 * time.Second},
			},
			Storage:          testStorageConfig(),
			ThirdPartyOAuth2: ports.ThirdPartyOAuth2Config{JWESigningKey: jweKey},
			Encryption:       ports.EncryptionConfig{Memory: &ports.MemoryConfig{RawKey: testutil.TestKEKBase64}},
			Security:         ports.SecurityConfig{SkipThirdpartyHTTPSValidation: true},
			OAuth2AuthServer: ports.OAuth2AuthServerConfig{
				Mode: "hybrid",
				Proxy: ports.ProxyModeConfig{
					UpstreamIssuerURI:         upstreamURL,
					UpstreamAuthorizeEndpoint: upstreamURL + "/authorize",
					UpstreamTokenEndpoint:     upstreamURL + "/token",
				},
				Local: ports.LocalModeConfig{TokenTTL: time.Hour},
			},
		}
	}

	newStorage := func(t *testing.T) Storage {
		t.Helper()
		return storagefake.New()
	}

	jweKey := base64.StdEncoding.EncodeToString([]byte("0123456789abcdef0123456789abcdef"))

	t.Run("auto-generates an initial signing key when none exist", func(t *testing.T) {
		adapter := newStorage(t)
		upstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			w.Header().Set("Content-Type", "application/json")
			switch r.URL.Path {
			case "/.well-known/oauth-authorization-server":
				baseURL := "http://" + r.Host
				_ = json.NewEncoder(w).Encode(map[string]string{
					"issuer":                 baseURL,
					"authorization_endpoint": baseURL + "/authorize",
					"token_endpoint":         baseURL + "/token",
					"jwks_uri":               baseURL + "/.well-known/jwks.json",
				})
			case "/.well-known/jwks.json":
				_ = json.NewEncoder(w).Encode(map[string]any{"keys": []any{}})
			default:
				http.NotFound(w, r)
			}
		}))
		defer upstream.Close()

		var logBuf bytes.Buffer
		logger := slog.New(slog.NewTextHandler(&logBuf, &slog.HandlerOptions{Level: slog.LevelInfo}))

		app, err := NewBuilder().WithConfig(newConfig(jweKey, upstream.URL)).WithStorage(adapter).WithLogger(logger).Build()
		if err != nil {
			t.Fatalf("Build() failed: %v", err)
		}
		if app == nil {
			t.Fatal("expected non-nil app")
		}
		defer func() {
			shutdownCtx, shutdownCancel := context.WithTimeout(context.Background(), 5*time.Second)
			defer shutdownCancel()
			_ = app.Shutdown(shutdownCtx)
		}()

		count, err := adapter.SigningKeys().CountActiveInDomain(context.Background(), domstorage.KeyDomainTokenSigning)
		if err != nil {
			t.Fatalf("CountActive() failed: %v", err)
		}
		if count != 1 {
			t.Fatalf("expected one auto-generated signing key, got %d", count)
		}

		current, err := adapter.SigningKeys().GetCurrentInDomain(context.Background(), domstorage.KeyDomainTokenSigning)
		if err != nil {
			t.Fatalf("GetCurrent() failed: %v", err)
		}
		if current.ActivatesAt.After(time.Now().Add(time.Second)) {
			t.Fatalf("expected auto-generated signing key to be immediately active, activates_at=%s", current.ActivatesAt)
		}
		if !strings.Contains(logBuf.String(), "auto-generated initial signing key") {
			t.Fatalf("expected auto-generation log entry, got: %s", logBuf.String())
		}
	})
}

func TestBuilder_MissingOAuth2AuthServerConfig(t *testing.T) {
	logger := slog.New(slog.NewTextHandler(os.Stdout, &slog.HandlerOptions{Level: slog.LevelInfo}))

	adapter := storagefake.New()

	jweKey := base64.StdEncoding.EncodeToString([]byte("0123456789abcdef0123456789abcdef"))
	cfg := &ports.Config{
		Log: ports.LogConfig{Level: ports.LogLevelInfo, Format: ports.LogFormatText},
		Server: ports.ServerConfig{
			EndUser: ports.ServerInstanceConfig{
				Port: 8000, Bind: "::1", PublicURL: "http://localhost:8000",
				Authentication: ports.AuthenticationConfig{
					Preauth: ports.PreauthConfig{PrincipalHeaderName: "X-Remote-User"},
				},
			},
			Admin: ports.ServerInstanceConfig{
				Port: 14000, Bind: "::1", PublicURL: "http://localhost:14000",
				Authentication: ports.AuthenticationConfig{
					Preauth: ports.PreauthConfig{PrincipalHeaderName: "X-Remote-User"},
				},
			},
			Shutdown: ports.ShutdownConfig{Timeout: 5 * time.Second},
		},
		Storage:          testStorageConfig(),
		ThirdPartyOAuth2: ports.ThirdPartyOAuth2Config{JWESigningKey: jweKey},
		Encryption:       ports.EncryptionConfig{Memory: &ports.MemoryConfig{RawKey: testutil.TestKEKBase64}},
		// OAuth2AuthServer intentionally absent — must cause startup failure
	}

	_, err := NewBuilder().WithConfig(cfg).WithStorage(adapter).WithLogger(logger).Build()
	if err == nil {
		t.Fatal("Build() with absent OAuth2AuthServerConfig must fail")
	}
	if !strings.Contains(err.Error(), "mode") {
		t.Errorf("expected error to mention 'mode', got: %v", err)
	}
}

// TestBuilder_SharedUpstreamJWKSAdapter verifies that when both token exchange and
// JWKS publishing are enabled in proxy mode, the builder performs upstream JWKS URI
// discovery exactly once and creates a single shared adapter — not separate instances
// with independent refresh cycles.
func TestBuilder_SharedUpstreamJWKSAdapter(t *testing.T) {
	jweKey := base64.StdEncoding.EncodeToString([]byte("0123456789abcdef0123456789abcdef"))

	var discoveryCount atomic.Int32
	var jwksFetchCount atomic.Int32

	upstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		switch r.URL.Path {
		case "/.well-known/oauth-authorization-server":
			discoveryCount.Add(1)
			baseURL := "http://" + r.Host
			_ = json.NewEncoder(w).Encode(map[string]string{
				"issuer":                 baseURL,
				"authorization_endpoint": baseURL + "/authorize",
				"token_endpoint":         baseURL + "/token",
				"jwks_uri":               baseURL + "/.well-known/jwks.json",
			})
		case "/.well-known/jwks.json":
			jwksFetchCount.Add(1)
			_ = json.NewEncoder(w).Encode(map[string]any{"keys": []any{}})
		default:
			http.NotFound(w, r)
		}
	}))
	defer upstream.Close()

	// Override the domain storage HTTP client so discovery calls use our test server.
	origClient := http.DefaultClient
	domstorage.SetHTTPClientForTesting(upstream.Client())
	defer domstorage.SetHTTPClientForTesting(origClient)

	newStorage := func(t *testing.T) Storage {
		t.Helper()
		return storagefake.New()
	}

	cfg := &ports.Config{
		Log: ports.LogConfig{Level: ports.LogLevelInfo, Format: ports.LogFormatText},
		Server: ports.ServerConfig{
			EndUser: ports.ServerInstanceConfig{
				Port: 8000, Bind: "::1", PublicURL: "http://localhost:8000",
				Authentication: ports.AuthenticationConfig{
					Preauth: ports.PreauthConfig{PrincipalHeaderName: "X-Remote-User"},
				},
			},
			Admin: ports.ServerInstanceConfig{
				Port: 14000, Bind: "::1", PublicURL: "http://localhost:14000",
				Authentication: ports.AuthenticationConfig{
					Preauth: ports.PreauthConfig{PrincipalHeaderName: "X-Remote-User"},
				},
			},
			Shutdown: ports.ShutdownConfig{Timeout: 5 * time.Second},
		},
		Storage:          testStorageConfig(),
		ThirdPartyOAuth2: ports.ThirdPartyOAuth2Config{JWESigningKey: jweKey},
		Encryption:       ports.EncryptionConfig{Memory: &ports.MemoryConfig{RawKey: testutil.TestKEKBase64}},
		Security:         ports.SecurityConfig{SkipThirdpartyHTTPSValidation: true},
		OAuth2AuthServer: ports.OAuth2AuthServerConfig{
			Mode: "proxy",
			Proxy: ports.ProxyModeConfig{
				UpstreamIssuerURI:         upstream.URL,
				UpstreamAuthorizeEndpoint: upstream.URL + "/authorize",
				UpstreamTokenEndpoint:     upstream.URL + "/token",
				UpstreamTimeout:           5 * time.Second,
			},
			MultiAgentClient: ports.MultiAgentClientConfig{
				Enabled:          true,
				AgentIDParamName: "x_agent_id",
				AgentIDClaimName: "agent_id",
			},
		},
		TokenExchange: ports.TokenExchangeConfig{
			ClaimExtraction: ports.ClaimExtractionConfig{
				PrincipalExpression: "subject_token.sub",
				AgentIDExpression:   "subject_token.agent_id",
			},
			Authorization: ports.AuthorizationConfig{
				Type: "cel",
				CEL: ports.CELAuthorizationConfig{
					Expression:        "true",
					EvaluationTimeout: 100 * time.Millisecond,
				},
			},
		},
	}

	logger := slog.New(slog.NewTextHandler(os.Stdout, &slog.HandlerOptions{Level: slog.LevelError}))

	app, err := NewBuilder().
		WithConfig(cfg).
		WithStorage(newStorage(t)).
		WithLogger(logger).
		Build()
	if err != nil {
		t.Fatalf("Build() failed: %v", err)
	}
	defer func() { _ = app.Shutdown(context.Background()) }()

	// With token exchange + multi-agent + JWKS publishing all active,
	// discovery should happen exactly once (shared adapter).
	got := discoveryCount.Load()
	if got != 1 {
		t.Errorf("upstream discovery calls = %d, want 1 (shared adapter)", got)
	}

	// JWKS fetch should come from a single httprc controller (one adapter).
	// At build time the adapter may or may not have completed its first fetch,
	// but there should be at most 1 outstanding fetch (not 3 from separate adapters).
	if fetches := jwksFetchCount.Load(); fetches > 1 {
		t.Errorf("initial JWKS fetches = %d, want at most 1 (single shared adapter)", fetches)
	}
}

func TestModeStrategyFor_PanicsOnUnknownMode(t *testing.T) {
	defer func() {
		if r := recover(); r == nil {
			t.Error("expected modeStrategyFor to panic on unknown mode, but it did not")
		}
	}()
	modeStrategyFor("bogus")
}

func TestProxyOAuth2ConfigUpstreamTimeout(t *testing.T) {
	tests := []struct {
		configured time.Duration
		want       time.Duration
	}{
		{0, 30 * time.Second},                            // zero → application default
		{500 * time.Millisecond, 500 * time.Millisecond}, // sub-second timeout
		{5 * time.Second, 5 * time.Second},               // explicit proxy config
		{60 * time.Second, 60 * time.Second},             // custom timeout
	}
	for _, tt := range tests {
		cfg := ports.OAuth2AuthServerConfig{
			Mode: "proxy",
			Proxy: ports.ProxyModeConfig{
				UpstreamIssuerURI:         "https://issuer.example.com",
				UpstreamAuthorizeEndpoint: "https://issuer.example.com/authorize",
				UpstreamTokenEndpoint:     "https://issuer.example.com/token",
				UpstreamTimeout:           tt.configured,
			},
		}
		resolved, err := cfg.Resolve()
		if err != nil {
			t.Fatalf("Resolve() error = %v", err)
		}
		p := resolved.(*ports.ProxyOAuth2Config)
		if p.UpstreamTimeout != tt.want {
			t.Errorf("UpstreamTimeout with configured=%v = %v, want %v", tt.configured, p.UpstreamTimeout, tt.want)
		}
	}
}

// TestBuilder_CIMDKeyStartupReadiness checks key bootstrap and hosted identity
// validation for persisted CIMD services in each OAuth server mode.
func TestBuilder_CIMDKeyStartupReadiness(t *testing.T) {
	const cimdAuthMethod = model.TokenEndpointAuthMethodPrivateKeyJWT

	type modeCase struct {
		name string
		mode string
	}
	modes := []modeCase{
		{name: "proxy", mode: "proxy"},
		{name: "local", mode: "local"},
		{name: "hybrid", mode: "hybrid"},
	}

	newConfig := func(mode string) *ports.Config {
		cfg := &ports.Config{
			Log: ports.LogConfig{Level: ports.LogLevelInfo, Format: ports.LogFormatText},
			Server: ports.ServerConfig{
				EndUser: ports.ServerInstanceConfig{
					Port: 8000, Bind: "::1", PublicURL: "https://broker.example.com",
					Authentication: ports.AuthenticationConfig{
						Preauth: ports.PreauthConfig{PrincipalHeaderName: "X-Remote-User"},
					},
				},
				Admin: ports.ServerInstanceConfig{
					Port: 14000, Bind: "::1", PublicURL: "https://broker.example.com",
					Authentication: ports.AuthenticationConfig{
						Preauth: ports.PreauthConfig{PrincipalHeaderName: "X-Remote-User"},
					},
				},
				Shutdown: ports.ShutdownConfig{Timeout: 5 * time.Second},
			},
			Storage: testStorageConfig(),
			ThirdPartyOAuth2: ports.ThirdPartyOAuth2Config{
				JWESigningKey: base64.StdEncoding.EncodeToString([]byte("0123456789abcdef0123456789abcdef")),
			},
			Encryption: ports.EncryptionConfig{Memory: &ports.MemoryConfig{RawKey: testutil.TestKEKBase64}},
			OAuth2AuthServer: ports.OAuth2AuthServerConfig{
				Mode: servermode.Mode(mode),
			},
		}

		switch mode {
		case "proxy":
			cfg.OAuth2AuthServer.Proxy = ports.ProxyModeConfig{
				UpstreamIssuerURI:         "https://issuer.example.com",
				UpstreamAuthorizeEndpoint: "https://issuer.example.com/authorize",
				UpstreamTokenEndpoint:     "https://issuer.example.com/token",
			}
		case "local":
			cfg.OAuth2AuthServer.Local = ports.LocalModeConfig{TokenTTL: time.Hour}
		case "hybrid":
			cfg.OAuth2AuthServer.Proxy = ports.ProxyModeConfig{
				UpstreamIssuerURI:         "https://issuer.example.com",
				UpstreamAuthorizeEndpoint: "https://issuer.example.com/authorize",
				UpstreamTokenEndpoint:     "https://issuer.example.com/token",
			}
			cfg.OAuth2AuthServer.Local = ports.LocalModeConfig{TokenTTL: time.Hour}
		default:
			t.Fatalf("unsupported test mode %q", mode)
		}

		return cfg
	}

	newStorage := func(t *testing.T) Storage {
		t.Helper()
		return storagefake.New()
	}

	build := func(t *testing.T, mode string, adapter Storage, publicURL string) (*App, error) {
		t.Helper()
		cfg := newConfig(mode)
		cfg.Server.EndUser.PublicURL = publicURL
		builder := NewBuilder().
			WithConfig(cfg).
			WithStorage(adapter).
			WithLogger(slog.New(slog.NewTextHandler(&bytes.Buffer{}, &slog.HandlerOptions{Level: slog.LevelError})))
		if mode != "local" {
			builder.WithJWKSPublisher(&mockJWKSPublisher{})
		}
		app, err := builder.Build()
		if app != nil && app.Shutdown != nil {
			t.Cleanup(func() {
				shutdownCtx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
				defer cancel()
				_ = app.Shutdown(shutdownCtx)
			})
		}
		return app, err
	}

	countCIMDKeys := func(t *testing.T, adapter Storage) int {
		t.Helper()
		count, err := adapter.SigningKeys().CountActiveInDomain(context.Background(), domstorage.KeyDomainCIMDClientAuthentication)
		require.NoError(t, err)
		return count
	}

	persistCIMDService := func(t *testing.T, adapter Storage, method model.TokenEndpointAuthMethod) id.ServiceID {
		t.Helper()
		serviceID := id.NewServiceID()
		service := &model.ThirdpartyOAuth2ProviderEntity{
			ID:                      serviceID,
			DisplayName:             "CIMD upstream",
			ClientID:                id.ClientID("https://broker.example.com/.well-known/oauth-client/" + serviceID.String()),
			Secret:                  model.NewAbsentSecret(),
			TokenEndpointAuthMethod: method,
			ClientRegistration:      model.ClientRegistrationCIMD,
			IssuerURI:               "https://issuer.example.com",
		}
		require.NoError(t, adapter.Services().Create(context.Background(), service))
		return serviceID
	}

	for _, mode := range modes {
		t.Run(mode.name+" starts without a CIMD key when no CIMD service is persisted", func(t *testing.T) {
			adapter := newStorage(t)

			app, err := build(t, mode.mode, adapter, "https://broker.example.com")
			require.NoError(t, err)
			require.NotNil(t, app)
			assert.Zero(t, countCIMDKeys(t, adapter))
			assert.NotNil(t, app.CIMDKeyService)
			assert.NotNil(t, app.CIMDKeyReadiness)
			if app.CIMDKeyReadiness != nil {
				assert.ErrorIs(t, app.CIMDKeyReadiness.RequireUsablePublishedKey(context.Background()), ports.ErrCIMDPublicKeyUnavailable)
			}
		})

		t.Run(mode.name+" starts with only CIMD public services and no CIMD key", func(t *testing.T) {
			adapter := newStorage(t)
			serviceID := persistCIMDService(t, adapter, model.TokenEndpointAuthMethodNone)
			app, err := build(t, mode.mode, adapter, "https://broker.example.com")
			require.NoError(t, err)
			require.NotNil(t, app)
			assert.Zero(t, countCIMDKeys(t, adapter))
			require.NotNil(t, app.CIMDKeyReadiness)
			require.ErrorIs(t, app.CIMDKeyReadiness.RequireUsablePublishedKey(context.Background()), ports.ErrCIMDPublicKeyUnavailable)
			require.NotNil(t, app.CIMDMetadataProvider)
			metadata, err := app.CIMDMetadataProvider.Metadata(context.Background(), serviceID)
			require.NoError(t, err)
			assert.Equal(t, "https://broker.example.com/.well-known/oauth-client/"+serviceID.String(), metadata.ClientID)
			assert.Equal(t, "none", metadata.TokenEndpointAuthMethod)
			assert.Zero(t, countCIMDKeys(t, adapter))
		})

		t.Run(mode.name+" rejects a mismatched CIMD public identity without creating a key", func(t *testing.T) {
			adapter := newStorage(t)
			serviceID := persistCIMDService(t, adapter, model.TokenEndpointAuthMethodNone)
			_, err := build(t, mode.mode, adapter, "https://broker.changed.example")
			require.ErrorContains(t, err, "server.enduser.public_url")
			persisted, getErr := adapter.Services().Get(context.Background(), serviceID)
			require.NoError(t, getErr)
			assert.Equal(t, id.ClientID("https://broker.example.com/.well-known/oauth-client/"+serviceID.String()), persisted.ClientID)
			assert.Zero(t, countCIMDKeys(t, adapter))
		})

		t.Run(mode.name+" bootstraps a persisted CIMD service with an immediately usable published key", func(t *testing.T) {
			adapter := newStorage(t)
			persistCIMDService(t, adapter, cimdAuthMethod)

			app, err := build(t, mode.mode, adapter, "https://broker.example.com")
			require.NoError(t, err)
			require.NotNil(t, app)
			require.NotNil(t, app.CIMDKeyService)
			require.NotNil(t, app.CIMDKeyReadiness)
			assert.Equal(t, 1, countCIMDKeys(t, adapter))

			key, err := adapter.SigningKeys().GetCurrentInDomain(context.Background(), domstorage.KeyDomainCIMDClientAuthentication)
			require.NoError(t, err)
			assert.False(t, key.ActivatesAt.After(time.Now()), "the first CIMD key must be usable immediately")
			require.NoError(t, app.CIMDKeyReadiness.RequireUsablePublishedKey(context.Background()))

			publicKeys, err := app.CIMDKeyService.PublicJWKSet(context.Background())
			require.NoError(t, err)
			assert.Equal(t, 1, publicKeys.Len())
		})

		t.Run(mode.name+" fails closed when persisted CIMD key publication is unavailable", func(t *testing.T) {
			adapter := newStorage(t)
			persistCIMDService(t, adapter, cimdAuthMethod)
			require.NoError(t, adapter.SigningKeys().Create(context.Background(), &domstorage.SigningKey{
				ID:                  id.NewSigningKeyID(),
				KID:                 id.NewKeyID("cimd-unpublishable-" + mode.mode),
				KeyDomain:           domstorage.KeyDomainCIMDClientAuthentication,
				Algorithm:           "ES256",
				PrivateKeyEncrypted: []byte("not-an-encrypted-private-key"),
				IsCurrent:           true,
				ActivatesAt:         time.Now().Add(-time.Minute),
				CreatedAt:           time.Now().UTC(),
			}))

			_, err := build(t, mode.mode, adapter, "https://broker.example.com")
			require.Error(t, err)
			assert.ErrorIs(t, err, ports.ErrCIMDPublicKeyUnavailable)
		})

		t.Run(mode.name+" persists a later CIMD service without implicitly provisioning a key", func(t *testing.T) {
			adapter := newStorage(t)
			app, err := build(t, mode.mode, adapter, "https://broker.example.com")
			require.NoError(t, err)
			require.NotNil(t, app)
			assert.NotNil(t, app.CIMDKeyReadiness)

			persistCIMDService(t, adapter, cimdAuthMethod)
			assert.Zero(t, countCIMDKeys(t, adapter), "service registration must not provision a CIMD key")
		})

		t.Run(mode.name+" rejects changed public origin without rewriting the CIMD identity", func(t *testing.T) {
			adapter := newStorage(t)
			serviceID := persistCIMDService(t, adapter, cimdAuthMethod)
			app, err := build(t, mode.mode, adapter, "https://broker.example.com")
			require.NoError(t, err)
			metadata, err := app.CIMDMetadataProvider.Metadata(context.Background(), serviceID)
			require.NoError(t, err)
			persisted, err := adapter.Services().Get(context.Background(), serviceID)
			require.NoError(t, err)
			keyCount := countCIMDKeys(t, adapter)

			_, err = build(t, mode.mode, adapter, "https://broker.changed.example")
			require.Error(t, err)
			assert.Contains(t, err.Error(), "server.enduser.public_url")
			assert.Equal(t, metadata.ClientID, persisted.ClientID.String())
			assert.Equal(t, keyCount, countCIMDKeys(t, adapter))

			restored, err := build(t, mode.mode, adapter, "https://broker.example.com")
			require.NoError(t, err)
			restoredMetadata, err := restored.CIMDMetadataProvider.Metadata(context.Background(), serviceID)
			require.NoError(t, err)
			assert.Equal(t, metadata.ClientID, restoredMetadata.ClientID)
		})
	}
}

func opaBuilderConfig(t *testing.T, policy string) *ports.Config {
	t.Helper()
	bundle := t.TempDir()
	require.NoError(t, os.WriteFile(filepath.Join(bundle, "policy.rego"), []byte(policy), 0o600))
	cfg := trustAnchorTestConfig(newTrustDir(t))
	cfg.OAuth2AuthServer.Impersonation = &ports.ImpersonationConfig{
		AudiencePrefix: "https://broker.example.com/impersonation",
		OPA:            ports.OPAEngineConfig{Policy: ports.OPAPolicyLocation{Path: bundle}, StartupTimeout: 2 * time.Second},
		Rules: []ports.ImpersonationRuleConfig{{
			Name: "governed",
			Roles: map[string]ports.ImpersonationRoleConfig{
				"client_assertion": {ExpectedAudience: "aud", PrincipalExpression: "client_assertion.sub"},
				"actor":            {ExpectedAudience: "aud", PrincipalExpression: "actor_token.sub"},
				"subject":          {ExpectedAudience: "aud", PrincipalExpression: "subject_token.sub"},
			},
			TrustedIssuers: []ports.TrustedTokenIssuerConfig{{
				IssuerURI: "https://idp.example.com", JWKSURI: "https://idp.example.com/jwks.json",
				AllowedAlgorithms: []string{"ES256"}, SignsRoles: []string{"client_assertion", "actor", "subject"},
			}},
			Authorization: ports.ImpersonationAuthorizationConfig{Type: "opa"},
		}},
	}
	return cfg
}

func TestBuilderStartsAndStopsTheImpersonationPolicyEngine(t *testing.T) {
	app, logs, err := buildTrustAnchorApp(t, opaBuilderConfig(t, "package aib.broker.impersonation\n\nimport rego.v1\n\ndefault result := {\"action\": \"deny\"}\n"))
	require.NoError(t, err)
	require.NotNil(t, app)
	require.NoError(t, app.AwaitStartup(context.Background()))
	assert.True(t, app.EnduserReady())
	assert.Len(t, logs.records(t, "impersonation policy loaded from local bundle"), 1)
	assert.Len(t, logs.records(t, "impersonation policy revision admitted"), 1)

	app, logs, err = buildTrustAnchorApp(t, opaBuilderConfig(t, "package other\n\nimport rego.v1\n\nresult := 1\n"))
	require.ErrorContains(t, err, "oauth2_authorization_server.impersonation.opa")
	assert.Nil(t, app, "local admission must finish before servers can bind")
	var notReady *ports.PolicyNotReadyError
	require.ErrorAs(t, err, &notReady)
	assert.Equal(t, "decision_absent", notReady.Reason)
	assert.Equal(t, "governed", notReady.Name)
	assert.Len(t, logs.records(t, "impersonation policy not ready"), 1)
}

type builderExchangeResourceRepo struct {
	ports.ThirdpartyOAuth2ProviderRepository
	service *model.ThirdpartyOAuth2ProviderEntity
}

func (r *builderExchangeResourceRepo) FindByProtectedResource(context.Context, string) (*model.ThirdpartyOAuth2ProviderEntity, error) {
	return r.service, nil
}

func TestBuilderSelectedExchangeOPAStartupAndWiring(t *testing.T) {
	key := newTrustAnchorKey(t, "gateway")
	upstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		if r.URL.Path == "/jwks" {
			_, _ = io.WriteString(w, key.set)
			return
		}
		base := "http://" + r.Host
		_ = json.NewEncoder(w).Encode(map[string]string{"issuer": base, "jwks_uri": base + "/jwks", "authorization_endpoint": base + "/authorize", "token_endpoint": base + "/token"})
	}))
	t.Cleanup(upstream.Close)
	for _, tc := range []struct {
		name, policy string
		ready        bool
		status       int
		detail       tokenexchange.FailureDetail
	}{
		{"deny", `result := {"action": "deny"}`, true, http.StatusForbidden, tokenexchange.DetailClientPolicyDenied},
		{"allow retains missing agent", `result := {"action": "allow"}`, true, http.StatusInternalServerError, tokenexchange.DetailAgentMissing},
		{"invalid decision", `result := {"action": "other"}`, true, http.StatusInternalServerError, tokenexchange.DetailOPADecisionInvalid},
		{"missing decision", `other := true`, false, 0, ""},
	} {
		t.Run(tc.name, func(t *testing.T) {
			cfg := trustAnchorTestConfig(newTrustDir(t))
			bundle := t.TempDir()
			require.NoError(t, os.WriteFile(filepath.Join(bundle, "exchange.rego"), []byte("package aib.broker.token_exchange\nimport rego.v1\n"+tc.policy+"\n"), 0o600))
			cfg.OAuth2AuthServer.Mode = "proxy"
			cfg.OAuth2AuthServer.Local = ports.LocalModeConfig{}
			cfg.OAuth2AuthServer.Proxy = ports.ProxyModeConfig{UpstreamIssuerURI: upstream.URL, UpstreamAuthorizeEndpoint: upstream.URL + "/authorize", UpstreamTokenEndpoint: upstream.URL + "/token"}
			cfg.TokenExchange = ports.TokenExchangeConfig{
				ClientAssertion: ports.ClientAssertionTrustConfig{IssuerURI: upstream.URL, JWKS: key.set},
				ClaimExtraction: ports.ClaimExtractionConfig{PrincipalExpression: "subject_token.sub", AgentIDExpression: "subject_token.azp"},
				Authorization:   ports.AuthorizationConfig{Type: "opa", OPA: ports.TokenExchangeOPAConfig{Policy: ports.OPAPolicyLocation{Path: bundle}, StartupTimeout: time.Second}},
			}
			store := storagefake.New()
			resource := "https://api.example.com/data"
			store.Repos.Services = &builderExchangeResourceRepo{ThirdpartyOAuth2ProviderRepository: store.Services(), service: &model.ThirdpartyOAuth2ProviderEntity{ID: id.NewServiceID(), ProtectedResources: []string{resource}}}
			store.Repos.Agents = &builderTestAgentRepo{}
			logs := &logBuffer{}
			app, err := NewBuilder().WithConfig(cfg).WithStorage(store).WithLogger(slog.New(slog.NewJSONHandler(logs, nil))).Build()
			if !tc.ready {
				require.ErrorContains(t, err, "token_exchange.authorization.opa.policy.path")
				assert.Nil(t, app)
				return
			}
			require.NoError(t, err)
			t.Cleanup(func() { assert.NoError(t, app.Shutdown(context.Background())) })
			require.NotNil(t, app.TokenExchangeService, "OPA is a configured exchange policy without a CEL expression")
			require.Len(t, app.policyEngines, 1, "the selected exchange engine participates in startup")
			err = app.AwaitStartup(context.Background())
			require.NoError(t, err)
			assert.True(t, app.EnduserReady())
			assert.Len(t, logs.records(t, "token exchange policy revision admitted"), 1)
			assert.Empty(t, logs.records(t, "impersonation policy revision admitted"))
			claims, err := jwt.NewBuilder().Issuer(upstream.URL).Audience([]string{tokenexchange.DefaultBrokerAudience}).Subject("alice").Claim("azp", id.NewAgentID().String()).Expiration(time.Now().Add(time.Hour)).IssuedAt(time.Now()).Build()
			require.NoError(t, err)
			signed, err := jwt.Sign(claims, jwt.WithKey(jwa.ES256(), key.private))
			require.NoError(t, err)
			req := tokenexchange.NewTokenExchangeRequest(tokenexchange.TokenExchangeGrantType, string(signed), tokenexchange.AccessTokenType, string(signed), tokenexchange.JWTBearerType, resource, "")
			_, err = app.TokenExchangeService.Exchange(context.Background(), req)
			var exchangeErr *tokenexchange.TokenExchangeError
			require.ErrorAs(t, err, &exchangeErr)
			assert.Equal(t, tc.detail, exchangeErr.Diagnostic().Detail())
			assert.Empty(t, exchangeErr.ErrorURI())
			form := url.Values{"grant_type": {req.GrantType}, "subject_token": {req.SubjectToken}, "subject_token_type": {req.SubjectTokenType}, "client_assertion": {req.ClientAssertion}, "client_assertion_type": {req.ClientAssertionType}, "resource": {resource}}
			httpReq := httptest.NewRequest(http.MethodPost, "/oauth2/token", strings.NewReader(form.Encode()))
			httpReq.Header.Set("Content-Type", "application/x-www-form-urlencoded")
			recorder := httptest.NewRecorder()
			app.EnduserHandlers.OAuth2Token.ServeHTTP(recorder, httpReq)
			assert.Equal(t, tc.status, recorder.Code)
			assert.NotContains(t, recorder.Body.String(), "error_uri")
			approvalReq := httptest.NewRequest(http.MethodGet, "/api/approvals", nil)
			approvalReq.Header.Set("Authorization", "Bearer "+string(signed))
			recorder = httptest.NewRecorder()
			httpmiddleware.RequireApprovalClientAssertion(app.ApprovalRequestAuthenticator)(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) { w.WriteHeader(http.StatusNoContent) })).ServeHTTP(recorder, approvalReq)
			switch tc.detail {
			case tokenexchange.DetailClientPolicyDenied:
				assert.Equal(t, http.StatusUnauthorized, recorder.Code, "approvals share the selected denying policy")
				assert.JSONEq(t, `{"error":"unauthorized","message":"client assertion not authorized"}`, recorder.Body.String())
			case tokenexchange.DetailAgentMissing:
				assert.Equal(t, http.StatusNoContent, recorder.Code, "approval authorization performs no Agent lookup")
			default:
				assert.Equal(t, http.StatusServiceUnavailable, recorder.Code, "approval policy faults fail closed without CEL fallback")
			}
		})
	}
}

func TestBuilderOwnsIndependentOPAPolicyEngines(t *testing.T) {
	key := newTrustAnchorKey(t, "gateway")
	cfg := opaBuilderConfig(t, "package aib.broker.impersonation\nimport rego.v1\nresult := {\"action\": \"allow\"}\n")
	bundle := t.TempDir()
	require.NoError(t, os.WriteFile(filepath.Join(bundle, "exchange.rego"), []byte("package aib.broker.token_exchange\nimport rego.v1\nresult := {\"action\": \"deny\"}\n"), 0o600))
	cfg.TokenExchange = ports.TokenExchangeConfig{
		ClientAssertion: ports.ClientAssertionTrustConfig{IssuerURI: "https://idp.example.com", JWKS: key.set},
		ClaimExtraction: ports.ClaimExtractionConfig{PrincipalExpression: "subject_token.sub", AgentIDExpression: "subject_token.azp"},
		Authorization:   ports.AuthorizationConfig{Type: "opa", OPA: ports.TokenExchangeOPAConfig{Policy: ports.OPAPolicyLocation{Path: bundle}}},
	}
	app, logs, err := buildTrustAnchorApp(t, cfg)
	require.NoError(t, err)
	require.NotNil(t, app.TokenExchangeService)
	require.Len(t, app.policyEngines, 2)
	require.NoError(t, app.AwaitStartup(context.Background()))
	assert.True(t, app.EnduserReady())
	assert.Len(t, logs.records(t, "token exchange policy revision admitted"), 1)
	assert.Len(t, logs.records(t, "impersonation policy revision admitted"), 1)
	require.NoError(t, app.Shutdown(context.Background()))
	assert.NoError(t, app.Shutdown(context.Background()), "both engine closures are idempotent")
}

func TestEnduserReadyWithoutImpersonation(t *testing.T) {
	app, _, err := buildTrustAnchorApp(t, trustAnchorTestConfig(newTrustDir(t)))
	require.NoError(t, err)
	require.NoError(t, app.AwaitStartup(context.Background()))
	assert.True(t, app.EnduserReady())
}

type lifecyclePolicySource struct {
	await    func(context.Context) error
	revision atomic.Pointer[lifecyclePolicyRevision]
	stopped  atomic.Int32
}

func (s *lifecyclePolicySource) AwaitReady(ctx context.Context) error { return s.await(ctx) }
func (s *lifecyclePolicySource) Current() ports.PolicyRevision {
	if revision := s.revision.Load(); revision != nil {
		return revision
	}
	return nil
}
func (s *lifecyclePolicySource) Stop(context.Context) { s.stopped.Add(1) }

type lifecyclePolicyRevision struct{}

func (*lifecyclePolicyRevision) Label() string       { return "test" }
func (*lifecyclePolicyRevision) AdmissionID() string { return "test-instance" }
func (*lifecyclePolicyRevision) Evaluate(context.Context, string, ports.PolicyInput) (ports.PolicyAction, error) {
	return ports.PolicyAllow, nil
}

func registerLifecycleSource(app *App, source ports.PolicySource, timeout time.Duration) {
	app.addPolicyEngine(policyEngineLifecycle{
		await: func(ctx context.Context) error {
			waitCtx, cancel := context.WithTimeout(ctx, timeout)
			defer cancel()
			return source.AwaitReady(waitCtx)
		},
		ready: func() bool { return source.Current() != nil },
		close: func(ctx context.Context) error { source.Stop(ctx); return nil },
	})
}

func TestPolicyEnginesAwaitConcurrentlyWithIndependentDeadlines(t *testing.T) {
	started := make(chan time.Duration, 2)
	release := make(chan struct{})
	app := &App{}
	sources := []*lifecyclePolicySource{{}, {}}
	for i, timeout := range []time.Duration{2 * time.Second, 4 * time.Second} {
		source := sources[i]
		source.await = func(ctx context.Context) error {
			deadline, _ := ctx.Deadline()
			started <- time.Until(deadline)
			select {
			case <-release:
				source.revision.Store(&lifecyclePolicyRevision{})
				return nil
			case <-ctx.Done():
				return ctx.Err()
			}
		}
		registerLifecycleSource(app, source, timeout)
	}
	t.Cleanup(func() { assert.NoError(t, app.Shutdown(context.Background())) })
	done := make(chan error, 1)
	go func() { done <- app.AwaitStartup(context.Background()) }()
	deadlines := make([]time.Duration, 0, 2)
	timer := time.NewTimer(time.Second)
	defer timer.Stop()
	for range sources {
		select {
		case remaining := <-started:
			deadlines = append(deadlines, remaining)
		case <-timer.C:
			close(release)
			require.NoError(t, <-done)
			t.Fatal("both engines must start awaiting before either is ready")
		}
	}
	assert.False(t, app.EnduserReady())
	sources[0].revision.Store(&lifecyclePolicyRevision{})
	assert.False(t, app.EnduserReady(), "one ready engine is insufficient")
	assert.InDelta(t, 6, (deadlines[0] + deadlines[1]).Seconds(), 0.3, "each engine keeps its own timeout")
	close(release)
	require.NoError(t, <-done)
	assert.True(t, app.EnduserReady())
}

func TestPolicyEngineTimeoutClosesBoth(t *testing.T) {
	for _, failing := range []int{0, 1} {
		t.Run(fmt.Sprintf("engine_%d", failing), func(t *testing.T) {
			app := &App{}
			entered := make(chan struct{}, 2)
			sources := []*lifecyclePolicySource{{}, {}}
			canceled := make(chan struct{})
			for i, source := range sources {
				timeout := 5 * time.Second
				if i == failing {
					timeout = 100 * time.Millisecond
				}
				isFailing := i == failing
				source.await = func(ctx context.Context) error {
					entered <- struct{}{}
					<-ctx.Done()
					if !isFailing {
						close(canceled)
					}
					return ctx.Err()
				}
				registerLifecycleSource(app, source, timeout)
			}
			err := app.AwaitStartup(context.Background())
			require.ErrorIs(t, err, context.DeadlineExceeded)
			assert.Len(t, entered, 2, "the long engine cannot consume a serial startup budget")
			select {
			case <-canceled:
			default:
				t.Error("startup failure must cancel the other await")
			}
			for _, source := range sources {
				assert.Equal(t, int32(1), source.stopped.Load())
			}
			assert.False(t, app.EnduserReady())
			require.NoError(t, app.Shutdown(context.Background()))
		})
	}
}

func TestPolicyEnginesCloseOnBuildFailureAndShutdown(t *testing.T) {
	for _, buildFailure := range []bool{false, true} {
		t.Run(fmt.Sprintf("build_failure_%t", buildFailure), func(t *testing.T) {
			app := &App{}
			sources := []*lifecyclePolicySource{{}, {}}
			for _, source := range sources {
				registerLifecycleSource(app, source, time.Second)
			}
			if buildFailure {
				require.ErrorIs(t, abortBuild(app, assert.AnError), assert.AnError)
			} else {
				require.NoError(t, app.Shutdown(context.Background()))
			}
			for _, source := range sources {
				assert.Equal(t, int32(1), source.stopped.Load())
			}
		})
	}
}

func TestBuilderRejectsExchangeOPAWithoutPolicySource(t *testing.T) {
	cfg := trustAnchorTestConfig(newTrustDir(t))
	cfg.TokenExchange.Authorization = ports.AuthorizationConfig{Type: "opa"}
	_, _, err := buildTrustAnchorApp(t, cfg)
	require.EqualError(t, err, "token_exchange.authorization.opa.policy: exactly one of policy.config_file and policy.path")
}

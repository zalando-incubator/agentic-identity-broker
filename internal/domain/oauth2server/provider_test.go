package oauth2server

import (
	"context"
	"crypto/sha256"
	"encoding/base64"
	"log/slog"
	"testing"
	"time"

	"github.com/lestrrat-go/jwx/v4/jwt"
	"github.com/ory/fosite"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/agentic-identity-broker/agentic-identity-broker/internal/adapters/storage/memory"
	"github.com/agentic-identity-broker/agentic-identity-broker/internal/domain/id"
	dstorage "github.com/agentic-identity-broker/agentic-identity-broker/internal/domain/storage"
	"github.com/agentic-identity-broker/agentic-identity-broker/internal/ports"
	"github.com/agentic-identity-broker/agentic-identity-broker/internal/ptr"
	"github.com/agentic-identity-broker/agentic-identity-broker/tools/livingdoc/evidence"
)

// newTestProvider creates a Provider with in-memory storage and test encryption
// for unit testing purposes.
func newTestProvider(t *testing.T, loggers ...*slog.Logger) (*Provider, *memory.AgentRepository, *SigningKeyService) {
	t.Helper()
	codeRepo := memory.NewAuthorizationCodeStore()
	credRepo := memory.NewClientCredentialStore()
	agentRepo := memory.NewAgentRepository()
	signingKeyRepo := memory.NewSigningKeyStore()
	enc := &testEncryptor{}
	logger := testSlogger()
	if len(loggers) > 0 {
		logger = loggers[0]
	}

	signingKeySvc := NewSigningKeyService(signingKeyRepo, signingKeyRepo, enc, newNoopBranchKeyManager(), logger)

	provider, err := NewProvider(
		codeRepo,
		memory.NewRefreshTokenSessionStore(),
		memory.NewPKCESessionStore(),
		credRepo,
		&testClientResolver{agentRepo: agentRepo},
		NewArgon2Hasher(1),
		signingKeySvc,
		"https://broker.example.com",
		time.Hour, // 1h TTL
		time.Hour,
		"", // no CEL expression
		newTestGrantVerifier(agentRepo),
		nil,
		logger,
	)
	require.NoError(t, err)

	_, err = signingKeySvc.generateAndStore(context.Background(), "ES256", true, time.Now())
	require.NoError(t, err)

	return provider, agentRepo, signingKeySvc
}

// setupTestCredentials creates an agent with broker credentials and returns the agent, credential, and plaintext secret.
func setupTestCredentials(t *testing.T, provider *Provider, agentRepo ports.AgentRepository) (*dstorage.Agent, *dstorage.ClientCredential, string) {
	t.Helper()
	ctx := context.Background()

	// Create agent
	agent := &dstorage.Agent{
		ID:             id.NewAgentID(),
		ClientID:       ptr.To(id.ClientID("test-oauth2-client")),
		DisplayName:    "Test OAuth2 Agent",
		Description:    "Agent for provider test",
		PermissionSets: testAgentPermissionSets(),
	}
	err := agentRepo.Create(ctx, agent)
	require.NoError(t, err)

	// Generate credentials
	cred, plaintext, err := provider.clientAuth.GenerateCredentials(agent.ID)
	require.NoError(t, err)

	err = provider.fositeStorage.credRepo.Create(ctx, cred)
	require.NoError(t, err)
	seedTestGrant(t, provider.fositeStorage.verifier, agent.ID, id.Principal("user@example.com"))

	return agent, cred, plaintext
}

func TestProvider_HandleClientCredentials(t *testing.T) {
	t.Run("valid credentials return signed JWT", func(t *testing.T) {
		provider, agentRepo, _ := newTestProvider(t)
		agent, _, plaintext := setupTestCredentials(t, provider, agentRepo)

		resp, err := provider.HandleClientCredentials(
			context.Background(),
			agent.ID.String(),
			plaintext,
			"read write",
		)
		require.NoError(t, err)
		require.NotNil(t, resp)

		assert.NotEmpty(t, resp.AccessToken)
		assert.Equal(t, "Bearer", resp.TokenType)
		assert.Positive(t, resp.ExpiresIn)
		assert.Equal(t, "read write", resp.Scope)
	})

	t.Run("invalid credentials return error", func(t *testing.T) {
		provider, agentRepo, _ := newTestProvider(t)
		agent, _, _ := setupTestCredentials(t, provider, agentRepo)

		_, err := provider.HandleClientCredentials(
			context.Background(),
			agent.ID.String(),
			"wrong-secret",
			"read",
		)
		assert.ErrorIs(t, err, ErrInvalidClient)
	})

	t.Run("unknown agent_id returns error", func(t *testing.T) {
		provider, _, _ := newTestProvider(t)

		_, err := provider.HandleClientCredentials(
			context.Background(),
			id.NewAgentID().String(),
			"secret",
			"read",
		)
		assert.ErrorIs(t, err, ErrInvalidClient)
	})

	t.Run("empty scope works", func(t *testing.T) {
		provider, agentRepo, _ := newTestProvider(t)
		agent, _, plaintext := setupTestCredentials(t, provider, agentRepo)

		resp, err := provider.HandleClientCredentials(
			context.Background(),
			agent.ID.String(),
			plaintext,
			"",
		)
		require.NoError(t, err)
		assert.NotEmpty(t, resp.AccessToken)
	})
}

type providerAssertionVerifierFake struct {
	calls    int
	err      error
	onVerify func()
}

func (f *providerAssertionVerifierFake) Verify(_ context.Context, document *ports.CIMDMetadataDTO, assertionType, assertion string) (*VerifiedAssertion, error) {
	f.calls++
	if f.err != nil {
		return nil, f.err
	}
	if assertionType != ClientAssertionTypeJWTBearer || assertion == "" {
		return nil, ErrClientAuthentication
	}
	if f.onVerify != nil {
		f.onVerify()
	}
	return &VerifiedAssertion{ClientID: document.ClientID, JTI: assertion, ExpiresAt: time.Now().Add(time.Minute), Method: "private_key_jwt"}, nil
}

func newCIMDProviderForAssertionTest(t *testing.T, authMethod string, verifier *providerAssertionVerifierFake) (*Provider, *dstorage.Agent, string) {
	t.Helper()
	provider, agentRepo, _ := newTestProvider(t)
	clientID := "https://client.example/metadata.json"
	agent := &dstorage.Agent{
		ID:             id.NewAgentID(),
		ClientURIs:     []string{clientID},
		DisplayName:    "CIMD Provider Test Agent",
		Description:    "Agent fixture for private_key_jwt provider tests",
		PermissionSets: testAgentPermissionSets(),
	}
	require.NoError(t, agentRepo.Create(context.Background(), agent))
	seedTestGrant(t, provider.fositeStorage.verifier, agent.ID, id.Principal("user@example.com"))
	provider.fositeStorage.clientResolver = &mockClientResolver{resolveFunc: func(_ context.Context, resolvedID id.ClientID) (*ports.ClientResolution, error) {
		if string(resolvedID) != clientID {
			return nil, &ports.ClientIDError{Code: "invalid_client", Desc: "not found"}
		}
		return ports.NewClientResolution(agent, &ports.CIMDMetadataDTO{
			ClientID:     clientID,
			AuthMethod:   authMethod,
			RedirectURIs: []string{"https://client.example/callback"},
			GrantTypes:   []string{"authorization_code", "refresh_token"},
			SigningAlg:   "RS256",
			JWKSURI:      "https://client.example/jwks.json",
		}), nil
	}}
	provider.clientAssertions = verifier
	return provider, agent, clientID
}

func createCIMDAuthorizationCode(t *testing.T, provider *Provider, clientID string) (string, string, string) {
	t.Helper()
	verifier := "cimd-provider-verifier-12345678901234567890"
	redirectURI := "https://client.example/callback"
	code, err := provider.HandleAuthorize(context.Background(), clientID, redirectURI, "code", "read offline_access", "state", generateS256Challenge(verifier), "S256", id.NewPrincipal("user@example.com"))
	require.NoError(t, err)
	return code, verifier, redirectURI
}

func TestProvider_PrivateKeyJWTAuthorizationCodeAndRefresh(t *testing.T) {
	verifier := &providerAssertionVerifierFake{}
	provider, _, clientID := newCIMDProviderForAssertionTest(t, "private_key_jwt", verifier)
	code, codeVerifier, redirectURI := createCIMDAuthorizationCode(t, provider, clientID)

	response, err := provider.HandleAuthorizationCodeExchange(context.Background(), clientID, ports.ClientCredentials{AssertionType: ClientAssertionTypeJWTBearer, Assertion: "signed-code-assertion"}, code, redirectURI, codeVerifier)
	require.NoError(t, err)
	require.NotEmpty(t, response.AccessToken)
	require.NotEmpty(t, response.RefreshToken)
	assert.Equal(t, 1, verifier.calls)

	refreshed, err := provider.HandleRefreshToken(context.Background(), clientID, ports.ClientCredentials{AssertionType: ClientAssertionTypeJWTBearer, Assertion: "signed-refresh-assertion"}, response.RefreshToken, "")
	require.NoError(t, err)
	require.NotEmpty(t, refreshed.AccessToken)
	require.NotEmpty(t, refreshed.RefreshToken)
	assert.NotEqual(t, response.RefreshToken, refreshed.RefreshToken)
	assert.Equal(t, 2, verifier.calls)
}

func TestProvider_NoneCIMDClientDoesNotRequireVerifier(t *testing.T) {
	verifier := &providerAssertionVerifierFake{}
	provider, _, clientID := newCIMDProviderForAssertionTest(t, "none", verifier)
	code, codeVerifier, redirectURI := createCIMDAuthorizationCode(t, provider, clientID)
	response, err := provider.HandleAuthorizationCodeExchange(context.Background(), clientID, ports.ClientCredentials{}, code, redirectURI, codeVerifier)
	require.NoError(t, err)
	require.NotEmpty(t, response.AccessToken)
	assert.Zero(t, verifier.calls)
}

func TestProvider_ClientAssertionFailurePrecedesGrantAccess(t *testing.T) {
	verifier := &providerAssertionVerifierFake{err: ErrClientAuthentication}
	provider, _, clientID := newCIMDProviderForAssertionTest(t, "private_key_jwt", verifier)
	code, codeVerifier, redirectURI := createCIMDAuthorizationCode(t, provider, clientID)
	credentials := ports.ClientCredentials{AssertionType: ClientAssertionTypeJWTBearer, Assertion: "rejected-assertion"}
	_, err := provider.HandleAuthorizationCodeExchange(context.Background(), clientID, credentials, code, redirectURI, codeVerifier)
	require.ErrorIs(t, err, ErrInvalidClient)
	assert.Equal(t, 1, verifier.calls)

	verifier.err = nil
	response, err := provider.HandleAuthorizationCodeExchange(context.Background(), clientID, ports.ClientCredentials{AssertionType: ClientAssertionTypeJWTBearer, Assertion: "accepted-assertion"}, code, redirectURI, codeVerifier)
	require.NoError(t, err, "failed client authentication must leave the authorization code untouched")
	require.NotEmpty(t, response.AccessToken)
}

func TestProvider_AuthenticatedCIMDStillEnforcesPKCEAndRedirectURI(t *testing.T) {
	t.Run("wrong code verifier", func(t *testing.T) {
		provider, _, clientID := newCIMDProviderForAssertionTest(t, "private_key_jwt", &providerAssertionVerifierFake{})
		code, _, redirectURI := createCIMDAuthorizationCode(t, provider, clientID)
		_, err := provider.HandleAuthorizationCodeExchange(context.Background(), clientID, ports.ClientCredentials{AssertionType: ClientAssertionTypeJWTBearer, Assertion: "valid-assertion"}, code, redirectURI, "wrong-verifier")
		assert.Error(t, err)
	})
	t.Run("mismatched redirect URI", func(t *testing.T) {
		provider, _, clientID := newCIMDProviderForAssertionTest(t, "private_key_jwt", &providerAssertionVerifierFake{})
		code, codeVerifier, _ := createCIMDAuthorizationCode(t, provider, clientID)
		_, err := provider.HandleAuthorizationCodeExchange(context.Background(), clientID, ports.ClientCredentials{AssertionType: ClientAssertionTypeJWTBearer, Assertion: "valid-assertion"}, code, "https://client.example/other", codeVerifier)
		assert.Error(t, err)
	})
}

func TestProvider_HandleAuthorize(t *testing.T) {
	t.Run("opaque Agent wildcard callback returns authorization code", func(t *testing.T) {
		provider, agentRepo, _ := newTestProvider(t)
		agent, _, _ := setupTestCredentials(t, provider, agentRepo)
		agent.RedirectURIs = []string{"https://preview*.app-*.example.com/api/oidc/callback"}
		require.NoError(t, agentRepo.Update(context.Background(), agent))

		fositeClient, err := provider.fositeStorage.GetClient(context.Background(), agent.ID.String())
		require.NoError(t, err)
		assert.NotContains(t, fositeClient.GetRedirectURIs(), agent.RedirectURIs[0])

		code, err := provider.HandleAuthorize(
			context.Background(), agent.ID.String(),
			"https://preview-pr-123.app-test.example.com/api/oidc/callback",
			"code", "read", "state", "challenge123", "S256", id.NewPrincipal("user@example.com"),
		)
		require.NoError(t, err)
		assert.NotEmpty(t, code)
	})

	t.Run("CIMD callback remains exact despite Agent wildcard registration", func(t *testing.T) {
		provider, agent, clientID := newCIMDProviderForAssertionTest(t, "none", &providerAssertionVerifierFake{})
		agent.RedirectURIs = []string{"https://preview*.app-*.example.com/api/oidc/callback"}

		_, err := provider.HandleAuthorize(
			context.Background(), clientID,
			"https://preview-pr-123.app-test.example.com/api/oidc/callback",
			"code", "read", "state", "challenge123", "S256", id.NewPrincipal("user@example.com"),
		)
		assert.ErrorIs(t, err, ErrInvalidRedirectURI)
	})

	t.Run("redirect_uri exact match required", func(t *testing.T) {
		provider, agentRepo, _ := newTestProvider(t)
		agent, _, _ := setupTestCredentials(t, provider, agentRepo)
		agent.RedirectURIs = []string{"http://localhost/callback"}
		_ = agentRepo.Update(context.Background(), agent)

		_, err := provider.HandleAuthorize(
			context.Background(),
			agent.ID.String(),
			"http://localhost/callback/extra", // has extra path segment
			"code",
			"read",
			"state",
			"challenge123",
			"S256",
			id.NewPrincipal("user@example.com"),
		)
		require.Error(t, err)
		assert.ErrorIs(t, err, ErrInvalidRedirectURI)
	})

	t.Run("empty redirect_uris list rejects", func(t *testing.T) {
		provider, agentRepo, _ := newTestProvider(t)
		agent, _, _ := setupTestCredentials(t, provider, agentRepo)
		// Agent created by setupTestCredentials has no RedirectURIs (empty slice)

		_, err := provider.HandleAuthorize(
			context.Background(),
			agent.ID.String(),
			"http://localhost:8080/callback",
			"code",
			"read",
			"state",
			"challenge123",
			"S256",
			id.NewPrincipal("user@example.com"),
		)
		require.Error(t, err)
		assert.ErrorIs(t, err, ErrInvalidRedirectURI)
	})

	t.Run("valid request returns authorization code", func(t *testing.T) {
		provider, agentRepo, _ := newTestProvider(t)
		agent, _, _ := setupTestCredentials(t, provider, agentRepo)
		agent.RedirectURIs = []string{"http://localhost:8080/callback"}
		// Update agent with redirect URIs
		_ = agentRepo.Update(context.Background(), agent)

		code, err := provider.HandleAuthorize(
			context.Background(),
			agent.ID.String(),
			"http://localhost:8080/callback",
			"code",
			"read",
			"test-state-123",
			"challenge123",
			"S256",
			id.NewPrincipal("user@example.com"),
		)
		require.NoError(t, err)
		assert.NotEmpty(t, code)
	})

	t.Run("private-use redirect registered on agent returns code", func(t *testing.T) {
		provider, agentRepo, _ := newTestProvider(t)
		agent, _, _ := setupTestCredentials(t, provider, agentRepo)
		agent.RedirectURIs = []string{"github-app://oauth/callback"}
		require.NoError(t, agentRepo.Update(context.Background(), agent))

		code, err := provider.HandleAuthorize(context.Background(), agent.ID.String(),
			"github-app://oauth/callback", "code", "read", "state", "challenge123", "S256",
			id.NewPrincipal("user@example.com"))
		require.NoError(t, err)
		assert.NotEmpty(t, code)
	})

	t.Run("private-use redirect case variant rejected", func(t *testing.T) {
		provider, agentRepo, _ := newTestProvider(t)
		agent, _, _ := setupTestCredentials(t, provider, agentRepo)
		agent.RedirectURIs = []string{"github-app://oauth/callback"}
		require.NoError(t, agentRepo.Update(context.Background(), agent))

		_, err := provider.HandleAuthorize(context.Background(), agent.ID.String(),
			"GITHUB-APP://oauth/callback", "code", "read", "state", "challenge123", "S256",
			id.NewPrincipal("user@example.com"))
		assert.ErrorIs(t, err, ErrInvalidRedirectURI)
	})

	t.Run("allowed scope exact match succeeds even when redirect URI matching is port-agnostic", func(t *testing.T) {
		provider, agentRepo, _ := newTestProvider(t)
		agent, _, _ := setupTestCredentials(t, provider, agentRepo)
		agent.RedirectURIs = []string{"http://localhost:3000/callback"}
		agent.AllowedScopes = []string{"repo", "user"}
		require.NoError(t, agentRepo.Update(context.Background(), agent))

		code, err := provider.HandleAuthorize(
			context.Background(),
			agent.ID.String(),
			"http://localhost:52341/callback",
			"code",
			"repo",
			"state",
			"challenge123",
			"S256",
			id.NewPrincipal("user@example.com"),
		)
		require.NoError(t, err)
		assert.NotEmpty(t, code)
	})

	t.Run("disallowed scope is rejected when allowed scopes are configured", func(t *testing.T) {
		evidence.ForTest(t, "token-issuance-and-refresh.authorization-code.scope-limit")
		provider, agentRepo, _ := newTestProvider(t)
		agent, _, _ := setupTestCredentials(t, provider, agentRepo)
		agent.RedirectURIs = []string{"http://localhost:3000/callback"}
		agent.AllowedScopes = []string{"repo", "user"}
		require.NoError(t, agentRepo.Update(context.Background(), agent))

		_, err := provider.HandleAuthorize(
			context.Background(),
			agent.ID.String(),
			"http://localhost:52341/callback",
			"code",
			"admin",
			"state",
			"challenge123",
			"S256",
			id.NewPrincipal("user@example.com"),
		)
		require.Error(t, err)
		assert.ErrorIs(t, err, ErrInvalidScope)
	})

	t.Run("missing code_challenge rejected", func(t *testing.T) {
		evidence.ForTest(t, "token-issuance-and-refresh.authorization-code.pkce-required-error")
		provider, agentRepo, _ := newTestProvider(t)
		agent, _, _ := setupTestCredentials(t, provider, agentRepo)
		agent.RedirectURIs = []string{"http://localhost:8080/callback"}
		_ = agentRepo.Update(context.Background(), agent)

		_, err := provider.HandleAuthorize(
			context.Background(),
			agent.ID.String(),
			"http://localhost:8080/callback",
			"code",
			"read",
			"state",
			"", // empty code_challenge
			"S256",
			id.NewPrincipal("user@example.com"),
		)
		require.Error(t, err)
		assert.ErrorIs(t, err, ErrInvalidRequest)
	})

	t.Run("empty code_challenge_method rejected", func(t *testing.T) {
		provider, agentRepo, _ := newTestProvider(t)
		agent, _, _ := setupTestCredentials(t, provider, agentRepo)
		agent.RedirectURIs = []string{"http://localhost:8080/callback"}
		_ = agentRepo.Update(context.Background(), agent)

		_, err := provider.HandleAuthorize(
			context.Background(),
			agent.ID.String(),
			"http://localhost:8080/callback",
			"code",
			"read",
			"state",
			"challenge123",
			"", // missing method — must not default to plain
			id.NewPrincipal("user@example.com"),
		)
		require.Error(t, err)
		assert.ErrorIs(t, err, ErrInvalidRequest)
	})

	t.Run("plain code_challenge_method rejected", func(t *testing.T) {
		provider, agentRepo, _ := newTestProvider(t)
		agent, _, _ := setupTestCredentials(t, provider, agentRepo)
		agent.RedirectURIs = []string{"http://localhost:8080/callback"}
		_ = agentRepo.Update(context.Background(), agent)

		_, err := provider.HandleAuthorize(
			context.Background(),
			agent.ID.String(),
			"http://localhost:8080/callback",
			"code",
			"read",
			"state",
			"challenge123",
			"plain",
			id.NewPrincipal("user@example.com"),
		)
		require.Error(t, err)
		assert.ErrorIs(t, err, ErrInvalidRequest)
	})

	t.Run("unregistered redirect_uri rejected", func(t *testing.T) {
		provider, agentRepo, _ := newTestProvider(t)
		agent, _, _ := setupTestCredentials(t, provider, agentRepo)
		agent.RedirectURIs = []string{"http://localhost:8080/callback"}
		_ = agentRepo.Update(context.Background(), agent)

		_, err := provider.HandleAuthorize(
			context.Background(),
			agent.ID.String(),
			"http://evil.example.com/callback", // not registered
			"code",
			"read",
			"state",
			"challenge123",
			"S256",
			id.NewPrincipal("user@example.com"),
		)
		require.Error(t, err)
		require.ErrorIs(t, err, ErrInvalidRedirectURI)

		var fositeErr *fosite.RFC6749Error
		assert.NotErrorAs(t, err, &fositeErr)
	})

	t.Run("unknown agent_id rejected", func(t *testing.T) {
		provider, _, _ := newTestProvider(t)

		_, err := provider.HandleAuthorize(
			context.Background(),
			id.NewAgentID().String(),
			"http://localhost:8080/callback",
			"code",
			"read",
			"state",
			"challenge123",
			"S256",
			id.NewPrincipal("user@example.com"),
		)
		require.Error(t, err)
		assert.ErrorIs(t, err, ErrInvalidClient)
	})
}

func TestProvider_HandleAuthorize_AllowsOfflineAccessReservedScope(t *testing.T) {
	provider, agentRepo, _ := newTestProvider(t)
	agent, _, _ := setupTestCredentials(t, provider, agentRepo)
	agent.RedirectURIs = []string{"http://localhost:8080/callback"}
	agent.AllowedScopes = []string{"read"}
	require.NoError(t, agentRepo.Update(context.Background(), agent))

	code, err := provider.HandleAuthorize(
		context.Background(),
		agent.ID.String(),
		"http://localhost:8080/callback",
		"code",
		"read offline_access",
		"state",
		generateS256Challenge("offline-access-verifier-1234567890123456789"),
		"S256",
		id.NewPrincipal("user@example.com"),
	)
	require.NoError(t, err)
	assert.NotEmpty(t, code)
}

func TestProvider_RefreshTokens(t *testing.T) {
	t.Run("offline_access yields refresh token and refresh grant rotates it", func(t *testing.T) {
		provider, agentRepo, _ := newTestProvider(t)
		agent, _, plaintext := setupTestCredentials(t, provider, agentRepo)
		agent.RedirectURIs = []string{"http://localhost:8080/callback"}
		require.NoError(t, agentRepo.Update(context.Background(), agent))

		verifier := "offline-access-verifier-123456789012345678901"
		challenge := generateS256Challenge(verifier)

		code, err := provider.HandleAuthorize(
			context.Background(),
			agent.ID.String(),
			"http://localhost:8080/callback",
			"code",
			"read offline_access",
			"state",
			challenge,
			"S256",
			id.NewPrincipal("user@example.com"),
		)
		require.NoError(t, err)

		resp, err := provider.HandleAuthorizationCodeExchange(
			context.Background(),
			agent.ID.String(),
			ports.ClientCredentials{Secret: plaintext},
			code,
			"http://localhost:8080/callback",
			verifier,
		)
		require.NoError(t, err)
		require.NotEmpty(t, resp.RefreshToken)

		refreshed, err := provider.HandleRefreshToken(context.Background(), agent.ID.String(), ports.ClientCredentials{Secret: plaintext}, resp.RefreshToken, "")
		require.NoError(t, err)
		require.NotEmpty(t, refreshed.AccessToken)
		require.NotEmpty(t, refreshed.RefreshToken)
		assert.NotEqual(t, resp.RefreshToken, refreshed.RefreshToken)

		_, err = provider.HandleRefreshToken(context.Background(), agent.ID.String(), ports.ClientCredentials{Secret: plaintext}, resp.RefreshToken, "")
		assert.ErrorIs(t, err, ErrInvalidGrant)
	})

	t.Run("missing offline_access omits refresh token", func(t *testing.T) {
		provider, agentRepo, _ := newTestProvider(t)
		agent, _, plaintext := setupTestCredentials(t, provider, agentRepo)
		agent.RedirectURIs = []string{"http://localhost:8080/callback"}
		require.NoError(t, agentRepo.Update(context.Background(), agent))

		verifier := "no-offline-access-verifier-1234567890123456789"
		challenge := generateS256Challenge(verifier)

		code, err := provider.HandleAuthorize(
			context.Background(),
			agent.ID.String(),
			"http://localhost:8080/callback",
			"code",
			"read",
			"state",
			challenge,
			"S256",
			id.NewPrincipal("user@example.com"),
		)
		require.NoError(t, err)

		resp, err := provider.HandleAuthorizationCodeExchange(
			context.Background(),
			agent.ID.String(),
			ports.ClientCredentials{Secret: plaintext},
			code,
			"http://localhost:8080/callback",
			verifier,
		)
		require.NoError(t, err)
		assert.Empty(t, resp.RefreshToken)
	})

	t.Run("cimd client without refresh_token grant gets no refresh token", func(t *testing.T) {
		evidence.ForTest(t, "token-issuance-and-refresh.refresh.grant-type-not-declared")
		codeRepo := memory.NewAuthorizationCodeStore()
		refreshRepo := memory.NewRefreshTokenSessionStore()
		credRepo := memory.NewClientCredentialStore()
		signingKeyRepo := memory.NewSigningKeyStore()
		enc := &testEncryptor{}
		logger := testSlogger()
		agent := &dstorage.Agent{
			ID:             id.NewAgentID(),
			ClientID:       nil,
			DisplayName:    "CIMD Agent",
			Description:    "CIMD agent without refresh grant",
			PermissionSets: testAgentPermissionSets(),
		}
		resolver := &mockClientResolver{resolveFunc: func(_ context.Context, clientID id.ClientID) (*ports.ClientResolution, error) {
			return &ports.ClientResolution{
				Agent: agent,
				CIMDMetadata: &ports.CIMDMetadataDTO{
					ClientID:     string(clientID),
					RedirectURIs: []string{"https://client.example.com/callback"},
					GrantTypes:   []string{"authorization_code"},
				},
			}, nil
		}}

		signingKeySvc := NewSigningKeyService(signingKeyRepo, signingKeyRepo, enc, newNoopBranchKeyManager(), logger)
		provider, err := NewProvider(
			codeRepo,
			refreshRepo,
			memory.NewPKCESessionStore(),
			credRepo,
			resolver,
			NewArgon2Hasher(1),
			signingKeySvc,
			"https://broker.example.com",
			time.Hour,
			time.Hour,
			"",
			nil,
			nil,
			logger,
		)
		require.NoError(t, err)
		_, err = signingKeySvc.generateAndStore(context.Background(), "ES256", true, time.Now())
		require.NoError(t, err)

		verifier := "cimd-no-refresh-verifier-123456789012345678901"
		challenge := generateS256Challenge(verifier)
		clientID := "https://client.example.com/metadata.json"

		code, err := provider.HandleAuthorize(
			context.Background(),
			clientID,
			"https://client.example.com/callback",
			"code",
			"offline_access",
			"state",
			challenge,
			"S256",
			id.NewPrincipal("user@example.com"),
		)
		require.NoError(t, err)

		resp, err := provider.HandleAuthorizationCodeExchange(
			context.Background(),
			clientID,
			ports.ClientCredentials{},
			code,
			"https://client.example.com/callback",
			verifier,
		)
		require.NoError(t, err)
		assert.Empty(t, resp.RefreshToken)
	})
}

func TestProvider_HandleAuthorizationCodeExchange(t *testing.T) {
	t.Run("valid code exchange returns token", func(t *testing.T) {
		provider, agentRepo, _ := newTestProvider(t)
		agent, _, plaintext := setupTestCredentials(t, provider, agentRepo)
		agent.RedirectURIs = []string{"http://localhost:8080/callback"}
		_ = agentRepo.Update(context.Background(), agent)

		// First, get an authorization code with a known verifier
		verifier := "dBjftJeZ4CVP-mB92K27uhbUJU1p1r_wW1gFWFOEjXk"
		challenge := generateS256Challenge(verifier)

		code, err := provider.HandleAuthorize(
			context.Background(),
			agent.ID.String(),
			"http://localhost:8080/callback",
			"code",
			"read",
			"state",
			challenge,
			"S256",
			id.NewPrincipal("user@example.com"),
		)
		require.NoError(t, err)
		require.NotEmpty(t, code)

		// Exchange the code
		resp, err := provider.HandleAuthorizationCodeExchange(
			context.Background(),
			agent.ID.String(),
			ports.ClientCredentials{Secret: plaintext},
			code,
			"http://localhost:8080/callback",
			verifier,
		)
		require.NoError(t, err)
		require.NotNil(t, resp)
		assert.NotEmpty(t, resp.AccessToken)
		assert.Equal(t, "Bearer", resp.TokenType)
	})

	t.Run("portless loopback registration survives authorize and exchange on ephemeral port", func(t *testing.T) {
		provider, agentRepo, _ := newTestProvider(t)
		agent, _, plaintext := setupTestCredentials(t, provider, agentRepo)
		agent.RedirectURIs = []string{"http://localhost/callback"}
		require.NoError(t, agentRepo.Update(context.Background(), agent))

		verifier := "loopback-ephemeral-port-verifier-abcdefghij"
		challenge := generateS256Challenge(verifier)
		redirectURI := "http://localhost:52341/callback"

		code, err := provider.HandleAuthorize(
			context.Background(),
			agent.ID.String(),
			redirectURI,
			"code",
			"read",
			"state",
			challenge,
			"S256",
			id.NewPrincipal("user@example.com"),
		)
		require.NoError(t, err)
		require.NotEmpty(t, code)

		resp, err := provider.HandleAuthorizationCodeExchange(
			context.Background(),
			agent.ID.String(),
			ports.ClientCredentials{Secret: plaintext},
			code,
			redirectURI,
			verifier,
		)
		require.NoError(t, err)
		require.NotNil(t, resp)
		assert.NotEmpty(t, resp.AccessToken)
		assert.Equal(t, "Bearer", resp.TokenType)
	})

	t.Run("same agent with different original client ID cannot redeem code", func(t *testing.T) {
		provider, agents, _ := newTestProvider(t)
		agent, _, secret := setupTestCredentials(t, provider, agents)
		code := "code-bound-to-another-client-id"
		record := &dstorage.AuthorizationCode{
			ID: id.NewAuthorizationCodeID(), CodeHash: sha256Hex(code), AgentID: agent.ID,
			ClientID: id.ClientID("different-original-client-id"), Principal: id.NewPrincipal("user@example.com"),
			RedirectURI: "http://localhost:8080/callback", ExpiresAt: time.Now().Add(time.Minute), CreatedAt: time.Now(),
		}
		require.NoError(t, provider.fositeStorage.codeRepo.Create(context.Background(), record))

		response, err := provider.HandleAuthorizationCodeExchange(context.Background(), agent.ID.String(), ports.ClientCredentials{Secret: secret}, code, record.RedirectURI, "verifier")
		require.ErrorIs(t, err, ErrInvalidGrant)
		assert.Nil(t, response)
		stored, err := provider.fositeStorage.codeRepo.FindByCodeHash(context.Background(), record.CodeHash)
		require.NoError(t, err)
		assert.Nil(t, stored.UsedAt)
	})

	t.Run("code replay rejected", func(t *testing.T) {
		evidence.ForTest(t, "token-issuance-and-refresh.authorization-code.code-replay-error")
		provider, agentRepo, _ := newTestProvider(t)
		agent, _, plaintext := setupTestCredentials(t, provider, agentRepo)
		agent.RedirectURIs = []string{"http://localhost:8080/callback"}
		_ = agentRepo.Update(context.Background(), agent)

		verifier := "replay-code-verifier-xxxxxxxxxxxxxxxxxxxxxxxxxxx" // 43 chars (RFC 7636 minimum)
		challenge := generateS256Challenge(verifier)

		code, err := provider.HandleAuthorize(
			context.Background(),
			agent.ID.String(),
			"http://localhost:8080/callback",
			"code",
			"read",
			"state",
			challenge,
			"S256",
			id.NewPrincipal("user@example.com"),
		)
		require.NoError(t, err)

		// First exchange succeeds
		_, err = provider.HandleAuthorizationCodeExchange(
			context.Background(),
			agent.ID.String(),
			ports.ClientCredentials{Secret: plaintext},
			code,
			"http://localhost:8080/callback",
			verifier,
		)
		require.NoError(t, err)

		// Second exchange (replay) should fail
		_, err = provider.HandleAuthorizationCodeExchange(
			context.Background(),
			agent.ID.String(),
			ports.ClientCredentials{Secret: plaintext},
			code,
			"http://localhost:8080/callback",
			verifier,
		)
		require.Error(t, err)
		assert.ErrorIs(t, err, ErrInvalidGrant)
	})

	for _, tt := range []struct {
		name       string
		lifetime   time.Duration
		unfiltered bool
	}{
		{name: "active code with valid PKCE", lifetime: time.Minute},
		{name: "expired code rejects", lifetime: -time.Minute},
		{name: "expired code from unfiltered repository rejects", lifetime: -time.Minute, unfiltered: true},
	} {
		t.Run(tt.name, func(t *testing.T) {
			evidence.ForTest(t, "token-issuance-and-refresh.authorization-code.expired-code")
			provider, agentRepo, _ := newTestProvider(t)
			agent, _, plaintext := setupTestCredentials(t, provider, agentRepo)
			agent.RedirectURIs = []string{"http://localhost:8080/callback"}
			require.NoError(t, agentRepo.Update(context.Background(), agent))

			verifier := "expiry-code-verifier-xxxxxxxxxxxxxxxxxxxxxxxxxxx"
			challenge := generateS256Challenge(verifier)
			rawCode := "expiry-code-value"
			codeHash := sha256Hex(rawCode)
			code := &dstorage.AuthorizationCode{
				ID:            id.NewAuthorizationCodeID(),
				CodeHash:      codeHash,
				AgentID:       agent.ID,
				ClientID:      id.NewClientID(agent.ID.String()),
				Principal:     id.NewPrincipal("user@example.com"),
				RedirectURI:   "http://localhost:8080/callback",
				CodeChallenge: challenge,
				Scope:         "read",
				ExpiresAt:     time.Now().Add(tt.lifetime),
				CreatedAt:     time.Now().Add(-2 * time.Minute),
			}
			require.NoError(t, provider.fositeStorage.codeRepo.Create(context.Background(), code))
			require.NoError(t, provider.fositeStorage.pkceRepo.Create(context.Background(), &dstorage.PKCESession{
				Signature: codeHash, CodeChallenge: challenge, CodeChallengeMethod: "S256",
				ExpiresAt: time.Now().Add(time.Minute), CreatedAt: code.CreatedAt,
			}))
			if tt.unfiltered {
				provider.fositeStorage.codeRepo = &mockCodeRepo{
					findByCodeHashFunc: func(context.Context, string) (*dstorage.AuthorizationCode, error) {
						return code, nil
					},
				}
			}

			resp, err := provider.HandleAuthorizationCodeExchange(
				context.Background(), agent.ID.String(), ports.ClientCredentials{Secret: plaintext}, rawCode, code.RedirectURI, verifier,
			)
			if tt.lifetime > 0 {
				require.NoError(t, err)
				require.NotNil(t, resp)
				assert.NotEmpty(t, resp.AccessToken)
			} else {
				require.ErrorIs(t, err, ErrInvalidGrant)
				var oauthErr *RFC6749Error
				require.ErrorAs(t, err, &oauthErr)
				assert.Equal(t, "invalid_grant", oauthErr.Code())
				assert.Equal(t, 400, oauthErr.HTTPStatus())
				assert.Nil(t, resp)
			}
		})
	}

	t.Run("private-use redirect binds code exchange", func(t *testing.T) {
		provider, agentRepo, _ := newTestProvider(t)
		agent, _, plaintext := setupTestCredentials(t, provider, agentRepo)
		const redirectURI = "github-app://oauth/callback"
		agent.RedirectURIs = []string{redirectURI}
		require.NoError(t, agentRepo.Update(context.Background(), agent))

		verifier := "native-redirect-verifier-12345678901234567890"
		challenge := generateS256Challenge(verifier)
		issue := func() string {
			code, err := provider.HandleAuthorize(context.Background(), agent.ID.String(),
				redirectURI, "code", "read", "state", challenge, "S256",
				id.NewPrincipal("user@example.com"))
			require.NoError(t, err)
			require.NotEmpty(t, code)
			return code
		}

		resp, err := provider.HandleAuthorizationCodeExchange(context.Background(), agent.ID.String(),
			ports.ClientCredentials{Secret: plaintext}, issue(), redirectURI, verifier)
		require.NoError(t, err)
		require.NotNil(t, resp)
		assert.NotEmpty(t, resp.AccessToken)

		resp, err = provider.HandleAuthorizationCodeExchange(context.Background(), agent.ID.String(),
			ports.ClientCredentials{Secret: plaintext}, issue(), "github-app://oauth/other", verifier)
		require.ErrorIs(t, err, ErrInvalidGrant)
		assert.Nil(t, resp)
	})

	t.Run("cimd public client private-use redirect requires agent allowlist", func(t *testing.T) {
		ctx := context.Background()
		const redirectURI = "github-app://oauth/callback"
		const clientID = "https://client.example.com/metadata.json"
		agent := &dstorage.Agent{
			ID: id.NewAgentID(), DisplayName: "CIMD Agent", Description: "Native public client",
			PermissionSets: testAgentPermissionSets(), RedirectURIs: []string{redirectURI},
		}
		resolver := &mockClientResolver{resolveFunc: func(_ context.Context, requestedID id.ClientID) (*ports.ClientResolution, error) {
			return &ports.ClientResolution{
				Agent: agent,
				CIMDMetadata: &ports.CIMDMetadataDTO{
					ClientID: string(requestedID), RedirectURIs: []string{redirectURI},
					GrantTypes: []string{"authorization_code"},
				},
			}, nil
		}}
		signingKeyRepo := memory.NewSigningKeyStore()
		logger := testSlogger()
		signingKeySvc := NewSigningKeyService(signingKeyRepo, signingKeyRepo, &testEncryptor{}, newNoopBranchKeyManager(), logger)
		provider, err := NewProvider(memory.NewAuthorizationCodeStore(), memory.NewRefreshTokenSessionStore(),
			memory.NewPKCESessionStore(), memory.NewClientCredentialStore(), resolver, NewArgon2Hasher(1), signingKeySvc,
			"https://broker.example.com", time.Hour, time.Hour, "", nil, nil, logger)
		require.NoError(t, err)
		_, err = signingKeySvc.generateAndStore(ctx, "ES256", true, time.Now())
		require.NoError(t, err)

		verifier := "dBjftJeZ4CVP-mB92K27uhbUJU1p1r_wW1gFWFOEjXk"
		code, err := provider.HandleAuthorize(ctx, clientID, redirectURI, "code", "read", "state",
			generateS256Challenge(verifier), "S256", id.NewPrincipal("user@example.com"))
		require.NoError(t, err)
		require.NotEmpty(t, code)
		resp, err := provider.HandleAuthorizationCodeExchange(ctx, clientID, ports.ClientCredentials{}, code, redirectURI, verifier)
		require.NoError(t, err)
		require.NotNil(t, resp)
		assert.NotEmpty(t, resp.AccessToken)

		agent.RedirectURIs = nil
		_, err = provider.HandleAuthorize(ctx, clientID, redirectURI, "code", "read", "state",
			generateS256Challenge(verifier), "S256", id.NewPrincipal("user@example.com"))
		assert.ErrorIs(t, err, ErrInvalidRedirectURI)
	})

	t.Run("redirect_uri substitution rejected", func(t *testing.T) {
		provider, agentRepo, _ := newTestProvider(t)
		agent, _, plaintext := setupTestCredentials(t, provider, agentRepo)
		agent.RedirectURIs = []string{"http://localhost:8080/callback", "https://attacker.example.com/callback"}
		_ = agentRepo.Update(context.Background(), agent)

		verifier := "test-verifier-for-uri-substitution"
		challenge := generateS256Challenge(verifier)

		// Authorization was issued to the legitimate URI
		code, err := provider.HandleAuthorize(
			context.Background(),
			agent.ID.String(),
			"http://localhost:8080/callback",
			"code",
			"read",
			"state",
			challenge,
			"S256",
			id.NewPrincipal("user@example.com"),
		)
		require.NoError(t, err)

		// Attacker substitutes a different registered URI at token exchange (RFC 6749 §4.1.3)
		_, err = provider.HandleAuthorizationCodeExchange(
			context.Background(),
			agent.ID.String(),
			ports.ClientCredentials{Secret: plaintext},
			code,
			"https://attacker.example.com/callback",
			verifier,
		)
		require.Error(t, err)
		assert.ErrorIs(t, err, ErrInvalidGrant)
	})

	t.Run("PKCE mismatch rejected", func(t *testing.T) {
		evidence.ForTest(t, "token-issuance-and-refresh.authorization-code.wrong-verifier-error")
		provider, agentRepo, _ := newTestProvider(t)
		agent, _, plaintext := setupTestCredentials(t, provider, agentRepo)
		agent.RedirectURIs = []string{"http://localhost:8080/callback"}
		_ = agentRepo.Update(context.Background(), agent)

		verifier := "correct-verifier"
		challenge := generateS256Challenge(verifier)

		code, err := provider.HandleAuthorize(
			context.Background(),
			agent.ID.String(),
			"http://localhost:8080/callback",
			"code",
			"read",
			"state",
			challenge,
			"S256",
			id.NewPrincipal("user@example.com"),
		)
		require.NoError(t, err)

		// Exchange with wrong verifier
		_, err = provider.HandleAuthorizationCodeExchange(
			context.Background(),
			agent.ID.String(),
			ports.ClientCredentials{Secret: plaintext},
			code,
			"http://localhost:8080/callback",
			"wrong-verifier",
		)
		require.Error(t, err)
		assert.ErrorIs(t, err, ErrInvalidGrant)
	})
}

type countingAuthorizationCodeRepo struct {
	ports.AuthorizationCodeRepository
	reads int
}

func (r *countingAuthorizationCodeRepo) FindByCodeHash(ctx context.Context, codeHash string) (*dstorage.AuthorizationCode, error) {
	r.reads++
	return r.AuthorizationCodeRepository.FindByCodeHash(ctx, codeHash)
}

func TestProvider_AuthorizationCodeExchangeReusesClient(t *testing.T) {
	provider, agents, _ := newTestProvider(t)
	agent, _, secret := setupTestCredentials(t, provider, agents)
	agent.RedirectURIs = []string{"http://localhost:8080/callback"}
	require.NoError(t, agents.Update(context.Background(), agent))
	verifier := "exchange-query-verifier-1234567890123456789"
	code, err := provider.HandleAuthorize(context.Background(), agent.ID.String(), agent.RedirectURIs[0], "code", "read", "state", generateS256Challenge(verifier), "S256", id.NewPrincipal("user@example.com"))
	require.NoError(t, err)

	codeReads := &countingAuthorizationCodeRepo{AuthorizationCodeRepository: provider.fositeStorage.codeRepo}
	provider.fositeStorage.codeRepo = codeReads
	clientReads := 0
	resolver := provider.fositeStorage.clientResolver
	countedResolver := &mockClientResolver{resolveFunc: func(ctx context.Context, clientID id.ClientID) (*ports.ClientResolution, error) {
		clientReads++
		return resolver.ResolveClient(ctx, clientID)
	}}
	provider.fositeStorage.clientResolver = countedResolver
	provider.clientAuth.clientResolver = countedResolver

	response, err := provider.HandleAuthorizationCodeExchange(context.Background(), agent.ID.String(), ports.ClientCredentials{Secret: secret}, code, agent.RedirectURIs[0], verifier)
	require.NoError(t, err)
	require.NotEmpty(t, response.AccessToken)
	assert.Equal(t, 3, codeReads.reads, "fosite rechecks the code before token issuance and invalidation")
	assert.Equal(t, 2, clientReads, "exchange resolves the client once and authenticates its credentials")

	_, err = provider.HandleAuthorizationCodeExchange(context.Background(), agent.ID.String(), ports.ClientCredentials{Secret: secret}, code, agent.RedirectURIs[0], verifier)
	assert.ErrorIs(t, err, ErrInvalidGrant, "a used code must still be rejected")
}

// TestProvider_HandleAuthorizationCodeExchange_ConcurrentReplay verifies that when MarkUsed
// returns ErrorKindNotFound (the DB-level race guard fired — a concurrent request won and
// set used_at before ours could), the exchange returns ErrInvalidGrant rather than a 500.
func TestProvider_HandleAuthorizationCodeExchange_ConcurrentReplay(t *testing.T) {
	provider, agentRepo, _ := newTestProvider(t)
	agent, _, plaintext := setupTestCredentials(t, provider, agentRepo)
	agent.RedirectURIs = []string{"http://localhost:8080/callback"}
	_ = agentRepo.Update(context.Background(), agent)

	verifier := "concurrent-replay-verifier"
	challenge := generateS256Challenge(verifier)

	code, err := provider.HandleAuthorize(
		context.Background(),
		agent.ID.String(),
		"http://localhost:8080/callback",
		"code",
		"read",
		"state",
		challenge,
		"S256",
		id.NewPrincipal("user@example.com"),
	)
	require.NoError(t, err)

	// Replace codeRepo with a wrapper that simulates the race: FindByCodeHash returns the
	// unused code (used_at IS NULL), but MarkUsed returns ErrorKindNotFound (zero rows
	// affected because a concurrent request already set used_at in the database).
	provider.fositeStorage.codeRepo = &raceCodeRepo{
		delegate:      provider.fositeStorage.codeRepo,
		markUsedError: dstorage.NewStorageError("AuthorizationCodeRepo.MarkUsed", dstorage.ErrorKindNotFound, nil, "authorization code not found or already used"),
	}

	_, err = provider.HandleAuthorizationCodeExchange(
		context.Background(),
		agent.ID.String(),
		ports.ClientCredentials{Secret: plaintext},
		code,
		"http://localhost:8080/callback",
		verifier,
	)
	require.Error(t, err)
	assert.ErrorIs(t, err, ErrInvalidGrant)
}

// raceCodeRepo wraps an AuthorizationCodeRepository to inject a fixed error on MarkUsed,
// simulating the concurrent replay scenario where the DB guard fires first.
type raceCodeRepo struct {
	delegate      ports.AuthorizationCodeRepository
	markUsedError error
}

func (r *raceCodeRepo) Create(ctx context.Context, code *dstorage.AuthorizationCode) error {
	return r.delegate.Create(ctx, code)
}

func (r *raceCodeRepo) FindByCodeHash(ctx context.Context, codeHash string) (*dstorage.AuthorizationCode, error) {
	return r.delegate.FindByCodeHash(ctx, codeHash)
}

func (r *raceCodeRepo) MarkUsed(_ context.Context, _ id.AuthorizationCodeID) error {
	return r.markUsedError
}

func (r *raceCodeRepo) DeleteExpired(ctx context.Context) (int, error) {
	return r.delegate.DeleteExpired(ctx)
}

// TestProvider_AccessToken_ClaimsAndSignature verifies that tokens issued via both
// grant flows carry all required claims and a verifiable ECDSA signature.
func TestProvider_AccessToken_ClaimsAndSignature(t *testing.T) {
	const issuer = "https://broker.example.com"

	verifyToken := func(t *testing.T, svc *SigningKeyService, tokenStr, wantSub, wantAgentID, wantScope string) {
		t.Helper()
		ctx := context.Background()

		jwks, err := svc.BuildJWKS(ctx)
		require.NoError(t, err)

		tok, err := jwt.Parse([]byte(tokenStr), jwt.WithKeySet(jwks))
		require.NoError(t, err, "JWT signature must verify against the JWKS public key")

		iss, ok := tok.Issuer()
		require.True(t, ok, "iss must be present")
		assert.Equal(t, issuer, iss)

		sub, ok := tok.Subject()
		require.True(t, ok, "sub must be present")
		assert.Equal(t, wantSub, sub)

		iat, ok := tok.IssuedAt()
		require.True(t, ok, "iat must be present")
		assert.False(t, iat.IsZero())

		exp, ok := tok.Expiration()
		require.True(t, ok, "exp must be present")
		assert.True(t, exp.After(time.Now()), "exp must be in the future")

		jti, ok := tok.JwtID()
		require.True(t, ok, "jti must be present")
		assert.NotEmpty(t, jti)

		gotAgentID, err := jwt.Get[string](tok, "agent_id")
		require.NoError(t, err, "agent_id must be present")
		assert.Equal(t, wantAgentID, gotAgentID)

		scope, err := jwt.Get[string](tok, "scope")
		require.NoError(t, err, "scope must be present")
		assert.Equal(t, wantScope, scope)
	}

	t.Run("client_credentials flow", func(t *testing.T) {
		provider, agentRepo, svc := newTestProvider(t)
		agent, _, plaintext := setupTestCredentials(t, provider, agentRepo)

		resp, err := provider.HandleClientCredentials(context.Background(), agent.ID.String(), plaintext, "read write")
		require.NoError(t, err)

		// In client_credentials, sub and agent_id are both the agent UUID (brokerClient.GetID() returns agent.ID).
		verifyToken(t, svc, resp.AccessToken, agent.ID.String(), agent.ID.String(), "read write")
	})

	t.Run("authorization_code flow", func(t *testing.T) {
		evidence.ForTest(t, "token-issuance-and-refresh.claims.standard-authorization-code")
		provider, agentRepo, svc := newTestProvider(t)
		agent, _, plaintext := setupTestCredentials(t, provider, agentRepo)
		agent.RedirectURIs = []string{"http://localhost:8080/callback"}
		_ = agentRepo.Update(context.Background(), agent)

		verifier := "pkce-verifier-for-claims-test-abcdefghijklm" // 43 chars (RFC 7636 minimum)
		challenge := generateS256Challenge(verifier)

		code, err := provider.HandleAuthorize(
			context.Background(),
			agent.ID.String(),
			"http://localhost:8080/callback",
			"code",
			"read write",
			"state",
			challenge,
			"S256",
			id.NewPrincipal("user@example.com"),
		)
		require.NoError(t, err)

		resp, err := provider.HandleAuthorizationCodeExchange(
			context.Background(),
			agent.ID.String(),
			ports.ClientCredentials{Secret: plaintext},
			code,
			"http://localhost:8080/callback",
			verifier,
		)
		require.NoError(t, err)

		// agent_id is the agent UUID; sub is the authenticated principal.
		verifyToken(t, svc, resp.AccessToken, "user@example.com", agent.ID.String(), "read write")
	})
}

// TestProvider_CEL_RequestGrantType verifies that request.grant_type is correctly
// populated for both client_credentials and authorization_code flows end-to-end.
func TestProvider_CEL_RequestGrantType(t *testing.T) {
	newProviderWithCEL := func(t *testing.T, expr string) (*Provider, *memory.AgentRepository) {
		t.Helper()
		codeRepo := memory.NewAuthorizationCodeStore()
		credRepo := memory.NewClientCredentialStore()
		agentRepo := memory.NewAgentRepository()
		signingKeyRepo := memory.NewSigningKeyStore()
		enc := &testEncryptor{}
		logger := testSlogger()

		svc := NewSigningKeyService(signingKeyRepo, signingKeyRepo, enc, newNoopBranchKeyManager(), logger)
		p, err := NewProvider(codeRepo, memory.NewRefreshTokenSessionStore(), memory.NewPKCESessionStore(), credRepo, &testClientResolver{agentRepo: agentRepo}, NewArgon2Hasher(1), svc, "https://broker.example.com", time.Hour, time.Hour, expr, newTestGrantVerifier(agentRepo), nil, logger)
		require.NoError(t, err)

		_, err = svc.generateAndStore(context.Background(), "ES256", true, time.Now())
		require.NoError(t, err)
		return p, agentRepo
	}

	getCustomClaim := func(t *testing.T, tokenStr, claim string) string {
		t.Helper()
		tok, err := jwt.Parse([]byte(tokenStr), jwt.WithValidate(false), jwt.WithVerify(false))
		require.NoError(t, err)
		v, err := jwt.Get[string](tok, claim)
		require.NoError(t, err)
		return v
	}

	t.Run("client_credentials grant populates request.grant_type", func(t *testing.T) {
		provider, agentRepo := newProviderWithCEL(t, `{"grant": request.grant_type}`)
		agent, _, plaintext := setupTestCredentials(t, provider, agentRepo)

		resp, err := provider.HandleClientCredentials(context.Background(), agent.ID.String(), plaintext, "read")
		require.NoError(t, err)

		assert.Equal(t, "client_credentials", getCustomClaim(t, resp.AccessToken, "grant"))
	})

	t.Run("authorization_code grant populates request.grant_type", func(t *testing.T) {
		provider, agentRepo := newProviderWithCEL(t, `{"grant": request.grant_type}`)
		agent, _, plaintext := setupTestCredentials(t, provider, agentRepo)
		agent.RedirectURIs = []string{"http://localhost:8080/callback"}
		_ = agentRepo.Update(context.Background(), agent)

		verifier := "pkce-verifier-for-grant-type-test-abcdefghi" // 43 chars
		challenge := generateS256Challenge(verifier)

		code, err := provider.HandleAuthorize(
			context.Background(), agent.ID.String(),
			"http://localhost:8080/callback", "code", "read", "state",
			challenge, "S256", id.NewPrincipal("user@example.com"),
		)
		require.NoError(t, err)

		resp, err := provider.HandleAuthorizationCodeExchange(
			context.Background(), agent.ID.String(), ports.ClientCredentials{Secret: plaintext},
			code, "http://localhost:8080/callback", verifier,
		)
		require.NoError(t, err)

		assert.Equal(t, "authorization_code", getCustomClaim(t, resp.AccessToken, "grant"))
	})
}

func TestProvider_CEL_AudienceListClaimFailsAuthorizationCodeExchange(t *testing.T) {
	providerWithCEL := func(t *testing.T, expr string) (*Provider, *memory.AgentRepository) {
		t.Helper()
		codeRepo := memory.NewAuthorizationCodeStore()
		credRepo := memory.NewClientCredentialStore()
		agentRepo := memory.NewAgentRepository()
		signingKeyRepo := memory.NewSigningKeyStore()
		enc := &testEncryptor{}
		logger := testSlogger()

		svc := NewSigningKeyService(signingKeyRepo, signingKeyRepo, enc, newNoopBranchKeyManager(), logger)
		p, err := NewProvider(codeRepo, memory.NewRefreshTokenSessionStore(), memory.NewPKCESessionStore(), credRepo, &testClientResolver{agentRepo: agentRepo}, NewArgon2Hasher(1), svc, "https://broker.example.com", time.Hour, time.Hour, expr, newTestGrantVerifier(agentRepo), nil, logger)
		require.NoError(t, err)

		_, err = svc.generateAndStore(context.Background(), "ES256", true, time.Now())
		require.NoError(t, err)

		return p, agentRepo
	}

	const expr = `{"agent_name": agent.display_name, "cid": agent.id, "https://identity.zalando.com/global-uuid": principal.id, "aud": ["https://agentic.identity.zalando.com"]}`

	provider, agentRepo := providerWithCEL(t, expr)
	agent, _, plaintext := setupTestCredentials(t, provider, agentRepo)
	agent.RedirectURIs = []string{"http://localhost:8080/callback"}
	agent.DisplayName = "Visual Studio Code"
	_ = agentRepo.Update(context.Background(), agent)

	verifier := "pkce-verifier-for-aud-list-regression-test-abcde"
	challenge := generateS256Challenge(verifier)

	code, err := provider.HandleAuthorize(
		context.Background(),
		agent.ID.String(),
		"http://localhost:8080/callback",
		"code",
		"read",
		"state",
		challenge,
		"S256",
		id.NewPrincipal("user@example.com"),
	)
	require.NoError(t, err)

	_, err = provider.HandleAuthorizationCodeExchange(
		context.Background(),
		agent.ID.String(),
		ports.ClientCredentials{Secret: plaintext},
		code,
		"http://localhost:8080/callback",
		verifier,
	)
	require.Error(t, err)
	require.ErrorIs(t, err, ErrServerError)
	assert.EqualError(t, err, "server_error: The authorization server encountered an unexpected condition that prevented it from fulfilling the request.")
}

// generateS256Challenge generates a PKCE S256 challenge from a verifier.
func generateS256Challenge(verifier string) string {
	hash := sha256.Sum256([]byte(verifier))
	return base64.RawURLEncoding.EncodeToString(hash[:])
}

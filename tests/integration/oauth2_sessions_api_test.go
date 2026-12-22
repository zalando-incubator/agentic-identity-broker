package integration

import (
	"context"
	"crypto/sha256"
	"encoding/base64"
	"encoding/json"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"net/url"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/go-chi/chi/v5"
	"github.com/google/uuid"
	"github.com/lestrrat-go/jwx/v4/jwk"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	awsencryption "github.com/agentic-identity-broker/agentic-identity-broker/internal/adapters/encryption/aws"
	encryptionnoop "github.com/agentic-identity-broker/agentic-identity-broker/internal/adapters/encryption/noop"
	"github.com/agentic-identity-broker/agentic-identity-broker/internal/adapters/http/middleware"
	"github.com/agentic-identity-broker/agentic-identity-broker/internal/adapters/http/oauth2_sessions"
	domainencryption "github.com/agentic-identity-broker/agentic-identity-broker/internal/domain/encryption"
	"github.com/agentic-identity-broker/agentic-identity-broker/internal/domain/id"
	domjwe "github.com/agentic-identity-broker/agentic-identity-broker/internal/domain/jwe"
	"github.com/agentic-identity-broker/agentic-identity-broker/internal/domain/model"
	"github.com/agentic-identity-broker/agentic-identity-broker/internal/domain/oauth2session"
	"github.com/agentic-identity-broker/agentic-identity-broker/internal/domain/storage"
	"github.com/agentic-identity-broker/agentic-identity-broker/internal/domain/thirdparty"
	"github.com/agentic-identity-broker/agentic-identity-broker/internal/ports"
	"github.com/agentic-identity-broker/agentic-identity-broker/tests/testutil/capabilitytest"
	"github.com/agentic-identity-broker/agentic-identity-broker/tools/livingdoc/evidence"
)

func TestListSessions_Success(t *testing.T) {
	// Setup
	sessionRepo := newInMemorySessionRepo()
	serviceRepo := newInMemoryProviderRepo()
	grantRepo := newInMemoryGrantRepo()
	ctx := context.Background()

	principal := "user@example.com"
	serviceUUID := id.NewServiceID()
	otherPrincipal := "other@example.com"

	// Create service first
	service := &model.ThirdpartyOAuth2ProviderEntity{
		ID:          serviceUUID,
		DisplayName: "GitHub",
		ClientID:    id.NewClientID("test-client-id"),
		Secret:      model.NewEncryptedSecret(encryptSecretForTest(t, serviceUUID.String(), "test-secret")),
		IssuerURI:   "https://github.com",
		Endpoints: model.OAuth2Endpoints{
			AuthorizeEndpoint: "https://github.com/login/oauth/authorize",
			TokenEndpoint:     "https://github.com/login/oauth/access_token",
		},
		Scopes: []model.OAuthScope{
			{ScopeValue: "repo", Description: "Repository access"},
		},
	}
	err := serviceRepo.Create(ctx, service)
	require.NoError(t, err)

	// Create a session
	session := &storage.UserSession{
		PrincipalKind:        id.PrincipalKindHuman,
		ID:                   id.NewSessionID(),
		Principal:            id.Principal(principal),
		ServiceID:            serviceUUID,
		EncryptedAccessToken: []byte("token"),
		TokenType:            "Bearer",
		Scope:                []string{"repo", "user"},
		InitiatedAt:          time.Now(),
		CreatedAt:            time.Now(),
	}
	err = sessionRepo.Create(ctx, session)
	require.NoError(t, err)

	seedOtherPrincipalSessionAndGrants(t, sessionRepo, grantRepo, serviceUUID, principal, otherPrincipal)

	// Create service with dependencies
	service2 := createOAuth2SessionService(
		t,
		serviceRepo,
		sessionRepo, sessionRepo, sessionRepo,
		grantRepo,
		nil, // encryption not needed for this test
		nil, // jweKey not needed for this test
		oauth2session.DefaultConfig(),
	)

	// Create handler
	handler := oauth2_sessions.NewHandler(service2, slog.Default())
	router := setupTestRouter(handler)

	// Make request
	req := httptest.NewRequest("GET", "/api/third-party/sessions", nil)
	req.Header.Set("X-Remote-User", principal)
	w := httptest.NewRecorder()

	router.ServeHTTP(w, req)

	// Verify response
	assert.Equal(t, http.StatusOK, w.Code)

	var resp struct {
		Data struct {
			Sessions []map[string]interface{} `json:"sessions"`
		} `json:"data"`
	}
	err = json.Unmarshal(w.Body.Bytes(), &resp)
	require.NoError(t, err)
	assert.Len(t, resp.Data.Sessions, 1)

	// Verify session data
	sessionData := resp.Data.Sessions[0]
	assert.Equal(t, session.ID.String(), sessionData["id"])
	assert.Equal(t, serviceUUID.String(), sessionData["service_id"])
	assert.Equal(t, "GitHub", sessionData["service_display_name"])
	assert.Equal(t, "Bearer", sessionData["token_type"])
	assert.Equal(t, float64(1), sessionData["dependent_agent_count"])
}

func TestListSessions_MissingPrincipal(t *testing.T) {
	// Setup
	sessionRepo := newInMemorySessionRepo()
	grantRepo := newInMemoryGrantRepo()
	serviceRepo := newInMemoryProviderRepo()

	service := createOAuth2SessionService(
		t,
		serviceRepo,
		sessionRepo, sessionRepo, sessionRepo,
		grantRepo,
		nil,
		nil,
		oauth2session.DefaultConfig(),
	)

	handler := oauth2_sessions.NewHandler(service, slog.Default())

	// Make request without X-Remote-User header
	req := httptest.NewRequest("GET", "/api/third-party/sessions", nil)
	w := httptest.NewRecorder()

	handler.ListSessions(w, req)

	// Verify response
	assert.Equal(t, http.StatusUnauthorized, w.Code)

	var resp map[string]interface{}
	err := json.Unmarshal(w.Body.Bytes(), &resp)
	require.NoError(t, err)
	assert.Equal(t, "unauthorized", resp["error"])
}

func TestListSessions_EmptySessions(t *testing.T) {
	// Setup
	sessionRepo := newInMemorySessionRepo()
	grantRepo := newInMemoryGrantRepo()
	serviceRepo := newInMemoryProviderRepo()

	service := createOAuth2SessionService(
		t,
		serviceRepo,
		sessionRepo, sessionRepo, sessionRepo,
		grantRepo,
		nil,
		nil,
		oauth2session.DefaultConfig(),
	)

	handler := oauth2_sessions.NewHandler(service, slog.Default())
	router := setupTestRouter(handler)

	// Make request for user with no sessions
	req := httptest.NewRequest("GET", "/api/third-party/sessions", nil)
	req.Header.Set("X-Remote-User", "user@example.com")
	w := httptest.NewRecorder()

	router.ServeHTTP(w, req)

	// Verify response
	assert.Equal(t, http.StatusOK, w.Code)

	var resp struct {
		Data struct {
			Sessions []interface{} `json:"sessions"`
		} `json:"data"`
	}
	err := json.Unmarshal(w.Body.Bytes(), &resp)
	require.NoError(t, err)
	assert.Empty(t, resp.Data.Sessions)
}

// =============================================================================
// Tests for Authorize Endpoint (InitiateFlow)
// =============================================================================

func TestAuthorizeEndpoint_Success(t *testing.T) {
	// Setup
	ctx := context.Background()
	sessionRepo := newInMemorySessionRepo()
	serviceRepo := newInMemoryProviderRepo()
	grantRepo := newInMemoryGrantRepo()

	// Create third-party service
	serviceUUID := id.NewServiceID()
	thirdPartyService := &model.ThirdpartyOAuth2ProviderEntity{
		ID:          serviceUUID,
		DisplayName: "GitHub",
		ClientID:    id.NewClientID("test-client-id"),
		Secret:      model.NewEncryptedSecret(encryptSecretForTest(t, serviceUUID.String(), "test-secret")),
		IssuerURI:   "https://github.com",
		Discovery: model.DiscoveryConfig{
			EnableDiscovery: false,
		},
		Endpoints: model.OAuth2Endpoints{
			AuthorizeEndpoint: "https://github.com/login/oauth/authorize",
			TokenEndpoint:     "https://github.com/login/oauth/access_token",
		},
		Scopes: []model.OAuthScope{
			{ScopeValue: "repo", Description: "Repository access"},
		},
		CreatedAt: time.Now(),
		UpdatedAt: time.Now(),
	}
	err := serviceRepo.Create(ctx, thirdPartyService)
	require.NoError(t, err)

	// Create JWE key for state tokens
	jweKey := createTestJWEKey(t)

	config := oauth2session.DefaultConfig()
	config.CallbackBaseURL = "https://broker.example.com"

	service := createOAuth2SessionService(
		t,
		serviceRepo,
		sessionRepo, sessionRepo, sessionRepo,
		grantRepo,
		nil, // encryption not needed for authorize endpoint
		jweKey,
		config,
	)

	handler := oauth2_sessions.NewHandler(service, slog.Default())

	// Create router and register routes
	router := setupTestRouter(handler)

	// Make request
	principal := "user@example.com"
	redirectURI := "https://broker.example.com/sessions"
	reqURL := "/api/third-party/" + serviceUUID.String() + "/oauth2/authorize?redirect_uri=" + url.QueryEscape(redirectURI)

	req := httptest.NewRequest("GET", reqURL, nil)
	req.Header.Set("X-Remote-User", principal)
	req.Host = "broker.example.com"
	w := httptest.NewRecorder()

	router.ServeHTTP(w, req)

	// Verify: Status 302 Redirect
	assert.Equal(t, http.StatusFound, w.Code)

	// Verify: Location header contains authorization URL
	location := w.Header().Get("Location")
	assert.NotEmpty(t, location)
	assert.Contains(t, location, "https://github.com/login/oauth/authorize")

	// Verify: Location contains required OAuth2 parameters
	authURL, err := url.Parse(location)
	require.NoError(t, err)
	query := authURL.Query()

	// Verify state parameter (JWE token)
	assert.NotEmpty(t, query.Get("state"))

	// Verify PKCE parameters
	assert.Equal(t, "S256", query.Get("code_challenge_method"))
	assert.NotEmpty(t, query.Get("code_challenge"))

	// Verify other OAuth2 parameters
	assert.Equal(t, "test-client-id", query.Get("client_id"))
	assert.Equal(t, "code", query.Get("response_type"))
	assert.Contains(t, query.Get("scope"), "repo")
}

func TestAuthorizeEndpoint_MissingPrincipal(t *testing.T) {
	sessionRepo := newInMemorySessionRepo()
	serviceRepo := newInMemoryProviderRepo()
	grantRepo := newInMemoryGrantRepo()

	service := createOAuth2SessionService(
		t,
		serviceRepo,
		sessionRepo, sessionRepo, sessionRepo,
		grantRepo,
		nil,
		nil,
		oauth2session.DefaultConfig(),
	)

	handler := oauth2_sessions.NewHandler(service, slog.Default())
	router := setupTestRouter(handler)

	// Make request without X-Remote-User header
	serviceID := uuid.New().String()
	reqURL := "/api/third-party/" + serviceID + "/oauth2/authorize?redirect_uri=https://example.com"

	req := httptest.NewRequest("GET", reqURL, nil)
	w := httptest.NewRecorder()

	router.ServeHTTP(w, req)

	// Should return 401 Unauthorized
	assert.Equal(t, http.StatusUnauthorized, w.Code)

	var resp map[string]string
	err := json.Unmarshal(w.Body.Bytes(), &resp)
	require.NoError(t, err)
	assert.Equal(t, "unauthorized", resp["error"])
}

func TestAuthorizeEndpoint_ServiceNotFound(t *testing.T) {
	sessionRepo := newInMemorySessionRepo()
	serviceRepo := newInMemoryProviderRepo()
	grantRepo := newInMemoryGrantRepo()
	jweKey := createTestJWEKey(t)

	config := oauth2session.DefaultConfig()
	config.CallbackBaseURL = "https://broker.example.com"

	service := createOAuth2SessionService(t,
		serviceRepo,
		sessionRepo, sessionRepo, sessionRepo,
		grantRepo,
		nil,
		jweKey,
		config,
	)

	handler := oauth2_sessions.NewHandler(service, slog.Default())
	router := setupTestRouter(handler)

	// Make request for non-existent service
	principal := "user@example.com"
	serviceID := "00000000-0000-0000-0000-000000000000"
	reqURL := "/api/third-party/" + serviceID + "/oauth2/authorize?redirect_uri=https://broker.example.com/callback"

	req := httptest.NewRequest("GET", reqURL, nil)
	req.Header.Set("X-Remote-User", principal)
	w := httptest.NewRecorder()

	router.ServeHTTP(w, req)

	// Should return 404 Not Found
	assert.Equal(t, http.StatusNotFound, w.Code)

	var resp map[string]string
	err := json.Unmarshal(w.Body.Bytes(), &resp)
	require.NoError(t, err)
	assert.Equal(t, "service_not_found", resp["error"])
}

func TestAuthorizeEndpoint_InvalidRedirectURI(t *testing.T) {
	ctx := context.Background()
	sessionRepo := newInMemorySessionRepo()
	serviceRepo := newInMemoryProviderRepo()
	grantRepo := newInMemoryGrantRepo()

	// Create service
	serviceUUID := id.NewServiceID()
	thirdPartyService := &model.ThirdpartyOAuth2ProviderEntity{
		ID:          serviceUUID,
		DisplayName: "GitHub",
		ClientID:    id.NewClientID("test-client-id"),
		Secret:      model.NewEncryptedSecret(encryptSecretForTest(t, serviceUUID.String(), "test-secret")),
		IssuerURI:   "https://github.com",
		Discovery: model.DiscoveryConfig{
			EnableDiscovery: false,
		},
		Endpoints: model.OAuth2Endpoints{
			AuthorizeEndpoint: "https://github.com/login/oauth/authorize",
			TokenEndpoint:     "https://github.com/login/oauth/access_token",
		},
		Scopes: []model.OAuthScope{
			{ScopeValue: "repo", Description: "Repository access"},
		},
		CreatedAt: time.Now(),
		UpdatedAt: time.Now(),
	}
	err := serviceRepo.Create(ctx, thirdPartyService)
	require.NoError(t, err)

	jweKey := createTestJWEKey(t)

	config := oauth2session.DefaultConfig()
	config.CallbackBaseURL = "https://broker.example.com"

	service := createOAuth2SessionService(t,
		serviceRepo,
		sessionRepo, sessionRepo, sessionRepo,
		grantRepo,
		nil,
		jweKey,
		config,
	)

	handler := oauth2_sessions.NewHandler(service, slog.Default())
	router := setupTestRouter(handler)

	tests := []struct {
		name        string
		redirectURI string
	}{
		{
			name:        "different host",
			redirectURI: "https://evil.com/callback",
		},
		{
			name:        "same host different scheme",
			redirectURI: "http://broker.example.com/callback",
		},
	}

	principal := "user@example.com"
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			reqURL := "/api/third-party/" + serviceUUID.String() + "/oauth2/authorize?redirect_uri=" + url.QueryEscape(tt.redirectURI)
			req := httptest.NewRequest("GET", reqURL, nil)
			req.Header.Set("X-Remote-User", principal)
			req.Host = "broker.example.com" // Set the request host
			w := httptest.NewRecorder()

			router.ServeHTTP(w, req)

			assert.Equal(t, http.StatusBadRequest, w.Code)

			var resp map[string]string
			err = json.Unmarshal(w.Body.Bytes(), &resp)
			require.NoError(t, err)
			assert.Equal(t, "invalid_redirect_uri", resp["error"])
		})
	}
}

func TestAuthorizeEndpoint_VerifyAuthorizationURL(t *testing.T) {
	evidence.ForTest(t, "third-party-sessions.connect.authorization-request")
	ctx := context.Background()
	sessionRepo := newInMemorySessionRepo()
	serviceRepo := newInMemoryProviderRepo()
	grantRepo := newInMemoryGrantRepo()

	// Create service
	serviceUUID := id.NewServiceID()
	thirdPartyService := &model.ThirdpartyOAuth2ProviderEntity{
		ID:          serviceUUID,
		DisplayName: "GitHub",
		ClientID:    id.NewClientID("test-client-id"),
		Secret:      model.NewEncryptedSecret(encryptSecretForTest(t, serviceUUID.String(), "test-secret")),
		IssuerURI:   "https://github.com",
		Discovery: model.DiscoveryConfig{
			EnableDiscovery: false,
		},
		Endpoints: model.OAuth2Endpoints{
			AuthorizeEndpoint: "https://github.com/login/oauth/authorize",
			TokenEndpoint:     "https://github.com/login/oauth/access_token",
		},
		Scopes: []model.OAuthScope{
			{ScopeValue: "repo", Description: "Repository access"},
			{ScopeValue: "user", Description: "User profile"},
		},
		CreatedAt: time.Now(),
		UpdatedAt: time.Now(),
	}
	err := serviceRepo.Create(ctx, thirdPartyService)
	require.NoError(t, err)

	jweKey := createTestJWEKey(t)

	config := oauth2session.DefaultConfig()
	config.CallbackBaseURL = "https://broker.example.com"

	service := createOAuth2SessionService(t,
		serviceRepo,
		sessionRepo, sessionRepo, sessionRepo,
		grantRepo,
		nil,
		jweKey,
		config,
	)

	handler := oauth2_sessions.NewHandler(service, slog.Default())
	router := setupTestRouter(handler)

	principal := "user@example.com"
	redirectURI := "https://broker.example.com/sessions"
	reqURL := "/api/third-party/" + serviceUUID.String() + "/oauth2/authorize?redirect_uri=" + url.QueryEscape(redirectURI)

	req := httptest.NewRequest("GET", reqURL, nil)
	req.Header.Set("X-Remote-User", principal)
	req.Host = "broker.example.com"
	w := httptest.NewRecorder()

	router.ServeHTTP(w, req)

	// Verify status and location
	assert.Equal(t, http.StatusFound, w.Code)
	location := w.Header().Get("Location")
	assert.NotEmpty(t, location)

	// Parse and verify authorization URL
	authURL, err := url.Parse(location)
	require.NoError(t, err)
	assert.Equal(t, "github.com", authURL.Host)
	assert.Equal(t, "/login/oauth/authorize", authURL.Path)

	query := authURL.Query()
	assert.Equal(t, "test-client-id", query.Get("client_id"))
	assert.Equal(t, "code", query.Get("response_type"))
	assert.Contains(t, query.Get("redirect_uri"), "/oauth2/callback")
	assert.Equal(t, "S256", query.Get("code_challenge_method"))
	assert.NotEmpty(t, query.Get("code_challenge"))
	assert.NotEmpty(t, query.Get("state"))

	// Verify scopes
	scope := query.Get("scope")
	assert.Contains(t, scope, "repo")
	assert.Contains(t, scope, "user")
}

func TestAuthorizeEndpoint_StateTokenCanBeDecrypted(t *testing.T) {
	fixture := newCallbackFlowFixture(t)
	principal := id.Principal("user@example.com")
	before := time.Now().Truncate(time.Second)

	authURL := fixture.authorize(t, principal, callbackFlowRedirectURI)

	claims, err := fixture.service.ValidateStateToken(context.Background(), authURL.Query().Get("state"), principal, fixture.serviceID)
	require.NoError(t, err)
	assert.Equal(t, principal, claims.Principal)
	assert.Equal(t, fixture.serviceID, claims.ServiceID)
	assert.Equal(t, callbackFlowRedirectURI, claims.RedirectURI)
	assert.NotEmpty(t, claims.PKCEVerifier)
	assert.False(t, claims.IssuedAt.Before(before), "iat %s is before the request at %s", claims.IssuedAt, before)
	assert.Equal(t, oauth2session.DefaultConfig().StateTokenTTL, claims.ExpiresAt.Sub(claims.IssuedAt))
}

func TestAuthorizeEndpoint_PKCEPresent(t *testing.T) {
	fixture := newCallbackFlowFixture(t)
	principal := id.Principal("user@example.com")

	authURL := fixture.authorize(t, principal, callbackFlowRedirectURI)

	query := authURL.Query()
	claims, err := fixture.service.ValidateStateToken(context.Background(), query.Get("state"), principal, fixture.serviceID)
	require.NoError(t, err)
	// RFC 7636 section 4.1: the verifier has 43 to 128 characters.
	assert.GreaterOrEqual(t, len(claims.PKCEVerifier), 43)
	assert.LessOrEqual(t, len(claims.PKCEVerifier), 128)
	assert.Equal(t, "S256", query.Get("code_challenge_method"))
	assert.Equal(t, pkceS256Challenge(claims.PKCEVerifier), query.Get("code_challenge"))
}

// =============================================================================
// Tests for Callback Endpoint (HandleCallback)
// =============================================================================

func TestCallbackEndpoint_Success(t *testing.T) {
	ctx := context.Background()
	sessionRepo := newInMemorySessionRepo()
	serviceRepo := newInMemoryProviderRepo()
	grantRepo := newInMemoryGrantRepo()

	// Create service
	serviceUUID := id.NewServiceID()
	thirdPartyService := &model.ThirdpartyOAuth2ProviderEntity{
		ID:          serviceUUID,
		DisplayName: "GitHub",
		ClientID:    id.NewClientID("test-client-id"),
		Secret:      model.NewEncryptedSecret(encryptSecretForTest(t, serviceUUID.String(), "test-secret")),
		IssuerURI:   "https://github.com",
		Discovery: model.DiscoveryConfig{
			EnableDiscovery: false,
		},
		Endpoints: model.OAuth2Endpoints{
			AuthorizeEndpoint: "https://github.com/login/oauth/authorize",
			TokenEndpoint:     "https://github.com/login/oauth/access_token",
		},
		Scopes: []model.OAuthScope{
			{ScopeValue: "repo", Description: "Repository access"},
		},
		CreatedAt: time.Now(),
		UpdatedAt: time.Now(),
	}
	err := serviceRepo.Create(ctx, thirdPartyService)
	require.NoError(t, err)

	jweKey := createTestJWEKey(t)

	config := oauth2session.DefaultConfig()
	config.CallbackBaseURL = "https://broker.example.com"

	service := createOAuth2SessionService(t,
		serviceRepo,
		sessionRepo, sessionRepo, sessionRepo,
		grantRepo,
		nil, // Will need mock encryption for full test
		jweKey,
		config,
	)

	handler := oauth2_sessions.NewHandler(service, slog.Default())
	router := setupTestRouter(handler)

	// For TDD, we'll simulate having a state token
	// In real scenario, this comes from InitiateFlow
	principal := "user@example.com"
	stateToken := "dummy-state-token"

	// Make callback request
	url := "/api/third-party/" + serviceUUID.String() + "/oauth2/callback?code=auth-code-123&state=" + stateToken

	req := httptest.NewRequest("GET", url, nil)
	req.Header.Set("X-Remote-User", principal)
	w := httptest.NewRecorder()

	router.ServeHTTP(w, req)

	// TDD: Will fail until handler is implemented
	// When implemented, verify:
	// - Status: 302 Redirect (to redirect_uri)
	// - Session created in database
	// - Session has encrypted tokens
	// - Redirect location includes success indicator
}

func TestCallbackEndpoint_MissingPrincipal(t *testing.T) {
	sessionRepo := newInMemorySessionRepo()
	serviceRepo := newInMemoryProviderRepo()
	grantRepo := newInMemoryGrantRepo()

	service := createOAuth2SessionService(t,
		serviceRepo,
		sessionRepo, sessionRepo, sessionRepo,
		grantRepo,
		nil,
		nil,
		oauth2session.DefaultConfig(),
	)

	handler := oauth2_sessions.NewHandler(service, slog.Default())
	router := setupTestRouter(handler)

	serviceID := uuid.New().String()
	reqURL := "/api/third-party/" + serviceID + "/oauth2/callback?code=auth-code&state=state-token"

	req := httptest.NewRequest("GET", reqURL, nil)
	w := httptest.NewRecorder()

	router.ServeHTTP(w, req)

	// Should return 401 Unauthorized
	assert.Equal(t, http.StatusUnauthorized, w.Code)

	var resp map[string]string
	err := json.Unmarshal(w.Body.Bytes(), &resp)
	require.NoError(t, err)
	assert.Equal(t, "unauthorized", resp["error"])
}

func TestCallbackEndpoint_InvalidStateToken(t *testing.T) {
	evidence.ForTest(t, "third-party-sessions.connect.invalid-state")
	sessionRepo := newInMemorySessionRepo()
	serviceRepo := newInMemoryProviderRepo()
	grantRepo := newInMemoryGrantRepo()
	jweKey := createTestJWEKey(t)

	service := createOAuth2SessionService(t,
		serviceRepo,
		sessionRepo, sessionRepo, sessionRepo,
		grantRepo,
		nil,
		jweKey,
		oauth2session.DefaultConfig(),
	)

	handler := oauth2_sessions.NewHandler(service, slog.Default())
	router := setupTestRouter(handler)

	principal := "user@example.com"
	serviceID := uuid.New().String()
	reqURL := "/api/third-party/" + serviceID + "/oauth2/callback?code=auth-code&state=invalid-token-xyz"

	req := httptest.NewRequest("GET", reqURL, nil)
	req.Header.Set("X-Remote-User", principal)
	w := httptest.NewRecorder()

	router.ServeHTTP(w, req)

	// Should redirect with error (invalid state token)
	assert.Equal(t, http.StatusFound, w.Code)

	location := w.Header().Get("Location")
	assert.True(t, strings.HasPrefix(location, "/sessions?"), "unexpected callback redirect: %s", location)
	assert.Contains(t, evidence.Fact(t, "location", location), "error=invalid_state")
}

func TestCallbackEndpoint_ExpiredStateToken(t *testing.T) {
	fixture := newCallbackFlowFixture(t)
	principal := id.Principal("user@example.com")
	now := time.Now()
	state, err := fixture.service.CreateStateToken(&oauth2session.OAuth2StateTokenClaims{
		Principal:    principal,
		ServiceID:    fixture.serviceID,
		PKCEVerifier: "expired-flow-verifier-with-enough-characters-for-rfc7636",
		RedirectURI:  callbackFlowRedirectURI,
		IssuedAt:     now.Add(-20 * time.Minute),
		ExpiresAt:    now.Add(-10 * time.Minute),
	})
	require.NoError(t, err)

	w := fixture.callback(t, principal, state, "auth-code-123")

	require.Equal(t, http.StatusFound, w.Code)
	location, err := url.Parse(w.Header().Get("Location"))
	require.NoError(t, err)
	assert.Equal(t, "/sessions", location.Path)
	assert.Equal(t, "expired_token", location.Query().Get("error"))
	assert.Empty(t, fixture.tokenRequests(), "an expired state token must not reach the provider")
	fixture.assertNoSession(t, principal)
}

func TestCallbackEndpoint_PrincipalMismatch(t *testing.T) {
	fixture := newCallbackFlowFixture(t)
	initiator := id.Principal("user1@example.com")
	attacker := id.Principal("user2@example.com")
	authURL := fixture.authorize(t, initiator, callbackFlowRedirectURI)

	w := fixture.callback(t, attacker, authURL.Query().Get("state"), "auth-code-123")

	assertSessionError(t, w, http.StatusForbidden, "forbidden")
	assert.Empty(t, fixture.tokenRequests(), "a state token of another principal must not reach the provider")
	fixture.assertNoSession(t, initiator)
	fixture.assertNoSession(t, attacker)
}

func TestCallbackEndpoint_OAuth2Error(t *testing.T) {
	evidence.ForTest(t, "third-party-sessions.connect.provider-denies")
	tests := []struct {
		name      string
		error     string
		errorDesc string
	}{
		{
			name:      "access denied",
			error:     "access_denied",
			errorDesc: "User denied access",
		},
		{
			name:      "invalid scope",
			error:     "invalid_scope",
			errorDesc: "Requested scope is invalid",
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			sessionRepo := newInMemorySessionRepo()
			serviceRepo := newInMemoryProviderRepo()
			grantRepo := newInMemoryGrantRepo()
			jweKey := createTestJWEKey(t)

			service := createOAuth2SessionService(t,
				serviceRepo,
				sessionRepo, sessionRepo, sessionRepo,
				grantRepo,
				nil,
				jweKey,
				oauth2session.DefaultConfig(),
			)

			handler := oauth2_sessions.NewHandler(service, slog.Default())
			router := setupTestRouter(handler)

			principal := "user@example.com"
			serviceID := uuid.New().String()
			now := time.Now()
			stateToken, err := service.CreateStateToken(&oauth2session.OAuth2StateTokenClaims{
				Principal: id.Principal(principal), ServiceID: id.MustParseServiceID(serviceID),
				PKCEVerifier: "valid-verifier", RedirectURI: "https://broker.example.com/sessions",
				IssuedAt: now, ExpiresAt: now.Add(10 * time.Minute),
			})
			require.NoError(t, err)
			params := url.Values{}
			params.Set("error", tt.error)
			params.Set("error_description", tt.errorDesc)
			params.Set("state", stateToken)
			reqURL := "/api/third-party/" + serviceID + "/oauth2/callback?" + params.Encode()

			req := httptest.NewRequest("GET", reqURL, nil)
			req.Header.Set("X-Remote-User", principal)
			w := httptest.NewRecorder()

			router.ServeHTTP(w, req)

			// Should return 302 redirect with error in query params
			assert.Equal(t, http.StatusFound, w.Code)

			location := w.Header().Get("Location")
			assert.True(t, strings.HasPrefix(location, "/sessions?"), "unexpected callback redirect: %s", location)
			if tt.error == "access_denied" {
				assert.Contains(t, evidence.Fact(t, "access_denied_location", location), "error="+tt.error)
			} else {
				assert.Contains(t, location, "error="+tt.error)
			}
			assert.NotContains(t, location, url.QueryEscape(tt.errorDesc), "provider-controlled descriptions must not reach the redirect")
			parsed, err := url.Parse(location)
			require.NoError(t, err)
			assert.Equal(t, "Authorization failed - please try again", evidence.Fact(t, "error_description", parsed.Query().Get("error_description")))
		})
	}
}

func TestCallbackEndpoint_MissingCode(t *testing.T) {
	sessionRepo := newInMemorySessionRepo()
	serviceRepo := newInMemoryProviderRepo()
	grantRepo := newInMemoryGrantRepo()
	jweKey := createTestJWEKey(t)

	service := createOAuth2SessionService(t,
		serviceRepo,
		sessionRepo, sessionRepo, sessionRepo,
		grantRepo,
		nil,
		jweKey,
		oauth2session.DefaultConfig(),
	)

	handler := oauth2_sessions.NewHandler(service, slog.Default())
	router := setupTestRouter(handler)

	principal := "user@example.com"
	serviceID := uuid.New().String()
	reqURL := "/api/third-party/" + serviceID + "/oauth2/callback?state=state-token"

	req := httptest.NewRequest("GET", reqURL, nil)
	req.Header.Set("X-Remote-User", principal)
	w := httptest.NewRecorder()

	router.ServeHTTP(w, req)

	// Should redirect with error (missing code)
	assert.Equal(t, http.StatusFound, w.Code)

	location := w.Header().Get("Location")
	assert.True(t, strings.HasPrefix(location, "/sessions?"), "unexpected callback redirect: %s", location)
	assert.Contains(t, location, "error=invalid_callback")
}

func TestCallbackEndpoint_MissingState(t *testing.T) {
	sessionRepo := newInMemorySessionRepo()
	serviceRepo := newInMemoryProviderRepo()
	grantRepo := newInMemoryGrantRepo()

	service := createOAuth2SessionService(t,
		serviceRepo,
		sessionRepo, sessionRepo, sessionRepo,
		grantRepo,
		nil,
		nil,
		oauth2session.DefaultConfig(),
	)

	handler := oauth2_sessions.NewHandler(service, slog.Default())
	router := setupTestRouter(handler)

	principal := "user@example.com"
	serviceID := uuid.New().String()
	reqURL := "/api/third-party/" + serviceID + "/oauth2/callback?code=auth-code"

	req := httptest.NewRequest("GET", reqURL, nil)
	req.Header.Set("X-Remote-User", principal)
	w := httptest.NewRecorder()

	router.ServeHTTP(w, req)

	// Should redirect with error (missing state)
	assert.Equal(t, http.StatusFound, w.Code)

	location := w.Header().Get("Location")
	assert.True(t, strings.HasPrefix(location, "/sessions?"), "unexpected callback redirect: %s", location)
	assert.Contains(t, location, "error=invalid_callback")
}

func TestCallbackEndpoint_SessionStoredInDatabase(t *testing.T) {
	ctx := context.Background()
	fixture := newCallbackFlowFixture(t)
	principal := id.Principal("user@example.com")
	authURL := fixture.authorize(t, principal, callbackFlowRedirectURI)
	before := time.Now()

	w := fixture.callback(t, principal, authURL.Query().Get("state"), "auth-code-123")
	require.Equal(t, http.StatusFound, w.Code)

	session, err := fixture.sessionRepo.FindByPrincipalAndService(ctx, principal, fixture.serviceID)
	require.NoError(t, err)
	require.NotNil(t, session)
	assert.Equal(t, "Bearer", session.TokenType)
	assert.Equal(t, []string{"repo"}, session.Scope)
	require.NotNil(t, session.AccessTokenExpiresAt)
	assert.WithinDuration(t, before.Add(time.Hour), *session.AccessTokenExpiresAt, time.Minute)

	encryptionContext := domainencryption.NewServiceBranchKeySubject(fixture.serviceID).EncryptionContext()
	for name, stored := range map[string][]byte{
		callbackFlowAccessToken:  session.EncryptedAccessToken,
		callbackFlowRefreshToken: session.EncryptedRefreshToken,
	} {
		assert.NotContains(t, string(stored), name, "the stored token must be encrypted")
		plaintext, err := fixture.encryption.Decrypt(ctx, stored, encryptionContext)
		require.NoError(t, err)
		assert.Equal(t, name, string(plaintext))
	}

	req := httptest.NewRequest(http.MethodGet, "/api/third-party/sessions", nil)
	req.Header.Set("X-Remote-User", principal.String())
	list := httptest.NewRecorder()
	fixture.router.ServeHTTP(list, req)
	require.Equal(t, http.StatusOK, list.Code)
	var resp struct {
		Data struct {
			Sessions []struct {
				ID        string `json:"id"`
				ServiceID string `json:"service_id"`
			} `json:"sessions"`
		} `json:"data"`
	}
	require.NoError(t, json.Unmarshal(list.Body.Bytes(), &resp))
	require.Len(t, resp.Data.Sessions, 1)
	assert.Equal(t, session.ID.String(), resp.Data.Sessions[0].ID)
	assert.Equal(t, fixture.serviceID.String(), resp.Data.Sessions[0].ServiceID)
}

func TestCallbackEndpoint_RedirectLocationValid(t *testing.T) {
	fixture := newCallbackFlowFixture(t)
	principal := id.Principal("user@example.com")
	redirectURI := callbackFlowRedirectURI + "?view=connected"
	authURL := fixture.authorize(t, principal, redirectURI)

	w := fixture.callback(t, principal, authURL.Query().Get("state"), "auth-code-123")

	require.Equal(t, http.StatusFound, w.Code)
	location, err := url.Parse(w.Header().Get("Location"))
	require.NoError(t, err)
	assert.Equal(t, "https", location.Scheme)
	assert.Equal(t, "broker.example.com", location.Host)
	assert.Equal(t, "/sessions", location.Path)
	assert.Equal(t, url.Values{
		"view":       {"connected"},
		"success":    {"true"},
		"service_id": {fixture.serviceID.String()},
	}, location.Query())
}

func TestCallbackEndpoint_TokenExchangeWithMockThirdParty(t *testing.T) {
	fixture := newCallbackFlowFixture(t)
	principal := id.Principal("user@example.com")
	authURL := fixture.authorize(t, principal, callbackFlowRedirectURI)

	w := fixture.callback(t, principal, authURL.Query().Get("state"), "auth-code-123")
	require.Equal(t, http.StatusFound, w.Code)

	requests := fixture.tokenRequests()
	require.Len(t, requests, 1)
	exchange := requests[0]
	assert.Equal(t, "authorization_code", exchange.form.Get("grant_type"))
	assert.Equal(t, "auth-code-123", exchange.form.Get("code"))
	assert.Equal(t, authURL.Query().Get("redirect_uri"), exchange.form.Get("redirect_uri"))
	assert.Equal(t, authURL.Query().Get("code_challenge"), pkceS256Challenge(exchange.form.Get("code_verifier")))
	assert.Equal(t, callbackFlowClientID, exchange.clientID)
	assert.Equal(t, callbackFlowClientSecret, exchange.clientSecret)
}

// =============================================================================
// Tests for DELETE /api/third-party/{serviceId}/session (T065)
// =============================================================================

func TestDeleteSession_SuccessfullyTerminatesSessionWithStatusOK(t *testing.T) {
	ctx := context.Background()
	sessionRepo := newInMemorySessionRepo()
	serviceRepo := newInMemoryProviderRepo()
	grantRepo := newInMemoryGrantRepo()

	// Create service
	serviceUUID := id.NewServiceID()
	thirdPartyService := &model.ThirdpartyOAuth2ProviderEntity{
		ID:          serviceUUID,
		DisplayName: "GitHub",
		ClientID:    id.NewClientID("test-client-id"),
		Secret:      model.NewEncryptedSecret(encryptSecretForTest(t, serviceUUID.String(), "test-secret")),
		IssuerURI:   "https://github.com",
		Endpoints: model.OAuth2Endpoints{
			AuthorizeEndpoint: "https://github.com/login/oauth/authorize",
			TokenEndpoint:     "https://github.com/login/oauth/access_token",
		},
		Scopes: []model.OAuthScope{
			{ScopeValue: "repo", Description: "Repository access"},
		},
		CreatedAt: time.Now(),
		UpdatedAt: time.Now(),
	}
	err := serviceRepo.Create(ctx, thirdPartyService)
	require.NoError(t, err)

	// Create session
	principal := "user@example.com"
	session := &storage.UserSession{
		PrincipalKind:        id.PrincipalKindHuman,
		ID:                   id.NewSessionID(),
		Principal:            id.Principal(principal),
		ServiceID:            serviceUUID,
		EncryptedAccessToken: []byte("encrypted-token"),
		TokenType:            "Bearer",
		Scope:                []string{"repo"},
		InitiatedAt:          time.Now(),
		CreatedAt:            time.Now(),
	}
	err = sessionRepo.Create(ctx, session)
	require.NoError(t, err)

	// Create service
	jweKey := createTestJWEKey(t)
	service := createOAuth2SessionService(t,
		serviceRepo,
		sessionRepo, sessionRepo, sessionRepo,
		grantRepo,
		nil,
		jweKey,
		oauth2session.DefaultConfig(),
	)

	handler := oauth2_sessions.NewHandler(service, slog.Default())
	router := setupTestRouter(handler)

	// Make DELETE request
	reqURL := "/api/third-party/" + serviceUUID.String() + "/session"
	req := httptest.NewRequest("DELETE", reqURL, nil)
	req.Header.Set("X-Remote-User", principal)
	w := httptest.NewRecorder()

	router.ServeHTTP(w, req)

	// TDD: Expected to fail until handler is implemented
	// When implemented, verify:
	// - Status: 200 OK
	// - Body: success response or empty
	// - Session is deleted from database
}

func TestDeleteSession_ReturnsNotFoundWhenSessionDoesntExist(t *testing.T) {
	sessionRepo := newInMemorySessionRepo()
	serviceRepo := newInMemoryProviderRepo()
	grantRepo := newInMemoryGrantRepo()
	jweKey := createTestJWEKey(t)

	service := createOAuth2SessionService(t,
		serviceRepo,
		sessionRepo, sessionRepo, sessionRepo,
		grantRepo,
		nil,
		jweKey,
		oauth2session.DefaultConfig(),
	)

	handler := oauth2_sessions.NewHandler(service, slog.Default())
	router := setupTestRouter(handler)

	principal := "user@example.com"
	serviceID := "00000000-0000-0000-0000-000000000000"
	reqURL := "/api/third-party/" + serviceID + "/session"

	req := httptest.NewRequest("DELETE", reqURL, nil)
	req.Header.Set("X-Remote-User", principal)
	w := httptest.NewRecorder()

	router.ServeHTTP(w, req)

	// TDD: Expected to fail until handler is implemented
	// When implemented, verify:
	// - Status: 404 Not Found
	// - Body contains error message
}

func TestDeleteSession_ReturnsUnauthorizedWhenXRemoteUserMissing(t *testing.T) {
	sessionRepo := newInMemorySessionRepo()
	serviceRepo := newInMemoryProviderRepo()
	grantRepo := newInMemoryGrantRepo()

	service := createOAuth2SessionService(t,
		serviceRepo,
		sessionRepo, sessionRepo, sessionRepo,
		grantRepo,
		nil,
		nil,
		oauth2session.DefaultConfig(),
	)

	handler := oauth2_sessions.NewHandler(service, slog.Default())
	router := setupTestRouter(handler)

	serviceID := uuid.New().String()
	reqURL := "/api/third-party/" + serviceID + "/session"

	req := httptest.NewRequest("DELETE", reqURL, nil)
	// No X-Remote-User header
	w := httptest.NewRecorder()

	router.ServeHTTP(w, req)

	// TDD: Expected to fail until handler is implemented
	// When implemented, verify:
	// - Status: 401 Unauthorized
	// - Body contains error message
}

func TestDeleteSession_ReturnsForbiddenWhenPrincipalDoesntMatch(t *testing.T) {
	ctx := context.Background()
	sessionRepo := newInMemorySessionRepo()
	serviceRepo := newInMemoryProviderRepo()
	grantRepo := newInMemoryGrantRepo()

	// Create service
	serviceUUID := id.NewServiceID()
	thirdPartyService := &model.ThirdpartyOAuth2ProviderEntity{
		ID:          serviceUUID,
		DisplayName: "GitHub",
		ClientID:    id.NewClientID("test-client-id"),
		Secret:      model.NewEncryptedSecret(encryptSecretForTest(t, serviceUUID.String(), "test-secret")),
		IssuerURI:   "https://github.com",
		Endpoints: model.OAuth2Endpoints{
			AuthorizeEndpoint: "https://github.com/login/oauth/authorize",
			TokenEndpoint:     "https://github.com/login/oauth/access_token",
		},
		Scopes: []model.OAuthScope{
			{ScopeValue: "repo", Description: "Repository access"},
		},
		CreatedAt: time.Now(),
		UpdatedAt: time.Now(),
	}
	err := serviceRepo.Create(ctx, thirdPartyService)
	require.NoError(t, err)

	// Create session for user1
	owner := "owner@example.com"
	session := &storage.UserSession{
		PrincipalKind:        id.PrincipalKindHuman,
		ID:                   id.NewSessionID(),
		Principal:            id.Principal(owner),
		ServiceID:            serviceUUID,
		EncryptedAccessToken: []byte("encrypted-token"),
		TokenType:            "Bearer",
		Scope:                []string{"repo"},
		InitiatedAt:          time.Now(),
		CreatedAt:            time.Now(),
	}
	err = sessionRepo.Create(ctx, session)
	require.NoError(t, err)

	jweKey := createTestJWEKey(t)
	service := createOAuth2SessionService(t,
		serviceRepo,
		sessionRepo, sessionRepo, sessionRepo,
		grantRepo,
		nil,
		jweKey,
		oauth2session.DefaultConfig(),
	)

	handler := oauth2_sessions.NewHandler(service, slog.Default())
	router := setupTestRouter(handler)

	// Try to delete as different user
	attacker := "attacker@example.com"
	reqURL := "/api/third-party/" + serviceUUID.String() + "/session"

	req := httptest.NewRequest("DELETE", reqURL, nil)
	req.Header.Set("X-Remote-User", attacker)
	w := httptest.NewRecorder()

	router.ServeHTTP(w, req)

	// TDD: Expected to fail until handler is implemented
	// When implemented, verify:
	// - Status: 403 Forbidden
	// - Body contains error message
	// - Session is NOT deleted
}

func TestDeleteSession_VerifiesSessionDeletedFromDatabase(t *testing.T) {
	ctx := context.Background()
	sessionRepo := newInMemorySessionRepo()
	serviceRepo := newInMemoryProviderRepo()
	grantRepo := newInMemoryGrantRepo()

	// Create service
	serviceUUID := id.NewServiceID()
	thirdPartyService := &model.ThirdpartyOAuth2ProviderEntity{
		ID:          serviceUUID,
		DisplayName: "GitHub",
		ClientID:    id.NewClientID("test-client-id"),
		Secret:      model.NewEncryptedSecret(encryptSecretForTest(t, serviceUUID.String(), "test-secret")),
		IssuerURI:   "https://github.com",
		Endpoints: model.OAuth2Endpoints{
			AuthorizeEndpoint: "https://github.com/login/oauth/authorize",
			TokenEndpoint:     "https://github.com/login/oauth/access_token",
		},
		Scopes: []model.OAuthScope{
			{ScopeValue: "repo", Description: "Repository access"},
		},
		CreatedAt: time.Now(),
		UpdatedAt: time.Now(),
	}
	err := serviceRepo.Create(ctx, thirdPartyService)
	require.NoError(t, err)

	// Create session
	principal := "user@example.com"
	session := &storage.UserSession{
		PrincipalKind:        id.PrincipalKindHuman,
		ID:                   id.NewSessionID(),
		Principal:            id.Principal(principal),
		ServiceID:            serviceUUID,
		EncryptedAccessToken: []byte("encrypted-token"),
		TokenType:            "Bearer",
		Scope:                []string{"repo"},
		InitiatedAt:          time.Now(),
		CreatedAt:            time.Now(),
	}
	err = sessionRepo.Create(ctx, session)
	require.NoError(t, err)

	jweKey := createTestJWEKey(t)
	service := createOAuth2SessionService(t,
		serviceRepo,
		sessionRepo, sessionRepo, sessionRepo,
		grantRepo,
		nil,
		jweKey,
		oauth2session.DefaultConfig(),
	)

	handler := oauth2_sessions.NewHandler(service, slog.Default())
	router := setupTestRouter(handler)

	// Make DELETE request
	reqURL := "/api/third-party/" + serviceUUID.String() + "/session"
	req := httptest.NewRequest("DELETE", reqURL, nil)
	req.Header.Set("X-Remote-User", principal)
	w := httptest.NewRecorder()

	router.ServeHTTP(w, req)

	// TDD: Expected to fail until handler is implemented
	// When implemented, verify:
	// - Session is deleted from database
	// - Subsequent FindByPrincipalAndService returns nil
}

func TestDeleteSession_VerifiesTokensDeleted(t *testing.T) {
	ctx := context.Background()
	sessionRepo := newInMemorySessionRepo()
	serviceRepo := newInMemoryProviderRepo()
	grantRepo := newInMemoryGrantRepo()

	// Create service
	serviceUUID := id.NewServiceID()
	thirdPartyService := &model.ThirdpartyOAuth2ProviderEntity{
		ID:          serviceUUID,
		DisplayName: "GitHub",
		ClientID:    id.NewClientID("test-client-id"),
		Secret:      model.NewEncryptedSecret(encryptSecretForTest(t, serviceUUID.String(), "test-secret")),
		IssuerURI:   "https://github.com",
		Endpoints: model.OAuth2Endpoints{
			AuthorizeEndpoint: "https://github.com/login/oauth/authorize",
			TokenEndpoint:     "https://github.com/login/oauth/access_token",
		},
		Scopes: []model.OAuthScope{
			{ScopeValue: "repo", Description: "Repository access"},
		},
		CreatedAt: time.Now(),
		UpdatedAt: time.Now(),
	}
	err := serviceRepo.Create(ctx, thirdPartyService)
	require.NoError(t, err)

	// Create session with encrypted tokens
	principal := "user@example.com"
	session := &storage.UserSession{
		PrincipalKind:         id.PrincipalKindHuman,
		ID:                    id.NewSessionID(),
		Principal:             id.Principal(principal),
		ServiceID:             serviceUUID,
		EncryptedAccessToken:  []byte("encrypted-access-token"),
		EncryptedRefreshToken: []byte("encrypted-refresh-token"),
		TokenType:             "Bearer",
		Scope:                 []string{"repo"},
		InitiatedAt:           time.Now(),
		CreatedAt:             time.Now(),
	}
	err = sessionRepo.Create(ctx, session)
	require.NoError(t, err)

	jweKey := createTestJWEKey(t)
	service := createOAuth2SessionService(t,
		serviceRepo,
		sessionRepo, sessionRepo, sessionRepo,
		grantRepo,
		nil,
		jweKey,
		oauth2session.DefaultConfig(),
	)

	handler := oauth2_sessions.NewHandler(service, slog.Default())
	router := setupTestRouter(handler)

	// Make DELETE request
	reqURL := "/api/third-party/" + serviceUUID.String() + "/session"
	req := httptest.NewRequest("DELETE", reqURL, nil)
	req.Header.Set("X-Remote-User", principal)
	w := httptest.NewRecorder()

	router.ServeHTTP(w, req)

	// TDD: Expected to fail until handler is implemented
	// When implemented, verify:
	// - Encrypted tokens are deleted (session no longer exists)
	// - No sensitive data remains in storage
}

func TestRefreshSession_ReturnsRefreshedSummary(t *testing.T) {
	evidence.ForTest(t, "third-party-sessions.refresh.manual")
	ctx := context.Background()
	sessionRepo := newInMemorySessionRepo()
	serviceRepo := newInMemoryProviderRepo()
	grantRepo := newInMemoryGrantRepo()
	principal := "user@example.com"
	serviceUUID := id.NewServiceID()

	var requests []url.Values
	mockServer := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		assert.NoError(t, r.ParseForm())
		requests = append(requests, r.Form)
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{"access_token":"new-access-token","token_type":"Bearer","expires_in":3600,"refresh_token":"rotated-refresh-token","scope":"repo"}`))
	}))
	defer mockServer.Close()

	thirdPartyService := &model.ThirdpartyOAuth2ProviderEntity{
		ID:          serviceUUID,
		DisplayName: "GitHub",
		ClientID:    id.NewClientID("test-client-id"),
		Secret:      model.NewEncryptedSecret(encryptSecretForTest(t, serviceUUID.String(), "test-secret")),
		IssuerURI:   "https://github.com",
		Endpoints: model.OAuth2Endpoints{
			AuthorizeEndpoint: "https://github.com/login/oauth/authorize",
			TokenEndpoint:     mockServer.URL,
		},
		Scopes:    []model.OAuthScope{{ScopeValue: "repo", Description: "Repository access"}},
		CreatedAt: time.Now(),
		UpdatedAt: time.Now(),
	}
	require.NoError(t, serviceRepo.Create(ctx, thirdPartyService))

	expiry := time.Now().Add(time.Hour)
	session := &storage.UserSession{
		PrincipalKind:         id.PrincipalKindHuman,
		ID:                    id.NewSessionID(),
		Principal:             id.Principal(principal),
		ServiceID:             serviceUUID,
		EncryptedAccessToken:  encryptSecretForTest(t, serviceUUID.String(), "old-access-token"),
		EncryptedRefreshToken: encryptSecretForTest(t, serviceUUID.String(), "old-refresh-token"),
		TokenType:             "Bearer",
		Scope:                 []string{"repo"},
		InitiatedAt:           time.Now(),
		CreatedAt:             time.Now(),
		AccessTokenExpiresAt:  &expiry,
	}
	require.NoError(t, sessionRepo.Create(ctx, session))

	seedOtherPrincipalSessionAndGrants(t, sessionRepo, grantRepo, serviceUUID, principal, "other@example.com")

	service := createOAuth2SessionService(t,
		serviceRepo,
		sessionRepo, sessionRepo, sessionRepo,
		grantRepo,
		nil,
		createTestJWEKey(t),
		oauth2session.DefaultConfig(),
	)

	handler := oauth2_sessions.NewHandler(service, slog.Default())
	router := setupTestRouter(handler)
	req := httptest.NewRequest(http.MethodPost, "/api/third-party/"+serviceUUID.String()+"/session/refresh", nil)
	req.Header.Set("X-Remote-User", principal)
	w := httptest.NewRecorder()

	router.ServeHTTP(w, req)

	require.Equal(t, http.StatusOK, w.Code)
	var resp struct {
		Data map[string]interface{} `json:"data"`
	}
	require.NoError(t, json.Unmarshal(w.Body.Bytes(), &resp))
	assert.Equal(t, serviceUUID.String(), resp.Data["service_id"])
	assert.Equal(t, float64(1), resp.Data["dependent_agent_count"])
	assert.Equal(t, true, resp.Data["has_refresh_token"])
	require.Len(t, requests, 1)
	assert.Equal(t, "refresh_token", requests[0].Get("grant_type"))
	assert.Equal(t, "old-refresh-token", requests[0].Get("refresh_token"))
}

func TestRefreshSession_ReturnsNotFoundWhenSessionDoesntExist(t *testing.T) {
	sessionRepo := newInMemorySessionRepo()
	serviceRepo := newInMemoryProviderRepo()
	grantRepo := newInMemoryGrantRepo()
	service := createOAuth2SessionService(t,
		serviceRepo,
		sessionRepo, sessionRepo, sessionRepo,
		grantRepo,
		nil,
		createTestJWEKey(t),
		oauth2session.DefaultConfig(),
	)

	handler := oauth2_sessions.NewHandler(service, slog.Default())
	serviceID := id.NewServiceID()
	router := setupTestRouter(handler)
	req := httptest.NewRequest(http.MethodPost, "/api/third-party/"+serviceID.String()+"/session/refresh", nil)
	req.Header.Set("X-Remote-User", "user@example.com")
	w := httptest.NewRecorder()

	router.ServeHTTP(w, req)

	require.Equal(t, http.StatusNotFound, w.Code)
	assert.Contains(t, w.Body.String(), "session not found")
}

func TestRefreshSession_ReturnsConflictWhenRefreshTokenUnavailable(t *testing.T) {
	evidence.ForTest(t, "third-party-sessions.refresh.manual-unavailable")
	ctx := context.Background()
	sessionRepo := newInMemorySessionRepo()
	serviceRepo := newInMemoryProviderRepo()
	grantRepo := newInMemoryGrantRepo()
	principal := "user@example.com"
	serviceUUID := id.NewServiceID()
	expiry := time.Now().Add(time.Hour)

	session := &storage.UserSession{
		PrincipalKind:        id.PrincipalKindHuman,
		ID:                   id.NewSessionID(),
		Principal:            id.Principal(principal),
		ServiceID:            serviceUUID,
		EncryptedAccessToken: encryptSecretForTest(t, serviceUUID.String(), "old-access-token"),
		TokenType:            "Bearer",
		Scope:                []string{"repo"},
		InitiatedAt:          time.Now(),
		CreatedAt:            time.Now(),
		AccessTokenExpiresAt: &expiry,
	}
	require.NoError(t, sessionRepo.Create(ctx, session))

	service := createOAuth2SessionService(t,
		serviceRepo,
		sessionRepo, sessionRepo, sessionRepo,
		grantRepo,
		nil,
		createTestJWEKey(t),
		oauth2session.DefaultConfig(),
	)

	handler := oauth2_sessions.NewHandler(service, slog.Default())
	router := setupTestRouter(handler)
	req := httptest.NewRequest(http.MethodPost, "/api/third-party/"+serviceUUID.String()+"/session/refresh", nil)
	req.Header.Set("X-Remote-User", principal)
	w := httptest.NewRecorder()

	router.ServeHTTP(w, req)

	require.Equal(t, http.StatusConflict, evidence.Fact(t, "status", w.Code))
	assert.Contains(t, evidence.Fact(t, "body", w.Body.String()), "refresh_unavailable")
}

func TestRefreshSession_ReturnsConflictForAClientIDInvalidatedSessionWithARefreshToken(t *testing.T) {
	ctx := context.Background()
	sessionRepo := newInMemorySessionRepo()
	serviceRepo := newInMemoryProviderRepo()
	grantRepo := newInMemoryGrantRepo()
	principal := "user@example.com"
	serviceUUID := id.NewServiceID()
	expiry := time.Now().Add(-time.Minute)
	invalidatedAt := time.Now().Add(-time.Hour)

	session := &storage.UserSession{
		ID:                    id.NewSessionID(),
		PrincipalKind:         id.PrincipalKindHuman,
		Principal:             id.Principal(principal),
		ServiceID:             serviceUUID,
		EncryptedAccessToken:  encryptSecretForTest(t, serviceUUID.String(), "old-access-token"),
		EncryptedRefreshToken: encryptSecretForTest(t, serviceUUID.String(), "old-refresh-token"),
		TokenType:             "Bearer",
		Scope:                 []string{"repo"},
		InitiatedAt:           time.Now(),
		CreatedAt:             time.Now(),
		AccessTokenExpiresAt:  &expiry,
		ClientIDInvalidatedAt: &invalidatedAt,
	}
	require.NoError(t, sessionRepo.Create(ctx, session))

	service := createOAuth2SessionService(t,
		serviceRepo,
		sessionRepo, sessionRepo, sessionRepo,
		grantRepo,
		nil,
		createTestJWEKey(t),
		oauth2session.DefaultConfig(),
	)

	handler := oauth2_sessions.NewHandler(service, slog.Default())
	router := setupTestRouter(handler)
	req := httptest.NewRequest(http.MethodPost, "/api/third-party/"+serviceUUID.String()+"/session/refresh", nil)
	req.Header.Set("X-Remote-User", principal)
	w := httptest.NewRecorder()

	router.ServeHTTP(w, req)

	require.Equal(t, http.StatusConflict, w.Code)
	assert.Contains(t, w.Body.String(), "refresh_unavailable")
}

func TestRefreshSession_ReturnsConflictWhenProviderRejectedRefreshToken(t *testing.T) {
	evidence.ForTest(t, "third-party-sessions.rejection.api-state")
	ctx := context.Background()
	sessionRepo := newInMemorySessionRepo()
	serviceRepo := newInMemoryProviderRepo()
	grantRepo := newInMemoryGrantRepo()
	principal := "user@example.com"
	serviceUUID := id.NewServiceID()
	require.NoError(t, serviceRepo.Create(ctx, &model.ThirdpartyOAuth2ProviderEntity{
		ID:          serviceUUID,
		DisplayName: "GitHub",
		ClientID:    id.NewClientID("test-client-id"),
		Secret:      model.NewEncryptedSecret(encryptSecretForTest(t, serviceUUID.String(), "test-secret")),
		IssuerURI:   "https://github.com",
		Discovery:   model.DiscoveryConfig{EnableDiscovery: false},
		Endpoints: model.OAuth2Endpoints{
			AuthorizeEndpoint: "https://github.com/login/oauth/authorize",
			TokenEndpoint:     "https://github.com/login/oauth/access_token",
		},
		Scopes:    []model.OAuthScope{{ScopeValue: "repo", Description: "Repository access"}},
		CreatedAt: time.Now(),
		UpdatedAt: time.Now(),
	}))
	expiry := time.Now().Add(time.Hour)
	rejectedAt := time.Now().Add(-time.Minute)

	session := &storage.UserSession{
		PrincipalKind:         id.PrincipalKindHuman,
		ID:                    id.NewSessionID(),
		Principal:             id.Principal(principal),
		ServiceID:             serviceUUID,
		EncryptedAccessToken:  encryptSecretForTest(t, serviceUUID.String(), "old-access-token"),
		EncryptedRefreshToken: encryptSecretForTest(t, serviceUUID.String(), "rejected-refresh-token"),
		TokenType:             "Bearer",
		Scope:                 []string{"repo"},
		InitiatedAt:           time.Now(),
		CreatedAt:             time.Now(),
		AccessTokenExpiresAt:  &expiry,
		RefreshRejectedAt:     &rejectedAt,
	}
	require.NoError(t, sessionRepo.Create(ctx, session))

	service := createOAuth2SessionService(t,
		serviceRepo,
		sessionRepo, sessionRepo, sessionRepo,
		grantRepo,
		nil,
		createTestJWEKey(t),
		oauth2session.DefaultConfig(),
	)

	handler := oauth2_sessions.NewHandler(service, slog.Default())
	router := setupTestRouter(handler)
	req := httptest.NewRequest(http.MethodPost, "/api/third-party/"+serviceUUID.String()+"/session/refresh", nil)
	req.Header.Set("X-Remote-User", principal)
	w := httptest.NewRecorder()

	router.ServeHTTP(w, req)

	require.Equal(t, http.StatusConflict, evidence.Fact(t, "status", w.Code))
	var body map[string]string
	require.NoError(t, json.Unmarshal(w.Body.Bytes(), &body))
	assert.Equal(t, "refresh_rejected", evidence.Fact(t, "error", body["error"]))
	assert.Equal(t, "refresh token rejected by provider; reauthentication required", body["message"])

	listReq := httptest.NewRequest(http.MethodGet, "/api/third-party/sessions", nil)
	listReq.Header.Set("X-Remote-User", principal)
	listW := httptest.NewRecorder()
	router.ServeHTTP(listW, listReq)
	require.Equal(t, http.StatusOK, listW.Code)
	var listed struct {
		Data struct {
			Sessions []map[string]any `json:"sessions"`
		} `json:"data"`
	}
	require.NoError(t, json.Unmarshal(listW.Body.Bytes(), &listed))
	require.Len(t, listed.Data.Sessions, 1)
	assert.Equal(t, true, evidence.Fact(t, "requires_reauthentication", listed.Data.Sessions[0]["requires_reauthentication"]))
	assert.Equal(t, true, listed.Data.Sessions[0]["is_expired"], "the deprecated alias mirrors requires_reauthentication")
	assert.Equal(t, false, listed.Data.Sessions[0]["access_token_expired"])
	assert.Equal(t, true, listed.Data.Sessions[0]["has_refresh_token"])
	assert.NotContains(t, listed.Data.Sessions[0], "refresh_token_expires_at")
}

func TestRefreshSession_ReturnsNotFoundForCrossPrincipalRequest(t *testing.T) {
	ctx := context.Background()
	sessionRepo := newInMemorySessionRepo()
	serviceRepo := newInMemoryProviderRepo()
	grantRepo := newInMemoryGrantRepo()
	serviceUUID := id.NewServiceID()

	session := &storage.UserSession{
		PrincipalKind:        id.PrincipalKindHuman,
		ID:                   id.NewSessionID(),
		Principal:            id.Principal("owner@example.com"),
		ServiceID:            serviceUUID,
		EncryptedAccessToken: encryptSecretForTest(t, serviceUUID.String(), "old-access-token"),
		TokenType:            "Bearer",
		Scope:                []string{"repo"},
		InitiatedAt:          time.Now(),
		CreatedAt:            time.Now(),
	}
	require.NoError(t, sessionRepo.Create(ctx, session))

	service := createOAuth2SessionService(t,
		serviceRepo,
		sessionRepo, sessionRepo, sessionRepo,
		grantRepo,
		nil,
		createTestJWEKey(t),
		oauth2session.DefaultConfig(),
	)

	handler := oauth2_sessions.NewHandler(service, slog.Default())
	router := setupTestRouter(handler)
	req := httptest.NewRequest(http.MethodPost, "/api/third-party/"+serviceUUID.String()+"/session/refresh", nil)
	req.Header.Set("X-Remote-User", "attacker@example.com")
	w := httptest.NewRecorder()

	router.ServeHTTP(w, req)

	require.Equal(t, http.StatusNotFound, w.Code)
	assert.Contains(t, w.Body.String(), "session not found")
}

func TestRefreshSession_ReturnsBadGatewayWhenProviderRefreshFails(t *testing.T) {
	ctx := context.Background()
	sessionRepo := newInMemorySessionRepo()
	serviceRepo := newInMemoryProviderRepo()
	grantRepo := newInMemoryGrantRepo()
	principal := "user@example.com"
	serviceUUID := id.NewServiceID()

	mockServer := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		assert.NoError(t, r.ParseForm())
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(http.StatusInternalServerError)
		_, _ = w.Write([]byte(`{"error":"server_error","error_description":"refresh failed"}`))
	}))
	defer mockServer.Close()

	thirdPartyService := &model.ThirdpartyOAuth2ProviderEntity{
		ID:          serviceUUID,
		DisplayName: "GitHub",
		ClientID:    id.NewClientID("test-client-id"),
		Secret:      model.NewEncryptedSecret(encryptSecretForTest(t, serviceUUID.String(), "test-secret")),
		IssuerURI:   "https://github.com",
		Endpoints: model.OAuth2Endpoints{
			AuthorizeEndpoint: "https://github.com/login/oauth/authorize",
			TokenEndpoint:     mockServer.URL,
		},
		Scopes:    []model.OAuthScope{{ScopeValue: "repo", Description: "Repository access"}},
		CreatedAt: time.Now(),
		UpdatedAt: time.Now(),
	}
	require.NoError(t, serviceRepo.Create(ctx, thirdPartyService))

	expiry := time.Now().Add(time.Hour)
	session := &storage.UserSession{
		PrincipalKind:         id.PrincipalKindHuman,
		ID:                    id.NewSessionID(),
		Principal:             id.Principal(principal),
		ServiceID:             serviceUUID,
		EncryptedAccessToken:  encryptSecretForTest(t, serviceUUID.String(), "old-access-token"),
		EncryptedRefreshToken: encryptSecretForTest(t, serviceUUID.String(), "old-refresh-token"),
		TokenType:             "Bearer",
		Scope:                 []string{"repo"},
		InitiatedAt:           time.Now(),
		CreatedAt:             time.Now(),
		AccessTokenExpiresAt:  &expiry,
	}
	require.NoError(t, sessionRepo.Create(ctx, session))

	cfg := oauth2session.DefaultConfig()
	cfg.RetryBaseDelay = time.Millisecond
	service := createOAuth2SessionService(t,
		serviceRepo,
		sessionRepo, sessionRepo, sessionRepo,
		grantRepo,
		nil,
		createTestJWEKey(t),
		cfg,
	)

	handler := oauth2_sessions.NewHandler(service, slog.Default())
	router := setupTestRouter(handler)
	req := httptest.NewRequest(http.MethodPost, "/api/third-party/"+serviceUUID.String()+"/session/refresh", nil)
	req.Header.Set("X-Remote-User", principal)
	w := httptest.NewRecorder()

	router.ServeHTTP(w, req)

	require.Equal(t, http.StatusBadGateway, w.Code)
	assert.Contains(t, w.Body.String(), "refresh_failed")
}

// =============================================================================
// Tests for GET /api/third-party/{serviceId}/session (T066)
// =============================================================================

func TestGetSession_ReturnsOnlyRequestingPrincipalDependentAgents(t *testing.T) {
	fixture := newSessionDetailIsolationFixture(t)
	req := httptest.NewRequest(http.MethodGet, "/api/third-party/"+fixture.serviceID.String()+"/session", nil)
	req.Header.Set("X-Remote-User", fixture.principalA.String())
	w := httptest.NewRecorder()

	fixture.router.ServeHTTP(w, req)

	require.Equal(t, http.StatusOK, w.Code)
	var resp struct {
		Data struct {
			DependentAgents     []oauth2session.AgentInfo `json:"dependent_agents"`
			DependentAgentCount int                       `json:"dependent_agent_count"`
		} `json:"data"`
	}
	require.NoError(t, json.Unmarshal(w.Body.Bytes(), &resp))
	require.Len(t, resp.Data.DependentAgents, 1)
	assert.Equal(t, fixture.agentA.ID, resp.Data.DependentAgents[0].ID)
	assert.Equal(t, fixture.agentA.DisplayName, resp.Data.DependentAgents[0].DisplayName)
	assert.NotEqual(t, fixture.agentB.ID, resp.Data.DependentAgents[0].ID)
	assert.NotEqual(t, fixture.agentB.DisplayName, resp.Data.DependentAgents[0].DisplayName)
	assert.Equal(t, 1, resp.Data.DependentAgentCount)
}

func TestGetSession_ReturnsNotFoundWhenSessionDoesntExist(t *testing.T) {
	router, _ := newSessionTestRouter(t)
	req := httptest.NewRequest(http.MethodGet, "/api/third-party/00000000-0000-0000-0000-000000000000/session", nil)
	req.Header.Set("X-Remote-User", "user@example.com")
	w := httptest.NewRecorder()

	router.ServeHTTP(w, req)

	assertSessionError(t, w, http.StatusNotFound, "not_found")
}

func TestGetSession_ReturnsUnauthorizedWhenXRemoteUserMissing(t *testing.T) {
	router, _ := newSessionTestRouter(t)
	req := httptest.NewRequest(http.MethodGet, "/api/third-party/"+uuid.New().String()+"/session", nil)
	w := httptest.NewRecorder()

	router.ServeHTTP(w, req)

	assertSessionError(t, w, http.StatusUnauthorized, "unauthorized")
}

func TestGetSession_ReturnsNotFoundWhenSessionBelongsToAnotherPrincipal(t *testing.T) {
	evidence.ForTest(t, "third-party-sessions.sessions.other-user")
	ctx := context.Background()
	router, sessionRepo := newSessionTestRouter(t)
	serviceID := id.NewServiceID()
	owner := "owner@example.com"
	session := &storage.UserSession{
		PrincipalKind:        id.PrincipalKindHuman,
		ID:                   id.NewSessionID(),
		Principal:            id.Principal(owner),
		ServiceID:            serviceID,
		EncryptedAccessToken: []byte("encrypted-token"),
		TokenType:            "Bearer",
		Scope:                []string{"repo"},
		InitiatedAt:          time.Now(),
		CreatedAt:            time.Now(),
	}
	require.NoError(t, sessionRepo.Create(ctx, session))
	req := httptest.NewRequest(http.MethodGet, "/api/third-party/"+serviceID.String()+"/session", nil)
	req.Header.Set("X-Remote-User", "attacker@example.com")
	w := httptest.NewRecorder()

	router.ServeHTTP(w, req)

	assertSessionError(t, w, http.StatusNotFound, "not_found")
}

// =============================================================================
// Test Helpers
// =============================================================================

// setupTestRouter creates a chi router with OAuth2 session routes registered.
func setupTestRouter(handler *oauth2_sessions.Handler) *chi.Mux {
	router := chi.NewRouter()
	// Add principal middleware to extract X-Remote-User header from the request
	config := ports.AuthenticationConfig{
		Preauth: ports.PreauthConfig{
			PrincipalHeaderName: "X-Remote-User",
		},
	}
	router.Use(middleware.OptionalPrincipalMiddleware(config, nil, slog.Default()))
	// The routes match internal/adapters/http/routing. The optional principal middleware lets a
	// request without a principal reach the handler.
	router.Route("/api", func(r chi.Router) {
		r.Get("/third-party/sessions", handler.ListSessions)
		r.Get("/third-party/sessions/{service}", handler.GetServiceSessionDetail)
		r.Get("/third-party/{serviceId}/oauth2/authorize", handler.InitiateFlow)
		r.With(http.NewCrossOriginProtection().Handler).Post("/third-party/{serviceId}/oauth2/authorize", handler.InitiateFlow)
		r.Get("/third-party/{serviceId}/oauth2/callback", handler.HandleCallback)
		r.Get("/third-party/{serviceId}/session", handler.GetSessionDetails)
		r.Delete("/third-party/{serviceId}/session", handler.TerminateSession)
		r.Post("/third-party/{serviceId}/session/refresh", handler.RefreshSession)
	})
	return router
}

func newSessionTestRouter(t *testing.T) (*chi.Mux, ports.UserSessionRepository) {
	t.Helper()
	sessionRepo := newInMemorySessionRepo()
	service := createOAuth2SessionService(
		t,
		newInMemoryProviderRepo(),
		sessionRepo, sessionRepo, sessionRepo,
		newInMemoryGrantRepo(),
		nil,
		nil,
		oauth2session.DefaultConfig(),
	)
	return setupTestRouter(oauth2_sessions.NewHandler(service, slog.Default())), sessionRepo
}

type sessionDetailIsolationFixture struct {
	router     *chi.Mux
	serviceID  id.ServiceID
	principalA id.Principal
	agentA     *storage.Agent
	agentB     *storage.Agent
}

func newSessionDetailIsolationFixture(t *testing.T) sessionDetailIsolationFixture {
	t.Helper()
	ctx := context.Background()
	sessionRepo := newInMemorySessionRepo()
	grantRepo := newInMemoryGrantRepo()
	agentRepo := newInMemoryAgentRepo()
	serviceID := id.NewServiceID()
	principalA := id.Principal("principal-a@example.com")
	principalB := id.Principal("principal-b@example.com")
	now := time.Now()
	for _, session := range []*storage.UserSession{
		{PrincipalKind: id.PrincipalKindHuman, ID: id.NewSessionID(), Principal: principalA, ServiceID: serviceID, EncryptedAccessToken: []byte("token-a"), TokenType: "Bearer", Scope: []string{"repo"}, InitiatedAt: now, CreatedAt: now},
		{PrincipalKind: id.PrincipalKindHuman, ID: id.NewSessionID(), Principal: principalB, ServiceID: serviceID, EncryptedAccessToken: []byte("token-b"), TokenType: "Bearer", Scope: []string{"repo"}, InitiatedAt: now, CreatedAt: now},
	} {
		require.NoError(t, sessionRepo.Create(ctx, session))
	}
	permissionSetAID := id.NewPermissionSetID()
	permissionSetBID := id.NewPermissionSetID()
	agentA := &storage.Agent{
		ID:          id.NewAgentID(),
		DisplayName: "Agent A",
		Description: "Principal A agent",
		PermissionSets: []storage.AgentPermissionSetEntry{{
			PermissionSetID: permissionSetAID,
			RequirementType: storage.RequirementTypeMandatory,
		}},
	}
	agentB := &storage.Agent{
		ID:          id.NewAgentID(),
		DisplayName: "Agent B",
		Description: "Principal B agent",
		PermissionSets: []storage.AgentPermissionSetEntry{{
			PermissionSetID: permissionSetBID,
			RequirementType: storage.RequirementTypeMandatory,
		}},
	}
	require.NoError(t, agentRepo.Create(ctx, agentA))
	require.NoError(t, agentRepo.Create(ctx, agentB))
	catalog := authorizeCapabilities
	catalog.Entries(permissionSetAID, capabilitytest.ServiceScope{ServiceID: serviceID})
	catalog.Entries(permissionSetBID, capabilitytest.ServiceScope{ServiceID: serviceID})
	for _, grant := range []*storage.UserGrant{
		{PrincipalKind: id.PrincipalKindHuman, Principal: principalA, AgentID: agentA.ID, GrantedPermissionSets: []storage.GrantedPermissionSetEntry{catalog.Grant(permissionSetAID, serviceID)}},
		{PrincipalKind: id.PrincipalKindHuman, Principal: principalB, AgentID: agentB.ID, GrantedPermissionSets: []storage.GrantedPermissionSetEntry{catalog.Grant(permissionSetBID, serviceID)}},
	} {
		require.NoError(t, grantRepo.Create(ctx, grant))
	}
	service := createOAuth2SessionServiceWithAgentRepository(
		t,
		newInMemoryProviderRepo(),
		sessionRepo, sessionRepo, sessionRepo,
		grantRepo,
		agentRepo,
		nil,
		createTestJWEKey(t),
		oauth2session.DefaultConfig(),
	)
	return sessionDetailIsolationFixture{
		router:     setupTestRouter(oauth2_sessions.NewHandler(service, slog.Default())),
		serviceID:  serviceID,
		principalA: principalA,
		agentA:     agentA,
		agentB:     agentB,
	}
}

// newTestEncryption creates a real encryption adapter using a deterministic test key.
func newTestEncryption(t *testing.T) ports.EncryptionPort {
	t.Helper()
	adapter, _, err := awsencryption.NewAWSEncryption("ASNFZ4mrze/+3LqYdlQyEAEjRWeJq83v/ty6mHZUMhA=", "", 0, slog.New(slog.DiscardHandler))
	require.NoError(t, err)
	return adapter
}

func encryptSecretForTest(t *testing.T, serviceID, secret string) []byte {
	t.Helper()
	enc := newTestEncryption(t)
	ciphertext, err := enc.Encrypt(context.Background(), []byte(secret), map[string]string{"service_id": serviceID})
	require.NoError(t, err)
	return ciphertext
}

func seedOtherPrincipalSessionAndGrants(
	t *testing.T,
	sessionRepo ports.UserSessionRepository,
	grantRepo *inMemoryGrantRepo,
	serviceID id.ServiceID,
	principal, otherPrincipal string,
) {
	t.Helper()
	ctx := context.Background()
	now := time.Now()
	otherSession := &storage.UserSession{
		PrincipalKind:        id.PrincipalKindHuman,
		ID:                   id.NewSessionID(),
		Principal:            id.Principal(otherPrincipal),
		ServiceID:            serviceID,
		EncryptedAccessToken: []byte("other-token"),
		TokenType:            "Bearer",
		Scope:                []string{"repo"},
		InitiatedAt:          now,
		CreatedAt:            now,
	}
	require.NoError(t, sessionRepo.Create(ctx, otherSession))
	catalog := authorizeCapabilities
	setID, otherSetID := id.NewPermissionSetID(), id.NewPermissionSetID()
	catalog.Entries(setID, capabilitytest.ServiceScope{ServiceID: serviceID})
	catalog.Entries(otherSetID, capabilitytest.ServiceScope{ServiceID: serviceID})
	for _, grant := range []*storage.UserGrant{
		{PrincipalKind: id.PrincipalKindHuman, Principal: id.Principal(principal), AgentID: id.NewAgentID(), GrantedPermissionSets: []storage.GrantedPermissionSetEntry{catalog.Grant(setID, serviceID)}},
		{PrincipalKind: id.PrincipalKindHuman, Principal: id.Principal(otherPrincipal), AgentID: id.NewAgentID(), GrantedPermissionSets: []storage.GrantedPermissionSetEntry{catalog.Grant(otherSetID, serviceID)}},
	} {
		require.NoError(t, grantRepo.Create(ctx, grant))
	}
}

func assertSessionError(t *testing.T, w *httptest.ResponseRecorder, status int, expectedError string) {
	t.Helper()
	require.Equal(t, status, evidence.Fact(t, "status", w.Code))
	var resp map[string]string
	require.NoError(t, json.Unmarshal(w.Body.Bytes(), &resp))
	assert.Equal(t, expectedError, resp["error"])
}

func createOAuth2SessionService(
	t *testing.T,
	serviceRepo ports.ThirdpartyOAuth2ProviderRepository,
	sessionRepo ports.UserSessionRepository,
	sessionQueries ports.UserSessionQueryRepository,
	refreshRepo ports.UserSessionRefreshRepository,
	grantRepo ports.UserGrantQueryRepository,
	encryption ports.EncryptionPort,
	jweKey jwk.Key,
	config oauth2session.Config,
) *oauth2session.OAuth2SessionService {
	t.Helper()
	agentRepo := newInMemoryAgentRepo()
	return createOAuth2SessionServiceWithAgentRepository(t, serviceRepo, sessionRepo, sessionQueries, refreshRepo, grantRepo, agentRepo, encryption, jweKey, config)
}

func createOAuth2SessionServiceWithAgentRepository(
	t *testing.T,
	serviceRepo ports.ThirdpartyOAuth2ProviderRepository,
	sessionRepo ports.UserSessionRepository,
	sessionQueries ports.UserSessionQueryRepository,
	refreshRepo ports.UserSessionRefreshRepository,
	grantRepo ports.UserGrantQueryRepository,
	agentRepo ports.AgentRepository,
	encryption ports.EncryptionPort,
	jweKey jwk.Key,
	config oauth2session.Config,
) *oauth2session.OAuth2SessionService {
	t.Helper()

	if encryption == nil {
		encryption = newTestEncryption(t)
	}
	providerService := thirdparty.NewThirdpartyOAuth2ProviderService(
		serviceRepo,
		encryption,
		&encryptionnoop.BranchKeyManager{},
		nil,
		false,
		slog.Default(),
	)

	return oauth2session.NewOAuth2SessionService(
		providerService,
		sessionRepo, sessionQueries,
		refreshRepo,
		grantRepo,
		agentRepo,
		encryption,
		&http.Client{},
		domjwe.New(jweKey),
		config,
		slog.Default(),
	)
}

const (
	callbackFlowRedirectURI  = "https://broker.example.com/sessions"
	callbackFlowClientID     = "test-client-id"
	callbackFlowClientSecret = "test-secret"
	callbackFlowAccessToken  = "provider-access-token"
	callbackFlowRefreshToken = "provider-refresh-token"
)

// callbackFlowFixture serves the session routes for a third-party service whose token endpoint is
// a local provider stub, so that a test can complete the authorization code flow.
type callbackFlowFixture struct {
	router      *chi.Mux
	service     *oauth2session.OAuth2SessionService
	sessionRepo *inMemorySessionRepo
	encryption  ports.EncryptionPort
	serviceID   id.ServiceID

	mu       sync.Mutex
	requests []tokenRequest
}

// tokenRequest is a request that the provider stub received at its token endpoint.
type tokenRequest struct {
	form         url.Values
	clientID     string
	clientSecret string
}

func newCallbackFlowFixture(t *testing.T) *callbackFlowFixture {
	t.Helper()
	f := &callbackFlowFixture{
		sessionRepo: newInMemorySessionRepo(),
		encryption:  newTestEncryption(t),
		serviceID:   id.NewServiceID(),
	}
	provider := httptest.NewServer(http.HandlerFunc(f.serveToken))
	t.Cleanup(provider.Close)

	serviceRepo := newInMemoryProviderRepo()
	require.NoError(t, serviceRepo.Create(context.Background(), &model.ThirdpartyOAuth2ProviderEntity{
		ID:          f.serviceID,
		DisplayName: "GitHub",
		ClientID:    id.NewClientID(callbackFlowClientID),
		Secret:      model.NewEncryptedSecret(encryptSecretForTest(t, f.serviceID.String(), callbackFlowClientSecret)),
		IssuerURI:   "https://github.com",
		Endpoints: model.OAuth2Endpoints{
			AuthorizeEndpoint: "https://github.com/login/oauth/authorize",
			TokenEndpoint:     provider.URL + "/token",
		},
		Scopes:    []model.OAuthScope{{ScopeValue: "repo", Description: "Repository access"}},
		CreatedAt: time.Now(),
		UpdatedAt: time.Now(),
	}))

	config := oauth2session.DefaultConfig()
	config.CallbackBaseURL = "https://broker.example.com"
	f.service = createOAuth2SessionService(t, serviceRepo, f.sessionRepo, f.sessionRepo, f.sessionRepo, newInMemoryGrantRepo(), f.encryption, createTestJWEKey(t), config)
	f.router = setupTestRouter(oauth2_sessions.NewHandler(f.service, slog.Default()))
	return f
}

func (f *callbackFlowFixture) serveToken(w http.ResponseWriter, r *http.Request) {
	if err := r.ParseForm(); err != nil {
		http.Error(w, err.Error(), http.StatusBadRequest)
		return
	}
	clientID, clientSecret, ok := r.BasicAuth()
	if !ok {
		clientID, clientSecret = r.PostForm.Get("client_id"), r.PostForm.Get("client_secret")
	}
	f.mu.Lock()
	f.requests = append(f.requests, tokenRequest{form: r.PostForm, clientID: clientID, clientSecret: clientSecret})
	f.mu.Unlock()

	w.Header().Set("Content-Type", "application/json")
	_ = json.NewEncoder(w).Encode(map[string]any{
		"access_token":  callbackFlowAccessToken,
		"refresh_token": callbackFlowRefreshToken,
		"token_type":    "Bearer",
		"expires_in":    3600,
		"scope":         "repo",
	})
}

func (f *callbackFlowFixture) tokenRequests() []tokenRequest {
	f.mu.Lock()
	defer f.mu.Unlock()
	return slices.Clone(f.requests)
}

// authorize starts the flow for principal and returns the provider authorization URL.
func (f *callbackFlowFixture) authorize(t *testing.T, principal id.Principal, redirectURI string) *url.URL {
	t.Helper()
	req := httptest.NewRequest(http.MethodGet, "/api/third-party/"+f.serviceID.String()+"/oauth2/authorize?redirect_uri="+url.QueryEscape(redirectURI), nil)
	req.Header.Set("X-Remote-User", principal.String())
	req.Host = "broker.example.com"
	w := httptest.NewRecorder()
	f.router.ServeHTTP(w, req)
	require.Equal(t, http.StatusFound, w.Code, w.Body.String())
	authURL, err := url.Parse(w.Header().Get("Location"))
	require.NoError(t, err)
	require.NotEmpty(t, authURL.Query().Get("state"))
	return authURL
}

// callback returns the response to the provider redirect that carries state and code.
func (f *callbackFlowFixture) callback(t *testing.T, principal id.Principal, state, code string) *httptest.ResponseRecorder {
	t.Helper()
	query := url.Values{"code": {code}, "state": {state}}
	req := httptest.NewRequest(http.MethodGet, "/api/third-party/"+f.serviceID.String()+"/oauth2/callback?"+query.Encode(), nil)
	req.Header.Set("X-Remote-User", principal.String())
	w := httptest.NewRecorder()
	f.router.ServeHTTP(w, req)
	return w
}

func (f *callbackFlowFixture) assertNoSession(t *testing.T, principal id.Principal) {
	t.Helper()
	session, err := f.sessionRepo.FindByPrincipalAndService(context.Background(), principal, f.serviceID)
	require.NoError(t, err)
	assert.Nil(t, session, "no session must be stored for %s", principal)
}

// pkceS256Challenge derives the S256 code challenge of RFC 7636 section 4.2 from verifier.
func pkceS256Challenge(verifier string) string {
	sum := sha256.Sum256([]byte(verifier))
	return base64.RawURLEncoding.EncodeToString(sum[:])
}

func createTestJWEKey(t *testing.T) jwk.Key {
	t.Helper()

	// Create a symmetric key for JWE
	key, err := jwk.Import[jwk.Key]([]byte("test-secret-key-must-be-32-bytes"))
	if err != nil {
		t.Fatalf("failed to create JWE key: %v", err)
	}

	// Set key metadata
	if err := key.Set(jwk.KeyIDKey, "test-key"); err != nil {
		t.Fatalf("failed to set key ID: %v", err)
	}
	if err := key.Set(jwk.AlgorithmKey, "A256GCM"); err != nil {
		t.Fatalf("failed to set algorithm: %v", err)
	}

	return key
}

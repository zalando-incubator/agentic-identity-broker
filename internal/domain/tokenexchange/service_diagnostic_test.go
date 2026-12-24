package tokenexchange

import (
	"context"
	"fmt"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"sync/atomic"
	"testing"
	"time"

	"github.com/agentic-identity-broker/agentic-identity-broker/internal/domain/consent"
	"github.com/agentic-identity-broker/agentic-identity-broker/internal/domain/id"
	"github.com/agentic-identity-broker/agentic-identity-broker/internal/domain/model"
	"github.com/agentic-identity-broker/agentic-identity-broker/internal/domain/oauth2session"
	"github.com/agentic-identity-broker/agentic-identity-broker/internal/domain/permissionset"
	storagedomain "github.com/agentic-identity-broker/agentic-identity-broker/internal/domain/storage"
	"github.com/agentic-identity-broker/agentic-identity-broker/tests/testutil/capabilitytest"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

type resolvingServiceRepository struct {
	MockServiceRepository
	gets atomic.Int32
}

func (r *resolvingServiceRepository) Get(context.Context, id.ServiceID) (*model.ThirdpartyOAuth2ProviderEntity, error) {
	r.gets.Add(1)
	return r.service, r.err
}

func TestExchange_ClassifiesFailuresForResolvedService(t *testing.T) {
	privateKey, keySet := generateTestRSAKeySet(t)
	for _, tc := range []struct {
		name   string
		code   string
		detail FailureDetail
		status int
		body   string
	}{
		{name: "no grant", code: "access_denied", detail: DetailGrantMissing},
		{name: "expired grant", code: "access_denied", detail: DetailGrantExpired},
		{name: "no session", code: "invalid_grant", detail: DetailSessionMissing},
		{name: "access token expired, no refresh token", code: "invalid_grant", detail: DetailAccessTokenExpired},
		{name: "stored refresh token rejected", code: "invalid_grant", detail: DetailRefreshRejected},
		{name: "client ID changed after the session", code: "invalid_grant", detail: DetailCredentialIdentityChanged},
		{name: "client-ID invalidation recorded at use", code: "invalid_grant", detail: DetailCredentialIdentityChanged},
		{name: "client-ID invalidation takes priority over a refresh rejection", code: "invalid_grant", detail: DetailCredentialIdentityChanged},
		{name: "service invalid_grant", code: "invalid_grant", detail: DetailRefreshRejected, status: 400, body: `{"error":"invalid_grant"}`},
		{name: "service rejects otherwise", code: "server_error", detail: DetailProviderUnavailable, status: 502, body: "unavailable"},
		{name: "service unreachable", code: "server_error", detail: DetailProviderUnavailable},
		{name: "insufficient scope", code: "invalid_grant", detail: DetailSessionScopeInsufficient},
		{name: "unresolved resource", code: "invalid_target", detail: DetailResourceUnregistered},
		{name: "success"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			agentID, svcID, psID := id.NewAgentID(), id.NewServiceID(), id.NewPermissionSetID()
			upstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
				if tc.status == 0 {
					t.Errorf("unexpected refresh request")
					w.WriteHeader(http.StatusInternalServerError)
					return
				}
				w.Header().Set("Content-Type", "application/json")
				w.WriteHeader(tc.status)
				_, _ = fmt.Fprint(w, tc.body)
			}))
			defer upstream.Close()
			if tc.name == "service unreachable" {
				upstream.Close()
			}
			repo := &resolvingServiceRepository{MockServiceRepository: MockServiceRepository{service: &model.ThirdpartyOAuth2ProviderEntity{
				ID: svcID, DisplayName: "Example Service", ClientID: "service-client",
				TokenEndpointAuthMethod: model.TokenEndpointAuthMethodNone, Secret: model.NewAbsentSecret(),
				ProtectedResources: []string{"https://api.example.com/resource"},
				Endpoints:          model.OAuth2Endpoints{TokenEndpoint: upstream.URL},
			}}}
			if tc.name == "unresolved resource" {
				repo.service = nil
				repo.err = NewResourceUnregisteredError()
			}
			agent := &storagedomain.Agent{ID: agentID, DisplayName: "Test Agent", PermissionSets: []storagedomain.AgentPermissionSetEntry{
				{PermissionSetID: psID, RequirementType: storagedomain.RequirementTypeOptional},
			}}
			agentRepo := &singleAgentRepo{agentID: agentID, agent: agent}
			future, past := time.Now().Add(time.Hour), time.Now().Add(-time.Hour)
			grantRepo := &MockGrantRepository{grant: &storagedomain.UserGrant{
				ID: id.NewGrantID(), AgentID: agentID, PrincipalKind: id.PrincipalKindHuman, Principal: "user@example.com", ValidUntil: &future,
				GrantedPermissionSets: []storagedomain.GrantedPermissionSetEntry{testCapabilities.Grant(psID, svcID)},
			}}
			if tc.name == "no grant" {
				grantRepo.grant = nil
			}
			if tc.name == "expired grant" {
				grantRepo.grant.ValidUntil = &past
			}
			psRepo := &MockPermissionSetRepository{psMap: map[id.PermissionSetID]*storagedomain.PermissionSet{psID: {
				ID: psID, Name: "Test Permission Set", Capabilities: testCapabilities.Entries(psID, capabilitytest.ServiceScope{ServiceID: svcID, Scopes: []string{"repo"}, RequirementType: storagedomain.RequirementTypeOptional}),
			}}}
			sessionRepo := &MockSessionRepository{session: &storagedomain.UserSession{
				ID: id.NewSessionID(), PrincipalKind: id.PrincipalKindHuman, Principal: "user@example.com", ServiceID: svcID,
				EncryptedAccessToken: []byte("access-token"), TokenType: "Bearer", Scope: []string{"repo"}, AccessTokenExpiresAt: &future,
			}}
			switch tc.name {
			case "no session":
				sessionRepo.session = nil
			case "access token expired, no refresh token":
				sessionRepo.session.AccessTokenExpiresAt = &past
			case "stored refresh token rejected", "service invalid_grant", "service rejects otherwise", "service unreachable":
				sessionRepo.session.AccessTokenExpiresAt = &past
				sessionRepo.session.EncryptedRefreshToken = []byte("refresh-token")
				if tc.name == "stored refresh token rejected" {
					sessionRepo.session.RefreshRejectedAt = &past
				}
			case "insufficient scope":
				sessionRepo.session.Scope = []string{}
			case "client ID changed after the session":
				sessionRepo.session.EncryptedRefreshToken = []byte("refresh-token")
				sessionRepo.session.ClientIdentitySuperseded = true
			case "client-ID invalidation recorded at use":
				sessionRepo.session.AccessTokenExpiresAt = &past
				sessionRepo.session.EncryptedRefreshToken = []byte("refresh-token")
				sessionRepo.session.ClientIDInvalidatedAt = &past
			case "client-ID invalidation takes priority over a refresh rejection":
				sessionRepo.session.EncryptedRefreshToken = []byte("refresh-token")
				sessionRepo.session.RefreshRejectedAt = &past
				sessionRepo.session.ClientIdentitySuperseded = true
			}
			thirdpartyService := newTestProviderService(repo)
			sessionConfig := oauth2session.DefaultConfig()
			sessionConfig.CallbackBaseURL = "https://broker.example.com/"
			sessionService := oauth2session.NewOAuth2SessionService(thirdpartyService, sessionRepo, sessionRepo, sessionRepo, nil, nil, &MockEncryption{}, &http.Client{Timeout: time.Second}, nil, sessionConfig, slog.Default())
			jwtValidator, err := NewJWTValidator(&MockJWKSProvider{keySet: keySet}, "https://auth.example.com", "agentic-identity-broker", 60)
			require.NoError(t, err)
			celEvaluator, err := NewCELEvaluator(CELEvaluatorConfig{
				PrincipalExpression: "subject_token.sub", AgentIDExpression: "subject_token.azp",
				AuthorizationExpression: "true", EvaluationTimeout: 100 * time.Millisecond,
			})
			require.NoError(t, err)
			svc := &TokenExchangeService{
				capabilities: testCapabilities,
				jwtValidator: jwtValidator, celEvaluator: celEvaluator, providerService: thirdpartyService,
				oauth2SessionService: sessionService, agentRepository: agentRepo,
				consentService:       consent.NewService(agentRepo, thirdpartyService, grantRepo, grantRepo, nil, nil, nil, nil, slog.Default()),
				permissionSetService: permissionset.NewPermissionSetService(psRepo, grantRepo, slog.Default()),
			}
			claims := map[string]interface{}{
				"iss": "https://auth.example.com", "aud": "agentic-identity-broker", "sub": "user@example.com",
				"azp": agentID.String(), "exp": future.Unix(), "iat": time.Now().Unix(),
			}
			req := NewTokenExchangeRequest(TokenExchangeGrantType, signServiceTestJWT(t, privateKey, claims), AccessTokenType,
				signServiceTestJWT(t, privateKey, claims), JWTBearerType, "https://api.example.com/resource", "")
			response, err := svc.Exchange(context.Background(), req)
			serviceRef := ServiceRef{ID: svcID}
			if tc.code == "" {
				require.NoError(t, err)
				assert.Equal(t, serviceRef, response.Service)
				assert.Zero(t, repo.gets.Load(), "the session release uses the resolved entity and reads no second service entity")
				return
			}
			require.Error(t, err)
			tokenErr, ok := err.(*TokenExchangeError)
			require.True(t, ok, "error must be *TokenExchangeError, got %T: %v", err, err)
			assert.Equal(t, tc.code, tokenErr.Code())
			assert.Equal(t, tc.detail, tokenErr.Diagnostic().Detail())
			if tc.detail == DetailGrantMissing || tc.detail == DetailGrantExpired {
				assert.Nil(t, response)
				assert.Equal(t, http.StatusForbidden, tokenErr.HTTPStatus())
				assert.Equal(t, StageGrantAuthorization, tokenErr.Diagnostic().Stage())
				assert.Equal(t, OutcomeAuthorizationDenied, tokenErr.Diagnostic().Outcome())
				assert.Equal(t, RecoveryReconsent, tokenErr.Diagnostic().RecoveryAction())
				assert.Equal(t, TargetConsent, tokenErr.Diagnostic().RecoveryTarget())
				assert.Equal(t, "https://broker.example.com/agents/"+agentID.String(), tokenErr.ErrorURI())
				assert.Zero(t, sessionRepo.findByPrincipalAndServiceCalls, "consent denial must precede session lookup")
			}
			if tc.detail == DetailCredentialIdentityChanged {
				assert.Nil(t, response)
				assert.Equal(t, http.StatusBadRequest, tokenErr.HTTPStatus())
				assert.Equal(t, StageSessionLookup, tokenErr.Diagnostic().Stage())
				assert.Equal(t, OutcomeReauthRequired, tokenErr.Diagnostic().Outcome())
				assert.Equal(t, RecoveryReauthenticate, tokenErr.Diagnostic().RecoveryAction())
				assert.Equal(t, TargetProviderSession, tokenErr.Diagnostic().RecoveryTarget())
				assert.Equal(t, "https://broker.example.com/api/third-party/"+svcID.String()+"/oauth2/authorize?redirect_uri=https%3A%2F%2Fbroker.example.com%2Fsessions%2F"+svcID.String(), tokenErr.ErrorURI())
				assert.Equal(t, "https://broker.example.com/sessions/"+svcID.String(), tokenErr.Scope())
			}
			if tc.name == "unresolved resource" {
				serviceRef = ServiceRef{}
			}
			assert.Equal(t, serviceRef, tokenErr.Service())
		})
	}
}

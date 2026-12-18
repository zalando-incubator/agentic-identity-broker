package oauth2_sessions

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/go-chi/chi/v5"
	"github.com/lestrrat-go/jwx/v4/jwk"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/agentic-identity-broker/agentic-identity-broker/internal/adapters/http/middleware"
	"github.com/agentic-identity-broker/agentic-identity-broker/internal/domain/id"
	domjwe "github.com/agentic-identity-broker/agentic-identity-broker/internal/domain/jwe"
	"github.com/agentic-identity-broker/agentic-identity-broker/internal/domain/model"
	"github.com/agentic-identity-broker/agentic-identity-broker/internal/domain/oauth2session"
	"github.com/agentic-identity-broker/agentic-identity-broker/internal/domain/storage"
	"github.com/agentic-identity-broker/agentic-identity-broker/internal/domain/thirdparty"
	"github.com/agentic-identity-broker/agentic-identity-broker/internal/ports"
	"github.com/agentic-identity-broker/agentic-identity-broker/internal/testutil"
)

type forceRefreshSessionRepository struct {
	ports.UserSessionRepository
	session *storage.UserSession
	err     error
}

func (r *forceRefreshSessionRepository) FindByPrincipalAndService(context.Context, id.Principal, id.ServiceID) (*storage.UserSession, error) {
	if r.err != nil {
		return nil, r.err
	}
	session := *r.session
	return &session, nil
}

// reconnectedRefreshRepository locks the session that a reconnect stored after the refresh read
// the previous one.
type reconnectedRefreshRepository struct {
	replacement *storage.UserSession
}

func (r reconnectedRefreshRepository) WithLockedSession(ctx context.Context, _ id.Principal, _ id.ServiceID, refresh func(context.Context, *storage.UserSession) (bool, error)) (*storage.UserSession, error) {
	current := *r.replacement
	if _, err := refresh(ctx, &current); err != nil {
		return nil, err
	}
	return &current, nil
}

type forceRefreshProviderRepository struct {
	ports.ThirdpartyOAuth2ProviderRepository
	provider *model.ThirdpartyOAuth2ProviderEntity
}

func (r *forceRefreshProviderRepository) Get(context.Context, id.ServiceID) (*model.ThirdpartyOAuth2ProviderEntity, error) {
	provider := *r.provider
	return &provider, nil
}

// unusedBranchKeys satisfies the constructor; a public client never reaches branch keys.
type unusedBranchKeys struct {
	ports.BranchKeyManager
}

func TestRefreshSession_LogsEachFailureOnceAtItsLevel(t *testing.T) {
	for _, tc := range []struct {
		name       string
		readErr    error
		wantLevel  string
		wantDetail oauth2session.ErrorDetail
	}{
		{name: "reconnect during refresh", wantLevel: "WARN", wantDetail: oauth2session.DetailSessionChanged},
		{name: "repository failure", readErr: errors.New("connection refused"), wantLevel: "ERROR", wantDetail: oauth2session.DetailRepositoryUnavailable},
	} {
		t.Run(tc.name, func(t *testing.T) {
			principal := id.Principal("owner@example.com")
			serviceID := id.NewServiceID()
			expiry := time.Now().Add(time.Hour)
			previous := &storage.UserSession{
				ID: id.NewSessionID(), PrincipalKind: id.PrincipalKindHuman, Principal: principal, ServiceID: serviceID, CallbackID: "callback-a",
				EncryptedAccessToken: []byte("access-a"), EncryptedRefreshToken: []byte("refresh-a"),
				TokenType: "Bearer", AccessTokenExpiresAt: &expiry,
				EncryptionContext: storage.EncryptionContext{ServiceID: serviceID},
			}
			reconnected := *previous
			reconnected.CallbackID = "callback-b"
			reconnected.EncryptedAccessToken = []byte("access-b")
			provider := &model.ThirdpartyOAuth2ProviderEntity{
				ID: serviceID, TokenEndpointAuthMethod: model.TokenEndpointAuthMethodNone,
				Endpoints: model.OAuth2Endpoints{TokenEndpoint: "https://provider.example.com/token"},
			}

			var logs bytes.Buffer
			logger := slog.New(slog.NewJSONHandler(&logs, nil))
			key, err := jwk.Import[jwk.Key]([]byte("test-secret-key-must-be-32-bytes"))
			require.NoError(t, err)
			require.NoError(t, key.Set(jwk.KeyIDKey, "test-key"))
			require.NoError(t, key.Set(jwk.AlgorithmKey, "A256GCM"))
			encryption := testutil.NewTestEncryptionAdapter(t)
			providers := thirdparty.NewThirdpartyOAuth2ProviderService(&forceRefreshProviderRepository{provider: provider}, encryption, unusedBranchKeys{}, nil, false, logger)
			service := oauth2session.NewOAuth2SessionService(
				providers, &forceRefreshSessionRepository{session: previous, err: tc.readErr}, nil, reconnectedRefreshRepository{replacement: &reconnected},
				nil, nil, encryption, &http.Client{}, domjwe.New(key), oauth2session.DefaultConfig(), logger,
			)
			router := chi.NewRouter()
			router.Use(middleware.OptionalPrincipalMiddleware(ports.AuthenticationConfig{
				Preauth: ports.PreauthConfig{PrincipalHeaderName: "X-Remote-User"},
			}, nil, logger))
			router.Post("/api/third-party/{serviceId}/session/refresh", NewHandler(service, logger).RefreshSession)

			request := httptest.NewRequest(http.MethodPost, "/api/third-party/"+serviceID.String()+"/session/refresh", nil)
			request.Header.Set("X-Remote-User", principal.String())
			response := httptest.NewRecorder()
			router.ServeHTTP(response, request)

			require.Equal(t, http.StatusInternalServerError, response.Code)
			assert.JSONEq(t, `{"error":"internal_error","message":"failed to refresh session"}`, response.Body.String())
			var failures []map[string]any
			for _, line := range strings.Split(strings.TrimSpace(logs.String()), "\n") {
				var record map[string]any
				require.NoError(t, json.Unmarshal([]byte(line), &record))
				if record["level"] == "WARN" || record["level"] == "ERROR" {
					failures = append(failures, record)
				}
			}
			require.Len(t, failures, 1, "the failure is logged once, by the layer that handles it: %s", logs.String())
			assert.Equal(t, tc.wantLevel, failures[0]["level"])
			assert.Contains(t, logs.String(), `"failure_detail":"`+string(tc.wantDetail)+`"`)
		})
	}
}

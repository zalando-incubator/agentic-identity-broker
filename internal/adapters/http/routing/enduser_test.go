package routing_test

import (
	"bytes"
	"context"
	"encoding/json"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/lestrrat-go/jwx/v4/jwk"

	httpadapter "github.com/agentic-identity-broker/agentic-identity-broker/internal/adapters/http"
	enduserhttp "github.com/agentic-identity-broker/agentic-identity-broker/internal/adapters/http/enduser"
	"github.com/agentic-identity-broker/agentic-identity-broker/internal/adapters/http/oauth2_sessions"
	"github.com/agentic-identity-broker/agentic-identity-broker/internal/adapters/http/routing"
	"github.com/agentic-identity-broker/agentic-identity-broker/internal/app"
	"github.com/agentic-identity-broker/agentic-identity-broker/internal/domain/id"
	"github.com/agentic-identity-broker/agentic-identity-broker/internal/domain/model"
	"github.com/agentic-identity-broker/agentic-identity-broker/internal/domain/principal"
	"github.com/agentic-identity-broker/agentic-identity-broker/internal/domain/security"
	domainstorage "github.com/agentic-identity-broker/agentic-identity-broker/internal/domain/storage"
	"github.com/agentic-identity-broker/agentic-identity-broker/internal/domain/tokenexchange"
	"github.com/agentic-identity-broker/agentic-identity-broker/internal/ports"
	"github.com/agentic-identity-broker/agentic-identity-broker/tests/e2e/fixtures"
	"github.com/agentic-identity-broker/agentic-identity-broker/tests/testutil/capabilitytest"
	"github.com/go-chi/chi/v5"
	"github.com/stretchr/testify/require"
)

type mockJWKSPublisher struct{}

func (m *mockJWKSPublisher) PublishJWKS(_ context.Context) (jwk.Set, error) {
	return jwk.NewSet(), nil
}

func TestSetupEnduserRoutes_ConsentAllowsSameOriginPost(t *testing.T) {
	t.Parallel()

	router, testAgentID := newEnduserConsentRouter(t)

	postReq := newGrantRequest(t, testAgentID)
	postReq.Header.Set("Content-Type", "application/json")
	postReq.Header.Set("X-Remote-User", "user@example.com")
	postReq.Header.Set("Sec-Fetch-Site", "same-origin")

	postResp := httptest.NewRecorder()
	router.ServeHTTP(postResp, postReq)

	require.Equal(t, http.StatusCreated, postResp.Code)
}

func TestSetupEnduserRoutes_ConsentRejectsCrossSitePost(t *testing.T) {
	t.Parallel()

	router, testAgentID := newEnduserConsentRouter(t)

	postReq := newGrantRequest(t, testAgentID)
	postReq.Header.Set("Content-Type", "application/json")
	postReq.Header.Set("X-Remote-User", "user@example.com")
	postReq.Header.Set("Sec-Fetch-Site", "cross-site")

	postResp := httptest.NewRecorder()
	router.ServeHTTP(postResp, postReq)

	require.Equal(t, http.StatusForbidden, postResp.Code)
}

func TestSetupEnduserRoutes_PanicsWhenOAuth2RoutesConfiguredWithoutJWKSHandler(t *testing.T) {
	router := chi.NewRouter()

	require.PanicsWithValue(t,
		"BUG: JWKS handler required when OAuth2 routes are enabled",
		func() {
			routing.SetupEnduserRoutes(router, &app.EnduserHandlers{
				OAuth2Metadata: &enduserhttp.OAuth2MetadataHandler{},
			}, routing.EnduserRouteConfig{})
		},
	)
}

func TestSetupEnduserRoutes_ConsentRejectsCrossOriginPost(t *testing.T) {
	t.Parallel()

	router, testAgentID := newEnduserConsentRouter(t)

	postReq := newGrantRequest(t, testAgentID)
	postReq.Header.Set("Content-Type", "application/json")
	postReq.Header.Set("X-Remote-User", "user@example.com")
	postReq.Header.Set("Origin", "https://evil.example.com")
	postReq.Host = "broker.example.com"

	postResp := httptest.NewRecorder()
	router.ServeHTTP(postResp, postReq)

	require.Equal(t, http.StatusForbidden, postResp.Code)
}

func TestSetupEnduserRoutes_ConsentAllowsNonBrowserPost(t *testing.T) {
	t.Parallel()

	router, testAgentID := newEnduserConsentRouter(t)

	postReq := newGrantRequest(t, testAgentID)
	postReq.Header.Set("Content-Type", "application/json")
	postReq.Header.Set("X-Remote-User", "user@example.com")
	// No Sec-Fetch-Site or Origin headers — non-browser client

	postResp := httptest.NewRecorder()
	router.ServeHTTP(postResp, postReq)

	require.Equal(t, http.StatusCreated, postResp.Code)
}

func TestSetupEnduserRoutes_DoesNotRedirectLegacyConsentViews(t *testing.T) {
	t.Parallel()

	router, _ := newEnduserConsentRouter(t)

	for _, path := range []string{"/consent", "/consent/oauth2/sessions?error=x"} {
		req := httptest.NewRequest(http.MethodGet, path, nil)
		rec := httptest.NewRecorder()
		router.ServeHTTP(rec, req)

		require.Equal(t, http.StatusOK, rec.Code, path)
		require.Empty(t, rec.Header().Get("Location"), path)
	}
}

func TestSetupEnduserRoutes_ReservesProtocolNamespaces(t *testing.T) {
	t.Parallel()

	router, _ := newEnduserConsentRouter(t)

	cases := []struct {
		name   string
		method string
		path   string
		status int
	}{
		{name: "SPA view", method: http.MethodGet, path: "/agents/abc", status: http.StatusOK},
		{name: "SPA view HEAD", method: http.MethodHead, path: "/agents/abc", status: http.StatusOK},
		{name: "unknown API route", method: http.MethodGet, path: "/api/not-a-route", status: http.StatusNotFound},
		{name: "unknown OAuth2 route", method: http.MethodGet, path: "/oauth2/not-a-route", status: http.StatusNotFound},
		{name: "unknown discovery route", method: http.MethodGet, path: "/.well-known/not-a-route", status: http.StatusNotFound},
		{name: "unknown health route", method: http.MethodGet, path: "/health/not-a-route", status: http.StatusNotFound},
		{name: "disabled AuthZEN discovery", method: http.MethodGet, path: "/.well-known/authzen-configuration", status: http.StatusNotFound},
		{name: "disabled AuthZEN evaluation", method: http.MethodPost, path: "/access/v1/evaluation", status: http.StatusNotFound},
		{name: "reserved access namespace GET", method: http.MethodGet, path: "/access/v1/evaluation", status: http.StatusNotFound},
		{name: "unsupported OAuth2 method", method: http.MethodPost, path: "/oauth2/authorize", status: http.StatusMethodNotAllowed},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			req := httptest.NewRequest(tc.method, tc.path, nil)
			req.Header.Set("X-Remote-User", "user@example.com")
			rec := httptest.NewRecorder()

			router.ServeHTTP(rec, req)

			require.Equal(t, tc.status, rec.Code)
		})
	}
}

func TestSetupEnduserRoutes_ApprovalBrowserRoutesRequirePrincipal(t *testing.T) {
	t.Parallel()

	router, _ := newEnduserConsentRouter(t)

	missingPrincipalReq := httptest.NewRequest(http.MethodGet, "/api/approvals/pending", nil)
	missingPrincipalResp := httptest.NewRecorder()
	router.ServeHTTP(missingPrincipalResp, missingPrincipalReq)
	require.Equal(t, http.StatusUnauthorized, missingPrincipalResp.Code)

	authenticatedReq := httptest.NewRequest(http.MethodGet, "/api/approvals/pending", nil)
	authenticatedReq.Header.Set("X-Remote-User", "user@example.com")
	authenticatedResp := httptest.NewRecorder()
	router.ServeHTTP(authenticatedResp, authenticatedReq)
	require.Equal(t, http.StatusOK, authenticatedResp.Code)
}

func TestSetupEnduserRoutes_ActivityRequiresPrincipal(t *testing.T) {
	t.Parallel()

	for name, test := range map[string]struct {
		ledgerEnabled bool
		status        int
		body          string
	}{
		"ledger enabled":  {ledgerEnabled: true, status: http.StatusOK, body: `{"data":[]}`},
		"ledger disabled": {status: http.StatusNotFound, body: `{"error":"not found","message":"activity is not available"}`},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()

			cfg := routingTestConfig()
			cfg.DomainEvents = ports.DomainEventsConfig{
				Enabled:      test.ledgerEnabled,
				WriteTimeout: time.Second,
				Retention:    ports.DomainEventsRetentionConfig{Period: 24 * time.Hour, Interval: time.Hour, BatchSize: 1000},
			}
			router, _ := newEnduserRouter(t, cfg)

			for _, target := range []string{"/api/me/activity", "/api/me/activity?foo=1"} {
				anonymous := httptest.NewRecorder()
				router.ServeHTTP(anonymous, httptest.NewRequest(http.MethodGet, target, nil))
				require.Equal(t, http.StatusUnauthorized, anonymous.Code, target)
				var middlewareBody map[string]string
				require.NoError(t, json.Unmarshal(anonymous.Body.Bytes(), &middlewareBody))
				require.NotEmpty(t, middlewareBody["error"])
				require.NotContains(t, middlewareBody, "message", "the principal middleware answers before the handler")
			}

			authenticatedReq := httptest.NewRequest(http.MethodGet, "/api/me/activity", nil)
			authenticatedReq.Header.Set("X-Remote-User", "user@example.com")
			authenticated := httptest.NewRecorder()
			router.ServeHTTP(authenticated, authenticatedReq)
			require.Equal(t, test.status, authenticated.Code, authenticated.Body.String())
			require.JSONEq(t, test.body, authenticated.Body.String())
			require.Equal(t, "no-store", authenticated.Header().Get("Cache-Control"))

			for _, method := range []string{http.MethodPost, http.MethodPut, http.MethodDelete, http.MethodPatch} {
				writeReq := httptest.NewRequest(method, "/api/me/activity", nil)
				writeReq.Header.Set("X-Remote-User", "user@example.com")
				write := httptest.NewRecorder()
				router.ServeHTTP(write, writeReq)
				require.Equal(t, http.StatusMethodNotAllowed, write.Code, method)
			}
		})
	}
}

func TestSetupEnduserRoutes_ApprovalMutationsRejectCrossOriginPost(t *testing.T) {
	t.Parallel()

	router, _ := newEnduserConsentRouter(t)
	for _, action := range []string{"approve", "deny", "revoke"} {
		t.Run(action, func(t *testing.T) {
			req := httptest.NewRequest(http.MethodPost, "/api/approvals/00000000-0000-0000-0000-000000000000/"+action, nil)
			req.Header.Set("X-Remote-User", "user@example.com")
			req.Header.Set("Origin", "https://evil.example.com")
			req.Host = "broker.example.com"

			resp := httptest.NewRecorder()
			router.ServeHTTP(resp, req)
			require.Equal(t, http.StatusForbidden, resp.Code)
		})
	}
}

func newEnduserConsentRouter(t *testing.T) (http.Handler, string) {
	t.Helper()
	return newEnduserRouter(t, routingTestConfig())
}

func newEnduserRouter(t *testing.T, cfg *ports.Config) (http.Handler, string) {
	t.Helper()

	logger := slog.Default()
	staticPath := t.TempDir()
	require.NoError(t, os.WriteFile(filepath.Join(staticPath, "index.html"), []byte("<!doctype html><title>test</title>"), 0o600))

	testAgent := fixtures.ValidAgent()
	store := newRoutingStorage(t, routingStorageSeed{
		agent: testAgent,
		provider: &model.ThirdpartyOAuth2ProviderEntity{
			ID: fixtures.PlaceholderServiceID, DisplayName: "Router test provider", ClientID: "router-test-client",
			Secret: model.NewEncryptedSecret([]byte("opaque-credential")), IssuerURI: "https://provider.example.test",
		},
		set: placeholderPermissionSet("Router Permission Set", "Permission set for consent route tests"),
		session: &domainstorage.UserSession{
			ID:                   id.NewSessionID(),
			PrincipalKind:        id.PrincipalKindHuman,
			Principal:            id.Principal("user@example.com"),
			ServiceID:            fixtures.PlaceholderServiceID,
			EncryptedAccessToken: []byte("opaque-test-token"),
			TokenType:            "Bearer",
			EncryptionContext:    domainstorage.EncryptionContext{ServiceID: fixtures.PlaceholderServiceID},
		},
	})

	application, err := app.NewBuilder().
		WithConfig(cfg).
		WithStorage(store).
		WithLogger(logger).
		WithStaticWebResourcesPath(staticPath).
		WithJWKSPublisher(&mockJWKSPublisher{}).
		Build()
	require.NoError(t, err)
	t.Cleanup(func() {
		if application.Shutdown != nil {
			require.NoError(t, application.Shutdown(context.Background()))
		}
	})

	router := httpadapter.NewHandler(
		httpadapter.ServerConfig{
			Authentication: application.Config.Server.EndUser.Authentication,
		},
		func(r chi.Router) {
			routing.SetupEnduserRoutes(r, application.EnduserHandlers, routing.EnduserRouteConfig{
				Authentication:               application.Config.Server.EndUser.Authentication,
				Logger:                       application.Logger,
				ApprovalRequestAuthenticator: application.ApprovalRequestAuthenticator,
				CORS:                         application.Config.Server.EndUser.CORS,
				Telemetry:                    application.Config.Telemetry,
			})
		},
		logger,
	)

	return router, testAgent.ID.String()
}

// placeholderPermissionSet returns the placeholder permission set with one optional
// capability on the placeholder service, defined in routingCapabilities.
func placeholderPermissionSet(name, description string) *domainstorage.PermissionSet {
	permissionSet := routingCapabilities.Set(fixtures.PlaceholderPermissionSetID, name, capabilitytest.ServiceScope{
		ServiceID:       fixtures.PlaceholderServiceID,
		RequirementType: domainstorage.RequirementTypeOptional,
	})
	permissionSet.Description = description
	return permissionSet
}

func newGrantRequest(t *testing.T, agentID string) *http.Request {
	t.Helper()

	postBody, err := json.Marshal(map[string]any{
		"granted_permission_sets": map[string][]string{
			fixtures.PlaceholderPermissionSetID.String(): {fixtures.PlaceholderServiceID.String()},
		},
	})
	require.NoError(t, err)

	return httptest.NewRequest(
		http.MethodPost,
		"/api/consent/agents/"+agentID+"/grants",
		bytes.NewReader(postBody),
	)
}

func TestSetupEnduserRoutes_RegistersAuthZENRoutesOnlyWithHandlers(t *testing.T) {
	t.Parallel()

	evaluator := &countingEvaluator{}
	router := chi.NewRouter()
	routing.SetupEnduserRoutes(router, &app.EnduserHandlers{
		AuthZENConfiguration: enduserhttp.NewAuthZENConfigurationHandler("https://broker.example.com"),
		AuthZENEvaluation:    &enduserhttp.AuthZENEvaluationHandler{Evaluator: evaluator},
	}, routing.EnduserRouteConfig{Logger: slog.Default()})

	discovery := httptest.NewRecorder()
	router.ServeHTTP(discovery, httptest.NewRequest(http.MethodGet, "/.well-known/authzen-configuration", nil))
	require.Equal(t, http.StatusOK, discovery.Code)
	require.JSONEq(t, `{"policy_decision_point":"https://broker.example.com","access_evaluation_endpoint":"https://broker.example.com/access/v1/evaluation"}`, discovery.Body.String())

	evaluation := httptest.NewRecorder()
	router.ServeHTTP(evaluation, httptest.NewRequest(http.MethodPost, "/access/v1/evaluation", nil))
	require.Equal(t, http.StatusUnauthorized, evaluation.Code, "the route must reach the evaluation handler, which requires a bearer assertion")
	require.Zero(t, evaluator.calls.Load())

	withoutBrowserPrincipal := httptest.NewRequest(http.MethodPost, "/access/v1/evaluation", strings.NewReader(`{"subject":{"type":"urn:ietf:params:oauth:token-type:jwt","id":"s"},
		"action":{"name":"urn:ietf:params:oauth:grant-type:token-exchange"},
		"resource":{"type":"protected_resource","id":"https://api.example.com/repos"}}`))
	withoutBrowserPrincipal.Header.Set("Content-Type", "application/json")
	withoutBrowserPrincipal.Header.Set("Authorization", "Bearer assertion")
	router.ServeHTTP(httptest.NewRecorder(), withoutBrowserPrincipal)
	require.Equal(t, int32(1), evaluator.calls.Load(), "a bearer evaluation without a browser principal must reach the evaluator")

	wrongMethod := httptest.NewRecorder()
	router.ServeHTTP(wrongMethod, httptest.NewRequest(http.MethodGet, "/access/v1/evaluation", nil))
	require.Equal(t, http.StatusMethodNotAllowed, wrongMethod.Code)
}

// countingEvaluator records how many evaluations reached it and denies each one.
type countingEvaluator struct {
	calls atomic.Int32
}

func (e *countingEvaluator) Evaluate(context.Context, tokenexchange.AccessEvaluationRequest, string) tokenexchange.GrantDecision {
	e.calls.Add(1)
	return tokenexchange.GrantDecision{Kind: tokenexchange.DecisionDeny, Detail: tokenexchange.DetailGrantMissing,
		Diagnostic: tokenexchange.NewDiagnostic(tokenexchange.StageGrantAuthorization, tokenexchange.DetailGrantMissing)}
}

// finalizingEvaluator finalizes the verified subject as the shared resolver does.
type finalizingEvaluator struct{}

func (finalizingEvaluator) Evaluate(ctx context.Context, _ tokenexchange.AccessEvaluationRequest, _ string) tokenexchange.GrantDecision {
	security.FinalizeCaptureHolder(ctx, id.Principal("alice@example.com"), "gateway")
	return tokenexchange.GrantDecision{Kind: tokenexchange.DecisionDeny, Detail: tokenexchange.DetailGrantMissing,
		Diagnostic: tokenexchange.NewDiagnostic(tokenexchange.StageGrantAuthorization, tokenexchange.DetailGrantMissing)}
}

func TestSetupEnduserRoutes_AuthZENRouteAuditUsesFinalizedIdentity(t *testing.T) {
	t.Parallel()
	body := `{"subject":{"type":"urn:ietf:params:oauth:token-type:jwt","id":"s"},
		"action":{"name":"urn:ietf:params:oauth:grant-type:token-exchange"},
		"resource":{"type":"protected_resource","id":"https://api.example.com/repos"}}`
	for _, tt := range []struct {
		name             string
		requestPrincipal id.Principal
		bearer           bool
		want             string
	}{
		{name: "verified subject replaces the request principal", requestPrincipal: "bob@example.com", bearer: true, want: "alice@example.com"},
		{name: "early failure keeps the request principal", requestPrincipal: "bob@example.com", want: "bob@example.com"},
		{name: "early failure without a request principal is anonymous", want: security.AnonymousActor},
	} {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			var logs bytes.Buffer
			router := chi.NewRouter()
			routing.SetupEnduserRoutes(router, &app.EnduserHandlers{
				AuthZENEvaluation: &enduserhttp.AuthZENEvaluationHandler{Evaluator: finalizingEvaluator{}},
			}, routing.EnduserRouteConfig{Logger: slog.New(slog.NewJSONHandler(&logs, nil))})
			req := httptest.NewRequest(http.MethodPost, "/access/v1/evaluation", strings.NewReader(body))
			req.Header.Set("Content-Type", "application/json")
			if tt.bearer {
				req.Header.Set("Authorization", "Bearer assertion")
			}
			ctx := security.WithCaptureHolder(req.Context(), security.NewCaptureHolder(security.TransportCapture{}))
			if tt.requestPrincipal != "" {
				ctx = principal.WithPrincipal(ctx, tt.requestPrincipal)
			}

			rec := httptest.NewRecorder()
			router.ServeHTTP(rec, req.WithContext(ctx))

			var record map[string]any
			require.NoError(t, json.Unmarshal(logs.Bytes(), &record))
			require.Equal(t, "tokenexchange.access_evaluation_request.completed", record["event"])
			require.Equal(t, http.MethodPost, record["method"])
			require.Equal(t, "/access/v1/evaluation", record["path"])
			require.EqualValues(t, rec.Code, record["status"])
			require.Equal(t, tt.want, record["principal"], "the route audit must name the finalized resource owner")
		})
	}
}

func thirdPartySessionRoutes(t *testing.T, handlers *app.EnduserHandlers) []string {
	t.Helper()

	router := chi.NewRouter()
	routing.SetupEnduserRoutes(router, handlers, routing.EnduserRouteConfig{
		Authentication: ports.AuthenticationConfig{Preauth: ports.PreauthConfig{PrincipalHeaderName: "X-Remote-User"}},
		Logger:         slog.Default(),
	})
	var routes []string
	require.NoError(t, chi.Walk(router, func(method, route string, _ http.Handler, _ ...func(http.Handler) http.Handler) error {
		// chi.Walk keeps the wildcard of the authenticated subrouter, which is mounted at "/".
		route = strings.ReplaceAll(route, "/*/", "/")
		if strings.HasPrefix(route, "/api/third-party/") {
			routes = append(routes, method+" "+route)
		}
		return nil
	}))
	return routes
}

func TestSetupEnduserRoutes_RegistersThirdPartySessionRoutesOnlyWithHandler(t *testing.T) {
	t.Parallel()

	require.ElementsMatch(t, []string{
		"GET /api/third-party/sessions",
		"GET /api/third-party/sessions/{service}",
		"GET /api/third-party/{serviceId}/oauth2/authorize",
		"POST /api/third-party/{serviceId}/oauth2/authorize",
		"GET /api/third-party/{serviceId}/oauth2/callback",
		"GET /api/third-party/{serviceId}/session",
		"DELETE /api/third-party/{serviceId}/session",
		"POST /api/third-party/{serviceId}/session/refresh",
	}, thirdPartySessionRoutes(t, &app.EnduserHandlers{OAuth2Sessions: oauth2_sessions.NewHandler(nil, slog.Default())}))

	require.Empty(t, thirdPartySessionRoutes(t, &app.EnduserHandlers{}))
}

func TestSetupEnduserRoutes_ThirdPartyAuthorizeRejectsCrossSitePost(t *testing.T) {
	t.Parallel()

	router := chi.NewRouter()
	routing.SetupEnduserRoutes(router, &app.EnduserHandlers{OAuth2Sessions: oauth2_sessions.NewHandler(nil, slog.Default())}, routing.EnduserRouteConfig{
		Authentication: ports.AuthenticationConfig{Preauth: ports.PreauthConfig{PrincipalHeaderName: "X-Remote-User"}},
		Logger:         slog.Default(),
	})

	request := httptest.NewRequest(http.MethodPost, "/api/third-party/"+fixtures.PlaceholderServiceID.String()+"/oauth2/authorize", nil)
	request.Header.Set("X-Remote-User", "user@example.com")
	request.Header.Set("Sec-Fetch-Site", "cross-site")
	response := httptest.NewRecorder()
	router.ServeHTTP(response, request)

	require.Equal(t, http.StatusForbidden, response.Code)
}

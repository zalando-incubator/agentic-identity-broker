package routing_test

import (
	"context"
	"encoding/json"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/go-chi/chi/v5"
	"github.com/stretchr/testify/require"

	brokerhttp "github.com/agentic-identity-broker/agentic-identity-broker/internal/adapters/http"
	"github.com/agentic-identity-broker/agentic-identity-broker/internal/adapters/http/middleware"
	"github.com/agentic-identity-broker/agentic-identity-broker/internal/adapters/http/routing"
	"github.com/agentic-identity-broker/agentic-identity-broker/internal/app"
	"github.com/agentic-identity-broker/agentic-identity-broker/internal/domain/id"
	"github.com/agentic-identity-broker/agentic-identity-broker/internal/domain/principal"
	"github.com/agentic-identity-broker/agentic-identity-broker/internal/ports"
	"github.com/agentic-identity-broker/agentic-identity-broker/tests/e2e/fixtures"
	"github.com/agentic-identity-broker/agentic-identity-broker/tests/e2e/helpers"
)

func TestSetupAdminRoutes_RequestSecurity(t *testing.T) {
	t.Parallel()

	cases := []struct {
		name        string
		host        string
		contentType string
		origin      string
		fetchSite   string
		status      int
	}{
		{name: "non-browser JSON", host: "admin.example.com:14000", contentType: "application/json", status: http.StatusCreated},
		{name: "same-origin browser", host: "admin.example.com:14000", contentType: "application/json", origin: "https://admin.example.com:14000", fetchSite: "same-origin", status: http.StatusCreated},
		{name: "JSON parameters", host: "admin.example.com:14000", contentType: "application/json; charset=utf-8", status: http.StatusCreated},
		{name: "case-insensitive hostname", host: "ADMIN.EXAMPLE.COM:14000", contentType: "application/json", status: http.StatusCreated},
		{name: "cross-site browser", host: "admin.example.com:14000", contentType: "application/json", fetchSite: "cross-site", status: http.StatusForbidden},
		{name: "same-site browser", host: "admin.example.com:14000", contentType: "application/json", fetchSite: "same-site", status: http.StatusForbidden},
		{name: "legacy cross-origin browser", host: "admin.example.com:14000", contentType: "application/json", origin: "https://attacker.example", status: http.StatusForbidden},
		{name: "CORS does not bypass protection", host: "admin.example.com:14000", contentType: "application/json", origin: "https://console.example.com", fetchSite: "cross-site", status: http.StatusForbidden},
		{name: "null origin", host: "admin.example.com:14000", contentType: "application/json", origin: "null", status: http.StatusForbidden},
		{name: "text plain form", host: "admin.example.com:14000", contentType: "text/plain", status: http.StatusUnsupportedMediaType},
		{name: "form encoded", host: "admin.example.com:14000", contentType: "application/x-www-form-urlencoded", status: http.StatusUnsupportedMediaType},
		{name: "missing content type", host: "admin.example.com:14000", status: http.StatusUnsupportedMediaType},
		{name: "malformed content type", host: "admin.example.com:14000", contentType: "application/json; charset", status: http.StatusUnsupportedMediaType},
		{name: "rebinding same-origin", host: "attacker.example:14000", contentType: "application/json", origin: "https://attacker.example:14000", fetchSite: "same-origin", status: http.StatusForbidden},
		{name: "wrong port", host: "admin.example.com:8000", contentType: "application/json", status: http.StatusForbidden},
		{name: "missing configured port", host: "admin.example.com", contentType: "application/json", status: http.StatusForbidden},
		{name: "multiple ports", host: "admin.example.com:14000:443", contentType: "application/json", status: http.StatusForbidden},
		{name: "hostname suffix", host: "admin.example.com.attacker.example:14000", contentType: "application/json", status: http.StatusForbidden},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			router := newAdminRouter(t, "https://admin.example.com:14000")
			req := httptest.NewRequest(http.MethodPost, "/api/agents", strings.NewReader(`{"display_name":"Security test agent","description":"Admin request security regression","permission_sets":[{"permission_set_id":"`+fixtures.PlaceholderPermissionSetID.String()+`","requirement_type":"optional"}]}`))
			req.Host = tc.host
			req.Header.Set("Content-Type", tc.contentType)
			req.Header.Set("Origin", tc.origin)
			req.Header.Set("Sec-Fetch-Site", tc.fetchSite)
			req.Header.Set("X-Forwarded-Host", "admin.example.com:14000")
			rec := httptest.NewRecorder()
			router.ServeHTTP(rec, req)
			require.Equal(t, tc.status, rec.Code, rec.Body.String())

			listReq := httptest.NewRequest(http.MethodGet, "/api/agents", nil)
			listReq.Host = "admin.example.com:14000"
			listRec := httptest.NewRecorder()
			router.ServeHTTP(listRec, listReq)
			require.Equal(t, http.StatusOK, listRec.Code)
			var agents []struct {
				DisplayName string `json:"display_name"`
			}
			require.NoError(t, json.NewDecoder(listRec.Body).Decode(&agents))
			if tc.status == http.StatusCreated {
				require.Equal(t, "Security test agent", agents[0].DisplayName)
			} else {
				require.Empty(t, agents, "rejected request must not create an agent")
			}
		})
	}
}

func TestCollectionAgentPutSecurity(t *testing.T) {
	for _, tc := range []struct {
		name, host, origin, contentType, principal string
		status                                     int
	}{
		{"valid", "admin.example.com:14000", "", "application/json", "operator", http.StatusCreated},
		{"missing principal", "admin.example.com:14000", "", "application/json", "", http.StatusUnauthorized},
		{"wrong host", "attacker.example", "", "application/json", "operator", http.StatusForbidden},
		{"cross origin", "admin.example.com:14000", "https://attacker.example", "application/json", "operator", http.StatusForbidden},
		{"non JSON", "admin.example.com:14000", "", "text/plain", "operator", http.StatusUnsupportedMediaType},
	} {
		t.Run(tc.name, func(t *testing.T) {
			logger := slog.New(slog.DiscardHandler)
			router := middleware.RequirePrincipalMiddleware(fixtures.DefaultOAuth2Config().Server.Admin.Authentication, nil, logger)(newAdminRouter(t, "https://admin.example.com:14000"))
			body := `{"display_name":"Security test agent","description":"Admin request security regression","permission_sets":[{"permission_set_id":"` + fixtures.PlaceholderPermissionSetID.String() + `","requirement_type":"optional"}]}`
			req := httptest.NewRequest(http.MethodPut, "/api/agents?external_id=registry", strings.NewReader(body))
			req.Host = tc.host
			req.Header.Set("Origin", tc.origin)
			req.Header.Set("Content-Type", tc.contentType)
			req.Header.Set("X-Remote-User", tc.principal)
			rec := httptest.NewRecorder()
			router.ServeHTTP(rec, req)
			require.Equal(t, tc.status, rec.Code, rec.Body.String())
			list := httptest.NewRequest(http.MethodGet, "/api/agents", nil)
			list.Host = "admin.example.com:14000"
			list.Header.Set("X-Remote-User", "operator")
			result := httptest.NewRecorder()
			router.ServeHTTP(result, list)
			require.Equal(t, http.StatusOK, result.Code)
			var agents []any
			require.NoError(t, json.NewDecoder(result.Body).Decode(&agents))
			if tc.status == http.StatusCreated {
				require.Len(t, agents, 1)
			} else {
				require.Empty(t, agents)
				require.NotContains(t, rec.Body.String(), "permission_sets")
			}
		})
	}
}

func TestSetupAdminRoutes_RejectsNonJSONWritesAndBodies(t *testing.T) {
	t.Parallel()
	router := newAdminRouter(t, "https://admin.example.com:14000")
	for _, method := range []string{http.MethodPost, http.MethodPut, http.MethodPatch, http.MethodDelete, http.MethodGet, http.MethodOptions} {
		t.Run(method, func(t *testing.T) {
			req := httptest.NewRequest(method, "/api/agents", strings.NewReader(`{"display_name":"Rejected"}`))
			req.Host = "admin.example.com:14000"
			req.ContentLength = -1
			req.TransferEncoding = []string{"chunked"}
			req.Header.Set("Content-Type", "text/plain")
			rec := httptest.NewRecorder()
			router.ServeHTTP(rec, req)
			require.Equal(t, http.StatusUnsupportedMediaType, rec.Code)
		})
	}
	for _, headers := range [][]string{{}, {"application/json", "text/plain"}} {
		req := httptest.NewRequest(http.MethodPost, "/api/agents", nil)
		req.Host = "admin.example.com:14000"
		for _, header := range headers {
			req.Header.Add("Content-Type", header)
		}
		rec := httptest.NewRecorder()
		router.ServeHTTP(rec, req)
		require.Equal(t, http.StatusUnsupportedMediaType, rec.Code)
	}
}

func TestSetupAdminRoutes_BodylessPromotionRequiresJSON(t *testing.T) {
	t.Parallel()
	router := newAdminRouter(t, "https://admin.example.com:14000")
	type keyMetadata struct {
		KID       string `json:"kid"`
		IsCurrent bool   `json:"is_current"`
	}
	keys := make([]keyMetadata, 2)
	for i := range keys {
		req := httptest.NewRequest(http.MethodPost, "/api/cimd-client-keys", strings.NewReader(`{"algorithm":"ES256"}`))
		req.Host = "admin.example.com:14000"
		req.Header.Set("Content-Type", "application/json")
		req = req.WithContext(principal.WithPrincipal(req.Context(), id.NewPrincipal(fixtures.AdminPrincipal().String())))
		rec := httptest.NewRecorder()
		router.ServeHTTP(rec, req)
		require.Equal(t, http.StatusCreated, rec.Code, rec.Body.String())
		require.NoError(t, json.NewDecoder(rec.Body).Decode(&keys[i]))
	}
	keys[0].IsCurrent = false
	listKeys := func() []keyMetadata {
		req := httptest.NewRequest(http.MethodGet, "/api/cimd-client-keys", nil)
		req.Host = "admin.example.com:14000"
		rec := httptest.NewRecorder()
		router.ServeHTTP(rec, req)
		require.Equal(t, http.StatusOK, rec.Code, rec.Body.String())
		var body struct {
			Items []keyMetadata `json:"items"`
		}
		require.NoError(t, json.NewDecoder(rec.Body).Decode(&body))
		return body.Items
	}
	require.ElementsMatch(t, keys, listKeys())
	for _, tc := range []struct {
		name, contentType string
	}{
		{name: "missing content type"},
		{name: "non-JSON content type", contentType: "text/plain"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			req := httptest.NewRequest(http.MethodPut, "/api/cimd-client-keys/"+keys[0].KID+"/current", nil)
			req.Host = "admin.example.com:14000"
			if tc.contentType != "" {
				req.Header.Set("Content-Type", tc.contentType)
			}
			req = req.WithContext(principal.WithPrincipal(req.Context(), id.NewPrincipal(fixtures.AdminPrincipal().String())))
			rec := httptest.NewRecorder()
			router.ServeHTTP(rec, req)
			require.Equal(t, http.StatusUnsupportedMediaType, rec.Code, rec.Body.String())
			require.ElementsMatch(t, keys, listKeys(), "rejected promotion must leave the current key unchanged")
		})
	}
	req := httptest.NewRequest(http.MethodPut, "/api/cimd-client-keys/"+keys[0].KID+"/current", nil)
	req.Host = "admin.example.com:14000"
	req.Header.Set("Content-Type", "application/json")
	req = req.WithContext(principal.WithPrincipal(req.Context(), id.NewPrincipal(fixtures.AdminPrincipal().String())))
	rec := httptest.NewRecorder()
	router.ServeHTTP(rec, req)
	require.Equal(t, http.StatusOK, rec.Code, rec.Body.String())
	keys[0].IsCurrent = true
	keys[1].IsCurrent = false
	require.ElementsMatch(t, keys, listKeys(), "JSON promotion must change the current key")
}

func TestSetupAdminRoutes_FixedLengthNonJSONDeletePreservesAgent(t *testing.T) {
	t.Parallel()
	router := newAdminRouter(t, "https://admin.example.com:14000")
	req := httptest.NewRequest(http.MethodPost, "/api/agents", strings.NewReader(`{"display_name":"Retained agent","description":"Fixed-length DELETE regression","permission_sets":[{"permission_set_id":"`+fixtures.PlaceholderPermissionSetID.String()+`","requirement_type":"optional"}]}`))
	req.Host = "admin.example.com:14000"
	req.Header.Set("Content-Type", "application/json")
	rec := httptest.NewRecorder()
	router.ServeHTTP(rec, req)
	require.Equal(t, http.StatusCreated, rec.Code, rec.Body.String())
	var agent struct {
		ID          string `json:"id"`
		DisplayName string `json:"display_name"`
	}
	require.NoError(t, json.NewDecoder(rec.Body).Decode(&agent))
	path := "/api/agents/" + agent.ID
	req = httptest.NewRequest(http.MethodDelete, path, strings.NewReader("delete"))
	req.Host = "admin.example.com:14000"
	req.Header.Set("Content-Type", "text/plain")
	rec = httptest.NewRecorder()
	router.ServeHTTP(rec, req)
	require.Equal(t, http.StatusUnsupportedMediaType, rec.Code, rec.Body.String())
	req = httptest.NewRequest(http.MethodGet, path, nil)
	req.Host = "admin.example.com:14000"
	rec = httptest.NewRecorder()
	router.ServeHTTP(rec, req)
	require.Equal(t, http.StatusOK, rec.Code, rec.Body.String())
	var retainedAgent struct {
		ID          string `json:"id"`
		DisplayName string `json:"display_name"`
	}
	require.NoError(t, json.NewDecoder(rec.Body).Decode(&retainedAgent))
	require.Equal(t, agent, retainedAgent)
}

func TestSetupAdminRoutes_AllowsCrossOriginReadsAndPreflights(t *testing.T) {
	t.Parallel()
	router := newAdminRouter(t, "https://admin.example.com:14000")
	for _, method := range []string{http.MethodGet, http.MethodOptions} {
		t.Run(method, func(t *testing.T) {
			req := httptest.NewRequest(method, "/api/agents", nil)
			req.Host = "admin.example.com:14000"
			req.Header.Set("Origin", "https://console.example.com")
			req.Header.Set("Sec-Fetch-Site", "cross-site")
			if method == http.MethodOptions {
				req.Header.Set("Access-Control-Request-Method", "POST")
				req.Header.Set("Access-Control-Request-Headers", "Content-Type")
			}
			rec := httptest.NewRecorder()
			router.ServeHTTP(rec, req)
			require.Equal(t, http.StatusOK, rec.Code, rec.Body.String())
			require.Equal(t, "https://console.example.com", rec.Header().Get("Access-Control-Allow-Origin"))
			require.Contains(t, rec.Header().Values("Vary"), "Origin")
			if method == http.MethodOptions {
				require.Equal(t, "POST", rec.Header().Get("Access-Control-Allow-Methods"))
				require.Equal(t, "Content-Type", rec.Header().Get("Access-Control-Allow-Headers"))
				require.Contains(t, rec.Header().Values("Vary"), "Access-Control-Request-Method")
				require.Contains(t, rec.Header().Values("Vary"), "Access-Control-Request-Headers")
			}
		})
	}
}

func TestSetupAdminRoutes_HostOnReadsAndHealth(t *testing.T) {
	t.Parallel()

	for _, publicURL := range []string{"https://admin.example.com", "https://admin.example.com:443", "http://[::1]:14000"} {
		t.Run(publicURL, func(t *testing.T) {
			router := newAdminRouter(t, publicURL)
			validHosts := []string{"admin.example.com", "admin.example.com:443"}
			if strings.Contains(publicURL, "[::1]") {
				validHosts = []string{"[::1]:14000"}
			}
			for _, host := range validHosts {
				req := httptest.NewRequest(http.MethodGet, "/api/agents", nil)
				req.Host = host
				rec := httptest.NewRecorder()
				router.ServeHTTP(rec, req)
				require.Equal(t, http.StatusOK, rec.Code, host)
			}
			for _, method := range []string{http.MethodGet, http.MethodHead, http.MethodOptions} {
				req := httptest.NewRequest(method, "/api/agents", nil)
				req.Host = "attacker.example"
				req.Header.Set("Origin", "https://console.example.com")
				req.Header.Set("Access-Control-Request-Method", "POST")
				rec := httptest.NewRecorder()
				router.ServeHTTP(rec, req)
				require.Equal(t, http.StatusForbidden, rec.Code)
			}
			req := httptest.NewRequest(http.MethodGet, "/health", nil)
			req.Host = "127.0.0.1"
			rec := httptest.NewRecorder()
			router.ServeHTTP(rec, req)
			require.Equal(t, http.StatusOK, rec.Code)
		})
	}
}

func TestAdminSweepJWTRejectsUnsignedPrincipalHeader(t *testing.T) {
	jwks := helpers.NewMockJWKSServer()
	t.Cleanup(jwks.Close)
	cfg := routingTestConfig()
	cfg.Security.SkipThirdpartyHTTPSValidation = true
	cfg.Server.Admin.Authentication.JWT = &ports.JWTConfig{
		HeaderName: "Authorization", Verification: "jwks", JWKSURI: jwks.JWKSURL(),
		ExpectedIssuer: "https://auth.example.com", ExpectedAudience: "agentic-identity-broker",
		ClaimExtraction: ports.JWTClaimExtractionConfig{PrincipalExpression: "claims.sub"},
	}
	store := newRoutingStorage(t, routingStorageSeed{})
	var logs strings.Builder
	logger := slog.New(slog.NewJSONHandler(&logs, nil))
	application, err := app.NewBuilder().WithConfig(cfg).WithStorage(store).WithLogger(logger).
		WithJWKSPublisher(&mockJWKSPublisher{}).Build()
	require.NoError(t, err)
	t.Cleanup(func() { require.NoError(t, application.Shutdown(context.Background())) })
	router := brokerhttp.NewHandler(brokerhttp.ServerConfig{
		Name: "admin", Authentication: cfg.Server.Admin.Authentication,
		JWTAuthenticator: application.AdminJWTAuthenticator,
	}, func(r chi.Router) {
		routing.SetupAdminRoutes(r, application.AdminHandlers, routing.AdminRouteConfig{PublicURL: cfg.Server.Admin.PublicURL})
	}, logger)

	signed, err := jwks.SignJWT(helpers.NewJWTClaims().WithSubject("verified-operator").Build())
	require.NoError(t, err)
	for _, tc := range []struct {
		name, authorization string
		status              int
	}{
		{name: "absent JWT", status: http.StatusInternalServerError},
		{name: "invalid JWT", authorization: "Bearer forged", status: http.StatusInternalServerError},
		{name: "signed JWT", authorization: "Bearer " + signed, status: http.StatusOK},
	} {
		t.Run(tc.name, func(t *testing.T) {
			req := httptest.NewRequest(http.MethodPost, "/api/sessions/sweep", strings.NewReader(`{"dry_run":true}`))
			req.Host = "localhost:14000"
			req.Header.Set("Content-Type", "application/json")
			req.Header.Set("X-Remote-User", "forged-operator")
			req.Header.Set("Authorization", tc.authorization)
			rec := httptest.NewRecorder()
			router.ServeHTTP(rec, req)
			require.Equal(t, tc.status, rec.Code, rec.Body.String())
		})
	}
	require.Contains(t, logs.String(), `"operator_principal":"verified-operator"`)
	require.NotContains(t, logs.String(), `"operator_principal":"forged-operator"`)
}

func newAdminRouter(t *testing.T, publicURL string) http.Handler {
	t.Helper()
	cfg := routingTestConfig()
	cfg.Server.Admin.PublicURL = publicURL
	cfg.Server.Admin.CORS.AllowedOrigins = []string{"https://console.example.com"}
	store := newRoutingStorage(t, routingStorageSeed{set: placeholderPermissionSet("Security test permission set", "")})
	application, err := app.NewBuilder().WithConfig(cfg).WithStorage(store).
		WithLogger(slog.New(slog.DiscardHandler)).
		WithJWKSPublisher(&mockJWKSPublisher{}).Build()
	require.NoError(t, err)
	t.Cleanup(func() {
		if application.Shutdown != nil {
			require.NoError(t, application.Shutdown(context.Background()))
		}
	})
	router := chi.NewRouter()
	routing.SetupAdminRoutes(router, application.AdminHandlers, routing.AdminRouteConfig{
		CORS: cfg.Server.Admin.CORS, PublicURL: publicURL,
	})
	router.Get("/health", func(w http.ResponseWriter, r *http.Request) { w.WriteHeader(http.StatusOK) })
	return router
}

func TestSetupAdminRoutes_CredentialResources(t *testing.T) {
	t.Parallel()
	router := newAdminRouter(t, "https://admin.example.com:14000")
	const service = "/api/services/unknown"
	for _, path := range []string{service + "/credential", service + "/service-accounts/" + id.NewServiceAccountID().String() + "/credential"} {
		for _, tc := range []struct {
			name, method, host, contentType, fetchSite string
			status                                     int
			reason                                     string
		}{
			{name: "read", method: http.MethodGet, status: http.StatusNotFound, reason: "service not found"},
			{name: "read of another host", method: http.MethodGet, host: "attacker.example:14000", status: http.StatusForbidden},
			{name: "write without a precondition", method: http.MethodPut, contentType: "application/json", status: http.StatusPreconditionRequired, reason: "precondition required"},
			{name: "write from another site", method: http.MethodPut, contentType: "application/json", fetchSite: "cross-site", status: http.StatusForbidden},
			{name: "write of a form", method: http.MethodPut, contentType: "text/plain", status: http.StatusUnsupportedMediaType},
			{name: "delete is not registered", method: http.MethodDelete, contentType: "application/json", status: http.StatusMethodNotAllowed},
			{name: "patch is not registered", method: http.MethodPatch, contentType: "application/json", status: http.StatusMethodNotAllowed},
		} {
			t.Run(path[len(service):]+"/"+tc.name, func(t *testing.T) {
				body := ""
				if tc.contentType != "" {
					body = "{}"
				}
				req := httptest.NewRequest(tc.method, path, strings.NewReader(body))
				req.Host = "admin.example.com:14000"
				if tc.host != "" {
					req.Host = tc.host
				}
				req.Header.Set("Content-Type", tc.contentType)
				req.Header.Set("Sec-Fetch-Site", tc.fetchSite)
				req = req.WithContext(principal.WithPrincipal(req.Context(), id.NewPrincipal("ops-admin@example.com")))
				rec := httptest.NewRecorder()
				router.ServeHTTP(rec, req)
				require.Equal(t, tc.status, rec.Code, rec.Body.String())
				if tc.reason != "" {
					var failure struct {
						Error string `json:"error"`
					}
					require.NoError(t, json.Unmarshal(rec.Body.Bytes(), &failure))
					require.Equal(t, tc.reason, failure.Error)
				}
			})
		}
	}
}

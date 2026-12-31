package e2e_test

import (
	"bytes"
	"context"
	"database/sql"
	"encoding/json"
	"fmt"
	"io"
	"log/slog"
	"net"
	"net/http"
	"net/url"
	"slices"
	"strings"
	"time"

	. "github.com/onsi/ginkgo/v2"
	. "github.com/onsi/gomega"
	"go.opentelemetry.io/otel"
	sdkmetric "go.opentelemetry.io/otel/sdk/metric"
	sdktrace "go.opentelemetry.io/otel/sdk/trace"

	storageadapter "github.com/agentic-identity-broker/agentic-identity-broker/internal/adapters/storage"
	"github.com/agentic-identity-broker/agentic-identity-broker/internal/app"
	"github.com/agentic-identity-broker/agentic-identity-broker/internal/domain/id"
	"github.com/agentic-identity-broker/agentic-identity-broker/internal/ports"
	"github.com/agentic-identity-broker/agentic-identity-broker/tests/e2e/bootstrap"
	"github.com/agentic-identity-broker/agentic-identity-broker/tests/e2e/fixtures"
	"github.com/agentic-identity-broker/agentic-identity-broker/tests/e2e/helpers"
)

// Error descriptions of agent-subject refusals (specs/20261218-123735-agent-token-exchange/contracts/enduser-api.md § 2.2).
const (
	agentDenialGrantMissing    = "the agent holds no grant for its own use"
	agentDenialGrantExpired    = "the agent's grant has expired"
	agentDenialGrantStale      = "the agent's grant no longer matches the agent's declaration"
	agentDenialLinkMissing     = "the agent links no service account for the requested service"
	agentDenialCeilingExceeded = "the granted access exceeds the ceiling of the linked service account"
	agentDenialAccountNotReady = "the linked service account is not ready"

	agentSubjectExchangedEvent = "token_exchange.token.exchanged"
	agentSubjectFailedEvent    = "token_exchange.token.exchange_failed"
	agentSubjectPermittedEvent = "tokenexchange.access_evaluation.permitted"
	agentSubjectDeniedEvent    = "tokenexchange.access_evaluation.denied"
)

// agentSubjectBroker boots the production broker in local mode with token exchange, the
// delegation check and agent-subject impersonation, and seeds the shared cast of
// specs/20261218-123735-agent-token-exchange/spec.md through the Admin API.
type agentSubjectBroker struct {
	Store     *storageadapter.Adapter
	DB        *sql.DB
	Admin     *bootstrap.TestServer
	Enduser   *bootstrap.TestServer
	Logs      *bootstrap.BufferedLogCapture
	Issuer    *helpers.MockJWKSServer
	Upstream  *helpers.MockUpstreamOAuth2Server
	Config    *ports.Config
	Cast      *fixtures.AgentSubjectExchangeCast
	Operator  string
	Assertion string
	// Telemetry records every signal of the broker when it was requested.
	Telemetry helpers.TelemetryCapture
}

// agentSubjectConfig is the broker configuration of the shared setup: local mode, the default
// detector, a gateway assertion trusted through the issuer, and a rule that lets the workload
// research-runner act as an agent.
func agentSubjectConfig(issuer *helpers.MockJWKSServer) *ports.Config {
	cfg := fixtures.LocalConfig()
	cfg.Security.SkipThirdpartyHTTPSValidation = true
	cfg.OAuth2AuthServer.Local.TokenClaimsExpression = `{"aud": "` + fixtures.ImpersonationAudience + `"}`
	cfg.OAuth2AuthServer.Impersonation = &ports.ImpersonationConfig{
		AudiencePrefix: fixtures.ImpersonationAudience,
		Rules:          []ports.ImpersonationRuleConfig{fixtures.SignedImpersonationRule(issuer.URL(), issuer.JWKSURL(), []string{"agent"})},
	}
	cfg.TokenExchange = ports.TokenExchangeConfig{
		ExpectedAudience: fixtures.ImpersonationAudience,
		ClientAssertion:  ports.ClientAssertionTrustConfig{IssuerURI: issuer.URL(), JWKSURI: issuer.JWKSURL()},
		ClaimExtraction:  ports.ClaimExtractionConfig{PrincipalExpression: "subject_token.sub", AgentIDExpression: "subject_token.agent_id"},
		Authorization:    ports.AuthorizationConfig{Type: "cel", CEL: ports.CELAuthorizationConfig{Expression: "true", EvaluationTimeout: 2 * time.Second}},
	}
	cfg.TokenRefresh.LookaheadDuration = 5 * time.Minute
	cfg.TokenRefresh.Sweep.DefaultPageSize = 100
	return cfg
}

// newAgentSubjectBroker boots the broker; configure may change the configuration first.
func newAgentSubjectBroker(configure func(*ports.Config)) *agentSubjectBroker {
	return newAgentSubjectBrokerOn(nil, configure)
}

// newRecordedAgentSubjectBroker boots the broker with an in-memory span recorder and a manual
// metric reader.
func newRecordedAgentSubjectBroker(configure func(*ports.Config)) *agentSubjectBroker {
	tracerProvider, spans := bootstrap.NewInMemoryTracerProvider()
	DeferCleanup(func() { Expect(tracerProvider.Shutdown(context.Background())).To(Succeed()) })
	metrics := sdkmetric.NewManualReader()
	meterProvider := sdkmetric.NewMeterProvider(sdkmetric.WithReader(metrics))
	DeferCleanup(func() { Expect(meterProvider.Shutdown(context.Background())).To(Succeed()) })
	previous := otel.GetMeterProvider()
	otel.SetMeterProvider(meterProvider)
	DeferCleanup(func() { otel.SetMeterProvider(previous) })
	b := startAgentSubjectBroker(nil, configure, tracerProvider)
	b.Telemetry = helpers.TelemetryCapture{Logs: b.Logs, Spans: spans, Metrics: metrics}
	return b
}

// newAgentSubjectBrokerOn boots the broker with its end-user server on listener, when given, and
// that server's address as the public URL, so a gateway's PDP discovery matches it.
func newAgentSubjectBrokerOn(listener net.Listener, configure func(*ports.Config)) *agentSubjectBroker {
	return startAgentSubjectBroker(listener, configure, nil)
}

func startAgentSubjectBroker(listener net.Listener, configure func(*ports.Config), tracerProvider *sdktrace.TracerProvider) *agentSubjectBroker {
	b := &agentSubjectBroker{Operator: fixtures.AdminPrincipal().String()}
	logger, logs := bootstrap.NewBufferedJSONLogger(slog.LevelInfo)
	b.Logs = logs
	factory := bootstrap.NewStorageFactory(logger)
	var err error
	b.Store, err = factory.NewTestStorage()
	Expect(err).NotTo(HaveOccurred())
	DeferCleanup(func() { Expect(factory.CloseStorage(b.Store)).To(Succeed()) })
	b.DB, err = sql.Open("pgx", bootstrap.ConnectionURLForStorage(b.Store))
	Expect(err).NotTo(HaveOccurred())
	DeferCleanup(func() { Expect(b.DB.Close()).To(Succeed()) })
	b.Issuer = helpers.NewMockJWKSServer()
	DeferCleanup(b.Issuer.Close)
	b.Upstream = helpers.NewMockUpstreamOAuth2Server().WithSuccessfulTokenResponse()
	DeferCleanup(b.Upstream.Close)

	b.Config = agentSubjectConfig(b.Issuer)
	if listener != nil {
		b.Config.Server.EndUser.PublicURL = "http://" + listener.Addr().String()
	}
	if configure != nil {
		configure(b.Config)
	}
	serverFactory := bootstrap.NewServerFactory(b.Config, logger)
	var application *app.App
	if tracerProvider != nil {
		application, err = serverFactory.BuildAppWithTracerProvider(b.Store, tracerProvider)
	} else {
		application, err = serverFactory.BuildApp(b.Store)
	}
	Expect(err).NotTo(HaveOccurred())
	b.Admin, err = bootstrap.NewAdminTestServer(application, logger)
	Expect(err).NotTo(HaveOccurred())
	DeferCleanup(b.Admin.Close)
	if listener != nil {
		b.Enduser, err = bootstrap.NewTestServerV2(application, logger, bootstrap.WithServerType(bootstrap.ServerTypeEndUser), bootstrap.WithListener(listener))
	} else {
		b.Enduser, err = bootstrap.NewEndUserTestServer(application, logger)
	}
	Expect(err).NotTo(HaveOccurred())
	DeferCleanup(b.Enduser.Close)
	Expect(helpers.ProvisionSigningKey(b.Admin.BaseURL())).To(Succeed())

	b.Cast, err = fixtures.SeedAgentSubjectExchangeCast(b.Admin, b.Operator)
	Expect(err).NotTo(HaveOccurred())
	b.Assertion = b.Sign("gateway-prod")
	b.Logs.Reset()
	return b
}

// Sign returns a workload credential signed by the trusted issuer for the impersonation audience.
func (b *agentSubjectBroker) Sign(subject string) string {
	now := time.Now()
	token, err := b.Issuer.SignJWT(map[string]any{"iss": b.Issuer.URL(), "sub": subject, "aud": fixtures.ImpersonationAudience, "iat": now.Unix(), "exp": now.Add(time.Hour).Unix()})
	Expect(err).NotTo(HaveOccurred())
	return token
}

// ClientCredentialsToken returns the agent's self token from client_credentials (Journey 1 step 1).
func (b *agentSubjectBroker) ClientCredentialsToken(agentID id.AgentID) string {
	token, err := helpers.ClientCredentialsSelfToken(b.Admin, b.Enduser, b.Operator, agentID)
	Expect(err).NotTo(HaveOccurred())
	Expect(decodeJWTClaims(token)).To(And(HaveKeyWithValue("sub", agentID.String()), HaveKeyWithValue("agent_id", agentID.String())))
	return token
}

// ImpersonationToken returns the agent's self token that the workload research-runner obtains
// through agent-subject impersonation (Journey 2 step 1).
func (b *agentSubjectBroker) ImpersonationToken(agentID id.AgentID) string {
	token, err := helpers.AccessTokenFromForm(b.Enduser, helpers.AgentSubjectImpersonationForm(fixtures.ImpersonationAudience, agentID,
		b.Sign("gateway-prod"), b.Sign("research-runner"), b.Sign(agentID.String())))
	Expect(err).NotTo(HaveOccurred())
	claims := decodeJWTClaims(token)
	Expect(claims).To(And(HaveKeyWithValue("sub", agentID.String()), HaveKeyWithValue("agent_id", agentID.String())))
	Expect(claims["act"]).To(Equal(map[string]any{"iss": b.Issuer.URL(), "sub": "research-runner"}))
	return token
}

// SeedHumanSession stores the human's provider session at the platform service with the given
// provider access token.
func (b *agentSubjectBroker) SeedHumanSession(principal, accessToken string) {
	session := fixtures.SessionForServiceWithScopes(principal, b.Cast.PlatformID, []string{"read", "write"})
	session.EncryptedAccessToken = fixtures.EncryptedToken(b.Cast.PlatformID.String(), accessToken)
	Expect(b.Store.UserSessions().Create(context.Background(), session)).To(Succeed())
}

// HumanToken returns the human's broker token for planner-bot from the authorization-code flow,
// consenting to both platform sets when the broker asks.
func (b *agentSubjectBroker) HumanToken(principal string) string {
	plannerID := b.Cast.PlannerID.String()
	response, err := b.Admin.AuthenticatedPOST("/api/agents/"+plannerID+"/client-credentials", b.Operator, "application/json", nil)
	Expect(err).NotTo(HaveOccurred())
	var credentials struct {
		ClientSecret string `json:"client_secret"`
	}
	Expect(json.NewDecoder(response.Body).Decode(&credentials)).To(Succeed())
	Expect(response.Body.Close()).To(Succeed())
	Expect(credentials.ClientSecret).NotTo(BeEmpty())

	verifier := helpers.PKCEVerifier()
	authorize := "/oauth2/authorize?" + url.Values{
		"client_id": {plannerID}, "redirect_uri": {fixtures.AgentSubjectPlannerRedirect}, "response_type": {"code"},
		"state": {"agent-subject-human"}, "code_challenge": {helpers.GenerateCodeChallenge(verifier)}, "code_challenge_method": {"S256"},
	}.Encode()
	location := b.redirect(authorize, principal)
	if !strings.HasPrefix(location, fixtures.AgentSubjectPlannerRedirect) {
		consent, err := url.Parse(location)
		Expect(err).NotTo(HaveOccurred())
		body, err := json.Marshal(b.Cast.HumanConsentBody())
		Expect(err).NotTo(HaveOccurred())
		granted, err := b.Enduser.AuthenticatedPOST("/api/consent/agents/"+plannerID+"/grants?session_token="+url.QueryEscape(consent.Query().Get("session_token")),
			principal, "application/json", bytes.NewReader(body))
		Expect(err).NotTo(HaveOccurred())
		var grant struct {
			RedirectURL string `json:"redirect_url"`
		}
		Expect(granted.StatusCode).To(Equal(http.StatusCreated))
		Expect(json.NewDecoder(granted.Body).Decode(&grant)).To(Succeed())
		Expect(granted.Body.Close()).To(Succeed())
		location = b.redirect(grant.RedirectURL, principal)
	}
	callback, err := url.Parse(location)
	Expect(err).NotTo(HaveOccurred())
	Expect(callback.Query().Get("code")).NotTo(BeEmpty(), location)
	token, err := helpers.AccessTokenFromForm(b.Enduser, url.Values{
		"grant_type": {"authorization_code"}, "client_id": {plannerID}, "client_secret": {credentials.ClientSecret},
		"code": {callback.Query().Get("code")}, "redirect_uri": {fixtures.AgentSubjectPlannerRedirect}, "code_verifier": {verifier},
	})
	Expect(err).NotTo(HaveOccurred())
	Expect(decodeJWTClaims(token)).To(And(HaveKeyWithValue("sub", principal), HaveKeyWithValue("agent_id", plannerID)))
	return token
}

func (b *agentSubjectBroker) redirect(path, principal string) string {
	response, err := b.Enduser.AuthenticatedGET(path, principal)
	Expect(err).NotTo(HaveOccurred())
	Expect(response.Body.Close()).To(Succeed())
	Expect(response.StatusCode).To(Equal(http.StatusFound))
	return response.Header.Get("Location")
}

// Exchange posts the gateway's token exchange for the resource and decodes the body.
func (b *agentSubjectBroker) Exchange(subjectToken, resource string) (helpers.CapturedResponse, map[string]any) {
	response, err := helpers.PostTokenForm(b.Enduser, helpers.AgentSubjectExchangeForm(subjectToken, b.Assertion, resource))
	Expect(err).NotTo(HaveOccurred())
	body, err := response.Object()
	Expect(err).NotTo(HaveOccurred(), string(response.Body))
	return response, body
}

// Check asks the delegation check with the gateway's assertion.
func (b *agentSubjectBroker) Check(subjectToken, resource string) *helpers.AuthZENResponse {
	response, err := helpers.EvaluateDelegation(b.Enduser, b.Assertion, subjectToken, resource)
	Expect(err).NotTo(HaveOccurred())
	return response
}

// AdminCall sends an Admin API request as the operator and asserts its status.
func (b *agentSubjectBroker) AdminCall(method, path string, body any, status int) helpers.CapturedResponse {
	response, err := helpers.ServiceAccountRequest(b.Admin, method, path, b.Operator, "", body)
	Expect(err).NotTo(HaveOccurred())
	Expect(response.StatusCode).To(Equal(status), "%s %s: %s", method, path, response.Body)
	return response
}

// UpdateAgent replaces an agent definition.
func (b *agentSubjectBroker) UpdateAgent(agentID id.AgentID, definition map[string]any) {
	b.AdminCall(http.MethodPut, "/api/agents/"+agentID.String(), definition, http.StatusOK)
}

// PutGrant replaces an agent grant through the self-grant resource.
func (b *agentSubjectBroker) PutGrant(agentID id.AgentID, grant fixtures.AgentSubjectGrantBody) {
	Expect(fixtures.PutAgentSubjectGrant(b.Admin, b.Operator, agentID, grant)).To(Succeed())
}

// DeleteGrant deletes an agent grant.
func (b *agentSubjectBroker) DeleteGrant(agentID id.AgentID) {
	b.AdminCall(http.MethodDelete, "/api/agents/"+agentID.String()+"/self-grant", nil, http.StatusNoContent)
}

// UpdatePlatformAccount replaces a platform account's ceiling and, when jwt is not empty, its
// stored JWT.
func (b *agentSubjectBroker) UpdatePlatformAccount(accountID id.ServiceAccountID, ceiling []string, jwt string) {
	b.AdminCall(http.MethodPut, helpers.ServiceAccountPath(b.Cast.PlatformID.String(), accountID.String()), fixtures.ServiceAccountUpdateBody(ceiling, jwt), http.StatusOK)
}

// PlatformAccountStatus reads a platform account's derived status.
func (b *agentSubjectBroker) PlatformAccountStatus(accountID id.ServiceAccountID) helpers.ServiceAccountStatus {
	response := b.AdminCall(http.MethodGet, helpers.ServiceAccountPath(b.Cast.PlatformID.String(), accountID.String())+"/status", nil, http.StatusOK)
	status, err := response.Status()
	Expect(err).NotTo(HaveOccurred())
	return status
}

// GrantRevision reads the stored revision of an agent grant.
func (b *agentSubjectBroker) GrantRevision(agentID id.AgentID) (string, int64) {
	var grantID string
	var version int64
	Expect(b.DB.QueryRowContext(context.Background(), `SELECT id, version FROM user_grants
		WHERE principal_kind = 'agent' AND principal = $1 AND agent_id = $2`, agentID.String(), agentID.String()).Scan(&grantID, &version)).To(Succeed())
	return grantID, version
}

// ExpireGrant moves an agent grant's valid_until into the past.
func (b *agentSubjectBroker) ExpireGrant(agentID id.AgentID) {
	grantID, _ := b.GrantRevision(agentID)
	parsed, err := id.ParseGrantID(grantID)
	Expect(err).NotTo(HaveOccurred())
	Expect(bootstrap.SetGrantValidUntil(context.Background(), b.Store, parsed, time.Now().Add(-time.Hour))).To(Succeed())
}

// Records returns the captured log records with the given event.
func (b *agentSubjectBroker) Records(event string) []map[string]any {
	records, err := b.Logs.Records()
	Expect(err).NotTo(HaveOccurred())
	var matching []map[string]any
	for _, record := range records {
		if record["event"] == event {
			matching = append(matching, record)
		}
	}
	return matching
}

// OnlyRecord returns the one captured record with the given event.
func (b *agentSubjectBroker) OnlyRecord(event string) map[string]any {
	records := b.Records(event)
	Expect(records).To(HaveLen(1), "exactly one %s record", event)
	return records[0]
}

// ExpectStoredJWT asserts a successful agent-subject exchange that hands out the stored JWT
// unchanged with the agent's members (FR-019).
func (b *agentSubjectBroker) ExpectStoredJWT(response helpers.CapturedResponse, body map[string]any, jwt string, agentID id.AgentID, sets map[string]any) {
	Expect(response.StatusCode).To(Equal(http.StatusOK), string(response.Body))
	Expect(response.Header.Get("Cache-Control")).To(Equal("no-store"))
	Expect(body["access_token"]).To(Equal(jwt), "the stored JWT byte for byte")
	Expect(body).To(HaveKeyWithValue("token_type", "Bearer"))
	Expect(body).To(HaveKeyWithValue("issued_token_type", helpers.AccessTokenTokenType))
	Expect(body).To(HaveKeyWithValue("agent_id", agentID.String()))
	Expect(body).To(HaveKeyWithValue("subject_category", "agent"))
	Expect(body).To(HaveKeyWithValue("granted_permission_sets", sets))
	Expect(body).NotTo(HaveKey("principal"))
	Expect(body).NotTo(HaveKey("scope"))
	exp, err := helpers.ServiceAccountTokenExp(jwt)
	Expect(err).NotTo(HaveOccurred())
	Expect(body["expires_in"]).To(BeNumerically("~", float64(exp-time.Now().Unix()), 5))
}

// ExpectAgentRefusal asserts an agent-subject exchange denial without a consent link (FR-011).
func (b *agentSubjectBroker) ExpectAgentRefusal(response helpers.CapturedResponse, body map[string]any, description string) {
	Expect(response.StatusCode).To(Equal(http.StatusForbidden), string(response.Body))
	Expect(response.Header.Get("Cache-Control")).To(Equal("no-store"))
	Expect(body).To(Equal(map[string]any{"error": "access_denied", "error_description": description, "subject_category": "agent"}))
}

// ExpectAgentCheckDenial asserts a delegation-check denial for an agent without reason_user (FR-014).
func (b *agentSubjectBroker) ExpectAgentCheckDenial(response *helpers.AuthZENResponse, code string) {
	Expect(response.StatusCode).To(Equal(http.StatusOK), response.Raw)
	Expect(response.Header.Get("Cache-Control")).To(Equal("no-store"))
	Expect(response.Body).To(Equal(map[string]any{
		"decision": false,
		"context":  map[string]any{"subject_category": "agent", "reason_admin": map[string]any{"code": code}},
	}))
}

// ExpectAgentPermit asserts a delegation-check permit for an agent and returns its context (FR-013).
func (b *agentSubjectBroker) ExpectAgentPermit(response *helpers.AuthZENResponse, agentID id.AgentID) map[string]any {
	Expect(response.StatusCode).To(Equal(http.StatusOK), response.Raw)
	Expect(response.Body).To(HaveKeyWithValue("decision", true), response.Raw)
	Expect(response.Header.Get("Cache-Control")).To(MatchRegexp(`^private, max-age=\d+$`))
	permit, ok := response.Body["context"].(map[string]any)
	Expect(ok).To(BeTrue(), response.Raw)
	Expect(permit).To(HaveKeyWithValue("subject_category", "agent"))
	Expect(permit).NotTo(HaveKey("subject"))
	Expect(permit["agent"]).To(HaveKeyWithValue("id", agentID.String()))
	return permit
}

// PlatformSets returns granted_permission_sets naming the platform service for each set.
func (b *agentSubjectBroker) PlatformSets(sets ...id.PermissionSetID) map[string]any {
	granted := map[string]any{}
	for _, set := range sets {
		granted[set.String()] = []any{b.Cast.PlatformID.String()}
	}
	return granted
}

// ExpectNoCredentialInLogs asserts that no captured record holds any part of the stored JWTs.
func (b *agentSubjectBroker) ExpectNoCredentialInLogs(jwts ...string) {
	for _, jwt := range jwts {
		Expect(b.Logs.Raw()).NotTo(helpers.ContainJWTMaterial(jwt))
	}
}

// ExpectNoSecretInTelemetry asserts that no captured log record, span or metric holds any part of
// the given keys, secrets, key files, assertions and tokens (SC-007).
func (b *agentSubjectBroker) ExpectNoSecretInTelemetry(secrets ...string) {
	Expect(b.Telemetry.Spans).NotTo(BeNil(), "the broker must run with recorded telemetry")
	Expect(b.Telemetry.SentinelLeaks(secretFragments(secrets))).To(BeEmpty())
}

// secretFragments splits secrets into the parts that a signal could hold on their own: PEM lines
// and JWT segments. Short parts are kept only as part of the whole value.
func secretFragments(secrets []string) []string {
	var fragments []string
	for _, secret := range secrets {
		Expect(secret).NotTo(BeEmpty())
		fragments = append(fragments, secret)
		parts := strings.FieldsFunc(strings.ReplaceAll(secret, `\n`, "\n"), func(r rune) bool { return r == '\n' || r == '.' })
		for _, part := range parts {
			if len(part) >= 24 && !strings.HasPrefix(part, "-----") && !strings.Contains(part, "://") {
				fragments = append(fragments, part)
			}
		}
	}
	return fragments
}

// agentSubjectSweep runs the operator's session sweep on the admin server.
func agentSubjectSweep(admin *bootstrap.TestServer, body string) map[string]any {
	response, err := admin.AuthenticatedPOST("/api/sessions/sweep", fixtures.AdminPrincipal().String(), "application/json", strings.NewReader(body))
	Expect(err).NotTo(HaveOccurred())
	defer func() { Expect(response.Body.Close()).To(Succeed()) }()
	raw, err := io.ReadAll(response.Body)
	Expect(err).NotTo(HaveOccurred())
	Expect(response.StatusCode).To(Equal(http.StatusOK), string(raw))
	var summary map[string]any
	Expect(json.Unmarshal(raw, &summary)).To(Succeed(), fmt.Sprintf("sweep body %s", raw))
	return summary
}

// tokenRequestBroker is the agent-subject broker with a mock provider and, after SeedJourneys, the
// objects of Journeys 1 to 3 of specs/20261223-194058-signed-assertions-client-credentials/spec.md.
// Plain HTTP is accepted for loopback only, as in production.
type tokenRequestBroker struct {
	*agentSubjectBroker
	Provider *helpers.MockTokenEndpoint
	Journey  *fixtures.TokenRequestCast
	secrets  []string
}

func newTokenRequestBroker() *tokenRequestBroker {
	provider, err := helpers.NewMockTokenEndpoint()
	Expect(err).NotTo(HaveOccurred())
	DeferCleanup(func() { _ = provider.Stop() })
	return &tokenRequestBroker{
		agentSubjectBroker: newRecordedAgentSubjectBroker(func(cfg *ports.Config) {
			cfg.Security.SkipThirdpartyHTTPSValidation = false
		}),
		Provider: provider,
	}
}

// SeedJourneys creates the objects of Journeys 1 to 3 and registers their keys at the provider.
func (b *tokenRequestBroker) SeedJourneys() {
	journey, err := fixtures.SeedTokenRequestCast(b.Admin, b.Operator, b.Provider)
	Expect(err).NotTo(HaveOccurred())
	b.Journey = journey
	b.Keep(journey.Sensitive()...)
	b.RegisterKey(journey.GoogleKey)
	b.RegisterKey(journey.DirectoryKey)
	b.Logs.Reset()
}

// RegisterKey makes the provider accept assertions of the key.
func (b *tokenRequestBroker) RegisterKey(key fixtures.ServiceAccountKey) {
	Expect(b.Provider.RegisterKey(key.KeyID, key.Algorithm, key.Public)).To(Succeed())
}

// Keep remembers submitted secrets for ExpectNoSecrets.
func (b *tokenRequestBroker) Keep(secrets ...string) { b.secrets = append(b.secrets, secrets...) }

// ExpectNoSecrets scans every signal for the submitted secrets, the assertions and the provider's
// tokens and error descriptions (SC-007).
func (b *tokenRequestBroker) ExpectNoSecrets() {
	b.ExpectNoSecretInTelemetry(append(slices.Clone(b.secrets), b.Provider.Sensitive()...)...)
}

// AccountPath returns the path of an account.
func (b *tokenRequestBroker) AccountPath(serviceID id.ServiceID, accountID id.ServiceAccountID) string {
	return helpers.ServiceAccountPath(serviceID.String(), accountID.String())
}

// Account reads an account.
func (b *tokenRequestBroker) Account(serviceID id.ServiceID, accountID id.ServiceAccountID) helpers.ServiceAccount {
	account, err := b.AdminCall(http.MethodGet, b.AccountPath(serviceID, accountID), nil, http.StatusOK).ServiceAccount()
	Expect(err).NotTo(HaveOccurred())
	return account
}

// AccountStatus reads an account's status.
func (b *tokenRequestBroker) AccountStatus(serviceID id.ServiceID, accountID id.ServiceAccountID) helpers.ServiceAccountStatus {
	status, err := b.AdminCall(http.MethodGet, b.AccountPath(serviceID, accountID)+"/status", nil, http.StatusOK).Status()
	Expect(err).NotTo(HaveOccurred())
	return status
}

// UpdateAccount replaces the ceiling and, when credential is not nil, the credential.
func (b *tokenRequestBroker) UpdateAccount(serviceID id.ServiceID, accountID id.ServiceAccountID, scopes []string, credential map[string]any) helpers.ServiceAccount {
	body := map[string]any{"scopes": scopes}
	if credential != nil {
		body["credential"] = credential
	}
	account, err := b.AdminCall(http.MethodPut, b.AccountPath(serviceID, accountID), body, http.StatusOK).ServiceAccount()
	Expect(err).NotTo(HaveOccurred())
	return account
}

// ExpectProviderToken asserts a successful agent-subject exchange that hands out the provider's
// token, with the members of the merged response only.
func (b *tokenRequestBroker) ExpectProviderToken(response helpers.CapturedResponse, body map[string]any, token string, agentID id.AgentID) {
	Expect(response.StatusCode).To(Equal(http.StatusOK), string(response.Body))
	Expect(response.Header.Get("Cache-Control")).To(Equal("no-store"))
	Expect(body).To(HaveKeyWithValue("access_token", token))
	Expect(body).To(HaveKeyWithValue("token_type", "Bearer"))
	Expect(body).To(HaveKeyWithValue("issued_token_type", helpers.AccessTokenTokenType))
	Expect(body).To(HaveKeyWithValue("agent_id", agentID.String()))
	Expect(body).To(HaveKeyWithValue("subject_category", "agent"))
	Expect(body).To(HaveKey("granted_permission_sets"))
	Expect(body).NotTo(HaveKey("principal"))
	Expect(body).NotTo(HaveKey("scope"))
}

// ExpectTokenRequestFailure asserts the constant server error of a failed token request and
// returns its audit record.
func (b *tokenRequestBroker) ExpectTokenRequestFailure(response helpers.CapturedResponse, body map[string]any, accountID id.ServiceAccountID, detail string) map[string]any {
	Expect(response.StatusCode).To(Equal(http.StatusInternalServerError), string(response.Body))
	Expect(response.Header.Get("Cache-Control")).To(Equal("no-store"))
	Expect(body).To(Equal(map[string]any{"error": "server_error", "error_description": "internal server error during token exchange"}))
	records := b.Records(agentSubjectFailedEvent)
	Expect(records).NotTo(BeEmpty())
	audit := records[len(records)-1]
	Expect(audit).To(HaveKeyWithValue("level", "ERROR"))
	Expect(audit).To(HaveKeyWithValue("token_exchange.subject_category", "agent"))
	Expect(audit).To(HaveKeyWithValue("token_exchange.service_account.id", accountID.String()))
	Expect(audit).To(HaveKeyWithValue("token_exchange.failure_stage", "refresh"))
	Expect(audit).To(HaveKeyWithValue("token_exchange.failure_detail", detail))
	Expect(audit).To(HaveKeyWithValue("token_exchange.session.operation", "service_account_token"))
	Expect(audit).To(HaveKeyWithValue("token_exchange.session.dependency", "provider"))
	return audit
}

// CachedSessions counts the stored service-account sessions of an agent.
func (b *tokenRequestBroker) CachedSessions(agentID id.AgentID) int {
	var count int
	Expect(b.DB.QueryRow(`SELECT COUNT(*) FROM user_sessions WHERE principal_kind = 'agent' AND principal = $1`, agentID.String()).Scan(&count)).To(Succeed())
	return count
}

// expectAssertionClaims asserts the members every assertion of the broker carries: a lifetime of
// at most one hour from now and a unique identifier.
func expectAssertionClaims(request helpers.TokenRequest) {
	GinkgoHelper()
	Expect(request.VerifyError).NotTo(HaveOccurred())
	Expect(request.Header).To(HaveKeyWithValue("typ", "JWT"))
	issuedAt, ok := request.Claims["iat"].(float64)
	Expect(ok).To(BeTrue(), "iat")
	expiresAt, ok := request.Claims["exp"].(float64)
	Expect(ok).To(BeTrue(), "exp")
	Expect(issuedAt).To(BeNumerically("~", float64(time.Now().Unix()), 10))
	Expect(expiresAt - issuedAt).To(And(BeNumerically(">", 0), BeNumerically("<=", time.Hour.Seconds())))
	Expect(request.Claims["jti"]).NotTo(BeEmpty())
}

// scopeParameter joins scopes as a token request states them.
func scopeParameter(scopes ...string) string {
	sorted := slices.Clone(scopes)
	slices.Sort(sorted)
	return strings.Join(sorted, " ")
}

package e2e_test

import (
	"context"
	"encoding/json"
	"io"
	"maps"
	"net/http"
	"net/url"
	"os"
	"strings"
	"time"

	. "github.com/onsi/ginkgo/v2"
	. "github.com/onsi/gomega"
	"go.opentelemetry.io/otel"
	sdkmetric "go.opentelemetry.io/otel/sdk/metric"
	"go.opentelemetry.io/otel/sdk/trace/tracetest"

	"github.com/agentic-identity-broker/agentic-identity-broker/internal/domain/id"
	storagedomain "github.com/agentic-identity-broker/agentic-identity-broker/internal/domain/storage"
	"github.com/agentic-identity-broker/agentic-identity-broker/internal/ports"
	"github.com/agentic-identity-broker/agentic-identity-broker/tests/e2e/bootstrap"
	"github.com/agentic-identity-broker/agentic-identity-broker/tests/e2e/fixtures"
	"github.com/agentic-identity-broker/agentic-identity-broker/tests/e2e/helpers"
)

const (
	clientIDAccessToken        = "cid-upstream-access-7f3a52c1"
	clientIDRefreshToken       = "cid-upstream-refresh-91c2e8d4"
	clientIDRenewedAccessToken = "cid-upstream-renewed-access-5d0e17ab"
	clientIDGateway            = "client-id-gateway"
	clientIDThirdPrincipal     = "carol@example.com"
	clientIDValidIconSVG       = `<svg xmlns="http://www.w3.org/2000/svg" viewBox="0 0 24 24"><circle cx="12" cy="12" r="8"/></svg>`
)

// clientIDJourney runs one broker on fresh embedded PostgreSQL storage with credential-file
// bindings, a mock provider, a buffered JSON logger, a span recorder, and a metric reader.
// Every session it creates comes from a real provider authorization through the broker.
type clientIDJourney struct {
	*helpers.OAuth2CredentialJourney
	spans     *tracetest.SpanRecorder
	metrics   *sdkmetric.ManualReader
	agent     *storagedomain.Agent
	resources map[id.ServiceID]string
	requests  map[id.ServiceID]map[string]any
	// startApplication builds the broker for a configuration with the journey's tracer provider.
	startApplication func(*ports.Config)
}

// newClientIDJourney must run in a setup node: it registers each cleanup as it acquires the resource.
func newClientIDJourney() *clientIDJourney {
	GinkgoHelper()
	ctx := context.Background()
	journey, err := helpers.NewOAuth2CredentialJourney()
	Expect(err).NotTo(HaveOccurred())
	DeferCleanup(journey.Close)
	journey.Upstream.WithAccessToken(clientIDAccessToken).WithRefreshToken(clientIDRefreshToken).WithExpiresIn(3600)
	tracerProvider, spans := bootstrap.NewInMemoryTracerProvider()
	DeferCleanup(func() { Expect(tracerProvider.Shutdown(ctx)).To(Succeed()) })
	metrics := sdkmetric.NewManualReader()
	meterProvider := sdkmetric.NewMeterProvider(sdkmetric.WithReader(metrics))
	DeferCleanup(func() { Expect(meterProvider.Shutdown(ctx)).To(Succeed()) })
	previousMeterProvider := otel.GetMeterProvider()
	otel.SetMeterProvider(meterProvider)
	DeferCleanup(func() { otel.SetMeterProvider(previousMeterProvider) })
	j := &clientIDJourney{
		OAuth2CredentialJourney: journey,
		spans:                   spans,
		metrics:                 metrics,
		resources:               map[id.ServiceID]string{},
		requests:                map[id.ServiceID]map[string]any{},
	}
	j.startApplication = func(cfg *ports.Config) {
		GinkgoHelper()
		j.Config = cfg
		var err error
		j.Storage, err = bootstrap.NewStorageFactory(j.Logger).NewTestStorage()
		Expect(err).NotTo(HaveOccurred())
		j.Application, err = bootstrap.NewServerFactory(cfg, j.Logger).BuildAppWithTracerProvider(j.Storage, tracerProvider)
		Expect(err).NotTo(HaveOccurred())
		j.Admin, err = bootstrap.NewAdminTestServer(j.Application, j.Logger)
		Expect(err).NotTo(HaveOccurred())
		j.EndUser, err = bootstrap.NewEndUserTestServer(j.Application, j.Logger)
		Expect(err).NotTo(HaveOccurred())
	}
	return j
}

// start boots the broker from the proxy-mode credential configuration document. A non-empty
// publicURL replaces the end-user public URL, for example with the HTTPS URL that CIMD requires.
func (j *clientIDJourney) start(bindings map[string]map[string]string, publicURL string) {
	GinkgoHelper()
	if bindings == nil {
		bindings = map[string]map[string]string{}
	}
	document := fixtures.CredentialConfigurationDocument(j.Upstream.URL(), bindings, 8000, 14000)
	if publicURL != "" {
		document["server"].(map[string]any)["enduser"].(map[string]any)["public_url"] = publicURL
	}
	encoded, err := json.MarshalIndent(document, "", "  ")
	Expect(err).NotTo(HaveOccurred())
	Expect(os.WriteFile(j.ConfigPath, encoded, 0o600)).To(Succeed())
	cfg, err := bootstrap.LoadCredentialConfiguration(j.ConfigPath, nil, nil)
	Expect(err).NotTo(HaveOccurred())
	j.startApplication(cfg)
}

// register creates a service through the Admin API. Each service gets its own protected
// resource so that one grant can cover several services of the same mock provider.
// A nil override removes the field from the request.
func (j *clientIDJourney) register(canonicalID, source string, overrides map[string]any) id.ServiceID {
	GinkgoHelper()
	request := fixtures.CredentialServiceRequest(canonicalID, j.Upstream.URL(), source)
	resource := j.Upstream.URL() + "/resource/" + canonicalID
	request["protected_resources"] = []string{resource}
	request["display_name"] = "Client ID " + canonicalID
	applyClientIDChanges(request, overrides)
	serviceID, body, err := j.Register(request)
	Expect(err).NotTo(HaveOccurred(), "registration response: %v", body)
	j.resources[serviceID] = resource
	j.requests[serviceID] = request
	return serviceID
}

func applyClientIDChanges(request, changes map[string]any) {
	for key, value := range changes {
		if value == nil {
			delete(request, key)
			continue
		}
		request[key] = value
	}
}

// replace sends a configuration write built from the last accepted request of the service. It omits
// protected_resources unless a change supplies them, so the stored set is kept without If-Match.
func (j *clientIDJourney) replace(serviceID id.ServiceID, changes map[string]any, headers map[string]string) (int, map[string]any) {
	GinkgoHelper()
	request := maps.Clone(j.requests[serviceID])
	delete(request, "protected_resources")
	delete(request, "credential")
	applyClientIDChanges(request, changes)
	encoded, err := json.Marshal(request)
	Expect(err).NotTo(HaveOccurred())
	allHeaders := map[string]string{"Content-Type": "application/json"}
	maps.Copy(allHeaders, headers)
	response, err := j.Admin.DirectRequest(http.MethodPut, "/api/services/"+serviceID.String(), j.Principal, allHeaders, strings.NewReader(string(encoded)))
	Expect(err).NotTo(HaveOccurred())
	body, err := helpers.CredentialResponseObject(response)
	Expect(err).NotTo(HaveOccurred())
	if response.StatusCode == http.StatusOK {
		if resources, ok := request["protected_resources"]; !ok || resources == nil {
			request["protected_resources"] = j.requests[serviceID]["protected_resources"]
		}
		j.requests[serviceID] = request
	}
	return response.StatusCode, body
}

func (j *clientIDJourney) mustReplace(serviceID id.ServiceID, changes map[string]any) map[string]any {
	GinkgoHelper()
	status, body := j.replace(serviceID, changes, nil)
	Expect(status).To(Equal(http.StatusOK), "service replacement response: %v", body)
	return body
}

// writeCredential states the complete credential of a service under the given ETag.
func (j *clientIDJourney) writeCredential(serviceID id.ServiceID, etag string, credential map[string]any) (int, map[string]any) {
	GinkgoHelper()
	response, err := j.WriteCredential(serviceID.String(), etag, credential)
	Expect(err).NotTo(HaveOccurred())
	body, err := response.Object()
	Expect(err).NotTo(HaveOccurred())
	return response.StatusCode, body
}

// mustWriteCredential replaces the credential under the current ETag and returns its metadata.
func (j *clientIDJourney) mustWriteCredential(serviceID id.ServiceID, credential map[string]any) map[string]any {
	GinkgoHelper()
	_, etag := j.readService(serviceID)
	status, body := j.writeCredential(serviceID, etag, credential)
	Expect(status).To(Equal(http.StatusOK), "credential write response: %v", body)
	return body
}

// storedClientCredential states a stored confidential client with the rotated secret.
func storedClientCredential(clientID string) map[string]any {
	return map[string]any{"credential_source": "stored", "client_id": clientID, "client_secret": fixtures.RotatedCredentialSecret}
}

func (j *clientIDJourney) changeStoredClientID(serviceID id.ServiceID, clientID string) map[string]any {
	GinkgoHelper()
	body := j.mustWriteCredential(serviceID, storedClientCredential(clientID))
	Expect(body).To(HaveKeyWithValue("client_id", clientID))
	return body
}

func (j *clientIDJourney) readService(serviceID id.ServiceID) (map[string]any, string) {
	GinkgoHelper()
	response, err := j.Admin.AuthenticatedGET("/api/services/"+serviceID.String(), j.Principal)
	Expect(err).NotTo(HaveOccurred())
	Expect(response.StatusCode).To(Equal(http.StatusOK))
	etag := response.Header.Get("ETag")
	body, err := helpers.CredentialResponseObject(response)
	Expect(err).NotTo(HaveOccurred())
	return body, etag
}

// authorizeAgent creates the journey's agent once and stores one active grant per principal
// that covers every given service through the placeholder permission set.
func (j *clientIDJourney) authorizeAgent(principals []string, services ...id.ServiceID) {
	GinkgoHelper()
	ctx := context.Background()
	Expect(fixtures.SeedPlaceholderGrantData(ctx, j.Storage, services...)).To(Succeed())
	if j.agent == nil {
		j.agent = fixtures.ValidAgent()
		Expect(j.Storage.Agents().Create(ctx, j.agent)).To(Succeed())
	}
	covered := append([]id.ServiceID{fixtures.PlaceholderServiceID}, services...)
	for _, principal := range principals {
		grant := fixtures.ActiveGrant(principal, j.agent.ID, fixtures.PlaceholderServiceID, []string{"profile"})
		grant.GrantedPermissionSets = []storagedomain.GrantedPermissionSetEntry{fixtures.GrantEntry(fixtures.PlaceholderPermissionSetID, covered...)}
		Expect(j.Storage.UserGrants().Create(ctx, grant)).To(Succeed())
	}
}

// connect runs the browser authorization of a service for a principal through the broker and
// returns the client ID that the provider authorization request carried.
func (j *clientIDJourney) connect(principal string, serviceID id.ServiceID) string {
	GinkgoHelper()
	path := "/api/third-party/" + serviceID.String() + "/oauth2/authorize?redirect_uri=" + url.QueryEscape(j.Config.Server.EndUser.PublicURL+"/done")
	response, err := j.EndUser.AuthenticatedGET(path, principal)
	Expect(err).NotTo(HaveOccurred())
	return j.completeAuthorization(principal, response)
}

// completeAuthorization follows an authorization initiation response to the provider and back to
// the broker callback. The Google flavor sends the browser to Google, which no test can visit, so
// the callback then carries a provider code together with the state the broker sealed.
func (j *clientIDJourney) completeAuthorization(principal string, initiation *http.Response) string {
	GinkgoHelper()
	Expect(initiation.StatusCode).To(Equal(http.StatusFound))
	Expect(initiation.Body.Close()).To(Succeed())
	location, err := url.Parse(initiation.Header.Get("Location"))
	Expect(err).NotTo(HaveOccurred())
	providerClientID := location.Query().Get("client_id")
	var callback *url.URL
	if strings.HasPrefix(location.String(), j.Upstream.URL()) {
		callback, err = helpers.ProviderAuthorizationCallback(location.String())
		Expect(err).NotTo(HaveOccurred())
	} else {
		callback, err = url.Parse(location.Query().Get("redirect_uri"))
		Expect(err).NotTo(HaveOccurred())
		callback.RawQuery = url.Values{"code": {"cid-provider-code"}, "state": {location.Query().Get("state")}}.Encode()
	}
	response, err := j.EndUser.AuthenticatedGET(callback.RequestURI(), principal)
	Expect(err).NotTo(HaveOccurred())
	Expect(response.Body.Close()).To(Succeed())
	Expect(response.StatusCode).To(Equal(http.StatusFound))
	Expect(response.Header.Get("Location")).NotTo(ContainSubstring("error="), "the callback must establish the session")
	Expect(j.session(principal, callbackServiceID(callback))).NotTo(BeNil())
	return providerClientID
}

func callbackServiceID(callback *url.URL) id.ServiceID {
	GinkgoHelper()
	parts := strings.Split(strings.Trim(callback.Path, "/"), "/")
	Expect(len(parts)).To(BeNumerically(">=", 3))
	parsed, err := id.ParseServiceID(parts[2])
	Expect(err).NotTo(HaveOccurred())
	return parsed
}

// exchange posts an RFC 8693 third-party token exchange for the service's protected resource.
func (j *clientIDJourney) exchange(principal string, serviceID id.ServiceID) (int, map[string]any) {
	GinkgoHelper()
	Expect(j.agent).NotTo(BeNil(), "authorizeAgent must run before an exchange")
	tokens, err := helpers.BuildTokenExchangeJWTs(j.Upstream.GetPrivateKeyPEM(), j.Upstream.URL(), "token-exchange-broker", principal, j.agent.ID.String(), clientIDGateway, time.Now())
	Expect(err).NotTo(HaveOccurred())
	form := url.Values{
		"grant_type":            {"urn:ietf:params:oauth:grant-type:token-exchange"},
		"subject_token":         {tokens.SubjectToken},
		"subject_token_type":    {"urn:ietf:params:oauth:token-type:access_token"},
		"client_assertion_type": {"urn:ietf:params:oauth:client-assertion-type:jwt-bearer"},
		"client_assertion":      {tokens.ClientAssertion},
		"resource":              {j.resources[serviceID]},
	}
	response, err := j.EndUser.PublicPOST("/oauth2/token", "application/x-www-form-urlencoded", strings.NewReader(form.Encode()))
	Expect(err).NotTo(HaveOccurred())
	body, err := helpers.CredentialResponseObject(response)
	Expect(err).NotTo(HaveOccurred())
	return response.StatusCode, body
}

func (j *clientIDJourney) expectReleased(principal string, serviceID id.ServiceID, accessToken string) {
	GinkgoHelper()
	status, body := j.exchange(principal, serviceID)
	Expect(status).To(Equal(http.StatusOK), "token exchange response: %v", body)
	Expect(body).To(HaveKeyWithValue("access_token", accessToken))
}

// expectRecovery asserts the contract §3 response: invalid_grant with the service-page recovery
// error_uri and scope, and no token.
func (j *clientIDJourney) expectRecovery(principal string, serviceID id.ServiceID, identifier string) map[string]any {
	GinkgoHelper()
	status, body := j.exchange(principal, serviceID)
	Expect(status).To(Equal(http.StatusBadRequest), "token exchange response: %v", body)
	publicURL := j.Config.Server.EndUser.PublicURL
	serviceScope := publicURL + "/sessions/" + identifier
	Expect(body).To(HaveKeyWithValue("error", "invalid_grant"))
	Expect(body).To(HaveKeyWithValue("error_description", "User session is unavailable. Please re-authenticate."))
	Expect(body).To(HaveKeyWithValue("error_uri", publicURL+"/api/third-party/"+serviceID.String()+"/oauth2/authorize?redirect_uri="+url.QueryEscape(serviceScope)))
	Expect(body).To(HaveKeyWithValue("scope", serviceScope))
	Expect(body).NotTo(HaveKey("access_token"))
	encoded, err := json.Marshal(body)
	Expect(err).NotTo(HaveOccurred())
	Expect(string(encoded)).NotTo(ContainSubstring(clientIDAccessToken))
	Expect(string(encoded)).NotTo(ContainSubstring(clientIDRefreshToken))
	Expect(string(encoded)).NotTo(ContainSubstring("credential_identity_changed"), "the diagnostic is telemetry only")
	return body
}

// expectReauthenticationDiagnostic asserts the token-exchange failure record of contract §3.
func (j *clientIDJourney) expectReauthenticationDiagnostic(serviceID id.ServiceID) {
	GinkgoHelper()
	records, err := j.Logs.Records()
	Expect(err).NotTo(HaveOccurred())
	Expect(records).To(ContainElement(SatisfyAll(
		HaveKeyWithValue("token_exchange.service.id", serviceID.String()),
		HaveKeyWithValue("token_exchange.failure_detail", "credential_identity_changed"),
		HaveKeyWithValue("token_exchange.outcome", "reauth_required"),
		HaveKeyWithValue("token_exchange.recovery_action", "reauthenticate"),
		HaveKeyWithValue("token_exchange.recovery_target", "provider_session"),
		HaveKeyWithValue("token_exchange.failure_stage", BeElementOf("session_lookup", "refresh")),
	)))
}

// expectCredentialSourceEvent asserts a session.oauth2.credential_source_failed record of the service.
func (j *clientIDJourney) expectCredentialSourceEvent(serviceID id.ServiceID, operation, reason string) {
	GinkgoHelper()
	records, err := j.Logs.Records()
	Expect(err).NotTo(HaveOccurred())
	Expect(records).To(ContainElement(SatisfyAll(
		HaveKeyWithValue("event", "session.oauth2.credential_source_failed"),
		HaveKeyWithValue("service_id", serviceID.String()),
		HaveKeyWithValue("operation", operation),
		HaveKeyWithValue("outcome", "failed"),
		HaveKeyWithValue("reason", reason),
	)))
}

func (j *clientIDJourney) session(principal string, serviceID id.ServiceID) *storagedomain.UserSession {
	GinkgoHelper()
	session, err := j.Storage.UserSessions().FindByPrincipalAndService(context.Background(), id.Principal(principal), serviceID)
	Expect(err).NotTo(HaveOccurred())
	return session
}

// rewriteSession stores a changed copy of the session through the production session repository.
func (j *clientIDJourney) rewriteSession(principal string, serviceID id.ServiceID, change func(*storagedomain.UserSession)) {
	GinkgoHelper()
	session := j.session(principal, serviceID)
	Expect(session).NotTo(BeNil())
	updated := *session
	change(&updated)
	Expect(j.Storage.UserSessions().Create(context.Background(), &updated)).To(Succeed())
}

// forgetEstablishedClientID turns a connected session into one from a release that did not
// record the client ID of its code exchange (US1.4, US2.5).
func (j *clientIDJourney) forgetEstablishedClientID(principal string, serviceID id.ServiceID) {
	GinkgoHelper()
	j.rewriteSession(principal, serviceID, func(session *storagedomain.UserSession) { session.UpstreamClientID = nil })
	Expect(j.session(principal, serviceID).UpstreamClientID).To(BeNil())
}

func (j *clientIDJourney) expireAccessToken(principal string, serviceID id.ServiceID) {
	GinkgoHelper()
	past := time.Now().Add(-time.Hour)
	j.rewriteSession(principal, serviceID, func(session *storagedomain.UserSession) { session.AccessTokenExpiresAt = &past })
}

// sessionSummary returns the session-list entry of the service and the raw list response.
func (j *clientIDJourney) sessionSummary(principal string, serviceID id.ServiceID) (map[string]any, string) {
	GinkgoHelper()
	response, err := j.EndUser.AuthenticatedGET("/api/third-party/sessions", principal)
	Expect(err).NotTo(HaveOccurred())
	Expect(response.StatusCode).To(Equal(http.StatusOK))
	raw, err := io.ReadAll(response.Body)
	Expect(err).NotTo(HaveOccurred())
	Expect(response.Body.Close()).To(Succeed())
	var listed struct {
		Data struct {
			Sessions []map[string]any `json:"sessions"`
		} `json:"data"`
	}
	Expect(json.Unmarshal(raw, &listed)).To(Succeed())
	for _, summary := range listed.Data.Sessions {
		if summary["service_id"] == serviceID.String() {
			return summary, string(raw)
		}
	}
	Fail("the session list has no entry for service " + serviceID.String())
	return nil, ""
}

func (j *clientIDJourney) tokenRequestCount() int {
	return len(j.Upstream.GetTokenRequests())
}

// spanMark returns the number of spans ended so far, so that a later check covers only the
// spans of the requests that follow.
func (j *clientIDJourney) spanMark() int {
	return len(j.spans.Ended())
}

// signalLeaks reports every log record, span ended after spanMark, and metric attribute that
// carries a sentinel.
func (j *clientIDJourney) signalLeaks(spanMark int, sentinels []string) []string {
	leaks := helpers.TelemetryCapture{Logs: j.Logs, Metrics: j.metrics}.SentinelLeaks(sentinels)
	for _, span := range j.spans.Ended()[spanMark:] {
		texts := []string{span.Name(), span.Status().Description}
		for _, attribute := range span.Attributes() {
			texts = append(texts, string(attribute.Key)+"="+attribute.Value.String())
		}
		for _, event := range span.Events() {
			texts = append(texts, event.Name)
			for _, attribute := range event.Attributes {
				texts = append(texts, string(attribute.Key)+"="+attribute.Value.String())
			}
		}
		for _, text := range texts {
			for _, sentinel := range sentinels {
				if strings.Contains(text, sentinel) {
					leaks = append(leaks, "span "+span.Name()+" contains "+sentinel)
				}
			}
		}
	}
	return leaks
}

// credentialSentinels lists values that no signal and no token-request response may carry.
func credentialSentinels(extra ...string) []string {
	return append([]string{
		clientIDAccessToken, clientIDRefreshToken, clientIDRenewedAccessToken,
		fixtures.CredentialClientSecret, fixtures.RotatedCredentialSecret,
	}, extra...)
}

// identitySentinels lists the stored identity values that this feature must never expose.
func identitySentinels(extra ...string) []string {
	return append([]string{"client_id_invalidated_at", "client_identity_epoch", "upstream_client_id", "established_client_id"}, extra...)
}

// mixedClientSessions is the reachable US1.7 setup: two sessions established with client ID A
// and one with client ID B under a filesystem credential source, before an Admin update sets
// the stored client ID B.
type mixedClientSessions struct {
	serviceID  id.ServiceID
	previous   []string
	current    string
	identifier string
}

func startMixedClientSessions(j *clientIDJourney) mixedClientSessions {
	GinkgoHelper()
	const canonicalID = "mixed-client"
	binding, err := j.WritePair(fixtures.CredentialClientID, fixtures.CredentialClientSecret)
	Expect(err).NotTo(HaveOccurred())
	j.start(map[string]map[string]string{canonicalID: binding}, "")
	setup := mixedClientSessions{
		serviceID:  j.register(canonicalID, "filesystem", nil),
		previous:   []string{fixtures.DefaultPrincipal().String(), fixtures.AnotherPrincipal().String()},
		current:    clientIDThirdPrincipal,
		identifier: canonicalID,
	}
	j.authorizeAgent(append(setup.previous, setup.current), setup.serviceID)
	for _, principal := range setup.previous {
		Expect(j.connect(principal, setup.serviceID)).To(Equal(fixtures.CredentialClientID))
	}
	Expect(helpers.PublishCredentialPair(binding, fixtures.AlternateCredentialClientID, fixtures.RotatedCredentialSecret)).To(Succeed())
	Expect(j.connect(setup.current, setup.serviceID)).To(Equal(fixtures.AlternateCredentialClientID))
	return setup
}

// startFilesystemSession connects the default principal to a filesystem service whose files hold
// client ID A, and returns the service and its credential binding.
func startFilesystemSession(j *clientIDJourney, canonicalID string) (id.ServiceID, map[string]string) {
	GinkgoHelper()
	binding, err := j.WritePair(fixtures.CredentialClientID, fixtures.CredentialClientSecret)
	Expect(err).NotTo(HaveOccurred())
	j.start(map[string]map[string]string{canonicalID: binding}, "")
	serviceID := j.register(canonicalID, "filesystem", nil)
	j.authorizeAgent([]string{j.Principal}, serviceID)
	Expect(j.connect(j.Principal, serviceID)).To(Equal(fixtures.CredentialClientID))
	return serviceID, binding
}

// clientIDSweepSummary is the response of POST /api/sessions/sweep.
type clientIDSweepSummary struct {
	Refreshed      int  `json:"refreshed"`
	Skipped        int  `json:"skipped"`
	Failed         int  `json:"failed"`
	TotalEvaluated int  `json:"total_evaluated"`
	DryRun         bool `json:"dry_run"`
}

// sweep runs the Admin session sweep and returns its summary.
func (j *clientIDJourney) sweep(body string) clientIDSweepSummary {
	GinkgoHelper()
	response, err := j.Admin.AuthenticatedPOST("/api/sessions/sweep", fixtures.AdminPrincipal().String(), "application/json", strings.NewReader(body))
	Expect(err).NotTo(HaveOccurred())
	defer func() { Expect(response.Body.Close()).To(Succeed()) }()
	Expect(response.StatusCode).To(Equal(http.StatusOK))
	var summary clientIDSweepSummary
	Expect(json.NewDecoder(response.Body).Decode(&summary)).To(Succeed())
	Expect(summary.Refreshed + summary.Skipped + summary.Failed).To(Equal(summary.TotalEvaluated))
	return summary
}

// startStoredSession connects the default principal to a stored confidential service with client ID A.
func startStoredSession(j *clientIDJourney, canonicalID string) id.ServiceID {
	GinkgoHelper()
	j.start(nil, "")
	serviceID := j.register(canonicalID, "stored", nil)
	j.authorizeAgent([]string{j.Principal}, serviceID)
	Expect(j.connect(j.Principal, serviceID)).To(Equal(fixtures.CredentialClientID))
	return serviceID
}

// googleServiceAccountJSON returns the Google service-account fixture with the given client ID
// and a token endpoint on the mock provider.
func googleServiceAccountJSON(clientID, tokenURI string) string {
	GinkgoHelper()
	var document map[string]any
	Expect(json.Unmarshal([]byte(fixtures.GoogleServiceAccountFixtureJSON()), &document)).To(Succeed())
	document["client_id"] = clientID
	document["token_uri"] = tokenURI
	encoded, err := json.Marshal(document)
	Expect(err).NotTo(HaveOccurred())
	return string(encoded)
}

// impersonationTarget is the US3.4 setup: a local-mode broker with one signed impersonation rule,
// a target agent that requires the service, and a grant whose only service is that service.
type impersonationTarget struct {
	issuer    *helpers.MockJWKSServer
	agent     *storagedomain.Agent
	serviceID id.ServiceID
}

func startImpersonationTarget(j *clientIDJourney) impersonationTarget {
	GinkgoHelper()
	ctx := context.Background()
	issuer := helpers.NewMockJWKSServer()
	DeferCleanup(issuer.Close)
	cfg := fixtures.LocalConfig()
	cfg.Security.SkipThirdpartyHTTPSValidation = true
	cfg.OAuth2AuthServer.Impersonation = &ports.ImpersonationConfig{
		AudiencePrefix: imperAudience,
		Rules: []ports.ImpersonationRuleConfig{
			imperSignedRule("client-id-gateway", issuer.URL(), issuer.JWKSURL(), `client_assertion.sub == "gateway-prod"`),
		},
	}
	j.startApplication(cfg)
	Expect(helpers.ProvisionSigningKey(j.Admin.BaseURL())).To(Succeed())
	serviceID := j.register("impersonation-crm", "stored", nil)

	set := &storagedomain.PermissionSet{Name: "Client ID impersonation set", Description: "Covers the impersonation service"}
	Expect(fixtures.SeedPermissionSet(ctx, j.Storage, set, fixtures.SetService{
		ServiceID: serviceID, Scopes: []string{"profile"}, RequirementType: storagedomain.RequirementTypeOptional,
	})).To(Succeed())
	agent := fixtures.AgentWithClientID("client-id-impersonation-target")
	agent.PermissionSets = []storagedomain.AgentPermissionSetEntry{{PermissionSetID: set.ID, RequirementType: storagedomain.RequirementTypeMandatory}}
	agent.ServiceRequirements = []storagedomain.ServiceRequirement{{
		ServiceID: serviceID, RequirementType: storagedomain.RequirementTypeMandatory, RequiredScopes: []string{"profile"},
	}}
	Expect(j.Storage.Agents().Create(ctx, agent)).To(Succeed())
	grant := fixtures.ActiveGrant(j.Principal, agent.ID, serviceID, []string{"profile"})
	grant.GrantedPermissionSets = []storagedomain.GrantedPermissionSetEntry{fixtures.GrantEntry(set.ID, serviceID)}
	Expect(j.Storage.UserGrants().Create(ctx, grant)).To(Succeed())
	Expect(j.connect(j.Principal, serviceID)).To(Equal(fixtures.CredentialClientID))
	return impersonationTarget{issuer: issuer, agent: agent, serviceID: serviceID}
}

func (t impersonationTarget) request(j *clientIDJourney) (int, map[string]any) {
	GinkgoHelper()
	now := time.Now()
	sign := func(subject string) string {
		token, err := t.issuer.SignJWT(map[string]any{
			"iss": t.issuer.URL(), "sub": subject, "aud": imperAudience, "iat": now.Unix(), "exp": now.Add(time.Hour).Unix(),
		})
		Expect(err).NotTo(HaveOccurred())
		return token
	}
	form := url.Values{
		"grant_type":            {imperGrant},
		"audience":              {imperAudience + "/" + t.agent.ID.String()},
		"client_assertion_type": {imperBearerTyp},
		"client_assertion":      {sign("gateway-prod")},
		"actor_token_type":      {imperJWTType},
		"actor_token":           {sign("actor-1")},
		"subject_token_type":    {imperJWTType},
		"subject_token":         {sign(j.Principal)},
	}
	response, err := j.EndUser.PublicPOST("/oauth2/token", "application/x-www-form-urlencoded", strings.NewReader(form.Encode()))
	Expect(err).NotTo(HaveOccurred())
	body, err := helpers.CredentialResponseObject(response)
	Expect(err).NotTo(HaveOccurred())
	return response.StatusCode, body
}

// consentConnectionStatus returns the agent consent screen's connection status of the service.
func (t impersonationTarget) consentConnectionStatus(j *clientIDJourney) string {
	GinkgoHelper()
	response, err := j.EndUser.AuthenticatedGET("/api/consent/agents/"+t.agent.ID.String(), j.Principal)
	Expect(err).NotTo(HaveOccurred())
	Expect(response.StatusCode).To(Equal(http.StatusOK))
	body := decodeJSON[map[string]any](response)
	data, ok := body["data"].(map[string]any)
	Expect(ok).To(BeTrue())
	services, ok := data["services"].([]any)
	Expect(ok).To(BeTrue())
	for _, entry := range services {
		service, ok := entry.(map[string]any)
		Expect(ok).To(BeTrue())
		if service["serviceId"] == t.serviceID.String() {
			status, _ := service["connectionStatus"].(string)
			return status
		}
	}
	Fail("the consent screen does not list service " + t.serviceID.String())
	return ""
}

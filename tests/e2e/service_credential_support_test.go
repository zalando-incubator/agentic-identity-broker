package e2e_test

import (
	"encoding/json"
	"maps"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strconv"
	"strings"
	"sync"
	"time"

	. "github.com/onsi/ginkgo/v2"
	. "github.com/onsi/gomega"

	"github.com/agentic-identity-broker/agentic-identity-broker/internal/domain/id"
	"github.com/agentic-identity-broker/agentic-identity-broker/tests/e2e/bootstrap"
	"github.com/agentic-identity-broker/agentic-identity-broker/tests/e2e/fixtures"
	"github.com/agentic-identity-broker/agentic-identity-broker/tests/e2e/helpers"
)

const (
	useCredentialResource  = "use PUT /api/services/{service-id}/credential"
	destinationRefusal     = "issuer_uri or token_endpoint change requires a credential write"
	credentialEchoRefusal  = "credential differs from the stored credential; " + useCredentialResource
	conversionRefusal      = "conversion to a discovery-backed client requires a service without a stored secret"
	googleFlavorRefusal    = "oauth2_flavor change to or from google requires a credential write; " + useCredentialResource
	leaveDiscoveryRefusal  = "leaving discovery management requires a credential write; " + useCredentialResource
	filesystemRenameRefuse = "canonical_id change of a filesystem service requires a credential write; " + useCredentialResource
	credentialIcon         = `<svg xmlns="http://www.w3.org/2000/svg" viewBox="0 0 24 24"><circle cx="12" cy="12" r="8"/></svg>`
)

// credentialBroker drives one broker through its Admin API and the user connection flow.
type credentialBroker struct {
	*helpers.OAuth2CredentialJourney
	discovery       *helpers.MockProtectedResourceProvider
	discoveryClient *http.Client
}

// serviceState is one read of a service: everything a refused write must leave unchanged.
type serviceState struct {
	Body map[string]any
	ETag string
	Raw  string
}

func (s serviceState) credential() map[string]any {
	GinkgoHelper()
	Expect(s.Body).To(HaveKeyWithValue("credential", BeAssignableToTypeOf(map[string]any{})), "%s", s.Raw)
	return s.Body["credential"].(map[string]any)
}

func (s serviceState) version() int {
	GinkgoHelper()
	version, err := strconv.Atoi(strings.Trim(s.ETag, `"`))
	Expect(err).NotTo(HaveOccurred(), "ETag %s", s.ETag)
	return version
}

// configuration returns the read body as a new configuration write with changes applied. A nil change
// removes the member.
func (s serviceState) configuration(changes map[string]any) map[string]any {
	body := maps.Clone(s.Body)
	for name, value := range changes {
		if value == nil {
			delete(body, name)
			continue
		}
		body[name] = value
	}
	return body
}

// newCredentialBroker must run in a setup node or before the first request of a test.
func newCredentialBroker() *credentialBroker {
	GinkgoHelper()
	journey, err := helpers.NewOAuth2CredentialJourney()
	Expect(err).NotTo(HaveOccurred())
	DeferCleanup(journey.Close)
	return &credentialBroker{OAuth2CredentialJourney: journey}
}

func startCredentialBroker() *credentialBroker {
	GinkgoHelper()
	broker := newCredentialBroker()
	Expect(broker.Start(nil)).To(Succeed())
	return broker
}

// startHostedIdentityBroker starts a broker whose public URL is valid for a hosted CIMD client identity.
func startHostedIdentityBroker() *credentialBroker {
	GinkgoHelper()
	broker := newCredentialBroker()
	document := fixtures.CredentialConfigurationDocument(broker.Upstream.URL(), map[string]map[string]string{}, 8000, 14000)
	document["server"].(map[string]any)["enduser"].(map[string]any)["public_url"] = fixtures.CIMDEndUserPublicURL
	Expect(broker.StartDocument(document)).To(Succeed())
	return broker
}

// startDiscoveryBroker starts a broker that reaches the scenario's resource and issuers, and a second
// confidential issuer that a test can add.
func startDiscoveryBroker(scenario fixtures.ProtectedResourceScenario) *credentialBroker {
	GinkgoHelper()
	broker := newCredentialBroker()
	broker.discovery = helpers.NewMockProtectedResourceProvider(scenario)
	DeferCleanup(broker.discovery.Close)
	hosts := append(dcrAllowedHosts(scenario), dcrAllowedHosts(fixtures.ConfidentialDCRSecondIssuer())...)
	broker.discoveryClient = bootstrap.NewProtectedResourceHTTPClient(broker.discovery.Server, hosts...)
	Expect(broker.StartWithProtectedResource(broker.discovery, scenario.ClientName, hosts...)).To(Succeed())
	return broker
}

// credentialOf returns the credential member of a service request or of a service response.
func credentialOf(document map[string]any) map[string]any {
	GinkgoHelper()
	Expect(document).To(HaveKeyWithValue("credential", BeAssignableToTypeOf(map[string]any{})))
	return document["credential"].(map[string]any)
}

// expectStoredSecret checks what a service response states about its secret. No response shows it.
func expectStoredSecret(service map[string]any, stored bool) {
	GinkgoHelper()
	Expect(service).NotTo(HaveKey("client_secret"))
	Expect(credentialOf(service)).NotTo(HaveKey("client_secret"))
	Expect(credentialOf(service)).To(HaveKeyWithValue("secret_stored", stored))
}

// expectFilesystemCredential checks that a filesystem service exposes no identity and no secret.
func expectFilesystemCredential(service map[string]any) {
	GinkgoHelper()
	expectStoredSecret(service, false)
	Expect(credentialOf(service)).To(And(HaveKeyWithValue("credential_source", "filesystem"), Not(HaveKey("client_id"))))
}

// replaceServiceCredential states the complete credential of a service under its current ETag.
func replaceServiceCredential(server *bootstrap.TestServer, principal, serviceID string, credential map[string]any) *http.Response {
	GinkgoHelper()
	path := "/api/services/" + serviceID + "/credential"
	current, err := server.AuthenticatedGET(path, principal)
	Expect(err).NotTo(HaveOccurred())
	Expect(current.StatusCode).To(Equal(http.StatusOK))
	Expect(current.Body.Close()).To(Succeed())
	encoded, err := json.Marshal(credential)
	Expect(err).NotTo(HaveOccurred())
	headers := map[string]string{"Content-Type": "application/json", "If-Match": current.Header.Get("ETag")}
	response, err := server.DirectRequest(http.MethodPut, path, principal, headers, strings.NewReader(string(encoded)))
	Expect(err).NotTo(HaveOccurred())
	return response
}

func (b *credentialBroker) request(method, path, ifMatch string, body any) helpers.CapturedResponse {
	GinkgoHelper()
	response, err := b.AdminRequest(method, path, ifMatch, body)
	Expect(err).NotTo(HaveOccurred())
	return response
}

func (b *credentialBroker) create(request map[string]any) id.ServiceID {
	GinkgoHelper()
	response := b.request(http.MethodPost, "/api/services", "", request)
	Expect(response.StatusCode).To(Equal(http.StatusCreated), "%s", response.Body)
	object, err := response.Object()
	Expect(err).NotTo(HaveOccurred())
	serviceID, err := id.ParseServiceID(object["id"].(string))
	Expect(err).NotTo(HaveOccurred())
	return serviceID
}

// createStored creates the stored static confidential service of the journeys without protected resources.
func (b *credentialBroker) createStored(canonicalID string) id.ServiceID {
	GinkgoHelper()
	request := fixtures.CredentialServiceRequest(canonicalID, b.Upstream.URL(), "stored")
	delete(request, "protected_resources")
	return b.create(request)
}

func (b *credentialBroker) createGoogle(clientID, tokenURI string) id.ServiceID {
	GinkgoHelper()
	return b.create(map[string]any{
		"display_name":  "Google Drive",
		"oauth2_flavor": "google",
		"discovery":     map[string]any{"enable_discovery": false},
		"scopes":        []map[string]any{{"scope_value": "drive", "description": "Read files"}},
		"credential":    map[string]any{"client_secret": fixtures.GoogleServiceAccountKeyJSON(clientID, tokenURI)},
	})
}

func (b *credentialBroker) createDiscovered(scenario fixtures.ProtectedResourceScenario) id.ServiceID {
	GinkgoHelper()
	return b.create(dcrDiscoveryRequest(scenario, "Files MCP", ""))
}

func (b *credentialBroker) createHosted(method string) id.ServiceID {
	GinkgoHelper()
	return b.create(map[string]any{
		"display_name": "Hosted identity service",
		"issuer_uri":   b.Upstream.URL(),
		"discovery":    map[string]any{"enable_discovery": false},
		"endpoints":    providerEndpoints(b.Upstream.URL()),
		"scopes":       []map[string]any{{"scope_value": "profile", "description": "Synthetic profile"}},
		"credential":   map[string]any{"client_registration": "cimd", "token_endpoint_auth_method": method},
	})
}

func (b *credentialBroker) provisionCIMDKey() {
	GinkgoHelper()
	response := b.request(http.MethodPost, "/api/cimd-client-keys", "", map[string]any{"algorithm": "ES256"})
	Expect(response.StatusCode).To(Equal(http.StatusCreated), "%s", response.Body)
}

func (b *credentialBroker) read(serviceRef string) serviceState {
	GinkgoHelper()
	response := b.request(http.MethodGet, "/api/services/"+serviceRef, "", nil)
	Expect(response.StatusCode).To(Equal(http.StatusOK), "%s", response.Body)
	object, err := response.Object()
	Expect(err).NotTo(HaveOccurred())
	etag := response.Header.Get("ETag")
	Expect(etag).To(MatchRegexp(`^"[0-9]+"$`))
	return serviceState{Body: object, ETag: etag, Raw: string(response.Body)}
}

func (b *credentialBroker) configure(serviceID id.ServiceID, ifMatch string, body map[string]any) helpers.CapturedResponse {
	GinkgoHelper()
	return b.request(http.MethodPut, "/api/services/"+serviceID.String(), ifMatch, body)
}

func (b *credentialBroker) configured(serviceID id.ServiceID, ifMatch string, body map[string]any) serviceState {
	GinkgoHelper()
	response := b.configure(serviceID, ifMatch, body)
	Expect(response.StatusCode).To(Equal(http.StatusOK), "%s", response.Body)
	object, err := response.Object()
	Expect(err).NotTo(HaveOccurred())
	return serviceState{Body: object, ETag: response.Header.Get("ETag"), Raw: string(response.Body)}
}

func (b *credentialBroker) writeCredential(serviceRef, ifMatch string, body any) helpers.CapturedResponse {
	GinkgoHelper()
	response, err := b.WriteCredential(serviceRef, ifMatch, body)
	Expect(err).NotTo(HaveOccurred())
	return response
}

// replaceCredential sends an accepted credential write at the current ETag. It checks that the answer
// equals the credential block of the next read and shows no submitted secret, and that the ETag and
// changed_at moved. It returns that read.
func (b *credentialBroker) replaceCredential(serviceID id.ServiceID, body map[string]any) serviceState {
	GinkgoHelper()
	before := b.read(serviceID.String())
	awaitLaterChangedAt(before)
	response := b.writeCredential(serviceID.String(), before.ETag, body)
	Expect(response.StatusCode).To(Equal(http.StatusOK), "%s", response.Body)
	metadata, err := response.Object()
	Expect(err).NotTo(HaveOccurred())
	Expect(metadata).NotTo(HaveKey("client_secret"))
	if secret, ok := body["client_secret"].(string); ok {
		Expect(response.Text()).NotTo(ContainSubstring(secret))
	}
	after := b.read(serviceID.String())
	Expect(after.credential()).To(Equal(metadata))
	Expect(response.Header.Get("ETag")).To(Equal(after.ETag))
	Expect(after.version()).To(Equal(before.version() + 1))
	Expect(changedAt(after)).To(BeTemporally(">", changedAt(before)))
	return after
}

// awaitLaterChangedAt waits until a write can show a later changed_at: the Admin API states whole seconds.
func awaitLaterChangedAt(state serviceState) {
	GinkgoHelper()
	Eventually(time.Now).WithTimeout(3 * time.Second).WithPolling(20 * time.Millisecond).
		Should(BeTemporally(">=", changedAt(state).Add(time.Second)))
}

func changedAt(state serviceState) time.Time {
	GinkgoHelper()
	value, ok := state.credential()["changed_at"].(string)
	Expect(ok).To(BeTrue(), "changed_at of %s", state.Raw)
	parsed, err := time.Parse(time.RFC3339Nano, value)
	Expect(err).NotTo(HaveOccurred())
	return parsed
}

// withoutCredentialState drops the members that every credential write changes.
func withoutCredentialState(state serviceState, others ...string) map[string]any {
	body := maps.Clone(state.Body)
	for _, name := range append([]string{"credential", "updated_at"}, others...) {
		delete(body, name)
	}
	return body
}

func expectRefusal(response helpers.CapturedResponse, status int, code, message string) {
	GinkgoHelper()
	Expect(response.StatusCode).To(Equal(status), "%s", response.Body)
	envelope, err := response.Error()
	Expect(err).NotTo(HaveOccurred())
	Expect(envelope).To(Equal(helpers.ServiceAccountError{Error: code, Message: message}))
}

func expectMemberRefusal(response helpers.CapturedResponse, member string) {
	GinkgoHelper()
	expectRefusal(response, http.StatusBadRequest, "validation failed", member+" is not accepted here; "+useCredentialResource)
}

func expectErrorEnvelope(response helpers.CapturedResponse, status int) {
	GinkgoHelper()
	Expect(response.StatusCode).To(Equal(status), "%s", response.Body)
	envelope, err := response.Error()
	Expect(err).NotTo(HaveOccurred())
	Expect(envelope.Error).NotTo(BeEmpty())
}

// connect takes the user through the connection flow. The provider's token endpoint must answer.
func (b *credentialBroker) connect(serviceID id.ServiceID) {
	GinkgoHelper()
	response, err := b.CompleteAtBroker(serviceID)
	Expect(err).NotTo(HaveOccurred())
	defer func() { _ = response.Body.Close() }()
	Expect(response.StatusCode).To(Equal(http.StatusFound))
	location, err := url.Parse(response.Header.Get("Location"))
	Expect(err).NotTo(HaveOccurred())
	Expect(location.Query().Get("success")).To(Equal("true"), "%s", location)
}

// expectProviderReceives connects a user and compares the client that the provider authenticated.
func (b *credentialBroker) expectProviderReceives(serviceID id.ServiceID, clientID, clientSecret string) {
	GinkgoHelper()
	count := len(b.Upstream.GetTokenRequests())
	b.connect(serviceID)
	requests := b.Upstream.GetTokenRequests()
	Expect(requests).To(HaveLen(count + 1))
	Expect(tokenClient(requests[count])).To(Equal([]string{clientID, clientSecret}))
}

// tokenClient returns the client ID and secret that a token request authenticated with.
func tokenClient(request helpers.CapturedTokenRequest) []string {
	GinkgoHelper()
	clientID, clientSecret, err := helpers.CredentialTokenRequest(request)
	Expect(err).NotTo(HaveOccurred())
	return []string{clientID, clientSecret}
}

// expectNoTokenRequest checks that a service without usable credential files sends nothing.
func (b *credentialBroker) expectNoTokenRequest(serviceID id.ServiceID) {
	GinkgoHelper()
	count := len(b.Upstream.GetTokenRequests())
	response, err := b.Authorize(serviceID)
	Expect(err).NotTo(HaveOccurred())
	defer func() { _ = response.Body.Close() }()
	Expect(response.StatusCode).NotTo(Equal(http.StatusFound))
	Expect(b.Upstream.GetTokenRequests()).To(HaveLen(count))
}

func (b *credentialBroker) expectUnchanged(serviceID id.ServiceID, before serviceState) {
	GinkgoHelper()
	Expect(b.read(serviceID.String())).To(Equal(before))
}

func (b *credentialBroker) listServices() []map[string]any {
	GinkgoHelper()
	response := b.request(http.MethodGet, "/api/services", "", nil)
	Expect(response.StatusCode).To(Equal(http.StatusOK), "%s", response.Body)
	var services []map[string]any
	Expect(json.Unmarshal(response.Body, &services)).To(Succeed())
	return services
}

func (b *credentialBroker) terminateSession(serviceID id.ServiceID) {
	GinkgoHelper()
	response, err := b.EndUser.DirectRequest(http.MethodDelete, "/api/third-party/"+serviceID.String()+"/session", b.Principal, nil, nil)
	Expect(err).NotTo(HaveOccurred())
	defer func() { _ = response.Body.Close() }()
	Expect(response.StatusCode).To(BeNumerically("<", http.StatusMultipleChoices))
}

func providerEndpoints(providerURL string) map[string]any {
	return map[string]any{
		"authorize_endpoint": providerURL + "/oauth/authorize",
		"token_endpoint":     providerURL + "/oauth/token",
	}
}

// movedProviderRequest is one token request that a movedProvider received.
type movedProviderRequest struct {
	Path, ClientID, ClientSecret string
}

// movedProvider answers token requests on every path and publishes metadata that names metadataPath.
type movedProvider struct {
	server       *httptest.Server
	metadataPath string
	mu           sync.Mutex
	received     []movedProviderRequest
}

func newMovedProvider(issuer, metadataPath string) *movedProvider {
	GinkgoHelper()
	provider := &movedProvider{metadataPath: metadataPath}
	provider.server = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		if r.Method == http.MethodGet {
			stated := issuer
			if stated == "" {
				stated = provider.URL()
			}
			_ = json.NewEncoder(w).Encode(map[string]string{
				"issuer":                 stated,
				"authorization_endpoint": provider.URL() + "/oauth/authorize",
				"token_endpoint":         provider.URL() + metadataPath,
			})
			return
		}
		if err := r.ParseForm(); err != nil {
			http.Error(w, "invalid form", http.StatusBadRequest)
			return
		}
		clientID, clientSecret, err := helpers.CredentialTokenRequest(helpers.CapturedTokenRequest{Header: r.Header.Clone(), Body: r.PostForm.Encode()})
		if err != nil {
			http.Error(w, "invalid client", http.StatusBadRequest)
			return
		}
		provider.mu.Lock()
		provider.received = append(provider.received, movedProviderRequest{Path: r.URL.Path, ClientID: clientID, ClientSecret: clientSecret})
		provider.mu.Unlock()
		_ = json.NewEncoder(w).Encode(map[string]any{"access_token": "moved-access-token", "token_type": "Bearer", "expires_in": 3600, "refresh_token": "moved-refresh-token"})
	}))
	DeferCleanup(provider.server.Close)
	return provider
}

func (p *movedProvider) URL() string { return p.server.URL }

func (p *movedProvider) requests() []movedProviderRequest {
	p.mu.Lock()
	defer p.mu.Unlock()
	return append([]movedProviderRequest(nil), p.received...)
}

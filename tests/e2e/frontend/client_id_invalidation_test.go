package e2e_test

import (
	"bytes"
	"context"
	"encoding/json"
	"net/http"
	"net/url"
	"strings"
	"time"

	"github.com/mxschmitt/playwright-go"
	. "github.com/onsi/ginkgo/v2"
	. "github.com/onsi/gomega"

	"github.com/agentic-identity-broker/agentic-identity-broker/tests/e2e/bootstrap"
	"github.com/agentic-identity-broker/agentic-identity-broker/tests/e2e/fixtures"
	"github.com/agentic-identity-broker/agentic-identity-broker/tests/e2e/helpers"
	"github.com/agentic-identity-broker/agentic-identity-broker/tests/e2e/pages"
)

var _ = Describe("Client-ID session invalidation on the sessions page", Label("client-id-session-invalidation", "US3", "built-frontend"), func() {
	const serviceName = "Acme CRM"

	var (
		ctx          context.Context
		broker       *bootstrap.TestServer
		admin        *bootstrap.TestServer
		principal    string
		serviceID    string
		serviceBody  map[string]any
		sessionsPage *pages.SessionsPage
	)

	adminJSON := func(method, path, ifMatch string, body any) map[string]any {
		GinkgoHelper()
		encoded, err := json.Marshal(body)
		Expect(err).NotTo(HaveOccurred())
		headers := map[string]string{"Content-Type": "application/json"}
		if ifMatch != "" {
			headers["If-Match"] = ifMatch
		}
		response, err := admin.DirectRequest(method, path, principal, headers, bytes.NewReader(encoded))
		Expect(err).NotTo(HaveOccurred())
		decoded, err := helpers.CredentialResponseObject(response)
		Expect(err).NotTo(HaveOccurred())
		Expect(response.StatusCode).To(BeElementOf(http.StatusOK, http.StatusCreated), "admin response: %v", decoded)
		return decoded
	}

	BeforeEach(func() {
		ctx = context.Background()
		principal = fixtures.DefaultPrincipal().String()
		upstream := GetMockUpstream().WithSuccessfulTokenResponse().WithAccessToken("acme-crm-access").WithRefreshToken("acme-crm-refresh").WithExpiresIn(3600)

		config := fixtures.OAuth2ConfigWithUpstream(upstream.URL())
		config.Security.SkipThirdpartyHTTPSValidation = true
		builder, err := bootstrap.NewTestServerBuilder(config, GetTestStorage(), bootstrap.NewServerFactory(config, GetLogger()), GetLogger())
		Expect(err).NotTo(HaveOccurred())
		broker, err = builder.Build()
		Expect(err).NotTo(HaveOccurred())
		DeferCleanup(broker.Close)
		admin, err = bootstrap.NewAdminTestServer(broker.App(), GetLogger())
		Expect(err).NotTo(HaveOccurred())
		DeferCleanup(admin.CloseListener)

		serviceBody = fixtures.CredentialServiceRequest("acme-crm", upstream.URL(), "stored")
		serviceBody["display_name"] = serviceName
		serviceBody["protected_resources"] = []string{upstream.URL() + "/resource/acme-crm"}
		created := adminJSON(http.MethodPost, "/api/services", "", serviceBody)
		serviceID = created["id"].(string)

		By("connecting the service with client ID A through the provider")
		initiation, err := broker.AuthenticatedGET("/api/third-party/"+serviceID+"/oauth2/authorize?redirect_uri="+url.QueryEscape(broker.BaseURL()+"/sessions"), principal)
		Expect(err).NotTo(HaveOccurred())
		Expect(initiation.Body.Close()).To(Succeed())
		Expect(initiation.StatusCode).To(Equal(http.StatusFound))
		callback, err := helpers.ProviderAuthorizationCallback(initiation.Header.Get("Location"))
		Expect(err).NotTo(HaveOccurred())
		connected, err := broker.AuthenticatedGET(callback.RequestURI(), principal)
		Expect(err).NotTo(HaveOccurred())
		Expect(connected.Body.Close()).To(Succeed())
		Expect(connected.StatusCode).To(Equal(http.StatusFound))
		Expect(connected.Header.Get("Location")).NotTo(ContainSubstring("error="))

		By("changing the service's client ID to B through the Admin API")
		Expect(adminJSON(http.MethodPut, "/api/services/"+serviceID+"/credential", `"1"`, map[string]any{
			"credential_source": "stored",
			"client_id":         fixtures.AlternateCredentialClientID,
			"client_secret":     fixtures.RotatedCredentialSecret,
		})).To(HaveKeyWithValue("client_id", fixtures.AlternateCredentialClientID))

		sessionsPage = pages.NewSessionsPage(GetTestPage(), broker.BaseURL())
	})

	// Scenario US3.3 from specs/20261202-140239-client-id-session-invalidation/spec.md
	It("should show Login required for an invalidated session and start provider authorization on Login", func() {
		Expect(sessionsPage.NavigateToSessions(ctx)).To(Succeed())
		Eventually(func() (string, error) {
			return sessionsPage.SessionStatusBadge(ctx, serviceName)
		}).WithPolling(100 * time.Millisecond).Should(Equal("Login required"))
		Expect(sessionsPage.IsTextVisible(ctx, "Log in to reconnect")).To(BeTrue())
		Expect(sessionsPage.GetLoginButtonCount(ctx)).To(Equal(1))
		Expect(sessionsPage.GetRefreshButtonCount(ctx)).To(Equal(0), "an invalidated session must not offer Refresh")
		Expect(sessionsPage.GetTerminateButtonCount(ctx)).To(Equal(1))
		Expect(sessionsPage.TakeScreenshot(ctx, "sessions_client_id_invalidated_login_required")).To(Succeed())

		page := sessionsPage.GetPlaywrightPage()
		providerAuthorization := make(chan string, 1)
		providerPrefix := GetMockUpstream().URL() + "/oauth/authorize?"
		// Route handlers do not see the redirect from the broker to the provider, so the request event is observed.
		page.OnRequest(func(request playwright.Request) {
			if strings.HasPrefix(request.URL(), providerPrefix) {
				select {
				case providerAuthorization <- request.URL():
				default:
				}
			}
		})
		Expect(sessionsPage.ClickLoginButton(ctx)).To(Succeed())

		var requested string
		Eventually(providerAuthorization).Should(Receive(&requested))
		target, err := url.Parse(requested)
		Expect(err).NotTo(HaveOccurred())
		Expect(target.Query().Get("client_id")).To(Equal(fixtures.AlternateCredentialClientID))
		Expect(target.Query().Get("redirect_uri")).To(Equal(broker.BaseURL() + "/api/third-party/" + serviceID + "/oauth2/callback"))
		Eventually(func() (string, error) {
			return sessionsPage.SessionStatusBadge(ctx, serviceName)
		}).WithPolling(100*time.Millisecond).Should(Equal("Active"), "the provider callback replaces the session with one established with client ID B")
	})
})

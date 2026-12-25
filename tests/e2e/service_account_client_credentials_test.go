package e2e_test

import (
	"encoding/base64"
	"net/http"
	"net/url"

	. "github.com/onsi/ginkgo/v2"
	. "github.com/onsi/gomega"

	"github.com/agentic-identity-broker/agentic-identity-broker/tests/e2e/fixtures"
	"github.com/agentic-identity-broker/agentic-identity-broker/tests/e2e/helpers"
)

var _ = Describe("Service-account token requests", func() {
	Describe("User Story 3: the client-credentials grant", func() {
		var broker *tokenRequestBroker

		BeforeEach(func() {
			broker = newTokenRequestBroker()
			broker.SeedJourneys()
		})

		AfterEach(func() { broker.ExpectNoSecrets() })

		Context("when the credential holds a client secret", func() {
			// Scenario 3.1 from specs/20261223-194058-signed-assertions-client-credentials/spec.md
			It("requests a token with the client-credentials grant, the secret as configured and the effective scopes", func() {
				broker.Provider.AnswerWith(helpers.TokenSuccess("SYNTHETIC-billing-1-ffffffffffff", map[string]any{"expires_in": 1800, "scope": "invoices:read"}))
				self := broker.ClientCredentialsToken(broker.Journey.InvoiceBotID)

				response, body := broker.Exchange(self, fixtures.BillingResource)

				broker.ExpectProviderToken(response, body, "SYNTHETIC-billing-1-ffffffffffff", broker.Journey.InvoiceBotID)
				Expect(body["expires_in"]).To(BeNumerically("~", 1800, 5))
				requests := broker.Provider.Requests()
				Expect(requests).To(HaveLen(1))
				Expect(requests[0].Path).To(Equal("/billing/token"))
				Expect(requests[0].Form).To(Equal(url.Values{"grant_type": {"client_credentials"}, "scope": {"invoices:read"}}),
					"the account could obtain invoices:write; the broker asks for the granted scope only")
				Expect(requests[0].Authorization).To(Equal("Basic " + base64.StdEncoding.EncodeToString(
					[]byte(url.QueryEscape(fixtures.BillingClientID)+":"+url.QueryEscape(fixtures.BillingClientSecret)))))

				credential := fixtures.ClientSecretCredential(fixtures.BillingClientSecret)
				credential["token_endpoint_auth_method"] = "client_secret_post"
				broker.UpdateAccount(broker.Journey.BillingID, broker.Journey.BillingAccountID, []string{"invoices:read", "invoices:write"}, credential)
				broker.Exchange(self, fixtures.BillingResource)

				requests = broker.Provider.Requests()
				Expect(requests).To(HaveLen(2))
				Expect(requests[1].Authorization).To(BeEmpty())
				Expect(requests[1].Form).To(Equal(url.Values{"grant_type": {"client_credentials"}, "scope": {"invoices:read"},
					"client_id": {fixtures.BillingClientID}, "client_secret": {fixtures.BillingClientSecret}}))
			})
		})

		Context("when the credential holds a private key", func() {
			var key fixtures.ServiceAccountKey

			BeforeEach(func() {
				key = fixtures.NewRSAServiceAccountKey("billing-2026-11", 2048)
				broker.Keep(key.PEM)
				broker.RegisterKey(key)
				broker.UpdateAccount(broker.Journey.BillingID, broker.Journey.BillingAccountID, []string{"invoices:read"}, fixtures.PrivateKeyJWTCredential(key))
			})

			// Scenario 3.2 from specs/20261223-194058-signed-assertions-client-credentials/spec.md
			It("authenticates with a private_key_jwt client assertion and sends no secret", func() {
				broker.Provider.AnswerWith(helpers.TokenSuccess("SYNTHETIC-billing-2-gggggggggggg", nil))
				self := broker.ClientCredentialsToken(broker.Journey.InvoiceBotID)

				response, body := broker.Exchange(self, fixtures.BillingResource)

				broker.ExpectProviderToken(response, body, "SYNTHETIC-billing-2-gggggggggggg", broker.Journey.InvoiceBotID)
				requests := broker.Provider.Requests()
				Expect(requests).To(HaveLen(1))
				request := requests[0]
				Expect(request.Authorization).To(BeEmpty())
				Expect(request.Form).To(Equal(url.Values{
					"grant_type": {"client_credentials"}, "scope": {"invoices:read"}, "client_id": {fixtures.BillingClientID},
					"client_assertion_type": {helpers.JWTBearerAssertionType}, "client_assertion": {request.Assertion},
				}))
				expectAssertionClaims(request)
				Expect(request.Header).To(HaveKeyWithValue("alg", "RS256"))
				Expect(request.Header).To(HaveKeyWithValue("kid", key.KeyID))
				Expect(request.Claims).To(HaveKeyWithValue("iss", fixtures.BillingClientID))
				Expect(request.Claims).To(HaveKeyWithValue("sub", fixtures.BillingClientID))
				Expect(request.Claims).To(HaveKeyWithValue("aud", []any{broker.Provider.URL("billing")}))
			})
		})

		Context("when an administrator grants access through a client_credentials account", func() {
			BeforeEach(func() {
				broker.UpdateAccount(broker.Journey.BillingID, broker.Journey.BillingAccountID, []string{"invoices:read"}, nil)
			})

			// Scenario 3.3 from specs/20261223-194058-signed-assertions-client-credentials/spec.md
			It("refuses a grant beyond the ceiling of a client_credentials account and accepts one within it", func() {
				path := "/api/agents/" + broker.Journey.InvoiceBotID.String() + "/self-grant"

				refused, err := broker.AdminCall(http.MethodPut, path, broker.Journey.InvoiceEditGrant(), http.StatusBadRequest).Error()

				Expect(err).NotTo(HaveOccurred())
				Expect(refused.Error).To(Equal("validation failed"))
				Expect(refused.Message).To(Equal("granted scopes exceed account ceiling for service " + broker.Journey.BillingID.String()))
				broker.AdminCall(http.MethodPut, path, broker.Journey.InvoiceReadGrant(), http.StatusOK)
			})
		})

		Context("when an administrator reads a client_credentials account", func() {
			// Scenario 3.4 from specs/20261223-194058-signed-assertions-client-credentials/spec.md
			It("shows the summary of each authentication variant and no secret or key", func() {
				path := broker.AccountPath(broker.Journey.BillingID, broker.Journey.BillingAccountID)
				read := broker.AdminCall(http.MethodGet, path, nil, http.StatusOK)
				object, err := read.Object()
				Expect(err).NotTo(HaveOccurred())
				Expect(object).To(HaveKeyWithValue("kind", "client_credentials"))
				Expect(object).To(HaveKeyWithValue("narrowing", "scope"))
				Expect(object["credential_summary"]).To(Equal(map[string]any{
					"format": "client_secret", "client_id": fixtures.BillingClientID, "token_endpoint_auth_method": "client_secret_basic",
				}))
				Expect(read.Text()).NotTo(ContainSubstring(fixtures.BillingClientSecret))

				key := fixtures.NewRSAServiceAccountKey("billing-2026-11", 2048)
				broker.Keep(key.PEM)
				broker.UpdateAccount(broker.Journey.BillingID, broker.Journey.BillingAccountID, []string{"invoices:read"}, fixtures.PrivateKeyJWTCredential(key))

				read = broker.AdminCall(http.MethodGet, path, nil, http.StatusOK)
				object, err = read.Object()
				Expect(err).NotTo(HaveOccurred())
				Expect(object).To(HaveKeyWithValue("narrowing", "scope"))
				Expect(object["credential_summary"]).To(Equal(map[string]any{
					"format": "private_key_jwt", "client_id": fixtures.BillingClientID, "key_id": key.KeyID, "fingerprint": key.Fingerprint(),
				}))
				for _, fragment := range secretFragments([]string{key.PEM}) {
					Expect(read.Text()).NotTo(ContainSubstring(fragment))
				}
			})
		})
	})
})

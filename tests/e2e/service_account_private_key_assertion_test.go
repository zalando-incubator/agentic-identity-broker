package e2e_test

import (
	"net/http"

	. "github.com/onsi/ginkgo/v2"
	. "github.com/onsi/gomega"

	"github.com/agentic-identity-broker/agentic-identity-broker/tests/e2e/fixtures"
	"github.com/agentic-identity-broker/agentic-identity-broker/tests/e2e/helpers"
)

var _ = Describe("Service-account token requests", func() {
	Describe("User Story 2: a provider that accepts signed assertions", func() {
		var broker *tokenRequestBroker

		BeforeEach(func() {
			broker = newTokenRequestBroker()
			broker.SeedJourneys()
		})

		AfterEach(func() { broker.ExpectNoSecrets() })

		expectDirectoryAssertion := func(key fixtures.ServiceAccountKey) {
			GinkgoHelper()
			requests := broker.Provider.Requests()
			Expect(requests).To(HaveLen(1))
			request := requests[0]
			Expect(request.Path).To(Equal("/directory/token"))
			Expect(request.Authorization).To(BeEmpty())
			Expect(request.Form).To(HaveLen(3), "grant_type, assertion and scope only")
			Expect(request.Form.Get("grant_type")).To(Equal(helpers.JWTBearerGrantType))
			Expect(request.Form.Get("scope")).To(Equal("directory:read"))
			expectAssertionClaims(request)
			Expect(request.Header).To(HaveKeyWithValue("alg", key.Algorithm))
			Expect(request.Header).To(HaveKeyWithValue("kid", key.KeyID))
			Expect(request.Claims).To(HaveKeyWithValue("iss", fixtures.DirectoryIssuer))
			Expect(request.Claims).To(HaveKeyWithValue("sub", fixtures.DirectoryIssuer))
			Expect(request.Claims).To(HaveKeyWithValue("aud", fixtures.DirectoryAudience))
			Expect(request.Claims).NotTo(HaveKey("scope"), "the scopes travel as the request parameter")
		}

		Context("when the credential states an EC P-256 key", func() {
			// Scenario 2.1 from specs/20261223-194058-signed-assertions-client-credentials/spec.md
			It("sends an ES256 assertion with the stated issuer, subject and audience and the scopes as parameter", func() {
				broker.Provider.AnswerWith(helpers.TokenSuccess("SYNTHETIC-directory-1-cccccccccccc", map[string]any{"scope": "directory:read"}))
				self := broker.ClientCredentialsToken(broker.Journey.OnboardingBotID)

				response, body := broker.Exchange(self, fixtures.DirectoryResource)

				broker.ExpectProviderToken(response, body, "SYNTHETIC-directory-1-cccccccccccc", broker.Journey.OnboardingBotID)
				expectDirectoryAssertion(broker.Journey.DirectoryKey)
				Expect(broker.OnlyRecord(agentSubjectExchangedEvent)).NotTo(HaveKey("excess_scopes"))
			})
		})

		Context("when the credential states an RSA key of 2048 bits", func() {
			var key fixtures.ServiceAccountKey

			BeforeEach(func() {
				key = fixtures.NewRSAServiceAccountKey("rsa-2026-11", 2048)
				broker.Keep(key.PEM)
				broker.RegisterKey(key)
				broker.UpdateAccount(broker.Journey.DirectoryID, broker.Journey.DirectoryAccountID, []string{"directory:read"},
					fixtures.PrivateKeyCredential(key, broker.Provider.URL("directory")))
			})

			// Scenario 2.2 from specs/20261223-194058-signed-assertions-client-credentials/spec.md
			It("signs RS256 with an RSA key of 2048 bits", func() {
				broker.Provider.AnswerWith(helpers.TokenSuccess("SYNTHETIC-directory-2-dddddddddddd", nil))
				self := broker.ClientCredentialsToken(broker.Journey.OnboardingBotID)

				response, body := broker.Exchange(self, fixtures.DirectoryResource)

				broker.ExpectProviderToken(response, body, "SYNTHETIC-directory-2-dddddddddddd", broker.Journey.OnboardingBotID)
				expectDirectoryAssertion(key)
			})
		})

		Context("when the account holds a stored JWT", func() {
			var storedJWT string

			BeforeEach(func() {
				storedJWT = fixtures.AgentSubjectStoredJWTWithoutExp("onboarding-bot", "directory:read")
				broker.Keep(storedJWT)
				account := broker.UpdateAccount(broker.Journey.DirectoryID, broker.Journey.DirectoryAccountID, []string{"directory:read"},
					map[string]any{"format": "signed_jwt", "jwt": storedJWT})
				Expect(account.Narrowing).To(Equal("none"))
			})

			// Scenario 2.3 from specs/20261223-194058-signed-assertions-client-credentials/spec.md
			It("replaces a stored JWT with a private key, keeps ID and kind and never returns the stored JWT again", func() {
				self := broker.ClientCredentialsToken(broker.Journey.OnboardingBotID)
				before, beforeBody := broker.Exchange(self, fixtures.DirectoryResource)
				Expect(before.StatusCode).To(Equal(http.StatusOK), string(before.Body))
				Expect(beforeBody).To(HaveKeyWithValue("access_token", storedJWT))
				Expect(broker.Provider.Requests()).To(BeEmpty(), "a stored JWT needs no token request")

				account := broker.UpdateAccount(broker.Journey.DirectoryID, broker.Journey.DirectoryAccountID, []string{"directory:read"},
					fixtures.PrivateKeyCredential(broker.Journey.DirectoryKey, broker.Provider.URL("directory")))

				Expect(account.ID).To(Equal(broker.Journey.DirectoryAccountID.String()))
				Expect(account.Kind).To(Equal("jwt_bearer"))
				Expect(account.Narrowing).To(Equal("scope"))
				broker.Provider.AnswerWith(helpers.TokenSuccess("SYNTHETIC-directory-3-eeeeeeeeeeee", nil))
				for range 2 {
					response, body := broker.Exchange(self, fixtures.DirectoryResource)
					broker.ExpectProviderToken(response, body, "SYNTHETIC-directory-3-eeeeeeeeeeee", broker.Journey.OnboardingBotID)
				}
				Expect(broker.Provider.Requests()).To(HaveLen(1))
			})
		})
	})
})

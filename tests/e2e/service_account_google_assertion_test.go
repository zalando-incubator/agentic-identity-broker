package e2e_test

import (
	"net/http"

	. "github.com/onsi/ginkgo/v2"
	. "github.com/onsi/gomega"

	"github.com/agentic-identity-broker/agentic-identity-broker/tests/e2e/fixtures"
	"github.com/agentic-identity-broker/agentic-identity-broker/tests/e2e/helpers"
)

var _ = Describe("Service-account token requests", func() {
	Describe("User Story 1: two agents share one Google service account", func() {
		var broker *tokenRequestBroker

		BeforeEach(func() {
			broker = newTokenRequestBroker()
			broker.SeedJourneys()
		})

		AfterEach(func() { broker.ExpectNoSecrets() })

		Context("when an administrator registers a Google key file", func() {
			// Scenario 1.1 from specs/20261223-194058-signed-assertions-client-credentials/spec.md
			It("creates a Google-format account with its summary, narrowing by scope and no key in any response", func() {
				key := fixtures.NewRSAServiceAccountKey("9c1d7b3e4f2a", 2048)
				keyFile := fixtures.GoogleKeyFile(key, broker.Provider.URL("google"), nil)
				broker.Keep(key.PEM, keyFile)

				created := broker.AdminCall(http.MethodPost, helpers.ServiceAccountsPath(broker.Journey.GoogleID.String()),
					fixtures.ServiceAccountBody("drive-second", "jwt_bearer", fixtures.GoogleCeiling(), fixtures.GoogleCredential(keyFile)), http.StatusCreated)

				account, err := created.ServiceAccount()
				Expect(err).NotTo(HaveOccurred())
				Expect(account.Kind).To(Equal("jwt_bearer"))
				Expect(account.Narrowing).To(Equal("scope"))
				Expect(account.Scopes).To(Equal(fixtures.GoogleCeiling()))
				object, err := created.Object()
				Expect(err).NotTo(HaveOccurred())
				Expect(object["credential_summary"]).To(Equal(map[string]any{
					"format": "google_service_account_json", "client_email": fixtures.GoogleClientEmail, "key_id": key.KeyID,
					"token_endpoint": broker.Provider.URL("google"), "fingerprint": key.Fingerprint(),
				}))
				path := helpers.ServiceAccountPath(broker.Journey.GoogleID.String(), account.ID)
				status := broker.AdminCall(http.MethodGet, path+"/status", nil, http.StatusOK)
				statusObject, err := status.Object()
				Expect(err).NotTo(HaveOccurred())
				Expect(statusObject).To(Equal(map[string]any{"status": "ready", "failure_reason": nil, "credential_expires_at": nil}))
				read := broker.AdminCall(http.MethodGet, path, nil, http.StatusOK)
				list := broker.AdminCall(http.MethodGet, helpers.ServiceAccountsPath(broker.Journey.GoogleID.String()), nil, http.StatusOK)
				for _, response := range []helpers.CapturedResponse{created, status, read, list} {
					for _, fragment := range secretFragments([]string{key.PEM, keyFile}) {
						Expect(response.Text()).NotTo(ContainSubstring(fragment))
					}
				}
			})
		})

		Context("when a linked agent exchanges its self token", func() {
			// Scenario 1.2 from specs/20261223-194058-signed-assertions-client-credentials/spec.md
			It("sends one RS256 assertion without sub for exactly the read-only scope and returns the provider's token", func() {
				broker.Provider.AnswerWith(helpers.TokenSuccess("SYNTHETIC-ya29-reader-1-aaaaaaaaaaaa", nil))
				self := broker.ClientCredentialsToken(broker.Journey.ReportReaderID)

				response, body := broker.Exchange(self, fixtures.GoogleDocsResource)

				broker.ExpectProviderToken(response, body, "SYNTHETIC-ya29-reader-1-aaaaaaaaaaaa", broker.Journey.ReportReaderID)
				Expect(body["expires_in"]).To(BeNumerically("~", 3599, 5))
				requests := broker.Provider.Requests()
				Expect(requests).To(HaveLen(1))
				request := requests[0]
				Expect(request.Path).To(Equal("/google/token"))
				Expect(request.Authorization).To(BeEmpty())
				Expect(request.Form).To(HaveLen(2), "grant_type and assertion only")
				Expect(request.Form.Get("grant_type")).To(Equal(helpers.JWTBearerGrantType))
				expectAssertionClaims(request)
				Expect(request.Header).To(HaveKeyWithValue("alg", "RS256"))
				Expect(request.Header).To(HaveKeyWithValue("kid", fixtures.GoogleKeyID))
				Expect(request.Claims).To(HaveKeyWithValue("iss", fixtures.GoogleClientEmail))
				Expect(request.Claims).To(HaveKeyWithValue("aud", broker.Provider.URL("google")))
				Expect(request.Claims).To(HaveKeyWithValue("scope", fixtures.GoogleScopeDriveRead))
				Expect(request.Claims).NotTo(HaveKey("sub"))
			})

			// Scenario 1.3 from specs/20261223-194058-signed-assertions-client-credentials/spec.md
			It("gives each of two agents on one account its own token for its own scopes", func() {
				broker.Provider.Answer(func(request helpers.TokenRequest) helpers.TokenAnswer {
					if request.Claims["scope"] == fixtures.GoogleScopeDriveRead {
						return helpers.TokenSuccess("SYNTHETIC-ya29-reader-1-aaaaaaaaaaaa", nil)
					}
					return helpers.TokenSuccess("SYNTHETIC-ya29-writer-1-bbbbbbbbbbbb", nil)
				})
				reader := broker.ClientCredentialsToken(broker.Journey.ReportReaderID)
				writer := broker.ClientCredentialsToken(broker.Journey.ReportWriterID)

				for range 2 {
					readerResponse, readerBody := broker.Exchange(reader, fixtures.GoogleDocsResource)
					writerResponse, writerBody := broker.Exchange(writer, fixtures.GoogleDocsResource)
					broker.ExpectProviderToken(readerResponse, readerBody, "SYNTHETIC-ya29-reader-1-aaaaaaaaaaaa", broker.Journey.ReportReaderID)
					broker.ExpectProviderToken(writerResponse, writerBody, "SYNTHETIC-ya29-writer-1-bbbbbbbbbbbb", broker.Journey.ReportWriterID)
				}

				requests := broker.Provider.Requests()
				Expect(requests).To(HaveLen(2), "one request per agent")
				Expect(requests[0].Claims).To(HaveKeyWithValue("scope", fixtures.GoogleScopeDriveRead))
				Expect(requests[1].Claims).To(HaveKeyWithValue("scope", scopeParameter(fixtures.GoogleCeiling()...)))
				Expect(requests[0].Claims["jti"]).NotTo(Equal(requests[1].Claims["jti"]))
			})

			// Scenario 1.4 from specs/20261223-194058-signed-assertions-client-credentials/spec.md
			It("returns the cached token and sends no second request inside the lifetime", func() {
				self := broker.ClientCredentialsToken(broker.Journey.ReportReaderID)
				first, firstBody := broker.Exchange(self, fixtures.GoogleDocsResource)
				Expect(first.StatusCode).To(Equal(http.StatusOK), string(first.Body))
				token, ok := firstBody["access_token"].(string)
				Expect(ok).To(BeTrue())

				second, secondBody := broker.Exchange(self, fixtures.GoogleDocsResource)

				broker.ExpectProviderToken(second, secondBody, token, broker.Journey.ReportReaderID)
				Expect(secondBody["expires_in"]).To(BeNumerically("~", 3599, 10))
				Expect(broker.Provider.Requests()).To(HaveLen(1))
			})
		})

		Context("when the account's ceiling does not list a granted scope", func() {
			BeforeEach(func() {
				broker.UpdateAccount(broker.Journey.GoogleID, broker.Journey.GoogleAccountID, []string{fixtures.GoogleScopeDocuments, fixtures.GoogleScopeDrive}, nil)
			})

			// Scenario 1.5 from specs/20261223-194058-signed-assertions-client-credentials/spec.md
			It("denies a grant beyond the ceiling and sends nothing to the token endpoint", func() {
				self := broker.ClientCredentialsToken(broker.Journey.ReportReaderID)

				response, body := broker.Exchange(self, fixtures.GoogleDocsResource)

				broker.ExpectAgentRefusal(response, body, agentDenialCeilingExceeded)
				Expect(broker.OnlyRecord(agentSubjectFailedEvent)).To(HaveKeyWithValue("token_exchange.failure_detail", "account_ceiling_exceeded"))
				Expect(broker.Provider.Requests()).To(BeEmpty())
			})
		})
	})
})

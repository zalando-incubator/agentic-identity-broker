package e2e_test

import (
	"net/http"
	"strings"
	"time"

	. "github.com/onsi/ginkgo/v2"
	. "github.com/onsi/gomega"

	"github.com/agentic-identity-broker/agentic-identity-broker/tests/e2e/fixtures"
	"github.com/agentic-identity-broker/agentic-identity-broker/tests/e2e/helpers"
)

var _ = Describe("Service-account token requests", func() {
	Describe("User Story 5: renewal, provider behaviour and provider failures", func() {
		const readerToken = "SYNTHETIC-ya29-reader-1-aaaaaaaaaaaa" // #nosec G101 -- synthetic provider token.
		var (
			broker *tokenRequestBroker
			self   string
		)

		BeforeEach(func() {
			broker = newTokenRequestBroker()
			broker.SeedJourneys()
			self = broker.ClientCredentialsToken(broker.Journey.ReportReaderID)
			broker.Logs.Reset()
		})

		AfterEach(func() { broker.ExpectNoSecrets() })

		exchange := func() (helpers.CapturedResponse, map[string]any) {
			return broker.Exchange(self, fixtures.GoogleDocsResource)
		}
		expectFailure := func(detail string) map[string]any {
			GinkgoHelper()
			response, body := exchange()
			audit := broker.ExpectTokenRequestFailure(response, body, broker.Journey.GoogleAccountID, detail)
			Expect(broker.CachedSessions(broker.Journey.ReportReaderID)).To(BeZero(), "a failure caches nothing")
			return audit
		}

		Context("when the cached token is within the renewal margin", func() {
			// Scenario 5.1 from specs/20261223-194058-signed-assertions-client-credentials/spec.md
			It("obtains a new token when the cached one is within the renewal margin", func() {
				broker.Provider.AnswerWith(helpers.TokenSuccess(readerToken, map[string]any{"expires_in": 30}))
				first, firstBody := exchange()
				broker.ExpectProviderToken(first, firstBody, readerToken, broker.Journey.ReportReaderID)
				Expect(firstBody["expires_in"]).To(BeNumerically("~", 30, 5))

				broker.Provider.AnswerWith(helpers.TokenSuccess("SYNTHETIC-ya29-reader-2-bbbbbbbbbbbb", nil))
				second, secondBody := exchange()

				broker.ExpectProviderToken(second, secondBody, "SYNTHETIC-ya29-reader-2-bbbbbbbbbbbb", broker.Journey.ReportReaderID)
				Expect(secondBody["expires_in"]).To(BeNumerically("~", 3599, 5))
				Expect(broker.Provider.Requests()).To(HaveLen(2))
				Expect(broker.CachedSessions(broker.Journey.ReportReaderID)).To(Equal(1), "the session is replaced in place")
			})
		})

		Context("when the provider ignores the requested scope", func() {
			// Scenario 5.2 from specs/20261223-194058-signed-assertions-client-credentials/spec.md
			It("returns a broader token and audits the additional scopes as excess_scopes", func() {
				broker.Provider.AnswerWith(helpers.TokenSuccess(readerToken, map[string]any{"scope": fixtures.GoogleScopeDrive + " " + fixtures.GoogleScopeDriveRead}))

				response, body := exchange()

				broker.ExpectProviderToken(response, body, readerToken, broker.Journey.ReportReaderID)
				audit := broker.OnlyRecord(agentSubjectExchangedEvent)
				Expect(audit).To(HaveKeyWithValue("excess_scopes", []any{fixtures.GoogleScopeDrive}))
				Expect(audit).To(HaveKeyWithValue("token_exchange.service_account.id", broker.Journey.GoogleAccountID.String()))
			})
		})

		Context("when the token endpoint is unreachable or overloaded", func() {
			// Scenario 5.3 from specs/20261223-194058-signed-assertions-client-credentials/spec.md
			It("answers server_error for an unreachable or overloaded endpoint, caches nothing and succeeds after recovery", func() {
				By("handing out a token that is due for renewal")
				broker.Provider.AnswerWith(helpers.TokenSuccess(readerToken, map[string]any{"expires_in": 30}))
				first, firstBody := exchange()
				broker.ExpectProviderToken(first, firstBody, readerToken, broker.Journey.ReportReaderID)

				for _, status := range []int{http.StatusTooManyRequests, http.StatusServiceUnavailable} {
					broker.Provider.AnswerWith(helpers.TokenFailure(status, "temporarily_unavailable"))
					response, body := exchange()
					audit := broker.ExpectTokenRequestFailure(response, body, broker.Journey.GoogleAccountID, "provider_unavailable")
					Expect(audit["token_exchange.session.status_code"]).To(BeNumerically("==", status))
					Expect(response.Body).NotTo(ContainSubstring(readerToken), "an earlier token is not handed out in its place")
				}
				Expect(broker.Provider.Stop()).To(Succeed())
				response, body := exchange()
				broker.ExpectTokenRequestFailure(response, body, broker.Journey.GoogleAccountID, "provider_unavailable")

				Expect(broker.Provider.Restart()).To(Succeed())
				broker.Provider.AnswerWith(helpers.TokenSuccess("SYNTHETIC-ya29-reader-2-bbbbbbbbbbbb", nil))
				response, body = exchange()
				broker.ExpectProviderToken(response, body, "SYNTHETIC-ya29-reader-2-bbbbbbbbbbbb", broker.Journey.ReportReaderID)
			})
		})

		Context("when the provider rejects the client", func() {
			// Scenario 5.4 from specs/20261223-194058-signed-assertions-client-credentials/spec.md
			It("reports a rejected client with the account and no credential in the audit record", func() {
				for _, code := range []string{"invalid_client", "unauthorized_client"} {
					broker.Provider.AnswerWith(helpers.TokenFailure(http.StatusUnauthorized, code))
					audit := expectFailure("provider_client_rejected")
					Expect(audit).To(HaveKeyWithValue("token_exchange.recovery_target", "service_account"))
					Expect(audit).To(HaveKeyWithValue("token_exchange.recovery_action", "fix_configuration"))
					Expect(audit).To(HaveKeyWithValue("token_exchange.session.oauth_code", code))
				}
			})
		})

		Context("when the provider rejects the request", func() {
			// Scenario 5.5 from specs/20261223-194058-signed-assertions-client-credentials/spec.md
			It("reports a rejected request with the provider's error code and without its description", func() {
				for _, code := range []string{"invalid_scope", "invalid_grant"} {
					broker.Provider.AnswerWith(helpers.TokenFailure(http.StatusBadRequest, code))
					audit := expectFailure("provider_rejected")
					Expect(audit).To(HaveKeyWithValue("token_exchange.recovery_target", "service_account"))
					Expect(audit).To(HaveKeyWithValue("token_exchange.recovery_action", "fix_configuration"))
					Expect(audit).To(HaveKeyWithValue("token_exchange.session.oauth_code", code))
					Expect(audit["token_exchange.session.status_code"]).To(BeNumerically("==", http.StatusBadRequest))
				}
				broker.Provider.AnswerWith(helpers.TokenFailure(http.StatusBadRequest, "SYNTHETIC-unregistered-code"))
				Expect(expectFailure("provider_rejected")).To(HaveKeyWithValue("token_exchange.session.oauth_code", "unknown"))
				Expect(broker.Logs.Raw()).NotTo(ContainSubstring(helpers.ProviderErrorDescription))
				Expect(broker.Logs.Raw()).NotTo(ContainSubstring("SYNTHETIC-unregistered-code"))
			})
		})

		Context("when the provider answers success without a usable token", func() {
			// Scenario 5.6 from specs/20261223-194058-signed-assertions-client-credentials/spec.md
			It("refuses a malformed, oversized, tokenless or non-Bearer success and caches nothing", func() {
				for name, answer := range map[string]helpers.TokenAnswer{
					"malformed": {Status: http.StatusOK, Body: "<html>"},
					"oversized": helpers.TokenSuccess(readerToken, map[string]any{"padding": strings.Repeat("p", 1<<20)}),
					"tokenless": helpers.TokenSuccess(readerToken, map[string]any{"access_token": nil}),
					"DPoP":      helpers.TokenSuccess(readerToken, map[string]any{"token_type": "DPoP"}),
					"redirect":  {Status: http.StatusTemporaryRedirect, Location: broker.Provider.URL("directory")},
				} {
					By(name)
					broker.Provider.AnswerWith(answer)
					expectFailure("provider_response_invalid")
				}
				for _, request := range broker.Provider.Requests() {
					Expect(request.Path).To(Equal("/google/token"), "a redirect is not followed")
				}
			})
		})

		Context("when the provider's token lacks a requested scope", func() {
			// Scenario 5.7 from specs/20261223-194058-signed-assertions-client-credentials/spec.md
			It("refuses a token whose stated scope lacks a requested scope", func() {
				broker.Provider.AnswerWith(helpers.TokenSuccess(readerToken, map[string]any{"scope": fixtures.GoogleScopeDocuments}))
				expectFailure("provider_response_invalid")
			})
		})

		Context("when the token endpoint is down and the gateway asks the delegation check", func() {
			BeforeEach(func() { Expect(broker.Provider.Stop()).To(Succeed()) })

			// Scenario 5.8 from specs/20261223-194058-signed-assertions-client-credentials/spec.md
			It("permits the delegation check without an outbound call while the exchange fails", func() {
				permit := broker.ExpectAgentPermit(broker.Check(self, fixtures.GoogleDocsResource), broker.Journey.ReportReaderID)
				Expect(permit["resource"]).To(HaveKeyWithValue("scopes", []any{fixtures.GoogleScopeDriveRead}))
				Expect(broker.AccountStatus(broker.Journey.GoogleID, broker.Journey.GoogleAccountID).LastTokenRequest).To(BeNil(), "the check requests no token")

				expectFailure("provider_unavailable")

				Expect(broker.Provider.Restart()).To(Succeed())
				broker.ExpectAgentPermit(broker.Check(self, fixtures.GoogleDocsResource), broker.Journey.ReportReaderID)
				Expect(broker.Provider.Requests()).To(BeEmpty())
			})
		})

		Context("when an administrator reads the status after a failed token request", func() {
			// Scenario 5.9 from specs/20261223-194058-signed-assertions-client-credentials/spec.md
			It("shows the last failed request on a ready account and clears it after the next success", func() {
				before := broker.Account(broker.Journey.GoogleID, broker.Journey.GoogleAccountID)
				broker.Provider.AnswerWith(helpers.TokenFailure(http.StatusBadRequest, "invalid_grant"))
				expectFailure("provider_rejected")

				failed := broker.AccountStatus(broker.Journey.GoogleID, broker.Journey.GoogleAccountID)

				Expect(failed.Status).To(Equal("ready"))
				Expect(failed.FailureReason).To(BeNil())
				Expect(failed.LastTokenRequest).NotTo(BeNil())
				Expect(failed.LastTokenRequest.SucceededAt).To(BeNil())
				Expect(failed.LastTokenRequest.FailedAt).To(HaveValue(BeTemporally("~", time.Now(), 30*time.Second)))
				Expect(failed.LastTokenRequest.FailureClass).To(HaveValue(Equal("provider_rejected")))

				broker.Provider.AnswerWith(helpers.TokenSuccess(readerToken, nil))
				response, body := exchange()
				broker.ExpectProviderToken(response, body, readerToken, broker.Journey.ReportReaderID)

				succeeded := broker.AccountStatus(broker.Journey.GoogleID, broker.Journey.GoogleAccountID)
				Expect(succeeded.Status).To(Equal("ready"))
				Expect(succeeded.LastTokenRequest).NotTo(BeNil())
				Expect(succeeded.LastTokenRequest.SucceededAt).To(HaveValue(BeTemporally("~", time.Now(), 30*time.Second)))
				Expect(succeeded.LastTokenRequest.FailedAt).To(BeNil())
				Expect(succeeded.LastTokenRequest.FailureClass).To(BeNil())
				Expect(broker.Account(broker.Journey.GoogleID, broker.Journey.GoogleAccountID)).To(Equal(before), "recording changes no version or last-change time")
			})
		})
	})
})

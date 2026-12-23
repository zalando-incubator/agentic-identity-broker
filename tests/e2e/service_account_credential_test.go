package e2e_test

import (
	"net/http"
	"time"

	. "github.com/onsi/ginkgo/v2"
	. "github.com/onsi/gomega"

	"github.com/agentic-identity-broker/agentic-identity-broker/internal/domain/id"
	"github.com/agentic-identity-broker/agentic-identity-broker/tests/e2e/fixtures"
	"github.com/agentic-identity-broker/agentic-identity-broker/tests/e2e/helpers"
)

var _ = Describe("Service account credential", Label("credential-lifecycle"), func() {
	const (
		accountCredentialRefusal = "credential is not accepted here; use PUT /api/services/{service-id}/service-accounts/{service-account-id}/credential"
		expiryTimeout            = 15 * time.Second
		expiryPolling            = 100 * time.Millisecond
	)

	var (
		broker      *credentialBroker
		serviceID   id.ServiceID
		created     helpers.ServiceAccount
		accountPath string
	)

	register := func(jwt string) {
		GinkgoHelper()
		created = createServiceAccount(broker.Admin, serviceID.String(), "bot-a", []string{"read", "write"}, jwt)
		accountPath = helpers.ServiceAccountPath(serviceID.String(), created.ID)
	}
	call := func(method, path, ifMatch string, body any) helpers.CapturedResponse {
		GinkgoHelper()
		return serviceAccountCall(broker.Admin, method, path, ifMatch, body)
	}
	read := func() (helpers.ServiceAccount, string) {
		GinkgoHelper()
		response := call(http.MethodGet, accountPath, "", nil)
		Expect(response.StatusCode).To(Equal(http.StatusOK), "%s", response.Body)
		account, err := response.ServiceAccount()
		Expect(err).NotTo(HaveOccurred())
		return account, response.Header.Get("ETag")
	}
	status := func(g Gomega) string {
		response, err := helpers.ServiceAccountRequest(broker.Admin, http.MethodGet, accountPath+"/status", fixtures.AdminPrincipal().String(), "", nil)
		g.Expect(err).NotTo(HaveOccurred())
		current, err := response.Status()
		g.Expect(err).NotTo(HaveOccurred())
		return current.Status
	}
	writeCredential := func(ifMatch, jwt string) helpers.CapturedResponse {
		GinkgoHelper()
		response := call(http.MethodPut, accountPath+"/credential", ifMatch, fixtures.ServiceAccountCredentialBody(jwt))
		expectNoJWTMaterial(jwt, response)
		return response
	}
	storedCiphertext := func() []byte {
		GinkgoHelper()
		account, err := broker.Storage.ServiceAccounts().Get(GinkgoT().Context(), serviceID, id.MustParseServiceAccountID(created.ID))
		Expect(err).NotTo(HaveOccurred())
		ciphertext, err := account.Credential.GetCiphertext()
		Expect(err).NotTo(HaveOccurred())
		return ciphertext
	}

	BeforeEach(func() {
		broker = startCredentialBroker()
		serviceID = broker.createStored("company-platform")
	})

	Context("for a ready account", func() {
		BeforeEach(func() {
			register(fixtures.ServiceAccountTokenT1())
		})

		// Scenario 1 from specs/20261213-205021-decouple-credential-lifecycle/spec.md (User Story 5)
		It("changes scopes, name and metadata without changing the credential summary", func() {
			ciphertext := storedCiphertext()

			response := call(http.MethodPut, accountPath, "", map[string]any{
				"scopes":       []string{"read"},
				"canonical_id": "bot-renamed",
				"metadata":     map[string]any{"labels": map[string]any{"team": "platform"}},
			})

			Expect(response.StatusCode).To(Equal(http.StatusOK), "%s", response.Body)
			Expect(response.Header.Get("ETag")).To(Equal(`"2"`))
			changed, err := response.Object()
			Expect(err).NotTo(HaveOccurred())
			Expect(changed).To(HaveKeyWithValue("scopes", ConsistOf("read")))
			Expect(changed).To(HaveKeyWithValue("canonical_id", "bot-renamed"))
			Expect(changed["metadata"]).To(HaveKeyWithValue("labels", map[string]any{"team": "platform"}))
			Expect(changed["credential_summary"]).To(HaveKeyWithValue("fingerprint", created.CredentialSummary.Fingerprint))
			Expect(storedCiphertext()).To(Equal(ciphertext))
			expectNoJWTMaterial(fixtures.ServiceAccountTokenT1(), response)
		})

		// Scenario 2 from specs/20261213-205021-decouple-credential-lifecycle/spec.md (User Story 5)
		It("refuses a credential member in a configuration write", func() {
			replacement := fixtures.ServiceAccountTokenT2()
			for _, credential := range []any{nil, "", map[string]any{}, fixtures.ServiceAccountCredentialBody(replacement)} {
				response := call(http.MethodPut, accountPath, `"1"`, map[string]any{"scopes": []string{"read"}, "credential": credential})

				expectRefusal(response, http.StatusBadRequest, "validation failed", accountCredentialRefusal)
				expectNoJWTMaterial(replacement, response)
			}
			account, etag := read()
			Expect(account).To(Equal(created))
			Expect(etag).To(Equal(`"1"`))
		})

		// Scenario 3 from specs/20261213-205021-decouple-credential-lifecycle/spec.md (User Story 5)
		It("replaces the JWT and keeps ID, name, ceiling and metadata", func() {
			ciphertext := storedCiphertext()
			replacement := fixtures.ServiceAccountTokenT2()

			response := writeCredential(`"1"`, replacement)

			Expect(response.StatusCode).To(Equal(http.StatusOK), "%s", response.Body)
			Expect(response.Header.Get("ETag")).To(Equal(`"2"`))
			summary, err := response.Object()
			Expect(err).NotTo(HaveOccurred())
			Expect(summary).To(HaveKeyWithValue("fingerprint", helpers.ServiceAccountFingerprint(replacement)))
			account, etag := read()
			Expect(etag).To(Equal(`"2"`))
			Expect(account.CredentialSummary.Fingerprint).To(Equal(helpers.ServiceAccountFingerprint(replacement)))
			expected := created
			expected.CredentialSummary, expected.UpdatedAt = account.CredentialSummary, account.UpdatedAt
			Expect(account).To(Equal(expected))
			Expect(storedCiphertext()).NotTo(Equal(ciphertext))
			expectNoJWTMaterial(fixtures.ServiceAccountTokenT1(), response)
		})

		// Scenario 4 from specs/20261213-205021-decouple-credential-lifecycle/spec.md (User Story 5)
		It("refuses a JWT that breaks a stored-JWT rule", func() {
			for rule, jwt := range map[string]string{
				"form":   fixtures.MalformedServiceAccountTokens()["two segments"],
				"alg":    fixtures.UnsignedServiceAccountTokens()["alg none"],
				"size":   fixtures.OversizedServiceAccountToken(),
				"expiry": fixtures.ServiceAccountTokenExpiringAt(time.Now().Unix() - 60),
			} {
				By(rule)
				expectErrorEnvelope(writeCredential(`"1"`, jwt), http.StatusBadRequest)
			}
			account, etag := read()
			Expect(account).To(Equal(created))
			Expect(etag).To(Equal(`"1"`))
		})

		// Scenario 5 from specs/20261213-205021-decouple-credential-lifecycle/spec.md (User Story 5)
		It("keeps the ETag when the stored JWT is sent again", func() {
			response := writeCredential(`"1"`, fixtures.ServiceAccountTokenT1())

			Expect(response.StatusCode).To(Equal(http.StatusOK), "%s", response.Body)
			Expect(response.Header.Get("ETag")).To(Equal(`"1"`))
			account, etag := read()
			Expect(account).To(Equal(created))
			Expect(etag).To(Equal(`"1"`))

			By("repeating a stored JWT that has expired")
			expiring := fixtures.ServiceAccountTokenExpiringIn(2 * time.Second)
			Expect(writeCredential(`"1"`, expiring).StatusCode).To(Equal(http.StatusOK))
			Eventually(status, expiryTimeout, expiryPolling).Should(Equal("failed"))
			expectErrorEnvelope(writeCredential(`"2"`, expiring), http.StatusBadRequest)
			_, etag = read()
			Expect(etag).To(Equal(`"2"`))
		})

		// Scenario 6 from specs/20261213-205021-decouple-credential-lifecycle/spec.md (User Story 5)
		It("returns the credential summary and the account ETag from the credential resource", func() {
			account, err := call(http.MethodGet, accountPath, "", nil).Object()
			Expect(err).NotTo(HaveOccurred())
			for _, reference := range []string{created.ID, "bot-a"} {
				response := call(http.MethodGet, helpers.ServiceAccountPath("company-platform", reference)+"/credential", "", nil)

				Expect(response.StatusCode).To(Equal(http.StatusOK), "%s", response.Body)
				Expect(response.Header.Get("ETag")).To(Equal(`"1"`))
				summary, err := response.Object()
				Expect(err).NotTo(HaveOccurred())
				Expect(any(summary)).To(Equal(account["credential_summary"]))
				expectNoJWTMaterial(fixtures.ServiceAccountTokenT1(), response)
			}
		})

		// Scenario 8 from specs/20261213-205021-decouple-credential-lifecycle/spec.md (User Story 5)
		It("answers 404 for the credential resource of an unknown account", func() {
			unknown := id.NewServiceAccountID().String()
			credentialPath := func(serviceRef, accountRef string) string {
				return helpers.ServiceAccountPath(serviceRef, accountRef) + "/credential"
			}
			replacement := fixtures.ServiceAccountCredentialBody(fixtures.ServiceAccountTokenT2())

			expectErrorEnvelope(call(http.MethodGet, credentialPath(serviceID.String(), unknown), "", nil), http.StatusNotFound)
			expectErrorEnvelope(call(http.MethodGet, credentialPath(serviceID.String(), "unknown-bot"), "", nil), http.StatusNotFound)
			expectErrorEnvelope(call(http.MethodPut, credentialPath(serviceID.String(), unknown), `"1"`, replacement), http.StatusNotFound)
			expectErrorEnvelope(call(http.MethodPut, credentialPath(id.NewServiceID().String(), created.ID), `"1"`, replacement), http.StatusNotFound)
			account, etag := read()
			Expect(account).To(Equal(created))
			Expect(etag).To(Equal(`"1"`))
		})
	})

	Context("for an account whose JWT expired", func() {
		BeforeEach(func() {
			register(fixtures.ServiceAccountTokenExpiringIn(2 * time.Second))
			Eventually(status, expiryTimeout, expiryPolling).Should(Equal("failed"))
		})

		// Scenario 7 from specs/20261213-205021-decouple-credential-lifecycle/spec.md (User Story 5)
		It("makes a failed account ready with a valid new JWT", func() {
			response := writeCredential(`"1"`, fixtures.ServiceAccountTokenT2())

			Expect(response.StatusCode).To(Equal(http.StatusOK), "%s", response.Body)
			Expect(status(Default)).To(Equal("ready"))
		})
	})
})

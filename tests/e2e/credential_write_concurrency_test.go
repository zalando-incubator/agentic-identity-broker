package e2e_test

import (
	"net/http"

	. "github.com/onsi/ginkgo/v2"
	. "github.com/onsi/gomega"

	"github.com/agentic-identity-broker/agentic-identity-broker/internal/domain/id"
	"github.com/agentic-identity-broker/agentic-identity-broker/tests/e2e/fixtures"
	"github.com/agentic-identity-broker/agentic-identity-broker/tests/e2e/helpers"
)

var _ = Describe("Credential write concurrency", Label("credential-lifecycle"), func() {
	const (
		rotatedSecret  = "rotated-secret"
		addressedByID  = "a credential write addresses the service by its UUID"
		missingIfMatch = "If-Match is required"
	)

	var (
		broker    *credentialBroker
		serviceID id.ServiceID
		before    serviceState
	)

	rotation := func(secret string) map[string]any {
		return fixtures.ServiceCredentialWrite(fixtures.CredentialModeStaticConfidential, fixtures.CredentialClientID, secret)
	}

	BeforeEach(func() {
		broker = startCredentialBroker()
	})

	Context("for a service", func() {
		BeforeEach(func() {
			serviceID = broker.createStored("atlas-files")
			before = broker.read(serviceID.String())
		})

		// Scenario 1 from specs/20261213-205021-decouple-credential-lifecycle/spec.md (User Story 6)
		It("requires a current If-Match on a service credential write", func() {
			current := broker.configured(serviceID, "", before.configuration(map[string]any{"display_name": "Second version"}))

			stale := broker.writeCredential(serviceID.String(), before.ETag, rotation(rotatedSecret))
			expectErrorEnvelope(stale, http.StatusPreconditionFailed)
			absent := broker.writeCredential(serviceID.String(), "", rotation(rotatedSecret))
			expectRefusal(absent, http.StatusPreconditionRequired, "precondition required", missingIfMatch)
			Expect(broker.read(serviceID.String()).ETag).To(Equal(current.ETag))
			broker.expectProviderReceives(serviceID, fixtures.CredentialClientID, fixtures.CredentialClientSecret)

			accepted := broker.writeCredential(serviceID.String(), current.ETag, rotation(rotatedSecret))
			Expect(accepted.StatusCode).To(Equal(http.StatusOK), "%s", accepted.Body)
			broker.expectProviderReceives(serviceID, fixtures.CredentialClientID, rotatedSecret)
		})

		// Scenario 2 from specs/20261213-205021-decouple-credential-lifecycle/spec.md (User Story 6)
		It("keeps a rotation when a configuration write from an earlier read follows without If-Match", func() {
			rotated := broker.replaceCredential(serviceID, rotation(rotatedSecret))

			after := broker.configured(serviceID, "", before.configuration(map[string]any{"display_name": "From the earlier read"}))

			Expect(after.Body).To(HaveKeyWithValue("display_name", "From the earlier read"))
			Expect(after.credential()).To(Equal(rotated.credential()))
			broker.expectProviderReceives(serviceID, fixtures.CredentialClientID, rotatedSecret)

			withResources := before.configuration(map[string]any{
				"display_name":        "Not stored",
				"protected_resources": []string{"https://atlas-files.resource.test"},
			})
			current := broker.read(serviceID.String())
			expectErrorEnvelope(broker.configure(serviceID, before.ETag, withResources), http.StatusPreconditionFailed)
			broker.expectUnchanged(serviceID, current)

			rename := before.configuration(map[string]any{"canonical_id": "atlas-files-renamed"})
			expectErrorEnvelope(broker.configure(serviceID, before.ETag, rename), http.StatusPreconditionFailed)
			broker.expectUnchanged(serviceID, current)
			renamed := broker.configured(serviceID, current.ETag, rename)
			Expect(renamed.Body).To(HaveKeyWithValue("canonical_id", "atlas-files-renamed"))
			broker.expectProviderReceives(serviceID, fixtures.CredentialClientID, rotatedSecret)
		})

		// Scenario 3 from specs/20261213-205021-decouple-credential-lifecycle/spec.md (User Story 6)
		It("refuses a credential write with the ETag from before a configuration write", func() {
			scopes := []map[string]any{{"scope_value": "files.read", "description": "Read files"}}
			broker.configured(serviceID, "", before.configuration(map[string]any{"scopes": scopes}))
			changed := broker.read(serviceID.String())

			expectErrorEnvelope(broker.writeCredential(serviceID.String(), before.ETag, rotation(rotatedSecret)), http.StatusPreconditionFailed)
			broker.expectUnchanged(serviceID, changed)

			after := broker.replaceCredential(serviceID, rotation(rotatedSecret))
			Expect(after.Body["scopes"]).To(Equal(changed.Body["scopes"]))
			Expect(after.Body["scopes"]).To(ConsistOf(HaveKeyWithValue("scope_value", "files.read")))
			broker.expectProviderReceives(serviceID, fixtures.CredentialClientID, rotatedSecret)
		})

		// Scenario 6 from specs/20261213-205021-decouple-credential-lifecycle/spec.md (User Story 6)
		It("refuses a configuration write built before the client became public", func() {
			public := broker.replaceCredential(serviceID, fixtures.ServiceCredentialWrite(fixtures.CredentialModeStaticPublic, fixtures.CredentialClientID, ""))

			response := broker.configure(serviceID, "", before.configuration(map[string]any{"display_name": "Not stored"}))

			expectRefusal(response, http.StatusConflict, "conflict", credentialEchoRefusal)
			broker.expectUnchanged(serviceID, public)
			broker.expectProviderReceives(serviceID, fixtures.CredentialClientID, "")
		})
	})

	Context("for a service and its account", func() {
		var account helpers.ServiceAccount

		BeforeEach(func() {
			serviceID = broker.createStored("atlas-files")
			account = createServiceAccount(broker.Admin, serviceID.String(), "bot-a", []string{"read"}, fixtures.ServiceAccountTokenT1())
			before = broker.read(serviceID.String())
		})

		accountPath := func(accountRef string) string {
			return helpers.ServiceAccountPath(serviceID.String(), accountRef)
		}
		readAccount := func(accountRef string) helpers.CapturedResponse {
			GinkgoHelper()
			response := serviceAccountCall(broker.Admin, http.MethodGet, accountPath(accountRef), "", nil)
			Expect(response.StatusCode).To(Equal(http.StatusOK), "%s", response.Body)
			return response
		}
		writeAccount := func(accountRef, ifMatch string, body any) helpers.CapturedResponse {
			GinkgoHelper()
			return serviceAccountCall(broker.Admin, http.MethodPut, accountPath(accountRef)+"/credential", ifMatch, body)
		}
		expectSameAccount := func(accountRef string, previous helpers.CapturedResponse) {
			GinkgoHelper()
			current := readAccount(accountRef)
			Expect(current.Header.Get("ETag")).To(Equal(previous.Header.Get("ETag")))
			Expect(current.Body).To(MatchJSON(previous.Body))
		}

		// Scenario 4 from specs/20261213-205021-decouple-credential-lifecycle/spec.md (User Story 6)
		It("requires a current If-Match on a service-account credential write", func() {
			earlier := readAccount(account.ID).Header.Get("ETag")
			changed := serviceAccountCall(broker.Admin, http.MethodPut, accountPath(account.ID), "", fixtures.ServiceAccountUpdateBody([]string{"read", "write"}, ""))
			Expect(changed.StatusCode).To(Equal(http.StatusOK), "%s", changed.Body)
			current := readAccount(account.ID)
			replacement := fixtures.ServiceAccountCredentialBody(fixtures.ServiceAccountTokenT2())

			expectErrorEnvelope(writeAccount(account.ID, earlier, replacement), http.StatusPreconditionFailed)
			expectRefusal(writeAccount(account.ID, "", replacement), http.StatusPreconditionRequired, "precondition required", missingIfMatch)
			expectSameAccount(account.ID, current)
		})

		// Scenario 5 from specs/20261213-205021-decouple-credential-lifecycle/spec.md (User Story 6)
		It("leaves credential, configuration and ETag unchanged after a refused credential write", func() {
			accountBefore := readAccount(account.ID)
			for status, response := range map[int]helpers.CapturedResponse{
				http.StatusBadRequest:           broker.writeCredential(serviceID.String(), before.ETag, rotation("REDACTED")),
				http.StatusPreconditionFailed:   broker.writeCredential(serviceID.String(), `"99"`, rotation(rotatedSecret)),
				http.StatusPreconditionRequired: broker.writeCredential(serviceID.String(), "", rotation(rotatedSecret)),
				http.StatusNotFound:             broker.writeCredential(id.NewServiceID().String(), before.ETag, rotation(rotatedSecret)),
			} {
				expectErrorEnvelope(response, status)
			}
			expectErrorEnvelope(broker.writeCredential(serviceID.String(), "W/"+before.ETag, rotation(rotatedSecret)), http.StatusBadRequest)
			broker.expectUnchanged(serviceID, before)
			broker.expectProviderReceives(serviceID, fixtures.CredentialClientID, fixtures.CredentialClientSecret)

			valid := fixtures.ServiceAccountCredentialBody(fixtures.ServiceAccountTokenT2())
			expectErrorEnvelope(writeAccount(account.ID, accountBefore.Header.Get("ETag"), fixtures.ServiceAccountCredentialBody("not-a-jwt")), http.StatusBadRequest)
			expectErrorEnvelope(writeAccount(account.ID, `"99"`, valid), http.StatusPreconditionFailed)
			expectErrorEnvelope(writeAccount(account.ID, "", valid), http.StatusPreconditionRequired)
			expectSameAccount(account.ID, accountBefore)
		})

		// Scenario 7 from specs/20261213-205021-decouple-credential-lifecycle/spec.md (User Story 6)
		It("does not let a reused canonical ID receive a credential write meant for the earlier entity", func() {
			earlier := readAccount("bot-a").Header.Get("ETag")
			rename := map[string]any{"scopes": []string{"read"}, "canonical_id": "bot-a-old"}
			Expect(serviceAccountCall(broker.Admin, http.MethodPut, accountPath(account.ID), "", rename).StatusCode).To(Equal(http.StatusOK))
			reused := createServiceAccount(broker.Admin, serviceID.String(), "bot-a", []string{"read"}, fixtures.ServiceAccountTokenWithoutExp())
			reusedBefore := readAccount("bot-a")
			Expect(reusedBefore.Header.Get("ETag")).To(Equal(earlier))
			replacement := fixtures.ServiceAccountCredentialBody(fixtures.ServiceAccountTokenT2())

			expectRefusal(writeAccount("bot-a", earlier, replacement), http.StatusBadRequest, "validation failed", addressedByID)
			expectErrorEnvelope(writeAccount(account.ID, earlier, replacement), http.StatusPreconditionFailed)
			expectSameAccount(reused.ID, reusedBefore)
			accepted := writeAccount(account.ID, readAccount(account.ID).Header.Get("ETag"), replacement)
			Expect(accepted.StatusCode).To(Equal(http.StatusOK), "%s", accepted.Body)
			expectSameAccount(reused.ID, reusedBefore)

			By("repeating the order on services")
			broker.configured(serviceID, "", before.configuration(map[string]any{"canonical_id": "atlas-files-old"}))
			reusedID := broker.createStored("atlas-files")
			reusedService := broker.read(reusedID.String())
			Expect(reusedService.ETag).To(Equal(before.ETag))

			expectRefusal(broker.writeCredential("atlas-files", before.ETag, rotation(rotatedSecret)), http.StatusBadRequest, "validation failed", addressedByID)
			expectErrorEnvelope(broker.writeCredential(serviceID.String(), before.ETag, rotation(rotatedSecret)), http.StatusPreconditionFailed)
			broker.replaceCredential(serviceID, rotation(rotatedSecret))
			broker.expectUnchanged(reusedID, reusedService)
			broker.expectProviderReceives(reusedID, fixtures.CredentialClientID, fixtures.CredentialClientSecret)
			broker.expectProviderReceives(serviceID, fixtures.CredentialClientID, rotatedSecret)
		})
	})
})

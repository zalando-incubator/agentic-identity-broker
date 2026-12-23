package e2e_test

import (
	"net/http"
	"os"

	. "github.com/onsi/ginkgo/v2"
	. "github.com/onsi/gomega"

	"github.com/agentic-identity-broker/agentic-identity-broker/internal/domain/id"
	"github.com/agentic-identity-broker/agentic-identity-broker/tests/e2e/fixtures"
)

var _ = Describe("Service configuration write", Label("credential-lifecycle"), func() {
	var (
		broker    *credentialBroker
		serviceID id.ServiceID
		before    serviceState
	)

	Context("for a stored static confidential service", func() {
		BeforeEach(func() {
			broker = startCredentialBroker()
			serviceID = broker.create(fixtures.CredentialServiceRequest("github-prod", broker.Upstream.URL(), "stored"))
			before = broker.read("github-prod")
		})

		// Scenario 1 from specs/20261213-205021-decouple-credential-lifecycle/spec.md (User Story 1)
		It("keeps the stored client secret when a read response with a new icon is sent back", func() {
			after := broker.configured(serviceID, before.ETag, before.configuration(map[string]any{"icon_svg": credentialIcon}))

			Expect(after.Body).To(HaveKeyWithValue("icon_svg", credentialIcon))
			Expect(after.version()).To(Equal(before.version() + 1))
			Expect(after.credential()).To(Equal(before.credential()))
			broker.expectProviderReceives(serviceID, fixtures.CredentialClientID, fixtures.CredentialClientSecret)

			withoutResources := broker.createStored("without-resources")
			read := broker.read(withoutResources.String())
			written := broker.configured(withoutResources, "", read.configuration(map[string]any{"icon_svg": credentialIcon}))
			Expect(written.credential()).To(Equal(read.credential()))
			broker.expectProviderReceives(withoutResources, fixtures.CredentialClientID, fixtures.CredentialClientSecret)
		})

		// Scenario 6 from specs/20261213-205021-decouple-credential-lifecycle/spec.md (User Story 1)
		It("changes the ETag and not changed_at when only labels are replaced", func() {
			metadata := map[string]any{"labels": map[string]any{"team": "platform"}, "annotations": map[string]any{}}
			after := broker.configured(serviceID, before.ETag, before.configuration(map[string]any{"metadata": metadata}))

			Expect(after.Body["metadata"]).To(HaveKeyWithValue("labels", map[string]any{"team": "platform"}))
			Expect(after.version()).To(Equal(before.version() + 1))
			Expect(after.credential()).To(Equal(before.credential()))
			Expect(after.credential()["changed_at"]).NotTo(BeNil())
		})
	})

	Context("for a Google-flavor service", func() {
		BeforeEach(func() {
			broker = startCredentialBroker()
			serviceID = broker.createGoogle("google-client-1", broker.Upstream.URL()+"/oauth/token")
			before = broker.read(serviceID.String())
		})

		// Scenario 2 from specs/20261213-205021-decouple-credential-lifecycle/spec.md (User Story 1)
		It("adds a scope to a Google-flavor service without its JSON key", func() {
			scopes := append(before.Body["scopes"].([]any), map[string]any{"scope_value": "calendar", "description": "Read calendars"})
			after := broker.configured(serviceID, "", before.configuration(map[string]any{"scopes": scopes, "oauth2_flavor": nil}))

			Expect(after.Body).To(HaveKeyWithValue("oauth2_flavor", "google"))
			Expect(after.Body["scopes"]).To(ContainElement(HaveKeyWithValue("scope_value", "calendar")))
			Expect(after.credential()).To(Equal(before.credential()))
			broker.expectProviderReceives(serviceID, "google-client-1",
				fixtures.GoogleServiceAccountKeyJSON("google-client-1", broker.Upstream.URL()+"/oauth/token"))
		})
	})

	Context("for a filesystem service", func() {
		var binding map[string]string

		BeforeEach(func() {
			broker = newCredentialBroker()
			var err error
			binding, err = broker.WritePair("mounted-client", "mounted-secret")
			Expect(err).NotTo(HaveOccurred())
			Expect(broker.Start(map[string]map[string]string{"files-a": binding})).To(Succeed())
			request := fixtures.CredentialServiceRequest("files-a", broker.Upstream.URL(), "filesystem")
			delete(request, "protected_resources")
			serviceID = broker.create(request)
			before = broker.read(serviceID.String())
		})

		// Scenario 3 from specs/20261213-205021-decouple-credential-lifecycle/spec.md (User Story 1)
		It("changes the display name of a filesystem service without reading a credential file", func() {
			Expect(os.Remove(binding["client_secret_file"])).To(Succeed())
			Expect(os.Remove(binding["client_id_file"])).To(Succeed())

			after := broker.configured(serviceID, "", before.configuration(map[string]any{"display_name": "Renamed files"}))

			Expect(after.Body).To(HaveKeyWithValue("display_name", "Renamed files"))
			Expect(after.credential()).To(HaveKeyWithValue("credential_source", "filesystem"))
			Expect(after.credential()).To(Equal(before.credential()))
		})
	})

	Context("for a CIMD public service", func() {
		BeforeEach(func() {
			broker = startHostedIdentityBroker()
			serviceID = broker.createHosted("none")
			before = broker.read(serviceID.String())
		})

		// Scenario 4 from specs/20261213-205021-decouple-credential-lifecycle/spec.md (User Story 1)
		It("keeps a CIMD public service public when no registration or method is stated", func() {
			after := broker.configured(serviceID, "", before.configuration(map[string]any{"display_name": "Renamed hosted service", "credential": nil}))

			Expect(after.Body).To(HaveKeyWithValue("display_name", "Renamed hosted service"))
			Expect(after.credential()).To(HaveKeyWithValue("client_registration", "cimd"))
			Expect(after.credential()).To(HaveKeyWithValue("token_endpoint_auth_method", "none"))
			Expect(after.credential()).To(HaveKeyWithValue("client_id", fixtures.CIMDEndUserPublicURL+"/.well-known/oauth-client/"+serviceID.String()))
		})
	})

	Context("for a discovery-backed service", func() {
		var scenario fixtures.ProtectedResourceScenario

		BeforeEach(func() {
			scenario = fixtures.ConfidentialDCRProtectedResource()
			broker = startDiscoveryBroker(scenario)
			serviceID = broker.createDiscovered(scenario)
			before = broker.read(serviceID.String())
		})

		// Scenario 5 from specs/20261213-205021-decouple-credential-lifecycle/spec.md (User Story 1)
		It("keeps the discovery-selected client on a protected-resource refresh", func() {
			after := broker.configured(serviceID, "", dcrDiscoveryRequest(scenario, "Files MCP refreshed", ""))

			Expect(after.Body).To(HaveKeyWithValue("display_name", "Files MCP refreshed"))
			Expect(after.Body).To(HaveKeyWithValue("issuer_uri", scenario.IssuerURLs[0]))
			Expect(broker.discovery.RegistrationCount()).To(Equal(1))
			// The provider accepts the token request only with the registered client ID and secret.
			dcrConnect(broker.EndUser, broker.discoveryClient, broker.Principal, serviceID.String())
			Expect(dcrCallsForGrant(broker.discovery, "authorization_code")).To(HaveLen(1))
		})

		// Scenario 7 from specs/20261213-205021-decouple-credential-lifecycle/spec.md (User Story 1)
		It("registers a new DCR client on an issuer change and reports its changed_at", func() {
			second := fixtures.ConfidentialDCRSecondIssuer()
			for _, reply := range second.Replies {
				broker.discovery.SetReply(reply)
			}
			broker.discovery.SetRegistrationURL(second.RegistrationURL)
			request := dcrDiscoveryRequest(scenario, "Files MCP", "")
			request["issuer_uri"] = second.IssuerURLs[0]
			awaitLaterChangedAt(before)

			response := broker.configured(serviceID, "", request)
			after := broker.read(serviceID.String())

			Expect(after.Body).To(HaveKeyWithValue("issuer_uri", second.IssuerURLs[0]))
			Expect(after.version()).To(Equal(before.version() + 1))
			Expect(after.credential()).To(HaveKeyWithValue("client_id", "dcr-client-456"))
			Expect(after.credential()).To(HaveKeyWithValue("managed_by", "discovery"))
			Expect(changedAt(after)).To(BeTemporally(">", changedAt(before)))
			Expect(response.credential()).To(Equal(after.credential()))
			Expect(broker.discovery.RegistrationCount()).To(Equal(2))
			dcrConnect(broker.EndUser, broker.discoveryClient, broker.Principal, serviceID.String())
			codes := dcrCallsForGrant(broker.discovery, "authorization_code")
			Expect(codes).To(HaveLen(1))
			Expect(codes[0].Host).To(Equal("login-two.example.test"))
			Expect(codes[0].Method).To(Equal(http.MethodPost))
		})
	})
})

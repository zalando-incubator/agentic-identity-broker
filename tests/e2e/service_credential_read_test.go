package e2e_test

import (
	"context"
	"net/http"

	. "github.com/onsi/ginkgo/v2"
	. "github.com/onsi/gomega"

	"github.com/agentic-identity-broker/agentic-identity-broker/internal/domain/id"
	"github.com/agentic-identity-broker/agentic-identity-broker/tests/e2e/fixtures"
	"github.com/agentic-identity-broker/agentic-identity-broker/tests/e2e/helpers"
)

var _ = Describe("Service credential read", Label("credential-lifecycle"), func() {
	var broker *credentialBroker

	expectNoSecretMember := func(raw string) {
		GinkgoHelper()
		Expect(raw).NotTo(ContainSubstring("client_secret\""))
		Expect(raw).NotTo(ContainSubstring("REDACTED"))
	}

	Context("for operator-managed services", func() {
		BeforeEach(func() {
			broker = startCredentialBroker()
		})

		// Scenario 1 from specs/20261213-205021-decouple-credential-lifecycle/spec.md (User Story 4)
		It("reads a stored confidential service without client_secret or a placeholder", func() {
			state := broker.read(broker.createStored("atlas-files").String())

			expectNoSecretMember(state.Raw)
			Expect(state.credential()).To(Equal(map[string]any{
				"credential_source":          "stored",
				"client_registration":        "static",
				"token_endpoint_auth_method": nil,
				"client_id":                  fixtures.CredentialClientID,
				"secret_stored":              true,
				"managed_by":                 "operator",
				"changed_at":                 state.Body["created_at"],
			}))
		})

		// Scenario 3 from specs/20261213-205021-decouple-credential-lifecycle/spec.md (User Story 4)
		It("shows no client ID, path or value for a filesystem service", func() {
			state := broker.read(broker.create(fixtures.CredentialServiceRequest("files-a", broker.Upstream.URL(), "filesystem")).String())

			expectNoSecretMember(state.Raw)
			Expect(state.credential()).To(Equal(map[string]any{
				"credential_source":          "filesystem",
				"client_registration":        "static",
				"token_endpoint_auth_method": nil,
				"secret_stored":              false,
				"managed_by":                 "operator",
				"changed_at":                 state.Body["created_at"],
			}))
		})

		// Scenario 5 from specs/20261213-205021-decouple-credential-lifecycle/spec.md (User Story 4)
		It("returns the credential block and the service ETag from the credential resource", func() {
			state := broker.read(broker.createStored("atlas-files").String())

			for _, reference := range []string{state.Body["id"].(string), "atlas-files"} {
				response, err := broker.ReadCredential(reference)
				Expect(err).NotTo(HaveOccurred())
				Expect(response.StatusCode).To(Equal(http.StatusOK), "%s", response.Body)
				Expect(response.Header.Get("ETag")).To(Equal(state.ETag))
				metadata, err := response.Object()
				Expect(err).NotTo(HaveOccurred())
				Expect(metadata).To(Equal(state.credential()))
			}
		})
	})

	Context("for services of every credential mode", func() {
		var scenario fixtures.ProtectedResourceScenario

		BeforeEach(func() {
			scenario = fixtures.ConfidentialDCRProtectedResource()
			broker = startDiscoveryBroker(scenario)
		})

		// Scenario 2 from specs/20261213-205021-decouple-credential-lifecycle/spec.md (User Story 4)
		It("lists services of every credential mode with the credential block of the single read", func() {
			broker.provisionCIMDKey()
			public := fixtures.CredentialServiceRequest("public-client", broker.Upstream.URL(), "stored")
			delete(public, "protected_resources")
			public["credential"] = fixtures.ServiceCredentialWrite(fixtures.CredentialModeStaticPublic, "public-client-id", "")
			for _, member := range []string{"credential_source", "client_id", "client_secret"} {
				delete(public, member)
			}
			filesystem := fixtures.CredentialServiceRequest("files-a", broker.Upstream.URL(), "filesystem")
			delete(filesystem, "protected_resources")
			modes := map[string]id.ServiceID{
				"static confidential": broker.createStored("atlas-files"),
				"static public":       broker.create(public),
				"CIMD confidential":   broker.createHosted("private_key_jwt"),
				"CIMD public":         broker.createHosted("none"),
				"Google flavor":       broker.createGoogle("google-client-1", broker.Upstream.URL()+"/oauth/token"),
				"filesystem":          broker.create(filesystem),
				"discovery-backed":    broker.createDiscovered(scenario),
			}

			response := broker.request(http.MethodGet, "/api/services", "", nil)
			Expect(response.StatusCode).To(Equal(http.StatusOK))
			expectNoSecretMember(string(response.Body))
			for _, secret := range []string{fixtures.CredentialClientSecret, "PRIVATE KEY", "fixture-provider-secret"} {
				Expect(response.Text()).NotTo(ContainSubstring(secret))
			}
			listed := map[string]any{}
			for _, service := range broker.listServices() {
				listed[service["id"].(string)] = service["credential"]
			}
			Expect(listed).To(HaveLen(len(modes)))
			for mode, serviceID := range modes {
				single := broker.read(serviceID.String())
				expectNoSecretMember(single.Raw)
				Expect(listed).To(HaveKeyWithValue(serviceID.String(), Equal(any(single.credential()))), mode)
			}
		})

		// Scenario 4 from specs/20261213-205021-decouple-credential-lifecycle/spec.md (User Story 4)
		It("reports a DCR client as managed by discovery", func() {
			state := broker.read(broker.createDiscovered(scenario).String())

			expectNoSecretMember(state.Raw)
			Expect(state.Raw).NotTo(ContainSubstring("fixture-provider-secret"))
			Expect(state.credential()).To(And(
				HaveKeyWithValue("managed_by", "discovery"),
				HaveKeyWithValue("client_id", "dcr-client-123"),
				HaveKeyWithValue("token_endpoint_auth_method", "client_secret_basic"),
				HaveKeyWithValue("secret_stored", true),
				HaveKeyWithValue("changed_at", Not(BeNil())),
			))
		})
	})

	Context("for a service whose credential was set before the upgrade", func() {
		var serviceID id.ServiceID

		BeforeEach(func() {
			ctx := context.Background()
			fixture, err := helpers.NewPreUpgradeFixture(ctx)
			Expect(err).NotTo(HaveOccurred())
			DeferCleanup(func() error { return fixture.Close(ctx) })
			broker = newCredentialBroker()
			serviceID, err = broker.StartUpgraded(ctx, fixture, "original-client", "original-secret")
			Expect(err).NotTo(HaveOccurred())
		})

		// Scenario 6 from specs/20261213-205021-decouple-credential-lifecycle/spec.md (User Story 4)
		It("reports changed_at null until the first credential write", func() {
			before := broker.read(serviceID.String())
			Expect(before.credential()).To(HaveKeyWithValue("changed_at", BeNil()))
			broker.expectProviderReceives(serviceID, "original-client", "original-secret")

			response := broker.writeCredential(serviceID.String(), before.ETag,
				fixtures.ServiceCredentialWrite(fixtures.CredentialModeStaticConfidential, "original-client", "rotated-secret"))

			Expect(response.StatusCode).To(Equal(http.StatusOK), "%s", response.Body)
			after := broker.read(serviceID.String())
			Expect(after.credential()["changed_at"]).To(Equal(after.Body["updated_at"]))
			broker.expectProviderReceives(serviceID, "original-client", "rotated-secret")
		})
	})
})

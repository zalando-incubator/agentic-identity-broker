package e2e_test

import (
	"fmt"
	"net/http"
	"os"

	. "github.com/onsi/ginkgo/v2"
	. "github.com/onsi/gomega"

	"github.com/agentic-identity-broker/agentic-identity-broker/internal/domain/id"
	"github.com/agentic-identity-broker/agentic-identity-broker/tests/e2e/fixtures"
	"github.com/agentic-identity-broker/agentic-identity-broker/tests/e2e/helpers"
)

var _ = Describe("Service configuration write refusals", Label("credential-lifecycle"), func() {
	const submittedSecret = "submitted-by-an-old-client"

	var (
		broker    *credentialBroker
		serviceID id.ServiceID
		before    serviceState
	)

	Context("for a stored static confidential service", func() {
		BeforeEach(func() {
			broker = startCredentialBroker()
			serviceID = broker.createStored("atlas-files")
			before = broker.read(serviceID.String())
		})

		AfterEach(func() {
			broker.expectUnchanged(serviceID, before)
			broker.expectProviderReceives(serviceID, fixtures.CredentialClientID, fixtures.CredentialClientSecret)
		})

		// Scenario 1 from specs/20261213-205021-decouple-credential-lifecycle/spec.md (User Story 2)
		It("refuses a client_secret and names the credential resource", func() {
			response := broker.configure(serviceID, before.ETag, before.configuration(map[string]any{"client_secret": submittedSecret}))

			expectMemberRefusal(response, "client_secret")
		})

		// Scenario 2 from specs/20261213-205021-decouple-credential-lifecycle/spec.md (User Story 2)
		It("refuses the placeholder REDACTED as a client_secret", func() {
			response := broker.configure(serviceID, before.ETag, before.configuration(map[string]any{"client_secret": "REDACTED"}))

			expectMemberRefusal(response, "client_secret")
		})

		// Scenario 3 from specs/20261213-205021-decouple-credential-lifecycle/spec.md (User Story 2)
		It("refuses a null or empty client_secret", func() {
			for _, value := range []any{nil, ""} {
				body := before.configuration(map[string]any{"display_name": "Not stored"})
				body["client_secret"] = value

				expectMemberRefusal(broker.configure(serviceID, before.ETag, body), "client_secret")
			}
		})

		// Scenario 4 from specs/20261213-205021-decouple-credential-lifecycle/spec.md (User Story 2)
		It("refuses each top-level credential member", func() {
			for member, value := range map[string]any{
				"client_id":                  fixtures.CredentialClientID,
				"credential_source":          "stored",
				"client_registration":        "static",
				"token_endpoint_auth_method": nil,
			} {
				body := before.configuration(nil)
				body[member] = value

				expectMemberRefusal(broker.configure(serviceID, before.ETag, body), member)
			}
		})

		// Scenario 5 from specs/20261213-205021-decouple-credential-lifecycle/spec.md (User Story 2)
		It("names the refused member without the submitted value", func() {
			topLevel := broker.configure(serviceID, before.ETag, before.configuration(map[string]any{"client_secret": submittedSecret}))
			nested := broker.configure(serviceID, before.ETag, before.configuration(map[string]any{
				"credential": map[string]any{"client_secret": submittedSecret},
			}))
			identity := broker.configure(serviceID, before.ETag, before.configuration(map[string]any{"client_id": "submitted-client-id"}))

			expectMemberRefusal(topLevel, "client_secret")
			expectMemberRefusal(nested, "credential.client_secret")
			expectMemberRefusal(identity, "client_id")
			for _, response := range []helpers.CapturedResponse{topLevel, nested, identity} {
				Expect(response.Text()).NotTo(ContainSubstring("submitted"))
			}
			Expect(broker.Logs.Raw()).NotTo(ContainSubstring(submittedSecret))
		})

		// Scenario 6 from specs/20261213-205021-decouple-credential-lifecycle/spec.md (User Story 2)
		It("refuses a changed issuer or token endpoint of a service with a stored secret", func() {
			moved := newMovedProvider("", "/oauth/token")
			endpoints := providerEndpoints(broker.Upstream.URL())
			endpoints["token_endpoint"] = moved.URL() + "/oauth/token"
			for _, changes := range []map[string]any{
				{"issuer_uri": moved.URL()},
				{"endpoints": endpoints},
				{"issuer_uri": moved.URL(), "endpoints": providerEndpoints(moved.URL())},
			} {
				response := broker.configure(serviceID, before.ETag, before.configuration(changes))

				expectRefusal(response, http.StatusConflict, "conflict", destinationRefusal)
			}
			Expect(moved.requests()).To(BeEmpty())
		})

		// Scenario 10 from specs/20261213-205021-decouple-credential-lifecycle/spec.md (User Story 2)
		It("refuses an echoed credential block that differs from the stored credential", func() {
			for member, value := range map[string]any{
				"token_endpoint_auth_method": "none",
				"credential_source":          "filesystem",
				"client_registration":        "cimd",
				"client_id":                  "another-client",
			} {
				response := broker.configure(serviceID, before.ETag, before.configuration(map[string]any{
					"display_name": "Not stored",
					"credential":   map[string]any{member: value},
				}))

				expectRefusal(response, http.StatusConflict, "conflict", credentialEchoRefusal)
			}
		})
	})

	Context("for a service with a stored secret and a reachable protected resource", func() {
		var scenario fixtures.ProtectedResourceScenario

		BeforeEach(func() {
			scenario = fixtures.ConfidentialDCRProtectedResource()
			broker = startDiscoveryBroker(scenario)
			serviceID = broker.createStored("atlas-files")
			before = broker.read(serviceID.String())
		})

		// Scenario 7 from specs/20261213-205021-decouple-credential-lifecycle/spec.md (User Story 2)
		It("refuses conversion to a discovery-backed client before any discovery request", func() {
			response := broker.configure(serviceID, "", dcrDiscoveryRequest(scenario, "Files MCP", ""))

			expectRefusal(response, http.StatusConflict, "conflict", conversionRefusal)
			Expect(broker.discovery.Calls()).To(BeEmpty())
			broker.expectUnchanged(serviceID, before)
			broker.expectProviderReceives(serviceID, fixtures.CredentialClientID, fixtures.CredentialClientSecret)
		})
	})

	Context("for a standard-flavor and a Google-flavor service", func() {
		var googleID id.ServiceID

		BeforeEach(func() {
			broker = startCredentialBroker()
			serviceID = broker.createStored("atlas-files")
			googleID = broker.createGoogle("google-client-1", broker.Upstream.URL()+"/oauth/token")
		})

		// Scenario 8 from specs/20261213-205021-decouple-credential-lifecycle/spec.md (User Story 2)
		It("refuses a change of oauth2_flavor to or from google", func() {
			before = broker.read(serviceID.String())
			google := broker.read(googleID.String())

			expectRefusal(broker.configure(serviceID, "", before.configuration(map[string]any{"oauth2_flavor": "google"})),
				http.StatusConflict, "conflict", googleFlavorRefusal)
			for _, flavor := range []string{"standard", "github"} {
				expectRefusal(broker.configure(googleID, "", google.configuration(map[string]any{"oauth2_flavor": flavor})),
					http.StatusConflict, "conflict", googleFlavorRefusal)
			}

			broker.expectUnchanged(serviceID, before)
			broker.expectUnchanged(googleID, google)
			broker.expectProviderReceives(serviceID, fixtures.CredentialClientID, fixtures.CredentialClientSecret)
			broker.expectProviderReceives(googleID, "google-client-1",
				fixtures.GoogleServiceAccountKeyJSON("google-client-1", broker.Upstream.URL()+"/oauth/token"))
		})
	})

	Context("on create", func() {
		BeforeEach(func() {
			broker = startCredentialBroker()
		})

		// Scenario 9 from specs/20261213-205021-decouple-credential-lifecycle/spec.md (User Story 2)
		It("refuses top-level credential members on create and creates no service", func() {
			for member, value := range map[string]any{
				"client_id":                  "submitted-client-id",
				"client_secret":              submittedSecret,
				"credential_source":          "stored",
				"client_registration":        "static",
				"token_endpoint_auth_method": "none",
			} {
				response := broker.request(http.MethodPost, "/api/services", "", map[string]any{
					"display_name": "Atlas Files",
					"issuer_uri":   broker.Upstream.URL(),
					"discovery":    map[string]any{"enable_discovery": false},
					"endpoints":    providerEndpoints(broker.Upstream.URL()),
					"scopes":       []map[string]any{{"scope_value": "profile", "description": "Synthetic profile"}},
					"credential":   fixtures.ServiceCredentialWrite(fixtures.CredentialModeStaticConfidential, "nested-client", "nested-secret"),
					member:         value,
				})

				expectRefusal(response, http.StatusBadRequest, "validation failed",
					fmt.Sprintf("%s is not accepted here; use the credential member", member))
				Expect(response.Text()).NotTo(ContainSubstring("submitted"))
			}
			Expect(broker.listServices()).To(BeEmpty())
		})
	})

	Context("for a discovery-backed service", func() {
		BeforeEach(func() {
			scenario := fixtures.ConfidentialDCRProtectedResource()
			broker = startDiscoveryBroker(scenario)
			serviceID = broker.createDiscovered(scenario)
			before = broker.read(serviceID.String())
		})

		// Scenario 11 from specs/20261213-205021-decouple-credential-lifecycle/spec.md (User Story 2)
		It("refuses to leave discovery management without a credential write", func() {
			calls := len(broker.discovery.Calls())
			response := broker.configure(serviceID, "", before.configuration(map[string]any{"discovery": map[string]any{"enable_discovery": false}}))

			expectRefusal(response, http.StatusConflict, "conflict", leaveDiscoveryRefusal)
			Expect(broker.discovery.Calls()).To(HaveLen(calls))
			broker.expectUnchanged(serviceID, before)
			// The provider accepts the token request only with the registered client ID and secret.
			dcrConnect(broker.EndUser, broker.discoveryClient, broker.Principal, serviceID.String())
			Expect(dcrCallsForGrant(broker.discovery, "authorization_code")).To(HaveLen(1))
		})
	})

	Context("for a filesystem service", func() {
		var bindings map[string]map[string]string

		BeforeEach(func() {
			broker = newCredentialBroker()
			bindings = map[string]map[string]string{}
			for name, pair := range map[string][2]string{"files-a": {"client-a", "secret-a"}, "files-b": {"client-b", "secret-b"}} {
				binding, err := broker.WritePair(pair[0], pair[1])
				Expect(err).NotTo(HaveOccurred())
				bindings[name] = binding
			}
			Expect(broker.Start(bindings)).To(Succeed())
			request := fixtures.CredentialServiceRequest("files-a", broker.Upstream.URL(), "filesystem")
			delete(request, "protected_resources")
			serviceID = broker.create(request)
			before = broker.read(serviceID.String())
		})

		// Scenario 12 from specs/20261213-205021-decouple-credential-lifecycle/spec.md (User Story 2)
		It("refuses a rename or destination change of a filesystem service", func() {
			for _, binding := range bindings {
				Expect(os.Remove(binding["client_id_file"])).To(Succeed())
				Expect(os.Remove(binding["client_secret_file"])).To(Succeed())
			}
			endpoints := providerEndpoints(broker.Upstream.URL())
			endpoints["token_endpoint"] = broker.Upstream.URL() + "/moved/token"

			expectRefusal(broker.configure(serviceID, "", before.configuration(map[string]any{"canonical_id": "files-b"})),
				http.StatusConflict, "conflict", filesystemRenameRefuse)
			expectRefusal(broker.configure(serviceID, "", before.configuration(map[string]any{"canonical_id": "files-unbound"})),
				http.StatusConflict, "conflict", filesystemRenameRefuse)
			expectRefusal(broker.configure(serviceID, "", before.configuration(map[string]any{"endpoints": endpoints})),
				http.StatusConflict, "conflict", destinationRefusal)
			broker.expectUnchanged(serviceID, before)
			renamed := broker.configured(serviceID, "", before.configuration(map[string]any{"display_name": "Files A"}))
			Expect(renamed.Body).To(HaveKeyWithValue("canonical_id", "files-a"))
			Expect(renamed.credential()).To(Equal(before.credential()))

			for name, target := range map[string]string{"client_id_file": "..data/identity", "client_secret_file": "..data/credential"} {
				Expect(os.Symlink(target, bindings["files-a"][name])).To(Succeed())
			}
			broker.expectProviderReceives(serviceID, "client-a", "secret-a")
		})
	})
})

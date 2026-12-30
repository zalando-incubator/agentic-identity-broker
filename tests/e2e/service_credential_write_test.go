package e2e_test

import (
	"encoding/json"
	"maps"
	"net/http"
	"net/http/httptest"
	"net/url"
	"sync/atomic"

	. "github.com/onsi/ginkgo/v2"
	. "github.com/onsi/gomega"

	"github.com/agentic-identity-broker/agentic-identity-broker/internal/domain/id"
	"github.com/agentic-identity-broker/agentic-identity-broker/tests/e2e/fixtures"
)

var _ = Describe("Service credential write", Label("credential-lifecycle"), func() {
	const (
		newClient = "replacement-client"
		newSecret = "replacement-secret"
	)

	var (
		broker    *credentialBroker
		serviceID id.ServiceID
		before    serviceState
	)

	confidential := func(clientID, secret string) map[string]any {
		return fixtures.ServiceCredentialWrite(fixtures.CredentialModeStaticConfidential, clientID, secret)
	}
	with := func(body map[string]any, members map[string]any) map[string]any {
		combined := maps.Clone(body)
		maps.Copy(combined, members)
		return combined
	}
	hostedIdentity := func(serviceID id.ServiceID) string {
		return fixtures.CIMDEndUserPublicURL + "/.well-known/oauth-client/" + serviceID.String()
	}
	expectRefusedWrite := func(body map[string]any) {
		GinkgoHelper()
		state := broker.read(serviceID.String())
		response := broker.writeCredential(serviceID.String(), state.ETag, body)
		expectErrorEnvelope(response, http.StatusBadRequest)
		if secret, ok := body["client_secret"].(string); ok && secret != "" && secret != "REDACTED" {
			Expect(response.Text()).NotTo(ContainSubstring(secret))
		}
		broker.expectUnchanged(serviceID, state)
	}

	Context("for a stored static confidential service", func() {
		var binding map[string]string

		BeforeEach(func() {
			broker = newCredentialBroker()
			var err error
			binding, err = broker.WritePair("mounted-client", "mounted-secret")
			Expect(err).NotTo(HaveOccurred())
			Expect(broker.Start(map[string]map[string]string{"atlas-files": binding})).To(Succeed())
			request := fixtures.CredentialServiceRequest("atlas-files", broker.Upstream.URL(), "stored")
			request["icon_svg"] = credentialIcon
			request["metadata"] = map[string]any{"labels": map[string]any{"team": "platform"}}
			serviceID = broker.create(request)
			before = broker.read(serviceID.String())
		})

		// Scenario 1 from specs/20261213-205021-decouple-credential-lifecycle/spec.md (User Story 3)
		It("rotates the client secret, leaves the configuration unchanged and refreshes with the new secret", func() {
			broker.expectProviderReceives(serviceID, fixtures.CredentialClientID, fixtures.CredentialClientSecret)

			after := broker.replaceCredential(serviceID, confidential(fixtures.CredentialClientID, newSecret))

			Expect(withoutCredentialState(after)).To(Equal(withoutCredentialState(before)))
			Expect(after.credential()).To(HaveKeyWithValue("secret_stored", true))
			Expect(after.credential()).To(HaveKeyWithValue("client_id", fixtures.CredentialClientID))
			refreshed, err := broker.Refresh(serviceID)
			Expect(err).NotTo(HaveOccurred())
			Expect(refreshed.Body.Close()).To(Succeed())
			Expect(refreshed.StatusCode).To(Equal(http.StatusOK))
			refreshes := broker.Upstream.GetTokenRequestsForGrant("refresh_token")
			Expect(refreshes).To(HaveLen(1))
			Expect(tokenClient(refreshes[0])).To(Equal([]string{fixtures.CredentialClientID, newSecret}))
			broker.expectProviderReceives(serviceID, fixtures.CredentialClientID, newSecret)
		})

		// Scenario 3 from specs/20261213-205021-decouple-credential-lifecycle/spec.md (User Story 3)
		It("moves a stored service to filesystem credentials and removes the stored secret", func() {
			after := broker.replaceCredential(serviceID, fixtures.ServiceCredentialWrite(fixtures.CredentialModeFilesystem, "", ""))

			Expect(after.credential()).To(HaveKeyWithValue("credential_source", "filesystem"))
			Expect(after.credential()).To(HaveKeyWithValue("secret_stored", false))
			Expect(after.credential()).NotTo(HaveKey("client_id"))
			Expect(withoutCredentialState(after)).To(Equal(withoutCredentialState(before)))
			stored, err := broker.Storage.Services().Get(GinkgoT().Context(), serviceID)
			Expect(err).NotTo(HaveOccurred())
			Expect(stored.Secret.IsAbsent()).To(BeTrue())
			Expect(stored.ClientID).To(BeEmpty())
			broker.expectProviderReceives(serviceID, "mounted-client", "mounted-secret")
		})

		// Scenario 5 from specs/20261213-205021-decouple-credential-lifecycle/spec.md (User Story 3)
		It("makes a confidential client public and erases the stored secret", func() {
			after := broker.replaceCredential(serviceID, fixtures.ServiceCredentialWrite(fixtures.CredentialModeStaticPublic, newClient, ""))

			Expect(after.credential()).To(HaveKeyWithValue("token_endpoint_auth_method", "none"))
			Expect(after.credential()).To(HaveKeyWithValue("secret_stored", false))
			Expect(after.credential()).To(HaveKeyWithValue("client_id", newClient))
			Expect(withoutCredentialState(after)).To(Equal(withoutCredentialState(before)))
			stored, err := broker.Storage.Services().Get(GinkgoT().Context(), serviceID)
			Expect(err).NotTo(HaveOccurred())
			Expect(stored.Secret.IsAbsent()).To(BeTrue())
			broker.expectProviderReceives(serviceID, newClient, "")
		})

		// Scenario 7 from specs/20261213-205021-decouple-credential-lifecycle/spec.md (User Story 3)
		It("binds a supplied secret to a new issuer and token endpoint in one write", func() {
			moved := newMovedProvider("", "/unused")
			after := broker.replaceCredential(serviceID, with(confidential(fixtures.CredentialClientID, newSecret), map[string]any{
				"issuer_uri": moved.URL(),
				"endpoints":  providerEndpoints(moved.URL()),
			}))

			Expect(after.Body).To(HaveKeyWithValue("issuer_uri", moved.URL()))
			Expect(after.Body).To(HaveKeyWithValue("endpoints", providerEndpoints(moved.URL())))
			Expect(withoutCredentialState(after, "issuer_uri", "endpoints")).To(Equal(withoutCredentialState(before, "issuer_uri", "endpoints")))
			broker.connect(serviceID)
			Expect(moved.requests()).To(Equal([]movedProviderRequest{{"/oauth/token", fixtures.CredentialClientID, newSecret}}))
			Expect(broker.Upstream.GetTokenRequests()).To(BeEmpty())
		})

		// Scenario 16 from specs/20261213-205021-decouple-credential-lifecycle/spec.md (User Story 3)
		It("sends a new secret to the stated endpoints of a service with a stored metadata document", func() {
			moved := newMovedProvider("", "/oauth/token")
			request := fixtures.CredentialServiceRequest("discovered-endpoints", broker.Upstream.URL(), "stored")
			delete(request, "protected_resources")
			request["discovery"] = map[string]any{"enable_discovery": true, "metadata_url": broker.Upstream.URL() + "/.well-known/openid-configuration"}
			serviceID = broker.create(request)
			move := with(confidential(fixtures.CredentialClientID, newSecret), map[string]any{"issuer_uri": moved.URL()})

			expectRefusedWrite(move)

			after := broker.replaceCredential(serviceID, with(move, map[string]any{"endpoints": providerEndpoints(moved.URL())}))
			Expect(after.Body).To(HaveKeyWithValue("issuer_uri", moved.URL()))
			Expect(after.Body).To(HaveKeyWithValue("endpoints", providerEndpoints(moved.URL())))
			broker.connect(serviceID)
			Expect(moved.requests()).To(Equal([]movedProviderRequest{{"/oauth/token", fixtures.CredentialClientID, newSecret}}))
			Expect(broker.Upstream.GetTokenRequests()).To(BeEmpty())

			By("correcting the metadata document with a configuration write")
			discovery := map[string]any{"enable_discovery": true, "metadata_url": moved.URL() + "/metadata"}
			corrected := broker.configured(serviceID, after.ETag, after.configuration(map[string]any{"discovery": discovery}))
			Expect(corrected.Body).To(HaveKeyWithValue("endpoints", providerEndpoints(moved.URL())))
			Expect(corrected.credential()).To(Equal(after.credential()))
		})

		// Scenario 17 from specs/20261213-205021-decouple-credential-lifecycle/spec.md (User Story 3)
		It("fills the endpoints of a service that was created while its issuer was unavailable", func() {
			var available atomic.Bool
			metadata := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
				if !available.Load() {
					http.Error(w, "unavailable", http.StatusServiceUnavailable)
					return
				}
				_ = json.NewEncoder(w).Encode(map[string]string{
					"issuer":                 broker.Upstream.URL(),
					"authorization_endpoint": broker.Upstream.URL() + "/oauth/authorize",
					"token_endpoint":         broker.Upstream.URL() + "/oauth/token",
				})
			}))
			DeferCleanup(metadata.Close)
			request := fixtures.CredentialServiceRequest("late-issuer", broker.Upstream.URL(), "stored")
			delete(request, "protected_resources")
			delete(request, "endpoints")
			request["discovery"] = map[string]any{"enable_discovery": true, "metadata_url": metadata.URL}
			serviceID = broker.create(request)
			before = broker.read(serviceID.String())
			Expect(before.Body["endpoints"]).NotTo(Equal(providerEndpoints(broker.Upstream.URL())))

			available.Store(true)
			after := broker.replaceCredential(serviceID, confidential(fixtures.CredentialClientID, newSecret))

			Expect(after.Body).To(HaveKeyWithValue("endpoints", providerEndpoints(broker.Upstream.URL())))
			Expect(withoutCredentialState(after, "endpoints")).To(Equal(withoutCredentialState(before, "endpoints")))
			broker.expectProviderReceives(serviceID, fixtures.CredentialClientID, newSecret)
		})

		// Scenario 9 from specs/20261213-205021-decouple-credential-lifecycle/spec.md (User Story 3)
		It("converts a standard-flavor service to Google flavor with a JSON key", func() {
			key := fixtures.GoogleServiceAccountKeyJSON("google-client-2", broker.Upstream.URL()+"/oauth/token")
			after := broker.replaceCredential(serviceID, with(fixtures.ServiceCredentialWrite(fixtures.CredentialModeGoogle, "", key), map[string]any{"oauth2_flavor": "google"}))

			Expect(after.Body).To(HaveKeyWithValue("oauth2_flavor", "google"))
			Expect(after.Body).To(HaveKeyWithValue("issuer_uri", broker.Upstream.URL()))
			Expect(after.credential()).To(HaveKeyWithValue("client_id", "google-client-2"))
			broker.expectProviderReceives(serviceID, "google-client-2", key)

			By("stating the issuer when the key names a token endpoint on another host")
			request := fixtures.CredentialServiceRequest("converted-across-hosts", broker.Upstream.URL(), "stored")
			delete(request, "protected_resources")
			crossHostID := broker.create(request)
			google := newMovedProvider("", "/unused")
			key = fixtures.GoogleServiceAccountKeyJSON("google-client-3", google.URL()+"/token")
			conversion := with(fixtures.ServiceCredentialWrite(fixtures.CredentialModeGoogle, "", key), map[string]any{"oauth2_flavor": "google"})
			expectErrorEnvelope(broker.writeCredential(crossHostID.String(), `"1"`, conversion), http.StatusBadRequest)
			after = broker.replaceCredential(crossHostID, with(conversion, map[string]any{"issuer_uri": google.URL()}))
			Expect(after.Body).To(HaveKeyWithValue("issuer_uri", google.URL()))
			broker.connect(crossHostID)
			Expect(google.requests()).To(Equal([]movedProviderRequest{{"/token", "google-client-3", key}}))
		})

		// Scenario 10 from specs/20261213-205021-decouple-credential-lifecycle/spec.md (User Story 3)
		It("refuses the placeholder, a missing secret and a secret-only body", func() {
			expectRefusedWrite(confidential(fixtures.CredentialClientID, "REDACTED"))
			expectRefusedWrite(confidential(fixtures.CredentialClientID, ""))
			expectRefusedWrite(map[string]any{"credential_source": "stored", "client_id": fixtures.CredentialClientID})
			expectRefusedWrite(map[string]any{"client_secret": newSecret})
			expectRefusedWrite(map[string]any{"credential_source": "stored", "client_secret": newSecret})

			broker.expectProviderReceives(serviceID, fixtures.CredentialClientID, fixtures.CredentialClientSecret)
		})

		// Scenario 11 from specs/20261213-205021-decouple-credential-lifecycle/spec.md (User Story 3)
		It("refuses a combination that the registration and source rules do not allow", func() {
			expectRefusedWrite(map[string]any{"credential_source": "stored", "client_registration": "static", "token_endpoint_auth_method": "private_key_jwt"})
			expectRefusedWrite(map[string]any{"credential_source": "stored", "client_registration": "cimd", "client_id": newClient, "client_secret": newSecret})
			expectRefusedWrite(map[string]any{"credential_source": "filesystem", "client_secret": newSecret})
			expectRefusedWrite(map[string]any{"credential_source": "filesystem", "client_id": newClient})
			expectRefusedWrite(with(fixtures.ServiceCredentialWrite(fixtures.CredentialModeStaticPublic, newClient, ""), map[string]any{"client_secret": newSecret}))
			expectRefusedWrite(with(confidential(newClient, newSecret), map[string]any{"canonical_id": "another-id"}))

			broker.expectProviderReceives(serviceID, fixtures.CredentialClientID, fixtures.CredentialClientSecret)
		})

		// Scenario 12 from specs/20261213-205021-decouple-credential-lifecycle/spec.md (User Story 3)
		It("answers 404 for the credential resource of an unknown service", func() {
			unknown := id.NewServiceID().String()

			expectErrorEnvelope(broker.request(http.MethodGet, "/api/services/"+unknown+"/credential", "", nil), http.StatusNotFound)
			expectErrorEnvelope(broker.request(http.MethodGet, "/api/services/unknown-service/credential", "", nil), http.StatusNotFound)
			expectErrorEnvelope(broker.writeCredential(unknown, `"1"`, confidential(newClient, newSecret)), http.StatusNotFound)
			broker.expectUnchanged(serviceID, before)
		})
	})

	Context("for a Google-flavor service", func() {
		// Scenario 2 from specs/20261213-205021-decouple-credential-lifecycle/spec.md (User Story 3)
		It("replaces the JSON key of a Google-flavor service and stores its token endpoint", func() {
			broker = startCredentialBroker()
			provider := newMovedProvider("", "/unused")
			issuer := provider.URL() + "/tenant"
			serviceID = broker.create(map[string]any{
				"display_name":  "Google Drive",
				"oauth2_flavor": "google",
				"issuer_uri":    issuer,
				"discovery":     map[string]any{"enable_discovery": false},
				"scopes":        []map[string]any{{"scope_value": "drive", "description": "Read files"}},
				"credential":    map[string]any{"client_secret": fixtures.GoogleServiceAccountKeyJSON("google-client-1", provider.URL()+"/token")},
			})
			before = broker.read(serviceID.String())
			key := fixtures.GoogleServiceAccountKeyJSON("google-client-2", provider.URL()+"/v2/token")

			after := broker.replaceCredential(serviceID, fixtures.ServiceCredentialWrite(fixtures.CredentialModeGoogle, "", key))

			Expect(after.credential()).To(HaveKeyWithValue("client_id", "google-client-2"))
			Expect(after.Body["endpoints"]).To(HaveKeyWithValue("token_endpoint", provider.URL()+"/v2/token"))
			Expect(after.Body).To(HaveKeyWithValue("issuer_uri", issuer))
			Expect(withoutCredentialState(after, "endpoints")).To(Equal(withoutCredentialState(before, "endpoints")))
			broker.connect(serviceID)
			Expect(provider.requests()).To(Equal([]movedProviderRequest{{"/v2/token", "google-client-2", key}}))
		})

		// Scenario 14 from specs/20261213-205021-decouple-credential-lifecycle/spec.md (User Story 3)
		It("converts a Google-flavor service to a standard client with a new destination", func() {
			broker = startCredentialBroker()
			serviceID = broker.createGoogle("google-client-1", broker.Upstream.URL()+"/oauth/token")
			before = broker.read(serviceID.String())
			moved := newMovedProvider("", "/unused")
			conversion := with(confidential(newClient, newSecret), map[string]any{"oauth2_flavor": "standard", "issuer_uri": moved.URL()})

			expectRefusedWrite(conversion)
			broker.expectProviderReceives(serviceID, "google-client-1",
				fixtures.GoogleServiceAccountKeyJSON("google-client-1", broker.Upstream.URL()+"/oauth/token"))
			after := broker.replaceCredential(serviceID, with(conversion, map[string]any{"endpoints": providerEndpoints(moved.URL())}))

			Expect(after.Body).To(HaveKeyWithValue("oauth2_flavor", "standard"))
			Expect(after.Body).To(HaveKeyWithValue("issuer_uri", moved.URL()))
			Expect(after.Body).To(HaveKeyWithValue("endpoints", providerEndpoints(moved.URL())))
			Expect(after.credential()).To(HaveKeyWithValue("client_id", newClient))
			Expect(withoutCredentialState(after, "oauth2_flavor", "issuer_uri", "endpoints")).
				To(Equal(withoutCredentialState(before, "oauth2_flavor", "issuer_uri", "endpoints")))
			broker.connect(serviceID)
			Expect(moved.requests()).To(Equal([]movedProviderRequest{{"/oauth/token", newClient, newSecret}}))
		})
	})

	Context("for a filesystem service", func() {
		BeforeEach(func() {
			broker = newCredentialBroker()
			bindings := map[string]map[string]string{}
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

		// Scenario 4 from specs/20261213-205021-decouple-credential-lifecycle/spec.md (User Story 3)
		It("moves a filesystem service to a stored credential and requires both members", func() {
			expectRefusedWrite(map[string]any{"credential_source": "stored", "client_secret": newSecret})
			expectRefusedWrite(map[string]any{"credential_source": "stored", "client_id": newClient})
			broker.expectProviderReceives(serviceID, "client-a", "secret-a")

			after := broker.replaceCredential(serviceID, confidential(newClient, newSecret))

			Expect(after.credential()).To(HaveKeyWithValue("credential_source", "stored"))
			Expect(after.credential()).To(HaveKeyWithValue("client_id", newClient))
			Expect(after.credential()).To(HaveKeyWithValue("secret_stored", true))
			Expect(withoutCredentialState(after)).To(Equal(withoutCredentialState(before)))
			broker.expectProviderReceives(serviceID, newClient, newSecret)
		})

		// Scenario 15 from specs/20261213-205021-decouple-credential-lifecycle/spec.md (User Story 3)
		It("rebinds a filesystem service to another canonical ID", func() {
			filesystem := fixtures.ServiceCredentialWrite(fixtures.CredentialModeFilesystem, "", "")
			after := broker.replaceCredential(serviceID, with(filesystem, map[string]any{"canonical_id": "files-b"}))

			Expect(after.Body).To(HaveKeyWithValue("canonical_id", "files-b"))
			Expect(withoutCredentialState(after, "canonical_id")).To(Equal(withoutCredentialState(before, "canonical_id")))
			broker.expectProviderReceives(serviceID, "client-b", "secret-b")

			unbound := broker.replaceCredential(serviceID, with(filesystem, map[string]any{"canonical_id": "files-unbound"}))
			Expect(unbound.Body).To(HaveKeyWithValue("canonical_id", "files-unbound"))
			broker.expectNoTokenRequest(serviceID)
		})
	})

	Context("for a hosted client identity", func() {
		// Scenario 6 from specs/20261213-205021-decouple-credential-lifecycle/spec.md (User Story 3)
		It("changes a static service to CIMD registration and back", func() {
			broker = startHostedIdentityBroker()
			broker.provisionCIMDKey()
			serviceID = broker.createStored("atlas-files")

			public := broker.replaceCredential(serviceID, fixtures.ServiceCredentialWrite(fixtures.CredentialModeCIMDPublic, "", ""))
			Expect(public.credential()).To(HaveKeyWithValue("client_registration", "cimd"))
			Expect(public.credential()).To(HaveKeyWithValue("token_endpoint_auth_method", "none"))
			Expect(public.credential()).To(HaveKeyWithValue("client_id", hostedIdentity(serviceID)))
			Expect(public.credential()).To(HaveKeyWithValue("secret_stored", false))
			broker.expectProviderReceives(serviceID, hostedIdentity(serviceID), "")

			signed := broker.replaceCredential(serviceID, fixtures.ServiceCredentialWrite(fixtures.CredentialModeCIMDConfidential, "", ""))
			Expect(signed.credential()).To(HaveKeyWithValue("token_endpoint_auth_method", "private_key_jwt"))
			Expect(signed.credential()).To(HaveKeyWithValue("client_id", hostedIdentity(serviceID)))
			broker.connect(serviceID)
			requests := broker.Upstream.GetTokenRequests()
			form, err := url.ParseQuery(requests[len(requests)-1].Body)
			Expect(err).NotTo(HaveOccurred())
			Expect(form.Get("client_assertion")).NotTo(BeEmpty())

			expectRefusedWrite(map[string]any{"credential_source": "stored", "client_registration": "static"})
			expectRefusedWrite(map[string]any{"credential_source": "stored", "client_registration": "static", "client_id": newClient})
			static := broker.replaceCredential(serviceID, confidential(newClient, newSecret))
			Expect(static.credential()).To(HaveKeyWithValue("client_registration", "static"))
			Expect(static.credential()).To(HaveKeyWithValue("client_id", newClient))
			broker.expectProviderReceives(serviceID, newClient, newSecret)
		})
	})

	Context("for a discovery-backed service", func() {
		// Scenario 8 from specs/20261213-205021-decouple-credential-lifecycle/spec.md (User Story 3)
		It("replaces a discovery-backed client with an operator client", func() {
			scenario := fixtures.ConfidentialDCRProtectedResource()
			broker = startDiscoveryBroker(scenario)
			serviceID = broker.createDiscovered(scenario)
			dcrConnect(broker.EndUser, broker.discoveryClient, broker.Principal, serviceID.String())
			before = broker.read(serviceID.String())
			conversion := with(confidential(newClient, newSecret), map[string]any{
				"issuer_uri": broker.Upstream.URL(),
				"endpoints":  providerEndpoints(broker.Upstream.URL()),
			})

			expectErrorEnvelope(broker.writeCredential(serviceID.String(), before.ETag, conversion), http.StatusConflict)
			broker.expectUnchanged(serviceID, before)

			broker.terminateSession(serviceID)
			after := broker.replaceCredential(serviceID, conversion)
			Expect(after.credential()).To(HaveKeyWithValue("managed_by", "operator"))
			Expect(after.credential()).To(HaveKeyWithValue("client_id", newClient))
			Expect(after.Body["discovery"]).NotTo(HaveKey("resource_url"))
			broker.expectProviderReceives(serviceID, newClient, newSecret)
		})
	})

	Context("on create", func() {
		// Scenario 13 from specs/20261213-205021-decouple-credential-lifecycle/spec.md (User Story 3)
		It("creates a service with a nested credential and uses it at the provider", func() {
			broker = startCredentialBroker()
			response := broker.request(http.MethodPost, "/api/services", "", map[string]any{
				"display_name": "Atlas Files",
				"issuer_uri":   broker.Upstream.URL(),
				"discovery":    map[string]any{"enable_discovery": false},
				"endpoints":    providerEndpoints(broker.Upstream.URL()),
				"scopes":       []map[string]any{{"scope_value": "profile", "description": "Synthetic profile"}},
				"credential":   confidential(newClient, newSecret),
			})

			Expect(response.StatusCode).To(Equal(http.StatusCreated), "%s", response.Body)
			created, err := response.Object()
			Expect(err).NotTo(HaveOccurred())
			Expect(response.Text()).NotTo(ContainSubstring(newSecret))
			Expect(created).To(HaveKeyWithValue("credential", And(
				HaveKeyWithValue("secret_stored", true),
				HaveKeyWithValue("changed_at", created["created_at"]),
				Not(HaveKey("client_secret")),
			)))
			broker.expectProviderReceives(id.MustParseServiceID(created["id"].(string)), newClient, newSecret)
		})
	})
})

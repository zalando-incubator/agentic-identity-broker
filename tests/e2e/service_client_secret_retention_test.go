package e2e_test

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"net/url"

	. "github.com/onsi/ginkgo/v2"
	. "github.com/onsi/gomega"

	"github.com/agentic-identity-broker/agentic-identity-broker/internal/domain/id"
	"github.com/agentic-identity-broker/agentic-identity-broker/tests/e2e/fixtures"
	"github.com/agentic-identity-broker/agentic-identity-broker/tests/e2e/helpers"
)

var _ = Describe("Service client secret retention", Label("service-client-secret-retention"), func() {
	const icon = `<svg xmlns="http://www.w3.org/2000/svg" viewBox="0 0 24 24"><circle cx="12" cy="12" r="8"/></svg>`
	var (
		journey     *helpers.OAuth2CredentialJourney
		serviceID   id.ServiceID
		servicePath string
		replacement map[string]any
	)

	BeforeEach(func() {
		var err error
		journey, err = helpers.NewOAuth2CredentialJourney()
		Expect(err).NotTo(HaveOccurred())
		DeferCleanup(journey.Close)
		Expect(journey.Start(nil)).To(Succeed())
		replacement = fixtures.CredentialServiceRequest("retained-secret", journey.Upstream.URL(), "stored")
		delete(replacement, "protected_resources")
		serviceID, _, err = journey.Register(replacement)
		Expect(err).NotTo(HaveOccurred())
		servicePath = "/api/services/" + serviceID.String()
		delete(replacement, "credential")
	})

	readService := func() (map[string]any, string) {
		response, err := journey.AdminJSON(http.MethodGet, servicePath, nil)
		Expect(err).NotTo(HaveOccurred())
		body, err := helpers.CredentialResponseObject(response)
		Expect(err).NotTo(HaveOccurred())
		Expect(response.StatusCode).To(Equal(http.StatusOK), "%v", body)
		etag := response.Header.Get("ETag")
		Expect(etag).NotTo(BeEmpty())
		return body, etag
	}

	put := func(request map[string]any, wantStatus int) map[string]any {
		response, err := journey.AdminJSON(http.MethodPut, servicePath, request)
		Expect(err).NotTo(HaveOccurred())
		body, err := helpers.CredentialResponseObject(response)
		Expect(err).NotTo(HaveOccurred())
		Expect(response.StatusCode).To(Equal(wantStatus), "%v", body)
		return body
	}

	expectTokenRequest := func(index int, grantType, clientSecret string) {
		requests := journey.Upstream.GetTokenRequests()
		Expect(requests).To(HaveLen(index + 1))
		clientID, secret, err := helpers.CredentialTokenRequest(requests[index])
		Expect(err).NotTo(HaveOccurred())
		Expect(clientID).To(Equal(fixtures.CredentialClientID))
		Expect(secret).To(Equal(clientSecret))
		form, err := url.ParseQuery(requests[index].Body)
		Expect(err).NotTo(HaveOccurred())
		Expect(form.Get("grant_type")).To(Equal(grantType))
	}

	connect := func(clientSecret string) {
		index := len(journey.Upstream.GetTokenRequests())
		response, err := journey.Complete(serviceID)
		Expect(err).NotTo(HaveOccurred())
		DeferCleanup(response.Body.Close)
		Expect(response.StatusCode).To(Equal(http.StatusFound))
		location, err := url.Parse(response.Header.Get("Location"))
		Expect(err).NotTo(HaveOccurred())
		Expect(location.Path).To(Equal("/done"))
		Expect(location.Query().Get("success")).To(Equal("true"), "%s", location)
		Expect(location.Query().Get("service_id")).To(Equal(serviceID.String()))
		expectTokenRequest(index, "authorization_code", clientSecret)
	}

	refresh := func(clientSecret string) {
		index := len(journey.Upstream.GetTokenRequests())
		response, err := journey.Refresh(serviceID)
		Expect(err).NotTo(HaveOccurred())
		body, err := helpers.CredentialResponseObject(response)
		Expect(err).NotTo(HaveOccurred())
		Expect(response.StatusCode).To(Equal(http.StatusOK), "%v", body)
		Expect(body).To(HaveKey("data"))
		expectTokenRequest(index, "refresh_token", clientSecret)
	}

	Context("for a stored static confidential service", func() {
		// US1-S1 from adrs/20261202-083036-service-put-keeps-stored-client-secret.md
		It("keeps the stored secret when a GET-derived PUT changes only the icon", func() {
			body, _ := readService()
			Expect(body).NotTo(HaveKey("client_secret"))
			delete(body, "protected_resources")
			body["icon_svg"] = icon
			Expect(put(body, http.StatusOK)).To(HaveKeyWithValue("icon_svg", icon))
			connect(fixtures.CredentialClientSecret)
		})

		// US1-S2 from adrs/20261202-083036-service-put-keeps-stored-client-secret.md
		It("keeps the stored secret when a PUT adds a scope", func() {
			connect(fixtures.CredentialClientSecret)
			scopes := replacement["scopes"].([]map[string]any)
			replacement["scopes"] = append(scopes, map[string]any{"scope_value": "files.read", "description": "Read files"})
			replacement["discovery"] = map[string]any{"enable_discovery": true, "metadata_url": journey.Upstream.URL() + "/.well-known/openid-configuration"}
			replacement["endpoints"].(map[string]any)["token_endpoint"] = journey.Upstream.URL() + "/other/token"
			Expect(put(replacement, http.StatusOK)["scopes"]).To(ContainElement(HaveKeyWithValue("scope_value", "files.read")))
			refresh(fixtures.CredentialClientSecret)
		})

		// US1-S3 from adrs/20261202-083036-service-put-keeps-stored-client-secret.md
		It("uses the replacement secret on the next token request after rotation", func() {
			connect(fixtures.CredentialClientSecret)
			_, etag := readService()
			response, err := journey.WriteCredential(serviceID.String(), etag, map[string]any{
				"credential_source": "stored", "client_id": fixtures.CredentialClientID, "client_secret": fixtures.RotatedCredentialSecret,
			})
			Expect(err).NotTo(HaveOccurred())
			Expect(response.StatusCode).To(Equal(http.StatusOK), "%s", response.Body)
			refresh(fixtures.RotatedCredentialSecret)
		})

		expectChangeRefused := func(message string) {
			before, originalETag := readService()
			Expect(put(replacement, http.StatusConflict)["message"]).To(ContainSubstring(message))
			after, updatedETag := readService()
			Expect(after).To(Equal(before))
			Expect(updatedETag).To(Equal(originalETag))
		}

		// US2-S1 from adrs/20261202-083036-service-put-keeps-stored-client-secret.md
		It("refuses a token endpoint change in a configuration write", func() {
			upstream := journey.Upstream.URL()
			metadata := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
				w.Header().Set("Content-Type", "application/json")
				_ = json.NewEncoder(w).Encode(map[string]string{
					"issuer":                 upstream,
					"authorization_endpoint": upstream + "/authorize",
					"token_endpoint":         upstream + "/other/token",
				})
			}))
			DeferCleanup(metadata.Close)
			replacement["discovery"] = map[string]any{"enable_discovery": true, "metadata_url": metadata.URL}
			expectChangeRefused(destinationRefusal)
		})

		// US2-S2 from adrs/20261202-083036-service-put-keeps-stored-client-secret.md
		It("refuses a client ID change in a configuration write", func() {
			replacement["credential"] = map[string]any{"client_id": fixtures.AlternateCredentialClientID}
			expectChangeRefused(credentialEchoRefusal)
		})

		// US2-S3 from adrs/20261202-083036-service-put-keeps-stored-client-secret.md
		It("refuses an issuer change in a configuration write", func() {
			replacement["issuer_uri"] = journey.Upstream.URL() + "/other"
			expectChangeRefused(destinationRefusal)
		})
	})
})

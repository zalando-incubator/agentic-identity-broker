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
		delete(replacement, "client_secret")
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
			Expect(body).To(HaveKeyWithValue("client_secret", "REDACTED"))
			for _, field := range []string{"id", "created_at", "updated_at", "client_registration", "credential_source", "discovery_status", "protected_resources", "client_secret"} {
				delete(body, field)
			}
			discovery := body["discovery"].(map[string]any)
			delete(discovery, "client_method")
			delete(discovery, "authorization_param_resource_strategy")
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
			replacement["client_secret"] = fixtures.RotatedCredentialSecret
			put(replacement, http.StatusOK)
			refresh(fixtures.RotatedCredentialSecret)
		})

		expectGuardedChangeRejected := func() {
			before, originalETag := readService()
			body := put(replacement, http.StatusBadRequest)
			Expect(body).To(HaveKeyWithValue("error", "validation failed"))
			Expect(body).To(HaveKeyWithValue("message", "client_secret is required when client_id, issuer_uri, or token_endpoint changes"))
			after, updatedETag := readService()
			Expect(after).To(Equal(before))
			Expect(updatedETag).To(Equal(originalETag))
		}

		// US2-S1 from adrs/20261202-083036-service-put-keeps-stored-client-secret.md
		It("rejects a token endpoint change with an omitted secret", func() {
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
			expectGuardedChangeRejected()
		})

		// US2-S2 from adrs/20261202-083036-service-put-keeps-stored-client-secret.md
		It("rejects a client ID change with an omitted secret", func() {
			replacement["client_id"] = fixtures.AlternateCredentialClientID
			expectGuardedChangeRejected()
		})

		// US2-S3 from adrs/20261202-083036-service-put-keeps-stored-client-secret.md
		It("rejects an issuer change with an omitted secret", func() {
			replacement["issuer_uri"] = journey.Upstream.URL() + "/other"
			expectGuardedChangeRejected()
		})
	})
})

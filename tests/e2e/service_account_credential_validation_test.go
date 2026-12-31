package e2e_test

import (
	"crypto/elliptic"
	"maps"
	"net/http"

	. "github.com/onsi/ginkgo/v2"
	. "github.com/onsi/gomega"

	"github.com/agentic-identity-broker/agentic-identity-broker/tests/e2e/fixtures"
	"github.com/agentic-identity-broker/agentic-identity-broker/tests/e2e/helpers"
)

var _ = Describe("Service-account token requests", func() {
	Describe("User Story 4: unusable credentials are refused on the write", func() {
		const (
			keyMessage       = "credential.private_key_pem must be an RSA key of at least 2048 bits or an EC P-256 key"
			pemMessage       = "credential.private_key_pem must be one unencrypted PEM private key"
			googleMessage    = "credential.service_account_json must be a Google service-account key with type service_account and non-empty client_email, private_key, token_uri and client_id"
			googleKeyMessage = "credential.service_account_json private_key must be an RSA key of at least 2048 bits"
			urlMessage       = "credential.token_endpoint must be an HTTPS URL without user information or fragment"
			billingFormats   = "credential.format must be client_secret or private_key_jwt for kind client_credentials"
			jwtBearerFormats = "credential.format must be signed_jwt, private_key or google_service_account_json for kind jwt_bearer"
		)
		var broker *tokenRequestBroker

		BeforeEach(func() {
			broker = newTokenRequestBroker()
			broker.SeedJourneys()
		})

		AfterEach(func() { broker.ExpectNoSecrets() })

		// expectRefused submits the credential on a create and on an update and asserts that both are
		// refused with the constant message and change nothing.
		expectRefused := func(variant, kind string, credential map[string]any, message string, secrets ...string) {
			GinkgoHelper()
			By(variant)
			broker.Keep(secrets...)
			serviceID, accountID, scopes := broker.Journey.DirectoryID, broker.Journey.DirectoryAccountID, []string{"directory:read"}
			if kind == "client_credentials" {
				serviceID, accountID, scopes = broker.Journey.BillingID, broker.Journey.BillingAccountID, []string{"invoices:read", "invoices:write"}
			}
			before := broker.Account(serviceID, accountID)
			created := broker.AdminCall(http.MethodPost, helpers.ServiceAccountsPath(serviceID.String()),
				fixtures.ServiceAccountBody("refused-account", kind, scopes, credential), http.StatusBadRequest)
			updated := broker.AdminCall(http.MethodPut, broker.AccountPath(serviceID, accountID),
				map[string]any{"scopes": scopes, "credential": credential}, http.StatusBadRequest)
			for _, response := range []helpers.CapturedResponse{created, updated} {
				envelope, err := response.Error()
				Expect(err).NotTo(HaveOccurred())
				Expect(envelope).To(Equal(helpers.ServiceAccountError{Error: "validation failed", Message: message}))
				if len(secrets) > 0 {
					for _, fragment := range secretFragments(secrets) {
						Expect(response.Text()).NotTo(ContainSubstring(fragment))
					}
				}
			}
			Expect(broker.Account(serviceID, accountID)).To(Equal(before), "the stored account is unchanged")
			accounts, err := broker.AdminCall(http.MethodGet, helpers.ServiceAccountsPath(serviceID.String()), nil, http.StatusOK).ServiceAccounts()
			Expect(err).NotTo(HaveOccurred())
			Expect(accounts).To(HaveLen(1), "nothing is stored")
		}

		without := func(credential map[string]any, member string) map[string]any {
			copied := maps.Clone(credential)
			delete(copied, member)
			return copied
		}
		with := func(credential map[string]any, member string, value any) map[string]any {
			copied := maps.Clone(credential)
			copied[member] = value
			return copied
		}

		Context("when an administrator submits an unusable private key", func() {
			// Scenario 4.1 from specs/20261223-194058-signed-assertions-client-credentials/spec.md
			It("refuses weak, foreign-curve, encrypted and malformed keys without storing or logging them", func() {
				weak := fixtures.NewRSAServiceAccountKey("weak", 1024)
				foreign := fixtures.NewECServiceAccountKey("p384", elliptic.P384())
				strong := fixtures.NewRSAServiceAccountKey("strong", 2048)
				valid := fixtures.PrivateKeyCredential(strong, broker.Provider.URL("directory"))
				broker.Keep(strong.PEM)
				for _, variant := range []struct{ name, pem, message string }{
					{"RSA 1024", weak.PEM, keyMessage},
					{"EC P-384", foreign.PEM, keyMessage},
					{"encrypted PEM", strong.EncryptedPEM(), pemMessage},
					{"certificate", strong.CertificatePEM(), pemMessage},
					{"two keys", strong.PEM + weak.PEM, pemMessage},
					{"no key", "SYNTHETIC text that is no private key", pemMessage},
				} {
					expectRefused(variant.name, "jwt_bearer", with(valid, "private_key_pem", variant.pem), variant.message, variant.pem)
				}
			})
		})

		Context("when an administrator submits an incomplete or inconsistent private_key credential", func() {
			// Scenario 4.2 from specs/20261223-194058-signed-assertions-client-credentials/spec.md
			It("refuses an algorithm that does not fit the key, a missing member and an unacceptable token endpoint", func() {
				valid := fixtures.PrivateKeyCredential(broker.Journey.DirectoryKey, broker.Provider.URL("directory"))
				expectRefused("algorithm of another key type", "jwt_bearer", with(valid, "algorithm", "RS256"),
					"credential.algorithm must match the key: RS256 for an RSA key, ES256 for an EC P-256 key")
				expectRefused("unknown algorithm", "jwt_bearer", with(valid, "algorithm", "none"), "credential.algorithm must be RS256 or ES256")
				for _, member := range []string{"issuer", "subject", "audience", "token_endpoint", "key_id"} {
					expectRefused("without "+member, "jwt_bearer", without(valid, member), "credential."+member+" is required")
				}
				for name, endpoint := range map[string]string{
					"plain HTTP": "http://idp.example.com/token", "user information": "https://user:pass@idp.example.com/token",
					"fragment": "https://idp.example.com/token#part", "no host": "https:///token", "no URL": "token",
				} {
					expectRefused("token endpoint with "+name, "jwt_bearer", with(valid, "token_endpoint", endpoint), urlMessage)
				}
			})
		})

		Context("when an administrator submits an unusable Google key file", func() {
			// Scenario 4.3 from specs/20261223-194058-signed-assertions-client-credentials/spec.md
			It("refuses a Google key file that fails a spec 018 check, lacks private_key_id or holds a weak key", func() {
				endpoint, key := broker.Provider.URL("google"), broker.Journey.GoogleKey
				weak, elliptical := fixtures.NewRSAServiceAccountKey("weak", 1024), broker.Journey.DirectoryKey
				for _, variant := range []struct {
					name, file, message string
				}{
					{"another type", fixtures.GoogleKeyFile(key, endpoint, map[string]any{"type": "authorized_user"}), googleMessage},
					{"no client_email", fixtures.GoogleKeyFile(key, endpoint, map[string]any{"client_email": nil}), googleMessage},
					{"no private_key", fixtures.GoogleKeyFile(key, endpoint, map[string]any{"private_key": nil}), googleMessage},
					{"no token_uri", fixtures.GoogleKeyFile(key, endpoint, map[string]any{"token_uri": nil}), googleMessage},
					{"no client_id", fixtures.GoogleKeyFile(key, endpoint, map[string]any{"client_id": nil}), googleMessage},
					{"no JSON", "SYNTHETIC text that is no key file", googleMessage},
					{"no private_key_id", fixtures.GoogleKeyFile(key, endpoint, map[string]any{"private_key_id": nil}), "credential.service_account_json must state a non-empty private_key_id"},
					{"RSA 1024", fixtures.GoogleKeyFile(weak, endpoint, nil), googleKeyMessage},
					{"EC key", fixtures.GoogleKeyFile(elliptical, endpoint, nil), googleKeyMessage},
					{"plain HTTP token_uri", fixtures.GoogleKeyFile(key, "http://oauth2.example.com/token", nil),
						"credential.service_account_json token_uri must be an HTTPS URL without user information or fragment"},
				} {
					expectRefused(variant.name, "jwt_bearer", fixtures.GoogleCredential(variant.file), variant.message, variant.file)
				}
			})
		})

		Context("when an administrator submits an incomplete client_credentials credential", func() {
			// Scenario 4.4 from specs/20261223-194058-signed-assertions-client-credentials/spec.md
			It("refuses a client_credentials credential without format, without its secret or key, or with a foreign member", func() {
				secret := fixtures.ClientSecretCredential(fixtures.BillingClientSecret)
				assertion := fixtures.PrivateKeyJWTCredential(broker.Journey.DirectoryKey)
				expectRefused("no format", "client_credentials", without(secret, "format"), billingFormats)
				expectRefused("no secret", "client_credentials", without(secret, "client_secret"), "credential.client_secret is required")
				expectRefused("no key", "client_credentials", without(assertion, "private_key_pem"), "credential.private_key_pem is required")
				expectRefused("no key ID", "client_credentials", without(assertion, "key_id"), "credential.key_id is required")
				expectRefused("key ID beside a secret", "client_credentials", with(secret, "key_id", "2026-11"), "credential.key_id is not allowed for format client_secret")
				expectRefused("secret beside a key", "client_credentials", with(assertion, "client_secret", fixtures.BillingClientSecret),
					"credential.client_secret is not allowed for format private_key_jwt")
				expectRefused("unknown authentication method", "client_credentials", with(secret, "token_endpoint_auth_method", "none"),
					"credential.token_endpoint_auth_method must be client_secret_basic or client_secret_post")
			})
		})

		Context("when the credential does not belong to the account's kind", func() {
			// Scenario 4.5 from specs/20261223-194058-signed-assertions-client-credentials/spec.md
			It("refuses a credential of the other kind, a changed kind and a stored JWT with use assertion", func() {
				jwt := fixtures.ServiceAccountTokenT1()
				expectRefused("client secret on jwt_bearer", "jwt_bearer", fixtures.ClientSecretCredential(fixtures.BillingClientSecret), jwtBearerFormats)
				expectRefused("private key on client_credentials", "client_credentials",
					fixtures.PrivateKeyCredential(broker.Journey.DirectoryKey, broker.Provider.URL("directory")), billingFormats)
				expectRefused("stored JWT with use assertion", "jwt_bearer", map[string]any{"format": "signed_jwt", "use": "assertion", "jwt": jwt},
					"credential.use must be access_token", jwt)

				By("another kind on an update")
				before := broker.Account(broker.Journey.DirectoryID, broker.Journey.DirectoryAccountID)
				envelope, err := broker.AdminCall(http.MethodPut, broker.AccountPath(broker.Journey.DirectoryID, broker.Journey.DirectoryAccountID),
					map[string]any{"kind": "client_credentials", "scopes": []string{"directory:read"}}, http.StatusBadRequest).Error()
				Expect(err).NotTo(HaveOccurred())
				Expect(envelope.Message).To(Equal("kind cannot be changed"))
				Expect(broker.Account(broker.Journey.DirectoryID, broker.Journey.DirectoryAccountID)).To(Equal(before))
			})
		})

		Context("when an administrator replaces the key after an exchange", func() {
			// Scenario 4.6 from specs/20261223-194058-signed-assertions-client-credentials/spec.md
			It("signs with the new key after a rotation and never returns the token of the earlier key", func() {
				broker.Provider.Answer(func(request helpers.TokenRequest) helpers.TokenAnswer {
					return helpers.TokenSuccess("SYNTHETIC-token-of-key-"+request.Header["kid"].(string), nil)
				})
				self := broker.ClientCredentialsToken(broker.Journey.OnboardingBotID)
				first, firstBody := broker.Exchange(self, fixtures.DirectoryResource)
				broker.ExpectProviderToken(first, firstBody, "SYNTHETIC-token-of-key-"+fixtures.DirectoryKeyID, broker.Journey.OnboardingBotID)

				rotated := fixtures.NewECServiceAccountKey("2026-12", elliptic.P256())
				broker.Keep(rotated.PEM)
				broker.Provider.RemoveKey(fixtures.DirectoryKeyID)
				broker.RegisterKey(rotated)
				account := broker.UpdateAccount(broker.Journey.DirectoryID, broker.Journey.DirectoryAccountID, []string{"directory:read"},
					fixtures.PrivateKeyCredential(rotated, broker.Provider.URL("directory")))

				Expect(account.CredentialSummary.KeyID).To(Equal("2026-12"))
				Expect(account.CredentialSummary.Fingerprint).To(Equal(rotated.Fingerprint()))
				Expect(account.CredentialSummary.Fingerprint).NotTo(Equal(broker.Journey.DirectoryKey.Fingerprint()))
				for range 2 {
					response, body := broker.Exchange(self, fixtures.DirectoryResource)
					broker.ExpectProviderToken(response, body, "SYNTHETIC-token-of-key-2026-12", broker.Journey.OnboardingBotID)
				}
				requests := broker.Provider.Requests()
				Expect(requests).To(HaveLen(2))
				Expect(requests[1].VerifyError).NotTo(HaveOccurred(), "the assertion verifies with the new public key")
				Expect(requests[1].Header).To(HaveKeyWithValue("kid", "2026-12"))
			})
		})
	})
})

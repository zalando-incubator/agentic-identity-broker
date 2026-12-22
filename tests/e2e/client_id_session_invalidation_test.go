package e2e_test

import (
	"context"
	"encoding/json"
	"net/http"
	"net/url"
	"os"
	"time"

	. "github.com/onsi/ginkgo/v2"
	. "github.com/onsi/gomega"

	"github.com/agentic-identity-broker/agentic-identity-broker/internal/domain/id"
	storagedomain "github.com/agentic-identity-broker/agentic-identity-broker/internal/domain/storage"
	"github.com/agentic-identity-broker/agentic-identity-broker/tests/e2e/fixtures"
	"github.com/agentic-identity-broker/agentic-identity-broker/tests/e2e/helpers"
)

var _ = Describe("Client-ID session invalidation", Label("client-id-session-invalidation"), func() {
	var j *clientIDJourney

	BeforeEach(func() {
		j = newClientIDJourney()
	})

	Context("when an operator changes a service's client ID through the Admin API", Label("US1"), func() {
		Context("with a session of a stored service", func() {
			var serviceID id.ServiceID

			BeforeEach(func() {
				serviceID = startStoredSession(j, "acme-crm")
			})

			// Scenario US1.1 from specs/20261202-140239-client-id-session-invalidation/spec.md
			It("should refuse an unexpired access token after an Admin client-ID change and return the recovery error_uri", example("third-party-sessions.client-id.changed"), example("third-party-service-registration.client-id.change"), func() {
				j.expectReleased(j.Principal, serviceID, clientIDAccessToken)

				j.changeStoredClientID(serviceID, fixtures.AlternateCredentialClientID)
				adminLogs := j.Logs.Raw()
				j.Logs.Reset()
				mark := j.spanMark()
				tokenRequests := j.tokenRequestCount()

				j.expectRecovery(j.Principal, serviceID, "acme-crm")
				j.expectReauthenticationDiagnostic(serviceID)
				Expect(j.tokenRequestCount()).To(Equal(tokenRequests), "an invalidated session must not reach the provider")

				for _, sentinel := range credentialSentinels() {
					Expect(adminLogs).NotTo(ContainSubstring(sentinel))
				}
				Expect(j.signalLeaks(0, credentialSentinels())).To(BeEmpty())
				Expect(j.signalLeaks(mark, identitySentinels(fixtures.CredentialClientID, fixtures.AlternateCredentialClientID))).To(BeEmpty())
			})

			// Scenario US1.2 from specs/20261202-140239-client-id-session-invalidation/spec.md
			It("should send no refresh request for an expired session after an Admin client-ID change", example("third-party-sessions.client-id.no-refresh"), func() {
				j.expireAccessToken(j.Principal, serviceID)
				j.changeStoredClientID(serviceID, fixtures.AlternateCredentialClientID)
				tokenRequests := j.tokenRequestCount()

				j.expectRecovery(j.Principal, serviceID, "acme-crm")
				j.expectReauthenticationDiagnostic(serviceID)

				response, err := j.Refresh(serviceID)
				Expect(err).NotTo(HaveOccurred())
				body, err := helpers.CredentialResponseObject(response)
				Expect(err).NotTo(HaveOccurred())
				Expect(response.StatusCode).To(Equal(http.StatusConflict), "forced refresh response: %v", body)
				Expect(body).To(HaveKeyWithValue("error", "refresh_unavailable"))

				Expect(j.Upstream.GetTokenRequestsForGrant("refresh_token")).To(BeEmpty())
				Expect(j.tokenRequestCount()).To(Equal(tokenRequests), "no provider request may use the stored refresh token")
			})

			// Scenario US1.5 from specs/20261202-140239-client-id-session-invalidation/spec.md
			It("should keep sessions usable after secret rotation, metadata changes, or a repeated client ID", example("third-party-service-registration.client-id.same-client-id"), func() {
				tokenRequests := j.tokenRequestCount()
				resources := j.requests[serviceID]["protected_resources"].([]string)

				changes := []struct {
					name    string
					changes map[string]any
				}{
					{"secret rotation", map[string]any{"client_secret": fixtures.RotatedCredentialSecret}},
					{"icon", map[string]any{"icon_svg": clientIDValidIconSVG}},
					{"scopes", map[string]any{"scopes": []map[string]any{
						{"scope_value": "profile", "description": "Synthetic profile"},
						{"scope_value": "email", "description": "Synthetic email"},
					}}},
					{"metadata", map[string]any{"metadata": map[string]any{
						"labels": map[string]string{"team": "crm"}, "annotations": map[string]string{"note": "rotated"},
					}}},
					{"display name", map[string]any{"display_name": "Acme CRM renamed"}},
					{"repeated client ID", map[string]any{"client_id": fixtures.CredentialClientID, "client_secret": fixtures.RotatedCredentialSecret}},
				}
				for _, change := range changes {
					By("applying a " + change.name + " change")
					Expect(j.mustReplace(serviceID, change.changes)).To(HaveKeyWithValue("client_id", fixtures.CredentialClientID))
					j.expectReleased(j.Principal, serviceID, clientIDAccessToken)
				}

				By("replacing the protected resources with the current service ETag")
				_, etag := j.readService(serviceID)
				status, body := j.replace(serviceID, map[string]any{"protected_resources": append(resources, j.Upstream.URL()+"/resource/acme-crm-extra")}, map[string]string{"If-Match": etag})
				Expect(status).To(Equal(http.StatusOK), "protected-resource replacement response: %v", body)
				j.expectReleased(j.Principal, serviceID, clientIDAccessToken)

				Expect(j.tokenRequestCount()).To(Equal(tokenRequests))
				summary, _ := j.sessionSummary(j.Principal, serviceID)
				Expect(summary).To(HaveKeyWithValue("requires_reauthentication", false))
			})

			// Scenario US1.6 from specs/20261202-140239-client-id-session-invalidation/spec.md
			It("should keep sessions usable when a client-ID update fails validation or loses a version conflict", example("third-party-service-registration.client-id.failed-update"), func() {
				resources := j.requests[serviceID]["protected_resources"].([]string)

				By("rejecting a client-ID change with an invalid icon")
				status, body := j.replace(serviceID, map[string]any{
					"client_id": fixtures.AlternateCredentialClientID, "client_secret": fixtures.RotatedCredentialSecret, "icon_svg": "/images/service.svg",
				}, nil)
				Expect(status).To(Equal(http.StatusBadRequest), "invalid replacement response: %v", body)
				j.expectReleased(j.Principal, serviceID, clientIDAccessToken)

				By("rejecting a client-ID change that carries a stale ETag")
				_, staleETag := j.readService(serviceID)
				j.mustReplace(serviceID, map[string]any{"display_name": "Acme CRM concurrent edit"})
				status, body = j.replace(serviceID, map[string]any{
					"client_id": fixtures.AlternateCredentialClientID, "client_secret": fixtures.RotatedCredentialSecret, "protected_resources": resources,
				}, map[string]string{"If-Match": staleETag})
				Expect(status).To(BeElementOf(http.StatusConflict, http.StatusPreconditionFailed), "stale replacement response: %v", body)

				stored, _ := j.readService(serviceID)
				Expect(stored).To(HaveKeyWithValue("client_id", fixtures.CredentialClientID))
				j.expectReleased(j.Principal, serviceID, clientIDAccessToken)
				summary, _ := j.sessionSummary(j.Principal, serviceID)
				Expect(summary).To(HaveKeyWithValue("requires_reauthentication", false))
			})

			// Scenario US1.8 from specs/20261202-140239-client-id-session-invalidation/spec.md
			It("should keep a session invalidated after the client ID changes back", example("third-party-sessions.client-id.revert"), func() {
				j.changeStoredClientID(serviceID, fixtures.AlternateCredentialClientID)
				j.expectRecovery(j.Principal, serviceID, "acme-crm")

				j.changeStoredClientID(serviceID, fixtures.CredentialClientID)
				tokenRequests := j.tokenRequestCount()

				j.expectRecovery(j.Principal, serviceID, "acme-crm")
				j.expectReauthenticationDiagnostic(serviceID)
				Expect(j.tokenRequestCount()).To(Equal(tokenRequests))
				summary, _ := j.sessionSummary(j.Principal, serviceID)
				Expect(summary).To(HaveKeyWithValue("requires_reauthentication", true))
				Expect(summary).To(HaveKeyWithValue("is_expired", true))
			})
		})

		Context("with sessions of public, Google-flavor, and static services", func() {
			var public, google, static id.ServiceID

			BeforeEach(func() {
				j.start(nil, fixtures.CIMDEndUserPublicURL)
				public = j.register("public-crm", "stored", map[string]any{
					"oauth2_flavor": "standard", "client_registration": "static", "token_endpoint_auth_method": "none",
					"client_id": "public-client-A", "client_secret": nil,
				})
				google = j.register("google-workspace", "", map[string]any{
					"oauth2_flavor": "google", "client_secret": googleServiceAccountJSON("google-client-A", j.Upstream.URL()+"/oauth/token"),
					"client_id": nil, "issuer_uri": nil, "endpoints": nil,
				})
				static = j.register("static-to-cimd", "stored", map[string]any{
					"oauth2_flavor": "standard", "client_registration": "static", "token_endpoint_auth_method": "none",
					"client_id": "static-client-A", "client_secret": nil,
				})
				j.authorizeAgent([]string{j.Principal}, public, google, static)
				Expect(j.connect(j.Principal, public)).To(Equal("public-client-A"))
				Expect(j.connect(j.Principal, google)).To(Equal("google-client-A"))
				Expect(j.connect(j.Principal, static)).To(Equal("static-client-A"))
			})

			// Scenario US1.3 from specs/20261202-140239-client-id-session-invalidation/spec.md
			It("should invalidate sessions of public, Google-flavor, and static-to-CIMD services on an effective client-ID change", example("third-party-service-registration.client-id.every-kind"), example("broker-credentials-at-third-party-services.switch.registration-sessions"), func() {
				for _, serviceID := range []id.ServiceID{public, google, static} {
					j.expectReleased(j.Principal, serviceID, clientIDAccessToken)
				}

				Expect(j.mustReplace(public, map[string]any{"client_id": "public-client-B"})).To(HaveKeyWithValue("client_id", "public-client-B"))
				j.expectRecovery(j.Principal, public, "public-crm")

				Expect(j.mustReplace(google, map[string]any{
					"client_secret": googleServiceAccountJSON("google-client-B", j.Upstream.URL()+"/oauth/token"),
				})).To(HaveKeyWithValue("client_id", "google-client-B"))
				j.expectRecovery(j.Principal, google, "google-workspace")

				cimd := j.mustReplace(static, map[string]any{"client_registration": "cimd", "client_id": nil})
				Expect(cimd).To(HaveKeyWithValue("client_registration", "cimd"))
				Expect(cimd).To(HaveKeyWithValue("client_id", fixtures.CIMDEndUserPublicURL+"/.well-known/oauth-client/"+static.String()))
				j.expectRecovery(j.Principal, static, "static-to-cimd")
				j.expectReauthenticationDiagnostic(static)
			})
		})

		Context("with a session without a recorded client ID", func() {
			var serviceID id.ServiceID

			BeforeEach(func() {
				serviceID = startStoredSession(j, "legacy-crm")
				j.forgetEstablishedClientID(j.Principal, serviceID)
			})

			// Scenario US1.4 from specs/20261202-140239-client-id-session-invalidation/spec.md
			It("should invalidate a session without a recorded client ID when the client ID changes", example("third-party-service-registration.client-id.unrecorded"), func() {
				j.expectReleased(j.Principal, serviceID, clientIDAccessToken)

				j.changeStoredClientID(serviceID, fixtures.AlternateCredentialClientID)

				j.expectRecovery(j.Principal, serviceID, "legacy-crm")
				j.expectReauthenticationDiagnostic(serviceID)
			})
		})

		Context("with sessions established with the previous and the new client ID", func() {
			var setup mixedClientSessions

			BeforeEach(func() {
				setup = startMixedClientSessions(j)
			})

			// Scenario US1.7 from specs/20261202-140239-client-id-session-invalidation/spec.md
			It("should invalidate only sessions not established with the new client ID", example("broker-credentials-at-third-party-services.files.switch-to-stored-sessions"), func() {
				body := j.mustReplace(setup.serviceID, map[string]any{
					"credential_source": "stored",
					"client_id":         fixtures.AlternateCredentialClientID,
					"client_secret":     fixtures.RotatedCredentialSecret,
				})
				Expect(body).To(HaveKeyWithValue("credential_source", "stored"))
				Expect(body).To(HaveKeyWithValue("client_id", fixtures.AlternateCredentialClientID))

				for _, principal := range setup.previous {
					j.expectRecovery(principal, setup.serviceID, setup.identifier)
				}
				j.expectReleased(setup.current, setup.serviceID, clientIDAccessToken)
				summary, _ := j.sessionSummary(setup.current, setup.serviceID)
				Expect(summary).To(HaveKeyWithValue("requires_reauthentication", false))
			})
		})
	})

	Context("when the client ID in a mounted credential file changes", Label("US2"), func() {
		var (
			serviceID id.ServiceID
			binding   map[string]string
		)

		BeforeEach(func() {
			serviceID, binding = startFilesystemSession(j, "file-crm")
		})

		// Scenario US2.1 from specs/20261202-140239-client-id-session-invalidation/spec.md
		It("should detect a changed client-ID file before releasing a stored token", example("broker-credentials-at-third-party-services.files.client-id.detected"), func() {
			j.expectReleased(j.Principal, serviceID, clientIDAccessToken)

			Expect(helpers.PublishCredentialPair(binding, fixtures.AlternateCredentialClientID, fixtures.RotatedCredentialSecret)).To(Succeed())
			j.Logs.Reset()
			mark := j.spanMark()
			tokenRequests := j.tokenRequestCount()

			body := j.expectRecovery(j.Principal, serviceID, "file-crm")
			j.expectReauthenticationDiagnostic(serviceID)
			j.expectCredentialSourceEvent(serviceID, "token_release", "identity_mismatch")
			Expect(j.tokenRequestCount()).To(Equal(tokenRequests))

			fileSentinels := credentialSentinels(binding["client_id_file"], binding["client_secret_file"], j.Directory)
			encoded, err := json.Marshal(body)
			Expect(err).NotTo(HaveOccurred())
			for _, sentinel := range append(fileSentinels, identitySentinels(fixtures.CredentialClientID, fixtures.AlternateCredentialClientID)...) {
				Expect(string(encoded)).NotTo(ContainSubstring(sentinel))
			}
			Expect(j.signalLeaks(0, fileSentinels)).To(BeEmpty())
			Expect(j.signalLeaks(mark, identitySentinels(fixtures.CredentialClientID, fixtures.AlternateCredentialClientID))).To(BeEmpty())
			Expect(j.session(j.Principal, serviceID)).NotTo(BeNil(), "detection keeps the session for the session list and recovery")
		})

		// Scenario US2.2 from specs/20261202-140239-client-id-session-invalidation/spec.md
		It("should report a file-detected invalidation as requiring reauthentication", example("broker-credentials-at-third-party-services.files.client-id.recorded"), func() {
			Expect(helpers.PublishCredentialPair(binding, fixtures.AlternateCredentialClientID, fixtures.RotatedCredentialSecret)).To(Succeed())
			j.expectRecovery(j.Principal, serviceID, "file-crm")

			Expect(helpers.PublishCredentialPair(binding, fixtures.CredentialClientID, fixtures.CredentialClientSecret)).To(Succeed())
			summary, raw := j.sessionSummary(j.Principal, serviceID)
			Expect(summary).To(HaveKeyWithValue("requires_reauthentication", true))
			Expect(summary).To(HaveKeyWithValue("is_expired", true))
			Expect(summary).To(HaveKeyWithValue("access_token_expired", false))
			for _, sentinel := range identitySentinels(fixtures.CredentialClientID, fixtures.AlternateCredentialClientID) {
				Expect(raw).NotTo(ContainSubstring(sentinel))
			}
			j.expectRecovery(j.Principal, serviceID, "file-crm")
		})

		// Scenario US2.3 from specs/20261202-140239-client-id-session-invalidation/spec.md
		It("should release no token and keep the session when the client-ID file is unreadable", example("broker-credentials-at-third-party-services.files.client-id.unreadable"), func() {
			before := j.session(j.Principal, serviceID)
			Expect(before).NotTo(BeNil())

			Expect(os.Remove(binding["client_id_file"])).To(Succeed())
			j.Logs.Reset()
			mark := j.spanMark()
			tokenRequests := j.tokenRequestCount()

			status, body := j.exchange(j.Principal, serviceID)
			Expect(status).To(Equal(http.StatusInternalServerError), "token exchange response: %v", body)
			Expect(body).To(HaveKeyWithValue("error", "server_error"))
			Expect(body).NotTo(HaveKey("error_uri"))
			Expect(body).NotTo(HaveKey("access_token"))
			Expect(j.tokenRequestCount()).To(Equal(tokenRequests))
			j.expectCredentialSourceEvent(serviceID, "token_release", "not_found")
			records, err := j.Logs.Records()
			Expect(err).NotTo(HaveOccurred())
			Expect(records).To(ContainElement(SatisfyAll(
				HaveKeyWithValue("token_exchange.failure_detail", "credential_source_unavailable"),
				HaveKeyWithValue("token_exchange.outcome", "infrastructure_error"),
			)))

			after := j.session(j.Principal, serviceID)
			Expect(after).NotTo(BeNil())
			Expect(after.ID).To(Equal(before.ID))
			Expect(after.UpstreamClientID).To(Equal(before.UpstreamClientID))
			Expect(after.UpdatedAt).To(BeTemporally("==", before.UpdatedAt))
			summary, _ := j.sessionSummary(j.Principal, serviceID)
			Expect(summary).To(HaveKeyWithValue("requires_reauthentication", false))

			fileSentinels := credentialSentinels(binding["client_id_file"], binding["client_secret_file"], j.Directory, "no such file or directory")
			encoded, err := json.Marshal(body)
			Expect(err).NotTo(HaveOccurred())
			for _, sentinel := range append(fileSentinels, identitySentinels(fixtures.CredentialClientID)...) {
				Expect(string(encoded)).NotTo(ContainSubstring(sentinel))
			}
			Expect(j.signalLeaks(0, fileSentinels)).To(BeEmpty())
			Expect(j.signalLeaks(mark, identitySentinels(fixtures.CredentialClientID))).To(BeEmpty())
		})

		// Scenario US2.4 from specs/20261202-140239-client-id-session-invalidation/spec.md
		It("should release the stored token and refresh with the new secret after a same-identity rotation", example("broker-credentials-at-third-party-services.files.client-id.same-identity"), func() {
			Expect(helpers.PublishCredentialPair(binding, fixtures.CredentialClientID, fixtures.RotatedCredentialSecret)).To(Succeed())

			j.expectReleased(j.Principal, serviceID, clientIDAccessToken)

			j.expireAccessToken(j.Principal, serviceID)
			j.Upstream.WithAccessToken(clientIDRenewedAccessToken)
			refreshes := len(j.Upstream.GetTokenRequestsForGrant("refresh_token"))
			j.expectReleased(j.Principal, serviceID, clientIDRenewedAccessToken)
			requests := j.Upstream.GetTokenRequestsForGrant("refresh_token")
			Expect(requests).To(HaveLen(refreshes + 1))
			clientID, clientSecret, err := helpers.CredentialTokenRequest(requests[len(requests)-1])
			Expect(err).NotTo(HaveOccurred())
			Expect(clientID).To(Equal(fixtures.CredentialClientID))
			Expect(clientSecret).To(Equal(fixtures.RotatedCredentialSecret))
		})

		// Scenario US2.5 from specs/20261202-140239-client-id-session-invalidation/spec.md
		It("should invalidate a filesystem session without a recorded client ID at first use", example("broker-credentials-at-third-party-services.files.client-id.unrecorded"), func() {
			j.forgetEstablishedClientID(j.Principal, serviceID)
			j.Logs.Reset()
			tokenRequests := j.tokenRequestCount()

			j.expectRecovery(j.Principal, serviceID, "file-crm")
			j.expectReauthenticationDiagnostic(serviceID)
			j.expectCredentialSourceEvent(serviceID, "token_release", "identity_missing")
			Expect(j.tokenRequestCount()).To(Equal(tokenRequests))
			summary, _ := j.sessionSummary(j.Principal, serviceID)
			Expect(summary).To(HaveKeyWithValue("requires_reauthentication", true))
		})
	})

	Context("when an operator runs the session sweep", Label("edge-cases"), func() {
		var (
			fileService, storedService id.ServiceID
			binding                    map[string]string
		)

		BeforeEach(func() {
			fileService, binding = startFilesystemSession(j, "file-crm")
			storedService = j.register("acme-crm", "stored", nil)
			Expect(j.connect(j.Principal, storedService)).To(Equal(fixtures.CredentialClientID))
		})

		// Edge case "Background refresh and sweep" and API-002 from
		// specs/20261202-140239-client-id-session-invalidation/spec.md (FR-008)
		It("should skip Admin-invalidated sessions, count a first file detection as failed, and refresh current sessions", example("third-party-sessions.sweep.client-id-invalidated"), func() {
			j.changeStoredClientID(storedService, fixtures.AlternateCredentialClientID)
			Expect(j.connect(clientIDThirdPrincipal, storedService)).To(Equal(fixtures.AlternateCredentialClientID))
			Expect(helpers.PublishCredentialPair(binding, fixtures.AlternateCredentialClientID, fixtures.RotatedCredentialSecret)).To(Succeed())
			due := time.Now().Add(time.Minute)
			for _, session := range []struct {
				principal string
				serviceID id.ServiceID
			}{{j.Principal, fileService}, {j.Principal, storedService}, {clientIDThirdPrincipal, storedService}} {
				j.rewriteSession(session.principal, session.serviceID, func(stored *storagedomain.UserSession) { stored.AccessTokenExpiresAt = &due })
			}
			tokenRequests := j.tokenRequestCount()

			By("previewing the sweep without a provider request, a file read effect, or a write")
			preview := j.sweep(`{"lookahead_duration":"PT10M","dry_run":true}`)
			Expect(preview.DryRun).To(BeTrue())
			Expect(preview.TotalEvaluated).To(Equal(2), "the Admin-invalidated session is not selected")
			Expect(j.tokenRequestCount()).To(Equal(tokenRequests))
			Expect(j.session(j.Principal, fileService).ClientIDInvalidatedAt).To(BeNil(), "a dry run writes nothing")

			By("running the sweep")
			j.Logs.Reset()
			result := j.sweep(`{"lookahead_duration":"PT10M"}`)
			Expect(result).To(Equal(clientIDSweepSummary{Refreshed: 1, Failed: 1, TotalEvaluated: 2}))
			refreshes := j.Upstream.GetTokenRequests()[tokenRequests:]
			Expect(refreshes).To(HaveLen(1), "only the current session reaches the provider")
			clientID, _, err := helpers.CredentialTokenRequest(refreshes[0])
			Expect(err).NotTo(HaveOccurred())
			Expect(clientID).To(Equal(fixtures.AlternateCredentialClientID))
			Expect(j.session(j.Principal, fileService).ClientIDInvalidatedAt).NotTo(BeNil(), "a first file detection persists the invalidation")
			j.expectCredentialSourceEvent(fileService, "refresh", "identity_mismatch")
			Expect(j.session(j.Principal, storedService).ClientIDInvalidatedAt).To(BeNil(), "an Admin change is derived, not written")
			Expect(j.session(j.Principal, storedService).AccessTokenExpiresAt).To(HaveValue(BeTemporally("~", due, time.Second)), "the Admin-invalidated session is not refreshed")

			By("running the sweep again")
			next := j.sweep(`{"lookahead_duration":"PT10M"}`)
			Expect(next).To(Equal(clientIDSweepSummary{}), "both invalidated sessions are excluded, and the refreshed one is not due")
			Expect(j.Upstream.GetTokenRequests()).To(HaveLen(tokenRequests + 1))
		})
	})

	Context("when a user recovers from an invalidated session", Label("US3"), func() {
		Context("with a session of a stored service", func() {
			var serviceID id.ServiceID

			BeforeEach(func() {
				serviceID = startStoredSession(j, "acme-crm")
			})

			// Scenario US3.1 from specs/20261202-140239-client-id-session-invalidation/spec.md
			It("should replace an invalidated session through the recovery link with the new client ID", example("third-party-sessions.client-id.reconnect"), func() {
				j.changeStoredClientID(serviceID, fixtures.AlternateCredentialClientID)
				body := j.expectRecovery(j.Principal, serviceID, "acme-crm")

				recovery, err := url.Parse(body["error_uri"].(string))
				Expect(err).NotTo(HaveOccurred())
				j.Upstream.WithAccessToken(clientIDRenewedAccessToken)
				initiation, err := j.EndUser.AuthenticatedGET(recovery.RequestURI(), j.Principal)
				Expect(err).NotTo(HaveOccurred())
				Expect(j.completeAuthorization(j.Principal, initiation)).To(Equal(fixtures.AlternateCredentialClientID))
				codeExchange := j.Upstream.GetTokenRequestsForGrant("authorization_code")
				clientID, _, err := helpers.CredentialTokenRequest(codeExchange[len(codeExchange)-1])
				Expect(err).NotTo(HaveOccurred())
				Expect(clientID).To(Equal(fixtures.AlternateCredentialClientID))

				j.expectReleased(j.Principal, serviceID, clientIDRenewedAccessToken)
				summary, _ := j.sessionSummary(j.Principal, serviceID)
				Expect(summary).To(HaveKeyWithValue("requires_reauthentication", false))
			})

			// Scenario US3.5 from specs/20261202-140239-client-id-session-invalidation/spec.md
			It("should terminate an invalidated session", example("third-party-sessions.client-id.terminate"), func() {
				j.changeStoredClientID(serviceID, fixtures.AlternateCredentialClientID)
				summary, _ := j.sessionSummary(j.Principal, serviceID)
				Expect(summary).To(HaveKeyWithValue("requires_reauthentication", true))

				response, err := j.EndUser.DirectRequest(http.MethodDelete, "/api/third-party/"+serviceID.String()+"/session", j.Principal, nil, nil)
				Expect(err).NotTo(HaveOccurred())
				Expect(response.Body.Close()).To(Succeed())
				Expect(response.StatusCode).To(Equal(http.StatusOK))
				Expect(j.session(j.Principal, serviceID)).To(BeNil())
				status, body := j.exchange(j.Principal, serviceID)
				Expect(status).To(Equal(http.StatusBadRequest), "token exchange response: %v", body)
				Expect(body).To(HaveKeyWithValue("error", "invalid_grant"))
			})
		})

		Context("with a session of a filesystem service", func() {
			var (
				serviceID id.ServiceID
				binding   map[string]string
			)

			BeforeEach(func() {
				serviceID, binding = startFilesystemSession(j, "file-crm")
			})

			// Journey 2, reconnection after Step 3 (Journey 1 Steps 3–5), from
			// specs/20261202-140239-client-id-session-invalidation/spec.md (User Story 3, Scenario US3.1
			// for a filesystem service)
			It("should replace a file-invalidated session through the recovery link with the file's new client ID", example("broker-credentials-at-third-party-services.files.client-id.reconnect"), func() {
				j.expectReleased(j.Principal, serviceID, clientIDAccessToken)
				Expect(helpers.PublishCredentialPair(binding, fixtures.AlternateCredentialClientID, fixtures.RotatedCredentialSecret)).To(Succeed())
				body := j.expectRecovery(j.Principal, serviceID, "file-crm")
				Expect(j.session(j.Principal, serviceID).ClientIDInvalidatedAt).NotTo(BeNil())

				recovery, err := url.Parse(body["error_uri"].(string))
				Expect(err).NotTo(HaveOccurred())
				j.Upstream.WithAccessToken(clientIDRenewedAccessToken)
				initiation, err := j.EndUser.AuthenticatedGET(recovery.RequestURI(), j.Principal)
				Expect(err).NotTo(HaveOccurred())
				Expect(j.completeAuthorization(j.Principal, initiation)).To(Equal(fixtures.AlternateCredentialClientID))
				codeExchange := j.Upstream.GetTokenRequestsForGrant("authorization_code")
				clientID, secret, err := helpers.CredentialTokenRequest(codeExchange[len(codeExchange)-1])
				Expect(err).NotTo(HaveOccurred())
				Expect(clientID).To(Equal(fixtures.AlternateCredentialClientID))
				Expect(secret).To(Equal(fixtures.RotatedCredentialSecret))

				reconnected := j.session(j.Principal, serviceID)
				Expect(reconnected.ClientIDInvalidatedAt).To(BeNil(), "a reconnect clears the invalidation")
				Expect(reconnected.UpstreamClientID).To(HaveValue(Equal(id.ClientID(fixtures.AlternateCredentialClientID))))
				j.expectReleased(j.Principal, serviceID, clientIDRenewedAccessToken)
				summary, _ := j.sessionSummary(j.Principal, serviceID)
				Expect(summary).To(HaveKeyWithValue("requires_reauthentication", false))
			})
		})

		Context("with sessions of two services and one user grant", func() {
			var (
				changed, other id.ServiceID
				grantBefore    *storagedomain.UserGrant
			)

			BeforeEach(func() {
				j.start(nil, "")
				changed = j.register("acme-crm", "stored", nil)
				other = j.register("acme-wiki", "stored", nil)
				j.authorizeAgent([]string{j.Principal}, changed, other)
				Expect(j.connect(j.Principal, changed)).To(Equal(fixtures.CredentialClientID))
				Expect(j.connect(j.Principal, other)).To(Equal(fixtures.CredentialClientID))
				var err error
				grantBefore, err = j.Storage.UserGrantQueries().FindByPrincipalAndAgent(context.Background(), id.Principal(j.Principal), j.agent.ID)
				Expect(err).NotTo(HaveOccurred())
			})

			// Scenario US3.2 from specs/20261202-140239-client-id-session-invalidation/spec.md
			It("should keep other services' sessions and the user grant working", example("third-party-sessions.client-id.other-services"), func() {
				j.changeStoredClientID(changed, fixtures.AlternateCredentialClientID)

				j.expectRecovery(j.Principal, changed, "acme-crm")
				j.expectReleased(j.Principal, other, clientIDAccessToken)
				summary, _ := j.sessionSummary(j.Principal, other)
				Expect(summary).To(HaveKeyWithValue("requires_reauthentication", false))
				grantAfter, err := j.Storage.UserGrantQueries().FindByPrincipalAndAgent(context.Background(), id.Principal(j.Principal), j.agent.ID)
				Expect(err).NotTo(HaveOccurred())
				Expect(grantAfter.ID).To(Equal(grantBefore.ID))
				Expect(grantAfter.UpdatedAt).To(BeTemporally("==", grantBefore.UpdatedAt))
				Expect(grantAfter.GrantedPermissionSets).To(Equal(grantBefore.GrantedPermissionSets))
			})
		})

		Context("with an impersonation target whose service session is connected", func() {
			var target impersonationTarget

			BeforeEach(func() {
				target = startImpersonationTarget(j)
			})

			// Scenario US3.4 from specs/20261202-140239-client-id-session-invalidation/spec.md
			It("should deny impersonation with a session-unusable consent detail and list the service as not connected", example("third-party-sessions.client-id.impersonation"), func() {
				Expect(target.consentConnectionStatus(j)).To(Equal("connected"))

				j.changeStoredClientID(target.serviceID, fixtures.AlternateCredentialClientID)
				j.Logs.Reset()

				status, body := target.request(j)
				Expect(status).To(Equal(http.StatusBadRequest), "impersonation response: %v", body)
				Expect(body).To(HaveKeyWithValue("error", "invalid_grant"))
				Expect(body).To(HaveKeyWithValue("error_uri", j.Config.Server.EndUser.PublicURL+"/agents/"+target.agent.ID.String()))
				Expect(body).NotTo(HaveKey("access_token"))
				records, err := j.Logs.Records()
				Expect(err).NotTo(HaveOccurred())
				Expect(records).To(ContainElement(HaveKeyWithValue("token_exchange.failure_detail",
					BeElementOf("consent_included_session_unusable", "consent_mandatory_session_unusable"))))
				Expect(target.consentConnectionStatus(j)).To(Equal("not_connected"))
			})
		})
	})
})

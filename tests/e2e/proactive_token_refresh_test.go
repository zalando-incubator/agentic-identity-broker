package e2e_test

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"log/slog"
	"net/http"
	"net/url"
	"path/filepath"
	"strings"
	"time"

	extprocv3 "github.com/envoyproxy/go-control-plane/envoy/service/ext_proc/v3"
	. "github.com/onsi/ginkgo/v2"
	. "github.com/onsi/gomega"

	storageadapter "github.com/agentic-identity-broker/agentic-identity-broker/internal/adapters/storage"
	"github.com/agentic-identity-broker/agentic-identity-broker/internal/domain/id"
	storagedomain "github.com/agentic-identity-broker/agentic-identity-broker/internal/domain/storage"
	"github.com/agentic-identity-broker/agentic-identity-broker/internal/ports"
	"github.com/agentic-identity-broker/agentic-identity-broker/tests/e2e/bootstrap"
	extprochelpers "github.com/agentic-identity-broker/agentic-identity-broker/tests/e2e/extproc/helpers"
	"github.com/agentic-identity-broker/agentic-identity-broker/tests/e2e/fixtures"
	"github.com/agentic-identity-broker/agentic-identity-broker/tests/e2e/helpers"
)

type proactiveExchangeResult struct {
	response *http.Response
	err      error
}

func proactiveExchangeForm(upstream *helpers.MockUpstreamOAuth2Server, principal string, agent *storagedomain.Agent) url.Values {
	return proactiveExchangeFormForClient(upstream, principal, agent, "")
}

// startProactiveExtProc starts an ExtProc environment that exchanges tokens at the broker under test
// and connects to it. stop closes the connection and the environment.
func startProactiveExtProc(brokerURL, clientAssertion string, logger *slog.Logger) (client extprocv3.ExternalProcessorClient, stop func()) {
	policyPath, err := filepath.Abs("extproc/fixtures/policies/allow_all.rego")
	Expect(err).NotTo(HaveOccurred())
	environment, err := bootstrap.NewExtProcEnvironment(brokerURL, clientAssertion, policyPath, logger)
	Expect(err).NotTo(HaveOccurred())
	client, connection := extprochelpers.ConnectToExtProc(environment.Address)
	return client, func() {
		Expect(connection.Close()).To(Succeed())
		environment.Close()
	}
}

// proactiveExchangeFormForClient names the calling client in the subject token, so two clients of
// one user send different subject tokens and get separate ExtProc cache entries.
func proactiveExchangeFormForClient(upstream *helpers.MockUpstreamOAuth2Server, principal string, agent *storagedomain.Agent, clientName string) url.Values {
	now := time.Now()
	claims := map[string]interface{}{
		"sub": principal, "azp": agent.ID.String(), "iss": upstream.URL(),
		"aud": "token-exchange-broker", "exp": now.Add(time.Hour).Unix(), "iat": now.Unix(),
	}
	if clientName != "" {
		claims["test_client"] = clientName
	}
	subject, err := helpers.SignTestJWT(claims, upstream.GetPrivateKeyPEM())
	Expect(err).NotTo(HaveOccurred())
	assertion, err := helpers.SignTestJWT(map[string]interface{}{
		"sub": "test-gateway-client", "iss": upstream.URL(), "aud": "token-exchange-broker",
		"exp": now.Add(time.Hour).Unix(), "iat": now.Unix(),
	}, upstream.GetPrivateKeyPEM())
	Expect(err).NotTo(HaveOccurred())
	return url.Values{
		"grant_type":            {"urn:ietf:params:oauth:grant-type:token-exchange"},
		"subject_token":         {subject},
		"subject_token_type":    {"urn:ietf:params:oauth:token-type:access_token"},
		"client_assertion_type": {"urn:ietf:params:oauth:client-assertion-type:jwt-bearer"},
		"client_assertion":      {assertion},
		"resource":              {"https://api.github.com"},
	}
}

func proactiveExchange(server *bootstrap.TestServer, form url.Values) proactiveExchangeResult {
	response, err := server.PublicPOST("/oauth2/token", "application/x-www-form-urlencoded", strings.NewReader(form.Encode()))
	return proactiveExchangeResult{response: response, err: err}
}

func proactiveExchangeBody(result proactiveExchangeResult, status int) map[string]any {
	ExpectWithOffset(1, result.err).NotTo(HaveOccurred())
	defer func() { _ = result.response.Body.Close() }()
	ExpectWithOffset(1, result.response.StatusCode).To(Equal(status))
	var body map[string]any
	ExpectWithOffset(1, json.NewDecoder(result.response.Body).Decode(&body)).To(Succeed())
	return body
}

func proactiveEvents(capture *bootstrap.BufferedLogCapture, event string) []map[string]any {
	records, err := capture.Records()
	ExpectWithOffset(1, err).NotTo(HaveOccurred())
	var matches []map[string]any
	for _, record := range records {
		if record["event"] == event {
			matches = append(matches, record)
		}
	}
	return matches
}

type proactiveSweepSummary struct {
	Refreshed      int  `json:"refreshed"`
	Skipped        int  `json:"skipped"`
	Failed         int  `json:"failed"`
	TotalEvaluated int  `json:"total_evaluated"`
	DryRun         bool `json:"dry_run"`
}

func proactiveSweep(server *bootstrap.TestServer, body string) proactiveExchangeResult {
	response, err := server.AuthenticatedPOST("/api/sessions/sweep", fixtures.AdminPrincipal().String(), "application/json", strings.NewReader(body))
	return proactiveExchangeResult{response: response, err: err}
}

func proactiveSweepBody(result proactiveExchangeResult) proactiveSweepSummary {
	ExpectWithOffset(1, result.err).NotTo(HaveOccurred())
	defer func() { _ = result.response.Body.Close() }()
	ExpectWithOffset(1, result.response.StatusCode).To(Equal(http.StatusOK))
	var summary proactiveSweepSummary
	ExpectWithOffset(1, json.NewDecoder(result.response.Body).Decode(&summary)).To(Succeed())
	ExpectWithOffset(1, summary.Refreshed+summary.Skipped+summary.Failed).To(Equal(summary.TotalEvaluated))
	return summary
}

var _ = Describe("Proactive Token Refresh", func() {
	var (
		ctx          context.Context
		logger       *slog.Logger
		logs         *bootstrap.BufferedLogCapture
		config       *ports.Config
		storeFactory *bootstrap.StorageFactory
		store        *storageadapter.Adapter
		factory      *bootstrap.ServerFactory
		enduser      *bootstrap.TestServer
		admin        *bootstrap.TestServer
		otherAdmin   *bootstrap.TestServer
		upstream     *helpers.MockUpstreamOAuth2Server
		serviceID    id.ServiceID
		agent        *storagedomain.Agent
		release      func()
	)

	seedSession := func(session *storagedomain.UserSession) {
		Expect(store.UserSessions().Create(ctx, session)).To(Succeed())
	}
	storedSession := func(principal string) *storagedomain.UserSession {
		session, err := store.UserSessions().FindByPrincipalAndService(ctx, id.Principal(principal), serviceID)
		Expect(err).NotTo(HaveOccurred())
		Expect(session).NotTo(BeNil())
		return session
	}
	seedGrant := func(principal string) {
		Expect(store.UserGrants().Create(ctx, fixtures.ActiveGrant(principal, agent.ID.String(), serviceID.String(), []string{"repo", "user"}))).To(Succeed())
	}

	BeforeEach(func() {
		enduser, admin, otherAdmin = nil, nil, nil
		release = nil
		agent = nil
		ctx = context.Background()
		logger, logs = bootstrap.NewBufferedJSONLogger(slog.LevelDebug)
		upstream = helpers.NewMockUpstreamOAuth2Server()
		upstream.WithSuccessfulTokenResponse().WithAccessToken("renewed-github-token").WithRefreshToken("renewed-github-refresh")
		config = fixtures.OAuth2ConfigWithTokenExchange(upstream.URL())
		config.TokenRefresh.LookaheadDuration = 5 * time.Minute
		config.TokenRefresh.BackgroundWorkers = 10
		config.TokenRefresh.Sweep.DefaultPageSize = 100
		storeFactory = bootstrap.NewStorageFactory(logger)
		var err error
		store, err = storeFactory.NewTestStorage()
		Expect(err).NotTo(HaveOccurred())

		service := fixtures.GitHubService()
		service.Endpoints.TokenEndpoint = upstream.URL() + "/oauth/token"
		service.Endpoints.AuthorizeEndpoint = upstream.URL() + "/oauth/authorize"
		serviceID = service.ID
		Expect(store.Services().Create(ctx, service)).To(Succeed())
	})

	AfterEach(func() {
		if release != nil {
			release()
		}
		if otherAdmin != nil {
			otherAdmin.Close()
		}
		if enduser != nil {
			enduser.Close()
		}
		if admin != nil {
			admin.Close()
		}
		if upstream != nil {
			upstream.Close()
		}
		if store != nil {
			Expect(storeFactory.CloseStorage(store)).To(Succeed())
		}
	})

	Describe("User Story 1: when an agent exchanges an active session token", func() {
		BeforeEach(func() {
			config.TokenRefresh.BackgroundWorkers = 1
			config.TokenRefresh.ExchangeWait = 5 * time.Second
			Expect(fixtures.SeedPlaceholderGrantData(ctx, store, serviceID)).To(Succeed())
			agent = fixtures.ValidAgent()
			Expect(store.Agents().Create(ctx, agent)).To(Succeed())
		})

		JustBeforeEach(func() {
			factory = bootstrap.NewServerFactory(config, logger)
			app, err := factory.BuildApp(store)
			Expect(err).NotTo(HaveOccurred())
			enduser, err = bootstrap.NewEndUserTestServer(app, logger)
			Expect(err).NotTo(HaveOccurred())
		})

		Context("and the sole worker is occupied by another due session", func() {
			var first, second, healthy string
			BeforeEach(func() {
				first = fixtures.DefaultPrincipal().String()
				second = fixtures.AnotherPrincipal().String()
				healthy = fixtures.AdminPrincipal().String()
				for _, principal := range []string{first, second, healthy} {
					seedGrant(principal)
				}
				for _, principal := range []string{first, second} {
					seedSession(fixtures.DueGitHubSessionForPrincipal(principal, time.Now().Add(2*time.Minute)))
				}
				seedSession(fixtures.GitHubSessionForPrincipal(healthy))
				release = upstream.WithTokenResponseGate()
			})

			// US1-S1 from specs/029-proactive-token-refresh/spec.md
			It("should drop a saturated refresh and answer due and healthy exchanges without waiting", func() {
				waiting := make(chan proactiveExchangeResult, 1)
				go func() { waiting <- proactiveExchange(enduser, proactiveExchangeForm(upstream, first, agent)) }()
				Eventually(func() int { return len(upstream.GetTokenRequests()) }).Should(Equal(1))

				started := time.Now()
				dropped := proactiveExchangeBody(proactiveExchange(enduser, proactiveExchangeForm(upstream, second, agent)), http.StatusOK)
				Expect(dropped).To(HaveKeyWithValue("access_token", "github-token-xyz"))
				Expect(dropped).To(HaveKeyWithValue("expires_in", BeNumerically("==", 0)))
				Expect(proactiveExchangeBody(proactiveExchange(enduser, proactiveExchangeForm(upstream, healthy, agent)), http.StatusOK)["access_token"]).To(Equal("github-token-xyz"))
				Expect(time.Since(started)).To(BeNumerically("<", time.Second))
				Eventually(func() []map[string]any { return proactiveEvents(logs, "session.oauth2.proactive_refresh_dropped") }).Should(HaveLen(1))
				event := proactiveEvents(logs, "session.oauth2.proactive_refresh_dropped")[0]
				Expect(event).To(HaveKeyWithValue("level", "WARN"))
				Expect(event).To(HaveKeyWithValue("session_id", storedSession(second).ID.String()))
				Expect(event).To(HaveKeyWithValue("service_id", serviceID.String()))

				release()
				var renewed proactiveExchangeResult
				Eventually(waiting).Should(Receive(&renewed))
				Expect(proactiveExchangeBody(renewed, http.StatusOK)["access_token"]).To(Equal("renewed-github-token"))
				Consistently(func() int { return len(upstream.GetTokenRequests()) }, 200*time.Millisecond).Should(Equal(1))
			})
		})

		Context("and a valid token expires within the lookahead window", func() {
			var principal string
			BeforeEach(func() {
				principal = fixtures.DefaultPrincipal().String()
				seedGrant(principal)
				session := fixtures.GitHubSessionForPrincipal(principal)
				expiry := time.Now().Add(2 * time.Minute)
				session.AccessTokenExpiresAt = &expiry
				seedSession(session)
			})

			// US1-S2 from specs/029-proactive-token-refresh/spec.md
			It("should wait for the refresh and return the renewed token", func() {
				original := storedSession(principal)
				body := proactiveExchangeBody(proactiveExchange(enduser, proactiveExchangeForm(upstream, principal, agent)), http.StatusOK)
				Expect(body).To(HaveKeyWithValue("access_token", "renewed-github-token"))
				Expect(body).To(HaveKeyWithValue("expires_in", BeNumerically("~", 3300, 2)))
				Expect(upstream.GetTokenRequests()).To(HaveLen(1))
				current := storedSession(principal)
				Expect(current.AccessTokenExpiresAt).To(HaveValue(BeTemporally(">", *original.AccessTokenExpiresAt)))
				Expect(current.EncryptedAccessToken).NotTo(Equal(original.EncryptedAccessToken))
			})

			// US1-S3 from specs/029-proactive-token-refresh/spec.md
			It("should let a concurrent exchange wait for the same refresh", func() {
				release = upstream.WithTokenResponseGate()
				form := proactiveExchangeForm(upstream, principal, agent)
				first := make(chan proactiveExchangeResult, 1)
				go func() { first <- proactiveExchange(enduser, form) }()
				Eventually(func() int { return len(upstream.GetTokenRequests()) }).Should(Equal(1))
				second := make(chan proactiveExchangeResult, 1)
				go func() { second <- proactiveExchange(enduser, form) }()
				Consistently(func() int { return len(upstream.GetTokenRequests()) }, 200*time.Millisecond).Should(Equal(1))
				Expect(first).NotTo(Receive())
				Expect(second).NotTo(Receive())
				release()
				for _, result := range []chan proactiveExchangeResult{first, second} {
					var joined proactiveExchangeResult
					Eventually(result).Should(Receive(&joined))
					Expect(proactiveExchangeBody(joined, http.StatusOK)["access_token"]).To(Equal("renewed-github-token"))
				}
				Expect(upstream.GetTokenRequests()).To(HaveLen(1))
			})

			// US1-S5 from specs/029-proactive-token-refresh/spec.md
			It("should return the current token when the provider fails transiently", func() {
				// The refresh makes three attempts, 1 and 2 seconds apart, all within the 5-second wait.
				upstream.WithTransientTokenFailures(http.StatusServiceUnavailable, 3)
				original := storedSession(principal)
				body := proactiveExchangeBody(proactiveExchange(enduser, proactiveExchangeForm(upstream, principal, agent)), http.StatusOK)
				Expect(body).To(HaveKeyWithValue("access_token", "github-token-xyz"))
				Expect(body).To(HaveKeyWithValue("expires_in", BeNumerically("==", 0)))
				current := storedSession(principal)
				Expect(current.EncryptedAccessToken).To(Equal(original.EncryptedAccessToken))
				Expect(current.AccessTokenExpiresAt).To(HaveValue(BeTemporally("==", *original.AccessTokenExpiresAt)))
				Eventually(func() []map[string]any { return proactiveEvents(logs, "session.oauth2.refresh_failed") }).Should(HaveLen(1))
				event := proactiveEvents(logs, "session.oauth2.refresh_failed")[0]
				Expect(event).To(HaveKeyWithValue("session_id", original.ID.String()))
				Expect(event).To(HaveKeyWithValue("triggered_by", "background"))
			})

			// US1-S6 from specs/029-proactive-token-refresh/spec.md
			It("should require reauthentication when the provider rejects the refresh token", func() {
				upstream.WithRefreshGrantError("invalid_grant")
				original := storedSession(principal)
				body := proactiveExchangeBody(proactiveExchange(enduser, proactiveExchangeForm(upstream, principal, agent)), http.StatusBadRequest)
				Expect(body).To(HaveKeyWithValue("error", "invalid_grant"))
				current := storedSession(principal)
				Expect(current.EncryptedAccessToken).To(Equal(original.EncryptedAccessToken))
				Expect(current.EncryptedRefreshToken).To(Equal(original.EncryptedRefreshToken))
				Expect(current.RefreshRejectedAt).NotTo(BeNil())
			})

			Context("and the provider answers after the exchange wait", func() {
				BeforeEach(func() {
					config.TokenRefresh.ExchangeWait = 300 * time.Millisecond
					release = upstream.WithTokenResponseGate()
				})

				// US1-S4 from specs/029-proactive-token-refresh/spec.md
				It("should return the current token when the wait runs out and the renewed token afterwards", func() {
					original := storedSession(principal)
					started := time.Now()
					body := proactiveExchangeBody(proactiveExchange(enduser, proactiveExchangeForm(upstream, principal, agent)), http.StatusOK)
					elapsed := time.Since(started)
					Expect(elapsed).To(BeNumerically(">=", 300*time.Millisecond))
					Expect(elapsed).To(BeNumerically("<", 2*time.Second), "the exchange waited longer than the configured wait")
					Expect(body).To(HaveKeyWithValue("access_token", "github-token-xyz"))
					Expect(body).To(HaveKeyWithValue("expires_in", BeNumerically("==", 0)))
					Expect(storedSession(principal).EncryptedAccessToken).To(Equal(original.EncryptedAccessToken))
					release()
					Eventually(func() bool {
						return storedSession(principal).AccessTokenExpiresAt.After(time.Now().Add(30 * time.Minute))
					}).Should(BeTrue())
					renewed := proactiveExchangeBody(proactiveExchange(enduser, proactiveExchangeForm(upstream, principal, agent)), http.StatusOK)
					Expect(renewed).To(HaveKeyWithValue("access_token", "renewed-github-token"))
					Expect(upstream.GetTokenRequests()).To(HaveLen(1))
				})

				Context("through ExtProc", func() {
					var (
						form        url.Values
						client      extprocv3.ExternalProcessorClient
						stopExtProc func()
					)
					JustBeforeEach(func() {
						form = proactiveExchangeForm(upstream, principal, agent)
						client, stopExtProc = startProactiveExtProc(enduser.BaseURL(), form.Get("client_assertion"), logger)
					})
					AfterEach(func() {
						if stopExtProc != nil {
							stopExtProc()
							stopExtProc = nil
						}
					})

					// US2-S3 from specs/015-extproc-token-exchange/spec.md.
					It("should forward the current token through ExtProc without caching it", func() {
						request := extprochelpers.NewRequestHeaders().
							WithTokenExchangeMetadata(form.Get("subject_token"), "https://api.github.com").
							WithAgentgatewayProtocol("mcp").BuildWithMetadata()

						response := extprochelpers.SendRequestHeaders(ctx, client, request)
						Expect(extprochelpers.ExtractMutatedAuthorizationHeader(response)).To(Equal("Bearer github-token-xyz"))
						release()
						Eventually(func() bool {
							return storedSession(principal).AccessTokenExpiresAt.After(time.Now().Add(30 * time.Minute))
						}).Should(BeTrue())
						response = extprochelpers.SendRequestHeaders(ctx, client, request)
						Expect(extprochelpers.ExtractMutatedAuthorizationHeader(response)).To(Equal("Bearer renewed-github-token"))
						Expect(upstream.GetTokenRequests()).To(HaveLen(1))
					})
				})
			})
		})

		Context("and the provider invalidates the previous access token on refresh", func() {
			var (
				principal             string
				firstForm, secondForm url.Values
				client                extprocv3.ExternalProcessorClient
				stopExtProc           func()
			)
			BeforeEach(func() {
				config.TokenRefresh.LookaheadDuration = 2 * time.Second
				principal = fixtures.DefaultPrincipal().String()
				seedGrant(principal)
				upstream.WithInvalidatingRefresh("github-token-xyz")
			})
			JustBeforeEach(func() {
				firstForm = proactiveExchangeForm(upstream, principal, agent)
				secondForm = proactiveExchangeFormForClient(upstream, principal, agent, "second-client")
				client, stopExtProc = startProactiveExtProc(enduser.BaseURL(), firstForm.Get("client_assertion"), logger)
			})
			AfterEach(func() {
				if stopExtProc != nil {
					stopExtProc()
					stopExtProc = nil
				}
			})

			// US1-S7 from specs/029-proactive-token-refresh/spec.md
			It("should never forward an invalidated token from either of two cache entries", func() {
				Expect(secondForm.Get("subject_token")).NotTo(Equal(firstForm.Get("subject_token")))
				firstRequest := extprochelpers.NewRequestHeaders().
					WithTokenExchangeMetadata(firstForm.Get("subject_token"), "https://api.github.com").
					WithAgentgatewayProtocol("mcp").BuildWithMetadata()
				secondRequest := extprochelpers.NewRequestHeaders().
					WithTokenExchangeMetadata(secondForm.Get("subject_token"), "https://api.github.com").
					WithAgentgatewayProtocol("mcp").BuildWithMetadata()

				session := fixtures.GitHubSessionForPrincipal(principal)
				expiry := time.Now().Add(6 * time.Second)
				session.AccessTokenExpiresAt = &expiry
				seedSession(session)
				var forwarded []string
				// A request that reaches no broker exchange was served from that entry's cache.
				exchanges := func() int { return len(proactiveEvents(logs, "token_exchange.token.exchanged")) }
				cacheHits := map[*extprocv3.ProcessingRequest]int{}
				// The second entry starts 1.5s after the first, at a different token age, so the two
				// entries end at different times.
				secondFrom := time.Now().Add(1500 * time.Millisecond)
				for i := 0; time.Now().Before(expiry.Add(time.Second)); i++ {
					request := firstRequest
					if i%2 == 1 && time.Now().After(secondFrom) {
						request = secondRequest
					}
					before := exchanges()
					header := extprochelpers.ExtractMutatedAuthorizationHeader(extprochelpers.SendRequestHeaders(ctx, client, request))
					if exchanges() == before {
						cacheHits[request]++
					}
					Expect(header).To(HavePrefix("Bearer "))
					token := strings.TrimPrefix(header, "Bearer ")
					forwarded = append(forwarded, token)
					// The token stays in use for 100ms, standing in for the upstream call that carries
					// it. A refresh that invalidates it meanwhile, such as one started by this exchange
					// in the background, would make that call fail.
					Consistently(func() bool { return upstream.IsInvalidated(token) }, 100*time.Millisecond, 10*time.Millisecond).
						Should(BeFalse(), "request %d forwarded a token that was invalidated while in use: %q", i, token)
				}
				Expect(forwarded).To(ContainElement("github-token-xyz"))
				Expect(forwarded).To(ContainElement("renewed-github-token-1"))
				Expect(cacheHits[firstRequest]).To(BeNumerically(">", 0), "the first entry never served from the cache")
				Expect(cacheHits[secondRequest]).To(BeNumerically(">", 0), "the second entry never served from the cache")
				Expect(upstream.GetTokenRequests()).To(HaveLen(1))
			})
		})
	})

	Describe("User Story 2: when an agent exchanges an expired session token", func() {
		var principal string
		recoveryURI := func() string {
			publicURL := config.Server.EndUser.PublicURL
			return publicURL + "/api/third-party/" + serviceID.String() + "/oauth2/authorize?redirect_uri=" + url.QueryEscape(publicURL+"/sessions/"+serviceID.String())
		}

		BeforeEach(func() {
			principal = fixtures.DefaultPrincipal().String()
			Expect(fixtures.SeedPlaceholderGrantData(ctx, store, serviceID)).To(Succeed())
			agent = fixtures.ValidAgent()
			Expect(store.Agents().Create(ctx, agent)).To(Succeed())
			seedGrant(principal)
			factory = bootstrap.NewServerFactory(config, logger)
			app, err := factory.BuildApp(store)
			Expect(err).NotTo(HaveOccurred())
			enduser, err = bootstrap.NewEndUserTestServer(app, logger)
			Expect(err).NotTo(HaveOccurred())
		})

		Context("and its refresh token remains valid", func() {
			BeforeEach(func() { seedSession(fixtures.ExpiredGitHubSessionForPrincipal(principal)) })

			// US2-S1 from specs/029-proactive-token-refresh/spec.md
			It("should synchronously renew once and log success after persistence", func() {
				body := proactiveExchangeBody(proactiveExchange(enduser, proactiveExchangeForm(upstream, principal, agent)), http.StatusOK)
				Expect(body["access_token"]).To(Equal("renewed-github-token"))
				Expect(upstream.GetTokenRequests()).To(HaveLen(1))
				current := storedSession(principal)
				Expect(current.AccessTokenExpiresAt.After(time.Now().Add(30 * time.Minute))).To(BeTrue())
				events := proactiveEvents(logs, "session.oauth2.token_refreshed")
				Expect(events).To(HaveLen(1))
				Expect(events[0]).To(HaveKeyWithValue("level", "INFO"))
				Expect(events[0]).To(HaveKeyWithValue("session_id", current.ID.String()))
				Expect(events[0]).To(HaveKeyWithValue("triggered_by", "on-demand"))
				Expect(events[0]).To(HaveKeyWithValue("principal", principal))
			})
		})

		Context("and the provider has rejected its refresh token", func() {
			BeforeEach(func() { seedSession(fixtures.FullyExpiredSessionForPrincipal(principal, serviceID.String())) })

			// US2-S2 from specs/029-proactive-token-refresh/spec.md
			It("should require reauthentication without contacting the provider", func() {
				before := storedSession(principal)
				oldAccess := bytes.Clone(before.EncryptedAccessToken)
				oldRefresh := bytes.Clone(before.EncryptedRefreshToken)
				body := proactiveExchangeBody(proactiveExchange(enduser, proactiveExchangeForm(upstream, principal, agent)), http.StatusBadRequest)
				Expect(body).To(HaveKeyWithValue("error", "invalid_grant"))
				Expect(body).To(HaveKeyWithValue("error_uri", recoveryURI()))
				Expect(body).NotTo(HaveKey("access_token"))
				Expect(upstream.GetTokenRequests()).To(BeEmpty())
				Expect(storedSession(principal).EncryptedAccessToken).To(Equal(oldAccess))
				Expect(storedSession(principal).EncryptedRefreshToken).To(Equal(oldRefresh))
				Expect(proactiveEvents(logs, "session.oauth2.refresh_failed")).To(BeEmpty(), "a recorded rejection refuses issuance without a refresh attempt")
			})
		})

		Context("and the provider rejects its valid refresh token", func() {
			BeforeEach(func() {
				seedSession(fixtures.ExpiredGitHubSessionForPrincipal(principal))
				upstream.WithErrorResponse("invalid_grant")
			})

			// US2-S3 from specs/029-proactive-token-refresh/spec.md
			It("should require reauthentication and preserve encrypted session tokens", func() {
				before := storedSession(principal)
				access, refresh := bytes.Clone(before.EncryptedAccessToken), bytes.Clone(before.EncryptedRefreshToken)
				expiry := *before.AccessTokenExpiresAt
				body := proactiveExchangeBody(proactiveExchange(enduser, proactiveExchangeForm(upstream, principal, agent)), http.StatusBadRequest)
				Expect(body).To(HaveKeyWithValue("error", "invalid_grant"))
				Expect(body).To(HaveKeyWithValue("error_uri", recoveryURI()))
				Expect(body).NotTo(HaveKey("access_token"))
				Expect(upstream.GetTokenRequests()).To(HaveLen(1))
				after := storedSession(principal)
				Expect(after.EncryptedAccessToken).To(Equal(access))
				Expect(after.EncryptedRefreshToken).To(Equal(refresh))
				Expect(*after.AccessTokenExpiresAt).To(Equal(expiry))
				events := proactiveEvents(logs, "session.oauth2.refresh_failed")
				Expect(events).To(HaveLen(1))
				Expect(events[0]).To(HaveKeyWithValue("level", "ERROR"))
				Expect(events[0]).To(HaveKeyWithValue("session_id", after.ID.String()))
				Expect(events[0]).To(HaveKeyWithValue("triggered_by", "on-demand"))
				Expect(events[0]).To(HaveKeyWithValue("principal", principal))
			})
		})
	})

	Describe("User Story 3: when an operator sweeps expiring sessions", func() {
		BeforeEach(func() {
			factory = bootstrap.NewServerFactory(config, logger)
			app, err := factory.BuildApp(store)
			Expect(err).NotTo(HaveOccurred())
			admin, err = bootstrap.NewAdminTestServer(app, logger)
			Expect(err).NotTo(HaveOccurred())
		})

		Context("and due candidates span multiple pages alongside healthy and timeless sessions", func() {
			var due, expired, healthy, timeless string
			BeforeEach(func() {
				due = fixtures.DefaultPrincipal().String()
				expired = fixtures.AnotherPrincipal().String()
				healthy = fixtures.AdminPrincipal().String()
				timeless = "timeless-session@example.com"
				seedSession(fixtures.DueGitHubSessionForPrincipal(due, time.Now().Add(2*time.Minute)))
				seedSession(fixtures.ExpiredGitHubSessionForPrincipal(expired))
				seedSession(fixtures.GitHubSessionForPrincipal(healthy))
				never := fixtures.GitHubSessionForPrincipal(timeless)
				never.AccessTokenExpiresAt = nil
				seedSession(never)
			})

			// US3-S1 from specs/029-proactive-token-refresh/spec.md
			It("should paginate only due sessions and exclude healthy and timeless rows", func() {
				oldDue := bytes.Clone(storedSession(due).EncryptedAccessToken)
				healthyExpiry := *storedSession(healthy).AccessTokenExpiresAt
				healthyRefresh := bytes.Clone(storedSession(healthy).EncryptedRefreshToken)
				timelessRefresh := bytes.Clone(storedSession(timeless).EncryptedRefreshToken)
				oldExpired := bytes.Clone(storedSession(expired).EncryptedAccessToken)
				oldHealthy := bytes.Clone(storedSession(healthy).EncryptedAccessToken)
				oldTimeless := bytes.Clone(storedSession(timeless).EncryptedAccessToken)
				summary := proactiveSweepBody(proactiveSweep(admin, `{"lookahead_duration":"PT10M","page_size":1}`))
				Expect(summary).To(Equal(proactiveSweepSummary{Refreshed: 2, TotalEvaluated: 2}))
				Expect(upstream.GetTokenRequests()).To(HaveLen(2))
				Expect(storedSession(due).EncryptedAccessToken).NotTo(Equal(oldDue))
				Expect(storedSession(expired).EncryptedAccessToken).NotTo(Equal(oldExpired))
				Expect(storedSession(healthy).EncryptedRefreshToken).To(Equal(healthyRefresh))
				Expect(*storedSession(healthy).AccessTokenExpiresAt).To(Equal(healthyExpiry))
				Expect(storedSession(timeless).EncryptedRefreshToken).To(Equal(timelessRefresh))
				Expect(storedSession(healthy).EncryptedAccessToken).To(Equal(oldHealthy))
				Expect(storedSession(timeless).EncryptedAccessToken).To(Equal(oldTimeless))
				Expect(storedSession(timeless).AccessTokenExpiresAt).To(BeNil())
				owners := map[string]string{storedSession(due).ID.String(): due, storedSession(expired).ID.String(): expired}
				refreshes := proactiveEvents(logs, "session.oauth2.token_refreshed")
				Expect(refreshes).To(HaveLen(2))
				for _, event := range refreshes {
					Expect(event).To(HaveKeyWithValue("principal", owners[event["session_id"].(string)]))
					Expect(event).To(HaveKeyWithValue("actor", fixtures.AdminPrincipal().String()))
				}
				records, err := logs.Records()
				Expect(err).NotTo(HaveOccurred())
				auditCount := 0
				for _, record := range records {
					if record["msg"] == "session sweep" {
						auditCount++
						Expect(record).To(HaveKeyWithValue("actor", fixtures.AdminPrincipal().String()))
						Expect(record).To(HaveKeyWithValue("operator_principal", fixtures.AdminPrincipal().String()))
						Expect(record).NotTo(HaveKey("principal"))
					}
				}
				Expect(auditCount).To(Equal(1))
			})
		})

		Context("and one candidate has no refresh token", func() {
			var failed, succeeding string
			BeforeEach(func() {
				failed = fixtures.DefaultPrincipal().String()
				succeeding = fixtures.AnotherPrincipal().String()
				failedSession := fixtures.ExpiredWithoutRefreshSession(failed, serviceID, time.Now())
				failedSession.ID = id.MustParseSessionID("00000000-0000-0000-0000-000000000001")
				seedSession(failedSession)
				succeedingSession := fixtures.ExpiredGitHubSessionForPrincipal(succeeding)
				succeedingSession.ID = id.MustParseSessionID("00000000-0000-0000-0000-000000000002")
				seedSession(succeedingSession)
			})

			// US3-S2 from specs/029-proactive-token-refresh/spec.md
			It("should count unrefreshable sessions as failures and continue the sweep", func() {
				oldFailedRefresh := bytes.Clone(storedSession(failed).EncryptedRefreshToken)
				oldFailedExpiry := *storedSession(failed).AccessTokenExpiresAt
				oldFailed := bytes.Clone(storedSession(failed).EncryptedAccessToken)
				oldSucceeding := bytes.Clone(storedSession(succeeding).EncryptedAccessToken)
				summary := proactiveSweepBody(proactiveSweep(admin, `{"lookahead_duration":"PT10M","page_size":1}`))
				Expect(summary).To(Equal(proactiveSweepSummary{Refreshed: 1, Failed: 1, TotalEvaluated: 2}))
				Expect(upstream.GetTokenRequests()).To(HaveLen(1))
				Expect(storedSession(failed).EncryptedRefreshToken).To(Equal(oldFailedRefresh))
				Expect(*storedSession(failed).AccessTokenExpiresAt).To(Equal(oldFailedExpiry))
				Expect(storedSession(failed).EncryptedAccessToken).To(Equal(oldFailed))
				Expect(storedSession(succeeding).EncryptedAccessToken).NotTo(Equal(oldSucceeding))
				second := proactiveSweepBody(proactiveSweep(admin, `{"lookahead_duration":"PT10M","page_size":1}`))
				Expect(second).To(Equal(proactiveSweepSummary{Failed: 1, TotalEvaluated: 1}))
				Expect(upstream.GetTokenRequests()).To(HaveLen(1))
				Expect(storedSession(failed).EncryptedRefreshToken).To(Equal(oldFailedRefresh))
				Expect(*storedSession(failed).AccessTokenExpiresAt).To(Equal(oldFailedExpiry))
				Expect(storedSession(failed).EncryptedAccessToken).To(Equal(oldFailed))
				failures := proactiveEvents(logs, "session.oauth2.refresh_failed")
				Expect(failures).To(HaveLen(2))
				for _, event := range failures {
					Expect(event).To(HaveKeyWithValue("principal", failed))
					Expect(event).To(HaveKeyWithValue("actor", fixtures.AdminPrincipal().String()))
				}
				refreshes := proactiveEvents(logs, "session.oauth2.token_refreshed")
				Expect(refreshes).To(HaveLen(1))
				Expect(refreshes[0]).To(HaveKeyWithValue("principal", succeeding))
				Expect(refreshes[0]).To(HaveKeyWithValue("actor", fixtures.AdminPrincipal().String()))
				records, err := logs.Records()
				Expect(err).NotTo(HaveOccurred())
				auditCount := 0
				for _, record := range records {
					if record["msg"] == "session sweep" {
						auditCount++
						Expect(record).To(HaveKeyWithValue("actor", fixtures.AdminPrincipal().String()))
						Expect(record).To(HaveKeyWithValue("operator_principal", fixtures.AdminPrincipal().String()))
						Expect(record).NotTo(HaveKey("principal"))
					}
				}
				Expect(auditCount).To(Equal(2))
			})
		})

		Context("and one candidate's refresh token was rejected by the provider", func() {
			var rejected, succeeding string
			BeforeEach(func() {
				rejected = fixtures.DefaultPrincipal().String()
				succeeding = fixtures.AnotherPrincipal().String()
				rejectedSession := fixtures.FullyExpiredSessionForPrincipal(rejected, serviceID.String())
				rejectedSession.ID = id.MustParseSessionID("00000000-0000-0000-0000-000000000001")
				seedSession(rejectedSession)
				succeedingSession := fixtures.ExpiredGitHubSessionForPrincipal(succeeding)
				succeedingSession.ID = id.MustParseSessionID("00000000-0000-0000-0000-000000000002")
				seedSession(succeedingSession)
			})

			// US3-S5 from specs/029-proactive-token-refresh/spec.md
			It("should not treat a rejected session as a sweep candidate", func() {
				before := storedSession(rejected)
				oldAccess := bytes.Clone(before.EncryptedAccessToken)
				oldRefresh := bytes.Clone(before.EncryptedRefreshToken)
				summary := proactiveSweepBody(proactiveSweep(admin, `{"lookahead_duration":"PT10M","page_size":1}`))
				Expect(summary).To(Equal(proactiveSweepSummary{Refreshed: 1, TotalEvaluated: 1}))
				Expect(upstream.GetTokenRequests()).To(HaveLen(1))
				after := storedSession(rejected)
				Expect(after.EncryptedAccessToken).To(Equal(oldAccess))
				Expect(after.EncryptedRefreshToken).To(Equal(oldRefresh))
				Expect(after.RefreshRejectedAt).To(Equal(before.RefreshRejectedAt))
				Expect(proactiveEvents(logs, "session.oauth2.refresh_failed")).To(BeEmpty())
				refreshes := proactiveEvents(logs, "session.oauth2.token_refreshed")
				Expect(refreshes).To(HaveLen(1))
				Expect(refreshes[0]).To(HaveKeyWithValue("principal", succeeding))
			})
		})

		Context("and two replicas sweep the same shared storage concurrently", func() {
			var principal string
			BeforeEach(func() {
				principal = fixtures.DefaultPrincipal().String()
				seedSession(fixtures.ExpiredGitHubSessionForPrincipal(principal))
				otherConfig := fixtures.OAuth2ConfigWithTokenExchange(upstream.URL())
				otherConfig.TokenRefresh = config.TokenRefresh
				otherApp, err := bootstrap.NewServerFactory(otherConfig, logger).BuildApp(store)
				Expect(err).NotTo(HaveOccurred())
				otherAdmin, err = bootstrap.NewAdminTestServer(otherApp, logger)
				Expect(err).NotTo(HaveOccurred())
				// The exchange after both sweeps uses the first production App.
				Expect(fixtures.SeedPlaceholderGrantData(ctx, store, serviceID)).To(Succeed())
				agent = fixtures.ValidAgent()
				Expect(store.Agents().Create(ctx, agent)).To(Succeed())
				seedGrant(principal)
				enduser, err = bootstrap.NewEndUserTestServer(admin.App(), logger)
				Expect(err).NotTo(HaveOccurred())
				release = upstream.WithTokenResponseGate()
			})

			// US3-S3 from specs/029-proactive-token-refresh/spec.md
			It("should refresh a shared session only once across concurrent replicas", func() {
				// Check the route before the first replica waits on the provider gate.
				preview := proactiveSweepBody(proactiveSweep(admin, `{"lookahead_duration":"PT10M","dry_run":true}`))
				Expect(preview).To(Equal(proactiveSweepSummary{Refreshed: 1, TotalEvaluated: 1, DryRun: true}))
				original := bytes.Clone(storedSession(principal).EncryptedAccessToken)
				first, second := make(chan proactiveExchangeResult, 1), make(chan proactiveExchangeResult, 1)
				go func() { first <- proactiveSweep(admin, `{"lookahead_duration":"PT10M"}`) }()
				go func() { second <- proactiveSweep(otherAdmin, `{"lookahead_duration":"PT10M"}`) }()
				Eventually(func() int { return len(upstream.GetTokenRequests()) }).Should(Equal(1))
				release()
				var firstResult, secondResult proactiveExchangeResult
				Eventually(first).Should(Receive(&firstResult))
				Eventually(second).Should(Receive(&secondResult))
				one, two := proactiveSweepBody(firstResult), proactiveSweepBody(secondResult)
				Expect(one.Refreshed + two.Refreshed).To(Equal(1))
				Expect(upstream.GetTokenRequests()).To(HaveLen(1))
				Expect(storedSession(principal).EncryptedAccessToken).NotTo(Equal(original))
				body := proactiveExchangeBody(proactiveExchange(enduser, proactiveExchangeForm(upstream, principal, agent)), http.StatusOK)
				Expect(body["access_token"]).To(Equal("renewed-github-token"))
				Expect(upstream.GetTokenRequests()).To(HaveLen(1))
			})
		})

		Context("and a due session's access tokens live shorter than the lookahead", func() {
			var shortLived, longLived string
			BeforeEach(func() {
				shortLived = fixtures.DefaultPrincipal().String()
				longLived = fixtures.AnotherPrincipal().String()
				now := time.Now()
				// A 15-minute token stored 50 minutes ago: it lived shorter than PT2H and was refreshed within the keep-alive interval.
				short := fixtures.GitHubSessionForPrincipal(shortLived)
				shortExpiry := now.Add(-35 * time.Minute)
				short.AccessTokenExpiresAt = &shortExpiry
				short.UpdatedAt = now.Add(-50 * time.Minute)
				seedSession(short)
				// A 4-hour token stored 3 hours ago: due within PT2H and longer-lived than the lookahead.
				long := fixtures.GitHubSessionForPrincipal(longLived)
				longExpiry := now.Add(time.Hour)
				long.AccessTokenExpiresAt = &longExpiry
				long.UpdatedAt = now.Add(-3 * time.Hour)
				seedSession(long)
			})

			// US3-S6 from specs/029-proactive-token-refresh/spec.md
			It("should leave a recently refreshed short-lived session out of the sweep", func() {
				before := storedSession(shortLived)
				oldShort := bytes.Clone(before.EncryptedAccessToken)
				oldLong := bytes.Clone(storedSession(longLived).EncryptedAccessToken)
				preview := proactiveSweepBody(proactiveSweep(admin, `{"lookahead_duration":"PT2H","dry_run":true}`))
				Expect(preview).To(Equal(proactiveSweepSummary{Refreshed: 1, TotalEvaluated: 1, DryRun: true}))
				summary := proactiveSweepBody(proactiveSweep(admin, `{"lookahead_duration":"PT2H"}`))
				Expect(summary).To(Equal(proactiveSweepSummary{Refreshed: 1, TotalEvaluated: 1}))
				Expect(upstream.GetTokenRequests()).To(HaveLen(1))
				after := storedSession(shortLived)
				Expect(after.EncryptedAccessToken).To(Equal(oldShort))
				Expect(after.UpdatedAt).To(Equal(before.UpdatedAt))
				Expect(*after.AccessTokenExpiresAt).To(Equal(*before.AccessTokenExpiresAt))
				Expect(storedSession(longLived).EncryptedAccessToken).NotTo(Equal(oldLong))
				refreshes := proactiveEvents(logs, "session.oauth2.token_refreshed")
				Expect(refreshes).To(HaveLen(1))
				Expect(refreshes[0]).To(HaveKeyWithValue("principal", longLived))
				Expect(proactiveEvents(logs, "session.oauth2.refresh_failed")).To(BeEmpty())
			})
		})

		Context("and short-lived sessions were last refreshed hours apart", func() {
			var halfInterval, fullInterval, overdue string
			BeforeEach(func() {
				halfInterval = fixtures.DefaultPrincipal().String()
				fullInterval = fixtures.AnotherPrincipal().String()
				overdue = fixtures.AdminPrincipal().String()
				now := time.Now()
				// Each session holds a 15-minute token. The last byte of the session ID spreads the
				// 24-hour default keep-alive interval: 0xff gives about 12 hours and 0x00 the full 24.
				seed := func(principal string, lastByte byte, refreshedAgo time.Duration) {
					session := fixtures.GitHubSessionForPrincipal(principal)
					session.ID[15] = lastByte
					session.UpdatedAt = now.Add(-refreshedAgo)
					expiry := session.UpdatedAt.Add(15 * time.Minute)
					session.AccessTokenExpiresAt = &expiry
					seedSession(session)
				}
				seed(halfInterval, 0xff, 18*time.Hour)
				seed(fullInterval, 0x00, 18*time.Hour)
				seed(overdue, 0x00, 25*time.Hour)
			})

			// US3-S7 from specs/029-proactive-token-refresh/spec.md
			It("should refresh each short-lived session once its own keep-alive interval has passed", func() {
				oldHalf := bytes.Clone(storedSession(halfInterval).EncryptedAccessToken)
				oldFull := bytes.Clone(storedSession(fullInterval).EncryptedAccessToken)
				oldOverdue := bytes.Clone(storedSession(overdue).EncryptedAccessToken)
				summary := proactiveSweepBody(proactiveSweep(admin, `{"lookahead_duration":"PT2H"}`))
				Expect(summary).To(Equal(proactiveSweepSummary{Refreshed: 2, TotalEvaluated: 2}))
				Expect(upstream.GetTokenRequests()).To(HaveLen(2))
				Expect(storedSession(halfInterval).EncryptedAccessToken).NotTo(Equal(oldHalf))
				Expect(storedSession(overdue).EncryptedAccessToken).NotTo(Equal(oldOverdue))
				Expect(storedSession(fullInterval).EncryptedAccessToken).To(Equal(oldFull))
				second := proactiveSweepBody(proactiveSweep(admin, `{"lookahead_duration":"PT2H"}`))
				Expect(second).To(Equal(proactiveSweepSummary{}))
				Expect(upstream.GetTokenRequests()).To(HaveLen(2))
			})
		})

		Context("and dry run previews due candidates", func() {
			var first, second, healthy string
			BeforeEach(func() {
				first = fixtures.DefaultPrincipal().String()
				second = fixtures.AnotherPrincipal().String()
				healthy = fixtures.AdminPrincipal().String()
				for _, principal := range []string{first, second} {
					seedSession(fixtures.DueGitHubSessionForPrincipal(principal, time.Now().Add(2*time.Minute)))
				}
				seedSession(fixtures.GitHubSessionForPrincipal(healthy))
			})

			// US3-S4 from specs/029-proactive-token-refresh/spec.md
			It("should count due sessions without provider calls or writes", func() {
				principals := []string{first, second, healthy}
				before := make(map[string]storagedomain.UserSession, len(principals))
				for _, principal := range principals {
					session := storedSession(principal)
					before[principal] = *session
				}
				summary := proactiveSweepBody(proactiveSweep(admin, `{"dry_run":true}`))
				Expect(summary).To(Equal(proactiveSweepSummary{Refreshed: 2, TotalEvaluated: 2, DryRun: true}))
				Expect(upstream.GetTokenRequests()).To(BeEmpty())
				for _, principal := range principals {
					after := storedSession(principal)
					Expect(after.EncryptedAccessToken).To(Equal(before[principal].EncryptedAccessToken), fmt.Sprintf("access token for %s", principal))
					Expect(after.EncryptedRefreshToken).To(Equal(before[principal].EncryptedRefreshToken))
					Expect(after.RefreshRejectedAt).To(Equal(before[principal].RefreshRejectedAt))
					Expect(after.UpdatedAt).To(Equal(before[principal].UpdatedAt))
					Expect(after.AccessTokenExpiresAt).To(Equal(before[principal].AccessTokenExpiresAt))
				}
			})
		})
	})
})

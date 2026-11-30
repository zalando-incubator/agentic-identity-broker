package e2e_test

import (
	"context"
	"database/sql"
	"encoding/json"
	"log/slog"
	"net/http"
	"net/url"
	"strings"
	"time"

	. "github.com/onsi/ginkgo/v2"
	. "github.com/onsi/gomega"

	storageadapter "github.com/agentic-identity-broker/agentic-identity-broker/internal/adapters/storage"
	"github.com/agentic-identity-broker/agentic-identity-broker/internal/domain/id"
	"github.com/agentic-identity-broker/agentic-identity-broker/internal/domain/storage"
	"github.com/agentic-identity-broker/agentic-identity-broker/internal/ports"
	"github.com/agentic-identity-broker/agentic-identity-broker/tests/e2e/bootstrap"
	"github.com/agentic-identity-broker/agentic-identity-broker/tests/e2e/fixtures"
	"github.com/agentic-identity-broker/agentic-identity-broker/tests/e2e/helpers"
)

// agentGrantMigrationVersion is the schema version that introduces agent grants.
const agentGrantMigrationVersion = 53

var _ = Describe("Agent grants", func() {
	var (
		ctx            = context.Background()
		storageFactory *bootstrap.StorageFactory
		testStorage    *storageadapter.Adapter
		w              *agentGrantWorld
	)

	BeforeEach(func() {
		storageFactory = bootstrap.NewStorageFactory(bootstrap.TestLogger(slog.LevelWarn))
		var err error
		testStorage, err = storageFactory.NewTestStorage()
		Expect(err).To(Succeed())
		w = nil
	})

	AfterEach(func() {
		if w != nil {
			w.Close()
		}
		if testStorage != nil {
			Expect(storageFactory.CloseStorage(testStorage)).To(Succeed())
		}
	})

	accountPath := func(accountRef string) string {
		return helpers.ServiceAccountPath(fixtures.CompanyPlatformCanonicalID, accountRef)
	}
	readerBoundTo := func(world *agentGrantWorld, accountID string) map[string]any {
		return fixtures.AgentGrantBody(nil, binding(world.Cast.Platform.ID, accountID), nil)
	}
	expectBound := func(response helpers.CapturedResponse, agents ...id.AgentID) {
		Expect(response.StatusCode).To(Equal(http.StatusConflict), string(response.Body))
		conflict, err := response.BoundConflict()
		Expect(err).To(Succeed())
		expected := make([]string, 0, len(agents))
		for _, agent := range agents {
			expected = append(expected, agent.String())
		}
		Expect(conflict).To(Equal(helpers.ServiceAccountBoundConflict{
			Error: "conflict", Message: "service account is bound by an agent grant", BoundByAgents: expected,
		}))
	}

	expectSameAccount := func(after, before helpers.CapturedResponse) {
		Expect(after.StatusCode).To(Equal(http.StatusOK), string(after.Body))
		Expect(after.Body).To(MatchJSON(before.Body))
		Expect(after.Header.Get("ETag")).To(Equal(before.Header.Get("ETag")))
	}

	Context("User Story 4 - revoking an agent grant and protecting bound accounts", func() {
		Context("when triage-bot holds an agent grant and Alice consented to it", func() {
			var consent *storage.UserGrant

			BeforeEach(func() {
				w = newAgentGrantWorld(testStorage)
				consent = fixtures.AgentGrantConsent(fixtures.AgentGrantJourneyAlice, w.Cast.TriageBot.ID, w.Cast.PlatformReader.ID, w.Cast.Platform.ID)
				Expect(testStorage.UserGrants().Create(ctx, consent)).To(Succeed())
				w.Create(fixtures.TriageBotCanonicalID, readerBoundTo(w, w.TriageAccount.ID))
				w.Logs.Reset()
			})

			// Scenario 1 from specs/20261127-144837-agent-grants/spec.md (User Story 4)
			It("should delete the grant and leave declared sets and user consents unchanged", func() {
				agentBefore := w.AdminCall(http.MethodGet, "/api/agents/"+fixtures.TriageBotCanonicalID, "", nil)
				Expect(agentBefore.StatusCode).To(Equal(http.StatusOK))

				deleted := w.Delete(fixtures.TriageBotCanonicalID, "")

				Expect(deleted.StatusCode).To(Equal(http.StatusNoContent), string(deleted.Body))
				w.ExpectNoGrant(fixtures.TriageBotCanonicalID)
				Expect(w.AdminCall(http.MethodGet, "/api/agents/"+fixtures.TriageBotCanonicalID, "", nil).Body).To(Equal(agentBefore.Body))
				stored, err := testStorage.UserGrants().Get(ctx, consent.ID)
				Expect(err).To(Succeed())
				Expect(stored.GrantedPermissionSets).To(Equal(consent.GrantedPermissionSets))
				Expect(stored.Principal).To(Equal(consent.Principal))
				Expect(w.AuditEvents()).To(Equal([]string{"consent.agent_grant.deleted"}))
			})
		})

		Context("when planner-bot has no agent grant", func() {
			BeforeEach(func() {
				w = newAgentGrantWorld(testStorage)
			})

			// Scenario 2 from specs/20261127-144837-agent-grants/spec.md (User Story 4)
			It("should answer 404 when deleting an absent grant", func() {
				expectAgentGrantNotFound(w.Delete(fixtures.PlannerBotCanonicalID, ""))
				Expect(w.AuditEvents()).To(BeEmpty())
			})
		})

		// Scenario 3 from specs/20261127-144837-agent-grants/spec.md (User Story 4)
		It("should refuse deleting a bound account with 409 and bound_by_agents", Label("docker"), func() {
			for _, backend := range agentGrantBackends {
				withAgentGrantBackend(backend, func(world *agentGrantWorld) {
					triage, _ := world.Create(fixtures.TriageBotCanonicalID, readerBoundTo(world, world.PlannerAccount.ID))
					planner, _ := world.Create(fixtures.PlannerBotCanonicalID, readerBoundTo(world, world.PlannerAccount.ID))
					accountBefore := world.AdminCall(http.MethodGet, accountPath(fixtures.PlatformPlannerBotAccount), "", nil)

					refused := world.AdminCall(http.MethodDelete, accountPath(fixtures.PlatformPlannerBotAccount), "", nil)

					expectBound(refused, world.Cast.TriageBot.ID, world.Cast.PlannerBot.ID)
					expectSameAccount(world.AdminCall(http.MethodGet, accountPath(fixtures.PlatformPlannerBotAccount), "", nil), accountBefore)
					for agentRef, grant := range map[string]helpers.AgentGrant{fixtures.TriageBotCanonicalID: triage, fixtures.PlannerBotCanonicalID: planner} {
						read, etag := world.Read(agentRef)
						Expect(read).To(Equal(grant))
						Expect(etag).To(Equal(`"1"`))
					}
				})
			}
		})

		// Scenario 4 from specs/20261127-144837-agent-grants/spec.md (User Story 4)
		It("should delete the account once no grant binds it", Label("docker"), func() {
			for _, backend := range agentGrantBackends {
				withAgentGrantBackend(backend, func(world *agentGrantWorld) {
					world.Create(fixtures.TriageBotCanonicalID, readerBoundTo(world, world.PlannerAccount.ID))
					world.Create(fixtures.PlannerBotCanonicalID, readerBoundTo(world, world.PlannerAccount.ID))

					By("rewriting triage-bot's grant without the binding")
					expectAgentGrant(world.Put(fixtures.TriageBotCanonicalID, "", fixtures.AgentGrantBody(nil, nil, nil)), http.StatusOK)
					expectBound(world.AdminCall(http.MethodDelete, accountPath(fixtures.PlatformPlannerBotAccount), "", nil), world.Cast.PlannerBot.ID)

					By("deleting planner-bot's grant")
					Expect(world.Delete(fixtures.PlannerBotCanonicalID, "").StatusCode).To(Equal(http.StatusNoContent))
					deleted := world.AdminCall(http.MethodDelete, accountPath(fixtures.PlatformPlannerBotAccount), "", nil)
					Expect(deleted.StatusCode).To(Equal(http.StatusNoContent), string(deleted.Body))
					Expect(world.AdminCall(http.MethodGet, accountPath(fixtures.PlatformPlannerBotAccount), "", nil).StatusCode).To(Equal(http.StatusNotFound))
				})
			}
		})

		// Scenario 5 from specs/20261127-144837-agent-grants/spec.md (User Story 4)
		It("should delete the agent grant with its agent and free its accounts", Label("docker"), func() {
			for _, backend := range agentGrantBackends {
				withAgentGrantBackend(backend, func(world *agentGrantWorld) {
					world.Create(fixtures.TriageBotCanonicalID, readerBoundTo(world, world.TriageAccount.ID))

					agentDeleted := world.AdminCall(http.MethodDelete, "/api/agents/"+fixtures.TriageBotCanonicalID, "", nil)

					Expect(agentDeleted.StatusCode).To(Equal(http.StatusNoContent), string(agentDeleted.Body))
					expectAgentNotFound(world.Get(world.Cast.TriageBot.ID.String()))
					accountDeleted := world.AdminCall(http.MethodDelete, accountPath(fixtures.PlatformTriageBotAccount), "", nil)
					Expect(accountDeleted.StatusCode).To(Equal(http.StatusNoContent), string(accountDeleted.Body))
				})
			}
		})

		// Scenario 6 from specs/20261127-144837-agent-grants/spec.md (User Story 4)
		It("should keep protecting the account while only an expired grant binds it", Label("docker"), func() {
			for _, backend := range agentGrantBackends {
				withAgentGrantBackend(backend, func(world *agentGrantWorld) {
					soon := time.Now().Add(3 * time.Second)
					expiring, _ := world.Create(fixtures.TriageBotCanonicalID, fixtures.AgentGrantBody(nil, binding(world.Cast.Platform.ID, world.TriageAccount.ID), &soon))
					world.WaitUntilExpired(fixtures.TriageBotCanonicalID)
					accountBefore := world.AdminCall(http.MethodGet, accountPath(fixtures.PlatformTriageBotAccount), "", nil)

					refused := world.AdminCall(http.MethodDelete, accountPath(fixtures.PlatformTriageBotAccount), "", nil)

					expectBound(refused, world.Cast.TriageBot.ID)
					expectSameAccount(world.AdminCall(http.MethodGet, accountPath(fixtures.PlatformTriageBotAccount), "", nil), accountBefore)
					read, _ := world.Read(fixtures.TriageBotCanonicalID)
					Expect(read).To(Equal(expiring))
				})
			}
		})
	})

	Context("User Story 5 - agent grants stay out of every user's view and every human decision", func() {
		consentListings := func(world *agentGrantWorld, principal string, agent id.AgentID) []helpers.CapturedResponse {
			return []helpers.CapturedResponse{
				world.EndUserGET("/api/consent/agents", principal),
				world.EndUserGET("/api/consent/agents/"+agent.String()+"/grants", principal),
				world.EndUserGET("/api/third-party/sessions", principal),
			}
		}
		seedSession := func(world *agentGrantWorld, principal string) {
			session := fixtures.SessionForServiceWithScopes(principal, world.Cast.Platform.ID.String(), []string{"read"})
			Expect(world.Storage.UserSessions().Create(ctx, session)).To(Succeed())
		}
		expectSameResponses := func(after, before []helpers.CapturedResponse) {
			Expect(after).To(HaveLen(len(before)))
			for i := range before {
				Expect(after[i].StatusCode).To(Equal(before[i].StatusCode), string(after[i].Body))
				Expect(after[i].Body).To(MatchJSON(before[i].Body))
			}
		}

		Context("when Alice consented to planner-bot", func() {
			var consent *storage.UserGrant

			BeforeEach(func() {
				w = newAgentGrantWorld(testStorage)
				consent = fixtures.AgentGrantConsent(fixtures.AgentGrantJourneyAlice, w.Cast.PlannerBot.ID, w.Cast.PlatformReader.ID, w.Cast.Platform.ID)
				Expect(testStorage.UserGrants().Create(ctx, consent)).To(Succeed())
				seedSession(w, fixtures.AgentGrantJourneyAlice)
			})

			// Scenario 1 from specs/20261127-144837-agent-grants/spec.md (User Story 5)
			It("should show only the user's own consent in delegations and grants for the agent", func() {
				before := consentListings(w, fixtures.AgentGrantJourneyAlice, w.Cast.PlannerBot.ID)
				w.Create(fixtures.PlannerBotCanonicalID, readerBoundTo(w, w.PlannerAccount.ID))

				after := consentListings(w, fixtures.AgentGrantJourneyAlice, w.Cast.PlannerBot.ID)

				expectSameResponses(after, before)
				Expect(string(after[0].Body)).To(ContainSubstring(w.Cast.PlannerBot.ID.String()))
				Expect(string(after[1].Body)).To(ContainSubstring(consent.ID.String()))
				Expect(string(after[1].Body)).NotTo(ContainSubstring(`"principal":"` + w.Cast.PlannerBot.ID.String()))
				Expect(string(after[2].Body)).To(ContainSubstring(`"dependent_agent_count":1`))
			})
		})

		// Scenario 2 from specs/20261127-144837-agent-grants/spec.md (User Story 5)
		It("should hide the agent grant from a user whose principal equals the agent UUID", Label("docker"), func() {
			for _, backend := range agentGrantBackends {
				withAgentGrantBackend(backend, func(world *agentGrantWorld) {
					sameText := world.Cast.PlannerBot.ID.String()
					seedSession(world, sameText)
					before := consentListings(world, sameText, world.Cast.PlannerBot.ID)
					world.Create(fixtures.PlannerBotCanonicalID, readerBoundTo(world, world.PlannerAccount.ID))

					after := consentListings(world, sameText, world.Cast.PlannerBot.ID)

					expectSameResponses(after, before)
					Expect(after[0].Body).To(MatchJSON(`{"data":[]}`))
					Expect(string(after[1].Body)).NotTo(ContainSubstring(sameText + `"`))
					Expect(string(after[2].Body)).To(ContainSubstring(`"dependent_agent_count":0`))
				})
			}
		})

		// Scenario 5 from specs/20261127-144837-agent-grants/spec.md (User Story 5)
		It("should record existing grants and sessions as human and keep their behaviour", Label("docker"), func() {
			fixture, err := bootstrap.NewPostgresFixtureAtVersion(ctx, agentGrantMigrationVersion-1)
			Expect(err).To(Succeed())
			defer func() { Expect(fixture.Close(ctx)).To(Succeed()) }()
			db, err := sql.Open("pgx", fixture.ConnectionURL)
			Expect(err).To(Succeed())
			defer func() { Expect(db.Close()).To(Succeed()) }()

			By("seeding the cast, a consent and a session before migration 053")
			legacy := agentGrantPostgresStorage(fixture.ConnectionURL)
			cast := fixtures.NewAgentGrantCast()
			Expect(cast.Seed(ctx, legacy)).To(Succeed())
			Expect(legacy.Close(ctx)).To(Succeed())
			grantID, sessionID := id.NewGrantID(), id.NewSessionID()
			entries, err := json.Marshal([]storage.GrantedPermissionSetEntry{{PermissionSetID: cast.PlatformReader.ID, IncludedServiceIDs: []id.ServiceID{cast.Platform.ID}}})
			Expect(err).To(Succeed())
			_, err = db.ExecContext(ctx, `INSERT INTO user_grants (id, principal, agent_id, valid_until, granted_permission_sets, created_at, updated_at)
				VALUES ($1, $2, $3, NULL, $4, NOW(), NOW())`, grantID.String(), fixtures.AgentGrantJourneyAlice, cast.PlannerBot.ID.String(), string(entries))
			Expect(err).To(Succeed())
			_, err = db.ExecContext(ctx, `INSERT INTO user_sessions (id, principal, service_id, encrypted_access_token, scope, encryption_context)
				VALUES ($1, $2, $3, $4, $5, '{}')`, sessionID.String(), fixtures.AgentGrantJourneyAlice, cast.Platform.ID.String(), []byte("opaque-ciphertext"), "{read}")
			Expect(err).To(Succeed())

			By("migrating to the agent-grant schema")
			Expect(fixture.MigrateTo(agentGrantMigrationVersion)).To(Succeed())
			for _, query := range []string{
				`SELECT principal_kind FROM user_grants WHERE id = $1`,
				`SELECT principal_kind FROM user_sessions WHERE id = $1`,
			} {
				var kind string
				rowID := grantID.String()
				if strings.Contains(query, "user_sessions") {
					rowID = sessionID.String()
				}
				Expect(db.QueryRowContext(ctx, query, rowID).Scan(&kind)).To(Succeed())
				Expect(kind).To(Equal("human"))
			}

			By("reading the consent and the session through the end-user API")
			st := agentGrantPostgresStorage(fixture.ConnectionURL)
			defer func() { Expect(st.Close(ctx)).To(Succeed()) }()
			world := startAgentGrantWorld(st, fixtures.LocalConfig(), cast)
			defer world.Close()
			before := consentListings(world, fixtures.AgentGrantJourneyAlice, cast.PlannerBot.ID)
			Expect(before[0].StatusCode).To(Equal(http.StatusOK))
			Expect(string(before[0].Body)).To(ContainSubstring(cast.PlannerBot.ID.String()))
			Expect(string(before[1].Body)).To(ContainSubstring(grantID.String()))
			Expect(before[2].StatusCode).To(Equal(http.StatusOK), string(before[2].Body))
			Expect(string(before[2].Body)).To(ContainSubstring(cast.Platform.ID.String()))
			Expect(string(before[2].Body)).To(ContainSubstring(`"dependent_agent_count":1`))

			world.Create(fixtures.PlannerBotCanonicalID, readerBoundTo(world, world.PlannerAccount.ID))
			expectSameResponses(consentListings(world, fixtures.AgentGrantJourneyAlice, cast.PlannerBot.ID), before)
		})

		// Scenario 6 from specs/20261127-144837-agent-grants/spec.md (User Story 5)
		It("should keep a same-text human consent and the agent grant independent on revocation", Label("docker"), func() {
			for _, backend := range agentGrantBackends {
				withAgentGrantBackend(backend, func(world *agentGrantWorld) {
					sameText := world.Cast.PlannerBot.ID.String()
					consent := fixtures.AgentGrantConsent(sameText, world.Cast.PlannerBot.ID, world.Cast.PlatformReader.ID, world.Cast.Platform.ID)
					Expect(world.Storage.UserGrants().Create(ctx, consent)).To(Succeed())
					world.Create(fixtures.PlannerBotCanonicalID, readerBoundTo(world, world.PlannerAccount.ID))

					By("deleting the agent grant")
					Expect(world.Delete(fixtures.PlannerBotCanonicalID, "").StatusCode).To(Equal(http.StatusNoContent))
					stored, err := world.Storage.UserGrants().Get(ctx, consent.ID)
					Expect(err).To(Succeed())
					Expect(stored.GrantedPermissionSets).To(Equal(consent.GrantedPermissionSets))

					By("revoking the person's consent")
					grant, etag := world.Create(fixtures.PlannerBotCanonicalID, readerBoundTo(world, world.PlannerAccount.ID))
					revoked, err := world.EndUser.DirectRequest(http.MethodDelete, "/api/consent/agents/"+sameText+"/grants", sameText, nil, nil)
					Expect(err).To(Succeed())
					Expect(revoked.Body.Close()).To(Succeed())
					Expect(revoked.StatusCode).To(Equal(http.StatusNoContent))
					read, readETag := world.Read(fixtures.PlannerBotCanonicalID)
					Expect(read).To(Equal(grant))
					Expect(readETag).To(Equal(etag))
				})
			}
		})

		Context("when the broker exchanges and evaluates tokens", func() {
			const (
				agentSubjectDenial  = "agent-subject tokens cannot be exchanged for third-party service tokens"
				nonMatchingDetector = "has(subject_token.sub) && subject_token.sub == 'nobody'"
			)
			var (
				issuer   *helpers.MockJWKSServer
				resource string
			)

			BeforeEach(func() {
				issuer = helpers.NewMockJWKSServer()
				DeferCleanup(issuer.Close)
			})

			boot := func(detector string) {
				cast := fixtures.NewAgentGrantCast()
				cast.TriageBot.ClientID = new(id.ClientID(fixtures.TriageBotCanonicalID))
				cast.TriageBot.AllowedScopes = []string{"read", "write"}
				Expect(cast.Seed(ctx, testStorage)).To(Succeed())
				resource = cast.Platform.ProtectedResources[0]

				cfg := fixtures.LocalConfig()
				cfg.Security.SkipThirdpartyHTTPSValidation = true
				cfg.OAuth2AuthServer.Local.TokenClaimsExpression = `{"aud": "https://broker.example.com/impersonation"}`
				cfg.OAuth2AuthServer.Impersonation = &ports.ImpersonationConfig{
					AudiencePrefix: fixtures.ImpersonationAudience,
					Rules:          []ports.ImpersonationRuleConfig{fixtures.SignedImpersonationRule(issuer.URL(), issuer.JWKSURL(), []string{"human", "agent"})},
				}
				cfg.TokenExchange = ports.TokenExchangeConfig{
					ExpectedAudience: fixtures.ImpersonationAudience,
					ClientAssertion:  ports.ClientAssertionTrustConfig{IssuerURI: issuer.URL(), JWKSURI: issuer.JWKSURL()},
					ClaimExtraction:  ports.ClaimExtractionConfig{PrincipalExpression: "subject_token.sub", AgentIDExpression: "subject_token.agent_id", AgentSubjectExpression: detector},
					Authorization:    ports.AuthorizationConfig{Type: "cel", CEL: ports.CELAuthorizationConfig{Expression: "true", EvaluationTimeout: time.Second}},
				}
				w = startAgentGrantWorld(testStorage, cfg, cast)
				Expect(helpers.ProvisionSigningKey(w.Admin.BaseURL())).To(Succeed())
			}
			sign := func(subject string) string {
				now := time.Now()
				token, err := issuer.SignJWT(map[string]any{"iss": issuer.URL(), "sub": subject, "aud": fixtures.ImpersonationAudience, "iat": now.Unix(), "exp": now.Add(time.Hour).Unix()})
				Expect(err).To(Succeed())
				return token
			}
			post := func(form url.Values) (int, map[string]any) {
				resp, err := w.EndUser.PublicPOST("/oauth2/token", "application/x-www-form-urlencoded", strings.NewReader(form.Encode()))
				Expect(err).To(Succeed())
				defer func() { _ = resp.Body.Close() }()
				var body map[string]any
				Expect(json.NewDecoder(resp.Body).Decode(&body)).To(Succeed())
				return resp.StatusCode, body
			}
			mintFor := func(subject string) string {
				status, body := post(url.Values{
					"grant_type": {imperGrant}, "audience": {fixtures.ImpersonationAudience + "/" + w.Cast.TriageBot.ID.String()},
					"client_assertion_type": {imperBearerTyp}, "client_assertion": {sign("gateway-prod")},
					"actor_token_type": {imperJWTType}, "actor_token": {sign("research-runner")},
					"subject_token_type": {imperJWTType}, "subject_token": {sign(subject)},
				})
				Expect(status).To(Equal(http.StatusOK), "%v", body)
				token, ok := body["access_token"].(string)
				Expect(ok).To(BeTrue())
				return token
			}
			type decision struct {
				ExchangeStatus   int
				Exchange         map[string]any
				EvaluationStatus int
				Evaluation       map[string]any
			}
			decide := func(token string) decision {
				status, exchange := post(url.Values{
					"grant_type": {imperGrant}, "subject_token_type": {imperAccessTyp}, "subject_token": {token},
					"client_assertion_type": {imperBearerTyp}, "client_assertion": {sign("gateway-prod")}, "resource": {resource},
				})
				evaluation, err := helpers.DoAuthZENEvaluation(helpers.HTTPClient(), w.EndUser.BaseURL(), sign("gateway-prod"), "", helpers.AuthZENEvaluationBody(token, resource, nil))
				Expect(err).To(Succeed())
				return decision{ExchangeStatus: status, Exchange: exchange, EvaluationStatus: evaluation.StatusCode, Evaluation: evaluation.Body}
			}

			// Scenario 3 from specs/20261127-144837-agent-grants/spec.md (User Story 5)
			It("should give the agent's self token the same exchange and evaluation denial as without a grant", func() {
				boot("")
				token := mintFor(w.Cast.TriageBot.ID.String())
				before := decide(token)
				Expect(before.ExchangeStatus).To(Equal(http.StatusForbidden))
				Expect(before.Exchange["error_description"]).To(Equal(agentSubjectDenial))
				Expect(before.Exchange).NotTo(HaveKey("error_uri"))

				w.Create(fixtures.TriageBotCanonicalID, readerBoundTo(w, w.TriageAccount.ID))

				Expect(decide(token)).To(Equal(before))
			})

			// Scenario 4 from specs/20261127-144837-agent-grants/spec.md (User Story 5)
			It("should never read the agent grant as a human's consent in exchange or evaluation", func() {
				boot(nonMatchingDetector)
				token := mintFor(w.Cast.TriageBot.ID.String())
				before := decide(token)
				Expect(before.ExchangeStatus).To(Equal(http.StatusForbidden))
				Expect(before.Exchange["error"]).To(Equal("access_denied"))
				Expect(before.Exchange["error_uri"]).To(ContainSubstring("/agents/" + w.Cast.TriageBot.ID.String()))
				Expect(before.Exchange).NotTo(HaveKey("access_token"))

				w.Create(fixtures.TriageBotCanonicalID, readerBoundTo(w, w.TriageAccount.ID))

				Expect(decide(token)).To(Equal(before))
			})
		})
	})
})

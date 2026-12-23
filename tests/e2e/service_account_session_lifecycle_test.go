package e2e_test

import (
	"context"
	"net/http"
	"time"

	. "github.com/onsi/ginkgo/v2"
	. "github.com/onsi/gomega"

	"github.com/agentic-identity-broker/agentic-identity-broker/internal/domain/id"
	"github.com/agentic-identity-broker/agentic-identity-broker/tests/e2e/fixtures"
)

var _ = Describe("Service-account session lifecycle", func() {
	var (
		broker *agentSubjectBroker
		self   string
	)

	exchangeStoredJWT := func(subjectToken, jwt string, agentID id.AgentID) {
		response, body := broker.Exchange(subjectToken, fixtures.AgentSubjectPlatformResource)
		Expect(response.StatusCode).To(Equal(http.StatusOK), string(response.Body))
		Expect(body["access_token"]).To(Equal(jwt))
		Expect(body).To(HaveKeyWithValue("agent_id", agentID.String()))
		Expect(body).To(HaveKeyWithValue("subject_category", "agent"))
	}

	BeforeEach(func() {
		broker = newAgentSubjectBroker(nil)
		self = broker.ClientCredentialsToken(broker.Cast.TriageID)
	})

	Context("when an administrator rotates the stored JWT after an exchange", func() {
		// Scenario 4.1 from specs/20261218-123735-agent-token-exchange/spec.md (User Story 4)
		It("returns the new JWT after a rotation and never the earlier one", example("service-accounts.use.rotation"), func() {
			cast := broker.Cast
			exchangeStoredJWT(self, cast.TriageJWT, cast.TriageID)
			rotated := fixtures.AgentSubjectStoredJWT("triage-bot", "read", time.Now().Add(60*24*time.Hour))

			broker.UpdatePlatformAccount(cast.TriageAccountID, []string{"read"}, rotated)

			for range 2 {
				response, _ := broker.Exchange(self, fixtures.AgentSubjectPlatformResource)
				Expect(response.Body).NotTo(ContainSubstring(cast.TriageJWT))
				exchangeStoredJWT(self, rotated, cast.TriageID)
			}
		})
	})

	Context("when an administrator links the agent to another account of the service", func() {
		var readonlyID id.ServiceAccountID
		var readonlyJWT string

		BeforeEach(func() {
			var err error
			readonlyJWT = fixtures.AgentSubjectStoredJWT("triage-bot", "read", time.Now().Add(31*24*time.Hour))
			readonlyID, err = fixtures.SeedAgentSubjectAccount(broker.Admin, broker.Operator, broker.Cast.PlatformID, "platform-readonly", []string{"read"}, readonlyJWT)
			Expect(err).NotTo(HaveOccurred())
		})

		// Scenario 4.2 from specs/20261218-123735-agent-token-exchange/spec.md (User Story 4)
		It("returns the other account's JWT after the agent is relinked", example("service-accounts.use.relink"), func() {
			cast := broker.Cast
			exchangeStoredJWT(self, cast.TriageJWT, cast.TriageID)

			broker.UpdateAgent(cast.TriageID, cast.TriageDefinition(map[string]string{cast.PlatformID.String(): readonlyID.String()}))

			exchangeStoredJWT(self, readonlyJWT, cast.TriageID)
		})
	})

	Context("when the linked account's stored JWT expires after an exchange", func() {
		var (
			expiringID  id.ServiceAccountID
			expiringJWT string
		)

		BeforeEach(func() {
			cast := broker.Cast
			var err error
			// The broker reads the real clock, so the lifetime must outlast seeding, relinking and the
			// first exchange even on a loaded runner; exp is truncated to whole seconds.
			expiringJWT = fixtures.AgentSubjectStoredJWT("triage-bot", "read", time.Now().Add(12*time.Second))
			expiringID, err = fixtures.SeedAgentSubjectAccount(broker.Admin, broker.Operator, cast.PlatformID, "platform-readonly", []string{"read"}, expiringJWT)
			Expect(err).NotTo(HaveOccurred())
			broker.UpdateAgent(cast.TriageID, cast.TriageDefinition(map[string]string{cast.PlatformID.String(): expiringID.String()}))
		})

		// Scenario 4.3 from specs/20261218-123735-agent-token-exchange/spec.md (User Story 4)
		It("refuses after the stored JWT expires and returns the replacement afterwards", example("service-accounts.use.expiry"), example("token-exchange.agent-subject.account-not-ready"), func() {
			cast := broker.Cast
			exchangeStoredJWT(self, expiringJWT, cast.TriageID)

			Eventually(func(g Gomega) {
				status := broker.PlatformAccountStatus(expiringID)
				g.Expect(status.Status).To(Equal("failed"))
				g.Expect(status.FailureReason).To(HaveValue(Equal("credential_expired")))
			}, 25*time.Second, 250*time.Millisecond).Should(Succeed())

			response, body := broker.Exchange(self, fixtures.AgentSubjectPlatformResource)
			broker.ExpectAgentRefusal(response, body, agentDenialAccountNotReady)
			Expect(response.Body).NotTo(ContainSubstring(expiringJWT))

			replacement := fixtures.AgentSubjectStoredJWT("triage-bot", "read", time.Now().Add(31*24*time.Hour))
			broker.UpdatePlatformAccount(expiringID, []string{"read"}, replacement)
			exchangeStoredJWT(self, replacement, cast.TriageID)
		})
	})

	Context("when the operator runs the session sweep", func() {
		var (
			releaseID   id.AgentID
			releaseJWT  string
			humanSvc    id.ServiceID
			humanBefore []byte
		)

		BeforeEach(func() {
			cast := broker.Cast
			ctx := context.Background()
			releaseJWT = fixtures.AgentSubjectStoredJWT("release-bot", "read", time.Now().Add(31*24*time.Hour))
			releaseAccount, err := fixtures.SeedAgentSubjectAccount(broker.Admin, broker.Operator, cast.PlatformID, "platform-release-bot", []string{"read"}, releaseJWT)
			Expect(err).NotTo(HaveOccurred())
			releaseID, err = cast.SeedAgentSubjectAgent(broker.Admin, broker.Operator, "release-bot", releaseAccount)
			Expect(err).NotTo(HaveOccurred())
			broker.PutGrant(releaseID, cast.TriageGrant())

			service := fixtures.GitHubService()
			service.Endpoints.TokenEndpoint = broker.Upstream.URL() + "/oauth/token"
			service.Endpoints.AuthorizeEndpoint = broker.Upstream.URL() + "/oauth/authorize"
			Expect(broker.Store.Services().Create(ctx, service)).To(Succeed())
			humanSvc = service.ID
			session := fixtures.GitHubSessionForPrincipal(fixtures.AgentSubjectHumanPrincipal)
			due := time.Now().Add(2 * time.Minute)
			session.AccessTokenExpiresAt = &due
			Expect(broker.Store.UserSessions().Create(ctx, session)).To(Succeed())
			humanBefore = session.EncryptedAccessToken

			exchangeStoredJWT(self, cast.TriageJWT, cast.TriageID)
			exchangeStoredJWT(broker.ClientCredentialsToken(cast.PlannerID), cast.PlannerJWT, cast.PlannerID)
			exchangeStoredJWT(broker.ClientCredentialsToken(releaseID), releaseJWT, releaseID)
			broker.Logs.Reset()
		})

		// Scenario 4.4 from specs/20261218-123735-agent-token-exchange/spec.md (User Story 4)
		It("removes service-account sessions without grant or link in the sweep, keeps the unchanged one and refreshes the human session", example("service-accounts.use.sweep"), example("third-party-sessions.sweep.service-account-sessions"), func() {
			cast := broker.Cast
			broker.DeleteGrant(cast.TriageID)
			broker.UpdateAgent(cast.PlannerID, cast.PlannerDefinition(map[string]string{}))

			summary := agentSubjectSweep(broker.Admin, `{"lookahead_duration":"PT5M"}`)

			Expect(summary).To(Equal(map[string]any{
				"refreshed": float64(1), "skipped": float64(0), "failed": float64(0), "total_evaluated": float64(1),
				"service_account_sessions_removed": float64(2), "dry_run": false,
			}))
			removed := broker.Records("session.service_account.removed")
			Expect(removed).To(HaveLen(2))
			reasons := map[string]any{}
			for _, record := range removed {
				Expect(record).NotTo(HaveKey("principal"))
				reasons[record["agent_id"].(string)] = record["reason"]
			}
			Expect(reasons).To(Equal(map[string]any{cast.TriageID.String(): "grant_missing", cast.PlannerID.String(): "link_changed"}))
			Expect(broker.Upstream.GetTokenRequests()).To(HaveLen(1), "the human session is refreshed with its refresh token")
			human, err := broker.Store.UserSessions().FindByPrincipalAndService(context.Background(), id.Principal(fixtures.AgentSubjectHumanPrincipal), humanSvc)
			Expect(err).NotTo(HaveOccurred())
			Expect(human.EncryptedAccessToken).NotTo(Equal(humanBefore))
			exchangeStoredJWT(broker.ClientCredentialsToken(releaseID), releaseJWT, releaseID)
		})
	})
})

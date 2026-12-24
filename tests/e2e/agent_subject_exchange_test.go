package e2e_test

import (
	"net/http"

	. "github.com/onsi/ginkgo/v2"
	. "github.com/onsi/gomega"

	"github.com/agentic-identity-broker/agentic-identity-broker/tests/e2e/fixtures"
)

var _ = Describe("Agent-subject token exchange", func() {
	var broker *agentSubjectBroker

	BeforeEach(func() {
		broker = newAgentSubjectBroker(nil)
	})

	Context("when an agent with a grant and a linked ready account exchanges its self token", func() {
		// Scenario 1.1 from specs/20261218-123735-agent-token-exchange/spec.md (User Story 1)
		It("returns the linked account's stored JWT unchanged for a client_credentials self token", example("token-exchange.agent-subject.success"), example("service-accounts.use.exchange"), func() {
			cast := broker.Cast
			self := broker.ClientCredentialsToken(cast.TriageID)

			response, body := broker.Exchange(self, fixtures.AgentSubjectPlatformResource)

			broker.ExpectStoredJWT(response, body, cast.TriageJWT, cast.TriageID, broker.PlatformSets(cast.ReaderID))
		})

		// Scenario 1.2 from specs/20261218-123735-agent-token-exchange/spec.md (User Story 1)
		It("returns the same result for a self token from agent-subject impersonation and audits agent and account", example("token-exchange.agent-subject.impersonation-token"), func() {
			cast := broker.Cast
			self := broker.ImpersonationToken(cast.TriageID)
			broker.Logs.Reset()

			response, body := broker.Exchange(self, fixtures.AgentSubjectPlatformResource)

			broker.ExpectStoredJWT(response, body, cast.TriageJWT, cast.TriageID, broker.PlatformSets(cast.ReaderID))
			audit := broker.OnlyRecord(agentSubjectExchangedEvent)
			Expect(fact("audit_subject_category", audit["token_exchange.subject_category"])).To(Equal("agent"))
			Expect(audit).To(HaveKeyWithValue("token_exchange.agent.id", cast.TriageID.String()))
			Expect(audit).To(HaveKeyWithValue("token_exchange.service_account.id", cast.TriageAccountID.String()))
			Expect(audit).NotTo(HaveKey("principal"))
			Expect(audit["actor"]).NotTo(Equal(cast.TriageID.String()), "the actor of an agent subject is anonymous")
			broker.ExpectNoCredentialInLogs(cast.TriageJWT, self)
		})

		// Scenario 1.3 from specs/20261218-123735-agent-token-exchange/spec.md (User Story 1)
		It("gives each of two agents the stored JWT of its own account", example("token-exchange.agent-subject.own-account"), func() {
			cast := broker.Cast
			triage := broker.ClientCredentialsToken(cast.TriageID)
			planner := broker.ClientCredentialsToken(cast.PlannerID)

			triageResponse, triageBody := broker.Exchange(triage, fixtures.AgentSubjectPlatformResource)
			plannerResponse, plannerBody := broker.Exchange(planner, fixtures.AgentSubjectPlatformResource)

			broker.ExpectStoredJWT(triageResponse, triageBody, cast.TriageJWT, cast.TriageID, broker.PlatformSets(cast.ReaderID))
			broker.ExpectStoredJWT(plannerResponse, plannerBody, cast.PlannerJWT, cast.PlannerID, broker.PlatformSets(cast.ReaderID, cast.OperatorID))
			Expect(triageResponse.Body).NotTo(ContainSubstring(cast.PlannerJWT))
			Expect(plannerResponse.Body).NotTo(ContainSubstring(cast.TriageJWT))
		})
	})

	Context("when a human with a user grant and a session exchanges a token for the same agent", func() {
		BeforeEach(func() {
			broker.SeedHumanSession(fixtures.AgentSubjectHumanPrincipal, fixtures.AgentSubjectHumanSession)
		})

		// Scenario 1.4 from specs/20261218-123735-agent-token-exchange/spec.md (User Story 1)
		It("gives a human the human's session token and reads no service account", example("token-exchange.agent-subject.human-unchanged"), func() {
			cast := broker.Cast
			human := broker.HumanToken(fixtures.AgentSubjectHumanPrincipal)
			broker.Logs.Reset()

			response, body := broker.Exchange(human, fixtures.AgentSubjectPlatformResource)

			Expect(response.StatusCode).To(Equal(http.StatusOK), string(response.Body))
			Expect(body["access_token"]).To(Equal(fixtures.AgentSubjectHumanSession))
			Expect(body).To(HaveKeyWithValue("subject_category", "human"))
			Expect(body).To(HaveKeyWithValue("principal", fixtures.AgentSubjectHumanPrincipal))
			Expect(body).To(HaveKeyWithValue("agent_id", cast.PlannerID.String()))
			audit := broker.OnlyRecord(agentSubjectExchangedEvent)
			Expect(audit).To(HaveKeyWithValue("token_exchange.subject_category", "human"))
			Expect(audit).NotTo(HaveKey("token_exchange.service_account.id"))
			Expect(response.Body).NotTo(ContainSubstring(cast.PlannerJWT))
		})
	})

	Context("when the linked account's ceiling exceeds the granted access", func() {
		BeforeEach(func() {
			broker.PutGrant(broker.Cast.PlannerID, broker.Cast.PlannerReadOnlyGrant())
			broker.Logs.Reset()
		})

		// Scenario 1.5 from specs/20261218-123735-agent-token-exchange/spec.md (User Story 1)
		It("hands out the whole stored JWT and audits the scopes beyond the grant", example("token-exchange.agent-subject.excess-access"), example("service-accounts.use.whole-jwt"), func() {
			cast := broker.Cast
			self := broker.ClientCredentialsToken(cast.PlannerID)

			response, body := broker.Exchange(self, fixtures.AgentSubjectPlatformResource)

			broker.ExpectStoredJWT(response, body, cast.PlannerJWT, cast.PlannerID, broker.PlatformSets(cast.ReaderID))
			audit := broker.OnlyRecord(agentSubjectExchangedEvent)
			Expect(fact("excess_scopes", audit["excess_scopes"])).To(Equal([]any{"write"}))
			Expect(audit).To(HaveKeyWithValue("token_exchange.service_account.id", cast.PlannerAccountID.String()))
		})
	})

	Context("when the linked account's stored JWT states no exp", func() {
		var withoutExp string

		BeforeEach(func() {
			withoutExp = fixtures.AgentSubjectStoredJWTWithoutExp("triage-bot", "read")
			broker.UpdatePlatformAccount(broker.Cast.TriageAccountID, []string{"read"}, withoutExp)
		})

		// Scenario 1.6 from specs/20261218-123735-agent-token-exchange/spec.md (User Story 1)
		It("states no lifetime for a stored JWT without exp", example("token-exchange.agent-subject.no-lifetime"), func() {
			cast := broker.Cast
			self := broker.ClientCredentialsToken(cast.TriageID)

			response, body := broker.Exchange(self, fixtures.AgentSubjectPlatformResource)

			Expect(response.StatusCode).To(Equal(http.StatusOK), string(response.Body))
			Expect(body["access_token"]).To(Equal(withoutExp))
			Expect(body).To(HaveKeyWithValue("subject_category", "agent"))
			Expect(body).To(HaveKeyWithValue("agent_id", cast.TriageID.String()))
			Expect(body).NotTo(HaveKey("expires_in"))
			Expect(body).NotTo(HaveKey("principal"))
		})
	})
})

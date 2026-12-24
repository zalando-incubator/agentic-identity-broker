package e2e_test

import (
	"context"
	"encoding/json"
	"net/http"

	"github.com/google/uuid"
	. "github.com/onsi/ginkgo/v2"
	. "github.com/onsi/gomega"

	"github.com/agentic-identity-broker/agentic-identity-broker/internal/ports"
	"github.com/agentic-identity-broker/agentic-identity-broker/tests/e2e/fixtures"
	"github.com/agentic-identity-broker/agentic-identity-broker/tests/e2e/helpers"
)

const (
	agentSubjectFailingDetector     = "subject_token.sub"
	agentSubjectNonMatchingDetector = "has(subject_token.sub) && subject_token.sub == 'nobody'"
	agentSubjectSameTextSession     = "SYNTHETIC_PROVIDER_TOKEN_SAME_TEXT_SESSION" // #nosec G101 -- synthetic provider token, not a credential.
)

var _ = Describe("Agent-subject token protections", func() {
	var broker *agentSubjectBroker

	withDetector := func(expression string) func(*ports.Config) {
		return func(cfg *ports.Config) { cfg.TokenExchange.ClaimExtraction.AgentSubjectExpression = expression }
	}
	expectNoAgentState := func() {
		records, err := broker.Logs.Records()
		Expect(err).NotTo(HaveOccurred())
		for _, record := range records {
			for _, key := range []string{"token_exchange.service_account.id", "service_account_id", "token_exchange.grant.id", "grant_id"} {
				Expect(record).NotTo(HaveKey(key), "record %v", record["event"])
			}
		}
	}

	Context("when an agent with a valid grant and link presents its self token to the approval endpoints", func() {
		BeforeEach(func() {
			broker = newAgentSubjectBroker(nil)
		})

		// Scenario 5.1 from specs/20261218-123735-agent-token-exchange/spec.md (User Story 5)
		It("rejects a self token on the approval endpoints without reading or writing an approval", example("impersonation.agent-subject.no-approvals-with-grant"), func() {
			cast := broker.Cast
			self := broker.ClientCredentialsToken(cast.TriageID)
			request := helpers.CreateApprovalRequest{
				Metadata: helpers.CreateApprovalMetadata{Description: "Close an issue"}, ToolName: "issues.close", Arguments: map[string]any{"issue": "PLAT-1"},
			}

			created, err := postJSONWithHeaders(broker.Enduser, "/api/approvals", helpers.ApprovalCreateHeaders(self, broker.Assertion, cast.TriageID), request)
			Expect(err).NotTo(HaveOccurred())
			var body map[string]any
			Expect(json.NewDecoder(created.Body).Decode(&body)).To(Succeed())
			Expect(created.Body.Close()).To(Succeed())
			Expect(created.StatusCode).To(Equal(http.StatusForbidden))
			Expect(body).To(HaveKeyWithValue("error", "forbidden"))

			consumed, err := postJSONWithHeaders(broker.Enduser, "/api/approvals/"+uuid.NewString()+"/consume", helpers.ApprovalSubjectTokenHeaders(self), struct{}{})
			Expect(err).NotTo(HaveOccurred())
			Expect(consumed.Body.Close()).To(Succeed())
			Expect(consumed.StatusCode).To(Equal(http.StatusForbidden))

			active, err := broker.Store.ToolApprovalQueries().ListAllActive(context.Background(), nil, nil)
			Expect(err).NotTo(HaveOccurred())
			Expect(active).To(BeEmpty())
		})
	})

	Context("when the agent-subject detector fails to evaluate", func() {
		BeforeEach(func() {
			broker = newAgentSubjectBroker(withDetector(agentSubjectFailingDetector))
		})

		// Scenario 5.2 from specs/20261218-123735-agent-token-exchange/spec.md (User Story 5)
		It("answers server_error and 500 when the detector fails and reads no grant, session or account", example("token-exchange.agent-subject.detector-failure"), func() {
			cast := broker.Cast
			self := broker.ClientCredentialsToken(cast.TriageID)
			broker.Logs.Reset()

			response, body := broker.Exchange(self, fixtures.AgentSubjectPlatformResource)
			Expect(response.StatusCode).To(Equal(http.StatusInternalServerError), string(response.Body))
			Expect(body).To(HaveKeyWithValue("error", "server_error"))
			Expect(body).NotTo(HaveKey("access_token"))
			Expect(body).NotTo(HaveKey("error_uri"))
			Expect(body).NotTo(HaveKey("subject_category"))

			check := broker.Check(self, fixtures.AgentSubjectPlatformResource)
			Expect(check.StatusCode).To(Equal(http.StatusInternalServerError), check.Raw)
			Expect(check.Body).NotTo(HaveKey("decision"))
			Expect(check.Raw).NotTo(ContainSubstring(cast.TriageJWT))
			expectNoAgentState()
		})
	})

	Context("when a configured detector no longer matches broker self tokens", func() {
		BeforeEach(func() {
			broker = newAgentSubjectBroker(withDetector(agentSubjectNonMatchingDetector))
		})

		// Scenario 5.3 from specs/20261218-123735-agent-token-exchange/spec.md (User Story 5)
		It("takes the human path when a configured detector does not match self tokens", example("token-exchange.agent-subject.detector-non-matching"), func() {
			cast := broker.Cast
			self := broker.ClientCredentialsToken(cast.TriageID)
			broker.Logs.Reset()

			response, body := broker.Exchange(self, fixtures.AgentSubjectPlatformResource)
			Expect(response.StatusCode).To(Equal(http.StatusForbidden), string(response.Body))
			Expect(body).To(HaveKeyWithValue("error", "access_denied"))
			Expect(body["error_uri"]).To(ContainSubstring("/agents/" + cast.TriageID.String()))
			Expect(body).NotTo(HaveKey("subject_category"), "a human error body carries no category")
			Expect(response.Body).NotTo(ContainSubstring(cast.TriageJWT))
			audit := broker.OnlyRecord(agentSubjectFailedEvent)
			Expect(audit).To(HaveKeyWithValue("token_exchange.subject_category", "human"))
			Expect(audit).To(HaveKeyWithValue("token_exchange.failure_detail", "grant_missing"))

			check := broker.Check(self, fixtures.AgentSubjectPlatformResource)
			Expect(check.StatusCode).To(Equal(http.StatusOK), check.Raw)
			Expect(check.Body).To(HaveKeyWithValue("decision", false))
			Expect(check.Body["context"]).To(HaveKeyWithValue("subject_category", "human"))
			Expect(check.Body["context"]).To(HaveKeyWithValue("reason_user", HaveKey("consent_url")))
			expectNoAgentState()
		})
	})

	Context("when a human's principal text equals an agent's UUID", func() {
		var sameText string

		BeforeEach(func() {
			broker = newAgentSubjectBroker(nil)
			sameText = broker.Cast.TriageID.String()
			broker.SeedHumanSession(sameText, agentSubjectSameTextSession)
		})

		// Scenario 5.4 from specs/20261218-123735-agent-token-exchange/spec.md (User Story 5)
		It("keeps a same-text human and agent on their own grant, session and token", example("token-exchange.agent-subject.same-text-human"), example("consent-and-delegation.agent-identity.exchange"), func() {
			cast := broker.Cast
			agentToken := broker.ClientCredentialsToken(cast.TriageID)
			humanToken := broker.HumanToken(sameText)
			agentGrantID, _ := broker.GrantRevision(cast.TriageID)
			broker.Logs.Reset()

			response, body := broker.Exchange(agentToken, fixtures.AgentSubjectPlatformResource)
			broker.ExpectStoredJWT(response, body, cast.TriageJWT, cast.TriageID, broker.PlatformSets(cast.ReaderID))
			Expect(response.Body).NotTo(ContainSubstring(agentSubjectSameTextSession))
			agentAudit := broker.OnlyRecord(agentSubjectExchangedEvent)
			Expect(agentAudit).To(HaveKeyWithValue("token_exchange.grant.id", agentGrantID))
			Expect(agentAudit).To(HaveKeyWithValue("token_exchange.service_account.id", cast.TriageAccountID.String()))
			Expect(agentAudit).NotTo(HaveKey("principal"))
			broker.Logs.Reset()

			response, body = broker.Exchange(humanToken, fixtures.AgentSubjectPlatformResource)
			Expect(response.StatusCode).To(Equal(http.StatusOK), string(response.Body))
			Expect(body["access_token"]).To(Equal(agentSubjectSameTextSession))
			Expect(body).To(HaveKeyWithValue("subject_category", "human"))
			Expect(body).To(HaveKeyWithValue("principal", sameText))
			Expect(body).To(HaveKeyWithValue("agent_id", cast.PlannerID.String()))
			humanAudit := broker.OnlyRecord(agentSubjectExchangedEvent)
			Expect(humanAudit).NotTo(HaveKey("token_exchange.service_account.id"))
			Expect(humanAudit["token_exchange.grant.id"]).NotTo(Equal(agentGrantID))
		})
	})
})
